package fairplay

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"testing"
)

func mustDecode(b *testing.B, s string) []byte {
	b.Helper()
	v, err := hex.DecodeString(s)
	if err != nil {
		b.Fatal(err)
	}
	return v
}

// BenchmarkDecryptPage measures the per-page work of decryptInPlace:
// page-key derivation plus in-place AES-CBC over one 4 KiB page.
func BenchmarkDecryptPage(b *testing.B) {
	v := pageKeyVectors[0]
	wrapped, work := mustDecode(b, v.wrapped), mustDecode(b, v.work)
	keyer, err := newPageKeyer(work)
	if err != nil {
		b.Fatal(err)
	}
	iv := make([]byte, 16)
	page := make([]byte, pageSize)
	b.SetBytes(pageSize)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		key := keyer.pageKey(wrapped, uint32(i))
		block, _ := aes.NewCipher(key[:])
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(page, page)
	}
}
