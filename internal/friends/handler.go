package friends

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
)

// Notifier delegates to the message repository so private notes land in the
// existing inbox without importing it here (keeps the dependency graph flat).
type Notifier func(ctx context.Context, senderID, receiverID uint64, subject, content string) error

type Handler struct {
	repo   *Repository
	notify Notifier
}

func NewHandler(repo *Repository, notify Notifier) *Handler {
	return &Handler{repo: repo, notify: notify}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/friends/{userId}", auth.RequireUser(h.request))
	mux.HandleFunc("POST /api/friends/{userId}/accept", auth.RequireUser(h.accept))
	mux.HandleFunc("POST /api/friends/{userId}/decline", auth.RequireUser(h.decline))
	mux.HandleFunc("DELETE /api/friends/{userId}", auth.RequireUser(h.remove))
	mux.HandleFunc("GET /api/friends", auth.RequireUser(h.list))
	mux.HandleFunc("GET /api/friends/pending", auth.RequireUser(h.pending))
	mux.HandleFunc("GET /api/friends/relation/{userId}", auth.RequireUser(h.relation))
	mux.HandleFunc("POST /api/friends/{userId}/message", auth.RequireUser(h.sendMessage))
	mux.HandleFunc("PUT /api/friends/{userId}/remark", auth.RequireUser(h.remark))
	mux.HandleFunc("GET /api/friends/search", auth.RequireUser(h.search))
	mux.HandleFunc("POST /api/messages/{id}/friend-response", auth.RequireUser(h.messageResponse))
}

func pathID(r *http.Request) (uint64, bool) {
	id, err := strconv.ParseUint(r.PathValue("userId"), 10, 64)
	return id, err == nil && id > 0
}

func (h *Handler) request(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	target, ok := pathID(r)
	if !ok {
		httpx.Fail(w, http.StatusBadRequest, "invalid_user", "用户不存在")
		return
	}
	relation, err := h.repo.SendRequest(r.Context(), me.UserID(), target)
	switch {
	case errors.Is(err, ErrSelf):
		httpx.Fail(w, http.StatusBadRequest, "self_request", err.Error())
	case errors.Is(err, ErrNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "用户不存在")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "friend_request_failed", "好友申请失败")
	default:
		httpx.JSON(w, http.StatusOK, map[string]any{"relation": relation})
	}
}

func (h *Handler) accept(w http.ResponseWriter, r *http.Request) {
	h.respond(w, r, true)
}

func (h *Handler) decline(w http.ResponseWriter, r *http.Request) {
	h.respond(w, r, false)
}

func (h *Handler) respond(w http.ResponseWriter, r *http.Request, accept bool) {
	me, _ := auth.FromContext(r.Context())
	target, ok := pathID(r)
	if !ok {
		httpx.Fail(w, http.StatusBadRequest, "invalid_user", "用户不存在")
		return
	}
	if err := h.repo.Respond(r.Context(), me.UserID(), target, accept); err != nil {
		if errors.Is(err, ErrNoRequest) {
			httpx.Fail(w, http.StatusNotFound, "no_request", "没有待处理的好友申请")
			return
		}
		httpx.Fail(w, http.StatusInternalServerError, "friend_respond_failed", "处理好友申请失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *Handler) remark(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	id, ok := pathID(r)
	var body struct {
		Remark string `json:"remark"`
	}
	if !ok || json.NewDecoder(r.Body).Decode(&body) != nil {
		httpx.Fail(w, 400, "invalid_body", "请求格式错误")
		return
	}
	if err := h.repo.SetRemark(r.Context(), me.UserID(), id, body.Remark); err != nil {
		httpx.Fail(w, 400, "remark_failed", err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]bool{"success": true})
}
func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	rows, err := h.repo.Search(r.Context(), me.UserID(), r.URL.Query().Get("q"))
	if err != nil {
		httpx.Fail(w, 500, "search_failed", "搜索失败")
		return
	}
	httpx.JSON(w, 200, map[string]any{"users": rows})
}
func (h *Handler) messageResponse(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	var body struct {
		Accept *bool `json:"accept"`
	}
	if err != nil || json.NewDecoder(r.Body).Decode(&body) != nil || body.Accept == nil {
		httpx.Fail(w, 400, "invalid_body", "请求格式错误")
		return
	}
	if err = h.repo.RespondMessage(r.Context(), me.UserID(), id, *body.Accept); err != nil {
		httpx.Fail(w, 409, "friend_respond_failed", err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]bool{"success": true})
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	target, ok := pathID(r)
	if !ok {
		httpx.Fail(w, http.StatusBadRequest, "invalid_user", "用户不存在")
		return
	}
	if err := h.repo.Remove(r.Context(), me.UserID(), target); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "friend_remove_failed", "删除好友失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	friends, err := h.repo.List(r.Context(), me.UserID())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "friend_list_failed", "好友列表读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"friends": friends})
}

func (h *Handler) pending(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	requests, err := h.repo.Pending(r.Context(), me.UserID())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "friend_pending_failed", "好友申请读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"requests": requests})
}

func (h *Handler) relation(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	target, ok := pathID(r)
	if !ok {
		httpx.Fail(w, http.StatusBadRequest, "invalid_user", "用户不存在")
		return
	}
	relation, err := h.repo.Relation(r.Context(), me.UserID(), target)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "relation_failed", "好友关系读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"relation": relation})
}

type messageRequest struct {
	Content string `json:"content"`
}

func (h *Handler) sendMessage(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	target, ok := pathID(r)
	if !ok {
		httpx.Fail(w, http.StatusBadRequest, "invalid_user", "用户不存在")
		return
	}
	var body messageRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}
	if err := h.repo.SendMessage(r.Context(), me.UserID(), target, body.Content, h.notify); err != nil {
		switch {
		case errors.Is(err, ErrNotFriends):
			httpx.Fail(w, http.StatusForbidden, "not_friends", err.Error())
		case errors.Is(err, ErrEmptyMessage):
			httpx.Fail(w, http.StatusBadRequest, "empty_body", err.Error())
		default:
			httpx.Fail(w, http.StatusBadRequest, "message_failed", err.Error())
		}
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"success": true})
}
