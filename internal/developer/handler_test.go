package developer

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

type harness struct {
	handler  http.Handler
	signer   *auth.Signer
	users    *auth.Repository
	messages *message.Repository
	repo     *Repository
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := store.NewTestDB(t)

	cfg := config.Default()
	cfg.Security.JWTSecret = "test-secret"
	cfg.Security.BcryptCost = 4

	users := auth.NewRepository(db.DB, 4, 8)
	signer, err := auth.NewSigner(cfg.Security.JWTSecret, time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	messages := message.NewRepository(db.DB)
	repo := NewRepository(db.DB)

	mux := http.NewServeMux()
	NewHandler(repo, messages).Register(mux)
	message.NewHandler(messages).Register(mux)

	middleware := auth.NewMiddleware(signer, users)
	return &harness{
		handler:  middleware.Resolve(mux),
		signer:   signer,
		users:    users,
		messages: messages,
		repo:     repo,
	}
}

func (h *harness) tokenFor(t *testing.T, email, username string, superAdmin bool) (string, uint64) {
	t.Helper()
	ctx := t.Context()
	var user auth.User
	var err error
	if superAdmin {
		user, err = h.users.EnsureSuperAdmin(ctx, email, "admin-password")
	} else {
		user, err = h.users.RegisterWithPassword(ctx, email, username, "user-password", username)
	}
	if err != nil {
		t.Fatalf("provision %s: %v", email, err)
	}
	token, _, err := h.signer.SignUser(user.ID, user.Username, user.PublicNickname(),
		user.AvatarURL, user.Role, user.IsDeveloper)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return token, user.ID
}

func (h *harness) guestToken(t *testing.T) string {
	t.Helper()
	session, err := h.users.CreateGuestSession(t.Context(), "游客", "", time.Hour)
	if err != nil {
		t.Fatalf("guest session: %v", err)
	}
	token, _, err := h.signer.SignGuest(session.SessionID, session.Nickname, session.AvatarURL)
	if err != nil {
		t.Fatalf("sign guest: %v", err)
	}
	return token
}

func (h *harness) do(t *testing.T, method, path, token string, body any) (*httptest.ResponseRecorder, map[string]any) {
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
	h.handler.ServeHTTP(recorder, request)

	decoded := map[string]any{}
	if recorder.Body.Len() > 0 {
		_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	}
	return recorder, decoded
}

func errorCode(body map[string]any) string {
	if errBody, ok := body["error"].(map[string]any); ok {
		code, _ := errBody["code"].(string)
		return code
	}
	return ""
}

func TestGuestsCannotUseMessagesOrDeveloperFlows(t *testing.T) {
	harness := newHarness(t)
	token := harness.guestToken(t)

	cases := []struct {
		method string
		path   string
		body   any
	}{
		{"POST", "/api/messages", map[string]any{"subject": "主题", "content": "内容"}},
		{"GET", "/api/messages", nil},
		{"GET", "/api/messages/unread-count", nil},
		{"POST", "/api/developer/apply", map[string]any{"reason": "理由"}},
		{"GET", "/api/developer/status", nil},
	}
	for _, testCase := range cases {
		recorder, body := harness.do(t, testCase.method, testCase.path, token, testCase.body)
		if recorder.Code != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403", testCase.method, testCase.path, recorder.Code)
		}
		if code := errorCode(body); code != "guest_forbidden" {
			t.Errorf("%s %s: error = %q", testCase.method, testCase.path, code)
		}
	}
}

func TestPlainUserCannotReachAdminEndpoints(t *testing.T) {
	harness := newHarness(t)
	token, _ := harness.tokenFor(t, "user@example.com", "plainuser", false)

	cases := []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/api/admin/messages", nil},
		{"GET", "/api/admin/developer/applications", nil},
		{"PUT", "/api/admin/developer/applications/1", map[string]any{"status": "approved"}},
		{"GET", "/api/admin/developer/pending-count", nil},
	}
	for _, testCase := range cases {
		recorder, body := harness.do(t, testCase.method, testCase.path, token, testCase.body)
		if recorder.Code != http.StatusForbidden {
			t.Errorf("%s %s: status = %d, want 403", testCase.method, testCase.path, recorder.Code)
		}
		if code := errorCode(body); code != "super_admin_required" {
			t.Errorf("%s %s: error = %q", testCase.method, testCase.path, code)
		}
	}
}

func TestDeveloperApplyThenApproveGrantsUpload(t *testing.T) {
	harness := newHarness(t)
	userToken, userID := harness.tokenFor(t, "dev@example.com", "devuser", false)
	adminToken, _ := harness.tokenFor(t, "boss@example.com", "", true)

	recorder, body := harness.do(t, "POST", "/api/developer/apply", userToken, map[string]any{
		"reason": "我想上传自研棋类游戏", "experience": "五年前端经验",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("apply status = %d body %v", recorder.Code, body)
	}
	application, _ := body["application"].(map[string]any)
	if application == nil || application["status"] != "pending" {
		t.Fatalf("application = %v", body)
	}
	applicationID := uint64(application["id"].(float64))

	// The application must surface in the admin mailbox as one unified feed.
	recorder, adminMail := harness.do(t, "GET", "/api/admin/messages?type=developer_apply&status=all", adminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("admin messages status = %d", recorder.Code)
	}
	if total, _ := adminMail["total"].(float64); total != 1 {
		t.Fatalf("admin mailbox total = %v, want 1", adminMail["total"])
	}

	recorder, listBody := harness.do(t, "GET", "/api/admin/developer/applications?status=pending", adminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d", recorder.Code)
	}
	if total, _ := listBody["total"].(float64); total != 1 {
		t.Fatalf("pending total = %v", listBody["total"])
	}

	recorder, reviewBody := harness.do(t, "PUT",
		"/api/admin/developer/applications/"+itoa(applicationID), adminToken,
		map[string]any{"status": "approved"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("review status = %d body %v", recorder.Code, reviewBody)
	}

	user, err := harness.users.FindByID(t.Context(), userID)
	if err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !user.IsDeveloper || user.DeveloperStatus != "approved" {
		t.Fatalf("upload rights not granted: %#v", user)
	}

	// The applicant must receive the outcome as an inbox notification.
	recorder, inbox := harness.do(t, "GET", "/api/messages?status=unread", userToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("inbox status = %d", recorder.Code)
	}
	if total, _ := inbox["total"].(float64); total != 1 {
		t.Fatalf("inbox total = %v, want 1", inbox["total"])
	}
}

func TestRejectionRequiresReasonAndAllowsReapply(t *testing.T) {
	harness := newHarness(t)
	userToken, _ := harness.tokenFor(t, "reject@example.com", "rejectuser", false)
	adminToken, _ := harness.tokenFor(t, "boss2@example.com", "", true)

	_, body := harness.do(t, "POST", "/api/developer/apply", userToken, map[string]any{"reason": "第一次申请"})
	application, _ := body["application"].(map[string]any)
	applicationID := uint64(application["id"].(float64))

	recorder, rejectBody := harness.do(t, "PUT",
		"/api/admin/developer/applications/"+itoa(applicationID), adminToken,
		map[string]any{"status": "rejected"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 without a reason", recorder.Code)
	}
	if code := errorCode(rejectBody); code != "reject_reason_required" {
		t.Fatalf("error = %q", code)
	}

	recorder, _ = harness.do(t, "PUT",
		"/api/admin/developer/applications/"+itoa(applicationID), adminToken,
		map[string]any{"status": "rejected", "rejectReason": "请补充作品链接"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("reject status = %d", recorder.Code)
	}

	recorder, statusBody := harness.do(t, "GET", "/api/developer/status", userToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status endpoint = %d", recorder.Code)
	}
	if statusBody["status"] != "rejected" {
		t.Fatalf("status = %v", statusBody["status"])
	}
	if canApply, _ := statusBody["canApply"].(bool); !canApply {
		t.Fatal("a rejected user must be able to apply again")
	}
	if reason, _ := statusBody["rejectReason"].(string); reason != "请补充作品链接" {
		t.Fatalf("rejectReason = %v", statusBody["rejectReason"])
	}

	recorder, _ = harness.do(t, "POST", "/api/developer/apply", userToken, map[string]any{"reason": "已补充作品链接"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("reapply status = %d", recorder.Code)
	}
}

func TestDuplicatePendingApplicationIsRejected(t *testing.T) {
	harness := newHarness(t)
	userToken, _ := harness.tokenFor(t, "dup@example.com", "dupuser", false)

	if recorder, _ := harness.do(t, "POST", "/api/developer/apply", userToken, map[string]any{"reason": "首次"}); recorder.Code != http.StatusOK {
		t.Fatalf("first apply status = %d", recorder.Code)
	}
	recorder, body := harness.do(t, "POST", "/api/developer/apply", userToken, map[string]any{"reason": "重复"})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", recorder.Code)
	}
	if code := errorCode(body); code != "already_pending" {
		t.Fatalf("error = %q", code)
	}
}

func TestMessageThreadEndToEnd(t *testing.T) {
	harness := newHarness(t)
	userToken, _ := harness.tokenFor(t, "mail@example.com", "mailuser", false)
	adminToken, _ := harness.tokenFor(t, "boss3@example.com", "", true)

	recorder, sent := harness.do(t, "POST", "/api/messages", userToken, map[string]any{
		"type": "general", "subject": "建议", "content": "希望增加中国象棋",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("send status = %d body %v", recorder.Code, sent)
	}
	messageID := uint64(sent["id"].(float64))

	recorder, _ = harness.do(t, "POST", "/api/admin/messages/"+itoa(messageID)+"/reply", adminToken,
		map[string]any{"content": "已收到，排期中"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("reply status = %d", recorder.Code)
	}

	recorder, count := harness.do(t, "GET", "/api/messages/unread-count", userToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unread status = %d", recorder.Code)
	}
	if value, _ := count["count"].(float64); value != 1 {
		t.Fatalf("unread count = %v, want 1", count["count"])
	}

	recorder, inbox := harness.do(t, "GET", "/api/messages?status=unread", userToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("inbox status = %d", recorder.Code)
	}
	messages, _ := inbox["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %v", inbox["messages"])
	}
	reply, _ := messages[0].(map[string]any)
	replyID := uint64(reply["id"].(float64))

	recorder, _ = harness.do(t, "POST", "/api/messages/"+itoa(replyID)+"/read", userToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("mark read status = %d", recorder.Code)
	}
	recorder, count = harness.do(t, "GET", "/api/messages/unread-count", userToken, nil)
	if value, _ := count["count"].(float64); value != 0 {
		t.Fatalf("unread count after read = %v", count["count"])
	}
}

func TestForeignUserCannotMarkOthersMessageRead(t *testing.T) {
	harness := newHarness(t)
	ownerToken, _ := harness.tokenFor(t, "owner@example.com", "owneruser", false)
	strangerToken, _ := harness.tokenFor(t, "stranger@example.com", "stranger", false)
	adminToken, _ := harness.tokenFor(t, "boss4@example.com", "", true)

	_, sent := harness.do(t, "POST", "/api/messages", ownerToken, map[string]any{
		"subject": "私密", "content": "只有我能读",
	})
	messageID := uint64(sent["id"].(float64))
	if _, replyBody := harness.do(t, "POST", "/api/admin/messages/"+itoa(messageID)+"/reply", adminToken,
		map[string]any{"content": "回复"}); replyBody == nil {
		t.Fatal("reply failed")
	}

	_, inbox := harness.do(t, "GET", "/api/messages?status=unread", ownerToken, nil)
	messages, _ := inbox["messages"].([]any)
	reply, _ := messages[0].(map[string]any)
	replyID := uint64(reply["id"].(float64))

	recorder, body := harness.do(t, "POST", "/api/messages/"+itoa(replyID)+"/read", strangerToken, nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	if code := errorCode(body); code != "forbidden" {
		t.Fatalf("error = %q", code)
	}
}

func TestInvalidIDsAreRejected(t *testing.T) {
	harness := newHarness(t)
	adminToken, _ := harness.tokenFor(t, "boss5@example.com", "", true)

	recorder, body := harness.do(t, "PUT", "/api/admin/developer/applications/abc", adminToken,
		map[string]any{"status": "approved"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if code := errorCode(body); code != "invalid_id" {
		t.Fatalf("error = %q", code)
	}

	recorder, _ = harness.do(t, "GET", "/api/admin/messages/0", adminToken, nil)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}

func itoa(value uint64) string {
	if value == 0 {
		return "0"
	}
	digits := [20]byte{}
	position := len(digits)
	for value > 0 {
		position--
		digits[position] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[position:])
}
