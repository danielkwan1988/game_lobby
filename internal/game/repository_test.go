package game

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

func newRepo(t *testing.T) (*Repository, *store.DB) {
	t.Helper()
	db := store.NewTestDB(t)
	for _, row := range []struct {
		id   int
		name string
		role string
	}{{1, "dev", "user"}, {2, "boss", "super_admin"}, {3, "dev2", "user"}} {
		if _, err := db.Exec(`INSERT INTO users (id, username, nickname, role, is_developer) VALUES (?, ?, ?, ?, 1)`,
			row.id, row.name, row.name, row.role); err != nil {
			t.Fatalf("seed %s: %v", row.name, err)
		}
	}
	return NewRepository(db.DB), db
}

func uploadVersion(t *testing.T, repo *Repository, gameID, version string, uploader uint64) (Game, Version) {
	t.Helper()
	manifest := Manifest{
		GameID:   gameID,
		Name:     "演示游戏",
		NameEn:   "Demo",
		Version:  version,
		Entry:    "index.html",
		Icon:     "icon.png",
		Category: "board",
		Tags:     []string{"策略"},
		Modes: []Mode{
			{ID: "standard", Name: "标准", MinPlayers: 2, MaxPlayers: 2},
			{ID: "party", Name: "聚会", MinPlayers: 2, MaxPlayers: 4},
		},
	}
	extraction := Extraction{
		Manifest:  manifest,
		Dir:       filepath.Join(t.TempDir(), version),
		FileCount: 4,
		TotalSize: 2048,
		Hash:      "hash-" + version,
	}
	game, saved, err := repo.SaveVersion(context.Background(), extraction,
		"games/"+gameID+"/"+version, uploader)
	if err != nil {
		t.Fatalf("save %s@%s: %v", gameID, version, err)
	}
	return game, saved
}

func TestUploadLandsAsDraftNotLive(t *testing.T) {
	repo, _ := newRepo(t)
	game, version := uploadVersion(t, repo, "demo-game", "1.0.0", 1)

	if game.Status != StatusDraft {
		t.Fatalf("game status = %q, want draft (uploads must not self-publish)", game.Status)
	}
	if game.CurrentVersion != "" {
		t.Fatalf("current version = %q, want empty", game.CurrentVersion)
	}
	if version.Status != "previous" {
		t.Fatalf("version status = %q, want previous", version.Status)
	}
	if game.MinPlayers != 2 || game.MaxPlayers != 4 {
		t.Fatalf("player span = %d-%d, want 2-4 from the manifest modes", game.MinPlayers, game.MaxPlayers)
	}
	if len(game.Tags) != 1 || game.Tags[0] != "策略" {
		t.Fatalf("tags = %#v", game.Tags)
	}
}

func TestPublishTakesVersionLive(t *testing.T) {
	repo, _ := newRepo(t)
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)

	published, err := repo.Publish(context.Background(), "demo-game", "1.0.0")
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.Status != StatusPublished || published.CurrentVersion != "1.0.0" {
		t.Fatalf("game = %#v", published)
	}
	if published.PublishedAt == nil {
		t.Fatal("publishedAt must be stamped")
	}

	current, err := repo.CurrentVersion(context.Background(), "demo-game")
	if err != nil {
		t.Fatalf("current version: %v", err)
	}
	if current.Version != "1.0.0" || current.Status != "current" {
		t.Fatalf("current = %#v", current)
	}
	if current.Manifest.GameID != "demo-game" || len(current.Manifest.Modes) != 2 {
		t.Fatalf("stored manifest lost fidelity: %#v", current.Manifest)
	}
}

func TestPublishNewVersionDemotesThePrevious(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)
	if _, err := repo.Publish(ctx, "demo-game", "1.0.0"); err != nil {
		t.Fatalf("publish first: %v", err)
	}
	uploadVersion(t, repo, "demo-game", "1.1.0", 1)
	if _, err := repo.Publish(ctx, "demo-game", "1.1.0"); err != nil {
		t.Fatalf("publish second: %v", err)
	}

	first, _ := repo.FindVersion(ctx, "demo-game", "1.0.0")
	second, _ := repo.FindVersion(ctx, "demo-game", "1.1.0")
	if first.Status != "previous" {
		t.Fatalf("old version status = %q, want previous", first.Status)
	}
	if second.Status != "current" {
		t.Fatalf("new version status = %q, want current", second.Status)
	}

	var liveCount int
	rows, err := repo.ListVersions(ctx, "demo-game")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, item := range rows {
		if item.Status == "current" {
			liveCount++
		}
	}
	if liveCount != 1 {
		t.Fatalf("exactly one current version expected, got %d", liveCount)
	}
}

func TestRollbackToOlderVersion(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)
	uploadVersion(t, repo, "other-game", "0.0.1", 1)
	uploadVersion(t, repo, "demo-game", "2.0.0", 1)

	if _, err := repo.Publish(ctx, "demo-game", "2.0.0"); err != nil {
		t.Fatalf("publish 2.0.0: %v", err)
	}
	rolled, err := repo.Publish(ctx, "demo-game", "1.0.0")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.CurrentVersion != "1.0.0" {
		t.Fatalf("current version = %q, want 1.0.0 after rollback", rolled.CurrentVersion)
	}
	broken, _ := repo.FindVersion(ctx, "demo-game", "2.0.0")
	if broken.Status != "previous" {
		t.Fatalf("2.0.0 status = %q, want previous", broken.Status)
	}
}

func TestDuplicateVersionUploadIsRejected(t *testing.T) {
	repo, _ := newRepo(t)
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)

	extraction := Extraction{
		Manifest: Manifest{
			GameID: "demo-game", Name: "演示游戏", Version: "1.0.0", Entry: "index.html",
			Modes: []Mode{{ID: "standard", Name: "标准", MinPlayers: 2, MaxPlayers: 2}},
		},
		TotalSize: 1024,
		Hash:      "hash-dup",
	}
	_, _, err := repo.SaveVersion(context.Background(), extraction, "games/demo-game/1.0.0", 1)
	if !errors.Is(err, ErrVersionExists) {
		t.Fatalf("err = %v, want ErrVersionExists", err)
	}
}

func TestForeignDeveloperCannotHijackGameID(t *testing.T) {
	repo, _ := newRepo(t)
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)

	extraction := Extraction{
		Manifest: Manifest{
			GameID: "demo-game", Name: "劫持", Version: "9.9.9", Entry: "index.html",
			Modes: []Mode{{ID: "standard", Name: "标准", MinPlayers: 2, MaxPlayers: 2}},
		},
		TotalSize: 1024,
		Hash:      "hash-hijack",
	}
	if _, _, err := repo.SaveVersion(context.Background(), extraction, "games/demo-game/9.9.9", 3); !errors.Is(err, ErrGameIDConflict) {
		t.Fatalf("err = %v, want ErrGameIDConflict", err)
	}

	// A super admin may still take over, e.g. when transferring ownership.
	if _, _, err := repo.SaveVersion(context.Background(), extraction, "games/demo-game/9.9.9", 2); err != nil {
		t.Fatalf("super admin takeover must be allowed: %v", err)
	}
}

func TestStatusTransitions(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)

	if _, err := repo.SetStatus(ctx, "demo-game", StatusPublished); !errors.Is(err, ErrNotPublishable) {
		t.Fatalf("err = %v, want ErrNotPublishable before any version is current", err)
	}
	if _, err := repo.Publish(ctx, "demo-game", "1.0.0"); err != nil {
		t.Fatalf("publish: %v", err)
	}
	for _, status := range []Status{StatusMaintenance, StatusUnpublished, StatusPublished, StatusDeprecated} {
		game, err := repo.SetStatus(ctx, "demo-game", status)
		if err != nil {
			t.Fatalf("set %s: %v", status, err)
		}
		if game.Status != status {
			t.Fatalf("status = %q, want %q", game.Status, status)
		}
	}
	if _, err := repo.SetStatus(ctx, "demo-game", Status("bogus")); err == nil {
		t.Fatal("invalid status accepted")
	}
}

func TestArchiveVersionProtectsLiveOne(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)
	uploadVersion(t, repo, "demo-game", "1.1.0", 1)
	if _, err := repo.Publish(ctx, "demo-game", "1.1.0"); err != nil {
		t.Fatalf("publish: %v", err)
	}

	if err := repo.ArchiveVersion(ctx, "demo-game", "1.1.0"); err == nil {
		t.Fatal("archiving the live version must be refused")
	}
	if err := repo.ArchiveVersion(ctx, "demo-game", "1.0.0"); err != nil {
		t.Fatalf("archive old version: %v", err)
	}
	archived, _ := repo.FindVersion(ctx, "demo-game", "1.0.0")
	if archived.Status != "archived" {
		t.Fatalf("status = %q, want archived", archived.Status)
	}
}

func TestListFiltersByStatusCategoryAndSearch(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	uploadVersion(t, repo, "chess-game", "1.0.0", 1)
	uploadVersion(t, repo, "mirror-game", "1.0.0", 1)
	if _, err := repo.Publish(ctx, "chess-game", "1.0.0"); err != nil {
		t.Fatalf("publish: %v", err)
	}

	total, published, err := repo.List(ctx, StatusPublished, "", "", 1, 20)
	if err != nil {
		t.Fatalf("list published: %v", err)
	}
	if total != 1 || len(published) != 1 || published[0].ID != "chess-game" {
		t.Fatalf("published list = %d/%#v", total, published)
	}

	total, all, err := repo.List(ctx, "all", "", "", 1, 20)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if total != 2 || len(all) != 2 {
		t.Fatalf("all list = %d/%d", total, len(all))
	}

	total, found, err := repo.List(ctx, "all", "board", "Demo", 1, 20)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if total != 2 || len(found) != 2 {
		t.Fatalf("search by english name = %d/%d", total, len(found))
	}

	total, none, err := repo.List(ctx, "all", "card", "", 1, 20)
	if err != nil {
		t.Fatalf("category filter: %v", err)
	}
	if total != 0 || len(none) != 0 {
		t.Fatalf("category filter leaked rows: %d/%d", total, len(none))
	}
}

func TestMissingGameAndVersionErrors(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	if _, err := repo.FindGame(ctx, "nope"); !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("err = %v, want ErrGameNotFound", err)
	}
	if _, err := repo.FindVersion(ctx, "nope", "1.0.0"); !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("err = %v, want ErrVersionNotFound", err)
	}
	if _, err := repo.Publish(ctx, "nope", "1.0.0"); !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("err = %v, want ErrVersionNotFound", err)
	}
	if err := repo.DeleteGame(ctx, "nope"); !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("err = %v, want ErrGameNotFound", err)
	}
	if _, err := repo.CurrentVersion(ctx, "nope"); !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("err = %v, want ErrVersionNotFound", err)
	}
}

func TestDeleteGameCascadesVersions(t *testing.T) {
	repo, db := newRepo(t)
	ctx := context.Background()
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)
	uploadVersion(t, repo, "demo-game", "1.1.0", 1)

	if err := repo.DeleteGame(ctx, "demo-game"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var versions int
	if err := db.QueryRow(`SELECT COUNT(*) FROM game_versions WHERE game_id = 'demo-game'`).Scan(&versions); err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if versions != 0 {
		t.Fatalf("versions left behind: %d", versions)
	}
}

func TestIncrementPlayCount(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	uploadVersion(t, repo, "demo-game", "1.0.0", 1)

	for index := 0; index < 3; index++ {
		if err := repo.IncrementPlayCount(ctx, "demo-game"); err != nil {
			t.Fatalf("increment: %v", err)
		}
	}
	game, _ := repo.FindGame(ctx, "demo-game")
	if game.PlayCount != 3 {
		t.Fatalf("play count = %d, want 3", game.PlayCount)
	}
}
