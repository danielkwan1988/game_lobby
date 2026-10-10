package relay

import (
	"encoding/json"
	"sync"
	"time"
)

// Message is the envelope shared by the lobby and every hosted game. The relay
// stays game-agnostic: it routes frames between seats and never inspects game
// state, which is what lets one relay serve every game on one port instead of
// the original design's port-per-room model.
type Message struct {
	ActionID         string          `json:"actionId,omitempty"`
	ExpectedRevision *uint64         `json:"expectedRevision,omitempty"`
	Revision         uint64          `json:"revision,omitempty"`
	Type             string          `json:"type"`
	Seat             *int            `json:"seat,omitempty"`
	To               *int            `json:"to,omitempty"`
	Room             string          `json:"room,omitempty"`
	Name             string          `json:"name,omitempty"`
	Payload          json.RawMessage `json:"payload,omitempty"`
	// Action carries game commands that speak the `action` envelope (udw /
	// entropy-war LAN protocol) alongside the `payload` envelope (cheese-thief).
	Action json.RawMessage `json:"action,omitempty"`
	State  json.RawMessage `json:"state,omitempty"`
	// States carries per-seat state frames (entropy-war hides each seat's
	// hand server-side). The relay treats it as an opaque alternative to
	// State and forwards it verbatim.
	States  json.RawMessage `json:"states,omitempty"`
	Meta    json.RawMessage `json:"meta,omitempty"`
	Error   string          `json:"error,omitempty"`
	Code    string          `json:"code,omitempty"`
	Note    string          `json:"note,omitempty"`
	Members []MemberView    `json:"members,omitempty"`
	Time    int64           `json:"time,omitempty"`
}

// Client-to-server frames.
const (
	TypeHello    = "hello"
	TypeAction   = "action"
	TypeState    = "state"
	TypeChat     = "chat"
	TypeLive     = "live"
	TypeWhisper  = "whisper"
	TypePing     = "ping"
	TypeGameOver = "game-over"
	TypeLeave    = "leave"
)

// Server-to-client frames.
const (
	TypeWelcome  = "welcome"
	TypeMembers  = "members"
	TypeResync   = "resync"
	TypePong     = "pong"
	TypeError    = "error"
	TypeNote     = "note"
	TypeClosed   = "closed"
	TypeHostLeft = "host-left"
	TypeRecorded = "recorded"
)

// MemberView is the roster snapshot pushed to everyone in a room.
type MemberView struct {
	Seat        int    `json:"seat"`
	Name        string `json:"name"`
	Avatar      string `json:"avatar,omitempty"`
	IsGuest     bool   `json:"isGuest"`
	IsSpectator bool   `json:"isSpectator"`
	IsHost      bool   `json:"isHost"`
	Online      bool   `json:"online"`
}

// Conn is the transport abstraction so the hub can be tested without sockets.
type Conn interface {
	WriteJSON(value any) error
	ReadJSON(target any) error
	Close() error
}

// Member is one connected participant.
type Member struct {
	Key          string
	Seat         int
	Name         string
	Avatar       string
	IsGuest      bool
	IsSpectator  bool
	conn         Conn
	writeMu      sync.Mutex
	lastMatch    int
	lastRevision uint64
}

func (m *Member) send(message Message) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if message.Type == TypeState {
		var meta struct {
			Engine   string `json:"engine"`
			Match    int    `json:"matchSeq"`
			Revision uint64 `json:"revision"`
		}
		_ = json.Unmarshal(message.Meta, &meta)
		if meta.Engine != "" {
			if meta.Match < m.lastMatch || (meta.Match == m.lastMatch && meta.Revision < m.lastRevision) {
				return nil
			}
			m.lastMatch = meta.Match
			m.lastRevision = meta.Revision
		}
	}
	return m.conn.WriteJSON(message)
}

// Room holds the live membership plus the last authoritative state so that a
// reconnecting player is restored without waiting for the host.
type Room struct {
	Native     bool
	ID         string
	HostSeat   int
	members    map[string]*Member
	lastState  json.RawMessage
	lastStates json.RawMessage
	lastMeta   json.RawMessage
	updatedAt  time.Time
	mu         sync.RWMutex
	deliveryMu sync.Mutex
}

func newRoom(id string) *Room {
	return &Room{ID: id, HostSeat: 0, members: map[string]*Member{}, updatedAt: time.Now()}
}

func (r *Room) isNative() bool { r.mu.RLock(); defer r.mu.RUnlock(); return r.Native }
func (r *Room) hostSeat() int  { r.mu.RLock(); defer r.mu.RUnlock(); return r.HostSeat }

func (r *Room) roster() []MemberView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	views := make([]MemberView, 0, len(r.members))
	for _, member := range r.members {
		views = append(views, MemberView{
			Seat:        member.Seat,
			Name:        member.Name,
			Avatar:      member.Avatar,
			IsGuest:     member.IsGuest,
			IsSpectator: member.IsSpectator,
			IsHost:      member.Seat == r.HostSeat,
			Online:      true,
		})
	}
	return views
}

func (r *Room) hostMember() *Member {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, member := range r.members {
		if member.Seat == r.HostSeat {
			return member
		}
	}
	return nil
}

func (r *Room) memberAtSeat(seat int) *Member {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, member := range r.members {
		if member.Seat == seat {
			return member
		}
	}
	return nil
}

func (r *Room) snapshot() (json.RawMessage, json.RawMessage, json.RawMessage) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.lastState, r.lastStates, r.lastMeta
}

func (r *Room) remember(state, states, meta json.RawMessage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastState = state
	r.lastStates = states
	r.lastMeta = meta
	r.updatedAt = time.Now()
}

func (r *Room) size() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.members)
}
