package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Role string

const (
	RoleGuest      Role = "guest"
	RoleUser       Role = "user"
	RoleAdmin      Role = "admin"
	RoleSuperAdmin Role = "super_admin"
)

const (
	TypeAccess = "access"
	TypeGuest  = "guest"
)

var (
	ErrMalformedToken = errors.New("malformed token")
	ErrBadSignature   = errors.New("bad token signature")
	ErrExpiredToken   = errors.New("token expired")
	ErrEmptySecret    = errors.New("jwt secret is empty")
)

type Claims struct {
	Subject     string `json:"sub"`
	UserID      uint64 `json:"uid,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	Username    string `json:"username,omitempty"`
	Nickname    string `json:"nickname,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	Role        Role   `json:"role"`
	IsDeveloper bool   `json:"dev,omitempty"`
	Type        string `json:"type"`
	IssuedAt    int64  `json:"iat"`
	ExpiresAt   int64  `json:"exp"`
}

func (c Claims) IsGuest() bool {
	return c.Type == TypeGuest || c.Role == RoleGuest
}

func (c Claims) IsSuperAdmin() bool {
	return c.Role == RoleSuperAdmin
}

func (c Claims) CanUploadGames() bool {
	return c.Role == RoleSuperAdmin || c.Role == RoleAdmin || c.IsDeveloper
}

type Signer struct {
	secret []byte
	ttl    time.Duration
	guest  time.Duration
	now    func() time.Time
}

func NewSigner(secret string, accessTTL, guestTTL time.Duration) (*Signer, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, ErrEmptySecret
	}
	if accessTTL <= 0 {
		accessTTL = 24 * time.Hour
	}
	if guestTTL <= 0 {
		guestTTL = 168 * time.Hour
	}
	return &Signer{secret: []byte(secret), ttl: accessTTL, guest: guestTTL, now: time.Now}, nil
}

func (s *Signer) SignUser(userID uint64, username, nickname, avatar string, role Role, isDeveloper bool) (string, Claims, error) {
	issued := s.now().UTC()
	claims := Claims{
		Subject:     fmt.Sprintf("user_%d", userID),
		UserID:      userID,
		Username:    username,
		Nickname:    nickname,
		Avatar:      avatar,
		Role:        role,
		IsDeveloper: isDeveloper,
		Type:        TypeAccess,
		IssuedAt:    issued.Unix(),
		ExpiresAt:   issued.Add(s.ttl).Unix(),
	}
	token, err := s.sign(claims)
	return token, claims, err
}

func (s *Signer) SignGuest(sessionID, nickname, avatar string) (string, Claims, error) {
	issued := s.now().UTC()
	claims := Claims{
		Subject:   "session_" + sessionID,
		SessionID: sessionID,
		Nickname:  nickname,
		Avatar:    avatar,
		Role:      RoleGuest,
		Type:      TypeGuest,
		IssuedAt:  issued.Unix(),
		ExpiresAt: issued.Add(s.guest).Unix(),
	}
	token, err := s.sign(claims)
	return token, claims, err
}

func (s *Signer) sign(claims Claims) (string, error) {
	header := map[string]string{"alg": "HS256", "typ": "JWT"}
	headerRaw, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	payloadRaw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	unsigned := encode(headerRaw) + "." + encode(payloadRaw)
	return unsigned + "." + encode(s.mac(unsigned)), nil
}

func (s *Signer) Parse(token string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, ErrMalformedToken
	}
	unsigned := parts[0] + "." + parts[1]
	signature, err := decode(parts[2])
	if err != nil {
		return Claims{}, ErrMalformedToken
	}
	if !hmac.Equal(signature, s.mac(unsigned)) {
		return Claims{}, ErrBadSignature
	}
	payload, err := decode(parts[1])
	if err != nil {
		return Claims{}, ErrMalformedToken
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return Claims{}, ErrMalformedToken
	}
	if claims.ExpiresAt > 0 && s.now().UTC().Unix() >= claims.ExpiresAt {
		return claims, ErrExpiredToken
	}
	return claims, nil
}

func (s *Signer) mac(value string) []byte {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(value))
	return mac.Sum(nil)
}

func (s *Signer) AccessTTL() time.Duration {
	return s.ttl
}

func (s *Signer) GuestTTL() time.Duration {
	return s.guest
}

func encode(raw []byte) string {
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decode(value string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(value)
}

// RandomSecret produces an ephemeral signing key for development runs where
// no secret was configured. Tokens issued with it die with the process.
func RandomSecret() (string, error) {
	return randomString(48)
}
