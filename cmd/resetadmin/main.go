package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/security"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "reset administrator password:", err)
		os.Exit(1)
	}
	fmt.Println("administrator password reset; existing sessions revoked")
}

func run() error {
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	email := strings.ToLower(strings.TrimSpace(os.Getenv("RESET_ADMIN_EMAIL")))
	password := os.Getenv("RESET_ADMIN_PASSWORD")
	if databaseURL == "" || email == "" || password == "" {
		return errors.New("DATABASE_URL, RESET_ADMIN_EMAIL and RESET_ADMIN_PASSWORD are required")
	}

	passwordHash, err := security.HashPassword(password)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var userID string
	err = tx.QueryRow(ctx, `
		UPDATE users
		SET password_hash=$1, updated_at=now()
		WHERE lower(email)=lower($2) AND role='admin' AND status='active'
		RETURNING id::text`, passwordHash, email).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("active administrator not found")
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
