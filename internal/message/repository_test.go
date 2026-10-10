package message

import (
	"context"
	"errors"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

func newRepo(t *testing.T) (*Repository, *store.DB) {
	t.Helper()
	db := store.NewTestDB(t)
	if _, err := db.Exec(`INSERT INTO users (id, username, nickname, role) VALUES (1,'player','玩家1','user')`); err != nil {
		t.Fatalf("seed player: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO users (id, username, nickname, role) VALUES (2,'boss','管理员','super_admin')`); err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO users (id, username, nickname, role) VALUES (3,'other','玩家2','user')`); err != nil {
		t.Fatalf("seed other: %v", err)
	}
	return NewRepository(db.DB), db
}

func TestSendToAdminStoresThread(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	sent, err := repo.SendToAdmin(ctx, 1, TypeGeneral, "  反馈建议  ", "  希望增加围棋  ")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if sent.Subject != "反馈建议" || sent.Content != "希望增加围棋" {
		t.Fatalf("fields not trimmed: %#v", sent)
	}
	if sent.Direction != ToAdmin || sent.Status != "unread" {
		t.Fatalf("unexpected routing: %#v", sent)
	}
	if sent.ReceiverID != nil {
		t.Fatal("admin group messages must not pin a receiver id")
	}
	if sent.SenderName != "玩家1" {
		t.Fatalf("sender name = %q", sent.SenderName)
	}
}

func TestSendToAdminRejectsEmptyAndOversized(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	if _, err := repo.SendToAdmin(ctx, 1, TypeGeneral, "   ", "内容"); !errors.Is(err, ErrEmptyBody) {
		t.Fatalf("err = %v, want ErrEmptyBody", err)
	}
	if _, err := repo.SendToAdmin(ctx, 1, TypeGeneral, "主题", ""); !errors.Is(err, ErrEmptyBody) {
		t.Fatalf("err = %v, want ErrEmptyBody", err)
	}
	long := make([]rune, 201)
	for index := range long {
		long[index] = '字'
	}
	if _, err := repo.SendToAdmin(ctx, 1, TypeGeneral, string(long), "内容"); err == nil {
		t.Fatal("oversized subject accepted")
	}
}

func TestSystemTypeCannotBeForgedByUsers(t *testing.T) {
	repo, _ := newRepo(t)
	sent, err := repo.SendToAdmin(context.Background(), 1, TypeSystem, "伪造系统通知", "内容")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if sent.Type != TypeGeneral {
		t.Fatalf("type = %q, want general (system is reserved)", sent.Type)
	}
}

func TestReplyRoutesBackToSenderAndMarksThread(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	original, err := repo.SendToAdmin(ctx, 1, TypeGeneral, "咨询", "怎么创建房间？")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	reply, err := repo.Reply(ctx, 2, original.ID, "点击游戏图标后即可创建")
	if err != nil {
		t.Fatalf("reply: %v", err)
	}
	if reply.Direction != ToUser || reply.Type != TypeSystem {
		t.Fatalf("reply routing wrong: %#v", reply)
	}
	if reply.ReceiverID == nil || *reply.ReceiverID != 1 {
		t.Fatalf("reply must target the original sender: %#v", reply.ReceiverID)
	}
	if reply.ParentID == nil || *reply.ParentID != original.ID {
		t.Fatalf("reply must link the parent: %#v", reply.ParentID)
	}
	if reply.Subject != "回复：咨询" {
		t.Fatalf("subject = %q", reply.Subject)
	}

	refreshed, err := repo.FindByID(ctx, original.ID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if refreshed.Status != "replied" {
		t.Fatalf("original status = %q, want replied", refreshed.Status)
	}
}

func TestReplyRejectsUnknownThread(t *testing.T) {
	repo, _ := newRepo(t)
	if _, err := repo.Reply(context.Background(), 2, 9999, "内容"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestInboxOutboxAndAdminInbox(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	first, _ := repo.SendToAdmin(ctx, 1, TypeGeneral, "问题一", "内容一")
	if _, err := repo.SendToAdmin(ctx, 1, TypeDeveloperApply, "申请开发者", "我想上传游戏"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, err := repo.SendToAdmin(ctx, 3, TypeGeneral, "别人的问题", "内容"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, err := repo.Reply(ctx, 2, first.ID, "已处理"); err != nil {
		t.Fatalf("reply: %v", err)
	}

	outbox, err := repo.Outbox(ctx, 1, 1, 20)
	if err != nil {
		t.Fatalf("outbox: %v", err)
	}
	if outbox.Total != 2 {
		t.Fatalf("outbox total = %d, want 2 (only own threads)", outbox.Total)
	}

	inbox, err := repo.Inbox(ctx, 1, "all", 1, 20)
	if err != nil {
		t.Fatalf("inbox: %v", err)
	}
	if inbox.Total != 1 || inbox.Messages[0].Content != "已处理" {
		t.Fatalf("inbox = %#v", inbox)
	}

	adminAll, err := repo.AdminInbox(ctx, "", "all", 1, 20)
	if err != nil {
		t.Fatalf("admin inbox: %v", err)
	}
	if adminAll.Total != 3 {
		t.Fatalf("admin inbox total = %d, want 3", adminAll.Total)
	}

	adminApplies, err := repo.AdminInbox(ctx, TypeDeveloperApply, "all", 1, 20)
	if err != nil {
		t.Fatalf("admin filter: %v", err)
	}
	if adminApplies.Total != 1 || adminApplies.Messages[0].Type != TypeDeveloperApply {
		t.Fatalf("type filter broken: %#v", adminApplies)
	}
}

func TestMarkReadIsScopedToRecipient(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	original, _ := repo.SendToAdmin(ctx, 1, TypeGeneral, "主题", "内容")
	reply, err := repo.Reply(ctx, 2, original.ID, "回复内容")
	if err != nil {
		t.Fatalf("reply: %v", err)
	}

	if err := repo.MarkRead(ctx, reply.ID, 3, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden for a stranger", err)
	}
	if err := repo.MarkRead(ctx, reply.ID, 1, false); err != nil {
		t.Fatalf("recipient must mark read: %v", err)
	}

	refreshed, _ := repo.FindByID(ctx, reply.ID)
	if refreshed.Status != "read" || refreshed.ReadAt == nil {
		t.Fatalf("status = %q readAt = %v", refreshed.Status, refreshed.ReadAt)
	}
	if err := repo.MarkRead(ctx, original.ID, 2, true); err != nil {
		t.Fatalf("admin must mark admin-directed mail read: %v", err)
	}
}

func TestUnreadCounts(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	original, _ := repo.SendToAdmin(ctx, 1, TypeGeneral, "主题", "内容")
	if count, err := repo.AdminUnreadCount(ctx); err != nil || count != 1 {
		t.Fatalf("admin unread = %d err = %v, want 1", count, err)
	}
	if count, err := repo.UnreadCount(ctx, 1); err != nil || count != 0 {
		t.Fatalf("user unread = %d err = %v, want 0", count, err)
	}
	if _, err := repo.Reply(ctx, 2, original.ID, "回复"); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if count, err := repo.UnreadCount(ctx, 1); err != nil || count != 1 {
		t.Fatalf("user unread = %d err = %v, want 1", count, err)
	}
	if count, err := repo.AdminUnreadCount(ctx); err != nil || count != 0 {
		t.Fatalf("admin unread = %d err = %v, want 0 after replying", count, err)
	}
}

func TestPagingClampsBadInput(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	for index := 0; index < 5; index++ {
		if _, err := repo.SendToAdmin(ctx, 1, TypeGeneral, "主题", "内容"); err != nil {
			t.Fatalf("send: %v", err)
		}
	}
	page, err := repo.Outbox(ctx, 1, -3, 9999)
	if err != nil {
		t.Fatalf("outbox: %v", err)
	}
	if page.Page != 1 || page.PageSize != 10 {
		t.Fatalf("paging not clamped: page=%d size=%d", page.Page, page.PageSize)
	}
	if len(page.Messages) != 5 {
		t.Fatalf("messages = %d, want 5", len(page.Messages))
	}
}
