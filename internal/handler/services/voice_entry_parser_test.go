package services

import (
	"testing"

	"shopMe/internal/handler/dto"
)

func TestNormalizeHinglishNumbers(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"dedh kilo cheeni", "1.5 kilo cheeni"},
		{"dhai bori gehu", "2.5 bori gehu"},
		{"ek darjan kela", "12 Pcs kela"},
		{"paanch packet namak", "5 packet namak"},
	}

	for _, tc := range cases {
		got := NormalizeHinglishNumbers(tc.in)
		if got != tc.want {
			t.Errorf("NormalizeHinglishNumbers(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTryDeterministicVoiceParse_Khata(t *testing.T) {
	resp, ok := TryDeterministicVoiceParse("khata", "Ramesh 500 udhar")
	if !ok {
		t.Fatal("expected deterministic khata parse to succeed")
	}
	if resp.PartyName != "Ramesh" || resp.TotalAmount != 500 || resp.TransactionType != "CREDIT" {
		t.Fatalf("unexpected khata parse: %+v", resp)
	}

	resp2, ok2 := TryDeterministicVoiceParse("khata", "Suresh ka 1200 jama")
	if !ok2 {
		t.Fatal("expected deterministic khata payment parse to succeed")
	}
	if resp2.PartyName != "Suresh" || resp2.TotalAmount != 1200 || resp2.TransactionType != "PAYMENT" {
		t.Fatalf("unexpected khata payment parse: %+v", resp2)
	}
}

func TestTryDeterministicVoiceParse_ItemsAndMath(t *testing.T) {
	resp, ok := TryDeterministicVoiceParse("billing", "2 tata salt 28, dedh kilo chini 40")
	if !ok {
		t.Fatal("expected deterministic item list parse to succeed")
	}
	if len(resp.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(resp.Items))
	}
	if resp.Items[0].Qty != 2 || resp.Items[0].Rate != 28 || resp.Items[0].Total != 56 {
		t.Errorf("unexpected item[0]: %+v", resp.Items[0])
	}
	if resp.Items[1].Qty != 1.5 || resp.Items[1].Unit != "Kg" || resp.Items[1].Total != 60 {
		t.Errorf("unexpected item[1]: %+v", resp.Items[1])
	}
	if resp.TotalAmount != 116 {
		t.Errorf("expected total 116, got %v", resp.TotalAmount)
	}
}

func TestReconcileItemMath_DetectsMismatch(t *testing.T) {
	it := dto.VoiceParsedItem{
		Name:       "Mustard Oil",
		Qty:        3,
		Unit:       "tin",
		Rate:       2000,
		Total:      5000, // Mismatch: 3 * 2000 = 6000
		Confidence: "high",
	}
	ReconcileItemMath(&it)
	if it.MathVerified {
		t.Error("expected MathVerified=false on 3*2000 != 5000")
	}
	if it.Confidence != "medium" {
		t.Errorf("expected confidence downgraded to medium, got %q", it.Confidence)
	}
}
