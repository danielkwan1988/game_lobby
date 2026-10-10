package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestDefaultsAreValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
}

func TestMissingConfigFileFallsBackToDefaults(t *testing.T) {
	cfg, err := Load([]string{"-config", filepath.Join(t.TempDir(), "absent.yaml")})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Server.Port != 8080 {
		t.Fatalf("port = %d, want 8080", cfg.Server.Port)
	}
}

func TestPriorityFlagOverEnvOverYamlOverDefault(t *testing.T) {
	path := writeConfig(t, "server:\n  port: 9001\nlog:\n  level: warn\n")
	t.Setenv("SERVER_PORT", "9002")
	t.Setenv("LOG_LEVEL", "debug")

	cfg, err := Load([]string{"-config", path, "-port", "9003"})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Server.Port != 9003 {
		t.Fatalf("flag must win: port = %d, want 9003", cfg.Server.Port)
	}
	if cfg.Log.Level != "debug" {
		t.Fatalf("env must beat yaml: level = %q, want debug", cfg.Log.Level)
	}
	if cfg.Server.PublicURL != "http://127.0.0.1:8080" {
		t.Fatalf("default must survive: public url = %q", cfg.Server.PublicURL)
	}
}

func TestWeChatRedirectAndOriginsDeriveFromPublicURL(t *testing.T) {
	path := writeConfig(t, "server:\n  public_url: \"https://lobby.example.com\"\n")
	cfg, err := Load([]string{"-config", path})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if want := "https://lobby.example.com/api/auth/wechat/callback"; cfg.WeChat.RedirectURI != want {
		t.Fatalf("redirect uri = %q, want %q", cfg.WeChat.RedirectURI, want)
	}
	if got := cfg.Security.AllowedOrigins; len(got) != 1 || got[0] != "https://lobby.example.com" {
		t.Fatalf("allowed origins = %#v", got)
	}
}

func TestExplicitWeChatRedirectWins(t *testing.T) {
	path := writeConfig(t, "server:\n  public_url: \"https://lobby.example.com\"\nwechat:\n  redirect_uri: \"https://custom.example.com/cb\"\n")
	cfg, err := Load([]string{"-config", path})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.WeChat.RedirectURI != "https://custom.example.com/cb" {
		t.Fatalf("redirect uri = %q", cfg.WeChat.RedirectURI)
	}
}

func TestYamlBeatsDefaultWhenNoEnvOrFlag(t *testing.T) {
	path := writeConfig(t, "room:\n  idle_timeout_hours: 12\nserver:\n  read_timeout: 15s\n")
	cfg, err := Load([]string{"-config", path})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Room.IdleTimeoutHours != 12 {
		t.Fatalf("idle timeout = %d, want 12", cfg.Room.IdleTimeoutHours)
	}
	if cfg.Server.ReadTimeout != 15*time.Second {
		t.Fatalf("read timeout = %s, want 15s", cfg.Server.ReadTimeout)
	}
}

func TestEnvListAndBoolParsing(t *testing.T) {
	t.Setenv("SECURITY_ALLOWED_ORIGINS", "http://a.test, http://b.test ,")
	t.Setenv("REDIS_DISABLED", "true")
	cfg, err := Load([]string{"-config", filepath.Join(t.TempDir(), "absent.yaml")})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.Security.AllowedOrigins; len(got) != 2 || got[0] != "http://a.test" || got[1] != "http://b.test" {
		t.Fatalf("allowed origins = %#v", got)
	}
	if !cfg.Redis.Disabled {
		t.Fatal("redis disabled must parse from env")
	}
}

func TestRejectsDSNWithDriverPrefix(t *testing.T) {
	cfg := Default()
	cfg.Database.DSN = "mysql:root:pass@tcp(mysql:3306)/game_lobby?charset=utf8mb4"
	if err := cfg.Validate(); err == nil {
		t.Fatal("dsn carrying a mysql: prefix must be rejected")
	}
}

func TestRejectsWeChatEnabledWithoutCredentials(t *testing.T) {
	cfg := Default()
	cfg.WeChat.Enabled = true
	if err := cfg.Validate(); err == nil {
		t.Fatal("wechat.enabled without credentials must be rejected")
	}
	cfg.WeChat.AppID = "wx123"
	cfg.WeChat.AppSecret = "secret"
	// 公众号网页授权要求 https 公网回调地址。
	if err := cfg.Validate(); err == nil {
		t.Fatal("wechat.enabled with an http public_url must be rejected")
	}
	cfg.Server.PublicURL = "https://lobby.example.com"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("wechat with credentials and https must pass: %v", err)
	}
	// snsapi_base 拿不到昵称头像，直接拒绝。
	cfg.WeChat.Scope = "snsapi_base"
	if err := cfg.Validate(); err == nil {
		t.Fatal("snsapi_base must be rejected: no nickname/avatar")
	}
}

func TestRejectsInvalidRanges(t *testing.T) {
	cases := map[string]func(*Config){
		"port":     func(c *Config) { c.Server.Port = 0 },
		"driver":   func(c *Config) { c.Database.Driver = "postgres" },
		"storage":  func(c *Config) { c.Storage.Provider = "ftp" },
		"password": func(c *Config) { c.Security.PasswordMinLength = 4 },
		"captcha":  func(c *Config) { c.Security.CaptchaLength = 2 },
		"idle":     func(c *Config) { c.Room.IdleTimeoutHours = 0 },
		"players":  func(c *Config) { c.Room.MaxPlayersPerRoom = 1 },
	}
	for name, mutate := range cases {
		cfg := Default()
		mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Fatalf("%s: invalid config accepted", name)
		}
	}
}

func TestAddr(t *testing.T) {
	cfg := Default()
	cfg.Server.Host = "127.0.0.1"
	cfg.Server.Port = 9999
	if cfg.Addr() != "127.0.0.1:9999" {
		t.Fatalf("addr = %q", cfg.Addr())
	}
}
