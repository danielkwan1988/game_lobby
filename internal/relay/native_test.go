package relay

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"
)

func TestNativePrivateReconnectAndStaleSocket(t *testing.T) {
	h := NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	h.SetNative("room")
	a, b, c := &fakeConn{}, &fakeConn{}, &fakeConn{}
	host := NewMember("host", 0, "host", "", false, false, a)
	guest := NewMember("guest", 3, "guest", "", false, false, b)
	observer := NewMember("watch", -1, "watch", "", true, true, c)
	for _, m := range []*Member{host, guest, observer} {
		if err := h.Join("room", m, 0); err != nil {
			t.Fatal(err)
		}
	}
	views := map[string]json.RawMessage{"0": json.RawMessage(`{"secret":"host"}`), "3": json.RawMessage(`{"secret":"guest"}`), "*": json.RawMessage(`{"public":true}`)}
	meta := json.RawMessage(`{"engine":"go-1","revision":2,"matchSeq":1,"seatMap":{"0":0,"3":1}}`)
	h.BroadcastStates("room", views, meta)
	for i, conn := range []*fakeConn{a, b, c} {
		m, ok := conn.lastOfType(TypeState)
		if !ok || len(m.States) != 0 {
			t.Fatal("no personalized state", m)
		}
		expected := []string{"0", "3", "*"}[i]
		if string(m.State) != string(views[expected]) {
			t.Fatal(m)
		}
		var private map[string]any
		_ = json.Unmarshal(m.Meta, &private)
		if _, ok := private["seatMap"]; ok {
			t.Fatal("unnecessary mapping leak")
		}
	}
	freshConn := &fakeConn{}
	fresh := NewMember("guest", 3, "guest", "", false, false, freshConn)
	if err := h.Join("room", fresh, 0); err != nil {
		t.Fatal(err)
	}
	if h.LeaveMember("room", guest) {
		t.Fatal("old socket evicted the reconnected member")
	}
	if m, ok := freshConn.lastOfType(TypeState); !ok || string(m.State) != string(views["3"]) {
		t.Fatal("reconnect replay mismatch")
	}
	h.LeaveMember("room", host)
	if c.countOfType(TypeHostLeft) != 0 {
		t.Fatal("native game paused for host")
	}
	h.BroadcastStates("room", map[string]json.RawMessage{"3": json.RawMessage(`{"stale":true}`)}, json.RawMessage(`{"engine":"go-1","revision":1,"matchSeq":1}`))
	if m, _ := freshConn.lastOfType(TypeState); string(m.State) != string(views["3"]) {
		t.Fatal("state regressed")
	}
}
