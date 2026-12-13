package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/config"
	"relay/internal/domain"
	"relay/internal/store/postgres"
)

func TestUserPriceOverrideAndModelPriceRevision(t *testing.T) {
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
	model := fmt.Sprintf("price-override-test-%d", marker)
	var userID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO users(email,name,password_hash,role)
		VALUES($1,'price override test','test','admin') RETURNING id`,
		fmt.Sprintf("price-override-%d@example.invalid", marker)).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id) VALUES($1)`, userID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM model_prices WHERE model=$1`, model)
	}()

	global, err := store.CreateModelPrice(ctx, domain.ModelPrice{
		Model: model, PriceType: "text", InputPerMillionMicrousd: 2_000_000,
		OutputPerMillionMicrousd: 8_000_000, MultiplierPPM: 750_000, Active: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	effective, err := store.EffectiveModelPrice(ctx, userID, model)
	if err != nil || effective.MultiplierPPM != 750_000 {
		t.Fatalf("global multiplier not used before override: multiplier=%d err=%v", effective.MultiplierPPM, err)
	}

	firstOverride, err := store.CreateUserPriceOverride(ctx, domain.UserPriceOverride{
		UserID: userID, Model: model, PriceType: "text", MultiplierPPM: 400_000,
	}, userID)
	if err != nil {
		t.Fatal(err)
	}
	effective, err = store.EffectiveModelPrice(ctx, userID, model)
	if err != nil || effective.MultiplierPPM != 400_000 {
		t.Fatalf("user multiplier not applied: multiplier=%d err=%v", effective.MultiplierPPM, err)
	}
	secondOverride, err := store.CreateUserPriceOverride(ctx, domain.UserPriceOverride{
		UserID: userID, Model: model, PriceType: "text", MultiplierPPM: 600_000,
	}, userID)
	if err != nil {
		t.Fatal(err)
	}
	var firstActive bool
	if err := pool.QueryRow(ctx, `SELECT active FROM user_price_overrides WHERE id=$1`, firstOverride.ID).Scan(&firstActive); err != nil {
		t.Fatal(err)
	}
	if firstActive {
		t.Fatal("previous user multiplier version remained active")
	}
	if _, err := store.DisableUserPriceOverride(ctx, secondOverride.ID); err != nil {
		t.Fatal(err)
	}
	effective, err = store.EffectiveModelPrice(ctx, userID, model)
	if err != nil || effective.MultiplierPPM != 750_000 {
		t.Fatalf("global multiplier not restored after disabling override: multiplier=%d err=%v", effective.MultiplierPPM, err)
	}

	revised, err := store.ReviseModelPrice(ctx, global.ID, domain.ModelPrice{
		InputPerMillionMicrousd: 3_000_000, OutputPerMillionMicrousd: 9_000_000,
		MultiplierPPM: 800_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if revised.ID == global.ID || revised.Model != model || revised.MultiplierPPM != 800_000 {
		t.Fatalf("unexpected price revision: %+v", revised)
	}
	if _, err := store.ReviseModelPrice(ctx, global.ID, domain.ModelPrice{MultiplierPPM: 900_000}); !errors.Is(err, postgres.ErrPriceSuperseded) {
		t.Fatalf("superseded price revision was accepted: %v", err)
	}
}
