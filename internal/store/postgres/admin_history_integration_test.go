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
	"relay/internal/store/postgres"
)

func TestAdminHistoryFiltersAndCursorPagination(t *testing.T) {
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
	createUser := func(label string) (string, string) {
		t.Helper()
		var userID, keyID string
		if err := pool.QueryRow(ctx, `
			INSERT INTO users(email,name,password_hash,role)
			VALUES($1,$2,'test','admin') RETURNING id`,
			fmt.Sprintf("admin-history-%s-%d@example.invalid", label, marker), "history "+label).Scan(&userID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id) VALUES($1)`, userID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix,rpm_limit)
			VALUES($1,$2,$3,'sk-relay-test','tail',100) RETURNING id`,
			userID, "key "+label, fmt.Sprintf("admin-history-%s-%d", label, marker)).Scan(&keyID); err != nil {
			t.Fatal(err)
		}
		return userID, keyID
	}
	firstUserID, firstKeyID := createUser("first")
	secondUserID, secondKeyID := createUser("second")
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_user_id=ANY($1::uuid[])`, []string{firstUserID, secondUserID})
		_, _ = pool.Exec(ctx, `DELETE FROM ledger_entries WHERE user_id=ANY($1::uuid[])`, []string{firstUserID, secondUserID})
		_, _ = pool.Exec(ctx, `DELETE FROM requests WHERE user_id=ANY($1::uuid[])`, []string{firstUserID, secondUserID})
		_, _ = pool.Exec(ctx, `DELETE FROM api_keys WHERE user_id=ANY($1::uuid[])`, []string{firstUserID, secondUserID})
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=ANY($1::uuid[])`, []string{firstUserID, secondUserID})
	}()

	baseTime := time.Now().UTC().Add(-time.Hour)
	insertRequest := func(userID, keyID, model, status string, createdAt time.Time) string {
		t.Helper()
		var requestID string
		if err := pool.QueryRow(ctx, `
			INSERT INTO requests(user_id,api_key_id,model,endpoint,status,reserved_microusd,cost_microusd,created_at,finished_at)
			VALUES($1,$2,$3,'/v1/responses',$4,0,100,$5,$5) RETURNING id`,
			userID, keyID, model, status, createdAt).Scan(&requestID); err != nil {
			t.Fatal(err)
		}
		return requestID
	}
	newestRequestID := insertRequest(firstUserID, firstKeyID, "history-model", "completed", baseTime.Add(4*time.Minute))
	olderRequestID := insertRequest(firstUserID, firstKeyID, "history-model", "completed", baseTime.Add(3*time.Minute))
	insertRequest(firstUserID, firstKeyID, "history-model", "failed", baseTime.Add(2*time.Minute))
	insertRequest(secondUserID, secondKeyID, "other-model", "completed", baseTime.Add(time.Minute))

	requestFilter := postgres.RequestHistoryFilter{
		HistoryFilter: postgres.HistoryFilter{UserID: firstUserID, Limit: 1},
		Status:        "completed",
		Model:         "history-model",
	}
	firstPage, page, err := store.ListAdminRequests(ctx, requestFilter)
	if err != nil {
		t.Fatal(err)
	}
	if len(firstPage) != 1 || firstPage[0].ID != newestRequestID || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("unexpected first request page: items=%+v page=%+v", firstPage, page)
	}
	requestFilter.Cursor = page.NextCursor
	secondPage, page, err := store.ListAdminRequests(ctx, requestFilter)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondPage) != 1 || secondPage[0].ID != olderRequestID || page.HasMore {
		t.Fatalf("unexpected second request page: items=%+v page=%+v", secondPage, page)
	}
	requestFrom := baseTime.Add(3*time.Minute + 30*time.Second)
	timeFilteredRequests, _, err := store.ListAdminRequests(ctx, postgres.RequestHistoryFilter{
		HistoryFilter: postgres.HistoryFilter{UserID: firstUserID, From: &requestFrom, Limit: 20},
		Status:        "completed",
	})
	if err != nil || len(timeFilteredRequests) != 1 || timeFilteredRequests[0].ID != newestRequestID {
		t.Fatalf("request time filter mismatch: items=%+v err=%v", timeFilteredRequests, err)
	}
	requestFilter.Cursor = "invalid"
	if _, _, err := store.ListAdminRequests(ctx, requestFilter); !errors.Is(err, postgres.ErrInvalidCursor) {
		t.Fatalf("invalid request cursor was accepted: %v", err)
	}

	insertAudit := func(actorID, action string, createdAt time.Time) string {
		t.Helper()
		var auditID string
		if err := pool.QueryRow(ctx, `
			INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata,created_at)
			VALUES($1,$2,'user',$3,'{}',$4) RETURNING id`, actorID, action, actorID, createdAt).Scan(&auditID); err != nil {
			t.Fatal(err)
		}
		return auditID
	}
	newestAuditID := insertAudit(firstUserID, "wallet.adjust", baseTime.Add(7*time.Minute))
	olderAuditID := insertAudit(firstUserID, "wallet.adjust", baseTime.Add(6*time.Minute))
	insertAudit(secondUserID, "invitation.create", baseTime.Add(5*time.Minute))

	auditFilter := postgres.AuditHistoryFilter{
		HistoryFilter: postgres.HistoryFilter{UserID: firstUserID, Limit: 1},
		Action:        "wallet.adjust",
		TargetType:    "user",
	}
	firstAudits, auditPage, err := store.ListAuditLogs(ctx, auditFilter)
	if err != nil {
		t.Fatal(err)
	}
	if len(firstAudits) != 1 || firstAudits[0].ID != newestAuditID || !auditPage.HasMore {
		t.Fatalf("unexpected first audit page: items=%+v page=%+v", firstAudits, auditPage)
	}
	auditFilter.Cursor = auditPage.NextCursor
	secondAudits, auditPage, err := store.ListAuditLogs(ctx, auditFilter)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondAudits) != 1 || secondAudits[0].ID != olderAuditID || auditPage.HasMore {
		t.Fatalf("unexpected second audit page: items=%+v page=%+v", secondAudits, auditPage)
	}
	auditTo := baseTime.Add(6*time.Minute + 30*time.Second)
	timeFilteredAudits, _, err := store.ListAuditLogs(ctx, postgres.AuditHistoryFilter{
		HistoryFilter: postgres.HistoryFilter{UserID: firstUserID, To: &auditTo, Limit: 20},
		Action:        "wallet.adjust",
	})
	if err != nil || len(timeFilteredAudits) != 1 || timeFilteredAudits[0].ID != olderAuditID {
		t.Fatalf("audit time filter mismatch: items=%+v err=%v", timeFilteredAudits, err)
	}
}
