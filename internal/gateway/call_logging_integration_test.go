package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/config"
	"relay/internal/store/postgres"
)

func TestCallLoggingPersistsAuthenticationFailure(t *testing.T) {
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

	endpoint := fmt.Sprintf("/v1/responses/call-log-test-%d", time.Now().UnixNano())
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM api_call_logs WHERE endpoint=$1`, endpoint) }()
	handler := New(store, nil, cfg.KeyHashSecret, time.Second, nil, false)
	request := httptest.NewRequest(http.MethodPost, endpoint, nil)
	response := httptest.NewRecorder()
	handler.WithCallLogging(handler.Responses).ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401", response.Code)
	}

	logs, err := store.ListAPICallLogs(ctx, "failed", 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range logs {
		if item.Endpoint == endpoint {
			if item.HTTPStatus != http.StatusUnauthorized || item.ErrorCode != "invalid_api_key" || item.Status != "failed" {
				t.Fatalf("unexpected persisted failure: %+v", item)
			}
			return
		}
	}
	t.Fatal("gateway authentication failure was not persisted in the call log")
}
