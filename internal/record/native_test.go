package record

import "testing"

func TestNativeSettlementIsTrustedAndIdempotent(t *testing.T) {
	h := newServiceHarness(t)
	a := h.user(t, "native-a@example.com", "native-a")
	b := h.user(t, "native-b@example.com", "native-b")
	owner := userOccupant(a)
	room := h.startedRoom(t, owner, userOccupant(b))
	result := map[string]any{"winnerSeat": 1, "winnerName": "native-b", "turnCount": 12, "durationSeconds": 30, "players": []any{map[string]any{"seat": 0, "outcome": "loss", "finalScore": 0}, map[string]any{"seat": 1, "outcome": "win", "finalScore": 100}}}
	for i := 0; i < 3; i++ {
		if err := h.service.RecordNative(t.Context(), room.ID, result, int(room.MatchSeq)); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []uint64{a.ID, b.ID} {
		page, err := h.records.ListForAccount(t.Context(), u, "", 1, 20)
		if err != nil || page.Total != 1 {
			t.Fatal("duplicate or missing result", page, err)
		}
	}
	if _, err := h.rooms.Restart(t.Context(), room.ID, owner); err != nil {
		t.Fatal(err)
	}
	next, err := h.rooms.Start(t.Context(), room.ID, owner, 2)
	if err != nil {
		t.Fatal(err)
	}
	if next.MatchSeq == room.MatchSeq {
		t.Fatal("match identity reused")
	}
	if err := h.service.RecordNative(t.Context(), room.ID, result, int(room.MatchSeq)); err == nil {
		t.Fatal("old match settled into new game")
	}
}
