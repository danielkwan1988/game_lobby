package lobby

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

type harness struct {
	server  *httptest.Server
	users   *auth.Repository
	signer  *auth.Signer
	rooms   *Repository
	games   *game.Repository
	hub     *relay.Hub
	cfg     config.Config
	handler *Handler
	db      *store.DB
}

const testManifest = `{
  "gameId": "demo-game",
  "name": "演示游戏",
  "nameEn": "Demo",
  "version": "1.0.0",
  "entry": "index.html",
  "modes": [
    {"id":"standard","name":"标准","minPlayers":2,"maxPlayers":2,
     "configSchema":{"boardSize":{"type":"number","label":"棋盘","default":9,"min":5,"max":19}}},
    {"id":"party","name":"聚会","minPlayers":2,"maxPlayers":4}
  ]
}`

func newHarness(t *testing.T) *harness { return newHarnessVerbose(t, false) }

func newHarnessVerbose(t *testing.T, verbose bool) *harness {
	t.Helper()
	db := store.NewTestDB(t)

	cfg := config.Default()
	cfg.Security.JWTSecret = "test-secret"
	cfg.Security.BcryptCost = 4
	cfg.Room.MaxRoomsPerUser = 5
	cfg.Room.MaxPlayersPerRoom = 8
	cfg.Storage.LocalPath = t.TempDir()

	users := auth.NewRepository(db.DB, 4, 8)
	signer, err := auth.NewSigner(cfg.Security.JWTSecret, time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	games := game.NewRepository(db.DB)
	rooms := NewRepository(db.DB, cfg.Room.IdleTimeoutHours, cfg.Room.MaxRoomsPerUser, 4)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if verbose {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	hub := relay.NewHub(logger, nil)

	// Seed a published game so rooms can be created against it.
	uploader, err := users.EnsureSuperAdmin(t.Context(), "uploader@example.com", "uploader-password")
	if err != nil {
		t.Fatalf("seed uploader: %v", err)
	}
	manifest, err := game.ParseManifest([]byte(testManifest))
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

	mux := http.NewServeMux()
	handler := NewHandler(rooms, games, hub, cfg, logger)
	handler.Register(mux)
	middleware := auth.NewMiddleware(signer, users)
	server := httptest.NewServer(middleware.Resolve(mux))
	t.Cleanup(func() { server.Close(); handler.Shutdown() })

	return &harness{server: server, users: users, signer: signer, rooms: rooms, games: games, hub: hub, cfg: cfg, handler: handler, db: db}
}

func (h *harness) userToken(t *testing.T, email, username string) string {
	t.Helper()
	user, err := h.users.RegisterWithPassword(t.Context(), email, username, "user-password", username)
	if err != nil {
		t.Fatalf("register %s: %v", email, err)
	}
	token, _, err := h.signer.SignUser(user.ID, user.Username, user.PublicNickname(),
		user.AvatarURL, user.Role, user.IsDeveloper)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return token
}

func (h *harness) guestToken(t *testing.T, nickname string) string {
	t.Helper()
	session, err := h.users.CreateGuestSession(t.Context(), nickname, "", time.Hour)
	if err != nil {
		t.Fatalf("guest: %v", err)
	}
	token, _, err := h.signer.SignGuest(session.SessionID, session.Nickname, session.AvatarURL)
	if err != nil {
		t.Fatalf("sign guest: %v", err)
	}
	return token
}

func (h *harness) call(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequest(method, h.server.URL+path, reader)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer response.Body.Close()

	decoded := map[string]any{}
	raw, _ := io.ReadAll(response.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	return response.StatusCode, decoded
}

func (h *harness) connect(t *testing.T, token, roomID string) *websocket.Conn {
	t.Helper()
	endpoint := "ws" + strings.TrimPrefix(h.server.URL, "http") + "/ws/relay?room=" + roomID
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	socket, _, err := websocket.DefaultDialer.Dial(endpoint, header)
	if err != nil {
		t.Fatalf("dial relay: %v", err)
	}
	t.Cleanup(func() { socket.Close() })
	return socket
}

func readFrame(t *testing.T, socket *websocket.Conn, kind string) relay.Message {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_ = socket.SetReadDeadline(time.Now().Add(2 * time.Second))
		var message relay.Message
		if err := socket.ReadJSON(&message); err != nil {
			t.Fatalf("read %s: %v", kind, err)
		}
		if message.Type == kind {
			return message
		}
	}
	t.Fatalf("frame %s never arrived", kind)
	return relay.Message{}
}

func errorCode(body map[string]any) string {
	if errBody, ok := body["error"].(map[string]any); ok {
		code, _ := errBody["code"].(string)
		return code
	}
	return ""
}

func TestCreateRoomValidatesAgainstManifest(t *testing.T) {
	harness := newHarness(t)
	token := harness.userToken(t, "owner@example.com", "owner")

	status, body := harness.call(t, "POST", "/api/rooms", token, map[string]any{
		"gameId": "demo-game", "mode": "standard", "config": map[string]any{"boardSize": 11},
	})
	if status != http.StatusOK {
		t.Fatalf("create status = %d body %v", status, body)
	}
	if body["maxPlayers"] != float64(2) {
		t.Fatalf("seats = %v, want 2 from the mode", body["maxPlayers"])
	}
	config, _ := body["config"].(map[string]any)
	if config["boardSize"] != float64(11) {
		t.Fatalf("config = %#v", config)
	}
	viewer, _ := body["viewer"].(map[string]any)
	if isOwner, _ := viewer["isOwner"].(bool); !isOwner {
		t.Fatalf("creator must be the owner: %#v", viewer)
	}

	// Out-of-range config is refused by the lobby, not the game.
	status, body = harness.call(t, "POST", "/api/rooms", token, map[string]any{
		"gameId": "demo-game", "mode": "standard", "config": map[string]any{"boardSize": 99},
	})
	if status != http.StatusBadRequest || errorCode(body) != "config_rejected" {
		t.Fatalf("status = %d error = %q", status, errorCode(body))
	}

	status, body = harness.call(t, "POST", "/api/rooms", token, map[string]any{
		"gameId": "demo-game", "mode": "nope",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("unknown mode status = %d", status)
	}

	status, body = harness.call(t, "POST", "/api/rooms", token, map[string]any{
		"gameId": "demo-game", "mode": "party", "maxPlayers": 9,
	})
	if status != http.StatusBadRequest || errorCode(body) != "seats_rejected" {
		t.Fatalf("seat overflow status = %d error = %q", status, errorCode(body))
	}
}

func TestGuestCreatesJoinsAndDestroysRoom(t *testing.T) {
	harness := newHarness(t)
	ownerToken := harness.guestToken(t, "游客房主")
	joinerToken := harness.guestToken(t, "游客客人")

	status, room := harness.call(t, "POST", "/api/rooms", ownerToken, map[string]any{
		"gameId": "demo-game", "mode": "standard",
	})
	if status != http.StatusOK {
		t.Fatalf("guest create status = %d body %v", status, room)
	}
	if ownerIsGuest, _ := room["ownerIsGuest"].(bool); !ownerIsGuest {
		t.Fatalf("ownerIsGuest = %v", room["ownerIsGuest"])
	}
	roomID, _ := room["id"].(string)

	status, joined := harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joinerToken, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("guest join status = %d body %v", status, joined)
	}
	if joined["currentPlayers"] != float64(2) {
		t.Fatalf("players = %v", joined["currentPlayers"])
	}

	// A non-owner guest cannot destroy the room.
	status, body := harness.call(t, "DELETE", "/api/rooms/"+roomID, joinerToken, nil)
	if status != http.StatusForbidden || errorCode(body) != "not_owner" {
		t.Fatalf("status = %d error = %q", status, errorCode(body))
	}
	status, _ = harness.call(t, "DELETE", "/api/rooms/"+roomID, ownerToken, nil)
	if status != http.StatusOK {
		t.Fatalf("guest owner destroy status = %d", status)
	}
}

func TestPasswordProtectedJoin(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner2@example.com", "owner2")
	joiner := harness.userToken(t, "joiner2@example.com", "joiner2")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{
		"gameId": "demo-game", "mode": "standard", "password": "secret",
	})
	roomID, _ := room["id"].(string)
	if hasPassword, _ := room["hasPassword"].(bool); !hasPassword {
		t.Fatal("hasPassword must be surfaced to the lobby list")
	}

	status, body := harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{"password": "wrong"})
	if status != http.StatusForbidden || errorCode(body) != "wrong_password" {
		t.Fatalf("status = %d error = %q", status, errorCode(body))
	}
	status, _ = harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{"password": "secret"})
	if status != http.StatusOK {
		t.Fatalf("correct password status = %d", status)
	}
}

func TestRoomListAndMineAndByCode(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner3@example.com", "owner3")
	other := harness.userToken(t, "other3@example.com", "other3")

	_, first := harness.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	harness.call(t, "POST", "/api/rooms", other, map[string]any{"gameId": "demo-game", "mode": "party"})
	code, _ := first["code"].(string)

	status, listed := harness.call(t, "GET", "/api/rooms?gameId=demo-game", "", nil)
	if status != http.StatusOK || listed["total"] != float64(2) {
		t.Fatalf("list = %d %v", status, listed)
	}

	status, mine := harness.call(t, "GET", "/api/rooms/mine", owner, nil)
	if status != http.StatusOK {
		t.Fatalf("mine status = %d", status)
	}
	rooms, _ := mine["rooms"].([]any)
	if len(rooms) != 1 {
		t.Fatalf("owned rooms = %d, want 1", len(rooms))
	}

	status, found := harness.call(t, "GET", "/api/rooms/by-code/"+strings.ToLower(code), "", nil)
	if status != http.StatusOK || found["id"] != first["id"] {
		t.Fatalf("by-code lookup = %d %v", status, found)
	}
}

func TestStartRequiresOwnerAndQuorum(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner4@example.com", "owner4")
	joiner := harness.userToken(t, "joiner4@example.com", "joiner4")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	roomID, _ := room["id"].(string)

	status, body := harness.call(t, "POST", "/api/rooms/"+roomID+"/start", owner, nil)
	if status != http.StatusConflict || errorCode(body) != "not_enough_players" {
		t.Fatalf("status = %d error = %q", status, errorCode(body))
	}
	harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{})

	status, body = harness.call(t, "POST", "/api/rooms/"+roomID+"/start", joiner, nil)
	if status != http.StatusForbidden || errorCode(body) != "not_owner" {
		t.Fatalf("non-owner start = %d error = %q", status, errorCode(body))
	}

	status, started := harness.call(t, "POST", "/api/rooms/"+roomID+"/start", owner, nil)
	if status != http.StatusOK {
		t.Fatalf("start status = %d body %v", status, started)
	}
	if started["status"] != "playing" {
		t.Fatalf("status = %v", started["status"])
	}
	entry, _ := started["entryUrl"].(string)
	if entry != "/games/demo-game/1.0.0/index.html" {
		t.Fatalf("entryUrl = %q", entry)
	}
}

func TestRelayDeliversActionsBetweenSeats(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner5@example.com", "owner5")
	joiner := harness.userToken(t, "joiner5@example.com", "joiner5")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	roomID, _ := room["id"].(string)
	harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{})
	harness.call(t, "POST", "/api/rooms/"+roomID+"/start", owner, nil)

	hostSocket := harness.connect(t, owner, roomID)
	welcome := readFrame(t, hostSocket, relay.TypeWelcome)
	if welcome.Seat == nil || *welcome.Seat != 0 {
		t.Fatalf("host seat = %#v", welcome.Seat)
	}

	guestSocket := harness.connect(t, joiner, roomID)
	guestWelcome := readFrame(t, guestSocket, relay.TypeWelcome)
	if guestWelcome.Seat == nil || *guestWelcome.Seat != 1 {
		t.Fatalf("guest seat = %#v", guestWelcome.Seat)
	}

	// Host publishes authoritative state; the guest must receive it.
	if err := hostSocket.WriteJSON(relay.Message{
		Type:  relay.TypeState,
		State: json.RawMessage(`{"phase":"battle","round":1}`),
		Meta:  json.RawMessage(`{"undoable":true}`),
	}); err != nil {
		t.Fatalf("host state: %v", err)
	}
	state := readFrame(t, guestSocket, relay.TypeState)
	var decoded map[string]any
	if err := json.Unmarshal(state.State, &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded["phase"] != "battle" {
		t.Fatalf("state = %#v", decoded)
	}

	// Guest action must land on the host.
	if err := guestSocket.WriteJSON(relay.Message{
		Type: relay.TypeAction, Payload: json.RawMessage(`{"type":"move","q":2}`),
	}); err != nil {
		t.Fatalf("guest action: %v", err)
	}
	action := readFrame(t, hostSocket, relay.TypeAction)
	if action.Seat == nil || *action.Seat != 1 {
		t.Fatalf("action seat = %#v", action.Seat)
	}
	if !bytes.Contains(action.Payload, []byte(`"move"`)) {
		t.Fatalf("payload = %s", action.Payload)
	}
}

func TestRelayRestoresStateOnReconnect(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner6@example.com", "owner6")
	joiner := harness.userToken(t, "joiner6@example.com", "joiner6")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	roomID, _ := room["id"].(string)
	harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{})
	harness.call(t, "POST", "/api/rooms/"+roomID+"/start", owner, nil)

	hostSocket := harness.connect(t, owner, roomID)
	readFrame(t, hostSocket, relay.TypeWelcome)
	guestSocket := harness.connect(t, joiner, roomID)
	readFrame(t, guestSocket, relay.TypeWelcome)

	if err := hostSocket.WriteJSON(relay.Message{
		Type: relay.TypeState, State: json.RawMessage(`{"phase":"battle","round":7}`),
	}); err != nil {
		t.Fatalf("state: %v", err)
	}
	readFrame(t, guestSocket, relay.TypeState)

	// Simulate the guest dropping and coming back.
	guestSocket.Close()
	time.Sleep(150 * time.Millisecond)

	rejoined := harness.connect(t, joiner, roomID)
	readFrame(t, rejoined, relay.TypeWelcome)
	restored := readFrame(t, rejoined, relay.TypeState)
	var decoded map[string]any
	if err := json.Unmarshal(restored.State, &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded["round"] != float64(7) {
		t.Fatalf("reconnecting player did not get the live board: %#v", decoded)
	}
}

func TestRelayTellsGuestWhenHostIsOffline(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner7@example.com", "owner7")
	joiner := harness.userToken(t, "joiner7@example.com", "joiner7")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	roomID, _ := room["id"].(string)
	harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{})
	harness.call(t, "POST", "/api/rooms/"+roomID+"/start", owner, nil)

	hostSocket := harness.connect(t, owner, roomID)
	readFrame(t, hostSocket, relay.TypeWelcome)
	guestSocket := harness.connect(t, joiner, roomID)
	readFrame(t, guestSocket, relay.TypeWelcome)

	hostSocket.Close()
	readFrame(t, guestSocket, relay.TypeHostLeft)

	if err := guestSocket.WriteJSON(relay.Message{
		Type: relay.TypeAction, Payload: json.RawMessage(`{"type":"undo"}`),
	}); err != nil {
		t.Fatalf("action: %v", err)
	}
	failure := readFrame(t, guestSocket, relay.TypeError)
	if failure.Code != "host_offline" {
		t.Fatalf("error code = %q, want host_offline", failure.Code)
	}
}

func TestDestroyEvictsLiveSockets(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner8@example.com", "owner8")
	joiner := harness.userToken(t, "joiner8@example.com", "joiner8")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	roomID, _ := room["id"].(string)
	harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{})

	hostSocket := harness.connect(t, owner, roomID)
	readFrame(t, hostSocket, relay.TypeWelcome)
	guestSocket := harness.connect(t, joiner, roomID)
	readFrame(t, guestSocket, relay.TypeWelcome)

	status, _ := harness.call(t, "DELETE", "/api/rooms/"+roomID, owner, nil)
	if status != http.StatusOK {
		t.Fatalf("destroy status = %d", status)
	}
	closure := readFrame(t, guestSocket, relay.TypeClosed)
	if closure.Note == "" {
		t.Fatal("closure note missing")
	}
}

func TestRestartAfterFinish(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner9@example.com", "owner9")
	joiner := harness.userToken(t, "joiner9@example.com", "joiner9")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	roomID, _ := room["id"].(string)
	harness.call(t, "POST", "/api/rooms/"+roomID+"/join", joiner, map[string]any{})
	harness.call(t, "POST", "/api/rooms/"+roomID+"/start", owner, nil)

	if _, err := harness.rooms.Finish(t.Context(), roomID); err != nil {
		t.Fatalf("finish: %v", err)
	}
	status, body := harness.call(t, "POST", "/api/rooms/"+roomID+"/restart", joiner, nil)
	if status != http.StatusForbidden {
		t.Fatalf("non-owner restart = %d", status)
	}
	status, restarted := harness.call(t, "POST", "/api/rooms/"+roomID+"/restart", owner, nil)
	if status != http.StatusOK {
		t.Fatalf("restart status = %d body %v", status, body)
	}
	if restarted["status"] != "waiting" || restarted["currentPlayers"] != float64(2) {
		t.Fatalf("restarted room = %v", restarted)
	}
}

func TestAnonymousCannotCreateOrJoin(t *testing.T) {
	harness := newHarness(t)
	status, _ := harness.call(t, "POST", "/api/rooms", "", map[string]any{"gameId": "demo-game", "mode": "standard"})
	if status != http.StatusUnauthorized {
		t.Fatalf("anonymous create = %d, want 401", status)
	}
	status, _ = harness.call(t, "GET", "/api/rooms/mine", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("anonymous mine = %d, want 401", status)
	}
}

func TestNonAdminRoomKeepsJoinersSeatedBeforeFull(t *testing.T) {
	harness := newHarness(t)
	owner := harness.userToken(t, "owner11@example.com", "owner11")
	second := harness.userToken(t, "joiner11@example.com", "joiner11")
	third := harness.guestToken(t, "游客第三人")

	_, room := harness.call(t, "POST", "/api/rooms", owner, map[string]any{
		"gameId": "demo-game", "mode": "party",
	})
	roomID, _ := room["id"].(string)
	if maxPlayers, _ := room["maxPlayers"].(float64); maxPlayers != 4 {
		t.Fatalf("maxPlayers = %v, want manifest cap 4", room["maxPlayers"])
	}

	status, joined := harness.call(t, "POST", "/api/rooms/"+roomID+"/join", second, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("second join status = %d body %v", status, joined)
	}
	viewer, _ := joined["viewer"].(map[string]any)
	if viewer["isSpectating"] != false || viewer["seat"] == float64(-1) {
		t.Fatalf("second viewer = %v, want a real seat", viewer)
	}

	status, joined = harness.call(t, "POST", "/api/rooms/"+roomID+"/join", third, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("third join status = %d body %v", status, joined)
	}
	viewer, _ = joined["viewer"].(map[string]any)
	if viewer["isSpectating"] != false || viewer["seat"] == float64(-1) {
		t.Fatalf("third viewer = %v, want a real seat", viewer)
	}

	players, _ := joined["players"].([]any)
	for _, raw := range players {
		player, _ := raw.(map[string]any)
		if player["isSpectator"] == true {
			t.Fatalf("spectator spotted while room not full: %v", player)
		}
	}
}

func TestRoomForUnpublishedGameIsRefused(t *testing.T) {
	harness := newHarness(t)
	token := harness.userToken(t, "owner10@example.com", "owner10")
	if _, err := harness.games.SetStatus(t.Context(), "demo-game", game.StatusMaintenance); err != nil {
		t.Fatalf("set status: %v", err)
	}
	status, body := harness.call(t, "POST", "/api/rooms", token, map[string]any{
		"gameId": "demo-game", "mode": "standard",
	})
	if status != http.StatusConflict || errorCode(body) != "game_unavailable" {
		t.Fatalf("status = %d error = %q", status, errorCode(body))
	}
}
