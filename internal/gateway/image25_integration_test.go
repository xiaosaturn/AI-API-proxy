package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"relay/internal/imagespec"
	"relay/internal/security"
	"relay/internal/store/postgres"
	"relay/internal/testutil"
)

func TestImage25Gateway(t *testing.T) {
	ctx := t.Context()
	dsn, pool := testutil.Postgres(t)
	store, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	for range 2 {
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	user, err := store.CreateBootstrapAdmin(ctx, "image25@example.invalid", "fixture", "no-login")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=1000000 WHERE user_id=$1`, user.ID); err != nil {
		t.Fatal(err)
	}
	for _, size := range imagespec.Sizes {
		for _, quality := range imagespec.Qualities {
			p, err := store.EffectiveImageModelPrice(ctx, user.ID, imagespec.Model25, size, quality)
			if err != nil || p.Model != imagespec.Model25 || p.InputPerMillionMicrousd != 5000000 || p.OutputPerMillionMicrousd != 30000000 || p.ImagePerUnitMicrousd <= 0 {
				t.Fatalf("price %s %s: %+v %v", size, quality, p, err)
			}
		}
	}

	const secret = "test-only"
	key := security.APIKeyPrefix + "image25-fixture"
	if _, err = store.CreateAPIKey(ctx, user.ID, "fixture", security.Digest(secret, key), "test", "tail", "", 60); err != nil {
		t.Fatal(err)
	}
	cipher, err := security.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := cipher.Encrypt("fixture")
	if err != nil {
		t.Fatal(err)
	}
	img := base64.StdEncoding.EncodeToString(testSourcePNG(t, 16, 16))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var model string
		usage := `{"input_tokens":10,"input_tokens_details":{"cached_tokens":5},"output_tokens":100}`
		switch r.URL.Path {
		case "/v1/images/generations":
			var input imageGenerationEnvelope
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
			}
			model = input.Model
		case "/v1/images/edits":
			model = r.FormValue("model")
			if r.MultipartForm == nil || len(r.MultipartForm.File["image"]) != 1 {
				t.Error("reference image not forwarded")
			}
			usage = `{"input_tokens":100,"input_tokens_details":{"image_tokens":80,"text_tokens":20,"cached_tokens":20},"output_tokens":100}`
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if model != imagespec.Model25 {
			t.Errorf("upstream model %q", model)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":[{"b64_json":"%s"}],"usage":%s}`, img, usage)
	}))
	defer upstream.Close()
	_, err = store.CreateOpenAIChannel(ctx, postgres.OpenAIChannel{Name: "fixture", BaseURL: upstream.URL + "/v1", Enabled: true, Ciphertext: encrypted, KeyHint: "test", Priority: 1, Weight: 1, ModelAllowlist: []string{imagespec.Model25}})
	if err != nil {
		t.Fatal(err)
	}
	h := New(store, cipher, secret, 10*time.Second, nil, true)
	call := func(fn http.HandlerFunc, method, path, contentType string, b []byte) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		fn(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %.250s", path, w.Code, w.Body.String())
		}
		return w
	}
	models := call(h.Models, "GET", "/v1/models", "", nil)
	if bytes.Count(models.Body.Bytes(), []byte(`"gpt-image-2.5"`)) != 1 || !bytes.Contains(models.Body.Bytes(), []byte(`"gpt-image-2"`)) {
		t.Fatal("model list missing or duplicated")
	}
	form, ct := multipartImageBody(t, map[string]string{"model": imagespec.Model25, "prompt": "edit"})
	gen := call(h.ImagesGenerations, "POST", "/v1/images/generations", "application/json", []byte(`{"model":"gpt-image-2.5","prompt":"make a poster"}`))
	edit := call(h.ImagesEdits, "POST", "/v1/images/edits", ct, form)
	for w, want := range map[*httptest.ResponseRecorder]int64{gen: 3050, edit: 3740} {
		var cost int64
		if err = pool.QueryRow(ctx, `SELECT image_cost_microusd FROM requests WHERE id=$1 AND model=$2 AND status='completed' AND billing_source='image_token_usage'`, w.Header().Get("X-Relay-Request-Id"), imagespec.Model25).Scan(&cost); err != nil || cost != want {
			t.Fatalf("cost %d, want %d: %v", cost, want, err)
		}
	}
}
