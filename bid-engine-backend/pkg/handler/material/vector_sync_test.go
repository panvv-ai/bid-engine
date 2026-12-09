package material

import (
	"math"
	"testing"
)

func TestExtractNormalizedValidTo(t *testing.T) {
	got := extractNormalizedValidTo(map[string]any{"valid_to": "2028年6月5日"})
	if got == nil || *got != "2028-06-05" {
		t.Fatalf("expected 2028-06-05, got %v", got)
	}
	if extractNormalizedValidTo(map[string]any{"valid_to": "长期有效"}) != nil {
		t.Fatalf("expected nil for non-date string")
	}
}

func TestExtractContractAmountYuan(t *testing.T) {
	cases := []struct {
		raw  string
		want float64
	}{
		{"120万元", 1200000},
		{"3.5亿", 350000000},
		{"1,250,000.50元", 1250000.5},
	}
	for _, tc := range cases {
		got := extractContractAmountYuan(map[string]any{"contract_amount": tc.raw})
		if got == nil || math.Abs(*got-tc.want) > 1e-6 {
			t.Fatalf("raw=%s: expected %v, got %v", tc.raw, tc.want, got)
		}
	}
	if extractContractAmountYuan(map[string]any{"contract_amount": "保密"}) != nil {
		t.Fatalf("expected nil for non-numeric amount")
	}
}
