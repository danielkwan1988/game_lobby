package developer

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
	seed := []struct {
		id       int
		username string
		role     string
	}{
		{1, "player", "user"},
		{2, "boss", "super_admin"},
		{3, "other", "user"},
	}
	for _, row := range seed {
		if _, err := db.Exec(`INSERT INTO users (id, username, nickname, role) VALUES (?, ?, ?, ?)`,
			row.id, row.username, row.username, row.role); err != nil {
			t.Fatalf("seed %s: %v", row.username, err)
		}
	}
	return NewRepository(db.DB), db
}

func developerFlag(t *testing.T, db *store.DB, userID int) (int, string) {
	t.Helper()
	var flag int
	var status string
	if err := db.QueryRow(`SELECT is_developer, developer_apply_status FROM users WHERE id = ?`, userID).
		Scan(&flag, &status); err != nil {
		t.Fatalf("read flags: %v", err)
	}
	return flag, status
}

func TestApplyCreatesPendingAndSyncsUser(t *testing.T) {
	repo, db := newRepo(t)
	ctx := context.Background()

	application, err := repo.Apply(ctx, 1, "  我想上传棋类游戏  ", "  十年开发经验  ")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if application.Status != StatusPending {
		t.Fatalf("status = %q", application.Status)
	}
	if application.Reason != "我想上传棋类游戏" || application.Experience != "十年开发经验" {
		t.Fatalf("fields not trimmed: %#v", application)
	}
	flag, status := developerFlag(t, db, 1)
	if flag != 0 || status != "pending" {
		t.Fatalf("user flags = %d/%q, want 0/pending", flag, status)
	}
}

func TestApplyRejectsEmptyReasonAndDoublePending(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	if _, err := repo.Apply(ctx, 1, "   ", ""); !errors.Is(err, ErrEmptyReason) {
		t.Fatalf("err = %v, want ErrEmptyReason", err)
	}
	if _, err := repo.Apply(ctx, 1, "理由", ""); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if _, err := repo.Apply(ctx, 1, "再次申请", ""); !errors.Is(err, ErrAlreadyPending) {
		t.Fatalf("err = %v, want ErrAlreadyPending", err)
	}
}

func TestApproveGrantsUploadRights(t *testing.T) {
	repo, db := newRepo(t)
	ctx := context.Background()

	application, _ := repo.Apply(ctx, 1, "理由", "经验")
	reviewed, err := repo.Review(ctx, application.ID, 2, StatusApproved, "")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if reviewed.Status != StatusApproved {
		t.Fatalf("status = %q", reviewed.Status)
	}
	if reviewed.ReviewedBy == nil || *reviewed.ReviewedBy != 2 || reviewed.ReviewedAt == nil {
		t.Fatalf("review metadata missing: %#v", reviewed)
	}
	flag, status := developerFlag(t, db, 1)
	if flag != 1 || status != "approved" {
		t.Fatalf("user flags = %d/%q, want 1/approved", flag, status)
	}
}

func TestRejectRequiresReasonAndAllowsReapply(t *testing.T) {
	repo, db := newRepo(t)
	ctx := context.Background()

	application, _ := repo.Apply(ctx, 1, "第一次申请", "")
	if _, err := repo.Review(ctx, application.ID, 2, StatusRejected, "  "); !errors.Is(err, ErrRejectReason) {
		t.Fatalf("err = %v, want ErrRejectReason", err)
	}
	rejected, err := repo.Review(ctx, application.ID, 2, StatusRejected, "资料不足")
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if rejected.RejectReason != "资料不足" {
		t.Fatalf("reject reason = %q", rejected.RejectReason)
	}
	flag, status := developerFlag(t, db, 1)
	if flag != 0 || status != "rejected" {
		t.Fatalf("user flags = %d/%q, want 0/rejected", flag, status)
	}

	// The original design used UNIQUE(user_id), which made this impossible.
	second, err := repo.Apply(ctx, 1, "补充材料后再次申请", "新的经验")
	if err != nil {
		t.Fatalf("reapply after rejection must be allowed: %v", err)
	}
	if second.ID == application.ID {
		t.Fatal("reapplication must create a new row and keep history")
	}
	if second.Status != StatusPending {
		t.Fatalf("status = %q", second.Status)
	}
}

func TestReviewIsIdempotentlyGuarded(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	application, _ := repo.Apply(ctx, 1, "理由", "")
	if _, err := repo.Review(ctx, application.ID, 2, StatusApproved, ""); err != nil {
		t.Fatalf("first review: %v", err)
	}
	if _, err := repo.Review(ctx, application.ID, 2, StatusRejected, "改主意了"); !errors.Is(err, ErrAlreadyReviewed) {
		t.Fatalf("err = %v, want ErrAlreadyReviewed", err)
	}
}

func TestReviewRejectsInvalidStatusAndUnknownApplication(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	application, _ := repo.Apply(ctx, 1, "理由", "")
	if _, err := repo.Review(ctx, application.ID, 2, StatusPending, ""); err == nil {
		t.Fatal("pending is not a valid review outcome")
	}
	if _, err := repo.Review(ctx, 9999, 2, StatusApproved, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestApprovedDeveloperCannotApplyAgain(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	application, _ := repo.Apply(ctx, 1, "理由", "")
	if _, err := repo.Review(ctx, application.ID, 2, StatusApproved, ""); err != nil {
		t.Fatalf("review: %v", err)
	}
	if _, err := repo.Apply(ctx, 1, "再申请", ""); !errors.Is(err, ErrAlreadyApproved) {
		t.Fatalf("err = %v, want ErrAlreadyApproved", err)
	}
}

func TestStateForDrivesTheUIPanel(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	fresh, err := repo.StateFor(ctx, 1)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if fresh.Status != StatusNone || fresh.IsDeveloper || !fresh.CanApply {
		t.Fatalf("fresh state = %#v", fresh)
	}

	application, _ := repo.Apply(ctx, 1, "理由", "")
	pending, _ := repo.StateFor(ctx, 1)
	if pending.Status != StatusPending || pending.CanApply {
		t.Fatalf("pending state = %#v", pending)
	}
	if pending.ApplicationID != application.ID {
		t.Fatalf("application id = %d, want %d", pending.ApplicationID, application.ID)
	}

	if _, err := repo.Review(ctx, application.ID, 2, StatusRejected, "材料不足"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	rejected, _ := repo.StateFor(ctx, 1)
	if rejected.Status != StatusRejected || !rejected.CanApply || rejected.RejectReason != "材料不足" {
		t.Fatalf("rejected state = %#v", rejected)
	}
}

func TestListFiltersAndCounts(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	first, _ := repo.Apply(ctx, 1, "玩家一申请", "")
	if _, err := repo.Apply(ctx, 3, "玩家二申请", ""); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if _, err := repo.Review(ctx, first.ID, 2, StatusApproved, ""); err != nil {
		t.Fatalf("review: %v", err)
	}

	total, pending, err := repo.List(ctx, StatusPending, 1, 20)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 || len(pending) != 1 || pending[0].UserID != 3 {
		t.Fatalf("pending list = %d/%#v", total, pending)
	}

	allTotal, all, err := repo.List(ctx, "all", 1, 20)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if allTotal != 2 || len(all) != 2 {
		t.Fatalf("all list = %d/%d", allTotal, len(all))
	}
	if all[0].Nickname == "" {
		t.Fatal("applications must expose the applicant nickname for the admin table")
	}

	count, err := repo.PendingCount(ctx)
	if err != nil {
		t.Fatalf("pending count: %v", err)
	}
	if count != 1 {
		t.Fatalf("pending count = %d, want 1", count)
	}
}
