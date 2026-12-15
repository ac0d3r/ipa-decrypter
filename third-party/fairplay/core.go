package fairplay

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // G501: FairPlay SINF IV derivation requires MD5
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
)

const (
	arm64            = 0x0100000C
	lcEncryptionInfo = 0x2C
	mask32           = 0xFFFFFFFF
	pageSize         = 4096
	contextBase      = 0x3E4A45B664EBA141
)

// ErrNotEncrypted reports a binary whose LC_ENCRYPTION_INFO has cryptid 0.
var ErrNotEncrypted = errors.New("binary is not encrypted")

var (
	workMask = mustHex("c7626110cecd15963d850f6605f11c4b")
	constant = mustHex("b4f27cb84eaaff3c1309be4089f02972")

	// roundSelectors index the 8-word state for each mix round.
	roundSelectors = [4][8]uint8{
		{0, 1, 2, 3, 4, 5, 6, 7},
		{2, 1, 0, 3, 4, 7, 6, 5},
		{2, 0, 4, 1, 6, 3, 7, 5},
		{1, 2, 4, 0, 7, 3, 5, 6},
	}
	roundConstants = [4]uint32{0x6EE6B74F, 0x78B72ABF, 0xD227C8EA, 0x0C0081BC}

	finalSelectors = [4][4]uint8{{0, 1, 2, 3}, {0, 2, 4, 6}, {0, 3, 5, 7}, {4, 5, 6, 7}}
	finalWords     = [4]uint32{0x85FE4668, 0x15EA8FCD, 0x3A17569B, 0x216E68E0}
)

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// MachoInfo locates the encrypted region inside an arm64 Mach-O slice.
type MachoInfo struct {
	Base          int
	Cryptoff      int
	Cryptsize     int
	Cryptid       int
	CryptidOffset int
}

// arm64Slice returns the offset and size of the single arm64 slice of a
// thin or FAT (32- or 64-bit) Mach-O image.
func arm64Slice(data []byte) (base, size int, err error) {
	if len(data) < 8 {
		return 0, 0, errors.New("not a supported arm64 Mach-O")
	}
	var entrySize int
	switch binary.BigEndian.Uint32(data) {
	case 0xCAFEBABE: // FAT32
		entrySize = 20
	case 0xCAFEBABF: // FAT64
		entrySize = 32
	case 0xCFFAEDFE: // thin 64-bit, little-endian
		return 0, len(data), nil
	default:
		return 0, 0, errors.New("not a supported arm64 Mach-O")
	}
	count := int(binary.BigEndian.Uint32(data[4:8]))
	if count == 0 || count > 16 || 8+count*entrySize > len(data) {
		return 0, 0, errors.New("invalid FAT architecture table")
	}
	found := 0
	for i := range count {
		entry := data[8+i*entrySize:]
		if binary.BigEndian.Uint32(entry) != arm64 {
			continue
		}
		var off, sz uint64
		if entrySize == 20 {
			off, sz = uint64(binary.BigEndian.Uint32(entry[8:])), uint64(binary.BigEndian.Uint32(entry[12:]))
		} else {
			off, sz = binary.BigEndian.Uint64(entry[8:]), binary.BigEndian.Uint64(entry[16:])
		}
		if off > math.MaxInt || sz > math.MaxInt {
			return 0, 0, errors.New("arm64 slice offset/size exceeds addressable range")
		}
		base, size = int(off), int(sz)
		found++
	}
	if found != 1 {
		return 0, 0, fmt.Errorf("expected one arm64 slice, found %d", found)
	}
	return base, size, nil
}

// Arm64EncryptionInfo parses a (possibly FAT) Mach-O image and returns the
// single arm64 LC_ENCRYPTION_INFO record's location. It returns
// ErrNotEncrypted when the record has cryptid 0.
func Arm64EncryptionInfo(data []byte) (MachoInfo, error) {
	base, sliceSize, err := arm64Slice(data)
	if err != nil {
		return MachoInfo{}, err
	}
	if base+sliceSize > len(data) || base+32 > len(data) {
		return MachoInfo{}, errors.New("arm64 slice exceeds file")
	}
	header := data[base:]
	magic := binary.LittleEndian.Uint32(header[0:4])
	cpu := binary.LittleEndian.Uint32(header[4:8])
	ncmds := binary.LittleEndian.Uint32(header[16:20])
	sizeofcmds := binary.LittleEndian.Uint32(header[20:24])
	if magic != 0xFEEDFACF || cpu != arm64 || ncmds > 1000 {
		return MachoInfo{}, errors.New("invalid arm64 Mach-O header")
	}
	pos := base + 32
	commandsEnd := pos + int(sizeofcmds)
	if commandsEnd > base+sliceSize {
		return MachoInfo{}, errors.New("load commands exceed arm64 slice")
	}
	var (
		info  MachoInfo
		found int
	)
	for range ncmds {
		if pos+8 > commandsEnd {
			return MachoInfo{}, errors.New("truncated load command")
		}
		cmd := binary.LittleEndian.Uint32(data[pos:])
		size := int(binary.LittleEndian.Uint32(data[pos+4:]))
		if size < 8 || pos+size > commandsEnd {
			return MachoInfo{}, errors.New("invalid load command")
		}
		if cmd == lcEncryptionInfo {
			if size < 24 {
				return MachoInfo{}, errors.New("short encryption info command")
			}
			info = MachoInfo{
				Base:          base,
				Cryptoff:      int(binary.LittleEndian.Uint32(data[pos+8:])),
				Cryptsize:     int(binary.LittleEndian.Uint32(data[pos+12:])),
				Cryptid:       int(binary.LittleEndian.Uint32(data[pos+16:])),
				CryptidOffset: pos + 16,
			}
			found++
		}
		pos += size
	}
	if found != 1 {
		return MachoInfo{}, fmt.Errorf("expected one encryption command, found %d", found)
	}
	if info.Cryptid == 0 {
		return MachoInfo{}, ErrNotEncrypted
	}
	if info.Cryptid != 1 || info.Cryptsize == 0 || info.Cryptsize%pageSize != 0 {
		return MachoInfo{}, fmt.Errorf("unsupported cryptid/size: %d, %d", info.Cryptid, info.Cryptsize)
	}
	if info.Cryptoff+info.Cryptsize > sliceSize || info.CryptidOffset >= base+info.Cryptoff {
		return MachoInfo{}, errors.New("invalid encrypted region bounds")
	}
	return info, nil
}

// sinfAtom is one SINF container field: a four-byte tag and its payload.
type sinfAtom struct {
	tag     []byte
	payload []byte
}

func sinfChildren(data []byte) ([]sinfAtom, error) {
	var out []sinfAtom
	for offset := 0; offset < len(data); {
		if offset+8 > len(data) {
			return nil, errors.New("truncated SINF atom")
		}
		size := int(binary.BigEndian.Uint32(data[offset:]))
		if size < 8 || offset+size > len(data) {
			return nil, fmt.Errorf("invalid SINF atom size at %#x", offset)
		}
		out = append(out, sinfAtom{tag: data[offset+4 : offset+8], payload: data[offset+8 : offset+size]})
		offset += size
	}
	return out, nil
}

// onlyChild returns the payload of the single child of data tagged tag.
func onlyChild(data []byte, tag string) ([]byte, error) {
	children, err := sinfChildren(data)
	if err != nil {
		return nil, err
	}
	var match []byte
	n := 0
	for _, a := range children {
		if string(a.tag) == tag {
			match = a.payload
			n++
		}
	}
	if n != 1 {
		return nil, fmt.Errorf("expected one %q atom, found %d", tag, n)
	}
	return match, nil
}

// sinfField returns field wanted from sinf/schi.
func sinfField(sinf []byte, wanted string) ([]byte, error) {
	roots, err := sinfChildren(sinf)
	if err != nil {
		return nil, err
	}
	if len(roots) != 1 || string(roots[0].tag) != "sinf" {
		return nil, errors.New("expected outer sinf atom")
	}
	schi, err := onlyChild(roots[0].payload, "schi")
	if err != nil {
		return nil, err
	}
	return onlyChild(schi, wanted)
}

// sinfAtomByName finds the first atom tagged name anywhere in sinf.
func sinfAtomByName(sinf []byte, name string) ([]byte, error) {
	tag := bytes.Index(sinf, []byte(name))
	if tag < 4 {
		return nil, fmt.Errorf("missing %q atom", name)
	}
	size := int(binary.BigEndian.Uint32(sinf[tag-4 : tag]))
	if size < 8 || tag-4+size > len(sinf) {
		return nil, fmt.Errorf("invalid %q atom size", name)
	}
	return sinf[tag+4 : tag-4+size], nil
}

// DeriveWork16 derives the 16-byte work key from the account credential
// and the binary's SINF record.
func DeriveWork16(credential, sinf []byte) ([]byte, error) {
	name, err := sinfField(sinf, "name")
	if err != nil {
		return nil, err
	}
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	iviv, err := sinfField(sinf, "iviv")
	if err != nil {
		return nil, err
	}
	priv, err := sinfAtomByName(sinf, "priv")
	if err != nil {
		return nil, err
	}
	switch len(priv) {
	case 448:
	case 440:
		if !bytes.Equal(priv[432:], make([]byte, 8)) {
			return nil, errors.New("invalid SINF priv-record trailer")
		}
		priv = priv[:432]
	default:
		return nil, errors.New("unsupported SINF priv-record length")
	}
	if len(credential) != 16 || len(iviv) != 16 {
		return nil, errors.New("invalid SINF priv-record dimensions")
	}
	iv := md5.Sum(slices.Concat(name, iviv)) //nolint:gosec // G401: FairPlay SINF IV derivation requires MD5
	key := make([]byte, 16)
	for i, b := range credential {
		key[i] = b ^ '0'
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(priv))
	cipher.NewCBCDecrypter(block, iv[:]).CryptBlocks(plain, priv)
	if string(plain[:4]) != "itun" || string(plain[20:24]) != "key " || string(plain[44:48]) != "iviv" {
		return nil, errors.New("credential does not decode this SINF priv record")
	}
	work := make([]byte, 16)
	subtle.XORBytes(work, plain[24:40], workMask)
	return work, nil
}

// Arm64SUPFRecordOffset returns the byte offset of the arm64 page records
// inside a SUPF blob.
func Arm64SUPFRecordOffset(supf []byte, requiredPages int) (int, error) {
	if len(supf) < 12 || (supf[0] != 3 && supf[0] != 5) ||
		(string(supf[1:4]) != "510" && string(supf[1:4]) != "612") {
		return 0, errors.New("unsupported SUPF format")
	}
	headerSize := 12
	if supf[0] == 3 {
		headerSize = 32
	}
	count := binary.BigEndian.Uint32(supf[8:12])
	if count == 0 || count > 16 {
		return 0, errors.New("invalid SUPF architecture count")
	}
	pos := 12
	for range count {
		if pos+4+headerSize > len(supf) {
			return 0, errors.New("truncated SUPF architecture header")
		}
		length := int(binary.BigEndian.Uint32(supf[pos:]))
		cpu := binary.BigEndian.Uint32(supf[pos+4:])
		subtype := binary.BigEndian.Uint32(supf[pos+8:])
		if length < headerSize || pos+4+length > len(supf) {
			return 0, errors.New("invalid SUPF architecture length")
		}
		pages := int(binary.BigEndian.Uint32(supf[pos+headerSize:]))
		if cpu == arm64 && subtype == 0 {
			if pages < requiredPages || length < headerSize+pages*32 {
				return 0, errors.New("SUPF arm64 page records are incomplete")
			}
			return pos + 4 + headerSize, nil
		}
		pos += length + 4
	}
	return 0, errors.New("arm64 SUPF record missing")
}

func high8FromContextWord(word uint64) [8]byte {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], word)

	fold := func(value, mask byte) byte {
		mixed := uint32(value) ^ uint32(mask)
		//nolint:gosec // G115: FairPlay high8 folding uses intentional 8-bit wrap
		return byte(mixed - (0x5A & (mixed << 1)) + 0x2D)
	}
	q := b[1] ^ 0xA1
	//nolint:gosec // G115: FairPlay high8 folding uses intentional 8-bit wrap
	seventh := byte(int32(q) - 2*int32((b[1]&0x52)^q) + 0x2D)
	return [8]byte{
		fold(b[7], 0x3E) ^ 0x3E,
		fold(b[6], 0x4A) ^ 0x24,
		fold(b[5], 0x45) ^ 0x93,
		fold(b[4], 0xB6) ^ 0x6D,
		fold(b[3], 0x64) ^ 0xA4,
		fold(b[2], 0xEB) ^ 0xDD,
		seventh ^ 0x04,
		(b[0] ^ 0x6C) ^ 0x5F,
	}
}

// sourceBlocks expands a 16-byte wrapped SUPF page record and absolute page
// index into the three block-transform inputs.
func sourceBlocks(wrapped []byte, index uint32) (first, second, third [16]byte) {
	shifted := uint64(index) << 12
	subtle.XORBytes(first[:8], wrapped[8:16], constant[:8])
	high := high8FromContextWord(contextBase ^ shifted)
	copy(first[8:], high[:])

	subtle.XORBytes(second[:], wrapped, constant)

	binary.BigEndian.PutUint64(third[:8], binary.BigEndian.Uint64(constant[:8])^shifted)
	subtle.XORBytes(third[8:], wrapped[:8], constant[8:])
	return first, second, third
}

// SourceBlocks is the exported form of sourceBlocks.
func SourceBlocks(wrapped []byte, absoluteIndex uint32) ([3][]byte, error) {
	if len(wrapped) != 16 {
		return [3][]byte{}, errors.New("invalid wrapped record or page index")
	}
	a, b, c := sourceBlocks(wrapped, absoluteIndex)
	return [3][]byte{a[:], b[:], c[:]}, nil
}

func mixRound(in [8]uint16, sel [8]uint8) [8]uint16 {
	var out [8]uint16
	for pair := range 4 {
		a := uint32(in[sel[pair*2]]) ^ 0x18FB
		b := uint32(in[sel[pair*2+1]]) ^ 0x18FB
		mixed := a + b
		square := mixed*mixed ^ roundConstants[pair]
		high := mixed >> 16
		low := (0xCB61 - high*high) ^ square
		top := square >> 16
		coded := top ^ 0x6B2
		out[pair*2] = uint16((low ^ 0x18FB) & 0xFFFF)
		out[pair*2+1] = uint16((coded - 2*((coded&0x58FF)^(top&0x4004)) + 0x18FB) & 0xFFFF)
	}
	return out
}

// finish is the FairPlay finishing permutation over a 16-byte state.
func finish(state [16]byte) [16]byte {
	var initial [8]uint16
	for i := range initial {
		initial[i] = binary.BigEndian.Uint16(state[i*2:]) ^ 0x18FB
	}
	row := initial
	for _, sel := range roundSelectors {
		row = mixRound(row, sel)
	}
	var out [16]byte
	for j, sel := range finalSelectors {
		left := uint64(row[sel[0]]^0x18FB) | uint64(row[sel[1]]^0x18FB)<<16
		right := uint64(row[sel[2]]^0x18FB) | uint64(row[sel[3]]^0x18FB)<<16
		x9 := left + right
		x19 := (x9 & mask32) ^ 0x9CFD58B3DE3FD77F
		x9 = ((x9 << 1) & 0x1BC7FAEFE) + x19 + 0x6302A74C21C02881
		x9 *= x9
		x19 = (x9 << 1) & 0x9E7B583F108F031C
		x9 = x9 + 0x4F3DAC1F8847818E - x19
		x19 = (uint64(finalWords[j]) + 0xD573525F) & mask32
		x22 := (x19 << 1) & 0x00000001108F031C
		x19 = x19 + 0x4F3DAC1F8847818E - x22
		x19 ^= x9
		x9 = x19 ^ (x9 >> 32)
		low := (x9 ^ 0xB4E4) & 0xFFFF
		high := ((x9 >> 16) ^ 0x4F3D) & mask32
		high = (high - ((high << 1) & 0x31F6) + 0x18FB) & 0xFFFF
		binary.BigEndian.PutUint16(out[j*4:], initial[j*2]^uint16(low))
		binary.BigEndian.PutUint16(out[j*4+2:], initial[j*2+1]^uint16(high))
	}
	return out
}

// pageKeyer derives page keys for one binary. The block transform's AES
// key depends only on the work key, so its schedule is built once rather
// than three times per page.
type pageKeyer struct {
	block cipher.Block
}

func newPageKeyer(work []byte) (pageKeyer, error) {
	if len(work) != 16 {
		return pageKeyer{}, errors.New("work key requires 16 bytes")
	}
	var key [16]byte
	subtle.XORBytes(key[:], work, workMask)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return pageKeyer{}, fmt.Errorf("block transform cipher: %w", err)
	}
	return pageKeyer{block: block}, nil
}

// transform is the FairPlay block transform: AES-128-ECB encryption of
// src ^ constant under work ^ workMask.
func (k pageKeyer) transform(src [16]byte) [16]byte {
	var dst [16]byte
	subtle.XORBytes(src[:], src[:], constant)
	k.block.Encrypt(dst[:], src[:])
	return dst
}

func (k pageKeyer) pageKey(wrapped []byte, index uint32) [16]byte {
	a, b, c := sourceBlocks(wrapped, index)
	x := finish(k.transform(a))
	b = k.transform(b)
	subtle.XORBytes(x[:], x[:], b[:])
	x = finish(x)
	c = k.transform(c)
	subtle.XORBytes(x[:], x[:], c[:])
	return finish(x)
}

// BlockTransform runs the FairPlay block transform on one 16-byte block.
func BlockTransform(source, work []byte) ([]byte, error) {
	if len(source) != 16 {
		return nil, errors.New("block-transform inputs require 16 bytes")
	}
	k, err := newPageKeyer(work)
	if err != nil {
		return nil, err
	}
	out := k.transform([16]byte(source))
	return out[:], nil
}

// DerivePageKey derives the AES key for one encrypted page.
func DerivePageKey(wrapped []byte, absoluteIndex uint32, work []byte) ([]byte, error) {
	if len(wrapped) != 16 {
		return nil, errors.New("invalid wrapped record or page index")
	}
	k, err := newPageKeyer(work)
	if err != nil {
		return nil, err
	}
	key := k.pageKey(wrapped, absoluteIndex)
	return key[:], nil
}

// DecryptBinary decrypts every encrypted arm64 page of one binary and
// clears cryptid. It returns the patched copy and the page count; source is
// not modified.
func DecryptBinary(source, sinf, supf, credential []byte) (result []byte, pages int, err error) {
	result = bytes.Clone(source)
	if pages, err = decryptInPlace(result, sinf, supf, credential); err != nil {
		return nil, 0, err
	}
	return result, pages, nil
}

// decryptInPlace is DecryptBinary without the copy: on success bin holds
// the decrypted binary; on failure its contents are unspecified.
func decryptInPlace(bin, sinf, supf, credential []byte) (int, error) {
	info, err := Arm64EncryptionInfo(bin)
	if err != nil {
		return 0, err
	}
	pages := info.Cryptsize / pageSize
	recordStart, err := Arm64SUPFRecordOffset(supf, pages)
	if err != nil {
		return 0, err
	}
	work, err := DeriveWork16(credential, sinf)
	if err != nil {
		return 0, err
	}
	keyer, err := newPageKeyer(work)
	if err != nil {
		return 0, err
	}
	start := info.Base + info.Cryptoff
	basePage := start / pageSize
	if int64(basePage)+int64(pages) > math.MaxUint32+1 {
		return 0, errors.New("page index exceeds uint32 range")
	}
	for i := range pages {
		record := supf[recordStart+32*i : recordStart+32*(i+1)]
		key := keyer.pageKey(record[:16], uint32(basePage+i)) //nolint:gosec // G115: bounded above
		block, err := aes.NewCipher(key[:])
		if err != nil {
			return 0, err
		}
		page := bin[start+pageSize*i : start+pageSize*(i+1)]
		cipher.NewCBCDecrypter(block, record[16:32]).CryptBlocks(page, page)
	}
	binary.LittleEndian.PutUint32(bin[info.CryptidOffset:], 0)
	return pages, nil
}
