package gameservice

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const Protocol = "lobby-game/1"

type Action = map[string]any
type Player struct {
	Seat   int    `json:"seat"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
}
type Options struct {
	ID          string         `json:"id"`
	GameID      string         `json:"gameId"`
	GameVersion string         `json:"gameVersion"`
	MatchSeq    int            `json:"matchSeq"`
	Capacity    int            `json:"capacity"`
	MaxPlayers  int            `json:"maxPlayers,omitempty"`
	HostSeat    int            `json:"hostSeat"`
	Mode        string         `json:"mode"`
	Scapegoat   bool           `json:"scapegoat,omitempty"`
	Players     []Player       `json:"players"`
	Names       []string       `json:"names"`
	HumanSeats  []int          `json:"humanSeats"`
	AutoReady   bool           `json:"autoReady"`
	Seed        uint32         `json:"seed"`
	Config      map[string]any `json:"config"`
}
type Engine interface {
	Apply(int, Action, int64) error
	Tick(int64) bool
	View(int, int64) any
	Meta() map[string]any
	Result() map[string]any
}
type Info struct {
	Protocol      string `json:"protocol"`
	GameID        string `json:"gameId"`
	EngineVersion string `json:"engineVersion"`
}
type Request struct {
	Protocol      string          `json:"protocol"`
	GameID        string          `json:"gameId"`
	EngineVersion string          `json:"engineVersion"`
	Operation     string          `json:"operation"`
	Options       json.RawMessage `json:"options"`
	State         json.RawMessage `json:"state,omitempty"`
	Seat          int             `json:"seat"`
	Action        Action          `json:"action,omitempty"`
	Now           int64           `json:"now"`
}
type Response struct {
	Protocol      string                     `json:"protocol"`
	EngineVersion string                     `json:"engineVersion"`
	State         json.RawMessage            `json:"state"`
	Views         map[string]json.RawMessage `json:"views"`
	Meta          map[string]any             `json:"meta"`
	Result        map[string]any             `json:"result,omitempty"`
	Capacity      int                        `json:"capacity"`
	Changed       bool                       `json:"changed"`
	Error         string                     `json:"error,omitempty"`
}
type Service struct {
	GameID, Version string
	Create          func(Options, int64) (Engine, error)
	Restore         func(json.RawMessage) (Engine, error)
	Prepare         func(*Options) error
}

func Normalize(o *Options) error {
	if len(o.Players) > 0 {
		o.Names = []string{}
		o.HumanSeats = []int{}
		for i, p := range o.Players {
			o.Names = append(o.Names, p.Name)
			o.HumanSeats = append(o.HumanSeats, i)
		}
	}
	if o.Capacity == 0 {
		o.Capacity = len(o.Names)
	}
	if o.Capacity < 1 || o.Capacity > 64 {
		return errors.New("player count out of range")
	}
	for len(o.Names) < o.Capacity {
		o.Names = append(o.Names, fmt.Sprintf("机器人%d", len(o.Names)+1))
	}
	if o.Config == nil {
		o.Config = map[string]any{}
	}
	if o.Seed == 0 {
		var seed [4]byte
		if _, err := rand.Read(seed[:]); err != nil {
			return err
		}
		o.Seed = binary.LittleEndian.Uint32(seed[:])
		if o.Seed == 0 {
			o.Seed = 1
		}
	}
	return nil
}
func (s Service) Evaluate(req Request) (out Response) {
	out = Response{Protocol: Protocol, EngineVersion: s.Version}
	defer func() {
		if p := recover(); p != nil {
			out = Response{Protocol: Protocol, EngineVersion: s.Version, Error: fmt.Sprint(p)}
		}
	}()
	fail := func(err error) Response { out.Error = err.Error(); return out }
	if req.Protocol != Protocol || req.GameID != s.GameID || req.EngineVersion != s.Version {
		return fail(errors.New("service identity mismatch"))
	}
	var o Options
	if err := json.Unmarshal(req.Options, &o); err != nil {
		return fail(err)
	}
	if o.Config == nil {
		o.Config = map[string]any{}
	}
	if s.Prepare != nil {
		if err := s.Prepare(&o); err != nil {
			return fail(err)
		}
	}
	if err := Normalize(&o); err != nil {
		return fail(err)
	}
	var e Engine
	var err error
	if req.Operation == "create" {
		e, err = s.Create(o, req.Now)
	} else {
		e, err = s.Restore(req.State)
	}
	if err != nil {
		return fail(err)
	}
	switch req.Operation {
	case "create":
		out.Changed = true
	case "apply":
		if err = e.Apply(req.Seat, req.Action, req.Now); err != nil {
			return fail(err)
		}
		out.Changed = true
	case "tick":
		out.Changed = e.Tick(req.Now)
	case "view":
	default:
		return fail(errors.New("unknown operation"))
	}
	out.State, err = json.Marshal(e)
	if err != nil {
		return fail(err)
	}
	out.Capacity = o.Capacity
	out.Meta = e.Meta()
	out.Result = e.Result()
	out.Views = map[string]json.RawMessage{}
	for i := -1; i < o.Capacity; i++ {
		key := strconv.Itoa(i)
		if i == -1 {
			key = "*"
		}
		raw, err := json.Marshal(e.View(i, req.Now))
		if err != nil {
			return fail(err)
		}
		out.Views[key] = raw
	}
	return out
}
func (s Service) Handler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Info{Protocol, s.GameID, s.Version})
	})
	mux.HandleFunc("POST /v1/evaluate", func(w http.ResponseWriter, r *http.Request) {
		var req Request
		r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Evaluate(req))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (s Service) Run() error {
	token := os.Getenv("GAME_SERVICE_TOKEN")
	if token == "" {
		return errors.New("GAME_SERVICE_TOKEN is required")
	}
	host := os.Getenv("GAME_SERVICE_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := os.Getenv("GAME_SERVICE_PORT")
	if port == "" {
		port = "8080"
	}
	server := &http.Server{Addr: host + ":" + port, Handler: s.Handler(token), ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, ReadHeaderTimeout: 5 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	err := server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
