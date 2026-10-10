package game

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"strings"
	"time"
)

var (
	ErrGameNotFound    = errors.New("game not found")
	ErrVersionNotFound = errors.New("game version not found")
	ErrVersionExists   = errors.New("game version already uploaded")
	ErrGameIDConflict  = errors.New("game id belongs to another owner")
	ErrNotPublishable  = errors.New("game has no current version to publish")
)

type Status string

const (
	StatusDraft       Status = "draft"
	StatusPublished   Status = "published"
	StatusUnpublished Status = "unpublished"
	StatusMaintenance Status = "maintenance"
	StatusDeprecated  Status = "deprecated"
)

type Game struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	NameEn         string     `json:"nameEn"`
	Description    string     `json:"description"`
	DescriptionEn  string     `json:"descriptionEn"`
	Category       string     `json:"category"`
	Status         Status     `json:"status"`
	OwnerID        *uint64    `json:"ownerId"`
	IconPath       string     `json:"iconPath"`
	CurrentVersion string     `json:"currentVersion"`
	MinPlayers     int        `json:"minPlayers"`
	MaxPlayers     int        `json:"maxPlayers"`
	PlayCount      int        `json:"playCount"`
	Tags           []string   `json:"tags"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	PublishedAt    *time.Time `json:"publishedAt"`
}

type Version struct {
	ID          uint64    `json:"id"`
	GameID      string    `json:"gameId"`
	Version     string    `json:"version"`
	PackagePath string    `json:"packagePath"`
	Entry       string    `json:"entry"`
	Manifest    Manifest  `json:"manifest"`
	Changelog   string    `json:"changelog"`
	Status      string    `json:"status"`
	FileSize    int64     `json:"fileSize"`
	FileHash    string    `json:"fileHash"`
	UploadedBy  *uint64   `json:"uploadedBy"`
	CreatedAt   time.Time `json:"createdAt"`
}

type Repository struct {
	db       *sql.DB
	runtimes RuntimeManager
}
type RuntimeManager interface {
	gameprotocol.Provider
	Prepare(context.Context, string, string, string, *gameprotocol.Runtime) error
	Register(context.Context, gameprotocol.Binding) error
}

func (r *Repository) SetRuntimes(manager RuntimeManager) { r.runtimes = manager }

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

const gameColumns = `id, name, name_en, COALESCE(description, ''), COALESCE(description_en, ''),
	category, status, owner_id, icon_path, COALESCE(current_version, ''),
	min_players, max_players, play_count, tags, created_at, updated_at, published_at`

func scanGames(rows *sql.Rows) ([]Game, error) {
	defer rows.Close()
	games := make([]Game, 0, 16)
	for rows.Next() {
		var item Game
		var status string
		var ownerID sql.NullInt64
		var tags sql.NullString
		var publishedAt sql.NullTime
		err := rows.Scan(&item.ID, &item.Name, &item.NameEn, &item.Description, &item.DescriptionEn,
			&item.Category, &status, &ownerID, &item.IconPath, &item.CurrentVersion,
			&item.MinPlayers, &item.MaxPlayers, &item.PlayCount, &tags,
			&item.CreatedAt, &item.UpdatedAt, &publishedAt)
		if err != nil {
			return nil, err
		}
		item.Status = Status(status)
		if ownerID.Valid {
			value := uint64(ownerID.Int64)
			item.OwnerID = &value
		}
		if publishedAt.Valid {
			value := publishedAt.Time
			item.PublishedAt = &value
		}
		item.Tags = []string{}
		if tags.Valid && tags.String != "" {
			_ = json.Unmarshal([]byte(tags.String), &item.Tags)
		}
		games = append(games, item)
	}
	return games, rows.Err()
}

// SaveVersion records an uploaded package. Uploads never go live on their own:
// the version lands as "previous" and a super admin publishes it explicitly.
func (r *Repository) SaveVersion(ctx context.Context, extraction Extraction, packagePath string, uploaderID uint64) (Game, Version, error) {
	manifest := extraction.Manifest

	existing, err := r.FindGame(ctx, manifest.GameID)
	switch {
	case errors.Is(err, ErrGameNotFound):
		if err := r.insertGame(ctx, manifest, uploaderID); err != nil {
			return Game{}, Version{}, err
		}
	case err != nil:
		return Game{}, Version{}, err
	default:
		if existing.OwnerID != nil && *existing.OwnerID != uploaderID {
			if err := r.assertCanTakeOver(ctx, uploaderID); err != nil {
				return Game{}, Version{}, err
			}
		}
		if err := r.refreshGameMeta(ctx, manifest); err != nil {
			return Game{}, Version{}, err
		}
	}

	var duplicate int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM game_versions WHERE game_id = ? AND version = ?`,
		manifest.GameID, manifest.Version).Scan(&duplicate); err != nil {
		return Game{}, Version{}, err
	}
	if duplicate > 0 {
		return Game{}, Version{}, fmt.Errorf("%w: %s@%s", ErrVersionExists, manifest.GameID, manifest.Version)
	}

	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return Game{}, Version{}, err
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO game_versions (game_id, version, package_path, entry, manifest, changelog,
			status, file_size, file_hash, uploaded_by)
		 VALUES (?, ?, ?, ?, ?, ?, 'previous', ?, ?, ?)`,
		manifest.GameID, manifest.Version, packagePath, manifest.Entry, string(manifestJSON),
		nullable(manifest.Changelog), extraction.TotalSize, extraction.Hash, uploaderID)
	if err != nil {
		return Game{}, Version{}, err
	}
	versionID, err := result.LastInsertId()
	if err != nil {
		return Game{}, Version{}, err
	}

	game, err := r.FindGame(ctx, manifest.GameID)
	if err != nil {
		return Game{}, Version{}, err
	}
	version, err := r.FindVersionByID(ctx, uint64(versionID))
	if err != nil {
		return Game{}, Version{}, err
	}
	return game, version, nil
}

func (r *Repository) insertGame(ctx context.Context, manifest Manifest, ownerID uint64) error {
	tags, err := json.Marshal(manifest.Tags)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO games (id, name, name_en, description, description_en, category, status,
			owner_id, icon_path, min_players, max_players, tags)
		 VALUES (?, ?, ?, ?, ?, ?, 'draft', ?, ?, ?, ?, ?)`,
		manifest.GameID, manifest.Name, manifest.NameEn, nullable(manifest.Description),
		nullable(manifest.DescriptionEn), manifest.Category, ownerID, manifest.Icon,
		manifest.MinPlayers(), manifest.MaxPlayers(), string(tags))
	return err
}

func (r *Repository) refreshGameMeta(ctx context.Context, manifest Manifest) error {
	tags, err := json.Marshal(manifest.Tags)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE games SET name = ?, name_en = ?, description = ?, description_en = ?,
			category = ?, icon_path = ?, min_players = ?, max_players = ?, tags = ? WHERE id = ?`,
		manifest.Name, manifest.NameEn, nullable(manifest.Description), nullable(manifest.DescriptionEn),
		manifest.Category, manifest.Icon, manifest.MinPlayers(), manifest.MaxPlayers(),
		string(tags), manifest.GameID)
	return err
}

func (r *Repository) assertCanTakeOver(ctx context.Context, uploaderID uint64) error {
	var role string
	if err := r.db.QueryRowContext(ctx, `SELECT role FROM users WHERE id = ?`, uploaderID).Scan(&role); err != nil {
		return err
	}
	if role != "super_admin" && role != "admin" {
		return ErrGameIDConflict
	}
	return nil
}

// Publish flips one version to current and takes the game live. Rolling back is
// the same call with an older version number.
func (r *Repository) Publish(ctx context.Context, gameID, version string) (Game, error) {
	target, err := r.FindVersion(ctx, gameID, version)
	if err != nil {
		return Game{}, err
	}
	if target.Manifest.Runtime != nil || (r.runtimes != nil && r.runtimes.Configured(ctx, gameID, version)) {
		if r.runtimes == nil {
			return Game{}, errors.New("游戏运行管理器未配置")
		}
		if err := r.runtimes.Prepare(ctx, gameID, version, target.PackagePath, target.Manifest.Runtime); err != nil {
			return Game{}, err
		}
	}

	transaction, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Game{}, err
	}
	defer transaction.Rollback()

	if _, err := transaction.ExecContext(ctx,
		`UPDATE game_versions SET status = 'previous' WHERE game_id = ? AND status = 'current'`, gameID); err != nil {
		return Game{}, err
	}
	if _, err := transaction.ExecContext(ctx,
		`UPDATE game_versions SET status = 'current' WHERE id = ?`, target.ID); err != nil {
		return Game{}, err
	}
	if _, err := transaction.ExecContext(ctx,
		`UPDATE games SET current_version = ?, status = 'published',
			published_at = COALESCE(published_at, ?) WHERE id = ?`,
		version, time.Now().UTC(), gameID); err != nil {
		return Game{}, err
	}
	if err := transaction.Commit(); err != nil {
		return Game{}, err
	}
	return r.FindGame(ctx, gameID)
}

// SetStatus handles unpublish / maintenance / deprecate transitions.
func (r *Repository) SetStatus(ctx context.Context, gameID string, status Status) (Game, error) {
	switch status {
	case StatusPublished, StatusUnpublished, StatusMaintenance, StatusDeprecated, StatusDraft:
	default:
		return Game{}, fmt.Errorf("unsupported status %q", status)
	}
	game, err := r.FindGame(ctx, gameID)
	if err != nil {
		return Game{}, err
	}
	if status == StatusPublished && game.CurrentVersion == "" {
		return Game{}, ErrNotPublishable
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE games SET status = ? WHERE id = ?`, string(status), gameID); err != nil {
		return Game{}, err
	}
	return r.FindGame(ctx, gameID)
}

func (r *Repository) ArchiveVersion(ctx context.Context, gameID, version string) error {
	target, err := r.FindVersion(ctx, gameID, version)
	if err != nil {
		return err
	}
	if target.Status == "current" {
		return errors.New("cannot archive the live version; publish another one first")
	}
	_, err = r.db.ExecContext(ctx, `UPDATE game_versions SET status = 'archived' WHERE id = ?`, target.ID)
	return err
}

func (r *Repository) DeleteGame(ctx context.Context, gameID string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM games WHERE id = ?`, gameID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrGameNotFound
	}
	return nil
}

func (r *Repository) FindGame(ctx context.Context, gameID string) (Game, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+gameColumns+` FROM games WHERE id = ?`, gameID)
	if err != nil {
		return Game{}, err
	}
	games, err := scanGames(rows)
	if err != nil {
		return Game{}, err
	}
	if len(games) == 0 {
		return Game{}, ErrGameNotFound
	}
	return games[0], nil
}

// List powers the lobby grid. Callers that are not admins only ever see
// published games.
func (r *Repository) List(ctx context.Context, status Status, category, search string, page, pageSize int) (int, []Game, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	clauses := make([]string, 0, 3)
	args := make([]any, 0, 4)
	if status != "" && status != "all" {
		clauses = append(clauses, `status = ?`)
		args = append(args, string(status))
	}
	if category != "" && category != "all" {
		clauses = append(clauses, `category = ?`)
		args = append(args, category)
	}
	if trimmed := strings.TrimSpace(search); trimmed != "" {
		clauses = append(clauses, `(name LIKE ? OR name_en LIKE ?)`)
		pattern := "%" + trimmed + "%"
		args = append(args, pattern, pattern)
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}

	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM games`+where, args...).Scan(&total); err != nil {
		return 0, nil, err
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+gameColumns+` FROM games`+where+` ORDER BY play_count DESC, created_at DESC LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		return 0, nil, err
	}
	games, err := scanGames(rows)
	if err != nil {
		return 0, nil, err
	}
	return total, games, nil
}

func (r *Repository) FindVersion(ctx context.Context, gameID, version string) (Version, error) {
	return r.scanVersion(ctx,
		`SELECT id, game_id, version, package_path, entry, manifest, COALESCE(changelog, ''),
			status, file_size, file_hash, uploaded_by, created_at
		 FROM game_versions WHERE game_id = ? AND version = ?`, gameID, version)
}

func (r *Repository) FindVersionByID(ctx context.Context, id uint64) (Version, error) {
	return r.scanVersion(ctx,
		`SELECT id, game_id, version, package_path, entry, manifest, COALESCE(changelog, ''),
			status, file_size, file_hash, uploaded_by, created_at
		 FROM game_versions WHERE id = ?`, id)
}

// CurrentVersion resolves what a room should actually launch.
func (r *Repository) CurrentVersion(ctx context.Context, gameID string) (Version, error) {
	return r.scanVersion(ctx,
		`SELECT id, game_id, version, package_path, entry, manifest, COALESCE(changelog, ''),
			status, file_size, file_hash, uploaded_by, created_at
		 FROM game_versions WHERE game_id = ? AND status = 'current'`, gameID)
}

func (r *Repository) scanVersion(ctx context.Context, query string, args ...any) (Version, error) {
	var item Version
	var manifestRaw string
	var uploadedBy sql.NullInt64
	err := r.db.QueryRowContext(ctx, query, args...).Scan(&item.ID, &item.GameID, &item.Version,
		&item.PackagePath, &item.Entry, &manifestRaw, &item.Changelog, &item.Status,
		&item.FileSize, &item.FileHash, &uploadedBy, &item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, ErrVersionNotFound
	}
	if err != nil {
		return Version{}, err
	}
	if uploadedBy.Valid {
		value := uint64(uploadedBy.Int64)
		item.UploadedBy = &value
	}
	if err := json.Unmarshal([]byte(manifestRaw), &item.Manifest); err != nil {
		return Version{}, fmt.Errorf("stored manifest for %s@%s is corrupt: %w", item.GameID, item.Version, err)
	}
	return item, nil
}

func (r *Repository) ListVersions(ctx context.Context, gameID string) ([]Version, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, game_id, version, package_path, entry, manifest, COALESCE(changelog, ''),
			status, file_size, file_hash, uploaded_by, created_at
		 FROM game_versions WHERE game_id = ? ORDER BY created_at DESC, id DESC`, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	versions := make([]Version, 0, 8)
	for rows.Next() {
		var item Version
		var manifestRaw string
		var uploadedBy sql.NullInt64
		if err := rows.Scan(&item.ID, &item.GameID, &item.Version, &item.PackagePath, &item.Entry,
			&manifestRaw, &item.Changelog, &item.Status, &item.FileSize, &item.FileHash,
			&uploadedBy, &item.CreatedAt); err != nil {
			return nil, err
		}
		if uploadedBy.Valid {
			value := uint64(uploadedBy.Int64)
			item.UploadedBy = &value
		}
		_ = json.Unmarshal([]byte(manifestRaw), &item.Manifest)
		versions = append(versions, item)
	}
	return versions, rows.Err()
}

func (r *Repository) IncrementPlayCount(ctx context.Context, gameID string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE games SET play_count = play_count + 1 WHERE id = ?`, gameID)
	return err
}

func nullable(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
