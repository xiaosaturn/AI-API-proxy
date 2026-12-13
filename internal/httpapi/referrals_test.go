package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/gateway"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

func TestReferralHTTPWorkflow(t *testing.T) {
	db, pool := testutil.Postgres(t)
	ctx := context.Background()
	s, err := postgres.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Migrate(ctx))
	const secret = "referral-http-test"
	cipher, err := security.NewCipher([]byte("0123456789abcdef0123456789abcdef"))
	must(err)
	server := &Server{cfg: config.Config{SessionHashSecret: secret, KeyHashSecret: secret, SessionTTL: time.Hour, WebDistDir: t.TempDir()}, store: s, cipher: cipher, gateway: gateway.New(s, cipher, secret, time.Minute, nil, false)}
	handler := server.Router()
	ids := map[string]string{}
	for _, role := range []string{"admin", "user", "other", "disabled"} {
		dbrole, status := "user", "active"
		if role == "admin" {
			dbrole = "admin"
		}
		if role == "disabled" {
			status = "disabled"
		}
		var uid string
		must(pool.QueryRow(ctx, `INSERT INTO users(email,name,password_hash,role,status) VALUES($1,$1,'test',$2,$3) RETURNING id`, role+"@example.invalid", dbrole, status).Scan(&uid))
		ids[role] = uid
		_, err = pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id) VALUES($1)`, uid)
		must(err)
		_, err = pool.Exec(ctx, `INSERT INTO sessions(user_id,token_digest,expires_at) VALUES($1,$2,now()+interval '1 hour')`, uid, security.Digest(secret, role))
		must(err)
	}
	call := func(method, path, role, body string, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if role != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: role})
		}
		if csrf {
			req.AddCookie(&http.Cookie{Name: csrfCookie, Value: "csrf"})
			req.Header.Set("X-CSRF-Token", "csrf")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	expect := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("HTTP %d want %d: %s", w.Code, status, w.Body.String())
		}
	}
	for _, check := range []struct {
		method, path, role, body string
		csrf                     bool
		status                   int
	}{
		{"GET", "/api/referrals", "", "", false, 401},
		{"GET", "/api/referrals", "disabled", "", false, 403},
		{"GET", "/api/referrals", "admin", "", false, 403},
		{"GET", "/api/referrals", "user", "", false, 200},
		{"GET", "/api/referrals/relations?page=0", "user", "", false, 400},
		{"GET", "/api/referrals/relations?from=bad-date", "user", "", false, 400},
		{"GET", "/api/referrals/recharges", "user", "", false, 403},
		{"GET", "/api/referrals/invitations", "user", "", false, 403},
		{"GET", "/api/admin/referrals", "user", "", false, 403},
		{"POST", "/api/admin/referrals/recharges", "user", `{}`, true, 403},
		{"POST", "/api/referrals/invitation", "user", `{}`, false, 403},
		{"POST", "/api/referrals/exchange", "user", `{}`, true, 400},
		{"POST", "/api/admin/referrals/recharges", "admin", `{}`, false, 403},
		{"POST", "/api/admin/referrals/recharges", "admin", `{}`, true, 400},
		{"PUT", "/api/admin/referrals/settings", "admin", `{"rate_ppm":-1}`, true, 400},
		{"GET", "/api/admin/referrals", "admin", "", false, 200},
	} {
		expect(call(check.method, check.path, check.role, check.body, check.csrf), check.status)
	}
	w := call("POST", "/api/referrals/invitation", "user", `{}`, true)
	expect(w, 200)
	var overview struct {
		Invitation struct {
			Code string `json:"code"`
		} `json:"invitation"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &overview))
	if !strings.HasPrefix(overview.Invitation.Code, "ref_invite_") {
		t.Fatal("missing recoverable code")
	}
	expect(call("POST", "/api/auth/register", "", `{"invite_code":"`+overview.Invitation.Code+`","email":"joined@example.invalid","name":"new user","password":"long-test-password"}`, false), 201)
	w = call("GET", "/api/referrals/relations", "user", "", false)
	expect(w, 200)
	if strings.Contains(w.Body.String(), "joined@example.invalid") || !strings.Contains(w.Body.String(), "j***@example.invalid") {
		t.Fatal("user privacy masking failed")
	}
	w = call("GET", "/api/referrals/relations", "other", "", false)
	expect(w, 200)
	if !strings.Contains(w.Body.String(), `"total":0`) {
		t.Fatal("cross user data exposed")
	}
	expect(call("PUT", "/api/admin/referrals/invitations/"+ids["user"], "admin", `{"max_uses":10,"enabled":true}`, true), 200)
	body := `{"email":"joined@example.invalid","payment_reference":"payment-http","paid_cny_fen":10000,"paid_microusd":10000000,"bonus_microusd":1000000}`
	w = call("POST", "/api/admin/referrals/recharges", "admin", body, true)
	expect(w, 201)
	expect(call("POST", "/api/admin/referrals/recharges", "admin", body, true), 409)
	var created map[string]string
	must(json.Unmarshal(w.Body.Bytes(), &created))
	expect(call("POST", "/api/admin/referrals/recharges/"+created["id"]+"/revoke", "admin", `{"note":"offline refund confirmed"}`, true), 200)
	expect(call("GET", "/api/admin/referrals/recharges?search=joined&status=refunded&page_size=1", "admin", "", false), 200)
	// Creating an organization member must not grant referral privileges.
	org, err := s.CreateOrganization(ctx, ids["admin"], postgres.OrganizationCreate{Name: "test group", Email: "group@example.invalid", AdminName: "group admin", PasswordHash: "test", Key: postgres.APIKeyMaterial{Digest: "org-key", Prefix: "test", Suffix: "test", Ciphertext: "test"}})
	must(err)
	_ = org
	auth, err := s.FindAuthUser(ctx, "group@example.invalid")
	must(err)
	_, err = pool.Exec(ctx, `UPDATE users SET must_change_password=false WHERE id=$1`, auth.User.ID)
	must(err)
	_, err = pool.Exec(ctx, `INSERT INTO sessions(user_id,token_digest,expires_at) VALUES($1,$2,now()+interval '1 hour')`, auth.User.ID, security.Digest(secret, "org"))
	must(err)
	expect(call("GET", "/api/referrals", "org", "", false), 403)
}
