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

func TestResetUserPasswordRevokesSessionsAndAudits(t *testing.T) {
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
	createUser := func(label, role string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO users(email,name,password_hash,role)
			VALUES($1,$2,'old-hash',$3) RETURNING id`,
			fmt.Sprintf("password-reset-%s-%d@example.invalid", label, marker), label, role).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	actorID := createUser("actor", "admin")
	targetID := createUser("target", "user")
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_user_id=$1 OR target_id=$2`, actorID, targetID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=ANY($1::uuid[])`, []string{actorID, targetID})
	}()

	for index := 0; index < 2; index++ {
		if _, err := pool.Exec(ctx, `INSERT INTO sessions(user_id,token_digest,expires_at) VALUES($1,$2,$3)`,
			targetID, fmt.Sprintf("password-reset-%d-%d", marker, index), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	revoked, err := store.ResetUserPassword(ctx, actorID, targetID, "new-hash")
	if err != nil {
		t.Fatal(err)
	}
	if revoked != 2 {
		t.Fatalf("expected two revoked sessions, got %d", revoked)
	}
	var passwordHash string
	var sessionCount, auditCount int
	if err := pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1`, targetID).Scan(&passwordHash); err != nil {
		t.Fatal(err)
	}
	if passwordHash != "new-hash" {
		t.Fatalf("password hash was not updated: %q", passwordHash)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id=$1`, targetID).Scan(&sessionCount); err != nil {
		t.Fatal(err)
	}
	if sessionCount != 0 {
		t.Fatalf("expected no remaining sessions, got %d", sessionCount)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_logs
		WHERE actor_user_id=$1 AND action='user.password_reset' AND target_type='user' AND target_id=$2
		  AND metadata->>'sessions_revoked'='2'`, actorID, targetID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("expected one password reset audit record, got %d", auditCount)
	}
	if _, err := store.ResetUserPassword(ctx, actorID, "not-a-user-id", "unused"); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("expected invalid target to return ErrNotFound, got %v", err)
	}
}
