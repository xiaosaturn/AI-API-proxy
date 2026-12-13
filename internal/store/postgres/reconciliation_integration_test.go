package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"relay/internal/domain"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

func TestRequestReconciliationTransactions(t *testing.T) {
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
	var actorID string
	if err := pool.QueryRow(ctx, `INSERT INTO users(email,name,password_hash,role) VALUES('review-admin@example.invalid','review admin','test','admin') RETURNING id`).Scan(&actorID); err != nil {
		t.Fatal(err)
	}
	newRequest := func() (string, string, string) {
		t.Helper()
		var uid, kid string
		if err := pool.QueryRow(ctx, `INSERT INTO users(email,name,password_hash) VALUES(gen_random_uuid()::text || '@example.invalid','review user','test') RETURNING id`).Scan(&uid); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id,balance_microusd) VALUES($1,10000000)`, uid); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix) VALUES($1,'test key',gen_random_uuid()::text,'test','tail') RETURNING id`, uid).Scan(&kid); err != nil {
			t.Fatal(err)
		}
		r, err := store.ReserveRequest(ctx, uid, kid, "review-test", "/v1/responses", 2_000_000)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.FailRequest(ctx, r.RequestID, "usage_missing", 900, true); err != nil {
			t.Fatal(err)
		}
		return r.RequestID, uid, kid
	}
	settle := func(cost int64) domain.ReconciliationInput {
		zero := int64(0)
		return domain.ReconciliationInput{Action: "settle", Note: "upstream usage and invoice checked", Settlement: &domain.ReconciliationSettlement{TextCostMicrousd: &cost, ImageCostMicrousd: &zero, Usage: &domain.Usage{InputTokens: 100, CachedInputTokens: 20, OutputTokens: 50}}}
	}
	t.Run("note then refund and duplicate protection", func(t *testing.T) {
		id, uid, kid := newRequest()
		if err := store.CreateAPICallLog(ctx, domain.APICallLog{UserID: uid, APIKeyID: kid, RequestID: id, Method: "POST", Endpoint: "/v1/responses", Status: "failed", HTTPStatus: 502, ResponseBody: `{"error":"usage_missing"}`}); err != nil {
			t.Fatal(err)
		}
		r, err := store.ResolveRequest(ctx, actorID, id, domain.ReconciliationInput{Action: "note", Note: "waiting on upstream logs"})
		if err != nil || r.Status != "reconcile" || r.BalanceMicrousd != 8_000_000 || r.BalanceDeltaMicrousd != 0 {
			t.Fatalf("note mutated accounting: %+v %v", r, err)
		}
		r, err = store.ResolveRequest(ctx, actorID, id, domain.ReconciliationInput{Action: "refund", Note: "upstream confirmed failure"})
		if err != nil || r.Status != "failed" || r.BalanceMicrousd != 10_000_000 || r.BalanceDeltaMicrousd != 2_000_000 {
			t.Fatalf("refund wrong: %+v %v", r, err)
		}
		if _, err := store.ResolveRequest(ctx, actorID, id, settle(100)); !errors.Is(err, postgres.ErrRequestNotReconcilable) {
			t.Fatalf("duplicate accepted: %v", err)
		}
		detail, err := store.RequestReviewDetail(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(detail.History) != 2 || detail.CallLog == nil || detail.CallLog.Status != "failed" || detail.Request.ErrorCode != "usage_missing" || detail.Request.BillingSource != "no_charge" {
			t.Fatalf("lost evidence: %+v", detail)
		}
		var amount int64
		var notes int
		if err := pool.QueryRow(ctx, `SELECT SUM(amount_microusd),COUNT(*) FILTER(WHERE created_by=$2 AND note='人工核对：upstream confirmed failure') FROM ledger_entries WHERE request_id=$1`, id, actorID).Scan(&amount, &notes); err != nil {
			t.Fatal(err)
		}
		if amount != 0 || notes != 1 {
			t.Fatalf("ledger sum=%d, actor/note records=%d", amount, notes)
		}
	})
	for _, cost := range []int64{0, 1_000_000, 2_000_000, 3_000_000} {
		t.Run("settlement balance", func(t *testing.T) {
			id, _, _ := newRequest()
			r, err := store.ResolveRequest(ctx, actorID, id, settle(cost))
			if err != nil || r.Status != "completed" || r.BalanceMicrousd != 10_000_000-cost || r.CostMicrousd != cost {
				t.Fatalf("cost %d: %+v %v", cost, r, err)
			}
			d, err := store.RequestReviewDetail(ctx, id)
			if err != nil || d.Request.InputTokens != 100 || d.Request.CachedInputTokens != 20 || d.Request.OutputTokens != 50 || d.Request.BillingSource != "manual" {
				t.Fatalf("usage not recorded: %+v %v", d.Request, err)
			}
		})
	}
	t.Run("insufficient funds rolls back", func(t *testing.T) {
		id, _, _ := newRequest()
		if _, err := store.ResolveRequest(ctx, actorID, id, settle(11_000_000)); !errors.Is(err, postgres.ErrInsufficientBalance) {
			t.Fatalf("wanted insufficient balance, got %v", err)
		}
		d, err := store.RequestReviewDetail(ctx, id)
		if err != nil || d.Request.Status != "reconcile" || d.WalletBalanceMicrousd != 8_000_000 || len(d.History) != 0 {
			t.Fatalf("rollback incomplete: %+v %v", d, err)
		}
	})
	t.Run("canonical request ID retains audit history", func(t *testing.T) {
		id, _, _ := newRequest()
		result, err := store.ResolveRequest(ctx, actorID, strings.ToUpper(id), domain.ReconciliationInput{Action: "note", Note: "case-insensitive UUID"})
		if err != nil || result.RequestID != id {
			t.Fatalf("ID not canonicalized: %+v %v", result, err)
		}
		detail, err := store.RequestReviewDetail(ctx, id)
		if err != nil || len(detail.History) != 1 {
			t.Fatalf("audit history missing: %+v %v", detail, err)
		}
	})
	t.Run("mixed costs without usage preserve known tokens", func(t *testing.T) {
		id, _, _ := newRequest()
		if _, err := pool.Exec(ctx, `UPDATE requests SET input_tokens=100,cached_input_tokens=20,output_tokens=50 WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		input := settle(500_000)
		imageCost := int64(250_000)
		input.Settlement.Usage = nil
		input.Settlement.ImageCostMicrousd = &imageCost
		input.Settlement.ImageCount = 2
		result, err := store.ResolveRequest(ctx, actorID, id, input)
		if err != nil || result.CostMicrousd != 750_000 || result.BalanceMicrousd != 9_250_000 {
			t.Fatalf("mixed settlement: %+v %v", result, err)
		}
		detail, err := store.RequestReviewDetail(ctx, id)
		if err != nil || detail.Request.InputTokens != 100 || detail.Request.OutputTokens != 50 || detail.Request.ImageCount != 2 || detail.Request.ImageCostMicrousd != 250_000 {
			t.Fatalf("lost known usage or image breakdown: %+v %v", detail, err)
		}
	})
	t.Run("late upstream completion cannot double settle", func(t *testing.T) {
		id, _, _ := newRequest()
		results := make(chan error, 2)
		go func() {
			_, err := store.ResolveRequest(ctx, actorID, id, domain.ReconciliationInput{Action: "refund", Note: "confirmed refund"})
			results <- err
		}()
		go func() {
			results <- store.FinalizeRequest(ctx, id, domain.RequestSettlement{TextCostMicrousd: 1_000_000, BillingSource: "token_usage"}, 100, "upstream-test")
		}()
		for i := 0; i < 2; i++ {
			if err := <-results; err != nil && !errors.Is(err, postgres.ErrRequestNotReconcilable) {
				t.Fatal(err)
			}
		}
		detail, err := store.RequestReviewDetail(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Request.Status == "failed" {
			if detail.WalletBalanceMicrousd != 10_000_000 || len(detail.History) != 1 {
				t.Fatal("manual refund applied twice")
			}
		} else if detail.Request.Status == "completed" {
			if detail.WalletBalanceMicrousd != 9_000_000 || len(detail.History) != 0 {
				t.Fatal("late completion applied twice")
			}
		} else {
			t.Fatalf("unexpected status %s", detail.Request.Status)
		}
	})
	t.Run("audit failure rolls back wallet and request", func(t *testing.T) {
		id, _, _ := newRequest()
		// Missing actor fails the audit FK even though the zero-delta settlement
		// did not insert a ledger row. The preceding request update must roll back.
		if _, err := store.ResolveRequest(ctx, "00000000-0000-0000-0000-000000000001", id, settle(2_000_000)); err == nil {
			t.Fatal("invalid audit actor accepted")
		}
		d, err := store.RequestReviewDetail(ctx, id)
		if err != nil || d.Request.Status != "reconcile" || d.WalletBalanceMicrousd != 8_000_000 || len(d.History) != 0 {
			t.Fatalf("audit rollback incomplete: %+v %v", d, err)
		}
	})
	t.Run("concurrent administrators settle once", func(t *testing.T) {
		id, _, _ := newRequest()
		results := make(chan error, 12)
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := store.ResolveRequest(ctx, actorID, id, domain.ReconciliationInput{Action: "refund", Note: "concurrent review"})
				results <- err
			}()
		}
		wg.Wait()
		close(results)
		wins := 0
		for err := range results {
			if err == nil {
				wins++
			} else if !errors.Is(err, postgres.ErrRequestNotReconcilable) {
				t.Fatal(err)
			}
		}
		d, err := store.RequestReviewDetail(ctx, id)
		if err != nil || wins != 1 || d.WalletBalanceMicrousd != 10_000_000 || len(d.History) != 1 {
			t.Fatalf("concurrent refund: wins=%d detail=%+v err=%v", wins, d, err)
		}
	})
	t.Run("single use key cannot enter wallet settlement", func(t *testing.T) {
		id, _, kid := newRequest()
		if _, err := pool.Exec(ctx, `INSERT INTO single_use_image_keys(api_key_id,order_reference,model,image_size,quality,max_cost_microusd,state,request_id) VALUES($1,'test-order','gpt-image-2','1024x1024','medium',2000000,'reconcile',$2)`, kid, id); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ResolveRequest(ctx, actorID, id, domain.ReconciliationInput{Action: "refund", Note: "must use image flow"}); !errors.Is(err, postgres.ErrImageKeyReviewRequired) {
			t.Fatalf("image key reached wallet: %v", err)
		}
	})
	t.Run("overlapping batches refund each request once", func(t *testing.T) {
		a, _, _ := newRequest()
		b, _, _ := newRequest()
		results := make(chan []postgres.BatchReconciliationOutcome, 2)
		errs := make(chan error, 2)
		var wg sync.WaitGroup
		for _, ids := range [][]string{{a, b}, {b, a}} {
			wg.Add(1)
			go func(ids []string) {
				defer wg.Done()
				_, outcomes, err := store.ResolveRequestBatch(ctx, actorID, postgres.BatchReconciliationInput{Action: "refund", Note: "overlapping batches", Items: []postgres.BatchReconciliationItem{{RequestID: ids[0]}, {RequestID: ids[1]}}})
				results <- outcomes
				errs <- err
			}(ids)
		}
		wg.Wait()
		close(results)
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		wins := 0
		for outcomes := range results {
			for _, outcome := range outcomes {
				if outcome.Err == nil {
					wins++
				} else if !errors.Is(outcome.Err, postgres.ErrRequestNotReconcilable) {
					t.Fatal(outcome.Err)
				}
			}
		}
		if wins != 2 {
			t.Fatalf("expected 2 total settlements, got %d", wins)
		}
		for _, id := range []string{a, b} {
			d, err := store.RequestReviewDetail(ctx, id)
			if err != nil || d.WalletBalanceMicrousd != 10_000_000 || len(d.History) != 1 {
				t.Fatalf("batch duplicate accounting: %+v %v", d, err)
			}
		}
	})
	t.Run("cancelled batch does not process pending items", func(t *testing.T) {
		id, _, _ := newRequest()
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, outcomes, err := store.ResolveRequestBatch(cancelled, actorID, postgres.BatchReconciliationInput{Action: "refund", Note: "cancelled batch", Items: []postgres.BatchReconciliationItem{{RequestID: id}}})
		if err != nil || len(outcomes) != 1 || outcomes[0].Err == nil {
			t.Fatalf("cancelled result: %+v %v", outcomes, err)
		}
		d, err := store.RequestReviewDetail(ctx, id)
		if err != nil || d.Request.Status != "reconcile" || d.WalletBalanceMicrousd != 8_000_000 || len(d.History) != 0 {
			t.Fatalf("cancelled batch mutated wallet: %+v %v", d, err)
		}
	})
}
