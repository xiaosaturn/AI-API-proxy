package postgres

import (
	"fmt"
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"relay/internal/domain"
)

func TestRetryableTransactionError(t *testing.T) {
	for _, code := range []string{"40001", "40P01"} {
		err := fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: code})
		if !isRetryableTransactionError(err) {
			t.Fatalf("PostgreSQL error %s should be retried", code)
		}
	}
	if isRetryableTransactionError(&pgconn.PgError{Code: "23505"}) {
		t.Fatal("unique constraint errors must not be retried")
	}
}

func TestSettlementTotalValidatesBreakdown(t *testing.T) {
	total, err := settlementTotal(domain.RequestSettlement{
		TextCostMicrousd: 1200, ImageCostMicrousd: 5300, ImageCount: 1, BillingSource: "token_and_image",
	})
	if err != nil || total != 6500 {
		t.Fatalf("total=%d err=%v, want 6500", total, err)
	}
	for _, settlement := range []domain.RequestSettlement{
		{TextCostMicrousd: -1, BillingSource: "token_usage"},
		{TextCostMicrousd: math.MaxInt64, ImageCostMicrousd: 1, BillingSource: "token_and_image"},
		{BillingSource: "pending"},
	} {
		if _, err := settlementTotal(settlement); err == nil {
			t.Fatalf("invalid settlement was accepted: %+v", settlement)
		}
	}
}
