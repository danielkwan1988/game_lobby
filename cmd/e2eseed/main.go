// e2eseed inserts one published demo game so browser tests have something to
// join. It is a test helper, not part of the server.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameruntime"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

const manifest = `{
  "gameId": "e2e-game",
  "name": "演示对战",
  "nameEn": "E2E Game",
  "version": "1.0.0",
  "entry": "index.html",
  "icon": "icon.png",
  "modes": [
    {"id":"standard","name":"标准","nameEn":"Standard","minPlayers":2,"maxPlayers":2,
     "configSchema":{"boardSize":{"type":"number","label":"棋盘","default":9,"min":5,"max":19}}},
    {"id":"party","name":"聚会","minPlayers":2,"maxPlayers":4}
  ]
}`

func main() {
	dsn := flag.String("db", "", "sqlite database path")
	pkg := flag.String("package", "", "optional game package zip to upload")
	// Must match the server's storage.local_path; the default mirrors the
	// standard layout where the db and storage sit side by side under data/.
	storage := flag.String("storage", "", "server storage root (default: <db dir>/storage)")
	force := flag.Bool("force", false, "delete an existing game with the same id first, then re-seed")
	uploaderEmail := flag.String("uploader-email", "", "use an existing administrator instead of creating the test uploader")
	skipDemo := flag.Bool("skip-demo", false, "import only the supplied package; requires -uploader-email")
	flag.Parse()
	if *skipDemo && (*uploaderEmail == "" || *pkg == "") {
		log.Fatal("-skip-demo requires -uploader-email and -package")
	}
	if *dsn == "" {
		log.Fatal("missing -db")
	}
	// SQLite does not create intermediate directories; a fresh tree like
	// release\data\lobby.db would fail to open without this.
	if err := os.MkdirAll(filepath.Dir(*dsn), 0o755); err != nil {
		log.Fatal(err)
	}
	dsnValue := *dsn
	if !strings.Contains(dsnValue, "?") {
		dsnValue += "?_pragma=busy_timeout(15000)"
	}
	db, err := store.Open(config.Database{Driver: "sqlite", DSN: dsnValue, MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	// The server process owns this database and holds locks during startup;
	// retry until its transaction window clears.
	var migrated error
	for attempt := 0; attempt < 20; attempt++ {
		migrated = db.Migrate(context.Background())
		if migrated == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if migrated != nil {
		log.Fatal(migrated)
	}

	users := auth.NewRepository(db.DB, 4, 8)
	var uploader auth.User
	if *uploaderEmail != "" {
		uploader, err = users.FindByEmail(context.Background(), *uploaderEmail)
		if err == nil && uploader.Role != auth.RoleSuperAdmin && uploader.Role != auth.RoleAdmin {
			log.Fatal("uploader must be an existing administrator")
		}
	} else {
		uploader, err = users.EnsureSuperAdmin(context.Background(), "seed@e2e.local", "seed-password-1")
	}
	if err != nil {
		log.Fatal(err)
	}

	repo := game.NewRepository(db.DB)
	storageRoot := *storage
	if storageRoot == "" {
		storageRoot = filepath.Join(filepath.Dir(*dsn), "storage")
	}
	runtimes := gameruntime.New(db.DB, storageRoot, slog.Default())
	defer runtimes.Close()
	repo.SetRuntimes(runtimes)
	if !*skipDemo {
		manifestValue, err := game.ParseManifest([]byte(manifest))
		if err != nil {
			log.Fatal(err)
		}
		if _, _, err := repo.SaveVersion(context.Background(), game.Extraction{
			Manifest: manifestValue, TotalSize: 512, Hash: "e2e", FileCount: 3,
		}, "games/e2e-game/1.0.0", uploader.ID); err != nil {
			// Idempotent: re-running the seeder must skip what is already there.
			if !errors.Is(err, game.ErrVersionExists) {
				log.Fatal(err)
			}
			log.Print("e2e-game already present, skipped")
		} else if _, err := repo.Publish(context.Background(), "e2e-game", "1.0.0"); err != nil {
			log.Fatal(err)
		}
	}

	if *pkg != "" {
		// The server resolves every package under storage.local_path, so the
		// files must land there — not next to the db — or icon/entry URLs 404.
		storageRoot := *storage
		if storageRoot == "" {
			storageRoot = filepath.Join(filepath.Dir(*dsn), "storage")
		}
		limits := game.DefaultLimits(200)
		// Stage inside the storage root: same volume as the final bundle path
		// (Windows cannot rename across drives) and nothing touches C:.
		if err := os.MkdirAll(storageRoot, 0o755); err != nil {
			log.Fatal(err)
		}
		extractDir, err := os.MkdirTemp(storageRoot, ".e2e-unpack-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(extractDir)
		extraction, err := game.ExtractPackage(*pkg, extractDir, limits)
		if err != nil {
			log.Fatal(err)
		}
		if *force {
			if err := repo.DeleteGame(context.Background(), extraction.Manifest.GameID); err == nil {
				log.Printf("removed existing %s (-force)", extraction.Manifest.GameID)
			}
		}
		if _, err := repo.FindVersion(context.Background(), extraction.Manifest.GameID, extraction.Manifest.Version); err == nil {
			log.Printf("%s v%s already present; package files preserved", extraction.Manifest.GameID, extraction.Manifest.Version)
			return
		} else if !errors.Is(err, game.ErrVersionNotFound) {
			log.Fatal(err)
		}
		relative := path.Join("games", extraction.Manifest.GameID, extraction.Manifest.Version)
		finalDir := filepath.Join(storageRoot, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(finalDir), 0o755); err != nil {
			log.Fatal(err)
		}
		if err := game.MoveDir(extractDir, finalDir); err != nil {
			os.RemoveAll(finalDir)
			log.Fatal(err)
		}
		if _, _, err := repo.SaveVersion(context.Background(), extraction, relative, uploader.ID); err != nil {
			if !errors.Is(err, game.ErrVersionExists) {
				log.Fatal(err)
			}
			log.Printf("%s v%s already present, skipped", extraction.Manifest.GameID, extraction.Manifest.Version)
		} else if _, err := repo.Publish(context.Background(), extraction.Manifest.GameID, extraction.Manifest.Version); err != nil {
			log.Fatal(err)
		}
	}
}
