package avatar

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func removeAvatar(h *harness, id, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("DELETE", "/api/admin/avatars/"+id, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	return w
}

func TestDeletionIncludesBuiltinsAndClearsReferences(t *testing.T) {
	h := newHarness(t)
	response := upload(t, h, h.tokens["super_admin"], "custom.png", sampleImage(t, "png"))
	var saved struct {
		Avatar Entry `json:"avatar"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []Entry{saved.Avatar, {ID: "cat", URL: "/avatars/cat.png"}} {
		for _, role := range []string{"", "user", "guest", "admin", "developer", "stale_super_admin"} {
			w := removeAvatar(h, entry.ID, h.tokens[role])
			want := http.StatusForbidden
			if role == "" {
				want = http.StatusUnauthorized
			}
			if w.Code != want {
				t.Fatal(role, w.Code, w.Body.String())
			}
		}
		if _, err := h.db.Exec(`UPDATE users SET avatar_url=? WHERE username='user'`, entry.URL); err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.Exec(`UPDATE guest_sessions SET avatar_url=?`, entry.URL); err != nil {
			t.Fatal(err)
		}
		w := removeAvatar(h, entry.ID, h.tokens["super_admin"])
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var refs int
		if err := h.db.QueryRow(`SELECT COUNT(*) FROM users WHERE avatar_url=?`, entry.URL).Scan(&refs); err != nil || refs != 0 {
			t.Fatal(refs, err)
		}
		if err := h.db.QueryRow(`SELECT COUNT(*) FROM guest_sessions WHERE avatar_url=?`, entry.URL).Scan(&refs); err != nil || refs != 0 {
			t.Fatal(refs, err)
		}
		if h.service.ResolveURL(entry.URL) != fallbackURL {
			t.Fatal("deleted URL not resolved")
		}
		old := httptest.NewRecorder()
		h.handler.ServeHTTP(old, httptest.NewRequest("GET", entry.URL, nil))
		if old.Code != 200 || !bytes.Equal(old.Body.Bytes(), placeholderPNG) {
			t.Fatal("old link is broken or still serves removed image", old.Code)
		}
		for _, role := range []string{"user", "guest"} {
			body, _ := json.Marshal(map[string]string{"avatarUrl": entry.URL})
			req := httptest.NewRequest("PUT", "/api/auth/profile", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+h.tokens[role])
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			h.handler.ServeHTTP(out, req)
			if out.Code != 409 {
				t.Fatal("stale selection accepted", role, out.Code, out.Body.String())
			}
		}
		if w := removeAvatar(h, entry.ID, h.tokens["super_admin"]); w.Code != 200 {
			t.Fatal("delete retry failed", w.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(h.service.directory, strings.TrimPrefix(saved.Avatar.ID, "uploaded-")+".png")); !os.IsNotExist(err) {
		t.Fatal("uploaded file was not removed", err)
	}
	reloaded := NewHandler(filepath.Dir(h.service.directory), h.service.builtins)
	if err := reloaded.StartupError(); err != nil {
		t.Fatal(err)
	}
	entries, err := reloaded.catalog()
	if err != nil || len(entries) != 0 {
		t.Fatal("deletions lost on restart", entries, err)
	}
	if reloaded.ResolveURL("/avatars/cat.png?old=1") != fallbackURL {
		t.Fatal("retired builtin restored through query string")
	}
	if w := removeAvatar(h, "missing", h.tokens["super_admin"]); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestExplicitReuploadRestoresDeletedUploadedImage(t *testing.T) {
	h := newHarness(t)
	data := sampleImage(t, "png")
	out := upload(t, h, h.tokens["super_admin"], "a.png", data)
	var body struct {
		Avatar Entry `json:"avatar"`
	}
	_ = json.Unmarshal(out.Body.Bytes(), &body)
	if w := removeAvatar(h, body.Avatar.ID, h.tokens["super_admin"]); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	restored := upload(t, h, h.tokens["super_admin"], "b.png", data)
	if restored.Code != 201 {
		t.Fatal(restored.Body.String())
	}
	if h.service.ResolveURL(body.Avatar.URL) != body.Avatar.URL {
		t.Fatal("reuploaded image remains deleted")
	}
	entries, err := h.service.catalog()
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
}
