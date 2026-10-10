package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

type testServer struct {
	handler http.Handler
	repo    *Repository
	captcha *CaptchaStore
	signer  *Signer
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	db := store.NewTestDB(t)

	cfg := config.Default()
	cfg.Security.BcryptCost = 4
	cfg.Security.JWTSecret = "test-secret"

	repo := NewRepository(db.DB, 4, cfg.Security.PasswordMinLength)
	signer, err := NewSigner(cfg.Security.JWTSecret, time.Hour, 48*time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	captcha := NewCaptchaStore(4, 10*time.Minute)

	mux := http.NewServeMux()
	NewHandler(repo, signer, captcha, cfg).Register(mux)
	mux.HandleFunc("GET /api/probe/user", RequireUser(func(w http.ResponseWriter, r *http.Request) {
		identity, _ := FromContext(r.Context())
		json.NewEncoder(w).Encode(map[string]any{"occupant": identity.OccupantKey()})
	}))
	mux.HandleFunc("GET /api/probe/uploader", RequireUploader(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	mux.HandleFunc("GET /api/probe/admin", RequireSuperAdmin(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	middleware := NewMiddleware(signer, repo)
	return &testServer{handler: middleware.Resolve(mux), repo: repo, captcha: captcha, signer: signer}
}

func (s *testServer) do(t *testing.T, method, path, token string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	s.handler.ServeHTTP(recorder, request)

	decoded := map[string]any{}
	if recorder.Body.Len() > 0 {
		_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	}
	return recorder, decoded
}

// solveCaptcha issues a captcha straight from the store so tests can answer it.
func (s *testServer) solveCaptcha(t *testing.T) (string, string) {
	t.Helper()
	id, code, _, err := s.captcha.Issue()
	if err != nil {
		t.Fatalf("issue captcha: %v", err)
	}
	return id, code
}

func (s *testServer) registerUser(t *testing.T, email, username, password string) string {
	t.Helper()
	id, code := s.solveCaptcha(t)
	recorder, body := s.do(t, "POST", "/api/auth/register", "", map[string]any{
		"email": email, "username": username, "password": password,
		"captchaId": id, "captchaAnswer": code,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("register %s: status %d body %v", email, recorder.Code, body)
	}
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatalf("register returned no token: %v", body)
	}
	return token
}

func TestCaptchaEndpointReturnsDataURL(t *testing.T) {
	server := newTestServer(t)
	recorder, body := server.do(t, "GET", "/api/auth/captcha", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if id, _ := body["captchaId"].(string); id == "" {
		t.Fatalf("missing captchaId: %v", body)
	}
	image, _ := body["image"].(string)
	if !strings.HasPrefix(image, "data:image/png;base64,") || len(image) < 200 {
		t.Fatalf("image payload looks wrong: %.60s", image)
	}
}

func TestGuestLoginGrantsPlayableIdentity(t *testing.T) {
	server := newTestServer(t)
	recorder, body := server.do(t, "POST", "/api/auth/guest", "", map[string]any{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %v", recorder.Code, body)
	}
	token, _ := body["token"].(string)
	user, _ := body["user"].(map[string]any)
	if token == "" || user == nil {
		t.Fatalf("guest login payload incomplete: %v", body)
	}
	if isGuest, _ := user["isGuest"].(bool); !isGuest {
		t.Fatalf("isGuest must be true: %v", user)
	}
	if session, _ := user["sessionId"].(string); session == "" {
		t.Fatalf("sessionId missing: %v", user)
	}
	nickname, _ := user["nickname"].(string)
	if !strings.HasPrefix(nickname, "游客-") {
		t.Fatalf("nickname = %q", nickname)
	}

	meRecorder, me := server.do(t, "GET", "/api/auth/me", token, nil)
	if meRecorder.Code != http.StatusOK {
		t.Fatalf("me status = %d", meRecorder.Code)
	}
	limits, _ := me["limits"].(map[string]any)
	if limits == nil {
		t.Fatalf("guest limits missing: %v", me)
	}
	for _, key := range []string{"records", "messages", "wechat", "upload"} {
		if allowed, _ := limits[key].(bool); allowed {
			t.Errorf("guest must not be allowed %s", key)
		}
	}
}

func TestGuestCanRenameWithinSession(t *testing.T) {
	server := newTestServer(t)
	_, body := server.do(t, "POST", "/api/auth/guest", "", map[string]any{})
	token, _ := body["token"].(string)

	recorder, renamed := server.do(t, "PUT", "/api/auth/guest/nickname", token, map[string]any{"nickname": "棋圣"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("rename status = %d body %v", recorder.Code, renamed)
	}
	if nickname, _ := renamed["nickname"].(string); nickname != "棋圣" {
		t.Fatalf("nickname = %v", renamed["nickname"])
	}
	freshToken, _ := renamed["token"].(string)
	_, me := server.do(t, "GET", "/api/auth/me", freshToken, nil)
	if nickname, _ := me["nickname"].(string); nickname != "棋圣" {
		t.Fatalf("me nickname = %v", me["nickname"])
	}
}

func TestGuestIsBlockedFromRegisteredOnlyRoutes(t *testing.T) {
	server := newTestServer(t)
	_, body := server.do(t, "POST", "/api/auth/guest", "", map[string]any{})
	token, _ := body["token"].(string)

	for _, path := range []string{"/api/probe/user", "/api/probe/uploader", "/api/probe/admin"} {
		recorder, payload := server.do(t, "GET", path, token, nil)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403 (body %v)", path, recorder.Code, payload)
		}
	}
}

func TestRegisterRequiresCaptcha(t *testing.T) {
	server := newTestServer(t)
	recorder, body := server.do(t, "POST", "/api/auth/register", "", map[string]any{
		"email": "a@example.com", "username": "usera", "password": "long-password",
		"captchaId": "bogus", "captchaAnswer": "0000",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if errBody, _ := body["error"].(map[string]any); errBody["code"] != "captcha_invalid" {
		t.Fatalf("error = %v", body["error"])
	}
}

func TestRegisterValidatesInput(t *testing.T) {
	server := newTestServer(t)
	cases := []struct {
		name    string
		payload map[string]any
		code    string
	}{
		{"bad email", map[string]any{"email": "not-an-email", "password": "long-password"}, "invalid_email"},
		{"mismatch", map[string]any{"email": "b@example.com", "password": "long-password", "confirmPassword": "other-password"}, "password_mismatch"},
		{"bad username", map[string]any{"email": "c@example.com", "username": "ab", "password": "long-password"}, "invalid_username"},
		{"weak password", map[string]any{"email": "d@example.com", "username": "userd", "password": "short"}, "weak_password"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			id, code := server.solveCaptcha(t)
			payload := map[string]any{"captchaId": id, "captchaAnswer": code}
			for key, value := range testCase.payload {
				payload[key] = value
			}
			recorder, body := server.do(t, "POST", "/api/auth/register", "", payload)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %v)", recorder.Code, body)
			}
			errBody, _ := body["error"].(map[string]any)
			if errBody["code"] != testCase.code {
				t.Fatalf("error code = %v, want %s", errBody["code"], testCase.code)
			}
		})
	}
}

func TestRegisterThenLogin(t *testing.T) {
	server := newTestServer(t)
	server.registerUser(t, "player@example.com", "player1", "solid-password")

	id, code := server.solveCaptcha(t)
	recorder, body := server.do(t, "POST", "/api/auth/login", "", map[string]any{
		"email": "player@example.com", "password": "solid-password",
		"captchaId": id, "captchaAnswer": code,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("login status = %d body %v", recorder.Code, body)
	}
	user, _ := body["user"].(map[string]any)
	if role, _ := user["role"].(string); role != string(RoleUser) {
		t.Fatalf("role = %v", user["role"])
	}
	if wechat, _ := user["wechatBound"].(bool); wechat {
		t.Fatal("fresh account must not report a wechat binding")
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	server := newTestServer(t)
	server.registerUser(t, "wrong@example.com", "wronguser", "solid-password")

	id, code := server.solveCaptcha(t)
	recorder, body := server.do(t, "POST", "/api/auth/login", "", map[string]any{
		"email": "wrong@example.com", "password": "bad-password",
		"captchaId": id, "captchaAnswer": code,
	})
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (body %v)", recorder.Code, body)
	}
}

func TestDuplicateEmailIsRejected(t *testing.T) {
	server := newTestServer(t)
	server.registerUser(t, "dup@example.com", "dupuser", "solid-password")

	id, code := server.solveCaptcha(t)
	recorder, body := server.do(t, "POST", "/api/auth/register", "", map[string]any{
		"email": "dup@example.com", "username": "another", "password": "solid-password",
		"captchaId": id, "captchaAnswer": code,
	})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body %v)", recorder.Code, body)
	}
}

func TestProfileAndPasswordUpdates(t *testing.T) {
	server := newTestServer(t)
	token := server.registerUser(t, "profile@example.com", "profileuser", "solid-password")

	recorder, body := server.do(t, "PUT", "/api/auth/profile", token, map[string]any{"nickname": "新名字"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("profile status = %d body %v", recorder.Code, body)
	}
	if nickname, _ := body["nickname"].(string); nickname != "新名字" {
		t.Fatalf("nickname = %v", body["nickname"])
	}

	recorder, body = server.do(t, "PUT", "/api/auth/password", token, map[string]any{
		"currentPassword": "solid-password", "newPassword": "fresher-password",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("password status = %d body %v", recorder.Code, body)
	}

	id, code := server.solveCaptcha(t)
	recorder, _ = server.do(t, "POST", "/api/auth/login", "", map[string]any{
		"email": "profile@example.com", "password": "fresher-password",
		"captchaId": id, "captchaAnswer": code,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("login with new password failed: %d", recorder.Code)
	}
}

func TestAnonymousTrafficIsRejectedOnGuardedRoutes(t *testing.T) {
	server := newTestServer(t)
	for _, path := range []string{"/api/auth/me", "/api/probe/user", "/api/probe/admin"} {
		recorder, _ := server.do(t, "GET", path, "", nil)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401", path, recorder.Code)
		}
	}
}

func TestPlainUserCannotUploadOrAdminister(t *testing.T) {
	server := newTestServer(t)
	token := server.registerUser(t, "plain@example.com", "plainuser", "solid-password")

	recorder, _ := server.do(t, "GET", "/api/probe/user", token, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("registered user must pass RequireUser: %d", recorder.Code)
	}
	for _, path := range []string{"/api/probe/uploader", "/api/probe/admin"} {
		recorder, _ := server.do(t, "GET", path, token, nil)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403", path, recorder.Code)
		}
	}
}

func TestSuperAdminPassesEveryGuard(t *testing.T) {
	server := newTestServer(t)
	admin, err := server.repo.EnsureSuperAdmin(t.Context(), "boss@example.com", "boss-password")
	if err != nil {
		t.Fatalf("ensure super admin: %v", err)
	}
	token, _, err := server.signer.SignUser(admin.ID, admin.Username, admin.PublicNickname(),
		admin.AvatarURL, admin.Role, admin.IsDeveloper)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	for _, path := range []string{"/api/probe/user", "/api/probe/uploader", "/api/probe/admin"} {
		recorder, body := server.do(t, "GET", path, token, nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status = %d body %v", path, recorder.Code, body)
		}
	}
}

func TestOccupantKeyDistinguishesUsersFromGuests(t *testing.T) {
	server := newTestServer(t)
	token := server.registerUser(t, "occupant@example.com", "occupant", "solid-password")
	_, body := server.do(t, "GET", "/api/probe/user", token, nil)
	occupant, _ := body["occupant"].(string)
	if !strings.HasPrefix(occupant, "u:") {
		t.Fatalf("registered occupant key = %q, want u: prefix", occupant)
	}
}

func TestExpiredGuestTokenLosesAccess(t *testing.T) {
	server := newTestServer(t)
	_, body := server.do(t, "POST", "/api/auth/guest", "", map[string]any{})
	token, _ := body["token"].(string)

	user, _ := body["user"].(map[string]any)
	sessionID, _ := user["sessionId"].(string)
	if _, err := server.repo.db.Exec(`DELETE FROM guest_sessions WHERE session_id = ?`, sessionID); err != nil {
		t.Fatalf("drop session: %v", err)
	}
	recorder, _ := server.do(t, "GET", "/api/auth/me", token, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 once the session is gone", recorder.Code)
	}
}

func TestWeChatEndpointsReportStubbedState(t *testing.T) {
	server := newTestServer(t)
	recorder, body := server.do(t, "GET", "/api/auth/wechat/redirect", "", nil)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 while wechat stays disabled", recorder.Code)
	}
	errBody, _ := body["error"].(map[string]any)
	if errBody["code"] != "wechat_disabled" {
		t.Fatalf("error = %v", body["error"])
	}
}

// ---- 超级管理员用户管理 ----------------------------------------------------

func (s *testServer) adminSeed(t *testing.T, email, username string) string {
	t.Helper()
	admin, err := s.repo.EnsureSuperAdmin(t.Context(), email, "admin-password")
	if err != nil {
		t.Fatalf("ensure admin: %v", err)
	}
	token, _, err := s.signer.SignUser(admin.ID, admin.Username, admin.PublicNickname(),
		admin.AvatarURL, admin.Role, admin.IsDeveloper)
	if err != nil {
		t.Fatalf("sign admin: %v", err)
	}
	return token
}

func TestAdminCanListUsersWithoutPasswords(t *testing.T) {
	server := newTestServer(t)
	admin := server.adminSeed(t, "boss@example.com", "")
	server.registerUser(t, "alice@example.com", "alice", "alice-password")

	recorder, body := server.do(t, "GET", "/api/admin/users", admin, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %v", recorder.Code, body)
	}
	users, _ := body["users"].([]any)
	if len(users) < 2 {
		t.Fatalf("users = %v", body)
	}
	raw, _ := json.Marshal(body)
	if strings.Contains(string(raw), "password") || strings.Contains(string(raw), "bcrypt") {
		t.Fatal("user listing must never expose password material")
	}
}

func TestAdminDeleteUserBlocksSelfAndSuperAdmins(t *testing.T) {
	server := newTestServer(t)
	adminToken := server.adminSeed(t, "boss@example.com", "")
	var adminID uint64
	admin, err := server.repo.FindByEmail(t.Context(), "boss@example.com")
	if err != nil {
		t.Fatalf("find admin: %v", err)
	}
	adminID = admin.ID

	plain := server.registerUser(t, "plain@example.com", "plainuser", "plain-password")
	plainUser, _ := server.repo.FindByEmail(t.Context(), "plain@example.com")

	// 删除自己被拒绝
	recorder, body := server.do(t, "DELETE", "/api/admin/users/"+itoa(adminID), adminToken, nil)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("self delete status = %d body %v", recorder.Code, body)
	}
	// 删除其他超管被拒绝
	server.adminSeed(t, "boss2@example.com", "")
	secondUser, _ := server.repo.FindByEmail(t.Context(), "boss2@example.com")
	recorder, body = server.do(t, "DELETE", "/api/admin/users/"+itoa(secondUser.ID), adminToken, nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("super admin delete status = %d body %v", recorder.Code, body)
	}
	// 删除普通用户成功
	recorder, _ = server.do(t, "DELETE", "/api/admin/users/"+itoa(plainUser.ID), plain, nil)
	if recorder.Code == http.StatusOK {
		t.Fatal("plain user must not call admin delete")
	}
	recorder, _ = server.do(t, "DELETE", "/api/admin/users/"+itoa(plainUser.ID), adminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete plain user status = %d", recorder.Code)
	}
	if _, err := server.repo.FindByID(t.Context(), plainUser.ID); err == nil {
		t.Fatal("user still exists after delete")
	}
}

func TestAdminSetPasswordEnablesLogin(t *testing.T) {
	server := newTestServer(t)
	adminToken := server.adminSeed(t, "boss@example.com", "")
	server.registerUser(t, "victim@example.com", "victimuser", "old-password")
	victim, err := server.repo.FindByEmail(t.Context(), "victim@example.com")
	if err != nil {
		t.Fatalf("find victim: %v", err)
	}

	recorder, _ := server.do(t, "PUT", "/api/admin/users/"+itoa(victim.ID)+"/password", adminToken,
		map[string]any{"newPassword": "brand-new-pass"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("set password status = %d", recorder.Code)
	}
	if _, err := server.repo.Authenticate(t.Context(), "victim@example.com", "brand-new-pass"); err != nil {
		t.Fatalf("login with admin-set password: %v", err)
	}
	if _, err := server.repo.Authenticate(t.Context(), "victim@example.com", "old-password"); err == nil {
		t.Fatal("old password still works")
	}
	// 弱密码拒绝
	recorder, _ = server.do(t, "PUT", "/api/admin/users/"+itoa(victim.ID)+"/password", adminToken,
		map[string]any{"newPassword": "tiny"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("weak password status = %d", recorder.Code)
	}
}

func TestAdminGrantAndRevokeDeveloper(t *testing.T) {
	server := newTestServer(t)
	adminToken := server.adminSeed(t, "boss@example.com", "")
	server.registerUser(t, "dev@example.com", "devuser", "dev-password")
	victim, err := server.repo.FindByEmail(t.Context(), "dev@example.com")
	if err != nil {
		t.Fatalf("find dev: %v", err)
	}

	recorder, _ := server.do(t, "PUT", "/api/admin/users/"+itoa(victim.ID)+"/developer", adminToken,
		map[string]any{"developer": true})
	if recorder.Code != http.StatusOK {
		t.Fatalf("grant status = %d", recorder.Code)
	}
	user, _ := server.repo.FindByID(t.Context(), victim.ID)
	if !user.IsDeveloper {
		t.Fatalf("developer rights not granted: %#v", user)
	}
	// 撤销
	recorder, _ = server.do(t, "PUT", "/api/admin/users/"+itoa(victim.ID)+"/developer", adminToken,
		map[string]any{"developer": false})
	if recorder.Code != http.StatusOK {
		t.Fatalf("revoke status = %d", recorder.Code)
	}
	user, _ = server.repo.FindByID(t.Context(), victim.ID)
	if user.IsDeveloper {
		t.Fatal("developer rights still present after revoke")
	}
}

func TestPlainUserCannotManageUsers(t *testing.T) {
	server := newTestServer(t)
	plain := server.registerUser(t, "plain@example.com", "plainuser", "plain-password")
	for _, testCase := range []struct{ method, path string }{
		{"GET", "/api/admin/users"},
		{"DELETE", "/api/admin/users/2"},
		{"PUT", "/api/admin/users/2/password"},
		{"PUT", "/api/admin/users/2/developer"},
	} {
		recorder, body := server.do(t, testCase.method, testCase.path, plain, nil)
		if recorder.Code != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403", testCase.method, testCase.path, recorder.Code)
		}
		if errBody, ok := body["error"].(map[string]any); ok && errBody["code"] != "super_admin_required" {
			t.Errorf("%s %s: error = %v", testCase.method, testCase.path, body["error"])
		}
	}
}
