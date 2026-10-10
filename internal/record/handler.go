package record

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
)

type Handler struct {
	records *Repository
}

func NewHandler(records *Repository) *Handler {
	return &Handler{records: records}
}

func (h *Handler) Register(mux *http.ServeMux) {
	// Guests are rejected by RequireUser: their matches are never recorded, so
	// there is nothing for them to read.
	mux.HandleFunc("GET /api/records/my", auth.RequireUser(h.mine))
	mux.HandleFunc("GET /api/records/my/stats", auth.RequireUser(h.stats))
	mux.HandleFunc("GET /api/records/{recordId}", auth.RequireUser(h.detail))
	// Mounted under /api/records to avoid a genuine pattern clash with
	// /api/rooms/by-code/{code} (a path like /api/rooms/by-code/records matches both).
	mux.HandleFunc("GET /api/records/room/{roomId}", auth.RequireUser(h.roomRecords))
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	page, err := h.records.ListForAccount(r.Context(), identity.UserID(),
		r.URL.Query().Get("gameId"), intQuery(r, "page", 1), intQuery(r, "pageSize", 20))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "records_failed", "战绩读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, page)
}

// stats always reports the caller's own numbers. The original design exposed
// /records/:accountId/stats, which let anyone read another player's history.
func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	stats, err := h.records.StatsFor(r.Context(), identity.UserID(), r.URL.Query().Get("gameId"))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "stats_failed", "统计读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, stats)
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	recordID, err := strconv.ParseUint(r.PathValue("recordId"), 10, 64)
	if err != nil || recordID == 0 {
		httpx.Fail(w, http.StatusBadRequest, "invalid_id", "战绩 ID 不合法")
		return
	}
	item, err := h.records.FindForAccount(r.Context(), identity.UserID(), recordID)
	if errors.Is(err, ErrNotFound) {
		httpx.Fail(w, http.StatusNotFound, "not_found", "战绩不存在")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "record_failed", "战绩读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, item)
}

// roomRecords only returns rows that belong to the caller, so a room code can
// never be used to harvest other players' results.
func (h *Handler) roomRecords(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	all, err := h.records.ListForRoom(r.Context(), r.PathValue("roomId"))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "records_failed", "战绩读取失败")
		return
	}
	mine := make([]Record, 0, len(all))
	for _, item := range all {
		if item.AccountID == identity.UserID() {
			mine = append(mine, item)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"records": mine})
}

func intQuery(r *http.Request, key string, fallback int) int {
	if value := r.URL.Query().Get(key); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}
