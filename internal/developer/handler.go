package developer

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
)

type Handler struct {
	repo     *Repository
	messages *message.Repository
}

func NewHandler(repo *Repository, messages *message.Repository) *Handler {
	return &Handler{repo: repo, messages: messages}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/developer/apply", auth.RequireUser(h.apply))
	mux.HandleFunc("GET /api/developer/status", auth.RequireUser(h.status))

	mux.HandleFunc("GET /api/admin/developer/applications", auth.RequireSuperAdmin(h.list))
	mux.HandleFunc("PUT /api/admin/developer/applications/{id}", auth.RequireSuperAdmin(h.review))
	mux.HandleFunc("GET /api/admin/developer/pending-count", auth.RequireSuperAdmin(h.pendingCount))
}

type applyRequest struct {
	Reason     string `json:"reason"`
	Experience string `json:"experience"`
}

func (h *Handler) apply(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	var body applyRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}

	application, err := h.repo.Apply(r.Context(), identity.UserID(), body.Reason, body.Experience)
	switch {
	case errors.Is(err, ErrEmptyReason):
		httpx.Fail(w, http.StatusBadRequest, "empty_reason", "请填写申请理由")
		return
	case errors.Is(err, ErrAlreadyPending):
		httpx.Fail(w, http.StatusConflict, "already_pending", "已有申请正在审核中")
		return
	case errors.Is(err, ErrAlreadyApproved):
		httpx.Fail(w, http.StatusConflict, "already_developer", "你已拥有开发者权限")
		return
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "apply_failed", "申请提交失败")
		return
	}

	// Mirror the application into the admin mailbox so reviewers see one feed.
	if h.messages != nil {
		if _, err := h.messages.SendToAdmin(r.Context(), identity.UserID(), message.TypeDeveloperApply,
			"开发者权限申请", body.Reason); err != nil {
			httpx.JSON(w, http.StatusOK, map[string]any{
				"application": application,
				"notice":      "申请已提交，但站内通知发送失败",
			})
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"application": application})
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	state, err := h.repo.StateFor(r.Context(), identity.UserID())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "status_failed", "状态读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, state)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	status := Status(r.URL.Query().Get("status"))
	if status == "" {
		status = StatusPending
	}
	total, applications, err := h.repo.List(r.Context(), status,
		intQuery(r, "page", 1), intQuery(r, "pageSize", 20))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "list_failed", "列表读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"total": total, "applications": applications})
}

type reviewRequest struct {
	Status       Status `json:"status"`
	RejectReason string `json:"rejectReason"`
}

func (h *Handler) review(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	raw := r.PathValue("id")
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		httpx.Fail(w, http.StatusBadRequest, "invalid_id", "申请 ID 不合法")
		return
	}
	var body reviewRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}

	application, err := h.repo.Review(r.Context(), id, identity.UserID(), body.Status, body.RejectReason)
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "申请不存在")
		return
	case errors.Is(err, ErrAlreadyReviewed):
		httpx.Fail(w, http.StatusConflict, "already_reviewed", "该申请已审核")
		return
	case errors.Is(err, ErrRejectReason):
		httpx.Fail(w, http.StatusBadRequest, "reject_reason_required", "驳回时必须填写原因")
		return
	case err != nil:
		httpx.Fail(w, http.StatusBadRequest, "review_failed", err.Error())
		return
	}

	if h.messages != nil {
		subject := "开发者申请已通过"
		content := "恭喜，你已获得开发者权限，可以在管理页面上传游戏。"
		if application.Status == StatusRejected {
			subject = "开发者申请未通过"
			content = "很抱歉，你的申请未通过。原因：" + application.RejectReason + "\n补充材料后可以再次申请。"
		}
		if _, err := h.messages.Notify(r.Context(), identity.UserID(), application.UserID, subject, content); err != nil {
			httpx.JSON(w, http.StatusOK, map[string]any{
				"application": application,
				"notice":      "审核完成，但通知发送失败",
			})
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"application": application})
}

func (h *Handler) pendingCount(w http.ResponseWriter, r *http.Request) {
	count, err := h.repo.PendingCount(r.Context())
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "count_failed", "待审数读取失败")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"count": count})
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
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}
