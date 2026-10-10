package avatar

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
	_ "modernc.org/sqlite"
)

type harness struct {
	handler http.Handler
	service *Handler
	tokens  map[string]string
	db      *sql.DB
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := store.NewTestDB(t)
	repo := auth.NewRepository(db.DB, 4, 8)
	signer, err := auth.NewSigner("avatar-test-secret", time.Hour, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for _, role := range []string{"user", "admin", "super_admin", "developer"} {
		user, err := repo.RegisterWithPassword(t.Context(), role+"@avatar.test", role, "test-password", role)
		if err != nil {
			t.Fatal(err)
		}
		dbRole := role
		if role == "developer" {
			dbRole = "user"
		}
		if _, err := db.Exec(`UPDATE users SET role=?, is_developer=? WHERE id=?`, dbRole, role == "developer", user.ID); err != nil {
			t.Fatal(err)
		}
		token, _, err := signer.SignUser(user.ID, user.Username, user.PublicNickname(), "", auth.Role(dbRole), role == "developer")
		if err != nil {
			t.Fatal(err)
		}
		tokens[role] = token
		if role == "user" {
			tokens["stale_super_admin"], _, err = signer.SignUser(user.ID, user.Username, user.PublicNickname(), "", auth.RoleSuperAdmin, false)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	guest, err := repo.CreateGuestSession(t.Context(), "avatar-guest", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tokens["guest"], _, err = signer.SignGuest(guest.SessionID, guest.Nickname, "")
	if err != nil {
		t.Fatal(err)
	}
	service := NewHandler(t.TempDir(), fstest.MapFS{"avatars/catalog.json": &fstest.MapFile{Data: []byte(`[{"id":"cat","name":"小猫","nameEn":"Cat","url":"/avatars/cat.png"}]`)}})
	service.SetProfileStore(db.DB)
	mux := http.NewServeMux()
	service.Register(mux)
	accounts := auth.NewHandler(repo, signer, auth.NewCaptchaStore(4, time.Minute), config.Default())
	accounts.SetAvatarResolver(service.ResolveURL)
	accounts.Register(mux)
	return &harness{handler: auth.NewMiddleware(signer, repo).Resolve(mux), service: service, tokens: tokens, db: db.DB}
}

func upload(t *testing.T, h *harness, token, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("avatar", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/api/admin/avatars", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)
	return recorder
}

func sampleImage(t *testing.T, format string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 120, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 120; x++ {
			pixel := color.NRGBA{R: 255, A: 255}
			if x >= 40 && x < 80 {
				pixel = color.NRGBA{G: 255, A: 255}
			} else if x >= 80 {
				pixel = color.NRGBA{B: 255, A: 255}
			}
			img.SetNRGBA(x, y, pixel)
		}
	}
	var out bytes.Buffer
	var err error
	if format == "jpeg" {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 95})
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestOnlySuperAdminCanUpload(t *testing.T) {
	h := newHarness(t)
	data := sampleImage(t, "png")
	for _, role := range []string{"", "guest", "user", "admin", "developer", "stale_super_admin"} {
		response := upload(t, h, h.tokens[role], "image.png", data)
		want := http.StatusForbidden
		if role == "" {
			want = http.StatusUnauthorized
		}
		if response.Code != want {
			t.Fatalf("%s: %d %s", role, response.Code, response.Body.String())
		}
	}
	entries, err := h.service.catalog()
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestUploadedAvatarsArePublicNormalizedPersistentAndDeduplicated(t *testing.T) {
	for _, format := range []string{"png", "jpeg"} {
		t.Run(format, func(t *testing.T) {
			h := newHarness(t)
			data := append(sampleImage(t, format), []byte("<script>unexpected-metadata</script>")...)
			var first Entry
			for i := 0; i < 2; i++ {
				response := upload(t, h, h.tokens["super_admin"], "../../avatar."+format, data)
				if response.Code != http.StatusCreated {
					t.Fatal(response.Code, response.Body.String())
				}
				var body struct {
					Avatar Entry `json:"avatar"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					first = body.Avatar
				} else if body.Avatar != first {
					t.Fatal("same image created different entries")
				}
			}
			for _, path := range []string{"/api/avatars", "/avatars/catalog.json"} {
				response := httptest.NewRecorder()
				h.handler.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
				if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" || !strings.Contains(response.Body.String(), first.URL) {
					t.Fatal(response.Code, response.Body.String())
				}
				if strings.Contains(response.Body.String(), `"name"`) || strings.Contains(response.Body.String(), `"nameEn"`) {
					t.Fatal("catalog still contains avatar names")
				}
			}
			restarted := NewHandler(filepath.Dir(h.service.directory), h.service.builtins)
			entries, err := restarted.catalog()
			if err != nil || len(entries) != 2 || entries[1] != first {
				t.Fatal("upload not persisted or duplicated", entries, err)
			}
			response := httptest.NewRecorder()
			h.handler.ServeHTTP(response, httptest.NewRequest("GET", first.URL, nil))
			if response.Code != 200 || response.Header().Get("Content-Type") != "image/png" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal(response.Code, response.Header())
			}
			if bytes.Contains(response.Body.Bytes(), []byte("unexpected-metadata")) {
				t.Fatal("original metadata retained")
			}
			decoded, err := png.Decode(bytes.NewReader(response.Body.Bytes()))
			if err != nil || decoded.Bounds().Dx() != 192 || decoded.Bounds().Dy() != 192 {
				t.Fatal("not normalized", err)
			}
			r, g, b, _ := decoded.At(96, 96).RGBA()
			if g < 50000 || r > 10000 || b > 10000 {
				t.Fatal("not center-cropped", r, g, b)
			}
		})
	}
}

func TestInvalidOrOversizedUploadsDoNotEnterCatalog(t *testing.T) {
	h := newHarness(t)
	oversizedDimensions := append([]byte(nil), sampleImage(t, "png")...)
	binary.BigEndian.PutUint32(oversizedDimensions[16:20], 8193)
	binary.BigEndian.PutUint32(oversizedDimensions[29:33], crc32.ChecksumIEEE(oversizedDimensions[12:29]))
	for _, test := range []struct {
		name string
		data []byte
		code int
	}{
		{"fake.png", []byte(`<svg onload="alert(1)"></svg>`), 400},
		{"broken.png", sampleImage(t, "png")[:40], 400},
		{"wide.png", oversizedDimensions, 400},
		{"huge.png", make([]byte, maxUploadBytes+1), 413},
		{"huge-body.png", make([]byte, maxRequestBytes+1), 413},
	} {
		response := upload(t, h, h.tokens["super_admin"], test.name, test.data)
		if response.Code != test.code {
			t.Fatalf("%s: %d %s", test.name, response.Code, response.Body.String())
		}
	}
	entries, err := h.service.catalog()
	if err != nil || len(entries) != 1 {
		t.Fatal("invalid upload was published", entries, err)
	}
}

func TestConcurrentDuplicateUploadsPublishOneCompleteImage(t *testing.T) {
	h := newHarness(t)
	data := sampleImage(t, "png")
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			response := upload(t, h, h.tokens["super_admin"], "shared.png", data)
			if response.Code != http.StatusCreated {
				t.Errorf("upload failed: %d %s", response.Code, response.Body.String())
			}
		}()
	}
	workers.Wait()
	entries, err := h.service.catalog()
	if err != nil || len(entries) != 2 {
		t.Fatal("duplicate catalog entries", entries, err)
	}
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, httptest.NewRequest("GET", entries[1].URL, nil))
	if _, err := png.Decode(bytes.NewReader(response.Body.Bytes())); err != nil {
		t.Fatal("partially written image", err)
	}
}

func TestUploadedImageRouteRejectsUnexpectedPathsAndSymlinks(t *testing.T) {
	h := newHarness(t)
	for _, file := range []string{"../secret", "file.txt", "not-a-hash.png"} {
		request := httptest.NewRequest("GET", "/avatars/uploaded/example", nil)
		request.SetPathValue("file", file)
		response := httptest.NewRecorder()
		h.service.image(response, request)
		if response.Code != http.StatusNotFound {
			t.Fatal(file, response.Code)
		}
	}
	if err := os.MkdirAll(h.service.directory, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := strings.Repeat("a", 64) + ".png"
	if err := os.Symlink(secret, filepath.Join(h.service.directory, file)); err != nil {
		t.Skip("symlinks unavailable", err)
	}
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, httptest.NewRequest("GET", "/avatars/uploaded/"+file, nil))
	if response.Code != http.StatusNotFound {
		t.Fatal("symlink served", response.Code)
	}
	entries, err := h.service.catalog()
	if err != nil || len(entries) != 1 {
		t.Fatal("symlink in catalog", entries, err)
	}
}
