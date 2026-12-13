package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/config"
	"relay/internal/domain"
	"relay/internal/security"
	"relay/internal/store/postgres"
)

func TestSingleUseImageKeyAllowsOneInflightAndOnlyConsumesOnSuccess(t *testing.T) {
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
	var userID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO users(email,name,password_hash,role)
		VALUES($1,'single-use test','test','admin') RETURNING id`, fmt.Sprintf("single-use-%d@example.invalid", marker)).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id) VALUES($1)`, userID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM requests WHERE user_id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()
	raw, prefix, suffix, err := security.NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("integration-%d", marker)
	item, err := store.CreateSingleUseImageKey(ctx, userID, fmt.Sprintf("ORDER-%d", marker), postgres.APIKeyMaterial{
		Digest: digest, Prefix: prefix, Suffix: suffix, Ciphertext: raw,
	}, time.Now().Add(time.Hour), postgres.SingleUseImageSpec{
		Model: postgres.SingleUseImageModel, ImageSize: "1536x1024", Quality: "high",
		ImageCount: 2, OutputFormat: "webp", MaxCostMicrousd: 330_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.GatewayKeyByDigest(ctx, digest)
	if err != nil || key.ID != item.ID {
		t.Fatalf("load gateway key: %v", err)
	}

	start := make(chan struct{})
	results := make(chan struct {
		reservation postgres.Reservation
		err         error
	}, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			reservation, reserveErr := store.ReserveSingleUseImageRequest(ctx, key, postgres.SingleUseImageEndpoint)
			results <- struct {
				reservation postgres.Reservation
				err         error
			}{reservation, reserveErr}
		}()
	}
	close(start)
	group.Wait()
	close(results)
	var first postgres.Reservation
	var successes, busy int
	for result := range results {
		if result.err == nil {
			first = result.reservation
			successes++
		} else if errors.Is(result.err, postgres.ErrKeyBusy) {
			busy++
		} else {
			t.Fatalf("unexpected reserve error: %v", result.err)
		}
	}
	if successes != 1 || busy != 1 {
		t.Fatalf("got %d successes and %d busy errors", successes, busy)
	}

	if err := store.FailRequest(ctx, first.RequestID, "upstream_400", 10, false); err != nil {
		t.Fatal(err)
	}
	retry, err := store.ReserveSingleUseImageRequest(ctx, key, postgres.SingleUseImageEndpoint)
	if err != nil {
		t.Fatalf("confirmed failure did not release key: %v", err)
	}
	settlement := domain.RequestSettlement{
		Usage:             domain.Usage{InputTokens: 12, OutputTokens: 34},
		ImageCostMicrousd: 1234, ImageCount: 1, BillingSource: "fixed_image",
	}
	if err := store.FinalizeRequest(ctx, retry.RequestID, settlement, 50, "upstream-test"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReserveSingleUseImageRequest(ctx, key, postgres.SingleUseImageEndpoint); !errors.Is(err, postgres.ErrKeyConsumed) {
		t.Fatalf("consumed key was accepted again: %v", err)
	}
}
