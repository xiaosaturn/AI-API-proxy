// Package testutil provides opt-in integration fixtures in isolated schemas.
package testutil

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres never migrates or writes existing application tables. Every test gets
// a new schema, and search_path excludes public throughout the test.
func Postgres(t *testing.T) (string, *pgxpool.Pool) {
	t.Helper()
	databaseURL := os.Getenv("AIAPI_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set AIAPI_TEST_DATABASE_URL to run isolated PostgreSQL integration tests")
	}
	parsed, err := url.Parse(databaseURL)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		t.Fatal("test database URL must use postgres:// or postgresql://")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal("cannot connect to integration database")
	}
	schema := fmt.Sprintf("relay_review_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		_ = admin.Close(context.Background())
		t.Fatalf("create isolated schema: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Errorf("drop isolated schema %s: %v", schema, err)
		}
		_ = admin.Close(cleanupCtx)
	})
	q := parsed.Query()
	q.Set("search_path", schema)
	parsed.RawQuery = q.Encode()
	pool, err := pgxpool.New(ctx, parsed.String())
	if err != nil {
		t.Fatal("create isolated pool failed")
	}
	t.Cleanup(pool.Close)
	return parsed.String(), pool
}
