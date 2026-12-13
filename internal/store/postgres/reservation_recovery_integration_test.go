package postgres_test

import (
	"context"
	"testing"
	"time"

	"relay/internal/domain"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

func TestReservationRecoveryBatchIsolation(t *testing.T) {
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
	var uid, kid string
	if err := pool.QueryRow(ctx, `INSERT INTO users(email,name,password_hash) VALUES('recover@example.invalid','fixture','test') RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix) VALUES($1,'fixture','fixture','test','tail') RETURNING id`, uid).Scan(&kid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id,balance_microusd) VALUES($1,10000000)`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO requests(user_id,api_key_id,model,endpoint,status,reserved_microusd,created_at) SELECT $1,$2,'fixture','/v1/responses','reserved',100,now()-interval '20 minutes' FROM generate_series(1,105)`, uid, kid); err != nil {
		t.Fatal(err)
	}
	active, err := store.ReserveRequest(ctx, uid, kid, "fixture", "/v1/responses", 100)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id FROM requests WHERE created_at < now()-interval '15 minutes' ORDER BY id LIMIT 1 FOR UPDATE`).Scan(&locked); err != nil {
		t.Fatal(err)
	}
	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	count, err := store.MarkStaleReservations(checkCtx, 15*time.Minute)
	if err != nil || count != 100 {
		t.Fatalf("batch1 count=%d err=%v", count, err)
	}
	count, err = store.MarkStaleReservations(ctx, 15*time.Minute)
	if err != nil || count != 4 {
		t.Fatalf("batch2 count=%d err=%v", count, err)
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM requests WHERE id=$1`, locked).Scan(&status); err != nil || status != "reserved" {
		t.Fatal("locked active row changed")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// A request that finishes between scans must never be reverted by recovery.
	if err := store.FinalizeRequest(ctx, locked, domain.RequestSettlement{BillingSource: "token_usage", TextCostMicrousd: 50}, 10, ""); err != nil {
		t.Fatal(err)
	}
	count, err = store.MarkStaleReservations(ctx, 15*time.Minute)
	if err != nil || count != 0 {
		t.Fatalf("completed row reprocessed: %d %v", count, err)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM requests WHERE id=$1`, active.RequestID).Scan(&status); err != nil || status != "reserved" {
		t.Fatal("recent request was recovered")
	}
	var ledgerCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ledger_entries WHERE request_id IN (SELECT id FROM requests WHERE status='reconcile')`).Scan(&ledgerCount); err != nil || ledgerCount != 0 {
		t.Fatal("recovery mutated balances")
	}
	// nextval is not transactional: force two definite serialization aborts in
	// the isolated schema, then verify the third transaction commits exactly once.
	if _, err := pool.Exec(ctx, `CREATE SEQUENCE accounting_retry_attempt;
		CREATE FUNCTION retry_fixture() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		 IF NEW.status='completed' AND NEW.model='retry-fixture' AND nextval('accounting_retry_attempt') < 3 THEN
		  RAISE EXCEPTION 'fixture serialization failure' USING ERRCODE='40001';
		 END IF;
		 RETURN NEW;
		END $$;
		CREATE TRIGGER retry_fixture BEFORE UPDATE ON requests FOR EACH ROW EXECUTE FUNCTION retry_fixture()`); err != nil {
		t.Fatal(err)
	}
	retry, err := store.ReserveRequest(ctx, uid, kid, "retry-fixture", "/v1/responses", 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FinalizeRequest(ctx, retry.RequestID, domain.RequestSettlement{BillingSource: "token_usage", TextCostMicrousd: 50}, 10, ""); err != nil {
		t.Fatal(err)
	}
	var attempts, ledgerSum int64
	if err := pool.QueryRow(ctx, `SELECT last_value FROM accounting_retry_attempt`).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT SUM(amount_microusd) FROM ledger_entries WHERE request_id=$1`, retry.RequestID).Scan(&ledgerSum); err != nil {
		t.Fatal(err)
	}
	if attempts != 3 || ledgerSum != -50 {
		t.Fatalf("retry attempts=%d ledger=%d", attempts, ledgerSum)
	}
}
