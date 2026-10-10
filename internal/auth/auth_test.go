package auth

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestSignerRejectsEmptySecret(t *testing.T) {
	if _, err := NewSigner("   ", time.Hour, time.Hour); err != ErrEmptySecret {
		t.Fatalf("err = %v, want ErrEmptySecret", err)
	}
}

func TestSignAndParseUser(t *testing.T) {
	signer, err := NewSigner("secret-key", time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	token, issued, err := signer.SignUser(42, "player1", "玩家1", "/a.png", RoleUser, true)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	parsed, err := signer.Parse(token)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.UserID != 42 || parsed.Username != "player1" || parsed.Nickname != "玩家1" {
		t.Fatalf("claims mismatch: %#v", parsed)
	}
	if parsed.Subject != "user_42" || parsed.Type != TypeAccess {
		t.Fatalf("subject/type mismatch: %#v", parsed)
	}
	if !parsed.IsDeveloper || !parsed.CanUploadGames() {
		t.Fatal("developer flag lost")
	}
	if parsed.IsGuest() {
		t.Fatal("registered user must not be a guest")
	}
	if issued.ExpiresAt != parsed.ExpiresAt {
		t.Fatal("expiry mismatch between issued and parsed claims")
	}
}

func TestSignAndParseGuest(t *testing.T) {
	signer, _ := NewSigner("secret-key", time.Hour, 48*time.Hour)
	token, _, err := signer.SignGuest("sess-1", "游客-8842", "/avatars/guest.png")
	if err != nil {
		t.Fatalf("sign guest: %v", err)
	}
	claims, err := signer.Parse(token)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !claims.IsGuest() || claims.Role != RoleGuest || claims.SessionID != "sess-1" {
		t.Fatalf("guest claims mismatch: %#v", claims)
	}
	if claims.UserID != 0 {
		t.Fatalf("guest must not carry a user id: %#v", claims)
	}
	if claims.CanUploadGames() || claims.IsSuperAdmin() {
		t.Fatal("guest must not hold privileges")
	}
}

func TestParseRejectsTamperedPayload(t *testing.T) {
	signer, _ := NewSigner("secret-key", time.Hour, time.Hour)
	token, _, _ := signer.SignUser(1, "p", "p", "", RoleUser, false)
	parts := strings.Split(token, ".")
	forged, _, _ := signer.SignUser(999, "hacker", "hacker", "", RoleSuperAdmin, true)
	forgedParts := strings.Split(forged, ".")
	mixed := parts[0] + "." + forgedParts[1] + "." + parts[2]
	if _, err := signer.Parse(mixed); err != ErrBadSignature {
		t.Fatalf("err = %v, want ErrBadSignature", err)
	}
}

func TestParseRejectsForeignSecret(t *testing.T) {
	mine, _ := NewSigner("secret-a", time.Hour, time.Hour)
	theirs, _ := NewSigner("secret-b", time.Hour, time.Hour)
	token, _, _ := theirs.SignUser(7, "x", "x", "", RoleSuperAdmin, true)
	if _, err := mine.Parse(token); err != ErrBadSignature {
		t.Fatalf("err = %v, want ErrBadSignature", err)
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	signer, _ := NewSigner("secret-key", time.Hour, time.Hour)
	for _, token := range []string{"", "a", "a.b", "a.b.c.d", "!!.??.$$"} {
		if _, err := signer.Parse(token); err == nil {
			t.Fatalf("token %q accepted", token)
		}
	}
}

func TestParseRejectsExpired(t *testing.T) {
	signer, _ := NewSigner("secret-key", time.Hour, time.Hour)
	base := time.Now()
	signer.now = func() time.Time { return base }
	token, _, _ := signer.SignUser(1, "p", "p", "", RoleUser, false)
	signer.now = func() time.Time { return base.Add(2 * time.Hour) }
	if _, err := signer.Parse(token); err != ErrExpiredToken {
		t.Fatalf("err = %v, want ErrExpiredToken", err)
	}
}

func TestCaptchaIssueProducesDecodablePNG(t *testing.T) {
	store := NewCaptchaStore(4, time.Minute)
	id, code, raw, err := store.Issue()
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if id == "" || len(code) != 4 {
		t.Fatalf("id=%q code=%q", id, code)
	}
	image, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	bounds := image.Bounds()
	if bounds.Dx() < 60 || bounds.Dy() < 30 {
		t.Fatalf("captcha too small: %v", bounds)
	}
	for _, symbol := range code {
		if !strings.ContainsRune(captchaAlphabet, symbol) {
			t.Fatalf("code carries ambiguous symbol %q", symbol)
		}
	}
}

func TestCaptchaVerifyIsCaseInsensitiveAndSingleUse(t *testing.T) {
	store := NewCaptchaStore(4, time.Minute)
	id, code, _, _ := store.Issue()
	if !store.Verify(id, strings.ToLower(code)) {
		t.Fatal("lowercase answer must pass")
	}
	if store.Verify(id, code) {
		t.Fatal("captcha must be single use")
	}
}

func TestCaptchaRejectsWrongAnswerAndUnknownID(t *testing.T) {
	store := NewCaptchaStore(4, time.Minute)
	id, code, _, _ := store.Issue()
	wrong := "ZZZZ"
	if strings.EqualFold(wrong, code) {
		wrong = "YYYY"
	}
	if store.Verify(id, wrong) {
		t.Fatal("wrong answer accepted")
	}
	if store.Verify("no-such-id", code) {
		t.Fatal("unknown id accepted")
	}
}

func TestCaptchaLocksAfterThreeAttempts(t *testing.T) {
	store := NewCaptchaStore(4, time.Minute)
	id, code, _, _ := store.Issue()
	for attempt := 0; attempt < 3; attempt++ {
		store.Verify(id, "0000")
	}
	if store.Verify(id, code) {
		t.Fatal("captcha must lock out after repeated failures")
	}
}

func TestCaptchaExpires(t *testing.T) {
	store := NewCaptchaStore(4, time.Minute)
	base := time.Now()
	store.now = func() time.Time { return base }
	id, code, _, _ := store.Issue()
	store.now = func() time.Time { return base.Add(2 * time.Minute) }
	if store.Verify(id, code) {
		t.Fatal("expired captcha accepted")
	}
	if store.Len() != 0 {
		t.Fatalf("expired entries must be pruned, len = %d", store.Len())
	}
}

func TestEveryGlyphRendersWithoutPanic(t *testing.T) {
	for symbol, rows := range glyphs {
		for index, row := range rows {
			if len(row) != 5 {
				t.Fatalf("glyph %q row %d has width %d, want 5", symbol, index, len(row))
			}
		}
		if _, err := Render(string(symbol)); err != nil {
			t.Fatalf("render %q: %v", symbol, err)
		}
	}
	for _, symbol := range captchaAlphabet {
		if _, ok := glyphs[symbol]; !ok {
			t.Errorf("alphabet symbol %q has no glyph", symbol)
		}
	}
}

func TestCaptchaCodesVary(t *testing.T) {
	store := NewCaptchaStore(5, time.Minute)
	seen := map[string]bool{}
	for index := 0; index < 24; index++ {
		_, code, _, err := store.Issue()
		if err != nil {
			t.Fatalf("issue: %v", err)
		}
		seen[code] = true
	}
	if len(seen) < 20 {
		t.Fatalf("codes not random enough: %d unique of 24", len(seen))
	}
}
