package postgres

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNewTrafficSnapshotHasStableEmptyArrayShape(t *testing.T) {
	snapshot := newTrafficSnapshot()
	if snapshot.WindowMinutes != 5 || snapshot.SuccessRate != 100 {
		t.Fatalf("unexpected empty traffic defaults: %+v", snapshot)
	}
	if snapshot.TopEndpoints == nil {
		t.Fatal("empty top endpoints must be a non-nil slice")
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), `"top_endpoints":null`) || !strings.Contains(string(body), `"top_endpoints":[]`) {
		t.Fatalf("empty top endpoints were not encoded as an array: %s", body)
	}
}
