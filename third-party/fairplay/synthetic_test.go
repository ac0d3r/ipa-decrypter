package fairplay

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // test mirrors the SINF IV derivation
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func atom(tag string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(out, tag...), body...)
}

// buildEncrypted returns an encrypted thin arm64 Mach-O, its SINF and SUPF,
// and the expected plaintext, all derived from credential.
func buildEncrypted(t *testing.T, credential []byte, pages int) (bin, sinf, supf, want []byte) {
	t.Helper()
	const cryptoff = pageSize
	want = make([]byte, cryptoff+pages*pageSize)
	for i := range want {
		want[i] = byte(i * 7)
	}
	binary.LittleEndian.PutUint32(want[0:], 0xFEEDFACF)
	binary.LittleEndian.PutUint32(want[4:], arm64)
	binary.LittleEndian.PutUint32(want[16:], 1)  // ncmds
	binary.LittleEndian.PutUint32(want[20:], 24) // sizeofcmds
	binary.LittleEndian.PutUint32(want[32:], lcEncryptionInfo)
	binary.LittleEndian.PutUint32(want[36:], 24)
	binary.LittleEndian.PutUint32(want[40:], cryptoff)
	binary.LittleEndian.PutUint32(want[44:], uint32(pages*pageSize))
	binary.LittleEndian.PutUint32(want[48:], 0) // decrypted output has cryptid 0
	bin = bytes.Clone(want)
	binary.LittleEndian.PutUint32(bin[48:], 1)

	// SINF whose priv record decodes to a chosen work key.
	work := bytes.Repeat([]byte{0x5a}, 16)
	name, iviv := []byte("user\x00"), bytes.Repeat([]byte{0x11}, 16)
	plain := make([]byte, 448) // supported priv-record length
	copy(plain, "itun")
	copy(plain[20:], "key ")
	for i := range 16 {
		plain[24+i] = work[i] ^ workMask[i]
	}
	copy(plain[44:], "iviv")
	key := make([]byte, 16)
	for i := range key {
		key[i] = credential[i] ^ '0'
	}
	block, _ := aes.NewCipher(key)
	iv := md5.Sum(append([]byte("user"), iviv...)) //nolint:gosec // test
	priv := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, iv[:]).CryptBlocks(priv, plain)
	sinf = atom("sinf", atom("schi", atom("name", name), atom("iviv", iviv), atom("priv", priv)))

	// v5 SUPF with one arm64 architecture of page records.
	records := make([]byte, pages*32)
	for i := range records {
		records[i] = byte(i * 13)
	}
	// Layout after the 12-byte header: length, then cpu, subtype, page
	// count and the records, which length covers.
	arch := binary.BigEndian.AppendUint32(nil, arm64)
	arch = binary.BigEndian.AppendUint32(arch, 0) // subtype
	arch = binary.BigEndian.AppendUint32(arch, uint32(pages))
	arch = append(arch, records...)
	supf = append([]byte{5, '5', '1', '0', 0, 0, 0, 0, 0, 0, 0, 1}, binary.BigEndian.AppendUint32(nil, uint32(len(arch)))...)
	supf = append(supf, arch...)

	keyer, err := newPageKeyer(work)
	if err != nil {
		t.Fatal(err)
	}
	for i := range pages {
		rec := records[i*32 : (i+1)*32]
		k := keyer.pageKey(rec[:16], uint32(cryptoff/pageSize+i))
		b, _ := aes.NewCipher(k[:])
		page := bin[cryptoff+i*pageSize : cryptoff+(i+1)*pageSize]
		cipher.NewCBCEncrypter(b, rec[16:]).CryptBlocks(page, page)
	}
	return bin, sinf, supf, want
}

func TestDecryptIPASynthetic(t *testing.T) {
	credential := []byte("0123456789abcdef")
	bin, sinf, supf, want := buildEncrypted(t, credential, 3)

	dir := t.TempDir()
	in := filepath.Join(dir, "in.ipa")
	members := map[string][]byte{
		"Payload/App.app/App":              bin,
		"Payload/App.app/SC_Info/App.sinf": sinf,
		"Payload/App.app/SC_Info/App.supf": supf,
		"Payload/App.app/Info.plist":       bytes.Repeat([]byte("plist "), 1000),
	}
	f, err := os.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	if _, err := zw.Create("Payload/App.app/"); err != nil {
		t.Fatal(err)
	}
	for name, data := range members {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	out := filepath.Join(dir, "out.ipa")
	var progress []string
	pages, err := DecryptIPA(in, out, credential, func(l string) { progress = append(progress, l) })
	if err != nil {
		t.Fatal(err)
	}
	if pages != 3 || len(progress) != 1 {
		t.Fatalf("pages = %d, progress = %q", pages, progress)
	}

	r, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.File) != len(members)+1 {
		t.Fatalf("output has %d members, want %d", len(r.File), len(members)+1)
	}
	for _, zf := range r.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("%s: %v", zf.Name, err)
		}
		expect := members[zf.Name]
		if zf.Name == "Payload/App.app/App" {
			expect = want
		}
		if !bytes.Equal(got, expect) {
			t.Fatalf("%s: content mismatch", zf.Name)
		}
	}

	if _, err := DecryptIPA(in, out, credential, nil); err == nil {
		t.Fatal("expected refusal to overwrite existing output")
	}
}
