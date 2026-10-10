package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrUserNotFound      = errors.New("user not found")
	ErrEmailTaken        = errors.New("email already registered")
	ErrUsernameTaken     = errors.New("username already taken")
	ErrWeChatTaken       = errors.New("wechat account already bound")
	ErrInvalidCredential = errors.New("invalid email or password")
	ErrUserBanned        = errors.New("account is banned")
	ErrSessionExpired    = errors.New("guest session expired")
	ErrWeakPassword      = errors.New("password too weak")
)

type User struct {
	ID              uint64
	Username        string
	Email           sql.NullString
	Nickname        string
	AvatarURL       string
	WeChatOpenID    sql.NullString
	WeChatUnionID   sql.NullString
	WeChatNickname  string
	WeChatAvatar    string
	Role            Role
	Status          string
	IsDeveloper     bool
	DeveloperStatus string
	CreatedAt       time.Time
}

func (u User) PublicNickname() string {
	if u.Nickname != "" {
		return u.Nickname
	}
	if u.WeChatNickname != "" {
		return u.WeChatNickname
	}
	return u.Username
}

func (u User) HasWeChat() bool {
	return u.WeChatOpenID.Valid && u.WeChatOpenID.String != ""
}

type GuestSession struct {
	SessionID string
	Nickname  string
	AvatarURL string
	ExpiresAt time.Time
}

type Repository struct {
	db         *sql.DB
	bcryptCost int
	minLength  int
	now        func() time.Time
}

func NewRepository(db *sql.DB, bcryptCost, passwordMinLength int) *Repository {
	if bcryptCost < bcrypt.MinCost || bcryptCost > bcrypt.MaxCost {
		bcryptCost = 10
	}
	if passwordMinLength < 6 {
		passwordMinLength = 8
	}
	return &Repository{db: db, bcryptCost: bcryptCost, minLength: passwordMinLength, now: time.Now}
}

const userColumns = `id, username, email, nickname, avatar_url, wechat_openid, wechat_unionid,
	wechat_nickname, wechat_avatar, role, status, is_developer, developer_apply_status, created_at`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var user User
	var role, status, developerStatus string
	var isDeveloper int
	err := row.Scan(&user.ID, &user.Username, &user.Email, &user.Nickname, &user.AvatarURL,
		&user.WeChatOpenID, &user.WeChatUnionID, &user.WeChatNickname, &user.WeChatAvatar,
		&role, &status, &isDeveloper, &developerStatus, &user.CreatedAt)
	if err != nil {
		return User{}, err
	}
	user.Role = Role(role)
	user.Status = status
	user.IsDeveloper = isDeveloper != 0
	user.DeveloperStatus = developerStatus
	return user, nil
}

func (r *Repository) RegisterWithPassword(ctx context.Context, email, username, password, nickname string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	username = strings.TrimSpace(username)
	if len(password) < r.minLength {
		return User{}, ErrWeakPassword
	}
	if taken, err := r.emailTaken(ctx, email); err != nil {
		return User{}, err
	} else if taken {
		return User{}, ErrEmailTaken
	}
	if taken, err := r.usernameTaken(ctx, username); err != nil {
		return User{}, err
	} else if taken {
		return User{}, ErrUsernameTaken
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), r.bcryptCost)
	if err != nil {
		return User{}, err
	}
	if nickname == "" {
		nickname = username
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO users (username, email, password_hash, nickname, role, status) VALUES (?, ?, ?, ?, 'user', 'active')`,
		username, email, string(hash), nickname)
	if err != nil {
		return User{}, fmt.Errorf("insert user: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return r.FindByID(ctx, uint64(id))
}

func (r *Repository) Authenticate(ctx context.Context, email, password string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var id uint64
	var hash, status string
	err := r.db.QueryRowContext(ctx, `SELECT id, password_hash, status FROM users WHERE email = ?`, email).
		Scan(&id, &hash, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrInvalidCredential
	}
	if err != nil {
		return User{}, err
	}
	if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return User{}, ErrInvalidCredential
	}
	if status == "banned" {
		return User{}, ErrUserBanned
	}
	if status == "deleted" {
		return User{}, ErrInvalidCredential
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE users SET last_login = ? WHERE id = ?`, r.now().UTC(), id); err != nil {
		return User{}, err
	}
	return r.FindByID(ctx, id)
}

func (r *Repository) FindByID(ctx context.Context, id uint64) (User, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id)
	user, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	return user, err
}

func (r *Repository) FindByEmail(ctx context.Context, email string) (User, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE email = ?`,
		strings.ToLower(strings.TrimSpace(email)))
	user, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	return user, err
}

func (r *Repository) FindByWeChatOpenID(ctx context.Context, openID string) (User, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE wechat_openid = ?`, openID)
	user, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	return user, err
}

func (r *Repository) UpsertWeChatUser(ctx context.Context, openID, unionID, nickname, avatar string) (User, error) {
	existing, err := r.FindByWeChatOpenID(ctx, openID)
	if err == nil {
		_, err = r.db.ExecContext(ctx,
			`UPDATE users SET wechat_nickname = ?, wechat_avatar = ?, last_login = ? WHERE id = ?`,
			nickname, avatar, r.now().UTC(), existing.ID)
		if err != nil {
			return User{}, err
		}
		return r.FindByID(ctx, existing.ID)
	}
	if !errors.Is(err, ErrUserNotFound) {
		return User{}, err
	}

	username, err := r.uniqueUsername(ctx, "wx")
	if err != nil {
		return User{}, err
	}
	if nickname == "" {
		nickname = username
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO users (username, nickname, avatar_url, wechat_openid, wechat_unionid, wechat_nickname, wechat_avatar, role, status, last_login)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'user', 'active', ?)`,
		username, nickname, avatar, openID, nullable(unionID), nickname, avatar, r.now().UTC())
	if err != nil {
		return User{}, fmt.Errorf("insert wechat user: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return User{}, err
	}
	user, err := r.FindByID(ctx, uint64(id))
	if err != nil {
		return User{}, err
	}
	if err := r.recordWeChatBinding(ctx, user.ID, openID, unionID, nickname, avatar); err != nil {
		return User{}, err
	}
	return user, nil
}

func (r *Repository) BindWeChat(ctx context.Context, userID uint64, openID, unionID, nickname, avatar string) (User, error) {
	var ownerID uint64
	err := r.db.QueryRowContext(ctx, `SELECT id FROM users WHERE wechat_openid = ?`, openID).Scan(&ownerID)
	if err == nil && ownerID != userID {
		return User{}, ErrWeChatTaken
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return User{}, err
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE users SET wechat_openid = ?, wechat_unionid = ?, wechat_nickname = ?, wechat_avatar = ? WHERE id = ?`,
		openID, nullable(unionID), nickname, avatar, userID)
	if err != nil {
		return User{}, err
	}
	if err := r.recordWeChatBinding(ctx, userID, openID, unionID, nickname, avatar); err != nil {
		return User{}, err
	}
	return r.FindByID(ctx, userID)
}

func (r *Repository) UnbindWeChat(ctx context.Context, userID uint64) (User, error) {
	user, err := r.FindByID(ctx, userID)
	if err != nil {
		return User{}, err
	}
	if !user.Email.Valid || user.Email.String == "" {
		return User{}, errors.New("cannot unbind wechat without an email login")
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE users SET wechat_openid = NULL, wechat_unionid = NULL, wechat_nickname = '', wechat_avatar = '' WHERE id = ?`,
		userID); err != nil {
		return User{}, err
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM user_wechat WHERE user_id = ?`, userID); err != nil {
		return User{}, err
	}
	return r.FindByID(ctx, userID)
}

func (r *Repository) UpdateProfile(ctx context.Context, userID uint64, nickname, avatar *string) (User, error) {
	if nickname != nil {
		trimmed := strings.TrimSpace(*nickname)
		if trimmed == "" || len([]rune(trimmed)) > 24 {
			return User{}, errors.New("nickname must be 1-24 characters")
		}
		if _, err := r.db.ExecContext(ctx, `UPDATE users SET nickname = ? WHERE id = ?`, trimmed, userID); err != nil {
			return User{}, err
		}
		if _, err := r.db.ExecContext(ctx, `UPDATE room_players SET player_name=? WHERE user_id=?`, trimmed, userID); err != nil {
			return User{}, err
		}
	}
	if avatar != nil {
		if _, err := r.db.ExecContext(ctx, `UPDATE users SET avatar_url = ? WHERE id = ?`, strings.TrimSpace(*avatar), userID); err != nil {
			return User{}, err
		}
		if _, err := r.db.ExecContext(ctx, `UPDATE room_players SET avatar_url=? WHERE user_id=?`, strings.TrimSpace(*avatar), userID); err != nil {
			return User{}, err
		}
	}
	return r.FindByID(ctx, userID)
}

func (r *Repository) ChangePassword(ctx context.Context, userID uint64, current, next string) error {
	if len(next) < r.minLength {
		return ErrWeakPassword
	}
	var hash string
	if err := r.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUserNotFound
		}
		return err
	}
	if hash != "" && bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)) != nil {
		return ErrInvalidCredential
	}
	fresh, err := bcrypt.GenerateFromPassword([]byte(next), r.bcryptCost)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, string(fresh), userID)
	return err
}

func (r *Repository) EnsureSuperAdmin(ctx context.Context, email, password string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || password == "" {
		return User{}, errors.New("super admin email and password are required")
	}
	existing, err := r.FindByEmail(ctx, email)
	if err == nil {
		if existing.Role != RoleSuperAdmin {
			if _, err := r.db.ExecContext(ctx,
				`UPDATE users SET role = 'super_admin', is_developer = 1 WHERE id = ?`, existing.ID); err != nil {
				return User{}, err
			}
		}
		return r.FindByID(ctx, existing.ID)
	}
	if !errors.Is(err, ErrUserNotFound) {
		return User{}, err
	}
	username, err := r.uniqueUsername(ctx, "admin")
	if err != nil {
		return User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), r.bcryptCost)
	if err != nil {
		return User{}, err
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO users (username, email, password_hash, nickname, role, status, is_developer, developer_apply_status, developer_since)
		 VALUES (?, ?, ?, ?, 'super_admin', 'active', 1, 'approved', ?)`,
		username, email, string(hash), "超级管理员", r.now().UTC())
	if err != nil {
		return User{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return r.FindByID(ctx, uint64(id))
}

func (r *Repository) CreateGuestSession(ctx context.Context, nickname, avatar string, ttl time.Duration) (GuestSession, error) {
	sessionID, err := randomString(32)
	if err != nil {
		return GuestSession{}, err
	}
	if nickname == "" {
		suffix, err := randomInt(9000)
		if err != nil {
			return GuestSession{}, err
		}
		nickname = fmt.Sprintf("游客-%d", 1000+suffix)
	}
	if avatar == "" {
		avatar = "/avatars/guest.png"
	}
	expires := r.now().UTC().Add(ttl)
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO guest_sessions (session_id, nickname, avatar_url, expires_at) VALUES (?, ?, ?, ?)`,
		sessionID, nickname, avatar, expires)
	if err != nil {
		return GuestSession{}, fmt.Errorf("insert guest session: %w", err)
	}
	return GuestSession{SessionID: sessionID, Nickname: nickname, AvatarURL: avatar, ExpiresAt: expires}, nil
}

func (r *Repository) FindGuestSession(ctx context.Context, sessionID string) (GuestSession, error) {
	var session GuestSession
	err := r.db.QueryRowContext(ctx,
		`SELECT session_id, nickname, avatar_url, expires_at FROM guest_sessions WHERE session_id = ?`, sessionID).
		Scan(&session.SessionID, &session.Nickname, &session.AvatarURL, &session.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return GuestSession{}, ErrSessionExpired
	}
	if err != nil {
		return GuestSession{}, err
	}
	if r.now().UTC().After(session.ExpiresAt) {
		return GuestSession{}, ErrSessionExpired
	}
	return session, nil
}

func (r *Repository) RenameGuestSession(ctx context.Context, sessionID, nickname string) (GuestSession, error) {
	trimmed := strings.TrimSpace(nickname)
	if trimmed == "" || len([]rune(trimmed)) > 24 {
		return GuestSession{}, errors.New("nickname must be 1-24 characters")
	}
	if _, err := r.FindGuestSession(ctx, sessionID); err != nil {
		return GuestSession{}, err
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE guest_sessions SET nickname = ? WHERE session_id = ?`, trimmed, sessionID); err != nil {
		return GuestSession{}, err
	}
	return r.FindGuestSession(ctx, sessionID)
}

func (r *Repository) PurgeExpiredGuestSessions(ctx context.Context) (int64, error) {
	result, err := r.db.ExecContext(ctx, `DELETE FROM guest_sessions WHERE expires_at < ?`, r.now().UTC())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (r *Repository) recordWeChatBinding(ctx context.Context, userID uint64, openID, unionID, nickname, avatar string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM user_wechat WHERE openid = ?`, openID)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO user_wechat (user_id, openid, unionid, nickname, avatar_url) VALUES (?, ?, ?, ?, ?)`,
		userID, openID, nullable(unionID), nickname, avatar)
	return err
}

func (r *Repository) emailTaken(ctx context.Context, email string) (bool, error) {
	var id uint64
	err := r.db.QueryRowContext(ctx, `SELECT id FROM users WHERE email = ?`, email).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (r *Repository) usernameTaken(ctx context.Context, username string) (bool, error) {
	var id uint64
	err := r.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (r *Repository) uniqueUsername(ctx context.Context, prefix string) (string, error) {
	for attempt := 0; attempt < 30; attempt++ {
		suffix, err := randomString(8)
		if err != nil {
			return "", err
		}
		candidate := prefix + "_" + suffix
		taken, err := r.usernameTaken(ctx, candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", errors.New("could not allocate a unique username")
}

func nullable(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

// DB exposes the underlying handle for sibling packages that need to seed or
// assert on account state in tests and admin tooling.
func (r *Repository) DB() *sql.DB {
	return r.db
}

// ---- 超级管理员用户管理 ----------------------------------------------------

func (r *Repository) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	users := make([]User, 0, 32)
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// DeleteUser 移除账号；外键级联清理其战绩、消息、申请与席位。超级管理员不可删除。
func (r *Repository) DeleteUser(ctx context.Context, userID uint64) error {
	target, err := r.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	if target.Role == RoleSuperAdmin {
		return errors.New("不能删除超级管理员账号")
	}
	_, err = r.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
	return err
}

// AdminSetPassword 由超级管理员直接重置密码（无需原密码）。
func (r *Repository) AdminSetPassword(ctx context.Context, userID uint64, newPassword string) error {
	if len(newPassword) < r.minLength {
		return ErrWeakPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), r.bcryptCost)
	if err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, string(hash), userID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrUserNotFound
	}
	return nil
}

// SetDeveloper 授予或撤销开发者权限。
func (r *Repository) SetDeveloper(ctx context.Context, userID uint64, developer bool) error {
	target, err := r.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	if target.Role == RoleSuperAdmin {
		return errors.New("超级管理员始终拥有开发者权限，无需变更")
	}
	if developer {
		_, err = r.db.ExecContext(ctx,
			`UPDATE users SET is_developer = 1, developer_apply_status = 'approved', developer_since = COALESCE(developer_since, ?) WHERE id = ?`,
			r.now().UTC(), userID)
	} else {
		_, err = r.db.ExecContext(ctx,
			`UPDATE users SET is_developer = 0, developer_apply_status = 'rejected', developer_since = NULL WHERE id = ?`,
			userID)
	}
	return err
}
