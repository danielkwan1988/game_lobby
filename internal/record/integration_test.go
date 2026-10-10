package record

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/lobby"
	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

type fullStack struct {
	server *httptest.Server
	users  *auth.Repository
	signer *auth.Signer
}

func newFullStack(t *testing.T) *fullStack {
	t.Helper()
	db := store.NewTestDB(t)

	cfg := config.Default()
	cfg.Security.JWTSecret = "test-secret"
	cfg.Security.BcryptCost = 4
	cfg.Storage.LocalPath = t.TempDir()

	users := auth.NewRepository(db.DB, 4, 8)
	signer, err := auth.NewSigner(cfg.Security.JWTSecret, time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	games := game.NewRepository(db.DB)
	rooms := lobby.NewRepository(db.DB, 24, 10, 4)
	records := NewRepository(db.DB)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := relay.NewHub(logger, NewService(records, rooms, games, logger))

	admin, err := users.EnsureSuperAdmin(t.Context(), "admin@example.com", "admin-password")
	if err != nil {
		t.Fatalf("admin: %v", err)
	}
	manifest, err := game.ParseManifest([]byte(serviceManifest))
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if _, _, err := games.SaveVersion(t.Context(), game.Extraction{
		Manifest: manifest, TotalSize: 512, Hash: "hash", FileCount: 2,
	}, "games/demo-game/1.0.0", admin.ID); err != nil {
		t.Fatalf("seed version: %v", err)
	}
	if _, err := games.Publish(t.Context(), "demo-game", "1.0.0"); err != nil {
		t.Fatalf("publish: %v", err)
	}

	mux := http.NewServeMux()
	lobby.NewHandler(rooms, games, hub, cfg, logger).Register(mux)
	NewHandler(records).Register(mux)
	middleware := auth.NewMiddleware(signer, users)
	server := httptest.NewServer(middleware.Resolve(mux))
	t.Cleanup(server.Close)

	return &fullStack{server: server, users: users, signer: signer}
}

func (f *fullStack) token(t *testing.T, email, name string) string {
	t.Helper()
	user, err := f.users.RegisterWithPassword(t.Context(), email, name, "user-password", name)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	token, _, err := f.signer.SignUser(user.ID, user.Username, user.PublicNickname(),
		user.AvatarURL, user.Role, user.IsDeveloper)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return token
}

func (f *fullStack) guestToken(t *testing.T, nickname string) string {
	t.Helper()
	session, err := f.users.CreateGuestSession(t.Context(), nickname, "", time.Hour)
	if err != nil {
		t.Fatalf("guest: %v", err)
	}
	token, _, err := f.signer.SignGuest(session.SessionID, session.Nickname, session.AvatarURL)
	if err != nil {
		t.Fatalf("sign guest: %v", err)
	}
	return token
}

func (f *fullStack) call(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequest(method, f.server.URL+path, reader)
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
	raw, _ := io.ReadAll(response.Body)
	decoded := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	return response.StatusCode, decoded
}

func (f *fullStack) connect(t *testing.T, token, roomID string) *websocket.Conn {
	t.Helper()
	endpoint := "ws" + strings.TrimPrefix(f.server.URL, "http") + "/ws/relay?room=" + roomID
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	socket, _, err := websocket.DefaultDialer.Dial(endpoint, header)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { socket.Close() })
	return socket
}

func waitFor(t *testing.T, socket *websocket.Conn, kind string) relay.Message {
	t.Helper()
	for attempt := 0; attempt < 20; attempt++ {
		_ = socket.SetReadDeadline(time.Now().Add(2 * time.Second))
		var message relay.Message
		if err := socket.ReadJSON(&message); err != nil {
			t.Fatalf("read while waiting for %s: %v", kind, err)
		}
		if message.Type == kind {
			return message
		}
	}
	t.Fatalf("%s never arrived", kind)
	return relay.Message{}
}

// This is the whole point of the phase: finishing a real match over the relay
// must produce records without any client ever calling a record endpoint.
func TestFinishedMatchOverRelayPersistsRecords(t *testing.T) {
	stack := newFullStack(t)
	hostToken := stack.token(t, "host@example.com", "玩家1")
	guestToken := stack.token(t, "rival@example.com", "玩家2")

	_, room := stack.call(t, "POST", "/api/rooms", hostToken, map[string]any{
		"gameId": "demo-game", "mode": "standard", "maxPlayers": 2,
	})
	roomID, _ := room["id"].(string)
	stack.call(t, "POST", "/api/rooms/"+roomID+"/join", guestToken, map[string]any{})
	stack.call(t, "POST", "/api/rooms/"+roomID+"/start", hostToken, nil)

	hostSocket := stack.connect(t, hostToken, roomID)
	waitFor(t, hostSocket, relay.TypeWelcome)
	guestSocket := stack.connect(t, guestToken, roomID)
	waitFor(t, guestSocket, relay.TypeWelcome)

	result := map[string]any{
		"winnerSeat":      0,
		"winnerName":      "玩家1",
		"turnCount":       26,
		"durationSeconds": 720,
		"players": []any{
			map[string]any{"seat": 0, "nickname": "玩家1", "finalScore": 110, "placement": 1},
			map[string]any{"seat": 1, "nickname": "玩家2", "finalScore": 70, "placement": 2},
		},
	}
	raw, _ := json.Marshal(result)
	if err := hostSocket.WriteJSON(relay.Message{Type: relay.TypeGameOver, Payload: raw}); err != nil {
		t.Fatalf("game over: %v", err)
	}
	waitFor(t, hostSocket, relay.TypeRecorded)

	status, mine := stack.call(t, "GET", "/api/records/my", hostToken, nil)
	if status != http.StatusOK {
		t.Fatalf("records status = %d", status)
	}
	if total, _ := mine["total"].(float64); total != 1 {
		t.Fatalf("host records = %v, want 1", mine["total"])
	}
	rows, _ := mine["records"].([]any)
	first, _ := rows[0].(map[string]any)
	if first["outcome"] != "win" {
		t.Fatalf("outcome = %v", first["outcome"])
	}
	if first["playerScore"] != float64(110) {
		t.Fatalf("score = %v", first["playerScore"])
	}
	if text, _ := first["resultText"].(string); !strings.Contains(text, "玩家1") {
		t.Fatalf("result text = %q", text)
	}

	status, rivalRecords := stack.call(t, "GET", "/api/records/my", guestToken, nil)
	if status != http.StatusOK {
		t.Fatalf("rival records status = %d", status)
	}
	rivalRows, _ := rivalRecords["records"].([]any)
	rivalFirst, _ := rivalRows[0].(map[string]any)
	if rivalFirst["outcome"] != "loss" {
		t.Fatalf("rival outcome = %v", rivalFirst["outcome"])
	}

	// The room status must follow the match.
	_, refreshed := stack.call(t, "GET", "/api/rooms/"+roomID, hostToken, nil)
	if refreshed["status"] != "finished" {
		t.Fatalf("room status = %v, want finished", refreshed["status"])
	}
}

func TestStatsEndpointReflectsPlayedMatches(t *testing.T) {
	stack := newFullStack(t)
	hostToken := stack.token(t, "host2@example.com", "玩家1")
	guestToken := stack.token(t, "rival2@example.com", "玩家2")

	playMatch := func(winnerSeat int, hostScore, guestScore int) {
		_, room := stack.call(t, "POST", "/api/rooms", hostToken, map[string]any{
			"gameId": "demo-game", "mode": "standard", "maxPlayers": 2,
		})
		roomID, _ := room["id"].(string)
		stack.call(t, "POST", "/api/rooms/"+roomID+"/join", guestToken, map[string]any{})
		stack.call(t, "POST", "/api/rooms/"+roomID+"/start", hostToken, nil)

		hostSocket := stack.connect(t, hostToken, roomID)
		waitFor(t, hostSocket, relay.TypeWelcome)

		winnerName := "玩家1"
		if winnerSeat == 1 {
			winnerName = "玩家2"
		}
		raw, _ := json.Marshal(map[string]any{
			"winnerSeat": winnerSeat,
			"winnerName": winnerName,
			"players": []any{
				map[string]any{"seat": 0, "nickname": "玩家1", "finalScore": hostScore},
				map[string]any{"seat": 1, "nickname": "玩家2", "finalScore": guestScore},
			},
		})
		if err := hostSocket.WriteJSON(relay.Message{Type: relay.TypeGameOver, Payload: raw}); err != nil {
			t.Fatalf("game over: %v", err)
		}
		waitFor(t, hostSocket, relay.TypeRecorded)
		hostSocket.Close()
		time.Sleep(60 * time.Millisecond)
	}

	playMatch(0, 100, 40)
	playMatch(1, 30, 90)
	playMatch(0, 70, 55)

	status, stats := stack.call(t, "GET", "/api/records/my/stats", hostToken, nil)
	if status != http.StatusOK {
		t.Fatalf("stats status = %d", status)
	}
	if stats["totalGames"] != float64(3) || stats["wins"] != float64(2) || stats["losses"] != float64(1) {
		t.Fatalf("stats = %v", stats)
	}
	if rate, _ := stats["winRate"].(float64); rate < 0.66 || rate > 0.67 {
		t.Fatalf("win rate = %v", stats["winRate"])
	}
	scores, _ := stats["scores"].(map[string]any)
	if scores["highestScore"] != float64(100) || scores["lowestScore"] != float64(30) {
		t.Fatalf("scores = %v", scores)
	}
	perGame, _ := stats["gameStats"].([]any)
	if len(perGame) != 1 {
		t.Fatalf("per-game buckets = %d", len(perGame))
	}
	bucket, _ := perGame[0].(map[string]any)
	if bucket["gamesPlayed"] != float64(3) || bucket["gameName"] != "演示象棋" {
		t.Fatalf("bucket = %v", bucket)
	}
}

func TestGuestMatchesLeaveNoRecords(t *testing.T) {
	stack := newFullStack(t)
	hostToken := stack.guestToken(t, "游客房主")
	rivalToken := stack.guestToken(t, "游客对手")

	_, room := stack.call(t, "POST", "/api/rooms", hostToken, map[string]any{
		"gameId": "demo-game", "mode": "standard", "maxPlayers": 2,
	})
	roomID, _ := room["id"].(string)
	stack.call(t, "POST", "/api/rooms/"+roomID+"/join", rivalToken, map[string]any{})
	stack.call(t, "POST", "/api/rooms/"+roomID+"/start", hostToken, nil)

	hostSocket := stack.connect(t, hostToken, roomID)
	waitFor(t, hostSocket, relay.TypeWelcome)

	raw, _ := json.Marshal(map[string]any{"winnerSeat": 0, "winnerName": "游客房主"})
	if err := hostSocket.WriteJSON(relay.Message{Type: relay.TypeGameOver, Payload: raw}); err != nil {
		t.Fatalf("game over: %v", err)
	}
	// Guests still get an acknowledgement; there is simply nothing to store.
	waitFor(t, hostSocket, relay.TypeRecorded)

	// And they cannot read the records area at all.
	status, body := stack.call(t, "GET", "/api/records/my", hostToken, nil)
	if status != http.StatusForbidden {
		t.Fatalf("guest records status = %d, want 403", status)
	}
	if errBody, ok := body["error"].(map[string]any); !ok || errBody["code"] != "guest_forbidden" {
		t.Fatalf("error = %v", body["error"])
	}
	status, _ = stack.call(t, "GET", "/api/records/my/stats", hostToken, nil)
	if status != http.StatusForbidden {
		t.Fatalf("guest stats status = %d, want 403", status)
	}
}

func TestRecordDetailIsPrivateToItsOwner(t *testing.T) {
	stack := newFullStack(t)
	hostToken := stack.token(t, "host3@example.com", "玩家1")
	guestToken := stack.token(t, "rival3@example.com", "玩家2")
	strangerToken := stack.token(t, "stranger3@example.com", "路人")

	_, room := stack.call(t, "POST", "/api/rooms", hostToken, map[string]any{
		"gameId": "demo-game", "mode": "standard", "maxPlayers": 2,
	})
	roomID, _ := room["id"].(string)
	stack.call(t, "POST", "/api/rooms/"+roomID+"/join", guestToken, map[string]any{})
	stack.call(t, "POST", "/api/rooms/"+roomID+"/start", hostToken, nil)

	hostSocket := stack.connect(t, hostToken, roomID)
	waitFor(t, hostSocket, relay.TypeWelcome)
	raw, _ := json.Marshal(map[string]any{"winnerSeat": 0, "winnerName": "玩家1"})
	if err := hostSocket.WriteJSON(relay.Message{Type: relay.TypeGameOver, Payload: raw}); err != nil {
		t.Fatalf("game over: %v", err)
	}
	waitFor(t, hostSocket, relay.TypeRecorded)

	_, mine := stack.call(t, "GET", "/api/records/my", hostToken, nil)
	rows, _ := mine["records"].([]any)
	first, _ := rows[0].(map[string]any)
	recordID := int(first["id"].(float64))
	path := "/api/records/" + itoa(uint64(recordID))

	if status, _ := stack.call(t, "GET", path, hostToken, nil); status != http.StatusOK {
		t.Fatalf("owner read status = %d", status)
	}
	if status, _ := stack.call(t, "GET", path, strangerToken, nil); status != http.StatusNotFound {
		t.Fatalf("stranger read status = %d, want 404", status)
	}

	// Room records are filtered to the caller's own rows.
	_, roomRecords := stack.call(t, "GET", "/api/records/room/"+roomID, guestToken, nil)
	records, _ := roomRecords["records"].([]any)
	if len(records) != 1 {
		t.Fatalf("rival should only see their own row, got %d", len(records))
	}
	onlyRow, _ := records[0].(map[string]any)
	if onlyRow["outcome"] != "loss" {
		t.Fatalf("row = %v", onlyRow)
	}
}

func TestAnonymousCannotReadRecords(t *testing.T) {
	stack := newFullStack(t)
	for _, path := range []string{"/api/records/my", "/api/records/my/stats", "/api/records/1"} {
		status, _ := stack.call(t, "GET", path, "", nil)
		if status != http.StatusUnauthorized {
			t.Errorf("%s status = %d, want 401", path, status)
		}
	}
}
