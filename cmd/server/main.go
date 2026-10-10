package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/avatar"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/developer"
	"github.com/o-daniel-guan/upside-down-lobby/internal/friends"
	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameruntime"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameserver"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
	"github.com/o-daniel-guan/upside-down-lobby/internal/lobby"
	"github.com/o-daniel-guan/upside-down-lobby/internal/logx"
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
	"github.com/o-daniel-guan/upside-down-lobby/internal/record"
	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
	"github.com/o-daniel-guan/upside-down-lobby/internal/webui"
)

var version = "0.1.0-dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		return err
	}

	logger, closer, err := logx.New(cfg.Log)
	if err != nil {
		return err
	}
	if closer != nil {
		defer closer.Close()
	}

	if cfg.Security.JWTSecret == "" {
		generated, err := auth.RandomSecret()
		if err != nil {
			return fmt.Errorf("generate jwt secret: %w", err)
		}
		cfg.Security.JWTSecret = generated
		logger.Warn("security.jwt_secret is empty; generated an ephemeral secret",
			slog.String("hint", "set SECURITY_JWT_SECRET so tokens survive restarts"))
	}

	logger.Info("starting lobby server",
		slog.String("version", version),
		slog.String("addr", cfg.Addr()),
		slog.String("public_url", cfg.Server.PublicURL),
		slog.String("db_driver", cfg.Database.Driver),
		slog.String("storage", cfg.Storage.Provider),
		slog.Bool("wechat_enabled", cfg.WeChat.Enabled),
		slog.Bool("web_embedded", webui.Available()),
	)

	// SQLite cannot create its own parent directories; a fresh nested DSN
	// path would otherwise fail on first boot.
	if cfg.Database.Driver == "sqlite" {
		if dir := filepath.Dir(cfg.Database.DSN); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create database directory: %w", err)
			}
		}
	}

	db, err := store.Open(cfg.Database)
	if err != nil {
		return err
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("database unreachable: %w", err)
	}
	logger.Info("database connected", slog.String("driver", db.Driver))

	if cfg.Database.AutoMigrate {
		if err := db.Migrate(ctx); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		logger.Info("migrations applied")
	}

	repo := auth.NewRepository(db.DB, cfg.Security.BcryptCost, cfg.Security.PasswordMinLength)
	signer, err := auth.NewSigner(cfg.Security.JWTSecret,
		time.Duration(cfg.Security.JWTExpireHours)*time.Hour,
		time.Duration(cfg.Security.GuestExpireHours)*time.Hour)
	if err != nil {
		return err
	}
	captcha := auth.NewCaptchaStore(cfg.Security.CaptchaLength,
		time.Duration(cfg.Security.CaptchaExpireMin)*time.Minute)

	if cfg.Security.SuperAdminEmail != "" && cfg.Security.SuperAdminPass != "" {
		admin, err := repo.EnsureSuperAdmin(ctx, cfg.Security.SuperAdminEmail, cfg.Security.SuperAdminPass)
		if err != nil {
			return fmt.Errorf("provision super admin: %w", err)
		}
		logger.Info("super admin ready",
			slog.Uint64("id", admin.ID),
			slog.String("email", cfg.Security.SuperAdminEmail))
	} else {
		logger.Warn("super admin not configured",
			slog.String("hint", "set security.super_admin_email and security.super_admin_password to enable game uploads"))
	}

	mux := http.NewServeMux()
	started := time.Now()

	authHandler := auth.NewHandler(repo, signer, captcha, cfg)
	avatarFiles, err := webui.Files()
	if err != nil {
		return fmt.Errorf("load avatar assets: %w", err)
	}
	avatarHandler := avatar.NewHandler(cfg.Storage.LocalPath, avatarFiles)
	if err := avatarHandler.StartupError(); err != nil {
		return fmt.Errorf("load avatar library: %w", err)
	}
	avatarHandler.SetProfileStore(db.DB)
	avatarHandler.Register(mux)
	authHandler.SetAvatarResolver(avatarHandler.ResolveURL)
	authHandler.Register(mux)

	messages := message.NewRepository(db.DB)
	message.NewHandler(messages).Register(mux)

	friendsRepo := friends.NewRepository(db.DB)
	friends.NewHandler(friendsRepo, func(ctx context.Context, senderID, receiverID uint64, subject, content string) error {
		_, err := messages.NotifyKind(ctx, senderID, receiverID, message.TypeFriendMessage, subject, content, nil)
		return err
	}).Register(mux)

	developers := developer.NewRepository(db.DB)
	developer.NewHandler(developers, messages).Register(mux)

	games := game.NewRepository(db.DB)
	runtimes := gameruntime.New(db.DB, cfg.Storage.LocalPath, logger)
	defer runtimes.Close()
	games.SetRuntimes(runtimes)
	if err := runtimes.MigrateSessions(ctx); err != nil {
		return err
	}
	game.NewHandler(games, cfg, logger).Register(mux)

	rooms := lobby.NewRepository(db.DB, cfg.Room.IdleTimeoutHours,
		cfg.Room.MaxRoomsPerUser, cfg.Security.BcryptCost)
	records := record.NewRepository(db.DB)

	// The relay is the authoritative witness of every match, so settlement runs
	// server-side instead of trusting a client-submitted result.
	hub := relay.NewHub(logger, record.NewService(records, rooms, games, logger))
	lobbyHandler := lobby.NewHandler(rooms, games, hub, cfg, logger, runtimes)
	if err := lobbyHandler.StartupError(); err != nil {
		return fmt.Errorf("restore game sessions: %w", err)
	}
	defer lobbyHandler.Shutdown()
	lobbyHandler.Sessions().SetAvatarResolver(avatarHandler.ResolveURL)
	lobbyHandler.Register(mux)
	record.NewHandler(records).Register(mux)

	// 服务器权威会话的引擎时钟：推进夜晚时段等时间驱动的状态并广播。
	// 放在 server 而非房主浏览器，战局不再依赖房主在线。
	clockDone := make(chan struct{})
	defer func() { stop(); <-clockDone }()
	go func() {
		defer close(clockDone)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				lobbyHandler.TickSessions(now)
			}
		}
	}()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		status := "ok"
		dbState := "ok"
		if err := db.Ping(r.Context()); err != nil {
			status = "degraded"
			dbState = err.Error()
		}
		code := http.StatusOK
		if status != "ok" {
			code = http.StatusServiceUnavailable
		}
		httpx.JSON(w, code, map[string]any{
			"status":   status,
			"uptime":   int(time.Since(started).Seconds()),
			"version":  version,
			"database": dbState,
			"go":       runtime.Version(),
		})
	})

	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{
			"publicUrl":         cfg.Server.PublicURL,
			"wechatEnabled":     cfg.WeChat.Enabled,
			"guestEnabled":      true,
			"captchaLength":     cfg.Security.CaptchaLength,
			"passwordMinLength": cfg.Security.PasswordMinLength,
			"maxPlayersPerRoom": cfg.Room.MaxPlayersPerRoom,
			"roomIdleHours":     cfg.Room.IdleTimeoutHours,
			"locales":           []string{"zh", "en"},
			"version":           version,
		})
	})

	// Everything that is not an API route falls through to the embedded SPA.
	// data/www/ shadows it for operator-owned files — 微信网页授权的域名校验
	// 文件（MP_verify_*.txt）放这里，域名归属验证才能通过。
	localWWW := http.FileServer(http.Dir("data/www"))
	spa, err := webui.Handler()
	if err != nil {
		return fmt.Errorf("load web assets: %w", err)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
			httpx.Fail(w, http.StatusNotFound, "not_found", "resource not found")
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/") && !strings.Contains(r.URL.Path, "..") {
			if info, err := os.Stat(path.Join("data/www", path.Clean("/"+r.URL.Path))); err == nil && !info.IsDir() {
				localWWW.ServeHTTP(w, r)
				return
			}
		}
		if !webui.Available() {
			httpx.Fail(w, http.StatusServiceUnavailable, "web_missing",
				"前端资源未构建，请先在 web/ 目录执行 npm install && npm run build")
			return
		}
		spa.ServeHTTP(w, r)
	})

	middleware := auth.NewMiddleware(signer, repo)
	handler := httpx.Chain(mux,
		httpx.Recover(logger),
		httpx.Logging(logger),
		httpx.CORS(cfg.Security.AllowedOrigins),
		middleware.Resolve,
	)

	server := &http.Server{
		Addr:         cfg.Addr(),
		Handler:      handler,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http listening", slog.String("addr", cfg.Addr()))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	go purgeGuestSessions(ctx, repo, logger)
	go purgeIdleRooms(ctx, rooms, hub, logger, cfg.Room.CleanupEverySec, lobbyHandler.Sessions())

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	logger.Info("stopped cleanly")
	return nil
}

// purgeIdleRooms destroys rooms that sat idle past the configured window and
// evicts any sockets still attached to them.
func purgeIdleRooms(ctx context.Context, rooms *lobby.Repository, hub *relay.Hub, logger *slog.Logger, everySeconds int, sessions *gameserver.Manager) {
	if everySeconds <= 0 {
		everySeconds = 60
	}
	ticker := time.NewTicker(time.Duration(everySeconds) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			expired, err := rooms.PurgeExpired(ctx)
			if err != nil {
				logger.Warn("purge idle rooms failed", slog.String("error", err.Error()))
				continue
			}
			for _, roomID := range expired {
				sessions.Close(roomID)
				hub.CloseRoom(roomID, "房间空闲超时，已自动解散")
			}
			if len(expired) > 0 {
				logger.Info("purged idle rooms", slog.Int("count", len(expired)))
			}
		}
	}
}

func purgeGuestSessions(ctx context.Context, repo *auth.Repository, logger *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			removed, err := repo.PurgeExpiredGuestSessions(ctx)
			if err != nil {
				logger.Warn("purge guest sessions failed", slog.String("error", err.Error()))
				continue
			}
			if removed > 0 {
				logger.Info("purged expired guest sessions", slog.Int64("count", removed))
			}
		}
	}
}
