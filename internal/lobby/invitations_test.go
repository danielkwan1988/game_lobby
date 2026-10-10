package lobby

import (
	"encoding/json"
	"github.com/o-daniel-guan/upside-down-lobby/internal/friends"
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
	"strings"
	"testing"
)

func TestFriendInvitationsRespectRecipientPasswordCapacityAndLifecycle(t *testing.T) {
	r, db := newRepo(t)
	ctx := t.Context()
	f := friends.NewRepository(db.DB)
	m := message.NewRepository(db.DB)
	for _, id := range []uint64{2, 3} {
		if _, err := f.SendRequest(ctx, 1, id); err != nil {
			t.Fatal(err)
		}
		if err := f.Respond(ctx, id, 1, true); err != nil {
			t.Fatal(err)
		}
	}
	room := createRoom(t, r, userOccupant(1, "玩家1"), "secret-room-password", 4)
	if err := r.Invite(ctx, room.ID, 4, []uint64{2}); err == nil {
		t.Fatal("non-member invited")
	}
	if err := r.Invite(ctx, room.ID, 1, []uint64{2, 4}); err == nil {
		t.Fatal("non-friend invited")
	}
	page, _ := m.Inbox(ctx, 2, "all", 1, 20, message.TypeRoomInvitation)
	if page.Total != 0 {
		t.Fatal("partial batch notification")
	}
	if err := r.Invite(ctx, room.ID, 1, []uint64{2, 3}); err != nil {
		t.Fatal(err)
	}
	if err := r.Invite(ctx, room.ID, 1, []uint64{2}); err != nil {
		t.Fatal(err)
	}
	page, err := m.Inbox(ctx, 2, "all", 1, 20, message.TypeRoomInvitation)
	if err != nil || page.Total != 1 {
		t.Fatal(page, err)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "secret-room-password") {
		t.Fatal("room password leaked")
	}
	id := page.Messages[0].ReferenceID
	if _, err = r.AcceptInvitation(ctx, id, userOccupant(3, "玩家3")); err == nil {
		t.Fatal("another recipient used invitation")
	}
	joined, err := r.AcceptInvitation(ctx, id, userOccupant(2, "玩家2"))
	if err != nil || joined.CurrentPlayers != 2 {
		t.Fatal(joined, err)
	}
	joined, err = r.AcceptInvitation(ctx, id, userOccupant(2, "玩家2"))
	if err != nil || joined.CurrentPlayers != 2 {
		t.Fatal("join not idempotent", joined, err)
	}
	updated, _ := m.FindByID(ctx, page.Messages[0].ID)
	if updated.ActionStatus != "accepted" || updated.Status != "read" {
		t.Fatal(updated)
	}
	if _, err = r.Start(ctx, room.ID, userOccupant(1, "玩家1"), 2); err != nil {
		t.Fatal(err)
	}
	third, _ := m.Inbox(ctx, 3, "all", 1, 20, message.TypeRoomInvitation)
	if _, err = r.AcceptInvitation(ctx, third.Messages[0].ReferenceID, userOccupant(3, "玩家3")); err == nil {
		t.Fatal("joined after game started")
	}
}

func TestInviteNeverOverfillsRoom(t *testing.T) {
	r, db := newRepo(t)
	ctx := t.Context()
	f := friends.NewRepository(db.DB)
	for _, id := range []uint64{2, 3} {
		_, _ = f.SendRequest(ctx, 1, id)
		if err := f.Respond(ctx, id, 1, true); err != nil {
			t.Fatal(err)
		}
	}
	room := createRoom(t, r, userOccupant(1, "玩家1"), "", 2)
	if err := r.Invite(ctx, room.ID, 1, []uint64{2, 3}); err != nil {
		t.Fatal(err)
	}
	m := message.NewRepository(db.DB)
	a, _ := m.Inbox(ctx, 2, "all", 1, 20, message.TypeRoomInvitation)
	b, _ := m.Inbox(ctx, 3, "all", 1, 20, message.TypeRoomInvitation)
	if _, err := r.AcceptInvitation(ctx, a.Messages[0].ReferenceID, userOccupant(2, "玩家2")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AcceptInvitation(ctx, b.Messages[0].ReferenceID, userOccupant(3, "玩家3")); err != ErrRoomFull {
		t.Fatal(err)
	}
	latest, _ := r.Find(ctx, room.ID)
	if latest.CurrentPlayers != 2 {
		t.Fatal(latest.CurrentPlayers)
	}
}
