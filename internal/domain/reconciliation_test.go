package domain

import "testing"

func TestReconciliationValidation(t *testing.T) {
	zero, one, negative, max := int64(0), int64(1), int64(-1), MaxReconciliationValue
	cases := []struct {
		name  string
		input ReconciliationInput
	}{
		{"missing note", ReconciliationInput{Action: "refund"}},
		{"unknown action", ReconciliationInput{Action: "delete", Note: "reason"}},
		{"missing costs", ReconciliationInput{Action: "settle", Note: "reason", Settlement: &ReconciliationSettlement{}}},
		{"negative amount", ReconciliationInput{Action: "settle", Note: "reason", Settlement: &ReconciliationSettlement{TextCostMicrousd: &negative, ImageCostMicrousd: &zero}}},
		{"cost overflow", ReconciliationInput{Action: "settle", Note: "reason", Settlement: &ReconciliationSettlement{TextCostMicrousd: &max, ImageCostMicrousd: &one, ImageCount: 1}}},
		{"cache exceeds input", ReconciliationInput{Action: "settle", Note: "reason", Settlement: &ReconciliationSettlement{TextCostMicrousd: &one, ImageCostMicrousd: &zero, Usage: &Usage{InputTokens: 1, CachedInputTokens: 2}}}},
		{"image cost without count", ReconciliationInput{Action: "settle", Note: "reason", Settlement: &ReconciliationSettlement{TextCostMicrousd: &zero, ImageCostMicrousd: &one}}},
		{"refund with cost", ReconciliationInput{Action: "refund", Note: "reason", Settlement: &ReconciliationSettlement{TextCostMicrousd: &one, ImageCostMicrousd: &zero}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.input.Validate() == nil {
				t.Fatal("invalid reconciliation accepted")
			}
		})
	}
	for _, input := range []ReconciliationInput{{Action: "note", Note: "waiting"}, {Action: "refund", Note: "confirmed failed"}, {Action: "settle", Note: "free resolution", Settlement: &ReconciliationSettlement{TextCostMicrousd: &zero, ImageCostMicrousd: &zero}}} {
		if err := input.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}
