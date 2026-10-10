package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
)

type Handler struct {
	repo    *Repository
	cfg     config.Config
	rootDir string
	logger  *slog.Logger
}

func NewHandler(repo *Repository, cfg config.Config, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		repo:    repo,
		cfg:     cfg,
		rootDir: filepath.Join(cfg.Storage.LocalPath, "games"),
		logger:  logger,
	}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/games/{gameId}/versions/{version}/runtime", auth.RequireSuperAdmin(h.runtimeInfo))
	mux.HandleFunc("PUT /api/admin/games/{gameId}/versions/{version}/runtime", auth.RequireSuperAdmin(h.configureRuntime))
	mux.HandleFunc("POST /api/admin/games/{gameId}/versions/{version}/runtime/deploy", auth.RequireSuperAdmin(h.deployRuntime))
	mux.HandleFunc("GET /api/games", h.list)
	mux.HandleFunc("GET /api/games/{gameId}", h.detail)
	mux.HandleFunc("GET /api/games/{gameId}/versions", h.versions)

	// The four contract endpoints every listed game must answer. They are served
	// from the package manifest and assets rather than a per-room process.
	mux.HandleFunc("GET /api/games/{gameId}/icon", h.icon)
	mux.HandleFunc("GET /api/games/{gameId}/name", h.name)
	mux.HandleFunc("GET /api/games/{gameId}/version", h.version)
	mux.HandleFunc("POST /api/games/{gameId}/stats-format", h.statsFormat)

	mux.HandleFunc("POST /api/admin/games/upload", auth.RequireUploader(h.upload))
	mux.HandleFunc("GET /api/admin/games", auth.RequireUploader(h.adminList))
	mux.HandleFunc("GET /api/admin/games/{gameId}/versions", auth.RequireUploader(h.versions))
	mux.HandleFunc("POST /api/admin/games/{gameId}/publish", auth.RequireSuperAdmin(h.publish))
	mux.HandleFunc("PUT /api/admin/games/{gameId}/status", auth.RequireSuperAdmin(h.setStatus))
	mux.HandleFunc("POST /api/admin/games/{gameId}/versions/{version}/archive", auth.RequireSuperAdmin(h.archive))
	mux.HandleFunc("DELETE /api/admin/games/{gameId}", auth.RequireSuperAdmin(h.deleteGame))

	// Static hosting for the published bundles; the lobby mounts them in an iframe.
	mux.HandleFunc("GET /games/{gameId}/{version}/", h.serveAsset)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	total, games, err := h.repo.List(r.Context(), StatusPublished,
		r.URL.Query().Get("category"), r.URL.Query().Get("search"),
		intQuery(r, "page", 1), intQuery(r, "pageSize", 20))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "list_failed", "游戏列表读取失败")
		return
	}
	locale := localeOf(r)
	items := make([]map[string]any, 0, len(games))
	for _, item := range games {
		items = append(items, summarise(item, locale))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"total": total, "page": intQuery(r, "page", 1), "games": items,
	})
}

func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) {
	status := Status(r.URL.Query().Get("status"))
	if status == "" {
		status = "all"
	}
	total, games, err := h.repo.List(r.Context(), status,
		r.URL.Query().Get("category"), r.URL.Query().Get("search"),
		intQuery(r, "page", 1), intQuery(r, "pageSize", 20))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "list_failed", "游戏列表读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"total": total, "games": games})
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	game, ok := h.lookup(w, r)
	if !ok {
		return
	}
	payload := summarise(game, localeOf(r))
	payload["description"] = game.Description
	payload["descriptionEn"] = game.DescriptionEn
	payload["status"] = game.Status

	if current, err := h.repo.CurrentVersion(r.Context(), game.ID); err == nil {
		payload["version"] = current.Version
		payload["modes"] = current.Manifest.Modes
		payload["entryUrl"] = h.entryURL(current)
		payload["changelog"] = current.Changelog
	} else if !errors.Is(err, ErrVersionNotFound) {
		httpx.Fail(w, http.StatusInternalServerError, "detail_failed", "游戏详情读取失败")
		return
	} else {
		payload["modes"] = []Mode{}
	}
	httpx.JSON(w, http.StatusOK, payload)
}

func (h *Handler) versions(w http.ResponseWriter, r *http.Request) {
	gameID := r.PathValue("gameId")
	versions, err := h.repo.ListVersions(r.Context(), gameID)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "versions_failed", "版本列表读取失败")
		return
	}
	game, err := h.repo.FindGame(r.Context(), gameID)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "游戏不存在")
		return
	}
	items := make([]map[string]any, 0, len(versions))
	for _, item := range versions {
		items = append(items, map[string]any{
			"version":   item.Version,
			"status":    item.Status,
			"changelog": item.Changelog,
			"fileSize":  item.FileSize,
			"fileHash":  item.FileHash,
			"createdAt": item.CreatedAt,
			"runtime":   runtimeSummary(item.Manifest.Runtime),
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"gameId":         gameID,
		"currentVersion": game.CurrentVersion,
		"versions":       items,
	})
}

// icon answers the mandatory icon endpoint straight from the package assets.
func (h *Handler) icon(w http.ResponseWriter, r *http.Request) {
	current, ok := h.currentVersion(w, r)
	if !ok {
		return
	}
	if current.Manifest.Icon == "" {
		httpx.Fail(w, http.StatusNotFound, "icon_missing", "该游戏未提供图标")
		return
	}
	location, err := h.safeAssetPath(current, current.Manifest.Icon)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "icon_missing", "图标文件不存在")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, location)
}

// name answers the mandatory multilingual name endpoint.
func (h *Handler) name(w http.ResponseWriter, r *http.Request) {
	game, ok := h.lookup(w, r)
	if !ok {
		return
	}
	nameEn := game.NameEn
	if nameEn == "" {
		nameEn = game.Name
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"zh": game.Name, "en": nameEn})
}

// version answers the mandatory version endpoint.
func (h *Handler) version(w http.ResponseWriter, r *http.Request) {
	current, ok := h.currentVersion(w, r)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"version":   current.Version,
		"changelog": current.Changelog,
		"updatedAt": current.CreatedAt,
	})
}

type statsFormatRequest struct {
	ResultJSON map[string]any `json:"resultJson"`
	Locale     string         `json:"locale"`
}

// statsFormat renders a record as readable text. The lobby owns a generic
// renderer; a game may ship stats-format.js for a richer client-side view,
// exposed through formatterUrl.
func (h *Handler) statsFormat(w http.ResponseWriter, r *http.Request) {
	current, ok := h.currentVersion(w, r)
	if !ok {
		return
	}
	var body statsFormatRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	locale := body.Locale
	if locale == "" {
		locale = localeOf(r)
	}
	rendered := RenderResult(current.Manifest, body.ResultJSON, locale)
	if current.Manifest.StatsFormat != "" {
		rendered["formatterUrl"] = h.assetURL(current, current.Manifest.StatsFormat)
	}
	httpx.JSON(w, http.StatusOK, rendered)
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	maxBytes := int64(h.cfg.Game.PackageMaxSizeMB) << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		// A stalled body (reverse proxy or tunnel cutting a large upload) only
		// surfaces when the read deadline fires, so say exactly that instead of
		// a generic parse error.
		stalled := errors.Is(err, os.ErrDeadlineExceeded) ||
			strings.Contains(err.Error(), "i/o timeout") ||
			strings.Contains(err.Error(), "aborting request body")
		h.logger.Warn("upload rejected",
			slog.String("error", err.Error()),
			slog.String("remote", r.RemoteAddr),
			slog.Bool("stalled", stalled))
		if stalled {
			httpx.Fail(w, http.StatusGatewayTimeout, "upload_stalled",
				"上传数据传输中断：请求体未在时限内送达，多为反向代理或花生壳隧道截断大文件。请在本机 http://127.0.0.1:8080 上传，或用命令行种子工具入库")
			return
		}
		httpx.Fail(w, http.StatusBadRequest, "invalid_upload", "上传内容无法解析，请确认使用 multipart/form-data 且未超过大小限制")
		return
	}
	file, header, err := r.FormFile("package")
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "package_missing", "缺少 package 字段（游戏包 zip）")
		return
	}
	defer file.Close()
	if !strings.EqualFold(path.Ext(header.Filename), ".zip") {
		httpx.Fail(w, http.StatusBadRequest, "not_zip", "游戏包需为 zip 文件")
		return
	}

	// Stage inside the storage root: same volume as the final bundle path, so
	// the move never crosses drives (Windows rename limitation) and nothing
	// touches the system TEMP drive.
	if err := os.MkdirAll(h.cfg.Storage.LocalPath, 0o755); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "staging_failed", "临时目录创建失败")
		return
	}
	staging, err := os.MkdirTemp(h.cfg.Storage.LocalPath, ".upload-")
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "staging_failed", "临时目录创建失败")
		return
	}
	defer os.RemoveAll(staging)

	archivePath := filepath.Join(staging, "package.zip")
	sink, err := os.Create(archivePath)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "staging_failed", "临时文件创建失败")
		return
	}
	written, copyErr := io.Copy(sink, io.LimitReader(file, maxBytes+1))
	sink.Close()
	if copyErr != nil {
		httpx.Fail(w, http.StatusInternalServerError, "upload_failed", "上传写入失败")
		return
	}
	if written > maxBytes {
		httpx.Fail(w, http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("游戏包不能超过 %d MB", h.cfg.Game.PackageMaxSizeMB))
		return
	}

	limits := DefaultLimits(h.cfg.Game.PackageMaxSizeMB)
	probeDir := filepath.Join(staging, "unpacked")
	extraction, err := ExtractPackage(archivePath, probeDir, limits)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrPackageTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		httpx.Fail(w, status, "package_rejected", err.Error())
		return
	}

	relative := path.Join("games", extraction.Manifest.GameID, extraction.Manifest.Version)
	finalDir := filepath.Join(h.cfg.Storage.LocalPath, filepath.FromSlash(relative))
	if _, err := os.Stat(finalDir); err == nil {
		httpx.Fail(w, http.StatusConflict, "version_exists",
			fmt.Sprintf("%s 的 %s 版本已存在", extraction.Manifest.GameID, extraction.Manifest.Version))
		return
	}
	if err := os.MkdirAll(filepath.Dir(finalDir), 0o755); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "store_failed", "游戏包落盘失败")
		return
	}
	// TEMP and the storage path may live on different volumes (Windows), so
	// never assume rename works.
	if err := MoveDir(probeDir, finalDir); err != nil {
		os.RemoveAll(finalDir)
		httpx.Fail(w, http.StatusInternalServerError, "store_failed", "游戏包落盘失败")
		return
	}

	game, version, err := h.repo.SaveVersion(r.Context(), extraction, relative, identity.UserID())
	if err != nil {
		os.RemoveAll(finalDir)
		switch {
		case errors.Is(err, ErrVersionExists):
			httpx.Fail(w, http.StatusConflict, "version_exists", err.Error())
		case errors.Is(err, ErrGameIDConflict):
			httpx.Fail(w, http.StatusForbidden, "game_owned", "该 gameId 属于其他开发者")
		default:
			httpx.Fail(w, http.StatusInternalServerError, "save_failed", "版本记录写入失败")
		}
		return
	}

	if err := message.NewRepository(h.repo.db).SubmitGame(r.Context(), identity.UserID(), game.ID, version.Version, game.Name); err != nil {
		h.logger.Error("game submission notification failed", slog.String("error", err.Error()))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"gameId":    game.ID,
		"version":   version.Version,
		"status":    version.Status,
		"fileCount": extraction.FileCount,
		"fileSize":  extraction.TotalSize,
		"fileHash":  extraction.Hash,
		"modes":     extraction.Manifest.Modes,
		"notice":    "上传完成，版本处于未上架状态，请由超级管理员上架",
	})
}

type publishRequest struct {
	Version string `json:"version"`
}

func (h *Handler) publish(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	gameID := r.PathValue("gameId")
	var body publishRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	if strings.TrimSpace(body.Version) == "" {
		httpx.Fail(w, http.StatusBadRequest, "version_required", "请指定要上架的版本号")
		return
	}
	previous, _ := h.repo.FindGame(r.Context(), gameID)
	game, err := h.repo.Publish(r.Context(), gameID, body.Version)
	if err != nil {
		if errors.Is(err, ErrVersionNotFound) {
			httpx.Fail(w, http.StatusNotFound, "version_not_found", "该版本不存在")
			return
		}
		httpx.Fail(w, http.StatusInternalServerError, "publish_failed", "上架失败")
		return
	}
	if previous.CurrentVersion != body.Version || previous.Status != StatusPublished {
		if version, e := h.repo.FindVersion(r.Context(), gameID, body.Version); e == nil && version.UploadedBy != nil {
			me, _ := auth.FromContext(r.Context())
			if _, e = message.NewRepository(h.repo.db).NotifyKind(r.Context(), me.UserID(), *version.UploadedBy, message.TypeGameApproved, "游戏上架通过", game.Name+" "+body.Version+" 已通过并上架。", map[string]any{"gameId": game.ID, "version": body.Version}); e != nil {
				h.logger.Error("game approval notification failed", slog.String("error", e.Error()))
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"gameId":          game.ID,
		"version":         game.CurrentVersion,
		"status":          game.Status,
		"previousVersion": previous.CurrentVersion,
	})
}

type statusRequest struct {
	Status Status `json:"status"`
}

func (h *Handler) setStatus(w http.ResponseWriter, r *http.Request) {
	var body statusRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	game, err := h.repo.SetStatus(r.Context(), r.PathValue("gameId"), body.Status)
	switch {
	case errors.Is(err, ErrGameNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "游戏不存在")
	case errors.Is(err, ErrNotPublishable):
		httpx.Fail(w, http.StatusConflict, "not_publishable", "该游戏还没有已上架版本，请先上架一个版本")
	case err != nil:
		httpx.Fail(w, http.StatusBadRequest, "status_failed", err.Error())
	default:
		httpx.JSON(w, http.StatusOK, map[string]any{"gameId": game.ID, "status": game.Status})
	}
}

func (h *Handler) archive(w http.ResponseWriter, r *http.Request) {
	err := h.repo.ArchiveVersion(r.Context(), r.PathValue("gameId"), r.PathValue("version"))
	switch {
	case errors.Is(err, ErrVersionNotFound):
		httpx.Fail(w, http.StatusNotFound, "version_not_found", "该版本不存在")
	case err != nil:
		httpx.Fail(w, http.StatusConflict, "archive_failed", err.Error())
	default:
		httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
	}
}

func (h *Handler) deleteGame(w http.ResponseWriter, r *http.Request) {
	gameID := r.PathValue("gameId")
	if err := h.repo.DeleteGame(r.Context(), gameID); err != nil {
		if errors.Is(err, ErrGameNotFound) {
			httpx.Fail(w, http.StatusNotFound, "not_found", "游戏不存在")
			return
		}
		httpx.Fail(w, http.StatusInternalServerError, "delete_failed", "删除失败")
		return
	}
	os.RemoveAll(filepath.Join(h.rootDir, filepath.FromSlash(gameID)))
	httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
}

// serveAsset streams files from an unpacked bundle, refusing any path that
// tries to leave the version directory.
func (h *Handler) serveAsset(w http.ResponseWriter, r *http.Request) {
	gameID := r.PathValue("gameId")
	version := r.PathValue("version")
	prefix := "/games/" + gameID + "/" + version + "/"
	relative := strings.TrimPrefix(r.URL.Path, prefix)
	privatePath := strings.ToLower(strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(relative, "\\", "/")), "/"))
	if strings.HasPrefix(privatePath, "runtime/") || privatePath == "runtime" {
		httpx.Fail(w, 404, "not_found", "资源不存在")
		return
	}
	if relative == "" {
		relative = "index.html"
	}

	base := filepath.Join(h.cfg.Storage.LocalPath, "games", filepath.FromSlash(gameID), filepath.FromSlash(version))
	resolvedBase, err := filepath.Abs(base)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	target, err := filepath.Abs(filepath.Join(resolvedBase, filepath.FromSlash(path.Clean("/"+relative))))
	if err != nil || (target != resolvedBase && !strings.HasPrefix(target, resolvedBase+string(os.PathSeparator))) {
		httpx.Fail(w, http.StatusForbidden, "forbidden", "非法资源路径")
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		httpx.Fail(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	if extension := strings.ToLower(filepath.Ext(target)); extension != "" {
		if kind := mime.TypeByExtension(extension); kind != "" {
			w.Header().Set("Content-Type", kind)
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	handle, err := os.Open(target)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	defer handle.Close()
	http.ServeContent(w, r, filepath.Base(target), info.ModTime(), handle)
}

func (h *Handler) runtimeInfo(w http.ResponseWriter, r *http.Request) {
	v, err := h.repo.FindVersion(r.Context(), r.PathValue("gameId"), r.PathValue("version"))
	if err != nil {
		httpx.Fail(w, 404, "not_found", "游戏版本不存在")
		return
	}
	var spec *gameprotocol.Runtime = v.Manifest.Runtime
	configured := false
	if h.repo.runtimes != nil {
		if b, e := h.repo.runtimes.Binding(r.Context(), v.GameID, v.Version); e == nil {
			spec = &b.Runtime
			configured = true
		}
	}
	httpx.JSON(w, 200, map[string]any{"runtime": spec, "configured": configured})
}
func (h *Handler) configureRuntime(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	v, err := h.repo.FindVersion(r.Context(), r.PathValue("gameId"), r.PathValue("version"))
	if err != nil {
		httpx.Fail(w, 404, "not_found", "游戏版本不存在")
		return
	}
	var body struct {
		Runtime gameprotocol.Runtime `json:"runtime"`
		Token   string               `json:"token"`
	}
	if decodeJSON(r, &body) != nil || h.repo.runtimes == nil {
		httpx.Fail(w, 400, "invalid_body", "运行服务配置无效")
		return
	}
	if err = h.repo.runtimes.Register(r.Context(), gameprotocol.Binding{GameID: v.GameID, GameVersion: v.Version, PackagePath: v.PackagePath, Runtime: body.Runtime, Credential: body.Token}); err != nil {
		httpx.Fail(w, 409, "runtime_failed", err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]bool{"ready": true})
}
func (h *Handler) deployRuntime(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	v, err := h.repo.FindVersion(r.Context(), r.PathValue("gameId"), r.PathValue("version"))
	if err != nil || h.repo.runtimes == nil {
		httpx.Fail(w, 404, "not_found", "运行服务未配置")
		return
	}
	if err = h.repo.runtimes.Prepare(r.Context(), v.GameID, v.Version, v.PackagePath, v.Manifest.Runtime); err != nil {
		httpx.Fail(w, 409, "runtime_failed", err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]bool{"ready": true})
}

func (h *Handler) lookup(w http.ResponseWriter, r *http.Request) (Game, bool) {
	game, err := h.repo.FindGame(r.Context(), r.PathValue("gameId"))
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "游戏不存在")
		return Game{}, false
	}
	return game, true
}

func (h *Handler) currentVersion(w http.ResponseWriter, r *http.Request) (Version, bool) {
	current, err := h.repo.CurrentVersion(r.Context(), r.PathValue("gameId"))
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "no_current_version", "该游戏还没有已上架版本")
		return Version{}, false
	}
	return current, true
}

func (h *Handler) safeAssetPath(version Version, relative string) (string, error) {
	base, err := filepath.Abs(filepath.Join(h.cfg.Storage.LocalPath, filepath.FromSlash(version.PackagePath)))
	if err != nil {
		return "", err
	}
	target, err := filepath.Abs(filepath.Join(base, filepath.FromSlash(path.Clean("/"+relative))))
	if err != nil {
		return "", err
	}
	if target != base && !strings.HasPrefix(target, base+string(os.PathSeparator)) {
		return "", errors.New("asset path escapes the package")
	}
	if _, err := os.Stat(target); err != nil {
		return "", err
	}
	return target, nil
}

func (h *Handler) entryURL(version Version) string {
	return "/games/" + version.GameID + "/" + version.Version + "/" + version.Entry
}

func (h *Handler) assetURL(version Version, relative string) string {
	return "/games/" + version.GameID + "/" + version.Version + "/" + relative
}

func summarise(game Game, locale string) map[string]any {
	name := game.Name
	if strings.HasPrefix(strings.ToLower(locale), "en") && game.NameEn != "" {
		name = game.NameEn
	}
	return map[string]any{
		"id":             game.ID,
		"name":           name,
		"nameZh":         game.Name,
		"nameEn":         game.NameEn,
		"category":       game.Category,
		"icon":           "/api/games/" + game.ID + "/icon",
		"minPlayers":     game.MinPlayers,
		"maxPlayers":     game.MaxPlayers,
		"playCount":      game.PlayCount,
		"tags":           game.Tags,
		"currentVersion": game.CurrentVersion,
		"updatedAt":      game.UpdatedAt.Format(time.RFC3339),
	}
}

func localeOf(r *http.Request) string {
	if locale := r.URL.Query().Get("locale"); locale != "" {
		return locale
	}
	if header := r.Header.Get("Accept-Language"); header != "" {
		return header
	}
	return "zh"
}

func decodeJSON(r *http.Request, target any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func intQuery(r *http.Request, key string, fallback int) int {
	if value := r.URL.Query().Get(key); value != "" {
		parsed := 0
		negative := false
		for index, symbol := range value {
			if index == 0 && symbol == '-' {
				negative = true
				continue
			}
			if symbol < '0' || symbol > '9' {
				return fallback
			}
			parsed = parsed*10 + int(symbol-'0')
		}
		if negative {
			return fallback
		}
		return parsed
	}
	return fallback
}
func runtimeSummary(spec *gameprotocol.Runtime) any {
	if spec == nil {
		return nil
	}
	return map[string]string{"kind": spec.Kind, "protocol": spec.Protocol, "engineVersion": spec.EngineVersion}
}
