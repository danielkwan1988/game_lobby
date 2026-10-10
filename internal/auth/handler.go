package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
)

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s.]+(\.[^@\s.]+)+$`)

type WeChatProfile struct {
	OpenID   string
	UnionID  string
	Nickname string
	Avatar   string
}

type Handler struct {
	repo          *Repository
	signer        *Signer
	captcha       *CaptchaStore
	cfg           config.Config
	wechat        *wechatClient
	wxStates      *stateStore
	resolveAvatar func(string) string
}

func NewHandler(repo *Repository, signer *Signer, captcha *CaptchaStore, cfg config.Config) *Handler {
	return &Handler{repo: repo, signer: signer, captcha: captcha, cfg: cfg,
		wechat: newWeChatClient(cfg.WeChat), wxStates: newStateStore()}
}

func (h *Handler) SetAvatarResolver(resolve func(string) string) { h.resolveAvatar = resolve }

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/captcha", h.issueCaptcha)
	mux.HandleFunc("POST /api/auth/guest", h.loginGuest)
	mux.HandleFunc("PUT /api/auth/guest/nickname", RequireAny(h.renameGuest))
	mux.HandleFunc("POST /api/auth/register", h.register)
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("GET /api/auth/me", RequireAny(h.me))
	mux.HandleFunc("PUT /api/auth/profile", RequireAny(h.updateProfile))
	mux.HandleFunc("PUT /api/auth/password", RequireUser(h.changePassword))
	mux.HandleFunc("GET /api/auth/wechat/redirect", h.wechatRedirect)
	mux.HandleFunc("GET /api/auth/wechat/callback", h.wechatCallback)
	mux.HandleFunc("POST /api/auth/bind-wechat", RequireUser(h.bindWeChat))
	mux.HandleFunc("POST /api/auth/unbind-wechat", RequireUser(h.unbindWeChat))

	mux.HandleFunc("GET /api/admin/users", RequireSuperAdmin(h.adminListUsers))
	mux.HandleFunc("DELETE /api/admin/users/{userId}", RequireSuperAdmin(h.adminDeleteUser))
	mux.HandleFunc("PUT /api/admin/users/{userId}/password", RequireSuperAdmin(h.adminSetPassword))
	mux.HandleFunc("PUT /api/admin/users/{userId}/developer", RequireSuperAdmin(h.adminSetDeveloper))
}

type captchaResponse struct {
	CaptchaID string `json:"captchaId"`
	Image     string `json:"image"`
	ExpiresIn int    `json:"expiresIn"`
}

func (h *Handler) issueCaptcha(w http.ResponseWriter, r *http.Request) {
	id, _, png, err := h.captcha.Issue()
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "captcha_failed", "验证码生成失败")
		return
	}
	httpx.JSON(w, http.StatusOK, captchaResponse{
		CaptchaID: id,
		Image:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		ExpiresIn: h.cfg.Security.CaptchaExpireMin * 60,
	})
}

type guestRequest struct {
	Nickname string `json:"nickname"`
}

func (h *Handler) loginGuest(w http.ResponseWriter, r *http.Request) {
	var body guestRequest
	_ = decodeJSON(r, &body)

	nickname := strings.TrimSpace(body.Nickname)
	if len([]rune(nickname)) > 24 {
		httpx.Fail(w, http.StatusBadRequest, "invalid_nickname", "昵称最长 24 个字符")
		return
	}
	session, err := h.repo.CreateGuestSession(r.Context(), nickname, "",
		time.Duration(h.cfg.Security.GuestExpireHours)*time.Hour)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "guest_failed", "游客会话创建失败")
		return
	}
	token, claims, err := h.signer.SignGuest(session.SessionID, session.Nickname, session.AvatarURL)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "token_failed", "令牌签发失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user": map[string]any{
			"id":        0,
			"nickname":  session.Nickname,
			"avatar":    session.AvatarURL,
			"role":      RoleGuest,
			"isGuest":   true,
			"sessionId": session.SessionID,
			"expiresAt": claims.ExpiresAt,
		},
	})
}

func (h *Handler) renameGuest(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	if !identity.IsGuest {
		httpx.Fail(w, http.StatusBadRequest, "not_guest", "仅游客可使用该接口")
		return
	}
	var body guestRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	session, err := h.repo.RenameGuestSession(r.Context(), identity.SessionID(), body.Nickname)
	if err != nil {
		if errors.Is(err, ErrSessionExpired) {
			httpx.Fail(w, http.StatusUnauthorized, "session_expired", "游客会话已过期，请重新进入")
			return
		}
		httpx.Fail(w, http.StatusBadRequest, "invalid_nickname", err.Error())
		return
	}
	token, _, err := h.signer.SignGuest(session.SessionID, session.Nickname, session.AvatarURL)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "token_failed", "令牌签发失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"token":    token,
		"nickname": session.Nickname,
		"success":  true,
	})
}

type registerRequest struct {
	Email           string `json:"email"`
	Username        string `json:"username"`
	Password        string `json:"password"`
	ConfirmPassword string `json:"confirmPassword"`
	Nickname        string `json:"nickname"`
	CaptchaID       string `json:"captchaId"`
	CaptchaAnswer   string `json:"captchaAnswer"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var body registerRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	if !h.captcha.Verify(body.CaptchaID, body.CaptchaAnswer) {
		httpx.Fail(w, http.StatusBadRequest, "captcha_invalid", "验证码错误或已过期")
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	if !emailPattern.MatchString(email) {
		httpx.Fail(w, http.StatusBadRequest, "invalid_email", "邮箱格式不正确")
		return
	}
	if body.ConfirmPassword != "" && body.Password != body.ConfirmPassword {
		httpx.Fail(w, http.StatusBadRequest, "password_mismatch", "两次输入的密码不一致")
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" {
		username = strings.Split(email, "@")[0]
	}
	if !validUsername(username) {
		httpx.Fail(w, http.StatusBadRequest, "invalid_username", "用户名需为 3-32 位字母、数字、下划线或连字符")
		return
	}

	user, err := h.repo.RegisterWithPassword(r.Context(), email, username, body.Password, strings.TrimSpace(body.Nickname))
	switch {
	case errors.Is(err, ErrEmailTaken):
		httpx.Fail(w, http.StatusConflict, "email_taken", "该邮箱已注册")
		return
	case errors.Is(err, ErrUsernameTaken):
		httpx.Fail(w, http.StatusConflict, "username_taken", "该用户名已被占用")
		return
	case errors.Is(err, ErrWeakPassword):
		httpx.Fail(w, http.StatusBadRequest, "weak_password", "密码长度不足")
		return
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "register_failed", "注册失败")
		return
	}
	h.respondWithToken(w, user)
}

type loginRequest struct {
	Email         string `json:"email"`
	Password      string `json:"password"`
	CaptchaID     string `json:"captchaId"`
	CaptchaAnswer string `json:"captchaAnswer"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var body loginRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	if !h.captcha.Verify(body.CaptchaID, body.CaptchaAnswer) {
		httpx.Fail(w, http.StatusBadRequest, "captcha_invalid", "验证码错误或已过期")
		return
	}
	user, err := h.repo.Authenticate(r.Context(), body.Email, body.Password)
	switch {
	case errors.Is(err, ErrInvalidCredential):
		httpx.Fail(w, http.StatusUnauthorized, "invalid_credential", "邮箱或密码错误")
		return
	case errors.Is(err, ErrUserBanned):
		httpx.Fail(w, http.StatusForbidden, "banned", "账号已被封禁")
		return
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "login_failed", "登录失败")
		return
	}
	h.respondWithToken(w, user)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	if identity.IsGuest {
		httpx.JSON(w, http.StatusOK, map[string]any{
			"id":        0,
			"nickname":  identity.DisplayName(),
			"avatar":    identity.Avatar(),
			"role":      RoleGuest,
			"isGuest":   true,
			"sessionId": identity.SessionID(),
			"limits": map[string]bool{
				"records":  false,
				"messages": false,
				"wechat":   false,
				"upload":   false,
			},
		})
		return
	}
	httpx.JSON(w, http.StatusOK, userPayload(*identity.User))
}

type profileRequest struct {
	Nickname  *string `json:"nickname"`
	AvatarURL *string `json:"avatarUrl"`
}

func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	var body profileRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	if body.AvatarURL != nil && strings.TrimSpace(*body.AvatarURL) != "" && h.resolveAvatar != nil {
		value := strings.TrimSpace(*body.AvatarURL)
		if h.resolveAvatar(value) != value {
			httpx.Fail(w, 409, "avatar_deleted", "该头像已删除，请刷新列表后重新选择")
			return
		}
	}
	if identity.IsGuest {
		session, err := h.repo.UpdateGuestProfile(r.Context(), identity.SessionID(), body.Nickname, body.AvatarURL)
		if err != nil {
			httpx.Fail(w, 400, "profile_failed", err.Error())
			return
		}
		httpx.JSON(w, 200, map[string]any{"id": 0, "nickname": session.Nickname, "avatar": session.AvatarURL, "role": RoleGuest, "isGuest": true, "sessionId": session.SessionID})
		return
	}
	user, err := h.repo.UpdateProfile(r.Context(), identity.UserID(), body.Nickname, body.AvatarURL)
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "profile_failed", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, userPayload(user))
}

type passwordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	var body passwordRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	err := h.repo.ChangePassword(r.Context(), identity.UserID(), body.CurrentPassword, body.NewPassword)
	switch {
	case errors.Is(err, ErrInvalidCredential):
		httpx.Fail(w, http.StatusUnauthorized, "invalid_credential", "当前密码不正确")
		return
	case errors.Is(err, ErrWeakPassword):
		httpx.Fail(w, http.StatusBadRequest, "weak_password", "新密码长度不足")
		return
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "password_failed", "密码修改失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
}

// wechatRedirect issues the WeChat consent-screen redirect. Authenticated
// callers (guests included) enter "bind" mode — the OAuth result will be
// attached to their account — while anonymous callers start a WeChat login.
func (h *Handler) wechatRedirect(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.WeChat.Enabled {
		httpx.Fail(w, http.StatusServiceUnavailable, "wechat_disabled",
			"微信登录未启用：需要配置 AppID/AppSecret 与 https 回调域名")
		return
	}
	identity, _ := FromContext(r.Context())
	mode := "login"
	next := safeWeChatNext(r.URL.Query().Get("next"))
	var bindUser uint64
	if identity.UserID() > 0 {
		mode = "bind"
		bindUser = identity.UserID()
		if user, err := h.repo.FindByID(r.Context(), identity.UserID()); err == nil && user.HasWeChat() {
			httpx.Fail(w, http.StatusConflict, "already_bound", "当前账号已绑定微信，请先解绑")
			return
		}
	}
	state, err := h.wxStates.put(wechatState{Mode: mode, UserID: bindUser, Next: next, CreatedAt: time.Now()})
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "wechat_state_failed", "微信登录初始化失败")
		return
	}
	redirectURI := h.cfg.WeChat.RedirectURI
	if redirectURI == "" {
		redirectURI = strings.TrimRight(h.cfg.Server.PublicURL, "/") + "/api/auth/wechat/callback"
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"url": h.wechat.AuthorizeURL(redirectURI, state)})
}

// safeWeChatNext keeps the post-login redirect inside the SPA.
func safeWeChatNext(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	return raw
}

// wechatCallback exchanges the authorization code, then either signs the
// visitor in through their WeChat identity or binds it to the pending account.
// The outcome reaches the SPA through the URL fragment (never sent to servers
// or access logs) so the front-end can store the JWT.
func (h *Handler) wechatCallback(w http.ResponseWriter, r *http.Request) {
	frontend := strings.TrimRight(h.cfg.Server.PublicURL, "/")
	fail := func(code, message string) {
		http.Redirect(w, r, frontend+"/sign-in#wx-error="+url.QueryEscape(message), http.StatusFound)
	}
	if !h.cfg.WeChat.Enabled {
		fail("wechat_disabled", "微信登录未启用")
		return
	}
	if deny := r.URL.Query().Get("deny"); deny != "" {
		fail("wx_denied", "你取消了微信授权")
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		fail("wx_missing", "微信回调缺少授权参数")
		return
	}
	entry, err := h.wxStates.take(state)
	if err != nil {
		fail("wx_state", "登录状态已过期，请重新发起微信登录")
		return
	}
	token, err := h.wechat.accessToken(r.Context(), code)
	if err != nil {
		fail("wx_token", err.Error())
		return
	}
	profile, err := h.wechat.userInfo(r.Context(), token.AccessToken, token.OpenID)
	if err != nil {
		fail("wx_profile", err.Error())
		return
	}

	switch entry.Mode {
	case "bind":
		if _, err := h.repo.BindWeChat(r.Context(), entry.UserID, profile.OpenID,
			firstNonEmpty(profile.UnionID, token.UnionID), profile.Nickname, profile.Avatar); err != nil {
			if errors.Is(err, ErrWeChatTaken) {
				fail("wx_taken", "该微信已绑定其他账号，请先在那个账号解绑")
				return
			}
			fail("wx_bind", "微信绑定失败")
			return
		}
		http.Redirect(w, r, frontend+"/mine#wx-bound=1", http.StatusFound)
	default:
		user, err := h.repo.UpsertWeChatUser(r.Context(), profile.OpenID,
			firstNonEmpty(profile.UnionID, token.UnionID), profile.Nickname, profile.Avatar)
		if err != nil {
			fail("wx_login", "微信登录失败")
			return
		}
		jwt, _, err := h.signer.SignUser(user.ID, user.Username, user.PublicNickname(),
			user.AvatarURL, user.Role, user.IsDeveloper)
		if err != nil {
			fail("wx_token", "令牌签发失败")
			return
		}
		http.Redirect(w, r, frontend+entry.Next+"#token="+url.QueryEscape(jwt), http.StatusFound)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// bindWeChat is kept as a JSON endpoint for completeness; the browser flow
// goes through /api/auth/wechat/redirect with an Authorization header, which
// switches the handler into bind mode.
func (h *Handler) bindWeChat(w http.ResponseWriter, r *http.Request) {
	httpx.Fail(w, http.StatusBadRequest, "use_redirect", "请通过「微信一键绑定」按钮跳转微信授权完成绑定")
}

func (h *Handler) unbindWeChat(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	user, err := h.repo.UnbindWeChat(r.Context(), identity.UserID())
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "unbind_failed", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, userPayload(user))
}

func (h *Handler) respondWithToken(w http.ResponseWriter, user User) {
	token, claims, err := h.signer.SignUser(user.ID, user.Username, user.PublicNickname(),
		user.AvatarURL, user.Role, user.IsDeveloper)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "token_failed", "令牌签发失败")
		return
	}
	payload := userPayload(user)
	payload["expiresAt"] = claims.ExpiresAt
	httpx.JSON(w, http.StatusOK, map[string]any{"token": token, "user": payload})
}

// ---- 超级管理员用户管理 ----------------------------------------------------

type adminPasswordRequest struct {
	NewPassword string `json:"newPassword"`
}

type adminDeveloperRequest struct {
	Developer bool `json:"developer"`
}

func (h *Handler) adminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.repo.ListUsers(r.Context())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "users_failed", "用户列表读取失败")
		return
	}
	items := make([]map[string]any, 0, len(users))
	for _, user := range users {
		payload := userPayload(user)
		payload["status"] = user.Status
		payload["createdAt"] = user.CreatedAt
		items = append(items, payload)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"total": len(items), "users": items})
}

func (h *Handler) adminTargetID(w http.ResponseWriter, r *http.Request, identity Identity) (uint64, bool) {
	id, err := strconv.ParseUint(r.PathValue("userId"), 10, 64)
	if err != nil || id == 0 {
		httpx.Fail(w, http.StatusBadRequest, "invalid_id", "用户 ID 不合法")
		return 0, false
	}
	if id == identity.UserID() {
		httpx.Fail(w, http.StatusBadRequest, "self_forbidden", "不能对当前登录的账号执行该操作")
		return 0, false
	}
	return id, true
}

func (h *Handler) adminDeleteUser(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	id, ok := h.adminTargetID(w, r, identity)
	if !ok {
		return
	}
	err := h.repo.DeleteUser(r.Context(), id)
	switch {
	case err == nil:
		httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
	case strings.Contains(err.Error(), "超级管理员"):
		httpx.Fail(w, http.StatusForbidden, "super_admin_protected", err.Error())
	case errors.Is(err, ErrUserNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "用户不存在")
	default:
		httpx.Fail(w, http.StatusInternalServerError, "delete_failed", "删除失败")
	}
}

func (h *Handler) adminSetPassword(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	id, ok := h.adminTargetID(w, r, identity)
	if !ok {
		return
	}
	var body adminPasswordRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	err := h.repo.AdminSetPassword(r.Context(), id, body.NewPassword)
	switch {
	case errors.Is(err, ErrWeakPassword):
		httpx.Fail(w, http.StatusBadRequest, "weak_password", "密码强度不足")
	case errors.Is(err, ErrUserNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "用户不存在")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "password_failed", "密码重置失败")
	default:
		httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
	}
}

func (h *Handler) adminSetDeveloper(w http.ResponseWriter, r *http.Request) {
	identity, _ := FromContext(r.Context())
	id, ok := h.adminTargetID(w, r, identity)
	if !ok {
		return
	}
	var body adminDeveloperRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	err := h.repo.SetDeveloper(r.Context(), id, body.Developer)
	switch {
	case err == nil:
		httpx.JSON(w, http.StatusOK, map[string]any{"success": true, "developer": body.Developer})
	case strings.Contains(err.Error(), "超级管理员"):
		httpx.Fail(w, http.StatusForbidden, "super_admin_protected", err.Error())
	case errors.Is(err, ErrUserNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "用户不存在")
	default:
		httpx.Fail(w, http.StatusInternalServerError, "developer_failed", "权限变更失败")
	}
}

func userPayload(user User) map[string]any {
	email := ""
	if user.Email.Valid {
		email = user.Email.String
	}
	return map[string]any{
		"id":              user.ID,
		"username":        user.Username,
		"email":           email,
		"nickname":        user.PublicNickname(),
		"avatar":          user.AvatarURL,
		"role":            user.Role,
		"isGuest":         false,
		"isDeveloper":     user.IsDeveloper,
		"developerStatus": user.DeveloperStatus,
		"wechatBound":     user.HasWeChat(),
		"wechatNickname":  user.WeChatNickname,
	}
}

func decodeJSON(r *http.Request, target any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func validUsername(value string) bool {
	if length := len(value); length < 3 || length > 32 {
		return false
	}
	for _, symbol := range value {
		switch {
		case symbol >= 'a' && symbol <= 'z',
			symbol >= 'A' && symbol <= 'Z',
			symbol >= '0' && symbol <= '9',
			symbol == '_', symbol == '-':
		default:
			return false
		}
	}
	return true
}
