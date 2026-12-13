package imagecdn

import (
	"bytes"
	"context"
	"hash/crc64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	qcloudcos "github.com/tencentyun/cos-go-sdk-v5"
)

func TestRenderObjectKeyUsesConfiguredTemplateAndExtension(t *testing.T) {
	now := time.Date(2026, time.August, 29, 17, 8, 9, 0, time.FixedZone("CST", 8*60*60))
	actual := renderObjectKey("Yunyi-Huang/{Y}{M}{D}/{H}{m}{s}/{rand}", now, "abcdef012345", "png")
	expected := "Yunyi-Huang/20260829/170809/abcdef012345.png"
	if actual != expected {
		t.Fatalf("renderObjectKey() = %q; want %q", actual, expected)
	}
	withExtension := renderObjectKey("images/{Y}/{rand}.{ext}", now, "1234", "jpg")
	if withExtension != "images/2026/1234.jpg" {
		t.Fatalf("renderObjectKey() duplicated or omitted extension: %q", withExtension)
	}
}

func TestPublicObjectURLEscapesEachPathSegment(t *testing.T) {
	actual := publicObjectURL("https://image.xiaosaturn.com/", "images/中文 图片.png")
	expected := "https://image.xiaosaturn.com/images/%E4%B8%AD%E6%96%87%20%E5%9B%BE%E7%89%87.png"
	if actual != expected {
		t.Fatalf("publicObjectURL() = %q; want %q", actual, expected)
	}
}

func TestNormalizeExtension(t *testing.T) {
	for input, expected := range map[string]string{"PNG": "png", "jpeg": "jpg", ".jpg": "jpg", "webp": "webp", "gif": ""} {
		if actual := normalizeExtension(input); actual != expected {
			t.Fatalf("normalizeExtension(%q) = %q; want %q", input, actual, expected)
		}
	}
}

func TestCOSPublisherUploadsProcessedImageAndReturnsPublicURL(t *testing.T) {
	var uploaded []byte
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/images/20260829/170809/000000000000000000000000.png" {
			t.Errorf("unexpected COS request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Content-Type") != "image/png" || r.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" || r.Header.Get("Authorization") == "" {
			t.Errorf("missing COS upload headers: %#v", r.Header)
		}
		uploaded, _ = io.ReadAll(r.Body)
		w.Header().Set("x-cos-hash-crc64ecma", strconv.FormatUint(crc64.Checksum(uploaded, crc64.MakeTable(crc64.ECMA)), 10))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	bucketURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := qcloudcos.NewClient(&qcloudcos.BaseURL{BucketURL: bucketURL}, &http.Client{Transport: &qcloudcos.AuthorizationTransport{
		SecretID: "secret-id", SecretKey: "secret-key", Transport: server.Client().Transport,
	}})
	publisher := &COSPublisher{
		client:            client,
		publicBaseURL:     "https://image.xiaosaturn.com",
		objectKeyTemplate: "images/{Y}{M}{D}/{H}{m}{s}/{rand}",
		now:               func() time.Time { return time.Date(2026, 8, 29, 17, 8, 9, 0, time.FixedZone("CST", 8*60*60)) },
		random:            bytes.NewReader(make([]byte, 12)),
	}
	publicURL, err := publisher.Publish(context.Background(), []byte("png-data"), "image/png", "png")
	if err != nil {
		t.Fatal(err)
	}
	if string(uploaded) != "png-data" || publicURL != "https://image.xiaosaturn.com/images/20260829/170809/000000000000000000000000.png" {
		t.Fatalf("unexpected upload result: body=%q url=%q", uploaded, publicURL)
	}
}
