package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"relay/internal/domain"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

func TestReferralAccounting(t *testing.T) {
	url, pool := testutil.Postgres(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, sql, args...); must(err) }
	scalar := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		must(pool.QueryRow(ctx, sql, args...).Scan(&n))
		return n
	}
	// This fixture starts with legacy wallet funds and no funding lots.
	// Disable the signup bonus before creating users in this isolated schema.
	exec(`UPDATE referral_settings SET registration_bonus_microusd=0 WHERE singleton`)
	admin, err := store.CreateBootstrapAdmin(ctx, "admin@example.invalid", "Admin", "test")
	must(err)
	must(store.CreateBootstrapInvite(ctx, "legacy-code", "legacy-code", "legacy note", admin.ID))
	signup := func(code, email string) (domain.User, error) {
		return store.CreateUserWithInvite(ctx, code, email, email, "test", postgres.APIKeyMaterial{Digest: "key-" + email, Prefix: "test", Suffix: "tail", Ciphertext: "test"})
	}
	parent, err := signup("legacy-code", "parent@example.invalid")
	must(err)
	must(store.CreateReferralInvitation(ctx, parent.ID, "personal-code", "encrypted"))
	must(store.CreateReferralInvitation(ctx, parent.ID, "ignored-code", "ignored"))
	inv, err := store.ReferralInvitation(ctx, parent.ID)
	must(err)
	if inv.Ciphertext != "encrypted" || inv.MaxUses != 5 {
		t.Fatalf("idempotent code: %+v", inv)
	}
	child, err := signup("personal-code", "child@example.invalid")
	must(err)
	if child.Note != "" {
		t.Fatal("referral leaked invitation note")
	}
	if scalar(`SELECT count(*) FROM referral_relations WHERE referred_user_id=$1 AND referrer_user_id=$2`, child.ID, parent.ID) != 1 {
		t.Fatal("missing attribution")
	}
	if scalar(`SELECT count(*) FROM referral_relations WHERE referred_user_id=$1`, parent.ID) != 0 {
		t.Fatal("legacy signup attributed")
	}
	exec(`UPDATE wallet_accounts SET balance_microusd=1000000, referral_funding_initialized=false WHERE user_id=$1`, child.ID)
	_, err = store.CreditUser(ctx, admin.ID, child.ID, 1000000, "not paid")
	must(err)
	recharge := postgres.ReferralRecharge{Email: child.Email, PaymentReference: "real-payment-1", PaidCNYFen: 15000, PaidMicrousd: 20000000, BonusMicrousd: 2000000}
	rid, err := store.CreateReferralRecharge(ctx, admin.ID, recharge)
	must(err)
	if _, err = store.CreateReferralRecharge(ctx, admin.ID, recharge); err == nil {
		t.Fatal("duplicate payment credited")
	}
	if scalar(`SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1`, child.ID) != 24000000 {
		t.Fatal("wrong recharge balance")
	}
	var key string
	must(pool.QueryRow(ctx, `SELECT id FROM api_keys WHERE user_id=$1`, child.ID).Scan(&key))
	reserve := func(amount int64) string {
		t.Helper()
		v, err := store.ReserveRequest(ctx, child.ID, key, "test", "/v1/responses", amount)
		must(err)
		return v.RequestID
	}
	settle := func(id string, cost int64) {
		t.Helper()
		must(store.FinalizeRequest(ctx, id, domain.RequestSettlement{TextCostMicrousd: cost, BillingSource: "token_usage"}, 10, "upstream"))
	}
	count := func() int64 {
		return scalar(`SELECT count(*) FROM referral_commissions WHERE referrer_user_id=$1`, parent.ID)
	}
	settle(reserve(2000000), 2000000)
	if count() != 0 {
		t.Fatal("legacy/adjustment created reward")
	}
	first := reserve(5000000)
	settle(first, 2000000)
	settle(first, 2000000)
	if count() != 1 || scalar(`SELECT reward_cny_micros FROM referral_commissions WHERE request_id=$1`, first) != 750000 {
		t.Fatal("wrong reward or duplicate settlement")
	}
	pending := reserve(1000000)
	must(store.FailRequest(ctx, pending, "usage_missing", 0, true))
	if count() != 1 {
		t.Fatal("pending request earned")
	}
	cost, zero := int64(1000000), int64(0)
	_, err = store.ResolveRequest(ctx, admin.ID, pending, domain.ReconciliationInput{Action: "settle", Note: "confirmed payment", Settlement: &domain.ReconciliationSettlement{TextCostMicrousd: &cost, ImageCostMicrousd: &zero}})
	must(err)
	if count() != 2 {
		t.Fatal("manual settlement missed reward")
	}
	failed := reserve(1000000)
	must(store.FailRequest(ctx, failed, "upstream_400", 0, false))
	if count() != 2 {
		t.Fatal("failed request earned")
	}
	if _, err = store.ExchangeReferralReward(ctx, parent.ID, "waiting-key"); !errors.Is(err, postgres.ErrReferralReward) {
		t.Fatalf("hold bypass: %v", err)
	}
	exec(`UPDATE referral_commissions SET available_at=now()-interval '1 second' WHERE referrer_user_id=$1`, parent.ID)
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.ExchangeReferralReward(ctx, parent.ID, "same-exchange-key")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		must(err)
	}
	if scalar(`SELECT count(*) FROM referral_exchanges WHERE user_id=$1`, parent.ID) != 1 || scalar(`SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1`, parent.ID) != 150000 {
		t.Fatal("concurrent exchange duplicated/wrong credit")
	}
	if scalar(`SELECT paid_cny_micros FROM wallet_funding_lots WHERE user_id=$1 AND source='reward'`, parent.ID) != 0 {
		t.Fatal("reward counted as principal")
	}
	var commissionID string
	must(pool.QueryRow(ctx, `SELECT id FROM referral_commissions WHERE request_id=$1`, first).Scan(&commissionID))
	if err = store.RevokeReferralCommission(ctx, admin.ID, commissionID, "bad actor"); !errors.Is(err, postgres.ErrReferralRedeemed) {
		t.Fatal("redeemed commission revoked")
	}
	if err = store.RefundReferralRecharge(ctx, admin.ID, rid, "refund"); !errors.Is(err, postgres.ErrReferralRefund) {
		t.Fatalf("consumed recharge refunded %v", err)
	}
	recharge.PaymentReference = "real-payment-2"
	rid2, err := store.CreateReferralRecharge(ctx, admin.ID, recharge)
	must(err)
	must(store.RefundReferralRecharge(ctx, admin.ID, rid2, "offline payment returned"))
	if err = store.RefundReferralRecharge(ctx, admin.ID, rid2, "again"); !errors.Is(err, postgres.ErrReferralRefund) {
		t.Fatal("duplicate refund")
	}
	// Remaining paid capital and then gifted capital are consumed FIFO.
	settle(reserve(17000000), 17000000)
	before := count()
	settle(reserve(2000000), 2000000)
	if count() != before {
		t.Fatal("gift generated reward")
	}
	if scalar(`SELECT COALESCE(sum(remaining_microusd),0) FROM wallet_funding_lots WHERE user_id=$1`, child.ID) != 0 {
		t.Fatal("funding not conserved")
	}
	// Verify every SQL list, pagination and per-user privacy contract.
	for _, kind := range []string{"relations", "commissions", "exchanges", "invitations", "recharges"} {
		page, err := store.ReferralList(ctx, postgres.ReferralFilter{Kind: kind, Page: 1, PageSize: 1})
		must(err)
		var rows []map[string]any
		must(json.Unmarshal(page.Items, &rows))
		if len(rows) > 1 || page.Total < 1 {
			t.Fatalf("bad pagination %s %+v", kind, page)
		}
	}
	personal, err := store.ReferralList(ctx, postgres.ReferralFilter{Kind: "commissions", Owner: parent.ID, Page: 1, PageSize: 20})
	must(err)
	if strings.Contains(string(personal.Items), child.Email) || strings.Contains(string(personal.Items), "request_id") || strings.Contains(string(personal.Items), "paid_cny_micros") {
		t.Fatalf("privacy leak: %s", personal.Items)
	}
	if _, err = store.ReferralList(ctx, postgres.ReferralFilter{Kind: "recharges", Owner: parent.ID, Page: 1, PageSize: 20}); !errors.Is(err, postgres.ErrReferralDenied) {
		t.Fatal("private recharge exposed")
	}
	must(store.UpdateReferralInvitation(ctx, admin.ID, parent.ID, 2, true))
	results = make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := signup("personal-code", fmt.Sprintf("quota%d@example.invalid", i))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, postgres.ErrInvalidInvitation) {
			t.Fatalf("concurrent signup: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("quota oversubscribed: %d", wins)
	}
	must(store.UpdateReferralInvitation(ctx, admin.ID, parent.ID, 5, false))
	if _, err = signup("personal-code", "revoked@example.invalid"); !errors.Is(err, postgres.ErrInvalidInvitation) {
		t.Fatal("revoked code accepted")
	}
	must(store.CreateReferralInvitation(ctx, child.ID, "child-invite", "encrypted"))
	rules, err := store.ReferralSettings(ctx)
	must(err)
	rules.Enabled = false
	must(store.UpdateReferralSettings(ctx, admin.ID, rules))
	if _, err = signup("child-invite", "paused@example.invalid"); !errors.Is(err, postgres.ErrInvalidInvitation) {
		t.Fatal("paused signup accepted")
	}
	if _, err = signup("legacy-code", "legacy-still-works@example.invalid"); err != nil {
		t.Fatalf("legacy signup affected: %v", err)
	}
	if err = store.CreateReferralInvitation(ctx, admin.ID, "admin-ref", "cipher"); !errors.Is(err, postgres.ErrReferralDenied) {
		t.Fatal("admin participated")
	}
}
