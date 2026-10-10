package gameserver

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameruntime"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
	_ "modernc.org/sqlite"
)

func TestArbitraryServiceGamePersistencePrivacyAndRetry(t *testing.T) {
	db := store.NewTestDB(t)
	id := "unlisted-independent-game"
	if _, err := db.Exec(`INSERT INTO games(id,name,status,min_players,max_players) VALUES (?,?,'published',2,2)`, id, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO rooms(id,code,game_id,game_version,status,match_seq) VALUES ('r','TEST',?,'1.0.0','playing',1)`, id); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var unavailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-key" {
			http.Error(w, "denied", 401)
			return
		}
		if r.URL.Path == "/v1/info" {
			_ = json.NewEncoder(w).Encode(p.Info{Protocol: p.Protocol, GameID: id, EngineVersion: "rules-v9"})
			return
		}
		if unavailable.Load() {
			http.Error(w, "offline", 503)
			return
		}
		var req p.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var state struct {
			Count int `json:"count"`
			Turn  int `json:"turn"`
		}
		if req.Operation != "create" {
			_ = json.Unmarshal(req.State, &state)
		}
		out := p.Response{Protocol: p.Protocol, EngineVersion: "rules-v9", Capacity: 2, Meta: map[string]any{"phase": "battle", "inGame": true}, Views: map[string]json.RawMessage{}}
		if req.Operation == "apply" {
			calls.Add(1)
			if req.Seat != state.Turn {
				out.Error = "not your turn"
			} else if req.Action["type"] == "invalid" {
				state.Count = 999
				out.Error = "invalid action"
			} else {
				state.Count++
				state.Turn = 1 - state.Turn
			}
			out.Changed = true
		}
		out.State, _ = json.Marshal(state)
		for _, key := range []string{"0", "1", "*"} {
			view := map[string]any{"count": state.Count, "players": []any{map[string]any{"id": 0}, map[string]any{"id": 1}}}
			if key != "*" {
				view["secret"] = "private-" + key
			}
			out.Views[key], _ = json.Marshal(view)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer server.Close()
	provider := gameruntime.New(db.DB, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer provider.Close()
	binding := p.Binding{GameID: id, GameVersion: "1.0.0", Runtime: p.Runtime{Protocol: p.Protocol, EngineVersion: "rules-v9", Kind: "external", URL: server.URL}, Credential: "private-key"}
	if err := provider.Register(t.Context(), binding); err != nil {
		t.Fatal(err)
	}
	manager := NewManager()
	manager.SetDB(db.DB)
	manager.SetProvider(provider)
	s, err := manager.Start(SessionOptions{ID: "r", GameID: id, GameVersion: "1.0.0", MatchSeq: 1, Capacity: 2, Players: []Player{{Seat: 2, Key: "a", Name: "Alice", Avatar: "/avatars/fox.png"}, {Seat: 5, Key: "b", Name: "Bob"}}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if revision, err := s.Execute(2, Action{"type": "add"}, "duplicate", nil, time.Now()); err != nil || revision != 2 {
				t.Error(revision, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate execution", calls.Load())
	}
	for _, seat := range []int{2, 5, -1} {
		raw, _ := s.View(seat, time.Now())
		var v map[string]any
		_ = json.Unmarshal(raw, &v)
		if v["count"] != float64(1) {
			t.Fatal(v)
		}
		want := map[int]string{2: "private-0", 5: "private-1"}[seat]
		if seat == -1 {
			if _, ok := v["secret"]; ok {
				t.Fatal("public secret")
			}
		} else if v["secret"] != want {
			t.Fatal("wrong private view")
		}
	}
	if _, err = s.Execute(5, Action{"type": "invalid"}, "bad", nil, time.Now()); err == nil {
		t.Fatal("accepted invalid action")
	}
	persist := s.persist
	s.persist = func(savedSession, string, int, Action) error { return errors.New("storage failure") }
	if _, err = s.Execute(5, Action{"type": "add"}, "retry", nil, time.Now()); err == nil {
		t.Fatal("unpersisted action accepted")
	}
	s.persist = persist
	unavailable.Store(true)
	if _, err = s.Execute(5, Action{"type": "add"}, "retry", nil, time.Now()); err == nil {
		t.Fatal("offline service accepted action")
	}
	unavailable.Store(false)
	restored := NewManager()
	restored.SetDB(db.DB)
	restored.SetProvider(provider)
	if err = restored.Load(); err != nil {
		t.Fatal(err)
	}
	again := restored.Get("r")
	if rev, err := again.Execute(2, Action{"type": "add"}, "duplicate", nil, time.Now()); err != nil || rev != 2 {
		t.Fatal("dedup lost on restart", rev, err)
	}
	if rev, err := again.Execute(5, Action{"type": "add"}, "retry", nil, time.Now()); err != nil || rev != 3 {
		t.Fatal("retry failed", rev, err)
	}
	var actions int
	if err = db.QueryRow(`SELECT COUNT(*) FROM game_actions WHERE room_id='r'`).Scan(&actions); err != nil || actions != 2 {
		t.Fatal(actions, err)
	}
	t.Run("legacy snapshot with one database connection", func(t *testing.T) {
		legacy := again.snapshot()
		legacy.Options.Runtime = nil
		legacy.State = again.e.(*remoteEngine).response.State
		raw, err := json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`UPDATE game_sessions SET snapshot=? WHERE room_id='r'`, string(raw)); err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		migrated := NewManager()
		migrated.SetDB(db.DB)
		migrated.SetProvider(provider)
		done := make(chan error, 1)
		go func() { done <- migrated.Load() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			db.SetMaxOpenConns(2)
			<-done
			t.Fatal("legacy lookup blocked by open snapshot rows")
		}
		if rev, err := migrated.Get("r").Execute(2, Action{"type": "add"}, "after-migration", nil, time.Now()); err != nil || rev != 4 {
			t.Fatal("legacy state did not resume", rev, err)
		}
	})
}
