package auth

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

func newRepo(t *testing.T) (*Repository, *sql.DB) {
	t.Helper()
	db := store.NewTestDB(t)
	return NewRepository(db.DB, 4, 8), db.DB
}

func TestRegisterAndAuthenticate(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	user, err := repo.RegisterWithPassword(ctx, "Player@Example.com ", "player1", "s3cret-pass", "玩家1")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if user.Email.String != "player@example.com" {
		t.Fatalf("email must be normalised, got %q", user.Email.String)
	}
	if user.Role != RoleUser || user.IsDeveloper {
		t.Fatalf("fresh user must be a plain user: %#v", user)
	}
	if user.PublicNickname() != "玩家1" {
		t.Fatalf("nickname = %q", user.PublicNickname())
	}

	authed, err := repo.Authenticate(ctx, "player@example.com", "s3cret-pass")
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if authed.ID != user.ID {
		t.Fatalf("id mismatch %d vs %d", authed.ID, user.ID)
	}
}

func TestPasswordIsNeverStoredInPlaintext(t *testing.T) {
	repo, db := newRepo(t)
	ctx := context.Background()
	if _, err := repo.RegisterWithPassword(ctx, "a@example.com", "usera", "plaintext-pass", ""); err != nil {
		t.Fatalf("register: %v", err)
	}
	var hash string
	if err := db.QueryRow(`SELECT password_hash FROM users WHERE email='a@example.com'`).Scan(&hash); err != nil {
		t.Fatalf("read hash: %v", err)
	}
	if hash == "plaintext-pass" || len(hash) < 20 {
		t.Fatalf("password not hashed: %q", hash)
	}
}

func TestAuthenticateRejectsWrongPasswordAndUnknownEmail(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	if _, err := repo.RegisterWithPassword(ctx, "b@example.com", "userb", "right-password", ""); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := repo.Authenticate(ctx, "b@example.com", "wrong-password"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("err = %v, want ErrInvalidCredential", err)
	}
	if _, err := repo.Authenticate(ctx, "nobody@example.com", "whatever1"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("err = %v, want ErrInvalidCredential", err)
	}
}

func TestBannedUserCannotAuthenticate(t *testing.T) {
	repo, db := newRepo(t)
	ctx := context.Background()
	user, _ := repo.RegisterWithPassword(ctx, "c@example.com", "userc", "good-password", "")
	if _, err := db.Exec(`UPDATE users SET status='banned' WHERE id=?`, user.ID); err != nil {
		t.Fatalf("ban: %v", err)
	}
	if _, err := repo.Authenticate(ctx, "c@example.com", "good-password"); !errors.Is(err, ErrUserBanned) {
		t.Fatalf("err = %v, want ErrUserBanned", err)
	}
}

func TestRegisterRejectsDuplicatesAndWeakPassword(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	if _, err := repo.RegisterWithPassword(ctx, "dup@example.com", "dup1", "long-enough", ""); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := repo.RegisterWithPassword(ctx, "dup@example.com", "dup2", "long-enough", ""); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("err = %v, want ErrEmailTaken", err)
	}
	if _, err := repo.RegisterWithPassword(ctx, "other@example.com", "dup1", "long-enough", ""); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("err = %v, want ErrUsernameTaken", err)
	}
	if _, err := repo.RegisterWithPassword(ctx, "weak@example.com", "weak1", "short", ""); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("err = %v, want ErrWeakPassword", err)
	}
}

func TestWeChatLoginCreatesThenReusesAccount(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	first, err := repo.UpsertWeChatUser(ctx, "openid-1", "unionid-1", "微信昵称", "http://img/1.png")
	if err != nil {
		t.Fatalf("first wechat login: %v", err)
	}
	if !first.HasWeChat() || first.WeChatNickname != "微信昵称" {
		t.Fatalf("wechat fields missing: %#v", first)
	}
	if first.Email.Valid {
		t.Fatal("wechat-only account must not fabricate an email")
	}

	second, err := repo.UpsertWeChatUser(ctx, "openid-1", "unionid-1", "新昵称", "http://img/2.png")
	if err != nil {
		t.Fatalf("second wechat login: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("must reuse account: %d vs %d", second.ID, first.ID)
	}
	if second.WeChatNickname != "新昵称" || second.WeChatAvatar != "http://img/2.png" {
		t.Fatalf("profile not refreshed: %#v", second)
	}
}

func TestBindWeChatToEmailAccountAndRejectStealing(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	owner, _ := repo.RegisterWithPassword(ctx, "owner@example.com", "owner", "owner-password", "")
	other, _ := repo.RegisterWithPassword(ctx, "other@example.com", "other", "other-password", "")

	bound, err := repo.BindWeChat(ctx, owner.ID, "openid-x", "", "微信名", "http://img/x.png")
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if !bound.HasWeChat() || bound.WeChatOpenID.String != "openid-x" {
		t.Fatalf("binding failed: %#v", bound)
	}
	if _, err := repo.BindWeChat(ctx, other.ID, "openid-x", "", "微信名", ""); !errors.Is(err, ErrWeChatTaken) {
		t.Fatalf("err = %v, want ErrWeChatTaken", err)
	}
	if _, err := repo.BindWeChat(ctx, owner.ID, "openid-x", "", "微信名", ""); err != nil {
		t.Fatalf("rebinding the same openid to the same owner must pass: %v", err)
	}
}

func TestUnbindWeChatRequiresEmailLogin(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	wechatOnly, _ := repo.UpsertWeChatUser(ctx, "openid-only", "", "仅微信", "")
	if _, err := repo.UnbindWeChat(ctx, wechatOnly.ID); err == nil {
		t.Fatal("unbinding the sole login method must fail")
	}

	withEmail, _ := repo.RegisterWithPassword(ctx, "both@example.com", "both", "both-password", "")
	if _, err := repo.BindWeChat(ctx, withEmail.ID, "openid-both", "", "两者", ""); err != nil {
		t.Fatalf("bind: %v", err)
	}
	unbound, err := repo.UnbindWeChat(ctx, withEmail.ID)
	if err != nil {
		t.Fatalf("unbind: %v", err)
	}
	if unbound.HasWeChat() {
		t.Fatal("wechat still bound after unbind")
	}
}

func TestUpdateProfileValidatesNickname(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	user, _ := repo.RegisterWithPassword(ctx, "p@example.com", "profile", "profile-password", "旧昵称")

	nickname := "新昵称"
	avatar := "/files/avatar.png"
	updated, err := repo.UpdateProfile(ctx, user.ID, &nickname, &avatar)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Nickname != "新昵称" || updated.AvatarURL != "/files/avatar.png" {
		t.Fatalf("profile not applied: %#v", updated)
	}

	blank := "   "
	if _, err := repo.UpdateProfile(ctx, user.ID, &blank, nil); err == nil {
		t.Fatal("blank nickname accepted")
	}
	long := "这个昵称实在是太长了完全超过了二十四个字符的限制啊啊啊啊啊"
	if _, err := repo.UpdateProfile(ctx, user.ID, &long, nil); err == nil {
		t.Fatal("overlong nickname accepted")
	}
}

func TestChangePassword(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	user, _ := repo.RegisterWithPassword(ctx, "pw@example.com", "pwuser", "old-password", "")

	if err := repo.ChangePassword(ctx, user.ID, "wrong-old", "new-password"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("err = %v, want ErrInvalidCredential", err)
	}
	if err := repo.ChangePassword(ctx, user.ID, "old-password", "tiny"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("err = %v, want ErrWeakPassword", err)
	}
	if err := repo.ChangePassword(ctx, user.ID, "old-password", "new-password"); err != nil {
		t.Fatalf("change: %v", err)
	}
	if _, err := repo.Authenticate(ctx, "pw@example.com", "new-password"); err != nil {
		t.Fatalf("login with new password: %v", err)
	}
	if _, err := repo.Authenticate(ctx, "pw@example.com", "old-password"); err == nil {
		t.Fatal("old password still works")
	}
}

func TestGuestSessionLifecycle(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	session, err := repo.CreateGuestSession(ctx, "", "", time.Hour)
	if err != nil {
		t.Fatalf("create guest: %v", err)
	}
	if session.SessionID == "" || session.Nickname == "" {
		t.Fatalf("guest session incomplete: %#v", session)
	}
	if session.AvatarURL != "/avatars/guest.png" {
		t.Fatalf("default guest avatar = %q", session.AvatarURL)
	}

	found, err := repo.FindGuestSession(ctx, session.SessionID)
	if err != nil {
		t.Fatalf("find guest: %v", err)
	}
	if found.Nickname != session.Nickname {
		t.Fatalf("nickname mismatch")
	}

	renamed, err := repo.RenameGuestSession(ctx, session.SessionID, "  我的昵称 ")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.Nickname != "我的昵称" {
		t.Fatalf("nickname = %q", renamed.Nickname)
	}
	if _, err := repo.RenameGuestSession(ctx, session.SessionID, ""); err == nil {
		t.Fatal("blank guest nickname accepted")
	}
	if _, err := repo.FindGuestSession(ctx, "no-such-session"); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("err = %v, want ErrSessionExpired", err)
	}
}

func TestExpiredGuestSessionIsRejectedAndPurged(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	base := time.Now()
	repo.now = func() time.Time { return base }

	session, err := repo.CreateGuestSession(ctx, "游客-1", "", time.Minute)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	repo.now = func() time.Time { return base.Add(2 * time.Minute) }
	if _, err := repo.FindGuestSession(ctx, session.SessionID); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("err = %v, want ErrSessionExpired", err)
	}
	purged, err := repo.PurgeExpiredGuestSessions(ctx)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if purged != 1 {
		t.Fatalf("purged = %d, want 1", purged)
	}
}

func TestEnsureSuperAdminIsIdempotentAndPromotes(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	admin, err := repo.EnsureSuperAdmin(ctx, "boss@example.com", "boss-password")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if admin.Role != RoleSuperAdmin || !admin.IsDeveloper {
		t.Fatalf("super admin not provisioned: %#v", admin)
	}
	if _, err := repo.Authenticate(ctx, "boss@example.com", "boss-password"); err != nil {
		t.Fatalf("super admin login: %v", err)
	}

	again, err := repo.EnsureSuperAdmin(ctx, "boss@example.com", "boss-password")
	if err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	if again.ID != admin.ID {
		t.Fatalf("must reuse account: %d vs %d", again.ID, admin.ID)
	}

	plain, _ := repo.RegisterWithPassword(ctx, "promote@example.com", "promote", "promote-password", "")
	promoted, err := repo.EnsureSuperAdmin(ctx, "promote@example.com", "ignored-password")
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if promoted.ID != plain.ID || promoted.Role != RoleSuperAdmin {
		t.Fatalf("existing user not promoted: %#v", promoted)
	}
}
