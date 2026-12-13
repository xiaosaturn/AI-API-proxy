package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmptySnapshotHistoryEncodesAsArray(t *testing.T) {
	snapshot := New().Snapshot()
	if snapshot.History == nil {
		t.Fatal("empty monitor history must be a non-nil slice")
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), `"history":null`) || !strings.Contains(string(body), `"history":[]`) {
		t.Fatalf("empty history was not encoded as an array: %s", body)
	}
}

func TestMiddlewareTracksInferenceRequestsOnly(t *testing.T) {
	collector := New()
	handler := collector.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/fail" {
			http.Error(w, "failed", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	for _, path := range []string{"/v1/responses", "/v1/fail", "/api/admin/system"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	snapshot := collector.Snapshot()
	if snapshot.TotalRequests != 2 || snapshot.TotalSuccess != 1 || snapshot.TotalFailed != 1 {
		t.Fatalf("unexpected totals: %+v", snapshot)
	}
	if snapshot.InFlight != 0 {
		t.Fatalf("expected no requests in flight, got %d", snapshot.InFlight)
	}
}

func TestParseMemInfo(t *testing.T) {
	total, available, ok := parseMemInfo("MemTotal: 2048000 kB\nMemAvailable: 512000 kB\n")
	if !ok || total != 2048000*1024 || available != 512000*1024 {
		t.Fatalf("unexpected memory values: total=%d available=%d ok=%v", total, available, ok)
	}
}

func TestParseCPUStat(t *testing.T) {
	stats := parseCPUStat("cpu  10 2 3 40 5 1 1 0 0 0\ncpu0 1 1 1 1\n")
	if !stats.valid || stats.total != 62 || stats.idle != 45 {
		t.Fatalf("unexpected CPU values: %+v", stats)
	}
}
