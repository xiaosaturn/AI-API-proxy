package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestAccountingRetryBounded(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		calls int
	}{
		{"serialization", &pgconn.PgError{Code: "40001"}, 3},
		{"deadlock", &pgconn.PgError{Code: "40P01"}, 3},
		{"constraint", &pgconn.PgError{Code: "23505"}, 1},
		{"ambiguous commit", errors.New("connection lost after commit"), 1},
		{"balance", ErrInsufficientBalance, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := retryAccountingTransaction(context.Background(), func() error { calls++; return tc.err })
			if !errors.Is(err, tc.err) || calls != tc.calls {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
	calls := 0
	if err := retryAccountingTransaction(context.Background(), func() error {
		calls++
		if calls == 1 {
			return &pgconn.PgError{Code: "40001"}
		}
		return nil
	}); err != nil || calls != 2 {
		t.Fatal("retry did not recover")
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls = 0
	err := retryAccountingTransaction(ctx, func() error { calls++; cancel(); return &pgconn.PgError{Code: "40001"} })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("retry ignored cancellation")
	}
}
