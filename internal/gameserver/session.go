package gameserver

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	p "github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"sync"
	"time"
)

type Action map[string]any
type Player struct {
	Seat   int    `json:"seat"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
}
type SessionOptions struct {
	Runtime     *p.Binding     `json:"runtime,omitempty"`
	ID          string         `json:"id"`
	GameID      string         `json:"gameId"`
	GameVersion string         `json:"gameVersion"`
	MatchSeq    int            `json:"matchSeq"`
	Capacity    int            `json:"capacity"`
	MaxPlayers  int            `json:"maxPlayers,omitempty"`
	HostSeat    int            `json:"hostSeat"`
	Mode        string         `json:"mode"`
	Players     []Player       `json:"players"`
	Names       []string       `json:"names"`
	HumanSeats  []int          `json:"humanSeats"`
	AutoReady   bool           `json:"autoReady"`
	Seed        uint32         `json:"seed"`
	Config      map[string]any `json:"config"`
}

type engine interface {
	Apply(int, Action, int64) error
	Tick(int64) bool
	View(int, int64) any
	Meta() map[string]any
	Result() map[string]any
}

type savedSession struct {
	EngineVersion string            `json:"engineVersion"`
	Options       SessionOptions    `json:"options"`
	State         json.RawMessage   `json:"state"`
	Revision      uint64            `json:"revision"`
	Seen          map[string]uint64 `json:"seen"`
	Started       int64             `json:"started"`
	Settled       bool              `json:"settled"`
}

type Session struct {
	resolveAvatar func(string) string
	mu            sync.Mutex
	e             engine
	opts          SessionOptions
	revision      uint64
	seen          map[string]uint64
	started       int64
	settled       bool
	closed        bool
	persist       func(savedSession, string, int, Action) error
}

func NewSession(opts SessionOptions, providers ...p.Provider) (*Session, error) {
	if len(providers) == 0 || providers[0] == nil {
		return nil, errors.New("游戏服务管理器未配置")
	}
	provider := providers[0]
	if opts.Runtime == nil {
		b, err := provider.Binding(context.Background(), opts.GameID, opts.GameVersion)
		if err != nil {
			return nil, err
		}
		opts.Runtime = &b
	}
	if opts.Seed == 0 {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		opts.Seed = binary.LittleEndian.Uint32(b[:])
		if opts.Seed == 0 {
			opts.Seed = 1
		}
	}
	if len(opts.Players) > 0 {
		opts.Names = []string{}
		opts.HumanSeats = []int{}
		for i, p := range opts.Players {
			opts.Names = append(opts.Names, p.Name)
			opts.HumanSeats = append(opts.HumanSeats, i)
		}
	}
	if opts.Capacity == 0 {
		opts.Capacity = len(opts.Names)
	}
	for len(opts.Names) < opts.Capacity {
		opts.Names = append(opts.Names, fmt.Sprintf("玩家%d", len(opts.Names)+1))
	}
	if opts.Config == nil {
		opts.Config = map[string]any{}
	}
	now := time.Now().UnixMilli()
	e := &remoteEngine{binding: *opts.Runtime, provider: provider, opts: opts}
	if err := e.evaluate("create", -1, nil, now); err != nil {
		return nil, err
	}
	opts.Capacity = e.response.Capacity
	e.opts = opts
	return &Session{e: e, opts: opts, revision: 1, seen: map[string]uint64{}, started: now}, nil
}

func (s *Session) snapshot() savedSession {
	b, _ := json.Marshal(s.e)
	return savedSession{s.opts.Runtime.Runtime.EngineVersion, s.opts, b, s.revision, clone(s.seen), s.started, s.settled}
}
func (s *Session) restore(b json.RawMessage) error {
	return json.Unmarshal(b, s.e)
}
func restoreSession(v savedSession, provider p.Provider) (*Session, error) {
	opts := v.Options
	if opts.Runtime == nil {
		binding, err := provider.Binding(context.Background(), opts.GameID, opts.GameVersion)
		if err != nil {
			return nil, err
		}
		opts.Runtime = &binding
	}
	if opts.Runtime.Runtime.EngineVersion != v.EngineVersion {
		return nil, errors.New("对局引擎版本不匹配")
	}
	s := &Session{opts: opts, e: &remoteEngine{binding: *opts.Runtime, provider: provider, opts: opts}}
	if err := s.restore(v.State); err != nil {
		return nil, err
	}
	s.revision = v.Revision
	s.seen = v.Seen
	if s.seen == nil {
		s.seen = map[string]uint64{}
	}
	s.started = v.Started
	s.settled = v.Settled
	return s, nil
}
func (s *Session) index(seat int) int {
	if len(s.opts.Players) == 0 {
		if seat >= 0 && seat < s.opts.Capacity {
			return seat
		}
		return -1
	}
	for i, p := range s.opts.Players {
		if p.Seat == seat {
			return i
		}
	}
	return -1
}
func (s *Session) Owns(seat int, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.opts.Players {
		if p.Seat == seat && p.Key == key {
			return true
		}
	}
	return false
}
func (s *Session) Execute(seat int, a Action, id string, expected *uint64, now time.Time) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.revision, errors.New("对局已结束或重开")
	}
	i := s.index(seat)
	if i < 0 {
		return s.revision, errors.New("你没有本局玩家席位")
	}
	request := fmt.Sprintf("%d:%s", seat, id)
	if id != "" {
		if v, ok := s.seen[request]; ok {
			return v, nil
		}
	}
	if expected != nil && *expected != s.revision {
		return s.revision, errors.New("战局已更新，请等待最新状态后重试")
	}
	before := s.snapshot()
	if err := s.e.Apply(i, a, now.UnixMilli()); err != nil {
		_ = s.restore(before.State)
		return s.revision, err
	}
	s.revision++
	if id != "" {
		s.seen[request] = s.revision
	}
	if s.persist != nil {
		if err := s.persist(s.snapshot(), id, seat, a); err != nil {
			_ = s.restore(before.State)
			s.revision = before.Revision
			s.seen = before.Seen
			return s.revision, err
		}
	}
	return s.revision, nil
}
func (s *Session) Action(seat int, a map[string]any, now time.Time) error {
	_, err := s.Execute(seat, a, "", nil, now)
	return err
}
func (s *Session) Tick(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.settled {
		return false
	}
	before := s.snapshot()
	if !s.e.Tick(now.UnixMilli()) {
		return false
	}
	s.revision++
	if s.persist != nil {
		if err := s.persist(s.snapshot(), "", -1, Action{"type": "tick", "now": now.UnixMilli()}); err != nil {
			_ = s.restore(before.State)
			s.revision = before.Revision
			return false
		}
	}
	return true
}
func (s *Session) View(seat int, now time.Time) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Marshal(s.playerView(s.index(seat), now.UnixMilli()))
}
func (s *Session) PublicView(now time.Time) (json.RawMessage, error) { return s.View(-1, now) }
func (s *Session) Frame(seat int, now time.Time) (json.RawMessage, json.RawMessage, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(seat)
	v, _ := json.Marshal(s.playerView(i, now.UnixMilli()))
	m := s.e.Meta()
	m["server"] = true
	m["engine"] = s.opts.Runtime.Runtime.EngineVersion
	m["revision"] = s.revision
	m["seat"] = i
	m["room"] = s.opts.ID
	meta, _ := json.Marshal(m)
	return v, meta, s.revision
}
func (s *Session) Phase() string  { s.mu.Lock(); defer s.mu.Unlock(); return str(s.e.Meta()["phase"]) }
func (s *Session) RoomID() string { return s.opts.ID }
func (s *Session) Seats() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := []int{}
	if len(s.opts.Players) > 0 {
		for _, p := range s.opts.Players {
			a = append(a, p.Seat)
		}
	} else {
		for i := 0; i < s.opts.Capacity; i++ {
			a = append(a, i)
		}
	}
	return a
}
func (s *Session) Result() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result()
}
func (s *Session) result() map[string]any {
	r := s.e.Result()
	if r == nil {
		return nil
	}
	r = clone(r)
	rows, _ := r["players"].([]any)
	for _, raw := range rows {
		p, _ := raw.(map[string]any)
		idx := num(p["seat"])
		if idx >= 0 && idx < len(s.opts.Players) {
			p["seat"] = s.opts.Players[idx].Seat
		} else if len(s.opts.Players) > 0 {
			p["seat"] = -idx - 1
			p["bot"] = true
		}
	}
	r["durationSeconds"] = max(0, (time.Now().UnixMilli()-s.started)/1000)
	if n, ok := r["winnerSeat"]; ok && n != nil {
		idx := num(n)
		if idx >= 0 && idx < len(s.opts.Players) {
			r["winnerSeat"] = s.opts.Players[idx].Seat
		} else if len(s.opts.Players) > 0 {
			r["winnerSeat"] = nil
		}
	}
	return r
}

func (s *Session) Frames(now time.Time) (map[string]json.RawMessage, json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if remote, ok := s.e.(*remoteEngine); ok && len(remote.response.Views) == 0 {
		if err := remote.evaluate("view", -1, nil, now.UnixMilli()); err != nil {
			return nil, nil
		}
	}
	states := map[string]json.RawMessage{}
	mapping := map[string]int{}
	for i := 0; i < s.opts.Capacity; i++ {
		seat := i
		if len(s.opts.Players) > 0 {
			if i >= len(s.opts.Players) {
				continue
			}
			seat = s.opts.Players[i].Seat
		}
		key := fmt.Sprint(seat)
		states[key], _ = json.Marshal(s.playerView(i, now.UnixMilli()))
		mapping[key] = i
	}
	states["*"], _ = json.Marshal(s.playerView(-1, now.UnixMilli()))
	m := s.e.Meta()
	m["server"] = true
	m["engine"] = s.opts.Runtime.Runtime.EngineVersion
	m["protocol"] = p.Protocol
	m["revision"] = s.revision
	m["matchSeq"] = s.opts.MatchSeq
	m["seatMap"] = mapping
	m["room"] = s.opts.ID
	meta, _ := json.Marshal(m)
	return states, meta
}
func (s *Session) Settle(write func(map[string]any, int) error) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.settled {
		return false, nil
	}
	r := s.result()
	if r == nil {
		return false, nil
	}
	if err := write(r, s.opts.MatchSeq); err != nil {
		return false, err
	}
	s.settled = true
	if s.persist != nil {
		if err := s.persist(s.snapshot(), "", -1, nil); err != nil {
			s.settled = false
			return false, err
		}
	}
	return true, nil
}
func (s *Session) PendingSettlement() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && !s.settled && s.e.Result() != nil
}

func (s *Session) playerView(seat int, now int64) any {
	view := s.e.View(seat, now)
	m, ok := view.(map[string]any)
	if !ok {
		return view
	}
	if _, ok := m["serverNow"]; ok {
		m["serverNow"] = now
	}
	rows, _ := m["players"].([]any)
	defaults := []string{"cat", "dog", "fox", "panda", "rabbit", "penguin", "owl", "frog", "bear", "tiger", "koala", "robot"}
	for i, raw := range rows {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		avatar := "/avatars/" + defaults[i%len(defaults)] + ".png"
		if i < len(s.opts.Players) {
			avatar = "/avatars/default.png"
			if s.opts.Players[i].Avatar != "" {
				avatar = s.opts.Players[i].Avatar
			}
			p["name"] = s.opts.Players[i].Name
		}
		if s.resolveAvatar != nil {
			avatar = s.resolveAvatar(avatar)
		}
		p["avatar"] = avatar
	}
	return view
}

func clone[T any](v T) T {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var c T
	if err = json.Unmarshal(b, &c); err != nil {
		panic(err)
	}
	return c
}
func num(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	case string:
		n, _ := strconvAtoi(t)
		return n
	}
	return 0
}
func str(v any) string { s, _ := v.(string); return s }
func flag(v any) bool  { b, _ := v.(bool); return b }
func integer(a Action, k string) (int, error) {
	v, ok := a[k]
	if !ok {
		return 0, fmt.Errorf("缺少 %s", k)
	}
	n := num(v)
	switch v.(type) {
	case int, int64, float64, json.Number:
	default:
		return 0, fmt.Errorf("%s 必须是整数", k)
	}
	if f, ok := v.(float64); ok && f != float64(n) {
		return 0, fmt.Errorf("%s 必须是整数", k)
	}
	return n, nil
}
func has[T comparable](list []T, v T) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
func uniq[T comparable](a []T) []T {
	r := []T{}
	for _, v := range a {
		if !has(r, v) {
			r = append(r, v)
		}
	}
	return r
}
func check(ok bool, msg string) error {
	if !ok {
		return errors.New(msg)
	}
	return nil
}
func decodeConfig[T any](m map[string]any, defaults T) (T, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return defaults, err
	}
	err = json.Unmarshal(b, &defaults)
	return defaults, err
}
func randomStep(seed *uint32, n int) int {
	x := *seed
	if x == 0 {
		x = 1
	}
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	*seed = x
	if n <= 0 {
		return 0
	}
	return int(uint64(x) * uint64(n) >> 32)
}
func shuffle[T any](a []T, seed *uint32) {
	for i := len(a) - 1; i > 0; i-- {
		j := randomStep(seed, i+1)
		a[i], a[j] = a[j], a[i]
	}
}
func intptr(n int) *int          { return &n }
func stringptr(v string) *string { return &v }
