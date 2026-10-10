package lobby

import (
	"testing"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
)

func TestRoomSettingsPermissionsModesAndNextMatch(t *testing.T) {
	h := newHarness(t)
	owner := h.guestToken(t, "owner")
	guest := h.guestToken(t, "guest")
	_, room := h.call(t, "POST", "/api/rooms", owner, map[string]any{"gameId": "demo-game", "mode": "standard"})
	id := room["id"].(string)
	path := "/api/rooms/" + id
	request := map[string]any{"mode": "party", "maxPlayers": 4, "config": map[string]any{}}
	if code, _ := h.call(t, "PUT", path+"/settings", guest, request); code != 403 {
		t.Fatal(code)
	}
	if code, _ := h.call(t, "PUT", path+"/settings", owner, map[string]any{"mode": "missing"}); code != 400 {
		t.Fatal(code)
	}
	if code, _ := h.call(t, "PUT", path+"/settings", owner, map[string]any{"mode": "party", "maxPlayers": 9}); code != 400 {
		t.Fatal(code)
	}
	_, _ = h.call(t, "POST", path+"/join", guest, map[string]any{})
	socket := h.connect(t, guest, id)
	readFrame(t, socket, relay.TypeWelcome)
	if code, updated := h.call(t, "PUT", path+"/settings", owner, request); code != 200 || updated["mode"] != "party" || updated["maxPlayers"] != float64(4) {
		t.Fatal(code, updated)
	}
	readFrame(t, socket, "room-settings-updated")
	if code, _ := h.call(t, "POST", path+"/start", owner, nil); code != 200 {
		t.Fatal(code)
	}
	if code, _ := h.call(t, "PUT", path+"/settings", owner, request); code != 409 {
		t.Fatal(code)
	}
	if _, err := h.rooms.Finish(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	request = map[string]any{"mode": "standard", "maxPlayers": 2, "config": map[string]any{"boardSize": 13}}
	code, updated := h.call(t, "PUT", path+"/settings", owner, request)
	if code != 200 || updated["status"] != "waiting" || updated["config"].(map[string]any)["boardSize"] != float64(13) {
		t.Fatal(code, updated)
	}
	if code, _ := h.call(t, "POST", path+"/start", owner, nil); code != 200 {
		t.Fatal(code)
	}
	final, err := h.rooms.Find(t.Context(), id)
	if err != nil || final.MatchSeq != 2 || final.Mode != "standard" || final.Config["boardSize"] != float64(13) {
		t.Fatal(final, err)
	}
}

func TestShrinkRoomRetainsOccupantsAndRefreshesSocketSeats(t *testing.T) {
	h := newHarness(t)
	tokens := []string{}
	for _, name := range []string{"owner", "second", "third", "fourth"} {
		tokens = append(tokens, h.guestToken(t, name))
	}
	_, created := h.call(t, "POST", "/api/rooms", tokens[0], map[string]any{"gameId": "demo-game", "mode": "party"})
	id := created["id"].(string)
	path := "/api/rooms/" + id
	for _, token := range tokens[1:] {
		h.call(t, "POST", path+"/join", token, map[string]any{})
	}
	settings := map[string]any{"mode": "standard", "maxPlayers": 2, "config": map[string]any{"boardSize": 11}}
	if code, _ := h.call(t, "PUT", path+"/settings", tokens[0], settings); code != 409 {
		t.Fatal("dropped occupied seats", code)
	}
	for _, token := range tokens[1:3] {
		h.call(t, "POST", path+"/leave", token, nil)
	}
	socket := h.connect(t, tokens[3], id)
	readFrame(t, socket, relay.TypeWelcome)
	code, updated := h.call(t, "PUT", path+"/settings", tokens[0], settings)
	if code != 200 {
		t.Fatal(updated)
	}
	readFrame(t, socket, "room-settings-updated")
	_ = socket.SetReadDeadline(time.Now().Add(time.Second))
	var frame relay.Message
	if err := socket.ReadJSON(&frame); err == nil {
		t.Fatal("old seat connection was retained")
	}
	newSocket := h.connect(t, tokens[3], id)
	welcome := readFrame(t, newSocket, relay.TypeWelcome)
	if welcome.Seat == nil || *welcome.Seat != 1 {
		t.Fatal(welcome)
	}
	room, err := h.rooms.Find(t.Context(), id)
	if err != nil || room.CurrentPlayers != 2 || len(room.Players) != 2 {
		t.Fatal(room, err)
	}
	for _, p := range room.Players {
		if p.SeatIndex < 0 || p.SeatIndex > 1 {
			t.Fatal(p)
		}
	}
}
