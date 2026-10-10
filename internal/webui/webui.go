package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The built SPA is embedded so the server ships as a single binary on Windows,
// macOS and inside the Docker image. A placeholder keeps `go build` working
// before the first `npm run build`.
//
//go:embed all:dist
var assets embed.FS

func Files() (fs.FS, error) {
	return fs.Sub(assets, "dist")
}

// Handler serves the SPA with history-mode fallback: unknown paths return
// index.html so deep links like /rooms/abc work on a fresh load.
func Handler() (http.Handler, error) {
	root, err := Files()
	if err != nil {
		return nil, err
	}
	files := http.FileServer(http.FS(root))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if clean == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if _, err := fs.Stat(root, clean); err != nil {
			// Hashed assets must 404 rather than silently return the shell,
			// otherwise a stale cache turns into a confusing blank page.
			if strings.HasPrefix(clean, "assets/") {
				http.NotFound(w, r)
				return
			}
			index, err := fs.ReadFile(root, "index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(index)
			return
		}
		if strings.HasPrefix(clean, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	}), nil
}

// Available reports whether a real build was embedded.
func Available() bool {
	if _, err := fs.Stat(assets, "dist/index.html"); err != nil {
		return false
	}
	return true
}
