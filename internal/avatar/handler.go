package avatar

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
)

const maxUploadBytes = 5 << 20
const maxRequestBytes = maxUploadBytes + (64 << 10)
const imageSize = 192

var filenamePattern = regexp.MustCompile(`^[a-f0-9]{64}\.png$`)

type Entry struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type Handler struct {
	directory string
	builtins  fs.FS
	mu        sync.RWMutex
	deleted   map[string]string
	loadErr   error
	db        *sql.DB
}

func NewHandler(storageRoot string, builtins fs.FS) *Handler {
	h := &Handler{directory: filepath.Join(storageRoot, "avatars"), builtins: builtins, deleted: map[string]string{}}
	h.loadErr = h.loadDeleted()
	return h
}

func (h *Handler) StartupError() error        { return h.loadErr }
func (h *Handler) SetProfileStore(db *sql.DB) { h.db = db }

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/avatars", h.list)
	mux.HandleFunc("GET /avatars/catalog.json", h.list)
	mux.HandleFunc("GET /avatars/uploaded/{file}", h.image)
	mux.HandleFunc("GET /avatars/default.png", h.placeholder)
	mux.HandleFunc("GET /avatars/{file}", h.builtinImage)
	mux.HandleFunc("POST /api/admin/avatars", auth.RequireSuperAdmin(h.upload))
	mux.HandleFunc("DELETE /api/admin/avatars/{id}", auth.RequireSuperAdmin(h.remove))
}

func (h *Handler) catalog() ([]Entry, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.catalogLocked()
}

func (h *Handler) catalogLocked() ([]Entry, error) {
	if h.loadErr != nil {
		return nil, h.loadErr
	}
	entries := []Entry{}
	if h.builtins != nil {
		data, err := fs.ReadFile(h.builtins, "avatars/catalog.json")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err == nil {
			if err := json.Unmarshal(data, &entries); err != nil {
				return nil, err
			}
		}
	}
	files, err := os.ReadDir(h.directory)
	if errors.Is(err, fs.ErrNotExist) {
		return h.filterDeleted(entries), nil
	}
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if !filenamePattern.MatchString(file.Name()) || file.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := file.Info()
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			entries = append(entries, uploadedEntry(file.Name()))
		}
	}
	return h.filterDeleted(entries), nil
}

func uploadedEntry(filename string) Entry {
	return Entry{ID: "uploaded-" + strings.TrimSuffix(filename, ".png"), URL: "/avatars/uploaded/" + filename}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	entries, err := h.catalog()
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "avatar_list_failed", "头像列表读取失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == "/avatars/catalog.json" {
		httpx.JSON(w, http.StatusOK, entries)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"avatars": entries})
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := r.ParseMultipartForm(maxRequestBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.Fail(w, http.StatusRequestEntityTooLarge, "avatar_too_large", "头像图片不能超过 5MB")
		} else {
			httpx.Fail(w, http.StatusBadRequest, "avatar_invalid_upload", "请上传头像图片")
		}
		return
	}
	defer r.MultipartForm.RemoveAll()
	if len(r.MultipartForm.File["avatar"]) != 1 {
		httpx.Fail(w, http.StatusBadRequest, "avatar_invalid_upload", "每次请选择一张头像图片")
		return
	}
	file, _, err := r.FormFile("avatar")
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "avatar_invalid_upload", "请上传头像图片")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "avatar_invalid_upload", "图片读取失败")
		return
	}
	if len(data) > maxUploadBytes {
		httpx.Fail(w, http.StatusRequestEntityTooLarge, "avatar_too_large", "头像图片不能超过 5MB")
		return
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") {
		httpx.Fail(w, http.StatusBadRequest, "avatar_invalid_image", "请上传有效的 PNG、JPEG 或 WebP 图片")
		return
	}
	if config.Width < 1 || config.Height < 1 || config.Width > 8192 || config.Height > 8192 || int64(config.Width)*int64(config.Height) > 16_000_000 {
		httpx.Fail(w, http.StatusBadRequest, "avatar_dimensions", "图片边长不能超过 8192 像素，总像素不能超过 1600 万")
		return
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "avatar_invalid_image", "图片内容损坏或格式不支持")
		return
	}
	bounds := source.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	x, y := bounds.Min.X+(bounds.Dx()-side)/2, bounds.Min.Y+(bounds.Dy()-side)/2
	cropped := image.Rect(x, y, x+side, y+side)
	result := image.NewNRGBA(image.Rect(0, 0, imageSize, imageSize))
	draw.CatmullRom.Scale(result, result.Bounds(), source, cropped, draw.Src, nil)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, result); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "avatar_save_failed", "头像保存失败")
		return
	}
	checksum := sha256.Sum256(encoded.Bytes())
	filename := hex.EncodeToString(checksum[:]) + ".png"
	if err := h.save(filename, encoded.Bytes()); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "avatar_save_failed", "头像保存失败")
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"avatar": uploadedEntry(filename)})
}

func (h *Handler) save(filename string, data []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.loadErr != nil {
		return h.loadErr
	}
	if err := h.saveImageLocked(filename, data); err != nil {
		return err
	}
	id := uploadedEntry(filename).ID
	if _, deleted := h.deleted[id]; deleted {
		next := h.copyDeleted()
		delete(next, id)
		if err := h.writeDeleted(next); err != nil {
			return err
		}
		h.deleted = next
	}
	return nil
}

func (h *Handler) saveImageLocked(filename string, data []byte) error {
	if err := os.MkdirAll(h.directory, 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(h.directory, ".avatar-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	destination := filepath.Join(h.directory, filename)
	if info, err := os.Lstat(destination); err == nil && info.Mode().IsRegular() {
		return nil
	}
	if err := os.Rename(file.Name(), destination); err != nil {
		if info, statErr := os.Lstat(destination); statErr == nil && info.Mode().IsRegular() {
			return nil
		}
		return err
	}
	return nil
}

func (h *Handler) image(w http.ResponseWriter, r *http.Request) {
	filename := r.PathValue("file")
	if !filenamePattern.MatchString(filename) {
		http.NotFound(w, r)
		return
	}
	if h.ResolveURL("/avatars/uploaded/"+filename) != "/avatars/uploaded/"+filename {
		h.placeholder(w, r)
		return
	}
	path := filepath.Join(h.directory, filename)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", `"`+strings.TrimSuffix(filename, ".png")+`"`)
	http.ServeContent(w, r, filename, info.ModTime(), file)
}
