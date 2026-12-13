package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"mime"
	"mime/multipart"
	"strings"
	"testing"

	"relay/internal/marketplace"
	"relay/internal/store/postgres"
)

func TestMarketplaceRequests(t *testing.T) {
	j := postgres.ProductionJob{Prompt: "店名：小土星", Plan: marketplace.Plan{TextModel: "text-model", ImageModel: "gpt-image-2", Quality: "medium",
		Images: []marketplace.Shot{{Label: "开业海报", Size: "1024x1536"}}}}
	ref := postgres.BriefPhoto{MIME: "image/png", Data: []byte("input_image_content")}
	path, _, body, err := productionPayload(j, []postgres.BriefPhoto{ref})
	if err != nil || path != "/chat/completions" || !bytes.Contains(body, []byte("小土星")) || bytes.Contains(body, ref.Data) {
		t.Fatal("invalid copywriting request")
	}
	j.Position++
	path, _, body, err = productionPayload(j, nil)
	var req struct {
		Size, Quality, Model, Prompt string
		N                            int
	}
	if err != nil || path != "/images/generations" || json.Unmarshal(body, &req) != nil || req.Size != "1024x1536" || req.Quality != "medium" || req.Model != "gpt-image-2" || req.N != 1 || !strings.Contains(req.Prompt, "开业海报") {
		t.Fatal("invalid image request")
	}
	path, ct, body, err := productionPayload(j, []postgres.BriefPhoto{ref, ref})
	if err != nil || path != "/images/edits" {
		t.Fatal("expected image editing")
	}
	_, params, err := mime.ParseMediaType(ct)
	if err != nil {
		t.Fatal(err)
	}
	form, err := multipart.NewReader(bytes.NewReader(body), params["boundary"]).ReadForm(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer form.RemoveAll()
	if len(form.File["image[]"]) != 2 || form.Value["size"][0] != "1024x1536" || form.Value["quality"][0] != "medium" {
		t.Fatal("missing references or specification")
	}
}

func TestMarketplaceOutput(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"b64_json", "image_base64"} {
		body := `{"data":[{"` + key + `":"` + base64.StdEncoding.EncodeToString(buf.Bytes()) + `"}]}`
		mime, data, err := productionResult(t.Context(), strings.NewReader(body), false)
		if err != nil || mime != "image/png" || !bytes.Equal(data, buf.Bytes()) {
			t.Fatalf("image: %v", err)
		}
	}
	for _, bad := range []string{`{"data":[]}`, `{"data":[{"b64_json":"invalid"}]}`, `{"data":[{"b64_json":"aGVsbG8="}]}`} {
		if _, _, err := productionResult(t.Context(), strings.NewReader(bad), false); err == nil {
			t.Fatal("invalid result delivered")
		}
	}
	if _, _, err := productionResult(t.Context(), strings.NewReader(`{"choices":[{"message":{"content":"部分文案"},"finish_reason":"length"}]}`), true); err == nil {
		t.Fatal("incomplete text delivered")
	}
}
