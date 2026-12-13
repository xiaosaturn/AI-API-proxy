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
	"relay/internal/domain"
	"relay/internal/gateway"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

func TestReconciliationHTTPAuthorizationAndWorkflow(t *testing.T) {
	dbURL, pool := testutil.Postgres(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const secret = "review-test-session-secret"
	var adminID, userID, keyID string
	for _, role := range []string{"admin", "user"} {
		var uid string
		if err := pool.QueryRow(ctx, `INSERT INTO users(email,name,password_hash,role) VALUES($1,$2,'test',$2) RETURNING id`, role+"@example.invalid", role).Scan(&uid); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO wallet_accounts(user_id,balance_microusd) VALUES($1,10000000)`, uid); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO sessions(user_id,token_digest,expires_at) VALUES($1,$2,now()+interval '1 hour')`, uid, security.Digest(secret, role+"-token")); err != nil {
			t.Fatal(err)
		}
		if role == "admin" {
			adminID = uid
		} else {
			userID = uid
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix) VALUES($1,'review key','review-http-key','test','tail') RETURNING id`, userID).Scan(&keyID); err != nil {
		t.Fatal(err)
	}
	reservation, err := store.ReserveRequest(ctx, userID, keyID, "http-review-model", "/v1/responses", 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FailRequest(ctx, reservation.RequestID, "usage_missing", 900, true); err != nil {
		t.Fatal(err)
	}
	server := &Server{cfg: config.Config{SessionHashSecret: secret, WebDistDir: t.TempDir()}, store: store, gateway: gateway.New(store, nil, "unused", time.Minute, nil, false)}
	handler := server.Router()
	detailPath := "/api/admin/usage/" + reservation.RequestID
	resolvePath := detailPath + "/resolve"
	call := func(method, path, role, body string, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if role != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: role + "-token"})
		}
		if csrf {
			r.AddCookie(&http.Cookie{Name: csrfCookie, Value: "test-csrf"})
			r.Header.Set("X-CSRF-Token", "test-csrf")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	checks := []struct {
		name, method, path, role, body string
		csrf                           bool
		want                           int
	}{
		{"no login detail", "GET", detailPath, "", "", false, 401},
		{"no login write", "POST", resolvePath, "", `{"action":"refund","note":"test"}`, true, 401},
		{"user detail forbidden", "GET", detailPath, "user", "", false, 403},
		{"user write forbidden", "POST", resolvePath, "user", `{"action":"refund","note":"test"}`, true, 403},
		{"csrf required", "POST", resolvePath, "admin", `{"action":"refund","note":"test"}`, false, 403},
		{"bad ID", "GET", "/api/admin/usage/not-a-uuid", "admin", "", false, 400},
		{"not found", "GET", "/api/admin/usage/00000000-0000-0000-0000-000000000001", "admin", "", false, 404},
		{"missing note", "POST", resolvePath, "admin", `{"action":"refund"}`, true, 400},
		{"missing explicit price", "POST", resolvePath, "admin", `{"action":"settle","note":"test","settlement":{}}`, true, 400},
		{"invalid fractional microdollars", "POST", resolvePath, "admin", `{"action":"settle","note":"test","settlement":{"text_cost_microusd":1.1,"image_cost_microusd":0}}`, true, 400},
		{"admin detail", "GET", detailPath, "admin", "", false, 200},
		{"note", "POST", resolvePath, "admin", `{"action":"note","note":"awaiting upstream evidence"}`, true, 200},
		{"refund", "POST", resolvePath, "admin", `{"action":"refund","note":"upstream confirmed failed"}`, true, 200},
		{"duplicate", "POST", resolvePath, "admin", `{"action":"refund","note":"retry"}`, true, 409},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			w := call(check.method, check.path, check.role, check.body, check.csrf)
			if w.Code != check.want {
				t.Fatalf("status=%d want=%d body=%s", w.Code, check.want, w.Body.String())
			}
		})
	}
	w := call("GET", detailPath, "admin", "", false)
	var detail postgres.RequestReviewDetail
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Request.Status != "failed" || detail.WalletBalanceMicrousd != 10_000_000 || len(detail.History) != 2 || detail.History[0].ActorUserID != adminID {
		t.Fatalf("wrong final review: %+v", detail)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("sensitive review detail must not be cached")
	}

	t.Run("batch authorization preview and partial results", func(t *testing.T) {
		newRequest := func() string {
			t.Helper()
			r, err := store.ReserveRequest(ctx, userID, keyID, "batch-model", "/v1/responses", 100_000)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.FailRequest(ctx, r.RequestID, "usage_missing", 50, true); err != nil {
				t.Fatal(err)
			}
			return r.RequestID
		}
		post := func(path string, value any) *httptest.ResponseRecorder {
			t.Helper()
			body, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			return call("POST", "/api/admin/usage/"+path, "admin", string(body), true)
		}
		a, b := newRequest(), newRequest()
		for _, path := range []string{"review-batch", "resolve-batch"} {
			for _, auth := range []struct {
				role   string
				csrf   bool
				status int
			}{{"", true, 401}, {"user", true, 403}, {"admin", false, 403}} {
				w := call("POST", "/api/admin/usage/"+path, auth.role, `{}`, auth.csrf)
				if w.Code != auth.status {
					t.Fatalf("%s auth status=%d want=%d", path, w.Code, auth.status)
				}
			}
		}
		w := post("review-batch", postgres.BatchReviewSelection{UserID: userID})
		var preview postgres.BatchReviewPreview
		if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || w.Code != 200 || len(preview.Items) != 2 || preview.TotalCount != 2 || preview.Items[0].Request.UserName != "user" || preview.Items[0].WalletBalanceMicrousd != 9_800_000 {
			t.Fatalf("user preview failed status=%d body=%s err=%v", w.Code, w.Body.String(), err)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("batch preview must not cache")
		}
		input := postgres.BatchReconciliationInput{Action: "refund", Note: "batch upstream failures verified", UserID: userID, Items: []postgres.BatchReconciliationItem{{RequestID: a}, {RequestID: b}}}
		invalid := input
		invalid.Items = []postgres.BatchReconciliationItem{{RequestID: a}, {RequestID: strings.ToUpper(a)}}
		if w := post("resolve-batch", invalid); w.Code != 400 {
			t.Fatalf("duplicate IDs accepted: %s", w.Body.String())
		}
		invalid.Items = input.Items
		invalid.Action = "settle"
		if w := post("resolve-batch", invalid); w.Code != 400 {
			t.Fatalf("missing prices accepted: %s", w.Body.String())
		}
		invalid.Action, invalid.UserID = "refund", adminID
		w = post("resolve-batch", invalid)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"user_mismatch"`) || !strings.Contains(w.Body.String(), `"succeeded":0`) {
			t.Fatalf("wrong-user batch accepted: %s", w.Body.String())
		}
		d, _ := store.RequestReviewDetail(ctx, a)
		if d.Request.Status != "reconcile" || len(d.History) != 0 {
			t.Fatal("invalid batch changed request")
		}

		// Simulate another administrator completing one item after the preview.
		if _, err := store.ResolveRequest(ctx, adminID, a, domain.ReconciliationInput{Action: "refund", Note: "another reviewer"}); err != nil {
			t.Fatal(err)
		}
		w = post("resolve-batch", input)
		var result struct {
			BatchID   string              `json:"batch_id"`
			Items     []batchReviewResult `json:"items"`
			Succeeded int                 `json:"succeeded"`
			Failed    int                 `json:"failed"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || result.Succeeded != 1 || result.Failed != 1 || result.Items[0].Code != "not_reconcilable" || !result.Items[1].Success {
			t.Fatalf("partial result wrong: %s err=%v", w.Body.String(), err)
		}
		d, _ = store.RequestReviewDetail(ctx, b)
		metadata := map[string]any{}
		if len(d.History) == 1 {
			_ = json.Unmarshal(d.History[0].Metadata, &metadata)
		}
		if d.WalletBalanceMicrousd != 10_000_000 || len(d.History) != 1 || metadata["batch_id"] != result.BatchID || metadata["note"] != input.Note {
			t.Fatalf("batch accounting or audit failed: %+v", d)
		}
		w = post("resolve-batch", input)
		if !strings.Contains(w.Body.String(), `"succeeded":0`) {
			t.Fatal("repeat batch credited again")
		}

		// Different fees per request; insufficient funds only reject that item.
		c, e := newRequest(), newRequest()
		zero, textCost, imageCost, tooMuch := int64(0), int64(50_001), int64(25_009), int64(20_000_000)
		if _, err := pool.Exec(ctx, `UPDATE requests SET input_tokens=120,cached_input_tokens=20,output_tokens=35 WHERE id=$1`, c); err != nil {
			t.Fatal(err)
		}
		input.Action, input.Items = "settle", []postgres.BatchReconciliationItem{
			{RequestID: c, Settlement: &domain.ReconciliationSettlement{TextCostMicrousd: &textCost, ImageCostMicrousd: &imageCost, ImageCount: 2}},
			{RequestID: e, Settlement: &domain.ReconciliationSettlement{TextCostMicrousd: &tooMuch, ImageCostMicrousd: &zero}},
		}
		w = post("resolve-batch", input)
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Succeeded != 1 || result.Failed != 1 || result.Items[1].Code != "insufficient_balance" {
			t.Fatalf("mixed settlement: %s %v", w.Body.String(), err)
		}
		d, _ = store.RequestReviewDetail(ctx, c)
		if d.Request.CostMicrousd != 75_010 || d.Request.InputTokens != 120 || d.Request.CachedInputTokens != 20 || d.Request.ImageCount != 2 {
			t.Fatalf("individual fee/usage lost: %+v", d)
		}
		input.Action, input.Items = "note", []postgres.BatchReconciliationItem{{RequestID: e}}
		w = post("resolve-batch", input)
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Succeeded != 1 {
			t.Fatalf("batch note failed: %s", w.Body.String())
		}
		d, _ = store.RequestReviewDetail(ctx, e)
		metadata = map[string]any{}
		if len(d.History) == 1 {
			_ = json.Unmarshal(d.History[0].Metadata, &metadata)
		}
		if d.Request.Status != "reconcile" || len(d.History) != 1 || metadata["batch_id"] != result.BatchID {
			t.Fatal("note did not preserve pending state/audit")
		}

		// Image key uses a separate key so existing ordinary requests stay ordinary.
		var imageKey, imageRequest string
		if err := pool.QueryRow(ctx, `INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix) VALUES($1,'image key','image-batch-test','test','tail') RETURNING id`, userID).Scan(&imageKey); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO requests(user_id,api_key_id,model,endpoint,status,reserved_microusd) VALUES($1,$2,'gpt-image-2','/v1/images/generations','reconcile',1000000) RETURNING id`, userID, imageKey).Scan(&imageRequest); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO single_use_image_keys(api_key_id,order_reference,model,image_size,quality,max_cost_microusd,state,request_id) VALUES($1,'batch-test','gpt-image-2','1024x1024','medium',1000000,'reconcile',$2)`, imageKey, imageRequest); err != nil {
			t.Fatal(err)
		}
		w = post("review-batch", postgres.BatchReviewSelection{UserID: userID})
		if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || preview.TotalCount != 1 || preview.ExcludedImageCount != 1 || len(preview.Items) != 1 {
			t.Fatalf("image not excluded: %s", w.Body.String())
		}
		input.Action, input.Items = "refund", []postgres.BatchReconciliationItem{{RequestID: imageRequest}}
		w = post("resolve-batch", input)
		if !strings.Contains(w.Body.String(), `"image_key_review_required"`) {
			t.Fatal("image key reached ordinary wallet")
		}
		w = post("review-batch", postgres.BatchReviewSelection{UserID: adminID, RequestIDs: []string{imageRequest}})
		if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || len(preview.Items) != 0 || len(preview.MissingRequestIDs) != 1 {
			t.Fatalf("preview user boundary failed: %s", w.Body.String())
		}
		// A user may have more than 100 pending records; preview is bounded.
		if _, err := pool.Exec(ctx, `INSERT INTO requests(user_id,api_key_id,model,endpoint,status,reserved_microusd) SELECT $1,$2,'batch-limit','/v1/responses','reconcile',0 FROM generate_series(1,101)`, userID, keyID); err != nil {
			t.Fatal(err)
		}
		w = post("review-batch", postgres.BatchReviewSelection{UserID: userID})
		if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil || preview.TotalCount != 102 || len(preview.Items) != 100 || preview.Items[0].Request.ID != e {
			t.Fatalf("bounded oldest-first preview failed: %s", w.Body.String())
		}
	})
}
