package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
)

// TestDSNEnv points the suite at a real MySQL instance. MySQL is the production
// database, so when the variable is present every test runs against it. Without
// it the suite falls back to an on-disk SQLite file so that `go test ./...`
// never requires a running server.
const TestDSNEnv = "TEST_MYSQL_DSN"

// Tables ordered so that truncation never trips a foreign key.
var truncationOrder = []string{
	"game_runtimes",
	"room_invitations",
	"friend_notes",
	"game_actions",
	"game_sessions",
	"match_reports",
	"game_records",
	"room_players",
	"rooms",
	"game_configs",
	"game_versions",
	"games",
	"friendships",
	"messages",
	"developer_applications",
	"user_wechat",
	"guest_sessions",
	"users",
}

var (
	sharedOnce sync.Once
	sharedDB   *DB
	sharedErr  error
	sharedMu   sync.Mutex
)

// NewTestDB hands out a migrated database for tests. Under MySQL the whole
// package shares one schema and each test truncates it, because re-running the
// full migration set per test is far too slow.
func NewTestDB(t *testing.T) *DB {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv(TestDSNEnv))
	if dsn == "" {
		db, err := Open(config.Database{
			Driver:       "sqlite",
			DSN:          path.Join(t.TempDir(), "lobby.db"),
			MaxOpenConns: 1,
			MaxIdleConns: 1,
		})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		t.Cleanup(func() {
			db.Close()
		})
		if err := db.Migrate(context.Background()); err != nil {
			t.Fatalf("migrate sqlite: %v", err)
		}
		return db
	}

	sharedOnce.Do(func() {
		schema := fmt.Sprintf("lobby_test_%d", hashName(packageTag()))
		admin, err := sql.Open("mysql", dsn)
		if err != nil {
			sharedErr = fmt.Errorf("open mysql: %w", err)
			return
		}
		defer admin.Close()

		if _, err := admin.Exec("DROP DATABASE IF EXISTS `" + schema + "`"); err != nil {
			sharedErr = fmt.Errorf("drop schema: %w", err)
			return
		}
		if _, err := admin.Exec("CREATE DATABASE `" + schema + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
			sharedErr = fmt.Errorf("create schema: %w", err)
			return
		}
		db, err := Open(config.Database{
			Driver:       "mysql",
			DSN:          swapSchema(dsn, schema),
			MaxOpenConns: 8,
			MaxIdleConns: 4,
		})
		if err != nil {
			sharedErr = fmt.Errorf("open schema: %w", err)
			return
		}
		if err := db.Migrate(context.Background()); err != nil {
			sharedErr = fmt.Errorf("migrate mysql: %w", err)
			return
		}
		sharedDB = db
	})
	if sharedErr != nil {
		t.Fatalf("mysql fixture: %v", sharedErr)
	}

	sharedMu.Lock()
	defer sharedMu.Unlock()
	if err := truncateAll(sharedDB); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return sharedDB
}

// IsMySQL reports whether the suite is currently exercising real MySQL.
func IsMySQL() bool {
	return strings.TrimSpace(os.Getenv(TestDSNEnv)) != ""
}

func truncateAll(db *DB) error {
	if _, err := db.Exec(`SET FOREIGN_KEY_CHECKS = 0`); err != nil {
		return err
	}
	for _, table := range truncationOrder {
		if _, err := db.Exec("TRUNCATE TABLE `" + table + "`"); err != nil {
			return fmt.Errorf("truncate %s: %w", table, err)
		}
	}
	if _, err := db.Exec(`SET FOREIGN_KEY_CHECKS = 1`); err != nil {
		return err
	}
	return nil
}

func swapSchema(dsn, schema string) string {
	slash := strings.LastIndex(dsn, "/")
	if slash < 0 {
		return dsn + "/" + schema
	}
	tail := ""
	if question := strings.Index(dsn[slash:], "?"); question >= 0 {
		tail = dsn[slash+question:]
	}
	return dsn[:slash+1] + schema + tail
}

func hashName(name string) uint32 {
	var hash uint32 = 2166136261
	for _, symbol := range name {
		hash ^= uint32(symbol)
		hash *= 16777619
	}
	return hash
}

// packageTag derives a stable schema suffix from the importing package so that
// parallel `go test ./...` runs never share one MySQL schema.
func packageTag() string {
	for depth := 2; depth < 12; depth++ {
		caller, file, _, ok := runtime.Caller(depth)
		if !ok {
			break
		}
		_ = caller
		if strings.Contains(file, "/internal/") && !strings.Contains(file, "/internal/store/") {
			segments := strings.Split(path.Dir(file), "/")
			return segments[len(segments)-1]
		}
	}
	return "store"
}
