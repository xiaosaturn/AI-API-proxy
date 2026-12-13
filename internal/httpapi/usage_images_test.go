package httpapi

import "testing"

func TestExtractImageURLsSupportsResponsesResultURL(t *testing.T) {
	body := `{"output":[{"type":"image_generation_call","result":"https://image.example.test/generated.png"}]}`
	got := extractImageURLs(body)
	if len(got) != 1 || got[0] != "https://image.example.test/generated.png" {
		t.Fatalf("unexpected image URLs: %#v", got)
	}
}

func TestExtractImageURLsIgnoresClientAttachmentReference(t *testing.T) {
	body := `{"type":"image","attachment":"attachment://generated_image.png"}`
	if got := extractImageURLs(body); len(got) != 0 {
		t.Fatalf("client attachment reference must not be returned as a URL: %#v", got)
	}
}
