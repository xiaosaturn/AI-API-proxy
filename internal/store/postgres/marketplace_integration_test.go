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
		if err := p.Production.Validate(); err != nil {
			t.Fatalf("invalid production plan for %s: %v", p.ID, err)
		}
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
	input := BriefInput{PickupDigest: "test-digest", ProductID: p.ID, Version: p.Version, SubmissionID: "30000000-0000-4000-8000-000000000001", Contact: "demo@test.local", Answers: map[string]string{"dish": "水果杯", "details": "芒果"}}
	photos := []BriefPhoto{{MIME: "image/png", Data: []byte("example")}}
	if _, err = s.SubmitBrief(ctx, input, photos, "test"); !errors.Is(err, ErrNoReceiver) {
		t.Fatalf("unconfigured checkout: %v", err)
	}
	if err = s.SetReceiver(ctx, u.ID, "测试商店", photos[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SubmitBrief(ctx, input, photos, "test"); !errors.Is(err, ErrNoModel) {
		t.Fatalf("missing production channel: %v", err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO openai_channels(name,api_key_ciphertext,key_hint,base_url)
        VALUES('test-channel','unused','unused','https://example.invalid/v1')`); err != nil {
		t.Fatal(err)
	}
	if ready, err := s.CheckoutAvailable(ctx, p.ID); err != nil || !ready {
		t.Fatalf("checkout blocked: %v", err)
	}
	id, err := s.SubmitBrief(ctx, input, photos, "test")
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := s.SubmitBrief(ctx, input, photos, "test")
	if err != nil || duplicate != id {
		t.Fatalf("duplicate %s: %v", duplicate, err)
	}
	second := input
	second.OwnerID = u.ID
	second.SubmissionID = "30000000-0000-4000-8000-000000000003"
	other, err := s.SubmitBrief(ctx, second, photos, "test")
	if err != nil {
		t.Fatal(err)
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
	// A job survives product removal and can only deliver once all outputs are present.
	guest := OrderAccess{Digest: input.PickupDigest}
	invalid := OrderAccess{Digest: "bad"}
	if _, err := s.OrderDetail(ctx, id, invalid); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unexpected read: %v", err)
	}
	checkBlocked := func() {
		t.Helper()
		if job, err := s.ClaimProduction(ctx, 4); err != nil || job.ID != "" {
			t.Fatalf("unpaid job claimed: %v", err)
		}
		if err := s.RetryProduction(ctx, id, u.ID); !errors.Is(err, ErrMarketConflict) {
			t.Fatalf("unpaid retry: %v", err)
		}
	}
	checkBlocked()
	if _, err = pool.Exec(ctx, "UPDATE marketplace_orders SET status='queued' WHERE id=$1", id); err == nil {
		t.Fatal("unpaid queue state allowed")
	}
	detail, err := s.OrderDetail(ctx, id, guest)
	if err != nil || detail.Status != "awaiting_payment" || detail.ReceiverID == "" || detail.PriceFen != old.PriceFen {
		t.Fatalf("checkout: %v", err)
	}
	if err = s.SetReceiver(ctx, u.ID, "新商店", photos[0]); err != nil {
		t.Fatal(err)
	}
	if updated, err := s.OrderDetail(ctx, id, guest); err != nil || updated.ReceiverID != "" || updated.Payee != detail.Payee {
		t.Fatalf("old checkout showed changed receiver: %v", err)
	}
	if err = s.ReportPayment(ctx, id, invalid, 0, "test"); err == nil {
		t.Fatal("bad guest reported payment")
	}
	if err = s.ReportPayment(ctx, other, guest, 0, "test"); err == nil {
		t.Fatal("account order writable by guest")
	}
	if err = s.ReportPayment(ctx, id, guest, 0, "14:30"); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateBrief(ctx, id, nil); err == nil {
		t.Fatal("deleted reviewing order")
	}
	checkBlocked()
	if err = s.ReviewPayment(ctx, id, u.ID, PaymentReview{Claim: 1, Decision: "return", Reason: "请补充付款时间"}); err != nil {
		t.Fatal(err)
	}
	checkBlocked()
	if err = s.ReportPayment(ctx, id, guest, 1, "14:31"); err != nil {
		t.Fatal(err)
	}
	confirm := PaymentReview{Claim: 1, Decision: "confirm", AmountFen: old.PriceFen, Transaction: "WX000000004321"}
	if err = s.ReviewPayment(ctx, id, u.ID, confirm); !errors.Is(err, ErrPaymentState) {
		t.Fatal("stale review")
	}
	confirm.Claim = 2
	confirm.AmountFen++
	if err = s.ReviewPayment(ctx, id, u.ID, confirm); err == nil {
		t.Fatal("incorrect price accepted")
	}
	checkBlocked()
	confirm.AmountFen--
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.ReviewPayment(ctx, id, u.ID, confirm) }()
	}
	a, bErr := <-results, <-results
	if !((a == nil && errors.Is(bErr, ErrPaymentState)) || (bErr == nil && errors.Is(a, ErrPaymentState))) {
		t.Fatalf("concurrent approval: %v %v", a, bErr)
	}
	if err = s.ReportPayment(ctx, other, OrderAccess{Owner: u.ID}, 0, "14:31"); err != nil {
		t.Fatal(err)
	}
	confirm.Claim = 1
	if err = s.ReviewPayment(ctx, other, u.ID, confirm); !errors.Is(err, ErrReceiptUsed) {
		t.Fatalf("reused receipt: %v", err)
	}
	if list, err := s.Briefs(ctx, 1, "payment_review", other[:8]); err != nil || len(list) != 1 || list[0].ID != other {
		t.Fatalf("filter: %v", err)
	}
	j, err := s.ClaimProduction(ctx, 4)
	if err != nil || j.ID != id || j.Position != 0 || j.Prompt != "水果杯" {
		t.Fatalf("bad claim: %v", err)
	}
	if other, err := s.ClaimProduction(ctx, 4); err != nil || other.ID != "" {
		t.Fatalf("claim repeated: %v", err)
	}
	result := OrderFile{Label: "示例", MIME: "image/png", Content: []byte("result")}
	if err := s.FinishProduction(ctx, j, "sample", result, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OrderFile(ctx, id, guest, 0); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("partial file exposed")
	}
	j, err = s.ClaimProduction(ctx, 4)
	if err != nil || j.Position != 1 {
		t.Fatal("did not advance")
	}
	if err = s.FinishProduction(ctx, j, "sample", OrderFile{}, "provider timeout"); err != nil {
		t.Fatal(err)
	}
	if err = s.RetryProduction(ctx, id, u.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.RetryProduction(ctx, id, u.ID); !errors.Is(err, ErrMarketConflict) {
		t.Fatal("duplicate retry")
	}
	retry, err := s.ClaimProduction(ctx, 4)
	if err != nil || retry.Position != 1 || retry.Attempt != 3 {
		t.Fatal("incorrect retry")
	}
	if err = s.FinishProduction(ctx, j, "sample", result, ""); !errors.Is(err, ErrMarketConflict) {
		t.Fatal("old worker overwrote retry")
	}
	if err = s.FinishProduction(ctx, retry, "sample", result, ""); err != nil {
		t.Fatal(err)
	}
	if limited, err := s.ClaimProduction(ctx, 3); err != nil || limited.ID != "" {
		t.Fatalf("daily limit: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE marketplace_orders SET available_at=now()"); err != nil {
		t.Fatal(err)
	}
	j, err = s.ClaimProduction(ctx, 4)
	if err != nil || j.Position != 2 {
		t.Fatal("final claim failed")
	}
	if err = s.FinishProduction(ctx, j, "sample", result, ""); err != nil {
		t.Fatal(err)
	}
	order, err := s.OrderDetail(ctx, id, guest)
	if err != nil || order.PaidAt == nil || order.ReceiptTail != "" || order.ClaimNote != "" || order.Status != "delivered" || len(order.Files) != 3 || order.Plan != nil || order.LastError != "" || order.Channel != "" {
		t.Fatalf("delivery failed: %v", err)
	}
	if _, err := s.OrderFile(ctx, id, invalid, 0); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("invalid guest code read file")
	}
	if f, err := s.OrderFile(ctx, id, guest, 2); err != nil || string(f.Content) != "result" {
		t.Fatal("download failed")
	}
	if _, err = pool.Exec(ctx, "UPDATE marketplace_briefs SET created_at=now()-interval '31 days'"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE marketplace_orders SET delivered_at=now()-interval '31 days' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if err = s.PurgeBriefs(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.OrderDetail(ctx, other, OrderAccess{Owner: u.ID}); err != nil {
		t.Fatalf("unresolved payment purged: %v", err)
	}
	if _, err = s.OrderDetail(ctx, id, guest); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("expired order still available")
	}
	if _, err = s.BriefImage(ctx, id, 0); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expired attachment: %v", err)
	}
}
