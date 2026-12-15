package api

import (
	"bytes"
	"testing"
)

func TestNormalizeCredential(t *testing.T) {
	raw := []byte{' ', 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, '\n'}
	if got := normalizeCredential(raw); !bytes.Equal(got, raw) {
		t.Fatalf("raw credential with whitespace bytes was altered: %x", got)
	}
	hexInput := []byte("000102030405060708090a0b0c0d0e0f\n")
	want := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	if got := normalizeCredential(hexInput); !bytes.Equal(got, want) {
		t.Fatalf("hex credential = %x, want %x", got, want)
	}
}
