package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"relay/internal/store/postgres"
)

func (s *Server) previewRequestBatch(w http.ResponseWriter, r *http.Request) {
	var input postgres.BatchReviewSelection
	if err := decodeJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if err := input.Validate(); err != nil {
		writeError(w, 400, "invalid_reconciliation", err.Error())
		return
	}
	preview, err := s.store.PreviewRequestBatch(r.Context(), input)
	if err != nil {
		slog.Error("preview request batch failed", "error", err)
		writeError(w, 500, "server_error", "无法加载批量核对预览")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, preview)
}

type batchReviewResult struct {
	RequestID string                         `json:"request_id"`
	Success   bool                           `json:"success"`
	Result    *postgres.ReconciliationResult `json:"result,omitempty"`
	Code      string                         `json:"code,omitempty"`
	Message   string                         `json:"message,omitempty"`
}

func (s *Server) resolveRequestBatch(w http.ResponseWriter, r *http.Request) {
	var input postgres.BatchReconciliationInput
	if err := decodeJSON(w, r, &input, 128<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if err := input.Validate(); err != nil {
		writeError(w, 400, "invalid_reconciliation", err.Error())
		return
	}
	batchID, outcomes, err := s.store.ResolveRequestBatch(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeError(w, 400, "invalid_reconciliation", err.Error())
		return
	}
	items := make([]batchReviewResult, 0, len(outcomes))
	succeeded := 0
	for _, outcome := range outcomes {
		item := batchReviewResult{RequestID: outcome.RequestID}
		switch {
		case outcome.Err == nil:
			item.Success, item.Result = true, &outcome.Result
			succeeded++
		case errors.Is(outcome.Err, postgres.ErrNotFound):
			item.Code, item.Message = "not_found", "请求不存在"
		case errors.Is(outcome.Err, postgres.ErrReviewUserMismatch):
			item.Code, item.Message = "user_mismatch", "请求不属于所选用户，本次未处理"
		case errors.Is(outcome.Err, postgres.ErrRequestNotReconcilable):
			item.Code, item.Message = "not_reconcilable", "请求已处理或不在待核对状态，本次未重复处理"
		case errors.Is(outcome.Err, postgres.ErrImageKeyReviewRequired):
			item.Code, item.Message = "image_key_review_required", "一次性图片 Key 请前往「图片售卖 Key」核对"
		case errors.Is(outcome.Err, postgres.ErrInsufficientBalance):
			item.Code, item.Message = "insufficient_balance", "用户余额不足以补扣差额，本条未修改账目"
		default:
			slog.Error("batch reconciliation item failed", "batch_id", batchID, "request_id", outcome.RequestID, "error", outcome.Err)
			item.Code, item.Message = "server_error", "结果未确认，请刷新详情核实后再操作"
		}
		items = append(items, item)
	}
	if succeeded > 0 && input.Action != "note" {
		s.tokenStatsMu.Lock()
		s.tokenStatsAt = time.Time{}
		s.tokenStatsMu.Unlock()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"batch_id": batchID, "items": items, "succeeded": succeeded, "failed": len(items) - succeeded})
}
