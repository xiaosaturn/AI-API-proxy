package postgres

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMarketLifecycle(t *testing.T) {
	dsn := os.Getenv("MARKETPLACE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MARKETPLACE_TEST_DATABASE_URL to an isolated PostgreSQL database")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("market_test_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err = pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	s := &Store{pool: pool}
	for range 2 {
		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	products, err := s.Products(ctx, false)
	if err != nil || len(products) != 12 {
		t.Fatalf("seeds %d: %v", len(products), err)
	}
	for _, p := range products {
		if err := p.Validate(); err != nil {
			t.Fatalf("%s: %v", p.ID, err)
		}
	}
	u, err := s.CreateBootstrapAdmin(ctx, "test@market.test", "test", "no-login")
	if err != nil {
		t.Fatal(err)
	}
	p := products[0]
	p.ID = "market-demo"
	p.Version = 0
	p.Template = "{{dish}}"
	p.Version, err = s.SaveProduct(ctx, u.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProduct(ctx, u.ID, p.ID, p.Version); !errors.Is(err, ErrMarketConflict) {
		t.Fatalf("published removal: %v", err)
	}
	input := BriefInput{ProductID: p.ID, Version: p.Version, SubmissionID: "30000000-0000-4000-8000-000000000001", Contact: "demo@test.local", Answers: map[string]string{"dish": "水果杯", "details": "芒果"}}
	photos := []BriefPhoto{{MIME: "image/png", Data: []byte("example")}}
	id, err := s.SubmitBrief(ctx, input, photos, "test")
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := s.SubmitBrief(ctx, input, photos, "test")
	if err != nil || duplicate != id {
		t.Fatalf("duplicate %s: %v", duplicate, err)
	}
	old := p
	p.Published = false
	p.Template = "新版 {{dish}}"
	p.Version, err = s.SaveProduct(ctx, u.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveProduct(ctx, u.ID, old); !errors.Is(err, ErrMarketConflict) {
		t.Fatalf("stale update: %v", err)
	}
	input.SubmissionID = "30000000-0000-4000-8000-000000000002"
	if _, err = s.SubmitBrief(ctx, input, photos, "test"); !errors.Is(err, ErrMarketConflict) {
		t.Fatalf("stale submission: %v", err)
	}
	input.Version = p.Version
	if _, err = s.SubmitBrief(ctx, input, photos, "test"); !errors.Is(err, ErrMarketConflict) {
		t.Fatalf("delisted submission: %v", err)
	}
	if err = s.DeleteProduct(ctx, u.ID, p.ID, p.Version); err != nil {
		t.Fatal(err)
	}
	b, err := s.Brief(ctx, id)
	if err != nil || b.Prompt != "水果杯" || b.Listing.Version != old.Version || b.Photos != 1 {
		t.Fatalf("snapshot changed: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE marketplace_briefs SET created_at=now()-interval '31 days'"); err != nil {
		t.Fatal(err)
	}
	if err = s.PurgeBriefs(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.BriefImage(ctx, id, 0); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expired attachment: %v", err)
	}
}
