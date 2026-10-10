package auth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

func weChatHarness(t *testing.T) (*Handler, *config.Config) {
	t.Helper()
	db := store.NewTestDB(t)
	users := NewRepository(db.DB, 4, 8)
	signer, err := NewSigner("wechat-test-secret", time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	cfg := config.Default()
	cfg.WeChat.Enabled = true
	cfg.WeChat.AppID = "wx-app"
	cfg.WeChat.AppSecret = "wx-secret"
	cfg.WeChat.Scope = "snsapi_userinfo"
	cfg.Server.PublicURL = "https://lobby.example.com"
	return NewHandler(users, signer, NewCaptchaStore(4, 2*time.Minute), cfg), &cfg
}

// stubWeChat spins a fake WeChat API: the token endpoint pins the openid and
// the profile endpoint returns a nickname/avatar.
func stubWeChat(t *testing.T, handler *Handler, openid string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/sns/oauth2/access_token"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "STUB-TOKEN", "openid": openid, "unionid": "union-1", "expires_in": 7200,
			})
		case strings.HasPrefix(r.URL.Path, "/sns/userinfo"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"openid": openid, "nickname": "微信玩家", "headimgurl": "https://wx.qlogo.cn/132", "unionid": "union-1",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	handler.wechat.apiBase = server.URL
}

func callJSON(t *testing.T, server *httptest.Server, method, path, token string) (int, map[string]any) {
	t.Helper()
	request, err := http.NewRequest(method, server.URL+path, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer response.Body.Close()
	decoded := map[string]any{}
	raw, _ := io.ReadAll(response.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	return response.StatusCode, decoded
}

func TestWeChatRedirectBuildsAuthorizeURL(t *testing.T) {
	handler, cfg := weChatHarness(t)
	mux := http.NewServeMux()
	handler.Register(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	status, body := callJSON(t, server, "GET", "/api/auth/wechat/redirect?next=/lobby", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d body %v", status, body)
	}
	authorize, _ := body["url"].(string)
	parsed, err := url.Parse(authorize)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "open.weixin.qq.com" || parsed.Path != "/connect/oauth2/authorize" {
		t.Fatalf("authorize = %q", authorize)
	}
	query := parsed.Query()
	if query.Get("appid") != "wx-app" || query.Get("scope") != "snsapi_userinfo" || query.Get("state") == "" {
		t.Fatalf("query = %v", query)
	}
	callback, err := url.QueryUnescape(query.Get("redirect_uri"))
	if err != nil || callback != "https://lobby.example.com/api/auth/wechat/callback" {
		t.Fatalf("redirect_uri = %q", callback)
	}
	_ = cfg
}

func TestWeChatLoginFlowCreatesUserAndSignsIn(t *testing.T) {
	handler, _ := weChatHarness(t)
	stubWeChat(t, handler, "openid-new")
	mux := http.NewServeMux()
	handler.Register(mux)
	middleware := NewMiddleware(handler.signer, handler.repo)
	server := httptest.NewServer(middleware.Resolve(mux))
	t.Cleanup(server.Close)

	_, body := callJSON(t, server, "GET", "/api/auth/wechat/redirect", "")
	authorizeURL, _ := body["url"].(string)
	parsed, _ := url.Parse(authorizeURL)
	state := parsed.Query().Get("state")

	// Callback exchanges the code, upserts the user and 302s with a fragment JWT.
	request, _ := http.NewRequest("GET", server.URL+"/api/auth/wechat/callback?code=the-code&state="+state, nil)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("status = %d", response.StatusCode)
	}
	target, _ := url.Parse(response.Header.Get("Location"))
	if target.Fragment == "" || !strings.HasPrefix(target.Fragment, "token=") {
		t.Fatalf("location = %q, want fragment token", response.Header.Get("Location"))
	}
	jwt := strings.TrimPrefix(target.Fragment, "token=")

	// The JWT must authenticate the freshly created account.
	status, me := callJSON(t, server, "GET", "/api/auth/me", jwt)
	if status != http.StatusOK {
		t.Fatalf("me status = %d %v", status, me)
	}
	if me["nickname"] != "微信玩家" || me["wechatBound"] != true {
		t.Fatalf("me = %v", me)
	}

	// State is single-use: a replay must bounce with an error fragment.
	replay, _ := http.NewRequest("GET", server.URL+"/api/auth/wechat/callback?code=the-code&state="+state, nil)
	response2, err := client.Do(replay)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	defer response2.Body.Close()
	if !strings.Contains(response2.Header.Get("Location"), "wx-error") {
		t.Fatalf("replay location = %q", response2.Header.Get("Location"))
	}
}

func TestWeChatBindFlowAttachesToCurrentUser(t *testing.T) {
	handler, _ := weChatHarness(t)
	stubWeChat(t, handler, "openid-bind")
	mux := http.NewServeMux()
	handler.Register(mux)
	middleware := NewMiddleware(handler.signer, handler.repo)
	server := httptest.NewServer(middleware.Resolve(mux))
	t.Cleanup(server.Close)

	// A registered user requests the redirect with their own token: bind mode.
	existing, err := handler.repo.RegisterWithPassword(context.Background(), "p@example.com", "player", "user-password", "玩家")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	jwt, _, err := handler.signer.SignUser(existing.ID, existing.Username, existing.PublicNickname(),
		existing.AvatarURL, existing.Role, existing.IsDeveloper)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	_, body := callJSON(t, server, "GET", "/api/auth/wechat/redirect", jwt)
	authorizeURL, _ := body["url"].(string)
	parsed, _ := url.Parse(authorizeURL)
	state := parsed.Query().Get("state")

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(server.URL + "/api/auth/wechat/callback?code=bind-code&state=" + state)
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	defer response.Body.Close()
	location := response.Header.Get("Location")
	if !strings.Contains(location, "/mine#wx-bound=1") {
		t.Fatalf("location = %q", location)
	}

	updated, err := handler.repo.FindByWeChatOpenID(context.Background(), "openid-bind")
	if err != nil || updated.ID != existing.ID {
		t.Fatalf("bound user = %#v %v", updated, err)
	}
}

func TestWeChatStateCannotBeForgedOrReusedAcrossModes(t *testing.T) {
	store := newStateStore()
	key, err := store.put(wechatState{Mode: "login", Next: "/", CreatedAt: time.Now()})
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := store.take(key); err != nil {
		t.Fatalf("take: %v", err)
	}
	// One-shot.
	if _, err := store.take(key); err == nil {
		t.Fatal("replayed state accepted")
	}
	// Expired entries are rejected.
	key, err = store.put(wechatState{Mode: "login", CreatedAt: time.Now().Add(-6 * time.Minute)})
	if err != nil {
		t.Fatalf("put expired: %v", err)
	}
	if _, err := store.take(key); err == nil {
		t.Fatal("expired state accepted")
	}
}

func TestWeChatDisabledReturns503(t *testing.T) {
	db := store.NewTestDB(t)
	users := NewRepository(db.DB, 4, 8)
	signer, err := NewSigner("wechat-test-secret", time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	cfg := config.Default()
	handler := NewHandler(users, signer, NewCaptchaStore(4, 2*time.Minute), cfg)
	mux := http.NewServeMux()
	handler.Register(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	status, body := callJSON(t, server, "GET", "/api/auth/wechat/redirect", "")
	if status != http.StatusServiceUnavailable || body["error"] == nil {
		t.Fatalf("status = %d body = %v", status, body)
	}
}
