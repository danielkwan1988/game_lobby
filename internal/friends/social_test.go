package friends

import (
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
	"testing"
)

func TestRequestsCanBeAnsweredOnlyByTheirRecipientAndOnlyOnce(t *testing.T) {
	r, m := newRepo(t)
	ctx := t.Context()
	if _, err := r.SendRequest(ctx, 1, 2); err != nil {
		t.Fatal(err)
	}
	page, err := m.Inbox(ctx, 2, "all", 1, 20, message.TypeFriendRequest)
	if err != nil || page.Total != 1 {
		t.Fatal(page, err)
	}
	request := page.Messages[0]
	if request.ActionStatus != "pending" {
		t.Fatal(request)
	}
	if err = r.RespondMessage(ctx, 3, request.ID, true); err == nil {
		t.Fatal("non-recipient accepted request")
	}
	if err = r.RespondMessage(ctx, 2, request.ID, true); err != nil {
		t.Fatal(err)
	}
	updated, err := m.FindByID(ctx, request.ID)
	if err != nil || updated.ActionStatus != "accepted" || updated.Status != "read" {
		t.Fatal(updated, err)
	}
	if err = r.RespondMessage(ctx, 2, request.ID, false); err == nil {
		t.Fatal("answered twice")
	}
	if err = r.SetRemark(ctx, 1, 2, "一起玩桌游"); err != nil {
		t.Fatal(err)
	}
	mine, err := r.List(ctx, 1)
	if err != nil || mine[0].Remark != "一起玩桌游" {
		t.Fatal(mine, err)
	}
	other, err := r.List(ctx, 2)
	if err != nil || other[0].Remark != "" {
		t.Fatal("remark leaked", other, err)
	}
	if err = r.Remove(ctx, 1, 2); err != nil {
		t.Fatal(err)
	}
	deleted, err := m.Inbox(ctx, 2, "all", 1, 20, message.TypeFriendRemoved)
	if err != nil || deleted.Total != 1 {
		t.Fatal(deleted, err)
	}
	if err = r.SetRemark(ctx, 1, 2, "bad"); err == nil {
		t.Fatal("nonfriend remark accepted")
	}
	if _, err = r.SendRequest(ctx, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err = r.RespondMessage(ctx, 2, request.ID, true); err == nil {
		t.Fatal("old message accepted a fresh request")
	}
	page, err = m.Inbox(ctx, 2, "unread", 1, 20, message.TypeFriendRequest)
	if err != nil || page.Total != 1 {
		t.Fatal(page, err)
	}
	if err = r.RespondMessage(ctx, 2, page.Messages[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err = r.SendRequest(ctx, 2, 1); err != nil {
		t.Fatal("reverse retry", err)
	}
}
