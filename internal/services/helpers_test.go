package services

import (
	"slices"
	"strings"
	"testing"
)

func TestSortVersionIDsDesc(t *testing.T) {
	ids := []string{"9", "850000000", "100", "850000001", "99"}
	sortVersionIDsDesc(ids)
	want := []string{"850000001", "850000000", "100", "99", "9"}
	if !slices.Equal(ids, want) {
		t.Fatalf("got %v, want %v", ids, want)
	}
}

func TestVoucherCodeRoundTrip(t *testing.T) {
	if len(voucherAlphabet) != 32 {
		t.Fatalf("alphabet has %d symbols; generateVoucherCode assumes 32", len(voucherAlphabet))
	}
	for range 100 {
		code, err := generateVoucherCode()
		if err != nil {
			t.Fatal(err)
		}
		got, err := parseVoucherCode(" " + strings.ToLower(strings.ReplaceAll(code, "-", "")) + " ")
		if err != nil || got != code {
			t.Fatalf("parseVoucherCode(%q) = %q, %v", code, got, err)
		}
	}
	if _, err := parseVoucherCode("ABCD-EFG0"); err == nil {
		t.Fatal("accepted code with symbol outside alphabet")
	}
}
