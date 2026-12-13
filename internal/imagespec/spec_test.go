package imagespec

import "testing"

func TestSupportedImageSpecifications(t *testing.T) {
	for _, size := range Sizes {
		if !ValidSize(size) {
			t.Fatalf("expected supported size %q", size)
		}
	}
	for _, quality := range Qualities {
		if !ValidQuality(quality) {
			t.Fatalf("expected supported quality %q", quality)
		}
	}
	for _, format := range Formats {
		if !ValidFormat(format) {
			t.Fatalf("expected supported format %q", format)
		}
	}

	if ValidSize("512x512") || ValidQuality("ultra") || ValidFormat("gif") {
		t.Fatal("unsupported image specification was accepted")
	}
	if ValidCount(0) || !ValidCount(1) || !ValidCount(MaxCount) || ValidCount(MaxCount+1) {
		t.Fatal("image count boundary validation is incorrect")
	}
}

func TestNormalizeTargetSizeAcceptsArbitraryDimensions(t *testing.T) {
	for input, expected := range map[string]string{
		"":             "1024x1024",
		"auto":         "1024x1024",
		"1K":           "1024x1024",
		"2k":           "2048x2048",
		"2k-landscape": "2048x1152",
		"2k-portrait":  "1152x2048",
		"4K":           "3840x2160",
		"4k-portrait":  "2160x3840",
		" 768X1024 ":   "768x1024",
		"912×384":      "912x384",
		"4096x4096":    "4096x4096",
	} {
		actual, dimensions, err := NormalizeTargetSize(input)
		if err != nil || actual != expected || dimensions.String() != expected {
			t.Fatalf("NormalizeTargetSize(%q) = %q, %+v, %v", input, actual, dimensions, err)
		}
	}
	for _, input := range []string{"255x1024", "4097x1024", "1024", "abcx1024", "1024x0", "1080x1440", "900x383"} {
		if ValidTargetSize(input) {
			t.Fatalf("invalid target size %q was accepted", input)
		}
	}
}

func TestPricedSizeUsesClosestOfficialAspectRatio(t *testing.T) {
	for target, expected := range map[string]string{
		"1024x1024": "1024x1024",
		"768x1024":  "1024x1536",
		"1200x1504": "1024x1536",
		"1536x1024": "1536x1024",
		"1920x1088": "1536x1024",
		"912x384":   "1536x1024",
	} {
		actual, err := PricedSize(target)
		if err != nil || actual != expected {
			t.Fatalf("PricedSize(%q) = %q, %v; want %q", target, actual, err, expected)
		}
	}
	if ValidTargetCount("4096x4096", 3) {
		t.Fatal("unsafe total output pixel count was accepted")
	}
	if !ValidTargetCount("768x1024", 10) {
		t.Fatal("reasonable custom output count was rejected")
	}
}

func TestOfficialSizeKeepsLegalCanvasAndMapsUnsafeTarget(t *testing.T) {
	for _, size := range []string{"768x1024", "1024x1024", "1536x1024", "2160x3840"} {
		actual, err := OfficialSize(size)
		if err != nil || actual != size || !ValidOfficialSize(actual) {
			t.Fatalf("OfficialSize(%q) = %q, %v", size, actual, err)
		}
	}
	for _, size := range []string{"912x384", "4096x4096", "256x4096"} {
		actual, err := OfficialSize(size)
		if err != nil || !ValidOfficialSize(actual) {
			t.Fatalf("OfficialSize(%q) = %q, %v; want a legal canvas", size, actual, err)
		}
	}
	if actual, err := OfficialSize("4096x4096"); err != nil || actual != "2880x2880" {
		t.Fatalf("OfficialSize(4096x4096) = %q, %v; want 2880x2880", actual, err)
	}
}

func TestCommonTargetSizeGroupsAreOfficialCanvases(t *testing.T) {
	seen := make(map[string]bool)
	count := 0
	for _, group := range CommonTargetSizeGroups {
		if len(group.Sizes) != 15 {
			t.Fatalf("%s preset count = %d; want 15", group.Name, len(group.Sizes))
		}
		for _, size := range group.Sizes {
			count++
			if seen[size] {
				t.Fatalf("duplicate common target size %s", size)
			}
			seen[size] = true
			normalized, _, err := NormalizeTargetSize(size)
			if err != nil || normalized != size || !ValidOfficialSize(size) {
				t.Fatalf("common target %s/%s is not an exact official canvas: %q, %v", group.Name, size, normalized, err)
			}
			upstream, err := OfficialSize(size)
			if err != nil || upstream != size {
				t.Fatalf("OfficialSize(%s) = %q, %v; want exact preset", size, upstream, err)
			}
		}
	}
	if count != 45 {
		t.Fatalf("common preset count = %d; want 45", count)
	}
}

func TestGPTImage2OfficialOutputTokens(t *testing.T) {
	tests := []struct {
		size    string
		quality string
		want    int64
	}{
		{"1024x1024", "low", 196},
		{"1024x1024", "medium", 1756},
		{"1024x1024", "high", 7024},
		{"1536x1024", "low", 158},
		{"1536x1024", "medium", 1372},
		{"1536x1024", "high", 5488},
	}
	for _, test := range tests {
		actual, err := OutputTokens(test.size, test.quality)
		if err != nil || actual != test.want {
			t.Fatalf("OutputTokens(%q, %q) = %d, %v; want %d", test.size, test.quality, actual, err, test.want)
		}
	}
}
