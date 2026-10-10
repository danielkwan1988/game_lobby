package config

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Server struct {
	Host         string        `yaml:"host"`
	Port         int           `yaml:"port"`
	PublicURL    string        `yaml:"public_url"`
	ReadTimeout  time.Duration `yaml:"read_timeout"`
	WriteTimeout time.Duration `yaml:"write_timeout"`
	TrustedProxy []string      `yaml:"trusted_proxies"`
}

type Database struct {
	Driver       string `yaml:"driver"`
	DSN          string `yaml:"dsn"`
	MaxOpenConns int    `yaml:"max_open_conns"`
	MaxIdleConns int    `yaml:"max_idle_conns"`
	AutoMigrate  bool   `yaml:"auto_migrate"`
}

type Redis struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
	PoolSize int    `yaml:"pool_size"`
	Disabled bool   `yaml:"disabled"`
}

type Storage struct {
	Provider   string `yaml:"provider"`
	LocalPath  string `yaml:"local_path"`
	PublicBase string `yaml:"public_base"`
	Endpoint   string `yaml:"endpoint"`
	AccessKey  string `yaml:"access_key"`
	SecretKey  string `yaml:"secret_key"`
	Bucket     string `yaml:"bucket"`
	UseSSL     bool   `yaml:"use_ssl"`
}

type WeChat struct {
	Enabled     bool   `yaml:"enabled"`
	AppID       string `yaml:"app_id"`
	AppSecret   string `yaml:"app_secret"`
	RedirectURI string `yaml:"redirect_uri"`
	Scope       string `yaml:"scope"`
}

type Room struct {
	IdleTimeoutHours  int `yaml:"idle_timeout_hours"`
	MaxRoomsPerUser   int `yaml:"max_rooms_per_user"`
	MaxPlayersPerRoom int `yaml:"max_players_per_room"`
	CleanupEverySec   int `yaml:"cleanup_every_seconds"`
	ReclaimGraceSec   int `yaml:"reclaim_grace_seconds"`
}

type Game struct {
	PackageMaxSizeMB int      `yaml:"package_max_size_mb"`
	IconMaxSizeKB    int      `yaml:"icon_max_size_kb"`
	AllowedEntry     []string `yaml:"allowed_entry"`
}

type Security struct {
	JWTSecret         string   `yaml:"jwt_secret"`
	JWTExpireHours    int      `yaml:"jwt_expire_hours"`
	GuestExpireHours  int      `yaml:"guest_expire_hours"`
	PasswordMinLength int      `yaml:"password_min_length"`
	CaptchaExpireMin  int      `yaml:"captcha_expire_minutes"`
	CaptchaLength     int      `yaml:"captcha_length"`
	BcryptCost        int      `yaml:"bcrypt_cost"`
	SuperAdminEmail   string   `yaml:"super_admin_email"`
	SuperAdminPass    string   `yaml:"super_admin_password"`
	AllowedOrigins    []string `yaml:"allowed_origins"`
}

type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
	File   string `yaml:"file"`
}

type Config struct {
	Server   Server   `yaml:"server"`
	Database Database `yaml:"database"`
	Redis    Redis    `yaml:"redis"`
	Storage  Storage  `yaml:"storage"`
	WeChat   WeChat   `yaml:"wechat"`
	Room     Room     `yaml:"room"`
	Game     Game     `yaml:"game"`
	Security Security `yaml:"security"`
	Log      Log      `yaml:"log"`
}

func Default() Config {
	return Config{
		Server: Server{
			Host:         "0.0.0.0",
			Port:         8080,
			PublicURL:    "http://127.0.0.1:8080",
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 30 * time.Second,
		},
		Database: Database{
			Driver:       "mysql",
			DSN:          "lobby:lobby@tcp(127.0.0.1:3306)/game_lobby?charset=utf8mb4&parseTime=true&loc=Local",
			MaxOpenConns: 20,
			MaxIdleConns: 5,
			AutoMigrate:  true,
		},
		Redis: Redis{Addr: "127.0.0.1:6379", DB: 0, PoolSize: 10},
		Storage: Storage{
			Provider:   "local",
			LocalPath:  "./data/storage",
			PublicBase: "/files",
			Bucket:     "lobby",
		},
		WeChat: WeChat{Scope: "snsapi_userinfo"},
		Room: Room{
			IdleTimeoutHours:  24,
			MaxRoomsPerUser:   10,
			MaxPlayersPerRoom: 8,
			CleanupEverySec:   60,
			ReclaimGraceSec:   180,
		},
		Game: Game{
			PackageMaxSizeMB: 200,
			IconMaxSizeKB:    512,
			AllowedEntry:     []string{"index.html"},
		},
		Security: Security{
			JWTExpireHours:    24,
			GuestExpireHours:  168,
			PasswordMinLength: 8,
			CaptchaExpireMin:  10,
			CaptchaLength:     4,
			BcryptCost:        10,
		},
		Log: Log{Level: "info", Format: "text"},
	}
}

func Load(args []string) (Config, error) {
	cfg := Default()

	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	var configPath string
	var flagPort int
	var flagDSN, flagRedis, flagLevel, flagPublicURL string
	fs.StringVar(&configPath, "config", envOr("LOBBY_CONFIG", "config/config.yaml"), "path to yaml config")
	fs.IntVar(&flagPort, "port", 0, "override server port")
	fs.StringVar(&flagDSN, "dsn", "", "override database dsn")
	fs.StringVar(&flagRedis, "redis", "", "override redis addr")
	fs.StringVar(&flagLevel, "log-level", "", "override log level")
	fs.StringVar(&flagPublicURL, "public-url", "", "override public url")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}

	if raw, err := os.ReadFile(configPath); err == nil {
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return cfg, fmt.Errorf("parse %s: %w", configPath, err)
		}
	} else if !os.IsNotExist(err) {
		return cfg, fmt.Errorf("read %s: %w", configPath, err)
	}

	applyEnv(&cfg)

	if flagPort > 0 {
		cfg.Server.Port = flagPort
	}
	if flagDSN != "" {
		cfg.Database.DSN = flagDSN
	}
	if flagRedis != "" {
		cfg.Redis.Addr = flagRedis
	}
	if flagLevel != "" {
		cfg.Log.Level = flagLevel
	}
	if flagPublicURL != "" {
		cfg.Server.PublicURL = flagPublicURL
	}

	if cfg.Security.JWTSecret == "" {
		if secret := os.Getenv("SECURITY_JWT_SECRET"); secret != "" {
			cfg.Security.JWTSecret = secret
		}
	}
	if cfg.WeChat.RedirectURI == "" {
		cfg.WeChat.RedirectURI = strings.TrimRight(cfg.Server.PublicURL, "/") + "/api/auth/wechat/callback"
	}
	if len(cfg.Security.AllowedOrigins) == 0 {
		cfg.Security.AllowedOrigins = []string{cfg.Server.PublicURL}
	}
	return cfg, cfg.Validate()
}

func applyEnv(cfg *Config) {
	setString("SERVER_HOST", &cfg.Server.Host)
	setInt("SERVER_PORT", &cfg.Server.Port)
	setString("SERVER_PUBLIC_URL", &cfg.Server.PublicURL)
	setDuration("SERVER_READ_TIMEOUT", &cfg.Server.ReadTimeout)
	setDuration("SERVER_WRITE_TIMEOUT", &cfg.Server.WriteTimeout)
	setList("SERVER_TRUSTED_PROXIES", &cfg.Server.TrustedProxy)

	setString("DATABASE_DRIVER", &cfg.Database.Driver)
	setString("DATABASE_DSN", &cfg.Database.DSN)
	setInt("DATABASE_MAX_OPEN_CONNS", &cfg.Database.MaxOpenConns)
	setInt("DATABASE_MAX_IDLE_CONNS", &cfg.Database.MaxIdleConns)
	setBool("DATABASE_AUTO_MIGRATE", &cfg.Database.AutoMigrate)

	setString("REDIS_ADDR", &cfg.Redis.Addr)
	setString("REDIS_PASSWORD", &cfg.Redis.Password)
	setInt("REDIS_DB", &cfg.Redis.DB)
	setInt("REDIS_POOL_SIZE", &cfg.Redis.PoolSize)
	setBool("REDIS_DISABLED", &cfg.Redis.Disabled)

	setString("STORAGE_PROVIDER", &cfg.Storage.Provider)
	setString("STORAGE_LOCAL_PATH", &cfg.Storage.LocalPath)
	setString("STORAGE_PUBLIC_BASE", &cfg.Storage.PublicBase)
	setString("STORAGE_ENDPOINT", &cfg.Storage.Endpoint)
	setString("STORAGE_ACCESS_KEY", &cfg.Storage.AccessKey)
	setString("STORAGE_SECRET_KEY", &cfg.Storage.SecretKey)
	setString("STORAGE_BUCKET", &cfg.Storage.Bucket)
	setBool("STORAGE_USE_SSL", &cfg.Storage.UseSSL)

	setBool("WECHAT_ENABLED", &cfg.WeChat.Enabled)
	setString("WECHAT_APP_ID", &cfg.WeChat.AppID)
	setString("WECHAT_APP_SECRET", &cfg.WeChat.AppSecret)
	setString("WECHAT_REDIRECT_URI", &cfg.WeChat.RedirectURI)
	setString("WECHAT_SCOPE", &cfg.WeChat.Scope)

	setInt("ROOM_IDLE_TIMEOUT_HOURS", &cfg.Room.IdleTimeoutHours)
	setInt("ROOM_MAX_ROOMS_PER_USER", &cfg.Room.MaxRoomsPerUser)
	setInt("ROOM_MAX_PLAYERS_PER_ROOM", &cfg.Room.MaxPlayersPerRoom)
	setInt("ROOM_CLEANUP_EVERY_SECONDS", &cfg.Room.CleanupEverySec)
	setInt("ROOM_RECLAIM_GRACE_SECONDS", &cfg.Room.ReclaimGraceSec)

	setInt("GAME_PACKAGE_MAX_SIZE_MB", &cfg.Game.PackageMaxSizeMB)
	setInt("GAME_ICON_MAX_SIZE_KB", &cfg.Game.IconMaxSizeKB)
	setList("GAME_ALLOWED_ENTRY", &cfg.Game.AllowedEntry)

	setString("SECURITY_JWT_SECRET", &cfg.Security.JWTSecret)
	setInt("SECURITY_JWT_EXPIRE_HOURS", &cfg.Security.JWTExpireHours)
	setInt("SECURITY_GUEST_EXPIRE_HOURS", &cfg.Security.GuestExpireHours)
	setInt("SECURITY_PASSWORD_MIN_LENGTH", &cfg.Security.PasswordMinLength)
	setInt("SECURITY_CAPTCHA_EXPIRE_MINUTES", &cfg.Security.CaptchaExpireMin)
	setInt("SECURITY_CAPTCHA_LENGTH", &cfg.Security.CaptchaLength)
	setInt("SECURITY_BCRYPT_COST", &cfg.Security.BcryptCost)
	setString("SECURITY_SUPER_ADMIN_EMAIL", &cfg.Security.SuperAdminEmail)
	setString("SECURITY_SUPER_ADMIN_PASSWORD", &cfg.Security.SuperAdminPass)
	setList("SECURITY_ALLOWED_ORIGINS", &cfg.Security.AllowedOrigins)

	setString("LOG_LEVEL", &cfg.Log.Level)
	setString("LOG_FORMAT", &cfg.Log.Format)
	setString("LOG_FILE", &cfg.Log.File)
}

func (c Config) Validate() error {
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port %d out of range", c.Server.Port)
	}
	switch c.Database.Driver {
	case "mysql", "sqlite":
	default:
		return fmt.Errorf("database.driver %q unsupported", c.Database.Driver)
	}
	if c.Database.DSN == "" {
		return fmt.Errorf("database.dsn is required")
	}
	if strings.HasPrefix(c.Database.DSN, "mysql:") && c.Database.Driver == "mysql" {
		return fmt.Errorf("database.dsn must not carry a %q scheme prefix", "mysql:")
	}
	switch c.Storage.Provider {
	case "local", "minio", "s3":
	default:
		return fmt.Errorf("storage.provider %q unsupported", c.Storage.Provider)
	}
	if c.Storage.Provider == "local" && c.Storage.LocalPath == "" {
		return fmt.Errorf("storage.local_path is required for local provider")
	}
	if c.WeChat.Enabled && (c.WeChat.AppID == "" || c.WeChat.AppSecret == "") {
		return fmt.Errorf("wechat.enabled requires app_id and app_secret")
	}
	if c.WeChat.Enabled {
		// 公众号网页授权的回调必须落在已配置的 https 域名上，否则微信直接拒绝。
		public := strings.TrimRight(c.Server.PublicURL, "/")
		if !strings.HasPrefix(public, "https://") {
			return fmt.Errorf("wechat.enabled requires server.public_url to be https (got %q)", c.Server.PublicURL)
		}
		if c.WeChat.RedirectURI != "" && !strings.HasPrefix(c.WeChat.RedirectURI, "https://") {
			return fmt.Errorf("wechat.redirect_uri must be https (got %q)", c.WeChat.RedirectURI)
		}
		if c.WeChat.Scope != "snsapi_userinfo" && c.WeChat.Scope != "snsapi_base" {
			return fmt.Errorf("wechat.scope must be snsapi_userinfo or snsapi_base")
		}
		if c.WeChat.Scope == "snsapi_base" {
			return fmt.Errorf("wechat.scope snsapi_base 无法获取昵称头像，请使用 snsapi_userinfo")
		}
	}
	if c.Security.PasswordMinLength < 6 {
		return fmt.Errorf("security.password_min_length must be >= 6")
	}
	if c.Security.CaptchaLength < 4 || c.Security.CaptchaLength > 8 {
		return fmt.Errorf("security.captcha_length must be between 4 and 8")
	}
	if c.Room.IdleTimeoutHours <= 0 {
		return fmt.Errorf("room.idle_timeout_hours must be positive")
	}
	if c.Room.MaxPlayersPerRoom < 2 {
		return fmt.Errorf("room.max_players_per_room must be >= 2")
	}
	return nil
}

func (c Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Server.Host, c.Server.Port)
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func setString(key string, target *string) {
	if value := os.Getenv(key); value != "" {
		*target = value
	}
}

func setInt(key string, target *int) {
	if value := os.Getenv(key); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			*target = parsed
		}
	}
}

func setBool(key string, target *bool) {
	if value := os.Getenv(key); value != "" {
		if parsed, err := strconv.ParseBool(value); err == nil {
			*target = parsed
		}
	}
}

func setDuration(key string, target *time.Duration) {
	if value := os.Getenv(key); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil {
			*target = parsed
		}
	}
}

func setList(key string, target *[]string) {
	if value := os.Getenv(key); value != "" {
		parts := strings.Split(value, ",")
		out := make([]string, 0, len(parts))
		for _, part := range parts {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		*target = out
	}
}
