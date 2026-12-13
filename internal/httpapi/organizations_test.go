package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/domain"
	"relay/internal/gateway"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

func TestEnterpriseIsolationAndBilling(t *testing.T) {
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
	exec := func(query string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, query, args...); must(err) }
	const secret = "enterprise-test-secret"
	cipher, err := security.NewCipher([]byte("0123456789abcdef0123456789abcdef"))
	must(err)
	hash, err := security.HashPassword("temporary-password-2026")
	must(err)
	var platform, personal string
	for _, role := range []string{"admin", "user"} {
		var id string
		must(pool.QueryRow(ctx, `INSERT INTO users(email,name,password_hash,role) VALUES($1,$2,$3,$2) RETURNING id`, role+"@example.invalid", role, hash).Scan(&id))
		exec(`INSERT INTO wallet_accounts(user_id,balance_microusd) VALUES($1,10000000)`, id)
		if role == "admin" {
			platform = id
		} else {
			personal = id
		}
	}
	material := func(raw string) postgres.APIKeyMaterial {
		encrypted, err := cipher.Encrypt(raw)
		must(err)
		return postgres.APIKeyMaterial{Digest: security.Digest(secret, raw), Prefix: "rly_live_test", Suffix: "tail", Ciphertext: encrypted}
	}
	create := func(name string) (domain.Organization, string) {
		t.Helper()
		o, e := store.CreateOrganization(ctx, platform, postgres.OrganizationCreate{Name: name, Email: name + "@example.invalid", AdminName: name, PasswordHash: hash, InitialCredit: 10_000_000, Key: material("rly_live_" + name)})
		must(e)
		u, e := store.FindAuthUser(ctx, name+"@example.invalid")
		must(e)
		if u.User.Role != "user" || u.User.Organization == nil || !u.User.MustChangePassword {
			t.Fatal("corporate admin identity incorrect")
		}
		return o, u.User.ID
	}
	org, admin := create("company-a")
	other, otherAdmin := create("company-b")
	server := &Server{cfg: config.Config{SessionHashSecret: secret, KeyHashSecret: secret, WebDistDir: t.TempDir()}, cipher: cipher, store: store, gateway: gateway.New(store, cipher, secret, time.Minute, nil, false)}
	handler := server.Router()
	session := func(uid string) {
		exec(`INSERT INTO sessions(user_id,token_digest,expires_at) VALUES($1,$2,now()+interval '1 hour') ON CONFLICT(token_digest) DO NOTHING`, uid, security.Digest(secret, uid))
	}
	call := func(method, path, uid string, body any, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
		if uid != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: uid})
		}
		if csrf {
			r.AddCookie(&http.Cookie{Name: csrfCookie, Value: "test-csrf"})
			r.Header.Set("X-CSRF-Token", "test-csrf")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	expect := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("HTTP %d want %d: %s", w.Code, status, w.Body.String())
		}
	}
	api := func(raw, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, u := range []string{platform, personal, admin, otherAdmin} {
		session(u)
	}

	t.Run("forced password and personal compatibility", func(t *testing.T) {
		expect(call("GET", "/api/me", admin, nil, false), 200)
		expect(call("GET", "/api/organization/summary", admin, nil, false), 403)
		expect(api("rly_live_company-a", "/v1/models"), 403)
		w := call("POST", "/api/auth/password", admin, map[string]string{"old_password": "temporary-password-2026", "new_password": "new-private-password-2026"}, true)
		if w.Code == 500 {
			t.Fatalf("password store diagnostic: %v", store.ChangeOwnPassword(ctx, admin, hash, hash))
		}
		expect(w, 204)
		expect(call("GET", "/api/me", admin, nil, false), 401)
		session(admin)
		expect(call("GET", "/api/organization/summary", admin, nil, false), 200)
		u, e := store.FindAuthUser(ctx, "user@example.invalid")
		must(e)
		if u.User.Organization != nil || u.User.MustChangePassword || u.User.BalanceMicrousd != 10_000_000 {
			t.Fatal("personal account changed")
		}
		_, e = store.CreateOrganization(ctx, platform, postgres.OrganizationCreate{Name: "cannot adopt", Email: "user@example.invalid", AdminName: "duplicate", PasswordHash: hash, Key: material("rly_live_duplicate")})
		if e == nil {
			t.Fatal("adopted personal account")
		}
	})
	// The second company's administrator independently completes first-login setup.
	must(store.ChangeOwnPassword(ctx, otherAdmin, hash, hash+"-test-only"))
	session(otherAdmin)
	var inviteID, inviteCode string
	t.Run("company invitations", func(t *testing.T) {
		expect(call("POST", "/api/organization/invitations", admin, map[string]any{"max_uses": 2}, false), 403)
		w := call("POST", "/api/organization/invitations", admin, map[string]any{"max_uses": 2, "note": "new employees"}, true)
		expect(w, 201)
		var v map[string]string
		must(json.Unmarshal(w.Body.Bytes(), &v))
		inviteID, inviteCode = v["id"], v["code"]
		expect(call("GET", "/api/organization/invitations/"+inviteID, otherAdmin, nil, false), 404)
	})
	employee, e := store.CreateUserWithInvite(ctx, security.Digest(secret, inviteCode), "employee@example.invalid", "employee", hash, material("rly_live_employee"))
	must(e)
	employee2, e := store.CreateUserWithInvite(ctx, security.Digest(secret, inviteCode), "employee2@example.invalid", "employee2", hash, material("rly_live_employee2"))
	must(e)
	for _, u := range []string{employee.ID, employee2.ID} {
		session(u)
	}
	key, e := store.GatewayKeyByDigest(ctx, security.Digest(secret, "rly_live_employee"))
	must(e)
	t.Run("permissions and zero initial cap", func(t *testing.T) {
		if employee.Organization == nil || employee.Organization.Role != "employee" || employee.Organization.AvailableMicrousd != 0 {
			t.Fatal("employee privilege defaults")
		}
		_, e = store.CreateUserWithInvite(ctx, security.Digest(secret, inviteCode), "overflow@example.invalid", "overflow", hash, material("rly_live_overflow"))
		if !errors.Is(e, postgres.ErrInvalidInvitation) {
			t.Fatalf("invite reuse: %v", e)
		}
		for _, u := range []string{personal, employee.ID, admin, otherAdmin} {
			expect(call("GET", "/api/admin/organizations", u, nil, false), 403)
			expect(call("POST", "/api/admin/usage/resolve-batch", u, map[string]any{}, true), 403)
		}
		expect(call("GET", "/api/organization/members", employee.ID, nil, false), 403)
		input := map[string]any{"status": "active", "spending_limit_microusd": 5_000_000, "model_allowlist": []string{"test-model"}}
		expect(call("PUT", "/api/organization/members/"+employee.ID, otherAdmin, input, true), 409)
		expect(call("PUT", "/api/organization/members/"+personal, admin, input, true), 409)
		expect(call("POST", "/api/organization/members/"+personal+"/password", admin, map[string]string{"password": "should-never-be-used"}, true), 404)
		_, e = store.ReserveRequest(ctx, employee.ID, key.ID, "test-model", "/v1/responses", 100)
		if !errors.Is(e, postgres.ErrEmployeeLimit) {
			t.Fatalf("zero cap: %v", e)
		}
		expect(call("PUT", "/api/organization/members/"+employee.ID, admin, input, true), 204)
		_, e = store.CreditUser(ctx, platform, employee.ID, 100, "wrong wallet")
		if !errors.Is(e, postgres.ErrOrganizationDenied) {
			t.Fatal("corporate individual credit accepted")
		}
	})
	reserve := func(amount int64) string {
		t.Helper()
		r, e := store.ReserveRequest(ctx, employee.ID, key.ID, "test-model", "/v1/responses", amount)
		must(e)
		return r.RequestID
	}
	check := func(balance, spent, held int64) {
		t.Helper()
		o, e := store.Organization(ctx, org.ID)
		must(e)
		m, e := store.OrganizationMemberForUser(ctx, employee.ID)
		must(e)
		if o.BalanceMicrousd != balance || m.SpentMicrousd != spent || m.ReservedMicrousd != held {
			t.Fatalf("accounting %d/%d/%d want %d/%d/%d", o.BalanceMicrousd, m.SpentMicrousd, m.ReservedMicrousd, balance, spent, held)
		}
		var personalBalance int64
		must(pool.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1`, personal).Scan(&personalBalance))
		if personalBalance != 10_000_000 {
			t.Fatal("personal wallet changed")
		}
	}
	t.Run("settlement refund reconciliation and log privacy", func(t *testing.T) {
		id := reserve(2_000_000)
		check(8_000_000, 0, 2_000_000)
		must(store.FinalizeRequest(ctx, id, domain.RequestSettlement{Usage: domain.Usage{InputTokens: 100, OutputTokens: 50}, TextCostMicrousd: 1_000_000, BillingSource: "token_usage"}, 10, "test"))
		must(store.FinalizeRequest(ctx, id, domain.RequestSettlement{TextCostMicrousd: 1_000_000, BillingSource: "token_usage"}, 10, "test"))
		check(9_000_000, 1_000_000, 0)
		id = reserve(2_000_000)
		must(store.FailRequest(ctx, id, "upstream_400", 10, false))
		check(9_000_000, 1_000_000, 0)
		id = reserve(2_000_000)
		must(store.FailRequest(ctx, id, "usage_missing", 10, true))
		check(7_000_000, 1_000_000, 2_000_000)
		must(store.CreateAPICallLog(ctx, domain.APICallLog{UserID: employee.ID, APIKeyID: key.ID, RequestID: id, Method: "POST", Endpoint: "/v1/responses", Model: "test-model", HTTPStatus: 502, Status: "failed", RequestBody: "private-company-prompt", ResponseBody: "private-company-answer"}))
		w := call("GET", "/api/organization/logs", admin, nil, false)
		expect(w, 200)
		if strings.Contains(w.Body.String(), "private-company") || strings.Contains(w.Body.String(), "request_body") {
			t.Fatal("company log exposed content")
		}
		w = call("GET", "/api/organization/logs", otherAdmin, nil, false)
		expect(w, 200)
		if strings.Contains(w.Body.String(), id) {
			t.Fatal("cross-company log leak")
		}
		d, e := store.RequestReviewDetail(ctx, id)
		must(e)
		if d.WalletBalanceMicrousd != 7_000_000 || d.Request.OrganizationID != org.ID {
			t.Fatal("review wrong payer")
		}
		expect(call("POST", "/api/admin/usage/"+id+"/resolve", admin, map[string]string{"action": "refund", "note": "cannot reconcile"}, true), 403)
		_, e = store.ResolveRequest(ctx, platform, id, domain.ReconciliationInput{Action: "refund", Note: "upstream failure confirmed"})
		must(e)
		check(9_000_000, 1_000_000, 0)
		_, e = store.ReserveRequest(ctx, employee.ID, key.ID, "forbidden-model", "/v1/responses", 100)
		if !errors.Is(e, postgres.ErrOrganizationDenied) {
			t.Fatal("model policy bypass")
		}
	})
	t.Run("concurrent cap admission and disabled existing key", func(t *testing.T) {
		var count atomic.Int32
		var wg sync.WaitGroup
		ids := make(chan string, 10)
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, e := store.ReserveRequest(ctx, employee.ID, key.ID, "test-model", "/v1/responses", 1_000_000)
				if e == nil {
					count.Add(1)
					ids <- r.RequestID
				} else if !errors.Is(e, postgres.ErrEmployeeLimit) {
					t.Errorf("concurrent reserve: %v", e)
				}
			}()
		}
		wg.Wait()
		close(ids)
		if count.Load() != 4 {
			t.Fatalf("cap allowed %d instead of 4", count.Load())
		}
		check(5_000_000, 1_000_000, 4_000_000)
		must(store.UpdateOrganizationMember(ctx, org.ID, admin, employee.ID, "disabled", "disabled by admin", 5_000_000, []string{"test-model"}))
		expect(api("rly_live_employee", "/v1/models"), 403)
		expect(call("GET", "/api/me", employee.ID, nil, false), 200)
		for id := range ids {
			must(store.FailRequest(ctx, id, "upstream_400", 10, false))
		}
		check(9_000_000, 1_000_000, 0)
		must(store.UpdateOrganizationMember(ctx, org.ID, admin, employee.ID, "active", "restored", 5_000_000, nil))
	})
	t.Run("enterprise transaction rollback and independent pricing", func(t *testing.T) {
		id := reserve(1_000_000)
		exec(`ALTER TABLE organization_ledger ADD CONSTRAINT fixture_reject_settle CHECK(kind <> 'settle') NOT VALID`)
		e := store.FinalizeRequest(ctx, id, domain.RequestSettlement{TextCostMicrousd: 100_000, BillingSource: "token_usage"}, 10, "test")
		if e == nil {
			t.Fatal("expected forced ledger error")
		}
		check(8_000_000, 1_000_000, 1_000_000)
		exec(`ALTER TABLE organization_ledger DROP CONSTRAINT fixture_reject_settle`)
		must(store.FailRequest(ctx, id, "upstream_400", 10, false))
		check(9_000_000, 1_000_000, 0)
		_, e = store.CreditOrganization(ctx, platform, org.ID, -8_900_000, "test decrease")
		must(e)
		_, e = store.ReserveRequest(ctx, employee.ID, key.ID, "test-model", "/v1/responses", 200_000)
		if !errors.Is(e, postgres.ErrInsufficientBalance) {
			t.Fatalf("company wallet limit: %v", e)
		}
		_, e = store.CreditOrganization(ctx, platform, org.ID, 8_900_000, "test restore")
		must(e)
		price := domain.ModelPrice{Model: "test-model", PriceType: "text", InputPerMillionMicrousd: 1_000_000, CachedInputPerMillionMicrousd: 100_000, OutputPerMillionMicrousd: 2_000_000, MultiplierPPM: 750_000, Active: true}
		_, e = store.CreateModelPrice(ctx, price)
		must(e)
		_, e = store.CreateUserPriceOverride(ctx, domain.UserPriceOverride{UserID: personal, Model: "test-model", PriceType: "text", MultiplierPPM: 500_000}, platform)
		must(e)
		p, e := store.EffectiveModelPrice(ctx, employee.ID, "test-model")
		must(e)
		if p.MultiplierPPM != 750_000 {
			t.Fatal("company platform price fallback incorrect")
		}
		mult := int64(375_000)
		must(store.UpdateOrganization(ctx, platform, org.ID, org.Name, "", "active", &mult, nil))
		p, e = store.EffectiveModelPrice(ctx, employee.ID, "test-model")
		must(e)
		if p.MultiplierPPM != 375_000 {
			t.Fatal("company price incorrect")
		}
		p, e = store.EffectiveModelPrice(ctx, personal, "test-model")
		must(e)
		if p.MultiplierPPM != 500_000 {
			t.Fatal("personal override changed")
		}
	})
	t.Run("password reset revokes session and key use until changed", func(t *testing.T) {
		expect(call("POST", "/api/organization/members/"+employee.ID+"/password", admin, map[string]string{"password": "reset-password-2026"}, true), 204)
		expect(call("GET", "/api/me", employee.ID, nil, false), 401)
		expect(api("rly_live_employee", "/v1/models"), 403)
		session(employee.ID)
		expect(call("GET", "/api/me", employee.ID, nil, false), 200)
		expect(call("POST", "/api/auth/password", employee.ID, map[string]string{"old_password": "reset-password-2026", "new_password": "my-private-password-2026"}, true), 204)
		expect(api("rly_live_employee", "/v1/models"), 200)
	})
	t.Run("all tenant collections and platform appointment", func(t *testing.T) {
		for _, collection := range []string{"summary", "members", "invitations", "usage", "logs", "ledger", "audit"} {
			expect(call("GET", "/api/organization/"+collection, admin, nil, false), 200)
			expect(call("GET", "/api/admin/organizations/"+org.ID+"/"+collection, platform, nil, false), 200)
		}
		expect(call("POST", "/api/admin/organizations/"+org.ID+"/administrator", platform, map[string]string{"user_id": otherAdmin}, true), 404)
		expect(call("POST", "/api/admin/organizations/"+org.ID+"/administrator", platform, map[string]string{"user_id": employee2.ID}, true), 204)
		expect(call("GET", "/api/organization/members", admin, nil, false), 403)
		expect(call("GET", "/api/organization/members", employee2.ID, nil, false), 200)
		must(store.UpdateOrganization(ctx, platform, org.ID, org.Name, "", "disabled", nil, nil))
		expect(api("rly_live_employee", "/v1/models"), 403)
		unchanged, e := store.Organization(ctx, other.ID)
		must(e)
		if unchanged.BalanceMicrousd != 10_000_000 {
			t.Fatal("other company wallet changed")
		}
	})
	t.Run("tenant identity immutable and row security", func(t *testing.T) {
		if _, e := pool.Exec(ctx, `UPDATE users SET organization_id=$1 WHERE id=$2`, org.ID, personal); e == nil {
			t.Fatal("personal identity reassigned")
		}
		var bypass bool
		must(pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname=current_user`).Scan(&bypass))
		tx, e := pool.Begin(ctx)
		must(e)
		defer tx.Rollback(ctx)
		_, e = tx.Exec(ctx, `SELECT set_config('relay.organization_id',$1,true),set_config('relay.platform_scope','off',true)`, org.ID)
		must(e)
		if bypass {
			// Transaction-local built-in read role: no new roles/grants or application data changes.
			_, e = tx.Exec(ctx, `SET LOCAL ROLE pg_read_all_data`)
			must(e)
			t.Log("runtime role bypasses RLS; validating read isolation under pg_read_all_data")
		}
		var count int
		must(tx.QueryRow(ctx, `SELECT count(*) FROM organization_members WHERE organization_id=$1`, other.ID).Scan(&count))
		if count != 0 {
			t.Fatal("RLS cross tenant leak")
		}
		must(tx.QueryRow(ctx, `SELECT count(*) FROM organization_members WHERE organization_id=$1`, org.ID).Scan(&count))
		if count != 3 {
			t.Fatalf("RLS own members count=%d", count)
		}
	})
	t.Run("personal registration and key billing remain independent", func(t *testing.T) {
		must(store.CreateBootstrapInvite(ctx, "personal-invite-digest", "fixture-cipher", "personal registration", platform))
		u, e := store.CreateUserWithInvite(ctx, "personal-invite-digest", "new-personal@example.invalid", "new personal", hash, material("rly_live_new_personal"))
		must(e)
		if u.Organization != nil || u.OrganizationID != "" {
			t.Fatal("personal registration assigned enterprise")
		}
		if u.BalanceMicrousd != 10_000_000 {
			t.Fatalf("unexpected default registration bonus: %d", u.BalanceMicrousd)
		}
		_, e = store.CreditUser(ctx, platform, u.ID, 3_000_000, "personal allowance")
		must(e)
		k, e := store.GatewayKeyByDigest(ctx, security.Digest(secret, "rly_live_new_personal"))
		must(e)
		if k.OrganizationID != "" {
			t.Fatal("personal key assigned enterprise")
		}
		r, e := store.ReserveRequest(ctx, u.ID, k.ID, "test-model", "/v1/responses", 1_000_000)
		must(e)
		must(store.FinalizeRequest(ctx, r.RequestID, domain.RequestSettlement{TextCostMicrousd: 100_000, BillingSource: "token_usage"}, 10, "personal-test"))
		who, e := store.FindAuthUser(ctx, u.Email)
		must(e)
		if who.BalanceMicrousd != u.BalanceMicrousd+2_900_000 {
			t.Fatal("personal billing changed")
		}
		check(9_000_000, 1_000_000, 0)
	})
}
