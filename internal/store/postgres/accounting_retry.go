package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Only retry PostgreSQL's definite transaction aborts, never an ambiguous network
// or commit error. Request row locks/status checks make re-entry idempotent.
func retryAccountingTransaction(ctx context.Context, operation func() error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := operation()
		if err == nil || !isRetryableTransactionError(err) || attempt == 2 {
			return err
		}
		timer := time.NewTimer(time.Duration(20+attempt*30) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func rollbackAccounting(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}
