package store

import (
	"context"
	"fmt"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"
)

func newTestDB(t *testing.T) *DB {
	t.Helper()
	return NewTestDB(t)
}

func tableExists(t *testing.T, db *DB, name string) bool {
	t.Helper()
	var count int
	query := `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`
	if db.Driver == "mysql" {
		query = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?`
	}
	if err := db.QueryRow(query, name).Scan(&count); err != nil {
		t.Fatalf("probe table %s: %v", name, err)
	}
	return count == 1
}

func seedGame(t *testing.T, db *DB, gameID string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO games (id, name, category, status, min_players, max_players)
		VALUES (?, ?, 'board', 'published', 2, 4)`, gameID, "游戏-"+gameID)
	if err != nil {
		t.Fatalf("seed game %s: %v", gameID, err)
	}
}

func seedUser(t *testing.T, db *DB, id int, username string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO users (id, username, nickname) VALUES (?, ?, ?)`, id, username, username); err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
}

func TestMigrateCreatesEveryTable(t *testing.T) {
	db := newTestDB(t)
	want := []string{
		"users", "user_wechat", "guest_sessions", "system_config",
		"games", "game_versions", "game_configs",
		"rooms", "room_players",
		"game_records", "match_reports",
		"messages", "developer_applications",
	}
	for _, name := range want {
		if !tableExists(t, db, name) {
			t.Errorf("table %s missing", name)
		}
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	files, err := migrationFiles()
	if err != nil {
		t.Fatalf("list migration files: %v", err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if count != len(files) {
		t.Fatalf("applied migrations = %d, want %d", count, len(files))
	}
}

func TestRoomsCarryOwnerSessionColumn(t *testing.T) {
	db := newTestDB(t)
	seedGame(t, db, "g1")
	_, err := db.Exec(`INSERT INTO rooms (id, code, game_id, game_version, owner_session_id, owner_is_guest, mode, max_players)
		VALUES ('r1', 'ABCD', 'g1', '1.0.0', 'guest-session-1', 1, 'standard', 2)`)
	if err != nil {
		t.Fatalf("guest owned room must be insertable: %v", err)
	}
	var session string
	if err := db.QueryRow(`SELECT owner_session_id FROM rooms WHERE id='r1'`).Scan(&session); err != nil {
		t.Fatalf("read owner_session_id: %v", err)
	}
	if session != "guest-session-1" {
		t.Fatalf("owner_session_id = %q", session)
	}
}

func TestRoomPlayersRejectDuplicateOccupantAndSeat(t *testing.T) {
	db := newTestDB(t)
	seedGame(t, db, "g1")
	if _, err := db.Exec(`INSERT INTO rooms (id, code, game_id, game_version, mode, max_players) VALUES ('r1','ABCD','g1','1.0.0','standard',4)`); err != nil {
		t.Fatalf("seed room: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO room_players (room_id, occupant_key, session_id, seat_index, player_name, is_guest)
		VALUES ('r1','g:sess-1','sess-1',0,'游客-1',1)`); err != nil {
		t.Fatalf("first guest join: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO room_players (room_id, occupant_key, session_id, seat_index, player_name, is_guest)
		VALUES ('r1','g:sess-1','sess-1',1,'游客-1',1)`); err == nil {
		t.Fatal("same guest must not occupy two seats")
	}
	if _, err := db.Exec(`INSERT INTO room_players (room_id, occupant_key, session_id, seat_index, player_name, is_guest)
		VALUES ('r1','g:sess-2','sess-2',0,'游客-2',1)`); err == nil {
		t.Fatal("two players must not share one seat")
	}
	if _, err := db.Exec(`INSERT INTO room_players (room_id, occupant_key, session_id, seat_index, player_name, is_guest)
		VALUES ('r1','g:sess-2','sess-2',1,'游客-2',1)`); err != nil {
		t.Fatalf("second guest on a free seat: %v", err)
	}
}

func TestRecordsAreUniquePerMatchAndAccount(t *testing.T) {
	db := newTestDB(t)
	seedGame(t, db, "g1")
	seedUser(t, db, 1, "p1")
	insert := `INSERT INTO game_records (account_id, game_id, match_id, result_json, outcome)
		VALUES (1,'g1','match-1','{}','win')`
	if _, err := db.Exec(insert); err != nil {
		t.Fatalf("first record: %v", err)
	}
	if _, err := db.Exec(insert); err == nil {
		t.Fatal("duplicate record for one match must be rejected")
	}
}

func TestMatchReportsAreUniquePerReporter(t *testing.T) {
	db := newTestDB(t)
	seedGame(t, db, "g1")
	insert := `INSERT INTO match_reports (match_id, game_id, reporter_key, seat_index, result_hash, result_json)
		VALUES ('match-1','g1','u:1',0,'hash','{}')`
	if _, err := db.Exec(insert); err != nil {
		t.Fatalf("first report: %v", err)
	}
	if _, err := db.Exec(insert); err == nil {
		t.Fatal("one reporter must not report a match twice")
	}
}

func TestAutoIncrementPrimaryKeysWork(t *testing.T) {
	db := newTestDB(t)
	for index := 1; index <= 3; index++ {
		result, err := db.Exec(`INSERT INTO users (username, nickname) VALUES (?, ?)`,
			fmt.Sprintf("user%d", index), "玩家")
		if err != nil {
			t.Fatalf("insert %d: %v", index, err)
		}
		id, err := result.LastInsertId()
		if err != nil {
			t.Fatalf("last insert id: %v", err)
		}
		if id != int64(index) {
			t.Fatalf("auto increment broken: id = %d, want %d", id, index)
		}
	}
	var nulls int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users WHERE id IS NULL`).Scan(&nulls); err != nil {
		t.Fatalf("count nulls: %v", err)
	}
	if nulls != 0 {
		t.Fatalf("%d rows carry a NULL primary key", nulls)
	}
}

func TestForeignKeysAreEnforced(t *testing.T) {
	db := newTestDB(t)
	_, err := db.Exec(`INSERT INTO rooms (id, code, game_id, game_version, mode, max_players)
		VALUES ('orphan','ZZZZ','missing-game','1.0.0','standard',2)`)
	if err == nil {
		t.Fatal("a room referencing an unknown game must be rejected")
	}
}

func TestCascadeDeleteRemovesChildren(t *testing.T) {
	db := newTestDB(t)
	seedGame(t, db, "g1")
	if _, err := db.Exec(`INSERT INTO rooms (id, code, game_id, game_version, mode, max_players)
		VALUES ('r1','ABCD','g1','1.0.0','standard',2)`); err != nil {
		t.Fatalf("seed room: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO room_players (room_id, occupant_key, session_id, seat_index, player_name, is_guest)
		VALUES ('r1','g:s1','s1',0,'游客',1)`); err != nil {
		t.Fatalf("seed player: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM games WHERE id='g1'`); err != nil {
		t.Fatalf("delete game: %v", err)
	}
	var rooms, players int
	if err := db.QueryRow(`SELECT COUNT(*) FROM rooms`).Scan(&rooms); err != nil {
		t.Fatalf("count rooms: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM room_players`).Scan(&players); err != nil {
		t.Fatalf("count players: %v", err)
	}
	if rooms != 0 || players != 0 {
		t.Fatalf("cascade failed: rooms=%d players=%d", rooms, players)
	}
}

func TestSystemConfigSeeded(t *testing.T) {
	db := newTestDB(t)
	var value string
	if err := db.QueryRow(`SELECT value FROM system_config WHERE config_key='room_idle_timeout_hours'`).Scan(&value); err != nil {
		t.Fatalf("seeded config missing: %v", err)
	}
	if value != "24" {
		t.Fatalf("room_idle_timeout_hours = %q, want 24", value)
	}
}

func TestSystemConfigHoldsNoSecrets(t *testing.T) {
	db := newTestDB(t)
	rows, err := db.Query(`SELECT config_key FROM system_config`)
	if err != nil {
		t.Fatalf("list config: %v", err)
	}
	defer rows.Close()
	banned := map[string]bool{
		"wechat_app_secret": true, "wechat_app_id": true,
		"smtp_pass": true, "smtp_user": true, "smtp_host": true,
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if banned[key] {
			t.Errorf("secret %q must not live in system_config", key)
		}
	}
}
