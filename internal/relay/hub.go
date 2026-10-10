package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

var (
	ErrRoomGone   = errors.New("relay room is gone")
	ErrSeatTaken  = errors.New("seat already connected")
	ErrNotHost    = errors.New("only the host seat may broadcast state")
	ErrSpectating = errors.New("spectators cannot act")
)

// ResultRecorder lets the hub hand a finished match to the record service. The
// relay is the authoritative witness of every state frame, so settlement is
// written server-side rather than trusted from a client POST.
type ResultRecorder interface {
	RecordMatch(ctx context.Context, roomID string, reporterSeat int, reporterKey string, result map[string]any) error
}

// Hub owns every live relay room.
type Hub struct {
	logger   *slog.Logger
	recorder ResultRecorder
	rooms    map[string]*Room
	mu       sync.RWMutex
}

func NewHub(logger *slog.Logger, recorder ResultRecorder) *Hub {
	return &Hub{logger: logger, recorder: recorder, rooms: map[string]*Room{}}
}

// Join registers a connection. A reconnecting member with the same key evicts
// its stale socket, which is what stops "zombie" rooms where a dead host still
// holds the seat and swallows everyone's actions.
func (h *Hub) Join(roomID string, member *Member, hostSeat int) error {
	h.mu.Lock()
	room, ok := h.rooms[roomID]
	if !ok {
		room = newRoom(roomID)
		h.rooms[roomID] = room
	}
	h.mu.Unlock()

	room.mu.Lock()
	room.HostSeat = hostSeat
	if stale, exists := room.members[member.Key]; exists {
		stale.conn.Close()
		delete(room.members, member.Key)
	}
	if !member.IsSpectator {
		for _, existing := range room.members {
			if existing.Seat == member.Seat && existing.Key != member.Key {
				room.mu.Unlock()
				return ErrSeatTaken
			}
		}
	}
	room.members[member.Key] = member
	room.mu.Unlock()

	welcome := Message{
		Type:    TypeWelcome,
		Room:    roomID,
		Seat:    &member.Seat,
		Members: room.roster(),
		Time:    time.Now().UnixMilli(),
	}
	if err := member.send(welcome); err != nil {
		return err
	}

	// Replay the cached state so a rejoining player lands straight back in the
	// match instead of staring at an empty board.
	state, states, meta := room.snapshot()
	if len(state) > 0 || len(states) > 0 {
		if room.isNative() {
			_ = member.send(personalState(roomID, member.Seat, member.IsSpectator, states, meta))
		} else {
			_ = member.send(Message{Type: TypeState, State: state, States: states, Meta: meta, Room: roomID})
		}
	} else if host := room.hostMember(); host != nil && host.Key != member.Key {
		_ = host.send(Message{Type: TypeResync, Room: roomID})
	}

	h.broadcast(room, Message{Type: TypeMembers, Room: roomID, Members: room.roster()}, member.Key)
	return nil
}

// Leave removes a member and tells the room. When the host drops, the others
// are told explicitly so their UI can show "waiting for host" rather than
// silently discarding their moves.
func (h *Hub) Leave(roomID string, memberKey string) {
	h.leave(roomID, memberKey, nil)
}

func (h *Hub) LeaveMember(roomID string, member *Member) bool {
	return h.leave(roomID, member.Key, member)
}

func (h *Hub) leave(roomID string, memberKey string, expected *Member) bool {
	h.mu.RLock()
	room, ok := h.rooms[roomID]
	h.mu.RUnlock()
	if !ok {
		return false
	}

	room.mu.Lock()
	member, exists := room.members[memberKey]
	if expected != nil && member != expected {
		room.mu.Unlock()
		return false
	}
	if exists {
		delete(room.members, memberKey)
	}
	remaining := len(room.members)
	room.mu.Unlock()
	if !exists {
		return false
	}

	if member.Seat == room.hostSeat() && !room.isNative() {
		h.broadcast(room, Message{
			Type: TypeHostLeft, Room: roomID,
			Note: "房主已离线，战局暂停，等待房主重连",
		}, "")
	}
	h.broadcast(room, Message{Type: TypeMembers, Room: roomID, Members: room.roster()}, "")

	if remaining == 0 && !room.isNative() {
		h.mu.Lock()
		if room.size() == 0 {
			delete(h.rooms, roomID)
		}
		h.mu.Unlock()
	}
	return true
}

// Dispatch routes one inbound frame.
func (h *Hub) Dispatch(ctx context.Context, roomID string, sender *Member, message Message) error {
	h.mu.RLock()
	room, ok := h.rooms[roomID]
	h.mu.RUnlock()
	if !ok {
		return ErrRoomGone
	}
	if room.isNative() && (message.Type == TypeAction || message.Type == TypeState || message.Type == TypeGameOver) {
		return sender.send(Message{Type: TypeError, Code: "server_authority", Error: "此对局由 Go 服务器结算"})
	}

	switch message.Type {
	case TypePing:
		return sender.send(Message{Type: TypePong, Time: time.Now().UnixMilli()})

	case TypeState:
		// Only the host owns the authoritative state.
		if sender.Seat != room.hostSeat() {
			return sender.send(Message{Type: TypeError, Code: "not_host", Error: "只有房主可以同步战况"})
		}
		// Games speak either a single authoritative state (upside-down-world)
		// or a per-seat map (entropy-war). Both are opaque to the relay.
		room.remember(message.State, message.States, message.Meta)
		h.broadcast(room, Message{
			Type: TypeState, Room: roomID, State: message.State, States: message.States,
			Meta: message.Meta, Seat: &sender.Seat,
		}, sender.Key)
		return nil

	case TypeAction:
		if sender.IsSpectator {
			return sender.send(Message{Type: TypeError, Code: "spectator", Error: "观战者不能参与操作"})
		}
		host := room.hostMember()
		if host == nil {
			// This is the failure the original relay swallowed: actions were
			// forwarded into the void when the host socket was gone.
			return sender.send(Message{
				Type: TypeError, Code: "host_offline",
				Error: "房主暂时不在线，操作无法执行，请等待房主重连",
			})
		}
		if host.Key == sender.Key {
			return nil
		}
		seat := sender.Seat
		return host.send(Message{Type: TypeAction, Room: roomID, Seat: &seat,
			Payload: message.Payload, Action: message.Action})

	case TypeChat:
		seat := sender.Seat
		h.broadcast(room, Message{
			Type: TypeChat, Room: roomID, Seat: &seat, Name: sender.Name, Payload: message.Payload,
		}, "")
		return nil

	case TypeLive:
		seat := sender.Seat
		h.broadcast(room, Message{Type: TypeLive, Room: roomID, Seat: &seat, Payload: message.Payload}, sender.Key)
		return nil

	case TypeWhisper:
		if message.To == nil {
			return sender.send(Message{Type: TypeError, Code: "no_target", Error: "缺少接收者"})
		}
		target := room.memberAtSeat(*message.To)
		if target == nil {
			return sender.send(Message{Type: TypeError, Code: "no_target", Error: "接收者不在房间内"})
		}
		seat := sender.Seat
		// Error/Code carry the actionable text (e.g. "行动执行中") — dropping
		// them left recipients with an empty toast box.
		return target.send(Message{Type: TypeWhisper, Room: roomID, Seat: &seat,
			Payload: message.Payload, Note: message.Note, Error: message.Error, Code: message.Code})

	case TypeGameOver:
		return h.settle(ctx, room, sender, message)

	case TypeLeave:
		h.Leave(roomID, sender.Key)
		return nil
	}
	return sender.send(Message{Type: TypeError, Code: "unknown_type", Error: "未知消息类型：" + message.Type})
}

// settle records the match result. Only the host's report is authoritative;
// other seats' reports are still forwarded so the record service can
// cross-check them and flag disputes.
func (h *Hub) settle(ctx context.Context, room *Room, sender *Member, message Message) error {
	if len(message.Payload) == 0 {
		return sender.send(Message{Type: TypeError, Code: "empty_result", Error: "缺少战绩数据"})
	}
	var result map[string]any
	if err := json.Unmarshal(message.Payload, &result); err != nil {
		return sender.send(Message{Type: TypeError, Code: "bad_result", Error: "战绩数据格式错误"})
	}

	if h.recorder != nil {
		if err := h.recorder.RecordMatch(ctx, room.ID, sender.Seat, sender.Key, result); err != nil {
			h.logger.Warn("record match failed",
				slog.String("room", room.ID),
				slog.Int("seat", sender.Seat),
				slog.String("error", err.Error()))
			return sender.send(Message{Type: TypeError, Code: "record_failed", Error: "战绩写入失败"})
		}
	}
	if sender.Seat == room.hostSeat() {
		h.broadcast(room, Message{Type: TypeRecorded, Room: room.ID, Note: "本局战绩已记录"}, "")
	} else {
		_ = sender.send(Message{Type: TypeRecorded, Room: room.ID, Note: "本局战绩已记录"})
	}
	return nil
}

// CloseRoom evicts everyone, used when the owner destroys a room or it expires.
func (h *Hub) CloseRoom(roomID, reason string) {
	h.mu.Lock()
	room, ok := h.rooms[roomID]
	if ok {
		delete(h.rooms, roomID)
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	h.broadcast(room, Message{Type: TypeClosed, Room: roomID, Note: reason}, "")

	room.mu.Lock()
	for _, member := range room.members {
		member.conn.Close()
	}
	room.members = map[string]*Member{}
	room.mu.Unlock()
}

func (h *Hub) ReconnectRoom(id string) {
	h.mu.RLock()
	room := h.rooms[id]
	h.mu.RUnlock()
	if room == nil {
		return
	}
	room.mu.RLock()
	connections := []Conn{}
	for _, member := range room.members {
		connections = append(connections, member.conn)
	}
	room.mu.RUnlock()
	for _, connection := range connections {
		_ = connection.Close()
	}
}

// Broadcast pushes a lobby-originated note into a live room.
func (h *Hub) Broadcast(roomID string, message Message) {
	h.mu.RLock()
	room, ok := h.rooms[roomID]
	h.mu.RUnlock()
	if ok {
		h.broadcast(room, message, "")
	}
}

// BroadcastStates 推送服务器权威会话的按席位视图。
// states 的键是席位字符串（"0".."N"）加 "*"（观战公共视图），与前端
// applyStates 的 {states[seat] ?? states['*']} 约定一致。
func (h *Hub) BroadcastStates(roomID string, states map[string]json.RawMessage, meta json.RawMessage) {
	h.mu.RLock()
	room, ok := h.rooms[roomID]
	h.mu.RUnlock()
	if !ok {
		return
	}
	statesValue, err := json.Marshal(states)
	if err != nil {
		return
	}
	room.deliveryMu.Lock()
	defer room.deliveryMu.Unlock()
	_, _, previous := room.snapshot()
	var prev, next struct {
		Revision uint64 `json:"revision"`
		Match    int    `json:"matchSeq"`
	}
	_ = json.Unmarshal(previous, &prev)
	_ = json.Unmarshal(meta, &next)
	if next.Match < prev.Match || (next.Match == prev.Match && next.Revision < prev.Revision) {
		return
	}
	room.remember(nil, statesValue, meta)
	room.mu.RLock()
	targets := make([]*Member, 0, len(room.members))
	for _, member := range room.members {
		targets = append(targets, member)
	}
	room.mu.RUnlock()
	for _, member := range targets {
		_ = member.send(personalState(roomID, member.Seat, member.IsSpectator, statesValue, meta))
	}
}

func personalState(id string, seat int, spectator bool, states, meta json.RawMessage) Message {
	views := map[string]json.RawMessage{}
	_ = json.Unmarshal(states, &views)
	key := fmt.Sprint(seat)
	if spectator {
		key = "*"
	}
	v := views[key]
	if len(v) == 0 {
		v = views["*"]
	}
	var m map[string]any
	_ = json.Unmarshal(meta, &m)
	if m == nil {
		m = map[string]any{}
	}
	idx := -1
	if mapping, ok := m["seatMap"].(map[string]any); ok && !spectator {
		if n, ok := mapping[key].(float64); ok {
			idx = int(n)
		}
	}
	m["seat"] = idx
	delete(m, "seatMap")
	privateMeta, _ := json.Marshal(m)
	return Message{Type: TypeState, Room: id, State: v, Meta: privateMeta}
}

func (h *Hub) SetNative(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rooms[id]
	if r == nil {
		r = newRoom(id)
		h.rooms[id] = r
	}
	r.mu.Lock()
	r.Native = true
	r.mu.Unlock()
}
func (h *Hub) ClearNative(id string) {
	h.mu.RLock()
	r := h.rooms[id]
	h.mu.RUnlock()
	if r != nil {
		r.remember(nil, nil, nil)
	}
}
func (h *Hub) SendTo(id, key string, msg Message) {
	h.mu.RLock()
	r := h.rooms[id]
	h.mu.RUnlock()
	if r == nil {
		return
	}
	r.mu.RLock()
	m := r.members[key]
	r.mu.RUnlock()
	if m != nil {
		_ = m.send(msg)
	}
}
func (h *Hub) RecordNative(ctx context.Context, id string, result map[string]any, seq int) error {
	if h.recorder == nil {
		return nil
	}
	if r, ok := h.recorder.(interface {
		RecordNative(context.Context, string, map[string]any, int) error
	}); ok {
		return r.RecordNative(ctx, id, result, seq)
	}
	return errors.New("native result recorder not configured")
}

func (h *Hub) broadcast(room *Room, message Message, exceptKey string) {
	room.mu.RLock()
	targets := make([]*Member, 0, len(room.members))
	for key, member := range room.members {
		if key == exceptKey {
			continue
		}
		targets = append(targets, member)
	}
	room.mu.RUnlock()

	for _, member := range targets {
		if err := member.send(message); err != nil {
			h.logger.Debug("relay write failed",
				slog.String("room", room.ID),
				slog.Int("seat", member.Seat),
				slog.String("error", err.Error()))
		}
	}
}

// Occupancy reports live connection counts for the lobby list.
func (h *Hub) Occupancy(roomID string) int {
	h.mu.RLock()
	room, ok := h.rooms[roomID]
	h.mu.RUnlock()
	if !ok {
		return 0
	}
	return room.size()
}

// Rooms lists live relay room ids, used by diagnostics.
func (h *Hub) Rooms() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ids := make([]string, 0, len(h.rooms))
	for id := range h.rooms {
		ids = append(ids, id)
	}
	return ids
}

// HasHost reports whether the authoritative seat is currently connected.
func (h *Hub) HasHost(roomID string) bool {
	h.mu.RLock()
	room, ok := h.rooms[roomID]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	return room.hostMember() != nil
}
