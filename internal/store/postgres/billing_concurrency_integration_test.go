package postgres_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/config"
	"relay/internal/domain"
	"relay/internal/store/postgres"
)

func TestConcurrentReservationsAndCallLog(t *testing.T) {
	if os.Getenv("AIAPI_RUN_INTEGRATION_TESTS") != "1" {
		t.Skip("set AIAPI_RUN_INTEGRATION_TESTS=1 to run database integration tests")
	}
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	marker := time.Now().UnixNano()
	var userID, keyID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO users(email,name,password_hash)
		VALUES($1,'reservation concurrency test','test') RETURNING id`,
		fmt.Sprintf("reservation-concurrency-%d@example.invalid", marker)).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id,balance_microusd) VALUES($1,1000000)`, userID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix,rpm_limit)
		VALUES($1,'concurrency key',$2,'sk-relay-test','tail',10000) RETURNING id`,
		userID, fmt.Sprintf("reservation-concurrency-%d", marker)).Scan(&keyID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM api_call_logs WHERE user_id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM ledger_entries WHERE user_id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM requests WHERE user_id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM api_keys WHERE user_id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	const calls = 12
	const reservationAmount = int64(1_000)
	reservations := make(chan postgres.Reservation, calls)
	errorsFound := make(chan error, calls)
	var wait sync.WaitGroup
	for index := 0; index < calls; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			reservation, err := store.ReserveRequest(ctx, userID, keyID, "concurrency-test", "/v1/responses", reservationAmount)
			if err != nil {
				errorsFound <- err
				return
			}
			reservations <- reservation
		}()
	}
	wait.Wait()
	close(errorsFound)
	close(reservations)
	for err := range errorsFound {
		t.Errorf("concurrent reservation failed: %v", err)
	}
	if t.Failed() {
		return
	}
	requestIDs := make([]string, 0, calls)
	for reservation := range reservations {
		requestIDs = append(requestIDs, reservation.RequestID)
	}
	if len(requestIDs) != calls {
		t.Fatalf("created %d reservations, want %d", len(requestIDs), calls)
	}
	var balance int64
	if err := pool.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1`, userID).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if want := int64(1_000_000) - calls*reservationAmount; balance != want {
		t.Fatalf("balance=%d, want %d", balance, want)
	}

	callLog := domain.APICallLog{
		UserID: userID, APIKeyID: keyID, RequestID: requestIDs[0], Method: "POST",
		Endpoint: "/v1/responses", Model: "concurrency-test", Status: "success",
		HTTPStatus: 200, LatencyMS: 12,
	}
	if err := store.CreateAPICallLog(ctx, callLog); err != nil {
		t.Fatal(err)
	}
	logs, err := store.ListAPICallLogs(ctx, "success", 500)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range logs {
		if item.RequestID == requestIDs[0] {
			found = item.UserID == userID && item.APIKeyID == keyID && item.Status == "success"
			break
		}
	}
	if !found {
		t.Fatal("created API call log was not returned with its user, key, and request relationship")
	}

	for _, requestID := range requestIDs {
		if err := store.FailRequest(ctx, requestID, "test_cleanup", 1, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1`, userID).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if balance != 1_000_000 {
		t.Fatalf("refund balance=%d, want 1000000", balance)
	}
}
