package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
)

type contextKey string

const identityKey contextKey = "lobby.identity"

// Identity is the resolved caller: either a registered user or a guest session.
type Identity struct {
	Claims  Claims
	User    *User
	Guest   *GuestSession
	IsGuest bool
}

func (i Identity) UserID() uint64 {
	if i.User != nil {
		return i.User.ID
	}
	return 0
}

func (i Identity) SessionID() string {
	if i.Guest != nil {
		return i.Guest.SessionID
	}
	return ""
}

// OccupantKey is the non-null room seat owner key. The schema relies on it
// because MySQL unique indexes ignore NULL columns.
func (i Identity) OccupantKey() string {
	if i.IsGuest {
		return "g:" + i.SessionID()
	}
	return "u:" + itoa(i.UserID())
}

func (i Identity) DisplayName() string {
	if i.IsGuest && i.Guest != nil {
		return i.Guest.Nickname
	}
	if i.User != nil {
		return i.User.PublicNickname()
	}
	return i.Claims.Nickname
}

func (i Identity) Avatar() string {
	if i.IsGuest && i.Guest != nil {
		return i.Guest.AvatarURL
	}
	if i.User != nil {
		if i.User.AvatarURL != "" {
			return i.User.AvatarURL
		}
		return i.User.WeChatAvatar
	}
	return i.Claims.Avatar
}

func (i Identity) Role() Role {
	if i.IsGuest {
		return RoleGuest
	}
	if i.User != nil {
		return i.User.Role
	}
	return i.Claims.Role
}

func (i Identity) IsSuperAdmin() bool {
	return i.Role() == RoleSuperAdmin
}

func (i Identity) CanUploadGames() bool {
	if i.IsGuest || i.User == nil {
		return false
	}
	return i.User.Role == RoleSuperAdmin || i.User.Role == RoleAdmin || i.User.IsDeveloper
}

// Middleware resolves bearer tokens into identities.
type Middleware struct {
	signer *Signer
	repo   *Repository
}

func NewMiddleware(signer *Signer, repo *Repository) *Middleware {
	return &Middleware{signer: signer, repo: repo}
}

// Resolve attaches an identity when a valid token is present but never rejects
// anonymous traffic; guards below decide what is required.
func (m *Middleware) Resolve(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		claims, err := m.signer.Parse(token)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}

		identity := Identity{Claims: claims}
		if claims.IsGuest() {
			session, err := m.repo.FindGuestSession(r.Context(), claims.SessionID)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}
			identity.IsGuest = true
			identity.Guest = &session
		} else {
			user, err := m.repo.FindByID(r.Context(), claims.UserID)
			if err != nil || user.Status != "active" {
				next.ServeHTTP(w, r)
				return
			}
			identity.User = &user
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey, identity)))
	})
}

// RequireAny allows both guests and registered users.
func RequireAny(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); !ok {
			httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "请先登录或以游客身份进入")
			return
		}
		next(w, r)
	}
}

// RequireUser rejects guests; used by records, messages and developer flows.
func RequireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, ok := FromContext(r.Context())
		if !ok {
			httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		if identity.IsGuest {
			httpx.Fail(w, http.StatusForbidden, "guest_forbidden", "游客模式不支持该功能，请注册或登录")
			return
		}
		next(w, r)
	}
}

// RequireUploader allows super admins, admins and approved developers.
func RequireUploader(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, ok := FromContext(r.Context())
		if !ok {
			httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		if !identity.CanUploadGames() {
			httpx.Fail(w, http.StatusForbidden, "developer_required", "需要开发者权限，请先申请")
			return
		}
		next(w, r)
	}
}

// RequireSuperAdmin gates game publishing, reviews and bans.
func RequireSuperAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, ok := FromContext(r.Context())
		if !ok {
			httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		if !identity.IsSuperAdmin() {
			httpx.Fail(w, http.StatusForbidden, "super_admin_required", "仅超级管理员可执行该操作")
			return
		}
		next(w, r)
	}
}

func FromContext(ctx context.Context) (Identity, bool) {
	identity, ok := ctx.Value(identityKey).(Identity)
	return identity, ok
}

func WithIdentity(ctx context.Context, identity Identity) context.Context {
	return context.WithValue(ctx, identityKey, identity)
}

func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if header != "" {
		if parts := strings.SplitN(header, " ", 2); len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			return strings.TrimSpace(parts[1])
		}
		return strings.TrimSpace(header)
	}
	if cookie, err := r.Cookie("lobby_token"); err == nil {
		return strings.TrimSpace(cookie.Value)
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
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
