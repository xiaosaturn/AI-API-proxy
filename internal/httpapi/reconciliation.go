package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"relay/internal/domain"
	"relay/internal/store/postgres"
)

func reviewRequestID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "requestID")
	var uuid pgtype.UUID
	if err := uuid.Scan(id); err != nil || !uuid.Valid {
		writeError(w, http.StatusBadRequest, "invalid_request_id", "请求 ID 格式不正确")
		return "", false
	}
	return id, true
}

func (s *Server) requestReviewDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := reviewRequestID(w, r)
	if !ok {
		return
	}
	detail, err := s.store.RequestReviewDetail(r.Context(), id)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, 404, "not_found", "请求不存在")
		return
	}
	if err != nil {
		slog.Error("load request review failed", "request_id", id, "error", err)
		writeError(w, 500, "server_error", "无法加载核对详情")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) resolveRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := reviewRequestID(w, r)
	if !ok {
		return
	}
	var input domain.ReconciliationInput
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	input.Note = strings.TrimSpace(input.Note)
	if err := input.Validate(); err != nil {
		writeError(w, 400, "invalid_reconciliation", err.Error())
		return
	}
	result, err := s.store.ResolveRequest(r.Context(), currentUser(r).ID, id, input)
	switch {
	case errors.Is(err, postgres.ErrNotFound):
		writeError(w, 404, "not_found", "请求不存在")
	case errors.Is(err, postgres.ErrRequestNotReconcilable):
		writeError(w, 409, "not_reconcilable", "该请求已处理或不在待核对状态，请刷新后查看")
	case errors.Is(err, postgres.ErrImageKeyReviewRequired):
		writeError(w, 409, "image_key_review_required", "一次性图片 Key 请前往「图片售卖 Key」核对")
	case errors.Is(err, postgres.ErrInsufficientBalance):
		writeError(w, 409, "insufficient_balance", "用户可用余额不足以补扣差额；本次未修改账目，请先调整额度后重试")
	case err != nil:
		slog.Error("reconcile request failed", "request_id", id, "actor_id", currentUser(r).ID, "error", err)
		writeError(w, 500, "server_error", "核对提交失败，请刷新详情确认结果后再操作")
	default:
		if input.Action != "note" {
			s.tokenStatsMu.Lock()
			s.tokenStatsAt = time.Time{}
			s.tokenStatsMu.Unlock()
		}
		writeJSON(w, http.StatusOK, result)
	}
}
