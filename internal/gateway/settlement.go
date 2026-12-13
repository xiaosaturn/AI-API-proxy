package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"relay/internal/domain"
	"relay/internal/store/postgres"
)

const settlementTimeout = 10 * time.Second

func diagnosticFor(w http.ResponseWriter, endpoint, upstreamID string) *domain.CallDiagnostics {
	d := newStreamObserver(endpoint).d
	d.UpstreamRequestID = safeDiagnosticString(upstreamID)
	if writer, ok := w.(*callLogWriter); ok {
		writer.diagnostics = &d
	}
	return &d
}

func databaseErrorCode(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return "sqlstate_" + pg.Code
	}
	if errors.Is(err, postgres.ErrInsufficientBalance) {
		return "insufficient_balance"
	}
	if errors.Is(err, postgres.ErrCostLimitExceeded) {
		return "cost_limit_exceeded"
	}
	if errors.Is(err, postgres.ErrKeyNeedsReconcile) {
		return "key_state_conflict"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "database_timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "database_cancelled"
	}
	return "database_error"
}

func streamTransportError(ctx context.Context, err error, downstream bool) string {
	if downstream || errors.Is(ctx.Err(), context.Canceled) {
		return "client_disconnected"
	}
	var timeout net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return "upstream_timeout"
	}
	if err != nil {
		return "upstream_read_error"
	}
	return ""
}

// Never reuse the cancelled client context for bookkeeping and never retry an
// upstream generation. These bounded operations only update local accounting.
func (h *Handler) markUncertain(w http.ResponseWriter, r *http.Request, requestID, code string, started time.Time, d *domain.CallDiagnostics) {
	recordCallError(w, code)
	d.SettlementStatus = "reconcile"
	d.SettlementError = code
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), settlementTimeout)
	defer cancel()
	if err := h.store.FailRequest(ctx, requestID, code, time.Since(started).Milliseconds(), true); err != nil {
		d.SettlementStatus = "recovery_pending"
		d.RecoveryError = databaseErrorCode(err)
		slog.Error("mark request uncertain failed", "request_id", requestID, "reason", code, "database_error", d.RecoveryError)
	}
}

func (h *Handler) settleObserved(w http.ResponseWriter, r *http.Request, requestID string, plan requestBillingPlan, started time.Time, d *domain.CallDiagnostics) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), settlementTimeout)
	defer cancel()
	settlement, err := h.settlementCost(ctx, plan, d.Usage, d.UsageFinal, d.ImageCount)
	if err != nil {
		code := "cost_calculation_failed"
		if errors.Is(err, errUsageMissing) {
			code = "usage_missing"
		}
		h.markUncertain(w, r, requestID, code, started, d)
		return
	}
	if total := settlement.TextCostMicrousd + settlement.ImageCostMicrousd; total > 0 {
		if err := h.store.EnsureReservationAmount(ctx, requestID, total); err != nil && !errors.Is(err, postgres.ErrCostLimitExceeded) {
			d.DatabaseError = databaseErrorCode(err)
			h.markUncertain(w, r, requestID, "settlement_failed", started, d)
			return
		}
	}
	if err := h.store.FinalizeRequest(ctx, requestID, settlement, time.Since(started).Milliseconds(), d.UpstreamRequestID); err != nil {
		d.DatabaseError = databaseErrorCode(err)
		slog.Error("request settlement failed", "request_id", requestID, "database_error", d.DatabaseError)
		h.markUncertain(w, r, requestID, "settlement_failed", started, d)
		return
	}
	d.SettlementStatus = "completed"
}
