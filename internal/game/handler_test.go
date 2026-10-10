package game

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

type harness struct {
	handler http.Handler
	repo    *Repository
	users   *auth.Repository
	signer  *auth.Signer
	root    string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := store.NewTestDB(t)

	cfg := config.Default()
	cfg.Security.JWTSecret = "test-secret"
	cfg.Storage.LocalPath = t.TempDir()
	cfg.Game.PackageMaxSizeMB = 8

	users := auth.NewRepository(db.DB, 4, 8)
	signer, err := auth.NewSigner(cfg.Security.JWTSecret, time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	repo := NewRepository(db.DB)

	mux := http.NewServeMux()
	NewHandler(repo, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux)
	middleware := auth.NewMiddleware(signer, users)

	return &harness{
		handler: middleware.Resolve(mux),
		repo:    repo,
		users:   users,
		signer:  signer,
		root:    cfg.Storage.LocalPath,
	}
}

func (h *harness) token(t *testing.T, email string, role auth.Role, developerFlag bool) string {
	t.Helper()
	var user auth.User
	var err error
	if role == auth.RoleSuperAdmin {
		user, err = h.users.EnsureSuperAdmin(t.Context(), email, "admin-password")
	} else {
		user, err = h.users.RegisterWithPassword(t.Context(), email, "user"+email[:4], "user-password", "")
		if err == nil && developerFlag {
			if _, execErr := h.users.DB().Exec(`UPDATE users SET is_developer = 1 WHERE id = ?`, user.ID); execErr != nil {
				t.Fatalf("grant developer: %v", execErr)
			}
			user, err = h.users.FindByID(t.Context(), user.ID)
		}
	}
	if err != nil {
		t.Fatalf("provision %s: %v", email, err)
	}
	token, _, err := h.signer.SignUser(user.ID, user.Username, user.PublicNickname(),
		user.AvatarURL, user.Role, user.IsDeveloper)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return token
}

func (h *harness) request(t *testing.T, method, path, token string, body any) (*httptest.ResponseRecorder, map[string]any) {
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

func packageZip(t *testing.T, gameID, version string) []byte {
	t.Helper()
	manifest := `{
	  "gameId": "` + gameID + `",
	  "name": "演示游戏",
	  "nameEn": "Demo Game",
	  "version": "` + version + `",
	  "entry": "index.html",
	  "icon": "icon.png",
	  "modes": [
	    {"id": "standard", "name": "标准", "nameEn": "Standard", "minPlayers": 2, "maxPlayers": 2,
	     "configSchema": {"boardSize": {"type": "number", "label": "棋盘", "default": 9, "min": 5, "max": 19}}},
	    {"id": "party", "name": "聚会", "minPlayers": 2, "maxPlayers": 4}
	  ]
	}`
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	files := map[string]string{
		"manifest.json": manifest,
		"index.html":    "<html><body>demo " + version + "</body></html>",
		"icon.png":      "png-bytes",
		"assets/app.js": "console.log('demo')",
	}
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("zip entry %s: %v", name, err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buffer.Bytes()
}

func (h *harness) upload(t *testing.T, token, gameID, version string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("package", gameID+".zip")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	if _, err := part.Write(packageZip(t, gameID, version)); err != nil {
		t.Fatalf("write package: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	request := httptest.NewRequest("POST", "/api/admin/games/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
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

func TestUploadRequiresDeveloperRights(t *testing.T) {
	harness := newHarness(t)

	recorder, body := harness.upload(t, "", "demo-game", "1.0.0")
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous upload status = %d, want 401", recorder.Code)
	}

	plain := harness.token(t, "plain@example.com", auth.RoleUser, false)
	recorder, body = harness.upload(t, plain, "demo-game", "1.0.0")
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("plain user upload status = %d, want 403", recorder.Code)
	}
	if code := errorCode(body); code != "developer_required" {
		t.Fatalf("error = %q", code)
	}
}

func TestUploadThenPublishThenServeBundle(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev@example.com", auth.RoleUser, true)
	admin := harness.token(t, "boss@example.com", auth.RoleSuperAdmin, false)

	recorder, uploaded := harness.upload(t, developer, "demo-game", "1.0.0")
	if recorder.Code != http.StatusOK {
		t.Fatalf("upload status = %d body %v", recorder.Code, uploaded)
	}
	if uploaded["status"] != "previous" {
		t.Fatalf("fresh upload must not be live: %v", uploaded["status"])
	}
	if count, _ := uploaded["fileCount"].(float64); count != 4 {
		t.Fatalf("fileCount = %v, want 4", uploaded["fileCount"])
	}

	// Not listed publicly until published.
	recorder, listed := harness.request(t, "GET", "/api/games", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d", recorder.Code)
	}
	if total, _ := listed["total"].(float64); total != 0 {
		t.Fatalf("unpublished game leaked into the lobby: %v", listed)
	}

	recorder, published := harness.request(t, "POST", "/api/admin/games/demo-game/publish", admin,
		map[string]any{"version": "1.0.0"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("publish status = %d body %v", recorder.Code, published)
	}
	if published["status"] != "published" || published["version"] != "1.0.0" {
		t.Fatalf("publish result = %v", published)
	}

	recorder, listed = harness.request(t, "GET", "/api/games", "", nil)
	if total, _ := listed["total"].(float64); total != 1 {
		t.Fatalf("published game missing from the lobby: %v", listed)
	}

	recorder, detail := harness.request(t, "GET", "/api/games/demo-game", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("detail status = %d", recorder.Code)
	}
	entry, _ := detail["entryUrl"].(string)
	if entry != "/games/demo-game/1.0.0/index.html" {
		t.Fatalf("entryUrl = %q", entry)
	}
	modes, _ := detail["modes"].([]any)
	if len(modes) != 2 {
		t.Fatalf("modes = %v", detail["modes"])
	}

	// The bundle must be reachable for the iframe.
	request := httptest.NewRequest("GET", entry, nil)
	recorder = httptest.NewRecorder()
	harness.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("bundle status = %d", recorder.Code)
	}
	if !bytes.Contains(recorder.Body.Bytes(), []byte("demo 1.0.0")) {
		t.Fatalf("bundle body = %q", recorder.Body.String())
	}

	request = httptest.NewRequest("GET", "/games/demo-game/1.0.0/assets/app.js", nil)
	recorder = httptest.NewRecorder()
	harness.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("nested asset status = %d", recorder.Code)
	}
}

func TestBundleServingRejectsTraversal(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev2@example.com", auth.RoleUser, true)
	admin := harness.token(t, "boss2@example.com", auth.RoleSuperAdmin, false)
	harness.upload(t, developer, "demo-game", "1.0.0")
	harness.request(t, "POST", "/api/admin/games/demo-game/publish", admin, map[string]any{"version": "1.0.0"})

	secret := filepath.Join(harness.root, "secret.txt")
	if err := os.WriteFile(secret, []byte("top secret"), 0o600); err != nil {
		t.Fatalf("seed secret: %v", err)
	}

	for _, hostile := range []string{
		"/games/demo-game/1.0.0/../../secret.txt",
		"/games/demo-game/1.0.0/%2e%2e/%2e%2e/secret.txt",
		"/games/demo-game/1.0.0/assets/../../../secret.txt",
	} {
		request := httptest.NewRequest("GET", hostile, nil)
		recorder := httptest.NewRecorder()
		harness.handler.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusOK && bytes.Contains(recorder.Body.Bytes(), []byte("top secret")) {
			t.Fatalf("%s leaked a file outside the bundle", hostile)
		}
	}
}

func TestContractEndpoints(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev3@example.com", auth.RoleUser, true)
	admin := harness.token(t, "boss3@example.com", auth.RoleSuperAdmin, false)
	harness.upload(t, developer, "demo-game", "2.1.0")
	harness.request(t, "POST", "/api/admin/games/demo-game/publish", admin, map[string]any{"version": "2.1.0"})

	recorder, name := harness.request(t, "GET", "/api/games/demo-game/name", "", nil)
	if recorder.Code != http.StatusOK || name["zh"] != "演示游戏" || name["en"] != "Demo Game" {
		t.Fatalf("name endpoint = %d %v", recorder.Code, name)
	}

	recorder, version := harness.request(t, "GET", "/api/games/demo-game/version", "", nil)
	if recorder.Code != http.StatusOK || version["version"] != "2.1.0" {
		t.Fatalf("version endpoint = %d %v", recorder.Code, version)
	}

	request := httptest.NewRequest("GET", "/api/games/demo-game/icon", nil)
	recorder = httptest.NewRecorder()
	harness.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "png-bytes" {
		t.Fatalf("icon endpoint = %d %q", recorder.Code, recorder.Body.String())
	}

	recorder, formatted := harness.request(t, "POST", "/api/games/demo-game/stats-format", "", map[string]any{
		"locale": "zh",
		"resultJson": map[string]any{
			"mode":            "standard",
			"winnerName":      "玩家1",
			"round":           12,
			"durationSeconds": 930,
			"players": []any{
				map[string]any{"nickname": "玩家1", "finalScore": 100, "placement": 1},
				map[string]any{"nickname": "玩家2", "finalScore": 80, "placement": 2},
			},
		},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("stats-format status = %d body %v", recorder.Code, formatted)
	}
	text, _ := formatted["text"].(string)
	for _, fragment := range []string{"演示游戏", "标准", "玩家1 获胜", "玩家2", "15 分 30 秒"} {
		if !bytes.Contains([]byte(text), []byte(fragment)) {
			t.Errorf("formatted text missing %q:\n%s", fragment, text)
		}
	}
	if markup, _ := formatted["html"].(string); markup == "" {
		t.Fatal("html rendering missing")
	}
}

func TestEndpointsRejectUnknownGameAndUnpublished(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev4@example.com", auth.RoleUser, true)
	harness.upload(t, developer, "demo-game", "1.0.0")

	for _, path := range []string{
		"/api/games/no-such-game",
		"/api/games/no-such-game/name",
		"/api/games/no-such-game/version",
		"/api/games/no-such-game/icon",
	} {
		recorder, _ := harness.request(t, "GET", path, "", nil)
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, recorder.Code)
		}
	}

	recorder, body := harness.request(t, "GET", "/api/games/demo-game/version", "", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unpublished version endpoint = %d, want 404", recorder.Code)
	}
	if code := errorCode(body); code != "no_current_version" {
		t.Fatalf("error = %q", code)
	}
}

func TestPublishAndStatusGuards(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev5@example.com", auth.RoleUser, true)
	admin := harness.token(t, "boss5@example.com", auth.RoleSuperAdmin, false)
	harness.upload(t, developer, "demo-game", "1.0.0")

	// Developers may upload but must not publish.
	recorder, body := harness.request(t, "POST", "/api/admin/games/demo-game/publish", developer,
		map[string]any{"version": "1.0.0"})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("developer publish status = %d, want 403", recorder.Code)
	}
	if code := errorCode(body); code != "super_admin_required" {
		t.Fatalf("error = %q", code)
	}

	recorder, body = harness.request(t, "POST", "/api/admin/games/demo-game/publish", admin,
		map[string]any{"version": "9.9.9"})
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown version status = %d, want 404", recorder.Code)
	}

	recorder, body = harness.request(t, "POST", "/api/admin/games/demo-game/publish", admin, map[string]any{})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing version status = %d, want 400", recorder.Code)
	}

	recorder, body = harness.request(t, "PUT", "/api/admin/games/demo-game/status", admin,
		map[string]any{"status": "published"})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("publishing without a current version = %d, want 409", recorder.Code)
	}
	if code := errorCode(body); code != "not_publishable" {
		t.Fatalf("error = %q", code)
	}
}

func TestVersionRollbackThroughAPI(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev6@example.com", auth.RoleUser, true)
	admin := harness.token(t, "boss6@example.com", auth.RoleSuperAdmin, false)

	harness.upload(t, developer, "demo-game", "1.0.0")
	harness.upload(t, developer, "demo-game", "2.0.0")
	harness.request(t, "POST", "/api/admin/games/demo-game/publish", admin, map[string]any{"version": "2.0.0"})

	recorder, rolled := harness.request(t, "POST", "/api/admin/games/demo-game/publish", admin,
		map[string]any{"version": "1.0.0"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("rollback status = %d body %v", recorder.Code, rolled)
	}
	if rolled["version"] != "1.0.0" || rolled["previousVersion"] != "2.0.0" {
		t.Fatalf("rollback payload = %v", rolled)
	}

	recorder, versions := harness.request(t, "GET", "/api/games/demo-game/versions", "", nil)
	if recorder.Code != http.StatusOK || versions["currentVersion"] != "1.0.0" {
		t.Fatalf("versions = %d %v", recorder.Code, versions)
	}
	items, _ := versions["versions"].([]any)
	if len(items) != 2 {
		t.Fatalf("version count = %d, want 2", len(items))
	}
}

func TestDuplicateVersionUploadRejectedByAPI(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev7@example.com", auth.RoleUser, true)

	if recorder, _ := harness.upload(t, developer, "demo-game", "1.0.0"); recorder.Code != http.StatusOK {
		t.Fatalf("first upload status = %d", recorder.Code)
	}
	recorder, body := harness.upload(t, developer, "demo-game", "1.0.0")
	if recorder.Code != http.StatusConflict {
		t.Fatalf("duplicate upload status = %d, want 409", recorder.Code)
	}
	if code := errorCode(body); code != "version_exists" {
		t.Fatalf("error = %q", code)
	}
}

func TestDeleteGameRemovesBundle(t *testing.T) {
	harness := newHarness(t)
	developer := harness.token(t, "dev8@example.com", auth.RoleUser, true)
	admin := harness.token(t, "boss8@example.com", auth.RoleSuperAdmin, false)
	harness.upload(t, developer, "demo-game", "1.0.0")

	bundle := filepath.Join(harness.root, "games", "demo-game")
	if _, err := os.Stat(bundle); err != nil {
		t.Fatalf("bundle missing before delete: %v", err)
	}
	recorder, _ := harness.request(t, "DELETE", "/api/admin/games/demo-game", admin, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete status = %d", recorder.Code)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("bundle still on disk after delete: %v", err)
	}
}
func TestGameSubmissionAndApprovalMessages(t *testing.T) {
	h := newHarness(t)
	dev := h.token(t, "submit@example.com", auth.RoleUser, true)
	admin := h.token(t, "review@example.com", auth.RoleSuperAdmin, false)
	res, body := h.upload(t, dev, "demo-game", "1.0.0")
	if res.Code != 200 {
		t.Fatal(res.Code, body)
	}
	var n int
	if err := h.repo.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE category='game_submission' AND direction='to_admin'`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	for i := 0; i < 2; i++ {
		res, body = h.request(t, "POST", "/api/admin/games/demo-game/publish", admin, map[string]any{"version": "1.0.0"})
		if res.Code != 200 {
			t.Fatal(res.Code, body)
		}
	}
	if err := h.repo.db.QueryRow(`SELECT COUNT(*) FROM messages m JOIN users u ON u.id=m.receiver_id WHERE m.category='game_approved' AND u.email='submit@example.com'`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
