package lobby

import (
	"context"
	"errors"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

func newRepo(t *testing.T) (*Repository, *store.DB) {
	t.Helper()
	db := store.NewTestDB(t)
	if _, err := db.Exec(`INSERT INTO games (id, name, category, status, min_players, max_players)
		VALUES ('demo-game','演示','board','published',2,4)`); err != nil {
		t.Fatalf("seed game: %v", err)
	}
	for id, name := range map[int]string{1: "玩家1", 2: "玩家2", 3: "玩家3", 4: "玩家4", 5: "玩家5"} {
		if _, err := db.Exec(`INSERT INTO users (id, username, nickname) VALUES (?, ?, ?)`,
			id, name, name); err != nil {
			t.Fatalf("seed user %d: %v", id, err)
		}
	}
	return NewRepository(db.DB, 24, 3, 4), db
}

func userOccupant(id uint64, name string) Occupant {
	value := id
	return Occupant{Key: "u:" + itoa(id), UserID: &value, Name: name, Avatar: "/a.png"}
}

func guestOccupant(session, name string) Occupant {
	value := session
	return Occupant{Key: "g:" + session, SessionID: &value, Name: name, Avatar: "/guest.png", IsGuest: true}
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

func createRoom(t *testing.T, repo *Repository, owner Occupant, password string, seats int) Room {
	t.Helper()
	room, err := repo.Create(context.Background(), CreateRequest{
		GameID:      "demo-game",
		GameVersion: "1.0.0",
		Name:        "测试房间",
		Mode:        "standard",
		Password:    password,
		MaxPlayers:  seats,
		Config:      map[string]any{"boardSize": float64(9)},
		Owner:       owner,
	})
	if err != nil {
		t.Fatalf("create room: %v", err)
	}
	return room
}

func TestCreateSeatsOwnerAtSeatZero(t *testing.T) {
	repo, _ := newRepo(t)
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 4)

	if room.Status != StatusWaiting || room.CurrentPlayers != 1 {
		t.Fatalf("room = %#v", room)
	}
	if len(room.Code) != 4 {
		t.Fatalf("code = %q, want 4 characters", room.Code)
	}
	if len(room.Players) != 1 || room.Players[0].SeatIndex != 0 || !room.Players[0].IsOwner {
		t.Fatalf("owner seating wrong: %#v", room.Players)
	}
	if room.HasPassword {
		t.Fatal("room without a password must not report one")
	}
	if room.Config["boardSize"] != float64(9) {
		t.Fatalf("config = %#v", room.Config)
	}
	if room.ExpiresAt == nil {
		t.Fatal("idle expiry must be scheduled at creation")
	}
}

func TestGuestCanOwnARoom(t *testing.T) {
	repo, _ := newRepo(t)
	guest := guestOccupant("sess-1", "游客-1")
	room := createRoom(t, repo, guest, "", 2)

	if !room.OwnerIsGuest || room.OwnerID != nil {
		t.Fatalf("guest room must keep owner_id NULL: %#v", room)
	}
	if room.OwnerSessionID == nil || *room.OwnerSessionID != "sess-1" {
		t.Fatalf("owner session = %#v", room.OwnerSessionID)
	}
	if !room.OwnedBy(guest) {
		t.Fatal("guest owner must be recognised")
	}
	if room.OwnedBy(userOccupant(1, "玩家1")) {
		t.Fatal("a registered user must not be mistaken for the guest owner")
	}
	if !room.Players[0].IsOwner {
		t.Fatal("guest owner flag missing on the seat")
	}
}

func TestJoinFillsLowestFreeSeatThenSpectates(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 2)

	joined, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true)
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	if joined.CurrentPlayers != 2 {
		t.Fatalf("players = %d, want 2", joined.CurrentPlayers)
	}
	seats := map[int]string{}
	for _, player := range joined.Players {
		seats[player.SeatIndex] = player.Name
	}
	if seats[0] != "玩家1" || seats[1] != "玩家2" {
		t.Fatalf("seating = %#v", seats)
	}

	spectating, err := repo.Join(ctx, room.ID, userOccupant(3, "玩家3"), "", true)
	if err != nil {
		t.Fatalf("spectator join: %v", err)
	}
	if spectating.CurrentPlayers != 2 {
		t.Fatalf("spectators must not inflate the player count: %d", spectating.CurrentPlayers)
	}
	var spectators int
	for _, player := range spectating.Players {
		if player.IsSpectator {
			spectators++
			if player.SeatIndex >= 0 {
				t.Fatalf("spectator seat index should be negative, got %d", player.SeatIndex)
			}
		}
	}
	if spectators != 1 {
		t.Fatalf("spectators = %d, want 1", spectators)
	}
}

func TestJoinRejectsFullRoomWhenSpectatingDisallowed(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 2)
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	if _, err := repo.Join(ctx, room.ID, userOccupant(3, "玩家3"), "", false); !errors.Is(err, ErrRoomFull) {
		t.Fatalf("err = %v, want ErrRoomFull", err)
	}
}

func TestJoinIsIdempotentForTheSameOccupant(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 4)

	first, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true)
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	second, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true)
	if err != nil {
		t.Fatalf("rejoin: %v", err)
	}
	if first.CurrentPlayers != 2 || second.CurrentPlayers != 2 {
		t.Fatalf("duplicate join inflated the room: %d/%d", first.CurrentPlayers, second.CurrentPlayers)
	}
}

func TestPasswordProtection(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "secret", 4)

	if !room.HasPassword {
		t.Fatal("hasPassword must be reported")
	}
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "wrong", true); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("err = %v, want ErrWrongPassword", err)
	}
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "secret", true); err != nil {
		t.Fatalf("correct password rejected: %v", err)
	}
}

func TestPasswordIsHashedNotStoredPlain(t *testing.T) {
	repo, db := newRepo(t)
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "secret", 4)

	var hash string
	if err := db.QueryRow(`SELECT password_hash FROM rooms WHERE id = ?`, room.ID).Scan(&hash); err != nil {
		t.Fatalf("read hash: %v", err)
	}
	if hash == "secret" || len(hash) < 20 {
		t.Fatalf("room password not hashed: %q", hash)
	}
}

func TestOwnerReclaimsSeatWithoutPassword(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner := userOccupant(1, "玩家1")
	room := createRoom(t, repo, owner, "secret", 4)

	if _, err := repo.Leave(ctx, room.ID, owner); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if _, err := repo.Join(ctx, room.ID, owner, "", true); err != nil {
		t.Fatalf("owner must rejoin their own locked room: %v", err)
	}
}

func TestMidMatchLeaverRejoinsAsPlayer(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 4)
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	if _, err := repo.Start(ctx, room.ID, userOccupant(1, "玩家1"), 2); err != nil {
		t.Fatalf("start: %v", err)
	}

	// 玩家2在对局中退出：席位保留（不是删除），重进后必须恢复原席位。
	if _, err := repo.Leave(ctx, room.ID, userOccupant(2, "玩家2")); err != nil {
		t.Fatalf("leave: %v", err)
	}
	back, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true)
	if err != nil {
		t.Fatalf("rejoin: %v", err)
	}
	for _, player := range back.Players {
		if player.OccupantKey == "u:2" {
			if player.IsSpectator || player.SeatIndex != 1 {
				t.Fatalf("leaver must keep seat 1 as a player: %#v", player)
			}
		}
	}
}

func TestLeaveFreesTheSeatForReuse(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 2)
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	left, err := repo.Leave(ctx, room.ID, userOccupant(2, "玩家2"))
	if err != nil {
		t.Fatalf("leave: %v", err)
	}
	if left.CurrentPlayers != 1 {
		t.Fatalf("players = %d, want 1", left.CurrentPlayers)
	}
	rejoined, err := repo.Join(ctx, room.ID, userOccupant(3, "玩家3"), "", false)
	if err != nil {
		t.Fatalf("new player could not take the freed seat: %v", err)
	}
	for _, player := range rejoined.Players {
		if player.Name == "玩家3" && player.SeatIndex != 1 {
			t.Fatalf("freed seat not reused: %#v", player)
		}
	}
}

func TestDestroyRequiresOwnership(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 4)

	if err := repo.Destroy(ctx, room.ID, userOccupant(2, "玩家2"), "manual"); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("err = %v, want ErrNotOwner", err)
	}
	if err := repo.Destroy(ctx, room.ID, userOccupant(1, "玩家1"), "manual"); err != nil {
		t.Fatalf("owner destroy: %v", err)
	}
	destroyed, err := repo.Find(ctx, room.ID)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if destroyed.Status != StatusDestroyed {
		t.Fatalf("status = %q", destroyed.Status)
	}
	if _, err := repo.Join(ctx, room.ID, userOccupant(3, "玩家3"), "", true); !errors.Is(err, ErrRoomClosed) {
		t.Fatalf("err = %v, want ErrRoomClosed", err)
	}
}

func TestGuestOwnerCanDestroyOwnRoom(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	guest := guestOccupant("sess-1", "游客-1")
	room := createRoom(t, repo, guest, "", 2)

	if err := repo.Destroy(ctx, room.ID, guestOccupant("sess-2", "游客-2"), "manual"); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("another guest must not destroy the room: %v", err)
	}
	if err := repo.Destroy(ctx, room.ID, guest, "manual"); err != nil {
		t.Fatalf("guest owner destroy: %v", err)
	}
}

func TestStartRequiresOwnerAndEnoughPlayers(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner := userOccupant(1, "玩家1")
	room := createRoom(t, repo, owner, "", 2)

	if _, err := repo.Start(ctx, room.ID, userOccupant(2, "玩家2"), 2); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("err = %v, want ErrNotOwner", err)
	}
	if _, err := repo.Start(ctx, room.ID, owner, 2); !errors.Is(err, ErrNotEnoughPlayer) {
		t.Fatalf("err = %v, want ErrNotEnoughPlayer", err)
	}
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	started, err := repo.Start(ctx, room.ID, owner, 2)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.Status != StatusPlaying || started.StartedAt == nil {
		t.Fatalf("room = %#v", started)
	}
	for _, player := range started.Players {
		if !player.IsSpectator && player.Status != "playing" {
			t.Fatalf("player %s status = %q", player.Name, player.Status)
		}
	}
}

func TestSpectatorPromotesToPlayerWhenRoomReopens(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	room := createRoom(t, repo, userOccupant(1, "玩家1"), "", 4)

	// Fill the table so the match can start, then let a late joiner in.
	if _, err := repo.Join(ctx, room.ID, userOccupant(3, "玩家3"), "", true); err != nil {
		t.Fatalf("fill join: %v", err)
	}
	if _, err := repo.Start(ctx, room.ID, userOccupant(1, "玩家1"), 2); err != nil {
		t.Fatalf("start: %v", err)
	}
	spectating, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true)
	if err != nil {
		t.Fatalf("late join: %v", err)
	}
	var watcher *Player
	for i := range spectating.Players {
		if spectating.Players[i].OccupantKey == "u:2" {
			watcher = &spectating.Players[i]
		}
	}
	if watcher == nil || !watcher.IsSpectator {
		t.Fatalf("late joiner must spectate a running match: %#v", spectating.Players)
	}

	// Restart returns everyone to the lobby view; the spectator must re-join
	// into a real seat instead of staying stuck.
	if _, err := repo.Restart(ctx, room.ID, userOccupant(1, "玩家1")); err != nil {
		t.Fatalf("restart: %v", err)
	}
	promoted, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true)
	if err != nil {
		t.Fatalf("re-join: %v", err)
	}
	for _, player := range promoted.Players {
		if player.OccupantKey == "u:2" && player.IsSpectator {
			t.Fatalf("spectator stuck after restart: %#v", promoted.Players)
		}
	}
}

func TestJoiningAPlayingRoomLandsAsSpectator(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner := userOccupant(1, "玩家1")
	room := createRoom(t, repo, owner, "", 4)
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	if _, err := repo.Start(ctx, room.ID, owner, 2); err != nil {
		t.Fatalf("start: %v", err)
	}

	late, err := repo.Join(ctx, room.ID, userOccupant(3, "玩家3"), "", true)
	if err != nil {
		t.Fatalf("late join: %v", err)
	}
	for _, player := range late.Players {
		if player.Name == "玩家3" && !player.IsSpectator {
			t.Fatal("a latecomer to a running match must spectate")
		}
	}
}

func TestFinishThenRestartReturnsEveryoneToWaiting(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner := userOccupant(1, "玩家1")
	room := createRoom(t, repo, owner, "", 2)
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	if _, err := repo.Start(ctx, room.ID, owner, 2); err != nil {
		t.Fatalf("start: %v", err)
	}

	finished, err := repo.Finish(ctx, room.ID)
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if finished.Status != StatusFinished || finished.FinishedAt == nil {
		t.Fatalf("room = %#v", finished)
	}

	if _, err := repo.Restart(ctx, room.ID, userOccupant(2, "玩家2")); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("non-owner restart err = %v, want ErrNotOwner", err)
	}
	restarted, err := repo.Restart(ctx, room.ID, owner)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if restarted.Status != StatusWaiting || restarted.StartedAt != nil || restarted.FinishedAt != nil {
		t.Fatalf("restarted room = %#v", restarted)
	}
	if restarted.CurrentPlayers != 2 {
		t.Fatalf("restart must keep the seats: %d", restarted.CurrentPlayers)
	}
	for _, player := range restarted.Players {
		if player.Status != "waiting" {
			t.Fatalf("player %s status = %q", player.Name, player.Status)
		}
	}
}

func TestRoomQuotaPerOwner(t *testing.T) {
	repo, _ := newRepo(t)
	owner := userOccupant(1, "玩家1")
	for index := 0; index < 3; index++ {
		createRoom(t, repo, owner, "", 2)
	}
	_, err := repo.Create(context.Background(), CreateRequest{
		GameID: "demo-game", GameVersion: "1.0.0", Mode: "standard",
		MaxPlayers: 2, Owner: owner,
	})
	if !errors.Is(err, ErrTooManyRooms) {
		t.Fatalf("err = %v, want ErrTooManyRooms", err)
	}
}

func TestGuestQuotaIsTrackedPerSession(t *testing.T) {
	repo, _ := newRepo(t)
	first := guestOccupant("sess-1", "游客-1")
	for index := 0; index < 3; index++ {
		createRoom(t, repo, first, "", 2)
	}
	if _, err := repo.Create(context.Background(), CreateRequest{
		GameID: "demo-game", GameVersion: "1.0.0", Mode: "standard", MaxPlayers: 2, Owner: first,
	}); !errors.Is(err, ErrTooManyRooms) {
		t.Fatalf("err = %v, want ErrTooManyRooms", err)
	}
	// A different guest session keeps its own quota.
	createRoom(t, repo, guestOccupant("sess-2", "游客-2"), "", 2)
}

func TestFindByCodeSkipsDestroyedRooms(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner := userOccupant(1, "玩家1")
	room := createRoom(t, repo, owner, "", 2)

	found, err := repo.FindByCode(ctx, strings_ToLower(room.Code))
	if err != nil {
		t.Fatalf("find by code: %v", err)
	}
	if found.ID != room.ID {
		t.Fatalf("code lookup mismatch")
	}
	if err := repo.Destroy(ctx, room.ID, owner, "manual"); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if _, err := repo.FindByCode(ctx, room.Code); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("err = %v, want ErrRoomNotFound", err)
	}
}

func strings_ToLower(value string) string {
	out := []rune(value)
	for index, symbol := range out {
		if symbol >= 'A' && symbol <= 'Z' {
			out[index] = symbol + 32
		}
	}
	return string(out)
}

func TestListFiltersAndOwnedRooms(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner := userOccupant(1, "玩家1")
	other := userOccupant(2, "玩家2")
	createRoom(t, repo, owner, "", 2)
	createRoom(t, repo, owner, "", 4)
	createRoom(t, repo, other, "", 2)

	total, waiting, err := repo.List(ctx, "demo-game", StatusWaiting, 1, 20)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 3 || len(waiting) != 3 {
		t.Fatalf("waiting rooms = %d/%d", total, len(waiting))
	}

	total, none, err := repo.List(ctx, "other-game", "all", 1, 20)
	if err != nil {
		t.Fatalf("list other: %v", err)
	}
	if total != 0 || len(none) != 0 {
		t.Fatalf("game filter leaked rooms: %d", total)
	}

	mine, err := repo.ListOwned(ctx, owner)
	if err != nil {
		t.Fatalf("list owned: %v", err)
	}
	if len(mine) != 2 {
		t.Fatalf("owned rooms = %d, want 2", len(mine))
	}

	guestRooms, err := repo.ListOwned(ctx, guestOccupant("sess-x", "游客"))
	if err != nil {
		t.Fatalf("list guest owned: %v", err)
	}
	if len(guestRooms) != 0 {
		t.Fatalf("unrelated guest sees %d rooms", len(guestRooms))
	}
}

func TestPurgeExpiredDestroysIdleRooms(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	base := time.Now()
	repo.now = func() time.Time { return base }

	idle := createRoom(t, repo, userOccupant(1, "玩家1"), "", 2)
	active := createRoom(t, repo, userOccupant(2, "玩家2"), "", 2)

	// Jump past the idle window, but keep one room fresh.
	repo.now = func() time.Time { return base.Add(25 * time.Hour) }
	if err := repo.Touch(ctx, active.ID); err != nil {
		t.Fatalf("touch: %v", err)
	}

	expired, err := repo.PurgeExpired(ctx)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if len(expired) != 1 || expired[0] != idle.ID {
		t.Fatalf("expired = %#v, want only the idle room", expired)
	}

	stale, _ := repo.Find(ctx, idle.ID)
	if stale.Status != StatusDestroyed {
		t.Fatalf("idle room status = %q", stale.Status)
	}
	fresh, _ := repo.Find(ctx, active.ID)
	if fresh.Status != StatusWaiting {
		t.Fatalf("touched room was destroyed: %q", fresh.Status)
	}
}

func TestPlayingRoomsExpireWithoutPlayerActions(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	base := time.Now()
	repo.now = func() time.Time { return base }

	owner := userOccupant(1, "玩家1")
	room := createRoom(t, repo, owner, "", 2)
	if _, err := repo.Join(ctx, room.ID, userOccupant(2, "玩家2"), "", true); err != nil {
		t.Fatalf("join: %v", err)
	}
	if _, err := repo.Start(ctx, room.ID, owner, 2); err != nil {
		t.Fatalf("start: %v", err)
	}

	repo.now = func() time.Time { return base.Add(48 * time.Hour) }
	if err := repo.MarkConnection(ctx, room.ID, owner.Key, "playing"); err != nil {
		t.Fatal(err)
	}
	expired, err := repo.PurgeExpired(ctx)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if len(expired) != 1 || expired[0] != room.ID {
		t.Fatalf("an idle running match must expire even if still connected: %#v", expired)
	}
}

func TestMarkConnectionTracksDisconnects(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner := userOccupant(1, "玩家1")
	room := createRoom(t, repo, owner, "", 2)

	if err := repo.MarkConnection(ctx, room.ID, owner.Key, "disconnected"); err != nil {
		t.Fatalf("mark: %v", err)
	}
	refreshed, _ := repo.Find(ctx, room.ID)
	if refreshed.Players[0].Status != "disconnected" {
		t.Fatalf("status = %q", refreshed.Players[0].Status)
	}
	if refreshed.CurrentPlayers != 1 {
		t.Fatalf("a disconnected player keeps their seat: %d", refreshed.CurrentPlayers)
	}
}
