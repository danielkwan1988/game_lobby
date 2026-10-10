package message

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
)

type Handler struct {
	repo *Repository
}

func NewHandler(repo *Repository) *Handler {
	return &Handler{repo: repo}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/messages", auth.RequireUser(h.send))
	mux.HandleFunc("GET /api/messages", auth.RequireUser(h.inbox))
	mux.HandleFunc("GET /api/messages/outbox", auth.RequireUser(h.outbox))
	mux.HandleFunc("GET /api/messages/unread-count", auth.RequireUser(h.unreadCount))
	mux.HandleFunc("POST /api/messages/{id}/read", auth.RequireUser(h.markRead))

	mux.HandleFunc("GET /api/admin/messages", auth.RequireSuperAdmin(h.adminInbox))
	mux.HandleFunc("GET /api/admin/messages/unread-count", auth.RequireSuperAdmin(h.adminUnreadCount))
	mux.HandleFunc("GET /api/admin/messages/{id}", auth.RequireSuperAdmin(h.adminShow))
	mux.HandleFunc("POST /api/admin/messages/{id}/reply", auth.RequireSuperAdmin(h.adminReply))
	mux.HandleFunc("POST /api/admin/messages/{id}/read", auth.RequireSuperAdmin(h.adminMarkRead))
}

type sendRequest struct {
	Type    Type   `json:"type"`
	Subject string `json:"subject"`
	Content string `json:"content"`
}

func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	var body sendRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	sent, err := h.repo.SendToAdmin(r.Context(), identity.UserID(), body.Type, body.Subject, body.Content)
	if err != nil {
		if errors.Is(err, ErrEmptyBody) {
			httpx.Fail(w, http.StatusBadRequest, "empty_body", "主题和内容不能为空")
			return
		}
		httpx.Fail(w, http.StatusBadRequest, "send_failed", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, sent)
}

func (h *Handler) inbox(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	page, err := h.repo.AccountInbox(r.Context(), identity.UserID(), identity.IsSuperAdmin(), queryOr(r, "status", "all"),
		intQuery(r, "page", 1), intQuery(r, "pageSize", 10), Type(r.URL.Query().Get("type")))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "inbox_failed", "消息读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, page)
}

func (h *Handler) outbox(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	page, err := h.repo.Outbox(r.Context(), identity.UserID(), intQuery(r, "page", 1), intQuery(r, "pageSize", 10), Type(r.URL.Query().Get("type")))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "outbox_failed", "消息读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, page)
}

func (h *Handler) unreadCount(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	count, err := h.repo.UnreadCount(r.Context(), identity.UserID())
	if err == nil && identity.IsSuperAdmin() {
		var n int
		n, err = h.repo.AdminUnreadCount(r.Context())
		count += n
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "count_failed", "未读数读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"count": count})
}

func (h *Handler) markRead(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := h.repo.MarkRead(r.Context(), id, identity.UserID(), identity.IsSuperAdmin())
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "消息不存在")
	case errors.Is(err, ErrForbidden):
		httpx.Fail(w, http.StatusForbidden, "forbidden", "无权操作该消息")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "read_failed", "标记已读失败")
	default:
		httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
	}
}

func (h *Handler) adminInbox(w http.ResponseWriter, r *http.Request) {
	page, err := h.repo.AdminInbox(r.Context(), Type(r.URL.Query().Get("type")),
		queryOr(r, "status", "all"), intQuery(r, "page", 1), intQuery(r, "pageSize", 10))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "inbox_failed", "消息读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, page)
}

func (h *Handler) adminUnreadCount(w http.ResponseWriter, r *http.Request) {
	count, err := h.repo.AdminUnreadCount(r.Context())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "count_failed", "未读数读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"count": count})
}

func (h *Handler) adminShow(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	item, err := h.repo.FindByID(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		httpx.Fail(w, http.StatusNotFound, "not_found", "消息不存在")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "load_failed", "消息读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, item)
}

type replyRequest struct {
	Content string `json:"content"`
}

func (h *Handler) adminReply(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body replyRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	reply, err := h.repo.Reply(r.Context(), identity.UserID(), id, body.Content)
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "原消息不存在")
	case errors.Is(err, ErrEmptyBody):
		httpx.Fail(w, http.StatusBadRequest, "empty_body", "回复内容不能为空")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "reply_failed", "回复失败")
	default:
		httpx.JSON(w, http.StatusOK, reply)
	}
}

func (h *Handler) adminMarkRead(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.repo.MarkRead(r.Context(), id, identity.UserID(), true); err != nil {
		if errors.Is(err, ErrNotFound) {
			httpx.Fail(w, http.StatusNotFound, "not_found", "消息不存在")
			return
		}
		httpx.Fail(w, http.StatusInternalServerError, "read_failed", "标记已读失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
}

func pathID(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	raw := r.PathValue("id")
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		httpx.Fail(w, http.StatusBadRequest, "invalid_id", "消息 ID 不合法")
		return 0, false
	}
	return id, true
}

func decodeJSON(r *http.Request, target any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func queryOr(r *http.Request, key, fallback string) string {
	if value := r.URL.Query().Get(key); value != "" {
		return value
	}
	return fallback
}

func intQuery(r *http.Request, key string, fallback int) int {
	if value := r.URL.Query().Get(key); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}
