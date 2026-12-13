package postgres

import (
	"strings"
	"testing"

	"relay/internal/domain"
)

func TestBatchReconciliationValidation(t *testing.T) {
	const id = "aabbccdd-1111-2222-3333-444444444444"
	zero := int64(0)
	for _, tc := range []struct {
		name  string
		input BatchReconciliationInput
		valid bool
	}{
		{"empty", BatchReconciliationInput{Action: "refund", Note: "test"}, false},
		{"invalid uuid", BatchReconciliationInput{Action: "refund", Note: "test", Items: []BatchReconciliationItem{{RequestID: "not-uuid"}}}, false},
		{"duplicate canonical uuid", BatchReconciliationInput{Action: "refund", Note: "test", Items: []BatchReconciliationItem{{RequestID: id}, {RequestID: strings.ToUpper(strings.ReplaceAll(id, "-", ""))}}}, false},
		{"missing note", BatchReconciliationInput{Action: "refund", Items: []BatchReconciliationItem{{RequestID: id}}}, false},
		{"missing fee", BatchReconciliationInput{Action: "settle", Note: "test", Items: []BatchReconciliationItem{{RequestID: id}}}, false},
		{"explicit zero", BatchReconciliationInput{Action: "settle", Note: "test", Items: []BatchReconciliationItem{{RequestID: id, Settlement: &domain.ReconciliationSettlement{TextCostMicrousd: &zero, ImageCostMicrousd: &zero}}}}, true},
		{"refund", BatchReconciliationInput{Action: "refund", Note: "test", UserID: strings.ToUpper(id), Items: []BatchReconciliationItem{{RequestID: strings.ToUpper(id)}}}, true},
		{"101 items", BatchReconciliationInput{Action: "note", Note: "test", Items: make([]BatchReconciliationItem, 101)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.input.Validate()
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
			if tc.valid && tc.input.Items[0].RequestID != id {
				t.Fatal("ID not canonical")
			}
		})
	}
	for _, selection := range []BatchReviewSelection{{}, {UserID: "invalid"}, {RequestIDs: make([]string, 101)}} {
		if selection.Validate() == nil {
			t.Fatal("invalid preview accepted")
		}
	}
}
