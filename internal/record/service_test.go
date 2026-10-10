package record

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/lobby"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

const serviceManifest = `{
  "gameId": "demo-game",
  "name": "演示象棋",
  "version": "1.0.0",
  "entry": "index.html",
  "modes": [{"id":"standard","name":"标准","minPlayers":2,"maxPlayers":4}]
}`

type serviceHarness struct {
	service *Service
	records *Repository
	rooms   *lobby.Repository
	users   *auth.Repository
	games   *game.Repository
}

func newServiceHarness(t *testing.T) *serviceHarness {
	t.Helper()
	db := store.NewTestDB(t)

	users := auth.NewRepository(db.DB, 4, 8)
	games := game.NewRepository(db.DB)
	rooms := lobby.NewRepository(db.DB, 24, 10, 4)
	records := NewRepository(db.DB)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	uploader, err := users.EnsureSuperAdmin(t.Context(), "admin@example.com", "admin-password")
	if err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	manifest, err := game.ParseManifest([]byte(serviceManifest))
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if _, _, err := games.SaveVersion(t.Context(), game.Extraction{
		Manifest: manifest, TotalSize: 1024, Hash: "hash", FileCount: 3,
	}, "games/demo-game/1.0.0", uploader.ID); err != nil {
		t.Fatalf("seed version: %v", err)
	}
	if _, err := games.Publish(t.Context(), "demo-game", "1.0.0"); err != nil {
		t.Fatalf("publish: %v", err)
	}

	return &serviceHarness{
		service: NewService(records, rooms, games, logger),
		records: records,
		rooms:   rooms,
		users:   users,
		games:   games,
	}
}

func (h *serviceHarness) user(t *testing.T, email, name string) auth.User {
	t.Helper()
	user, err := h.users.RegisterWithPassword(t.Context(), email, name, "user-password", name)
	if err != nil {
		t.Fatalf("register %s: %v", email, err)
	}
	return user
}

func userOccupant(user auth.User) lobby.Occupant {
	id := user.ID
	return lobby.Occupant{
		Key:    "u:" + itoa(id),
		UserID: &id,
		Name:   user.PublicNickname(),
	}
}

func guestOccupant(session, name string) lobby.Occupant {
	value := session
	return lobby.Occupant{
		Key:       "g:" + session,
		SessionID: &value,
		Name:      name,
		IsGuest:   true,
	}
}

func itoa(value uint64) string {
	if value == 0 {
		return "0"
	}
	digits := [20]byte{}
	position := len(digits)
	for value > 0 {
		position--
		digits[position] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[position:])
}

// startedRoom builds a live two-seat match ready to be settled.
func (h *serviceHarness) startedRoom(t *testing.T, host, guest lobby.Occupant) lobby.Room {
	t.Helper()
	room, err := h.rooms.Create(t.Context(), lobby.CreateRequest{
		GameID: "demo-game", GameVersion: "1.0.0", Mode: "standard",
		MaxPlayers: 2, Owner: host,
	})
	if err != nil {
		t.Fatalf("create room: %v", err)
	}
	if _, err := h.rooms.Join(t.Context(), room.ID, guest, "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	started, err := h.rooms.Start(t.Context(), room.ID, host, 2)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return started
}

func TestServiceSettlesFromRoomSeats(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host@example.com", "玩家1")
	guestUser := harness.user(t, "guest@example.com", "玩家2")
	host := userOccupant(hostUser)
	guest := userOccupant(guestUser)
	room := harness.startedRoom(t, host, guest)

	result := map[string]any{
		"winnerSeat":      float64(0),
		"winnerName":      "玩家1",
		"round":           float64(14),
		"turnCount":       float64(28),
		"durationSeconds": float64(900),
		"players": []any{
			map[string]any{"seat": float64(0), "nickname": "玩家1", "finalScore": float64(120), "placement": float64(1)},
			map[string]any{"seat": float64(1), "nickname": "玩家2", "finalScore": float64(95), "placement": float64(2)},
		},
	}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("record match: %v", err)
	}

	hostPage, err := harness.records.ListForAccount(t.Context(), hostUser.ID, "", 1, 20)
	if err != nil {
		t.Fatalf("list host: %v", err)
	}
	if hostPage.Total != 1 {
		t.Fatalf("host records = %d, want 1", hostPage.Total)
	}
	hostRecord := hostPage.Records[0]
	if hostRecord.Outcome != OutcomeWin {
		t.Fatalf("host outcome = %q, want win", hostRecord.Outcome)
	}
	if hostRecord.PlayerScore == nil || *hostRecord.PlayerScore != 120 {
		t.Fatalf("host score = %#v", hostRecord.PlayerScore)
	}
	if hostRecord.TurnCount != 28 || hostRecord.DurationSeconds != 900 {
		t.Fatalf("metrics = turns %d duration %d", hostRecord.TurnCount, hostRecord.DurationSeconds)
	}
	if hostRecord.ResultText == "" {
		t.Fatal("service must cache readable text at settlement time")
	}
	if hostRecord.RoomID == nil || *hostRecord.RoomID != room.ID {
		t.Fatalf("room link = %#v", hostRecord.RoomID)
	}

	guestPage, err := harness.records.ListForAccount(t.Context(), guestUser.ID, "", 1, 20)
	if err != nil {
		t.Fatalf("list guest: %v", err)
	}
	if guestPage.Total != 1 || guestPage.Records[0].Outcome != OutcomeLoss {
		t.Fatalf("loser record = %#v", guestPage.Records)
	}
}

func TestServiceSkipsGuestSeats(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host2@example.com", "玩家1")
	host := userOccupant(hostUser)
	visitor := guestOccupant("sess-1", "游客-1")
	room := harness.startedRoom(t, host, visitor)

	result := map[string]any{
		"winnerName": "游客-1",
		"players": []any{
			map[string]any{"seat": float64(0), "nickname": "玩家1", "finalScore": float64(40)},
			map[string]any{"seat": float64(1), "nickname": "游客-1", "finalScore": float64(90)},
		},
	}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("record: %v", err)
	}

	hostPage, _ := harness.records.ListForAccount(t.Context(), hostUser.ID, "", 1, 20)
	if hostPage.Total != 1 {
		t.Fatalf("registered player must still be recorded: %d", hostPage.Total)
	}
	if hostPage.Records[0].Outcome != OutcomeLoss {
		t.Fatalf("outcome = %q", hostPage.Records[0].Outcome)
	}

	roomRecords, err := harness.records.ListForRoom(t.Context(), room.ID)
	if err != nil {
		t.Fatalf("room records: %v", err)
	}
	if len(roomRecords) != 1 {
		t.Fatalf("room rows = %d, want 1 (guest excluded)", len(roomRecords))
	}
}

// A non-host report must not create records on its own; it only feeds the
// cross-check. Otherwise any client could invent a match.
func TestOnlyHostReportTriggersTheWrite(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host3@example.com", "玩家1")
	guestUser := harness.user(t, "guest3@example.com", "玩家2")
	host := userOccupant(hostUser)
	guest := userOccupant(guestUser)
	room := harness.startedRoom(t, host, guest)

	result := map[string]any{"winnerSeat": float64(1), "winnerName": "玩家2"}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 1, guest.Key, result); err != nil {
		t.Fatalf("guest report: %v", err)
	}
	page, _ := harness.records.ListForAccount(t.Context(), guestUser.ID, "", 1, 20)
	if page.Total != 0 {
		t.Fatalf("a non-host report wrote %d records", page.Total)
	}

	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("host report: %v", err)
	}
	page, _ = harness.records.ListForAccount(t.Context(), guestUser.ID, "", 1, 20)
	if page.Total != 1 {
		t.Fatalf("host report should settle the match, got %d records", page.Total)
	}
	if !page.Records[0].Verified {
		t.Fatal("matching host and guest reports must verify the record")
	}
}

func TestDisagreeingReportsProduceDisputedRecords(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host4@example.com", "玩家1")
	guestUser := harness.user(t, "guest4@example.com", "玩家2")
	host := userOccupant(hostUser)
	guest := userOccupant(guestUser)
	room := harness.startedRoom(t, host, guest)

	// The guest claims a different winner than the host will report.
	if err := harness.service.RecordMatch(context.Background(), room.ID, 1, guest.Key,
		map[string]any{"winnerSeat": float64(1), "winnerName": "玩家2"}); err != nil {
		t.Fatalf("guest report: %v", err)
	}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key,
		map[string]any{"winnerSeat": float64(0), "winnerName": "玩家1"}); err != nil {
		t.Fatalf("host report: %v", err)
	}

	page, _ := harness.records.ListForAccount(t.Context(), hostUser.ID, "", 1, 20)
	if page.Total != 1 {
		t.Fatalf("records = %d", page.Total)
	}
	record := page.Records[0]
	if !record.Disputed || record.Verified {
		t.Fatalf("flags = disputed:%v verified:%v", record.Disputed, record.Verified)
	}

	stats, err := harness.records.StatsFor(t.Context(), hostUser.ID, "")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.TotalGames != 0 {
		t.Fatal("disputed matches must not count towards statistics")
	}
}

func TestDrawIsRecordedForEveryone(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host5@example.com", "玩家1")
	guestUser := harness.user(t, "guest5@example.com", "玩家2")
	host := userOccupant(hostUser)
	guest := userOccupant(guestUser)
	room := harness.startedRoom(t, host, guest)

	result := map[string]any{"draw": true, "round": float64(30)}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("record: %v", err)
	}
	for _, user := range []auth.User{hostUser, guestUser} {
		page, _ := harness.records.ListForAccount(t.Context(), user.ID, "", 1, 20)
		if page.Total != 1 || page.Records[0].Outcome != OutcomeDraw {
			t.Fatalf("%s outcome = %#v", user.Username, page.Records)
		}
	}
	stats, _ := harness.records.StatsFor(t.Context(), hostUser.ID, "")
	if stats.Draws != 1 || stats.Wins != 0 {
		t.Fatalf("stats = %#v", stats)
	}
}

func TestOutcomeFallsBackToPlacementAndNames(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host6@example.com", "玩家1")
	guestUser := harness.user(t, "guest6@example.com", "玩家2")
	host := userOccupant(hostUser)
	guest := userOccupant(guestUser)
	room := harness.startedRoom(t, host, guest)

	// No winnerSeat at all: placement and nickname matching must carry it.
	result := map[string]any{
		"players": []any{
			map[string]any{"nickname": "玩家2", "placement": float64(1), "finalScore": float64(10)},
			map[string]any{"nickname": "玩家1", "placement": float64(2), "finalScore": float64(5)},
		},
	}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("record: %v", err)
	}

	guestPage, _ := harness.records.ListForAccount(t.Context(), guestUser.ID, "", 1, 20)
	if guestPage.Records[0].Outcome != OutcomeWin {
		t.Fatalf("placement winner outcome = %q", guestPage.Records[0].Outcome)
	}
	if guestPage.Records[0].PlayerRank == nil || *guestPage.Records[0].PlayerRank != 1 {
		t.Fatalf("rank = %#v", guestPage.Records[0].PlayerRank)
	}
	hostPage, _ := harness.records.ListForAccount(t.Context(), hostUser.ID, "", 1, 20)
	if hostPage.Records[0].Outcome != OutcomeLoss {
		t.Fatalf("host outcome = %q", hostPage.Records[0].Outcome)
	}
}

func TestSpectatorsAreNeverRecorded(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host7@example.com", "玩家1")
	guestUser := harness.user(t, "guest7@example.com", "玩家2")
	watcherUser := harness.user(t, "watch7@example.com", "围观者")
	host := userOccupant(hostUser)
	guest := userOccupant(guestUser)
	room := harness.startedRoom(t, host, guest)

	if _, err := harness.rooms.Join(t.Context(), room.ID, userOccupant(watcherUser), "", true); err != nil {
		t.Fatalf("spectator join: %v", err)
	}
	result := map[string]any{"winnerSeat": float64(0), "winnerName": "玩家1"}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("record: %v", err)
	}
	page, _ := harness.records.ListForAccount(t.Context(), watcherUser.ID, "", 1, 20)
	if page.Total != 0 {
		t.Fatalf("spectator got %d records", page.Total)
	}
}

func TestRestartCreatesASeparateMatch(t *testing.T) {
	harness := newServiceHarness(t)
	hostUser := harness.user(t, "host8@example.com", "玩家1")
	guestUser := harness.user(t, "guest8@example.com", "玩家2")
	host := userOccupant(hostUser)
	guest := userOccupant(guestUser)
	room := harness.startedRoom(t, host, guest)

	result := map[string]any{"winnerSeat": float64(0), "winnerName": "玩家1"}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("first record: %v", err)
	}
	if _, err := harness.rooms.Finish(t.Context(), room.ID); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if _, err := harness.rooms.Restart(t.Context(), room.ID, host); err != nil {
		t.Fatalf("restart: %v", err)
	}
	// A restart must start a fresh match id, otherwise the second game would be
	// silently swallowed by the per-match unique key.
	time.Sleep(5 * time.Millisecond)
	if _, err := harness.rooms.Start(t.Context(), room.ID, host, 2); err != nil {
		t.Fatalf("second start: %v", err)
	}
	if err := harness.service.RecordMatch(context.Background(), room.ID, 0, host.Key, result); err != nil {
		t.Fatalf("second record: %v", err)
	}

	page, _ := harness.records.ListForAccount(t.Context(), hostUser.ID, "", 1, 20)
	if page.Total != 2 {
		t.Fatalf("records after a rematch = %d, want 2", page.Total)
	}
}

func TestRecordMatchRejectsUnknownRoom(t *testing.T) {
	harness := newServiceHarness(t)
	err := harness.service.RecordMatch(context.Background(), "no-such-room", 0, "u:1",
		map[string]any{"winnerName": "x"})
	if err == nil {
		t.Fatal("settling an unknown room must fail")
	}
}
