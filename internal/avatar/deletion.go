package avatar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
)

const fallbackURL = "/avatars/default.png"

func (h *Handler) loadDeleted() error {
	data, err := os.ReadFile(filepath.Join(h.directory, ".deleted.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &h.deleted); err != nil {
		return err
	}
	if h.deleted == nil {
		h.deleted = map[string]string{}
	}
	return nil
}
func (h *Handler) copyDeleted() map[string]string {
	next := map[string]string{}
	for id, u := range h.deleted {
		next[id] = u
	}
	return next
}
func (h *Handler) writeDeleted(state map[string]string) error {
	if err := os.MkdirAll(h.directory, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(h.directory, ".deleted-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(h.directory, ".deleted.json"))
}
func (h *Handler) filterDeleted(entries []Entry) []Entry {
	out := []Entry{}
	for _, e := range entries {
		if _, ok := h.deleted[e.ID]; !ok {
			out = append(out, e)
		}
	}
	return out
}
func (h *Handler) ResolveURL(value string) string {
	if value == "" {
		return fallbackURL
	}
	u, err := url.Parse(value)
	if err != nil || u.IsAbs() || u.Host != "" {
		return value
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, deleted := range h.deleted {
		if path.Clean(u.Path) == deleted {
			return fallbackURL
		}
	}
	return value
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.loadErr != nil {
		httpx.Fail(w, 500, "avatar_delete_failed", "头像删除失败")
		return
	}
	original, already := h.deleted[id]
	if !already {
		entries, err := h.catalogLocked()
		if err != nil {
			httpx.Fail(w, 500, "avatar_delete_failed", "头像删除失败")
			return
		}
		for _, entry := range entries {
			if entry.ID == id {
				original = entry.URL
				break
			}
		}
		if original == "" {
			httpx.Fail(w, 404, "avatar_not_found", "头像不存在")
			return
		}
		next := h.copyDeleted()
		next[id] = original
		if err := h.writeDeleted(next); err != nil {
			httpx.Fail(w, 500, "avatar_delete_failed", "头像删除失败")
			return
		}
		h.deleted = next
	}
	if err := h.clearReferences(r.Context(), original); err != nil {
		httpx.Fail(w, 500, "avatar_delete_failed", "头像已停用，用户资料更新失败，请重试删除")
		return
	}
	if strings.HasPrefix(id, "uploaded-") {
		filename := strings.TrimPrefix(id, "uploaded-") + ".png"
		if filenamePattern.MatchString(filename) {
			if err := os.Remove(filepath.Join(h.directory, filename)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				httpx.Fail(w, 500, "avatar_delete_failed", "头像已停用，文件清理失败，请重试删除")
				return
			}
		}
	}
	httpx.JSON(w, 200, map[string]bool{"success": true})
}
func (h *Handler) clearReferences(ctx context.Context, avatarURL string) error {
	if h.db == nil {
		return nil
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"users", "guest_sessions", "room_players"} {
		if _, err = tx.ExecContext(ctx, "UPDATE "+table+" SET avatar_url=? WHERE avatar_url=?", fallbackURL, avatarURL); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (h *Handler) builtinImage(w http.ResponseWriter, r *http.Request) {
	requested := "/avatars/" + r.PathValue("file")
	if h.ResolveURL(requested) != requested {
		h.placeholder(w, r)
		return
	}
	if h.builtins == nil {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(h.builtins, "avatars/catalog.json")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var entries []Entry
	if json.Unmarshal(data, &entries) != nil {
		http.NotFound(w, r)
		return
	}
	for _, entry := range entries {
		if entry.URL == requested {
			data, err = fs.ReadFile(h.builtins, strings.TrimPrefix(entry.URL, "/"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeContent(w, r, r.PathValue("file"), time.Time{}, bytes.NewReader(data))
			return
		}
	}
	http.NotFound(w, r)
}

var placeholderPNG = func() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, imageSize, imageSize))
	for y := 0; y < imageSize; y++ {
		for x := 0; x < imageSize; x++ {
			c := color.NRGBA{R: 226, G: 232, B: 240, A: 255}
			dx, dy := x-96, y-67
			if dx*dx+dy*dy <= 30*30 {
				c = color.NRGBA{R: 100, G: 116, B: 139, A: 255}
			}
			dx, dy = x-96, y-166
			if dy <= 20 && dx*dx*44*44+dy*dy*60*60 <= 60*60*44*44 {
				c = color.NRGBA{R: 100, G: 116, B: 139, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		panic(err)
	}
	return out.Bytes()
}()

func (h *Handler) placeholder(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", `"avatar-default-v1"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "default.png", time.Time{}, bytes.NewReader(placeholderPNG))
}
