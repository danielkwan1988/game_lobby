package relay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// fakeConn captures everything the hub writes so tests can assert routing.
type fakeConn struct {
	mu     sync.Mutex
	frames []Message
	closed bool
}

func (c *fakeConn) WriteJSON(value any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("closed")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var message Message
	if err := json.Unmarshal(raw, &message); err != nil {
		return err
	}
	c.frames = append(c.frames, message)
	return nil
}

func (c *fakeConn) ReadJSON(any) error { return io.EOF }

func (c *fakeConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

func (c *fakeConn) taken() []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Message, len(c.frames))
	copy(out, c.frames)
	return out
}

func (c *fakeConn) last() (Message, bool) {
	frames := c.taken()
	if len(frames) == 0 {
		return Message{}, false
	}
	return frames[len(frames)-1], true
}

func (c *fakeConn) firstOfType(kind string) (Message, bool) {
	for _, frame := range c.taken() {
		if frame.Type == kind {
			return frame, true
		}
	}
	return Message{}, false
}

func (c *fakeConn) lastOfType(kind string) (Message, bool) {
	var last Message
	found := false
	for _, frame := range c.taken() {
		if frame.Type == kind {
			last, found = frame, true
		}
	}
	return last, found
}

func (c *fakeConn) countOfType(kind string) int {
	total := 0
	for _, frame := range c.taken() {
		if frame.Type == kind {
			total++
		}
	}
	return total
}

func (c *fakeConn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

type recordedMatch struct {
	roomID string
	seat   int
	key    string
	result map[string]any
}

type fakeRecorder struct {
	mu      sync.Mutex
	matches []recordedMatch
	fail    error
}

func (r *fakeRecorder) RecordMatch(_ context.Context, roomID string, seat int, key string, result map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.matches = append(r.matches, recordedMatch{roomID: roomID, seat: seat, key: key, result: result})
	return nil
}

func (r *fakeRecorder) all() []recordedMatch {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedMatch, len(r.matches))
	copy(out, r.matches)
	return out
}

func newHub(recorder ResultRecorder) *Hub {
	return NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)), recorder)
}

func joinMember(t *testing.T, hub *Hub, roomID, key string, seat int, spectator bool) (*Member, *fakeConn) {
	t.Helper()
	conn := &fakeConn{}
	member := &Member{
		Key: key, Seat: seat, Name: key, IsSpectator: spectator, conn: conn,
	}
	if err := hub.Join(roomID, member, 0); err != nil {
		t.Fatalf("join %s: %v", key, err)
	}
	return member, conn
}

func payload(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func TestJoinSendsWelcomeAndRoster(t *testing.T) {
	hub := newHub(nil)
	_, hostConn := joinMember(t, hub, "room-1", "u:1", 0, false)

	welcome, ok := hostConn.firstOfType(TypeWelcome)
	if !ok {
		t.Fatal("no welcome frame")
	}
	if welcome.Seat == nil || *welcome.Seat != 0 || welcome.Room != "room-1" {
		t.Fatalf("welcome = %#v", welcome)
	}
	if len(welcome.Members) != 1 || !welcome.Members[0].IsHost {
		t.Fatalf("roster = %#v", welcome.Members)
	}

	_, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)
	if _, ok := guestConn.firstOfType(TypeWelcome); !ok {
		t.Fatal("second member got no welcome")
	}
	// The host must learn about the newcomer.
	if hostConn.countOfType(TypeMembers) == 0 {
		t.Fatal("host never received a roster update")
	}
}

func TestActionRoutesToHostOnly(t *testing.T) {
	hub := newHub(nil)
	_, hostConn := joinMember(t, hub, "room-1", "u:1", 0, false)
	guest, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)
	spectatorMember, spectatorConn := joinMember(t, hub, "room-1", "u:3", -1, true)

	err := hub.Dispatch(context.Background(), "room-1", guest, Message{
		Type: TypeAction, Payload: payload(t, map[string]any{"type": "move", "q": 1}),
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	action, ok := hostConn.firstOfType(TypeAction)
	if !ok {
		t.Fatal("host did not receive the action")
	}
	if action.Seat == nil || *action.Seat != 1 {
		t.Fatalf("action seat = %#v", action.Seat)
	}
	if spectatorConn.countOfType(TypeAction) != 0 {
		t.Fatal("actions must not leak to spectators")
	}
	if guestConn.countOfType(TypeAction) != 0 {
		t.Fatal("sender must not receive its own action back")
	}

	// The `action` envelope (udw / entropy-war) must survive the relay just
	// like the `payload` envelope (cheese-thief): this field used to be
	// dropped, so hosts saw `action=undefined` and the match froze.
	if err := hub.Dispatch(context.Background(), "room-1", guest, Message{
		Type: TypeAction, Action: payload(t, map[string]any{"type": "castle", "q": -1, "r": 0}),
	}); err != nil {
		t.Fatalf("dispatch action envelope: %v", err)
	}
	action, ok = hostConn.lastOfType(TypeAction)
	if !ok || len(action.Action) == 0 {
		t.Fatalf("action envelope dropped: %#v", action)
	}
	if !strings.Contains(string(action.Action), "castle") {
		t.Fatalf("action content lost: %s", action.Action)
	}

	hostMember, _ := joinMember(t, hub, "room-1", "u:9", 2, false)
	// Whisper must carry Error/Code through — dropping them left guests with
	// an empty toast box after every rejected action.
	if err := hub.Dispatch(context.Background(), "room-1", hostMember, Message{
		Type: TypeWhisper, To: func(v int) *int { return &v }(1),
		Error: "行动执行中，请稍候", Code: "locked",
	}); err != nil {
		t.Fatalf("dispatch whisper: %v", err)
	}
	whisper, ok := guestConn.lastOfType(TypeWhisper)
	if !ok || whisper.Error != "行动执行中，请稍候" {
		t.Fatalf("whisper error lost: %#v", whisper)
	}

	// Spectators cannot act at all.
	if err := hub.Dispatch(context.Background(), "room-1", spectatorMember, Message{
		Type: TypeAction, Payload: payload(t, map[string]any{"type": "move"}),
	}); err != nil {
		t.Fatalf("dispatch spectator: %v", err)
	}
	rejection, ok := spectatorConn.firstOfType(TypeError)
	if !ok || rejection.Code != "spectator" {
		t.Fatalf("spectator rejection = %#v", rejection)
	}
}

// This is the exact production failure that made guest moves vanish: the host
// socket was gone, so relayed actions went nowhere and the player saw nothing.
func TestActionWithoutHostReportsOfflineInsteadOfVanishing(t *testing.T) {
	hub := newHub(nil)
	host, _ := joinMember(t, hub, "room-1", "u:1", 0, false)
	guest, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)

	hub.Leave("room-1", host.Key)
	if hub.HasHost("room-1") {
		t.Fatal("host should be gone")
	}

	if err := hub.Dispatch(context.Background(), "room-1", guest, Message{
		Type: TypeAction, Payload: payload(t, map[string]any{"type": "undo"}),
	}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	failure, ok := guestConn.firstOfType(TypeError)
	if !ok {
		t.Fatal("guest received no feedback while the host was offline")
	}
	if failure.Code != "host_offline" {
		t.Fatalf("error code = %q, want host_offline", failure.Code)
	}
	if notice, ok := guestConn.firstOfType(TypeHostLeft); !ok || notice.Note == "" {
		t.Fatal("guest must be told the host left")
	}
}

func TestReconnectEvictsStaleSocketAndRestoresState(t *testing.T) {
	hub := newHub(nil)
	host, _ := joinMember(t, hub, "room-1", "u:1", 0, false)
	_, staleGuestConn := joinMember(t, hub, "room-1", "u:2", 1, false)

	state := payload(t, map[string]any{"phase": "battle", "round": 3})
	meta := payload(t, map[string]any{"undoable": true})
	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeState, State: state, Meta: meta,
	}); err != nil {
		t.Fatalf("state: %v", err)
	}

	// Same occupant key reconnects: the old socket must be dropped and the new
	// one must immediately receive the cached state.
	freshConn := &fakeConn{}
	fresh := &Member{Key: "u:2", Seat: 1, Name: "u:2", conn: freshConn}
	if err := hub.Join("room-1", fresh, 0); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	if !staleGuestConn.isClosed() {
		t.Fatal("stale socket was not closed; this is what creates zombie seats")
	}
	restored, ok := freshConn.firstOfType(TypeState)
	if !ok {
		t.Fatal("reconnecting member did not get the cached state")
	}
	var decoded map[string]any
	if err := json.Unmarshal(restored.State, &decoded); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if decoded["round"] != float64(3) {
		t.Fatalf("restored state = %#v", decoded)
	}
	if hub.Occupancy("room-1") != 2 {
		t.Fatalf("occupancy = %d, want 2 after reconnect", hub.Occupancy("room-1"))
	}
}

func TestHostReconnectRegainsAuthority(t *testing.T) {
	hub := newHub(nil)
	host, _ := joinMember(t, hub, "room-1", "u:1", 0, false)
	guest, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)
	hub.Leave("room-1", host.Key)

	freshHostConn := &fakeConn{}
	freshHost := &Member{Key: "u:1", Seat: 0, Name: "host", conn: freshHostConn}
	if err := hub.Join("room-1", freshHost, 0); err != nil {
		t.Fatalf("host reconnect: %v", err)
	}
	if !hub.HasHost("room-1") {
		t.Fatal("host seat not restored")
	}
	if err := hub.Dispatch(context.Background(), "room-1", guest, Message{
		Type: TypeAction, Payload: payload(t, map[string]any{"type": "move"}),
	}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if _, ok := freshHostConn.firstOfType(TypeAction); !ok {
		t.Fatal("reconnected host is not receiving actions")
	}
	_ = guestConn
}

func TestOnlyHostCanBroadcastState(t *testing.T) {
	hub := newHub(nil)
	joinMember(t, hub, "room-1", "u:1", 0, false)
	guest, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)

	if err := hub.Dispatch(context.Background(), "room-1", guest, Message{
		Type: TypeState, State: payload(t, map[string]any{"cheated": true}),
	}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	rejection, ok := guestConn.firstOfType(TypeError)
	if !ok || rejection.Code != "not_host" {
		t.Fatalf("rejection = %#v", rejection)
	}
	if state, _, _ := hub.rooms["room-1"].snapshot(); len(state) != 0 {
		t.Fatal("a non-host managed to overwrite the authoritative state")
	}
}

func TestStateFansOutToEveryoneElse(t *testing.T) {
	hub := newHub(nil)
	host, hostConn := joinMember(t, hub, "room-1", "u:1", 0, false)
	_, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)
	_, spectatorConn := joinMember(t, hub, "room-1", "u:3", -1, true)

	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeState, State: payload(t, map[string]any{"phase": "battle"}),
	}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if guestConn.countOfType(TypeState) != 1 {
		t.Fatalf("guest state frames = %d, want 1", guestConn.countOfType(TypeState))
	}
	if spectatorConn.countOfType(TypeState) != 1 {
		t.Fatal("spectators must see the board")
	}
	if hostConn.countOfType(TypeState) != 0 {
		t.Fatal("host should not echo its own state")
	}
}

func TestFirstJoinerTriggersResyncRequest(t *testing.T) {
	hub := newHub(nil)
	_, hostConn := joinMember(t, hub, "room-1", "u:1", 0, false)
	joinMember(t, hub, "room-1", "u:2", 1, false)

	if hostConn.countOfType(TypeResync) != 1 {
		t.Fatalf("resync requests = %d, want 1 when no state is cached", hostConn.countOfType(TypeResync))
	}
}

func TestChatAndLiveRouting(t *testing.T) {
	hub := newHub(nil)
	host, hostConn := joinMember(t, hub, "room-1", "u:1", 0, false)
	_, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)

	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeChat, Payload: payload(t, map[string]any{"text": "开局了"}),
	}); err != nil {
		t.Fatalf("chat: %v", err)
	}
	// Chat echoes to everyone, including the sender, so transcripts match.
	if hostConn.countOfType(TypeChat) != 1 || guestConn.countOfType(TypeChat) != 1 {
		t.Fatalf("chat fanout = %d/%d", hostConn.countOfType(TypeChat), guestConn.countOfType(TypeChat))
	}

	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeLive, Payload: payload(t, map[string]any{"hover": "3,4"}),
	}); err != nil {
		t.Fatalf("live: %v", err)
	}
	if guestConn.countOfType(TypeLive) != 1 || hostConn.countOfType(TypeLive) != 0 {
		t.Fatal("live hints must skip the sender")
	}
}

func TestWhisperTargetsOneSeat(t *testing.T) {
	hub := newHub(nil)
	host, _ := joinMember(t, hub, "room-1", "u:1", 0, false)
	_, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)
	_, otherConn := joinMember(t, hub, "room-1", "u:3", 2, false)

	target := 1
	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeWhisper, To: &target, Note: "轮到你了",
	}); err != nil {
		t.Fatalf("whisper: %v", err)
	}
	if guestConn.countOfType(TypeWhisper) != 1 {
		t.Fatal("whisper did not reach its target")
	}
	if otherConn.countOfType(TypeWhisper) != 0 {
		t.Fatal("whisper leaked to another seat")
	}

	missing := 99
	if err := hub.Dispatch(context.Background(), "room-1", host, Message{Type: TypeWhisper, To: &missing}); err != nil {
		t.Fatalf("whisper: %v", err)
	}
}

func TestPingPong(t *testing.T) {
	hub := newHub(nil)
	member, conn := joinMember(t, hub, "room-1", "u:1", 0, false)
	if err := hub.Dispatch(context.Background(), "room-1", member, Message{Type: TypePing}); err != nil {
		t.Fatalf("ping: %v", err)
	}
	pong, ok := conn.firstOfType(TypePong)
	if !ok || pong.Time == 0 {
		t.Fatalf("pong = %#v", pong)
	}
}

func TestGameOverRecordsServerSide(t *testing.T) {
	recorder := &fakeRecorder{}
	hub := newHub(recorder)
	host, hostConn := joinMember(t, hub, "room-1", "u:1", 0, false)
	_, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)

	result := map[string]any{"winnerName": "玩家1", "round": float64(12)}
	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeGameOver, Payload: payload(t, result),
	}); err != nil {
		t.Fatalf("game over: %v", err)
	}

	matches := recorder.all()
	if len(matches) != 1 {
		t.Fatalf("recorded matches = %d, want 1", len(matches))
	}
	if matches[0].roomID != "room-1" || matches[0].seat != 0 {
		t.Fatalf("match = %#v", matches[0])
	}
	if matches[0].result["winnerName"] != "玩家1" {
		t.Fatalf("result = %#v", matches[0].result)
	}
	if hostConn.countOfType(TypeRecorded) != 1 || guestConn.countOfType(TypeRecorded) != 1 {
		t.Fatal("both sides should learn the record landed")
	}
}

func TestGameOverFromGuestSeatIsStillCrossChecked(t *testing.T) {
	recorder := &fakeRecorder{}
	hub := newHub(recorder)
	joinMember(t, hub, "room-1", "u:1", 0, false)
	guest, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)

	if err := hub.Dispatch(context.Background(), "room-1", guest, Message{
		Type: TypeGameOver, Payload: payload(t, map[string]any{"winnerName": "玩家2"}),
	}); err != nil {
		t.Fatalf("game over: %v", err)
	}
	matches := recorder.all()
	if len(matches) != 1 || matches[0].seat != 1 {
		t.Fatalf("guest report not captured for cross-checking: %#v", matches)
	}
	if guestConn.countOfType(TypeRecorded) != 1 {
		t.Fatal("reporter should be acknowledged")
	}
}

func TestGameOverRejectsGarbage(t *testing.T) {
	hub := newHub(&fakeRecorder{})
	host, conn := joinMember(t, hub, "room-1", "u:1", 0, false)

	if err := hub.Dispatch(context.Background(), "room-1", host, Message{Type: TypeGameOver}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	failure, ok := conn.firstOfType(TypeError)
	if !ok || failure.Code != "empty_result" {
		t.Fatalf("error = %#v", failure)
	}

	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeGameOver, Payload: json.RawMessage(`"not an object"`),
	}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	frames := conn.taken()
	if frames[len(frames)-1].Code != "bad_result" {
		t.Fatalf("last frame = %#v", frames[len(frames)-1])
	}
}

func TestRecorderFailureSurfacesToClient(t *testing.T) {
	hub := newHub(&fakeRecorder{fail: errors.New("db down")})
	host, conn := joinMember(t, hub, "room-1", "u:1", 0, false)

	if err := hub.Dispatch(context.Background(), "room-1", host, Message{
		Type: TypeGameOver, Payload: payload(t, map[string]any{"winnerName": "玩家1"}),
	}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	failure, ok := conn.firstOfType(TypeError)
	if !ok || failure.Code != "record_failed" {
		t.Fatalf("error = %#v", failure)
	}
}

func TestCloseRoomEvictsEveryone(t *testing.T) {
	hub := newHub(nil)
	_, hostConn := joinMember(t, hub, "room-1", "u:1", 0, false)
	_, guestConn := joinMember(t, hub, "room-1", "u:2", 1, false)

	hub.CloseRoom("room-1", "房主已解散房间")

	for name, conn := range map[string]*fakeConn{"host": hostConn, "guest": guestConn} {
		closure, ok := conn.firstOfType(TypeClosed)
		if !ok {
			t.Fatalf("%s never saw the closure", name)
		}
		if closure.Note != "房主已解散房间" {
			t.Fatalf("%s closure note = %q", name, closure.Note)
		}
		if !conn.isClosed() {
			t.Fatalf("%s socket left open", name)
		}
	}
	if hub.Occupancy("room-1") != 0 {
		t.Fatal("room still tracked after closure")
	}
}

func TestEmptyRoomIsReclaimed(t *testing.T) {
	hub := newHub(nil)
	host, _ := joinMember(t, hub, "room-1", "u:1", 0, false)
	if len(hub.Rooms()) != 1 {
		t.Fatalf("rooms = %#v", hub.Rooms())
	}
	hub.Leave("room-1", host.Key)
	if len(hub.Rooms()) != 0 {
		t.Fatalf("empty room not reclaimed: %#v", hub.Rooms())
	}
}

func TestDispatchToUnknownRoomFails(t *testing.T) {
	hub := newHub(nil)
	member := &Member{Key: "u:1", Seat: 0, conn: &fakeConn{}}
	if err := hub.Dispatch(context.Background(), "ghost", member, Message{Type: TypePing}); !errors.Is(err, ErrRoomGone) {
		t.Fatalf("err = %v, want ErrRoomGone", err)
	}
}

func TestSeatCollisionIsRejected(t *testing.T) {
	hub := newHub(nil)
	joinMember(t, hub, "room-1", "u:1", 0, false)

	intruderConn := &fakeConn{}
	intruder := &Member{Key: "u:9", Seat: 0, Name: "intruder", conn: intruderConn}
	if err := hub.Join("room-1", intruder, 0); !errors.Is(err, ErrSeatTaken) {
		t.Fatalf("err = %v, want ErrSeatTaken", err)
	}
}

func TestUnknownMessageTypeIsReported(t *testing.T) {
	hub := newHub(nil)
	member, conn := joinMember(t, hub, "room-1", "u:1", 0, false)
	if err := hub.Dispatch(context.Background(), "room-1", member, Message{Type: "teleport"}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	failure, ok := conn.firstOfType(TypeError)
	if !ok || failure.Code != "unknown_type" {
		t.Fatalf("error = %#v", failure)
	}
}

func TestSpectatorsShareSeatSpaceWithoutCollision(t *testing.T) {
	hub := newHub(nil)
	joinMember(t, hub, "room-1", "u:1", 0, false)
	joinMember(t, hub, "room-1", "u:2", -1, true)
	joinMember(t, hub, "room-1", "u:3", -1, true)

	if hub.Occupancy("room-1") != 3 {
		t.Fatalf("occupancy = %d, want 3 (spectators may share seat -1)", hub.Occupancy("room-1"))
	}
}

func TestConcurrentDispatchIsRaceFree(t *testing.T) {
	hub := newHub(&fakeRecorder{})
	host, _ := joinMember(t, hub, "room-1", "u:1", 0, false)
	guest, _ := joinMember(t, hub, "room-1", "u:2", 1, false)

	var waiter sync.WaitGroup
	for index := 0; index < 40; index++ {
		waiter.Add(2)
		go func(round int) {
			defer waiter.Done()
			_ = hub.Dispatch(context.Background(), "room-1", host, Message{
				Type: TypeState, State: payload(t, map[string]any{"round": round}),
			})
		}(index)
		go func() {
			defer waiter.Done()
			_ = hub.Dispatch(context.Background(), "room-1", guest, Message{
				Type: TypeAction, Payload: payload(t, map[string]any{"type": "move"}),
			})
		}()
	}
	waiter.Wait()
	if hub.Occupancy("room-1") != 2 {
		t.Fatalf("occupancy = %d after concurrent traffic", hub.Occupancy("room-1"))
	}
}
