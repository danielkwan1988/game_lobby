package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
)

//go:embed all:migrations
var migrationFS embed.FS

type DB struct {
	*sql.DB
	Driver string
}

func Open(cfg config.Database) (*DB, error) {
	handle, err := sql.Open(cfg.Driver, cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", cfg.Driver, err)
	}
	handle.SetMaxOpenConns(cfg.MaxOpenConns)
	handle.SetMaxIdleConns(cfg.MaxIdleConns)
	handle.SetConnMaxLifetime(time.Hour)
	if cfg.Driver == "sqlite" {
		handle.SetMaxOpenConns(1)
		if _, err := handle.Exec(`PRAGMA foreign_keys = ON`); err != nil {
			handle.Close()
			return nil, fmt.Errorf("enable sqlite foreign keys: %w", err)
		}
	}
	return &DB{DB: handle, Driver: cfg.Driver}, nil
}

func (db *DB) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return db.PingContext(ctx)
}

func (db *DB) Migrate(ctx context.Context) error {
	if _, err := db.ExecContext(ctx, db.migrationTableDDL()); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	applied, err := db.appliedMigrations(ctx)
	if err != nil {
		return err
	}
	files, err := migrationFiles()
	if err != nil {
		return err
	}
	for _, name := range files {
		if applied[name] {
			continue
		}
		raw, err := migrationFS.ReadFile(path.Join("migrations", name))
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		body := string(raw)
		if db.Driver == "sqlite" {
			body = translateToSQLite(body)
		}
		for _, statement := range splitStatements(body) {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("apply %s: %w\nstatement: %s", name, err, truncate(statement, 240))
			}
		}
		if _, err := db.ExecContext(ctx, db.insertMigrationSQL(), name); err != nil {
			return fmt.Errorf("record %s: %w", name, err)
		}
	}
	return nil
}

func (db *DB) migrationTableDDL() string {
	if db.Driver == "sqlite" {
		return `CREATE TABLE IF NOT EXISTS schema_migrations (
			name TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`
	}
	return `CREATE TABLE IF NOT EXISTS schema_migrations (
		name VARCHAR(190) NOT NULL PRIMARY KEY,
		applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`
}

func (db *DB) insertMigrationSQL() string {
	if db.Driver == "sqlite" {
		return `INSERT OR IGNORE INTO schema_migrations (name) VALUES (?)`
	}
	return `INSERT IGNORE INTO schema_migrations (name) VALUES (?)`
}

func (db *DB) appliedMigrations(ctx context.Context) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	defer rows.Close()
	applied := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		applied[name] = true
	}
	return applied, rows.Err()
}

func migrationFiles() ([]string, error) {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return nil, fmt.Errorf("read migrations dir: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

func splitStatements(body string) []string {
	lines := strings.Split(body, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") || trimmed == "" {
			continue
		}
		kept = append(kept, line)
	}
	statements := make([]string, 0, 8)
	for _, chunk := range strings.Split(strings.Join(kept, "\n"), ";") {
		if trimmed := strings.TrimSpace(chunk); trimmed != "" {
			statements = append(statements, trimmed)
		}
	}
	return statements
}

var (
	engineSuffix   = regexp.MustCompile(`(?i)\s*ENGINE=InnoDB[^;]*`)
	intWidth       = regexp.MustCompile(`(?i)\b(TINYINT|INT|BIGINT)\s*\(\d+\)`)
	unsignedToken  = regexp.MustCompile(`(?i)\bUNSIGNED\b`)
	autoIncrement  = regexp.MustCompile(`(?i)BIGINT(\s+UNSIGNED)?\s+AUTO_INCREMENT\s+PRIMARY\s+KEY`)
	enumType       = regexp.MustCompile(`(?i)ENUM\s*\([^)]*\)`)
	onUpdateClause = regexp.MustCompile(`(?i)\s+ON\s+UPDATE\s+CURRENT_TIMESTAMP`)
	jsonType       = regexp.MustCompile(`(?i)\bJSON\b`)
	upsertClause   = regexp.MustCompile(`(?i)ON\s+DUPLICATE\s+KEY\s+UPDATE[\s\S]*$`)
	columnComment  = regexp.MustCompile(`(?i)\s+COMMENT\s+'(?:[^']|'')*'`)
	uniqueKeyLine  = regexp.MustCompile(`(?im)^(\s*)UNIQUE\s+KEY\s+` + "`" + `[^` + "`" + `]+` + "`" + `\s*(\([^)]*\))(,?)\s*$`)
	plainKeyLine   = regexp.MustCompile(`(?im)^\s*KEY\s+` + "`" + `[^` + "`" + `]+` + "`" + `\s*\([^)]*\),?\s*$`)
	constraintLine = regexp.MustCompile(`(?im)^(\s*)CONSTRAINT\s+` + "`" + `[^` + "`" + `]+` + "`" + `\s+(FOREIGN\s+KEY[\s\S]*?)(,?)\s*$`)
)

func translateToSQLite(body string) string {
	body = engineSuffix.ReplaceAllString(body, "")
	body = autoIncrement.ReplaceAllString(body, "INTEGER PRIMARY KEY AUTOINCREMENT")
	body = intWidth.ReplaceAllString(body, "$1")
	body = unsignedToken.ReplaceAllString(body, "")
	body = enumType.ReplaceAllString(body, "TEXT")
	body = jsonType.ReplaceAllString(body, "TEXT")
	body = onUpdateClause.ReplaceAllString(body, "")
	body = columnComment.ReplaceAllString(body, "")
	body = upsertClause.ReplaceAllString(body, "")
	body = constraintLine.ReplaceAllString(body, "${1}${2}${3}")
	body = uniqueKeyLine.ReplaceAllString(body, "${1}UNIQUE ${2}${3}")
	body = plainKeyLine.ReplaceAllString(body, "")
	body = strings.ReplaceAll(body, "INSERT INTO `system_config`", "INSERT OR IGNORE INTO `system_config`")
	body = tidyTrailingCommas(body)
	return body
}

func tidyTrailingCommas(body string) string {
	lines := strings.Split(body, "\n")
	for index := len(lines) - 1; index > 0; index-- {
		trimmed := strings.TrimSpace(lines[index])
		if !strings.HasPrefix(trimmed, ")") {
			continue
		}
		for back := index - 1; back >= 0; back-- {
			previous := strings.TrimSpace(lines[back])
			if previous == "" {
				continue
			}
			lines[back] = strings.TrimSuffix(strings.TrimRight(lines[back], " \t"), ",")
			break
		}
	}
	return strings.Join(lines, "\n")
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}
