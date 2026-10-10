package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/developer"
	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/lobby"
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
	"github.com/o-daniel-guan/upside-down-lobby/internal/record"
	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

// Route registration panics at runtime when two patterns are ambiguous, which
// would only surface after deployment. Wiring every module here turns that into
// a test failure instead.
func TestEveryModuleRegistersWithoutPatternConflicts(t *testing.T) {
	db := store.NewTestDB(t)
	cfg := config.Default()
	cfg.Security.JWTSecret = "test-secret"
	cfg.Storage.LocalPath = t.TempDir()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	users := auth.NewRepository(db.DB, 4, 8)
	signer, err := auth.NewSigner(cfg.Security.JWTSecret, time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	captcha := auth.NewCaptchaStore(4, time.Minute)
	messages := message.NewRepository(db.DB)
	developers := developer.NewRepository(db.DB)
	games := game.NewRepository(db.DB)
	rooms := lobby.NewRepository(db.DB, 24, 10, 4)
	records := record.NewRepository(db.DB)
	hub := relay.NewHub(logger, record.NewService(records, rooms, games, logger))

	mux := http.NewServeMux()
	auth.NewHandler(users, signer, captcha, cfg).Register(mux)
	message.NewHandler(messages).Register(mux)
	developer.NewHandler(developers, messages).Register(mux)
	game.NewHandler(games, cfg, logger).Register(mux)
	lobby.NewHandler(rooms, games, hub, cfg, logger).Register(mux)
	record.NewHandler(records).Register(mux)

	handler := auth.NewMiddleware(signer, users).Resolve(mux)

	// Spot-check that the public routes resolve to a handler rather than 404.
	cases := []struct {
		method string
		path   string
		reject int
	}{
		{"GET", "/api/auth/captcha", http.StatusOK},
		{"POST", "/api/auth/guest", http.StatusOK},
		{"GET", "/api/auth/me", http.StatusUnauthorized},
		{"GET", "/api/games", http.StatusOK},
		{"GET", "/api/rooms", http.StatusOK},
		{"GET", "/api/rooms/mine", http.StatusUnauthorized},
		{"GET", "/api/rooms/by-code/ABCD", http.StatusNotFound},
		{"GET", "/api/records/my", http.StatusUnauthorized},
		{"GET", "/api/records/my/stats", http.StatusUnauthorized},
		{"GET", "/api/records/room/room-1", http.StatusUnauthorized},
		{"GET", "/api/messages", http.StatusUnauthorized},
		{"GET", "/api/developer/status", http.StatusUnauthorized},
		{"GET", "/api/admin/games", http.StatusUnauthorized},
		{"GET", "/api/admin/messages", http.StatusUnauthorized},
		{"GET", "/api/admin/developer/applications", http.StatusUnauthorized},
	}
	for _, testCase := range cases {
		request := httptest.NewRequest(testCase.method, testCase.path, nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusNotFound && testCase.reject != http.StatusNotFound {
			t.Errorf("%s %s is not routed anywhere", testCase.method, testCase.path)
			continue
		}
		if recorder.Code != testCase.reject {
			t.Errorf("%s %s status = %d, want %d", testCase.method, testCase.path, recorder.Code, testCase.reject)
		}
	}
}
