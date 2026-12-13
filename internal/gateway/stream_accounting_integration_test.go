package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"relay/internal/domain"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

type endingReader struct {
	io.Reader
	err    error
	closed bool
}

func (r *endingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if errors.Is(err, io.EOF) && r.err != nil {
		return n, r.err
	}
	return n, err
}
func (r *endingReader) Close() error { r.closed = true; return nil }

type failingStreamWriter struct {
	*httptest.ResponseRecorder
	failMatch string
	failFlush int
	flushes   int
}

func (w *failingStreamWriter) Write(p []byte) (int, error) {
	if w.failMatch != "" && strings.Contains(string(p), w.failMatch) {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}
func (w *failingStreamWriter) FlushError() error {
	w.flushes++
	if w.failFlush > 0 && w.flushes >= w.failFlush {
		return io.ErrClosedPipe
	}
	w.ResponseRecorder.Flush()
	return nil
}

func TestStreamAccountingIntegration(t *testing.T) {
	url, pool := testutil.Postgres(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE FUNCTION reject_recovery_fixture() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		 IF NEW.model='fixture-recovery' AND NEW.error_code='upstream_stream_incomplete' THEN
		  RAISE EXCEPTION 'fixture status save failure' USING ERRCODE='23514';
		 END IF;
		 RETURN NEW;
		END $$;
		CREATE TRIGGER reject_recovery_fixture BEFORE UPDATE ON requests FOR EACH ROW EXECUTE FUNCTION reject_recovery_fixture()`); err != nil {
		t.Fatal(err)
	}
	h := &Handler{store: store}
	for _, tc := range []struct {
		name, body, match, status, code string
		readErr                         error
		flush                           int
		cancelClient                    bool
		insufficient                    bool
		recoveryFailure                 bool
	}{
		{name: "normal completion", body: completedSSE, status: "completed"},
		{name: "unexpected EOF", body: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n", readErr: io.ErrUnexpectedEOF, status: "reconcile", code: "upstream_read_error"},
		{name: "clean EOF without terminal", body: "data: {\"type\":\"response.in_progress\"}\n\n", status: "reconcile", code: "upstream_stream_incomplete"},
		{name: "client after final", body: completedSSE, match: "\"response.completed\"", status: "completed", code: "client_disconnected"},
		{name: "flush after final", body: completedSSE, flush: 3, status: "completed", code: "client_disconnected"},
		{name: "flush before final", body: completedSSE, flush: 1, status: "reconcile", code: "client_disconnected"},
		{name: "client cancelled", body: "data: {\"type\":\"response.in_progress\"}\n\n", cancelClient: true, status: "reconcile", code: "client_disconnected"},
		{name: "timeout", body: "", readErr: context.DeadlineExceeded, status: "reconcile", code: "upstream_timeout"},
		{name: "complete missing usage", body: "data: {\"type\":\"response.completed\",\"response\":{}}\n\n", status: "reconcile", code: "usage_missing"},
		{name: "billing failure preserves final evidence", body: completedSSE, insufficient: true, status: "reconcile", code: "settlement_failed"},
		{name: "failed status save awaits recovery", body: "", recoveryFailure: true, status: "reserved", code: "upstream_stream_incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var uid, kid string
			if err := pool.QueryRow(ctx, `INSERT INTO users(email,name,password_hash) VALUES(gen_random_uuid()::text || '@example.invalid','fixture','test') RETURNING id`).Scan(&uid); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id,balance_microusd) VALUES($1,10000000)`, uid); err != nil {
				t.Fatal(err)
			}
			if err := pool.QueryRow(ctx, `INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix) VALUES($1,'fixture',gen_random_uuid()::text,'test','tail') RETURNING id`, uid).Scan(&kid); err != nil {
				t.Fatal(err)
			}
			reserved := int64(1000)
			if tc.insufficient {
				reserved = 1
			}
			model := "fixture"
			if tc.recoveryFailure {
				model = "fixture-recovery"
			}
			reservation, err := store.ReserveRequest(ctx, uid, kid, model, "/v1/responses", reserved)
			if err != nil {
				t.Fatal(err)
			}
			if tc.insufficient {
				if _, err := pool.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=0 WHERE user_id=$1`, uid); err != nil {
					t.Fatal(err)
				}
			}
			request := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			if tc.cancelClient {
				c, cancel := context.WithCancel(request.Context())
				cancel()
				request = request.WithContext(c)
			}
			reader := &endingReader{Reader: strings.NewReader(tc.body), err: tc.readErr}
			up := &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": []string{"upstream-fixture"}}, Body: reader}
			writer := &callLogWriter{ResponseWriter: &failingStreamWriter{ResponseRecorder: httptest.NewRecorder(), failMatch: tc.match, failFlush: tc.flush}, userID: uid, apiKeyID: kid, requestID: reservation.RequestID}
			plan := requestBillingPlan{textPrice: domain.ModelPrice{InputPerMillionMicrousd: 1000000, CachedInputPerMillionMicrousd: 500000, OutputPerMillionMicrousd: 2000000}}
			h.streamResponse(writer, request, up, reservation.RequestID, plan, time.Now())
			h.persistCallLog(request, writer, time.Now())
			detail, err := store.RequestReviewDetail(ctx, reservation.RequestID)
			if err != nil {
				t.Fatal(err)
			}
			if detail.Request.Status != tc.status || writer.errorCode != tc.code {
				t.Fatalf("status=%s code=%s d=%+v", detail.Request.Status, writer.errorCode, writer.diagnostics)
			}
			if detail.CallLog == nil || detail.CallLog.Diagnostics == nil || detail.CallLog.Diagnostics.Version != 1 {
				t.Fatal("diagnostics not persisted")
			}
			if tc.name != "flush before final" && !reader.closed {
				t.Fatal("upstream body not closed")
			}
			if tc.status == "completed" {
				if detail.Request.CostMicrousd != 170 || detail.WalletBalanceMicrousd != 10000000-170 {
					t.Fatalf("wrong charge: %+v", detail)
				}
				settlement, err := plan.settlementCost(writer.diagnostics.Usage, true, 0)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.FinalizeRequest(ctx, reservation.RequestID, settlement, 10, "duplicate"); err != nil {
					t.Fatal(err)
				}
				var sum int64
				if err := pool.QueryRow(ctx, `SELECT SUM(amount_microusd) FROM ledger_entries WHERE request_id=$1`, reservation.RequestID).Scan(&sum); err != nil {
					t.Fatal(err)
				}
				if sum != -170 {
					t.Fatalf("double charge: %d", sum)
				}
			} else if !tc.insufficient && detail.WalletBalanceMicrousd != 10000000-reserved {
				t.Fatal("uncertain request was refunded or charged")
			}
			if tc.insufficient && (!detail.CallLog.Diagnostics.UsageFinal || detail.CallLog.Diagnostics.DatabaseError != "insufficient_balance") {
				t.Fatal("billing failure lost evidence")
			}
			if tc.recoveryFailure {
				if detail.CallLog.Diagnostics.SettlementStatus != "recovery_pending" || detail.CallLog.Diagnostics.RecoveryError != "sqlstate_23514" {
					t.Fatal("status save failure was hidden")
				}
				if _, err := pool.Exec(ctx, `UPDATE requests SET created_at=now()-interval '20 minutes' WHERE id=$1`, reservation.RequestID); err != nil {
					t.Fatal(err)
				}
				if count, err := store.MarkStaleReservations(ctx, 15*time.Minute); err != nil || count != 1 {
					t.Fatalf("recovery count=%d err=%v", count, err)
				}
				detail, err = store.RequestReviewDetail(ctx, reservation.RequestID)
				if err != nil || detail.Request.Status != "reconcile" || detail.Request.ErrorCode != "reservation_timeout" {
					t.Fatal("stale request was not recovered")
				}
			}
		})
	}
}
