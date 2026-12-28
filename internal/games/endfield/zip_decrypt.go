//go:build windows

package endfield

import (
	"archive/zip"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
)

const (
	zipFlagEncrypted      uint16 = 0x0001
	zipFlagDataDescriptor uint16 = 0x0008

	winZipAESMethod       uint16 = 99
	winZipAESExtraTag     uint16 = 0x9901
	winZipAESMinExtraSize        = 7
	winZipAESVersion1     uint16 = 1 // AE-1: CRC32 verified
	winZipAESVersion2     uint16 = 2 // AE-2: CRC32 omitted (0 per spec)
	winZipPBKDF2Iters            = 1000
	winZipPWVerifyLen            = 2
	winZipAuthCodeLen            = 10

	zipCryptoHeaderLen = 12
)

type winZipAESMeta struct {
	version      uint16
	saltLen      int
	keyLen       int
	actualMethod uint16
}

// OpenArchiveFile opens a ZIP entry from Go's stdlib archive/zip, supporting
// unencrypted entries, WinZip AES (AE-1/AE-2), and legacy PKWARE ZipCrypto.
func OpenArchiveFile(f *zip.File, password string) (io.ReadCloser, error) {
	return openArchiveFile(f, password)
}

// openArchiveFile opens a stdlib archive/zip entry, transparently handling:
//   - Unencrypted entries (f.Flags&1 == 0) via f.Open()
//   - WinZip AES (AE-1 / AE-2) encrypted entries (f.Flags&1 != 0 && f.Method == 99)
//   - Legacy PKWARE ZipCrypto encrypted entries (f.Flags&1 != 0 && f.Method != 99)
func openArchiveFile(f *zip.File, password string) (io.ReadCloser, error) {
	if f == nil {
		return nil, errors.New("zip: nil archive entry")
	}

	aesExtra, hasAESExtra := findZipExtraField(f.Extra, winZipAESExtraTag)

	// Unencrypted entry.
	if f.Flags&zipFlagEncrypted == 0 {
		if f.Method == winZipAESMethod || hasAESExtra {
			return nil, fmt.Errorf("zip: unencrypted entry %q has inconsistent WinZip AES metadata", f.Name)
		}
		return f.Open()
	}

	if password == "" {
		return nil, fmt.Errorf("zip: entry %q is encrypted but password is empty", f.Name)
	}

	// WinZip AES (AE-1 / AE-2).
	if f.Method == winZipAESMethod {
		if !hasAESExtra {
			return nil, fmt.Errorf("zip: entry %q uses method 99 but lacks 0x9901 AES extra field", f.Name)
		}
		return openWinZipAESFile(f, aesExtra, password)
	}

	// Legacy PKWARE traditional ZipCrypto.
	return openZipCryptoFile(f, password)
}

func findZipExtraField(extra []byte, wantTag uint16) ([]byte, bool) {
	for len(extra) >= 4 {
		tag := binary.LittleEndian.Uint16(extra[0:2])
		size := int(binary.LittleEndian.Uint16(extra[2:4]))
		extra = extra[4:]
		if size > len(extra) {
			return nil, false
		}
		if tag == wantTag {
			return extra[:size], true
		}
		extra = extra[size:]
	}
	return nil, false
}

func parseWinZipAESExtra(data []byte) (winZipAESMeta, error) {
	if len(data) < winZipAESMinExtraSize {
		return winZipAESMeta{}, fmt.Errorf("winzip aes: 0x9901 extra field too short (%d bytes)", len(data))
	}
	version := binary.LittleEndian.Uint16(data[0:2])
	if version != winZipAESVersion1 && version != winZipAESVersion2 {
		return winZipAESMeta{}, fmt.Errorf("winzip aes: unsupported AE version %d", version)
	}
	if data[2] != 'A' || data[3] != 'E' {
		return winZipAESMeta{}, fmt.Errorf("winzip aes: unsupported vendor ID %q", string(data[2:4]))
	}

	var saltLen, keyLen int
	switch data[4] {
	case 1: // AES-128
		saltLen, keyLen = 8, 16
	case 2: // AES-192
		saltLen, keyLen = 12, 24
	case 3: // AES-256
		saltLen, keyLen = 16, 32
	default:
		return winZipAESMeta{}, fmt.Errorf("winzip aes: unsupported encryption strength %d", data[4])
	}

	actualMethod := binary.LittleEndian.Uint16(data[5:7])
	if actualMethod != zip.Store && actualMethod != zip.Deflate {
		return winZipAESMeta{}, fmt.Errorf("winzip aes: unsupported compression method %d", actualMethod)
	}

	return winZipAESMeta{
		version:      version,
		saltLen:      saltLen,
		keyLen:       keyLen,
		actualMethod: actualMethod,
	}, nil
}

func openWinZipAESFile(f *zip.File, extra []byte, password string) (io.ReadCloser, error) {
	meta, err := parseWinZipAESExtra(extra)
	if err != nil {
		return nil, err
	}

	overhead := uint64(meta.saltLen + winZipPWVerifyLen + winZipAuthCodeLen)
	if f.CompressedSize64 < overhead {
		return nil, fmt.Errorf("winzip aes: entry %q compressed size %d is smaller than minimum overhead %d", f.Name, f.CompressedSize64, overhead)
	}
	cipherLen := f.CompressedSize64 - overhead

	raw, err := f.OpenRaw()
	if err != nil {
		return nil, fmt.Errorf("winzip aes: open raw payload for %q: %w", f.Name, err)
	}

	salt := make([]byte, meta.saltLen)
	if _, err := io.ReadFull(raw, salt); err != nil {
		return nil, fmt.Errorf("winzip aes: read salt for %q: %w", f.Name, err)
	}
	var pwVerify [winZipPWVerifyLen]byte
	if _, err := io.ReadFull(raw, pwVerify[:]); err != nil {
		return nil, fmt.Errorf("winzip aes: read password verifier for %q: %w", f.Name, err)
	}

	dk, err := pbkdf2.Key(sha1.New, password, salt, winZipPBKDF2Iters, 2*meta.keyLen+winZipPWVerifyLen)
	if err != nil {
		return nil, fmt.Errorf("winzip aes: derive key for %q: %w", f.Name, err)
	}

	encKey := dk[:meta.keyLen]
	macKey := dk[meta.keyLen : 2*meta.keyLen]
	expectedPWVerify := dk[2*meta.keyLen:]

	if !hmac.Equal(expectedPWVerify, pwVerify[:]) {
		return nil, fmt.Errorf("winzip aes: password verification failed for %q", f.Name)
	}

	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, fmt.Errorf("winzip aes: init cipher for %q: %w", f.Name, err)
	}

	aesReader := &winZipAESReader{
		raw:       raw,
		block:     block,
		mac:       hmac.New(sha1.New, macKey),
		remaining: cipherLen,
		ksOffset:  aes.BlockSize, // forces block 1 generation on first byte
	}
	aesReader.counter[0] = 1 // WinZip AES-CTR uses a 16-byte little-endian counter starting at 1.

	var (
		inner  io.Reader = aesReader
		closer io.Closer
	)
	if meta.actualMethod == zip.Deflate {
		fr := flate.NewReader(aesReader)
		inner = fr
		closer = fr
	}

	var crcHash hash.Hash32
	if meta.version == winZipAESVersion1 {
		crcHash = crc32.NewIEEE()
	}

	return &verifiedReadCloser{
		r:           inner,
		closer:      closer,
		finish:      aesReader.finishAndVerify,
		crc:         crcHash,
		expectedCRC: f.CRC32,
	}, nil
}

type winZipAESReader struct {
	raw       io.Reader
	block     cipher.Block
	mac       hash.Hash
	remaining uint64

	counter   [aes.BlockSize]byte
	keystream [aes.BlockSize]byte
	ksOffset  int

	verified bool
	err      error
}

func (r *winZipAESReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if r.remaining == 0 {
		if err := r.verifyAuthTag(); err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}

	toRead := len(p)
	if uint64(toRead) > r.remaining {
		toRead = int(r.remaining)
	}

	n, readErr := r.raw.Read(p[:toRead])
	if n > 0 {
		r.remaining -= uint64(n)
		_, _ = r.mac.Write(p[:n]) // WinZip AES computes HMAC-SHA1 over ciphertext (Encrypt-then-MAC).
		r.xorKeyStream(p[:n])
	}

	if readErr != nil {
		if readErr == io.EOF && r.remaining > 0 {
			r.err = io.ErrUnexpectedEOF
			return n, r.err
		}
		if readErr != io.EOF {
			r.err = readErr
			return n, r.err
		}
	}

	if r.remaining == 0 {
		if err := r.verifyAuthTag(); err != nil {
			return 0, err
		}
		return n, io.EOF
	}
	return n, nil
}

func (r *winZipAESReader) xorKeyStream(buf []byte) {
	i := 0
	for i < len(buf) {
		if r.ksOffset == aes.BlockSize {
			r.block.Encrypt(r.keystream[:], r.counter[:])
			incrementLECounter(&r.counter)
			r.ksOffset = 0
		}
		n := len(buf) - i
		avail := aes.BlockSize - r.ksOffset
		if n > avail {
			n = avail
		}
		for j := 0; j < n; j++ {
			buf[i+j] ^= r.keystream[r.ksOffset+j]
		}
		i += n
		r.ksOffset += n
	}
}

func incrementLECounter(ctr *[aes.BlockSize]byte) {
	for i := 0; i < aes.BlockSize; i++ {
		ctr[i]++
		if ctr[i] != 0 {
			return
		}
	}
}

func (r *winZipAESReader) finishAndVerify() error {
	if r.verified {
		return nil
	}
	if r.err != nil && r.err != io.EOF {
		return r.err
	}
	// Drain any remaining ciphertext bytes (e.g. if deflate stopped before exhausting ciphertext)
	// so HMAC covers the complete ciphertext before reading the trailing 10-byte auth code.
	if r.remaining > 0 {
		var discard [4096]byte
		for r.remaining > 0 {
			toRead := len(discard)
			if uint64(toRead) > r.remaining {
				toRead = int(r.remaining)
			}
			n, err := r.raw.Read(discard[:toRead])
			if n > 0 {
				r.remaining -= uint64(n)
				_, _ = r.mac.Write(discard[:n])
			}
			if err != nil {
				if err == io.EOF && r.remaining > 0 {
					r.err = io.ErrUnexpectedEOF
					return r.err
				}
				if err != io.EOF {
					r.err = err
					return r.err
				}
			}
		}
	}
	return r.verifyAuthTag()
}

func (r *winZipAESReader) verifyAuthTag() error {
	if r.verified {
		return nil
	}
	if r.err != nil && r.err != io.EOF {
		return r.err
	}
	var authCode [winZipAuthCodeLen]byte
	if _, err := io.ReadFull(r.raw, authCode[:]); err != nil {
		r.err = fmt.Errorf("winzip aes: read authentication code: %w", err)
		return r.err
	}
	expected := r.mac.Sum(nil)[:winZipAuthCodeLen]
	if !hmac.Equal(expected, authCode[:]) {
		r.err = errors.New("winzip aes: authentication code mismatch")
		return r.err
	}
	r.verified = true
	r.err = io.EOF
	return nil
}

// openZipCryptoFile implements legacy PKWARE traditional ZIP decryption.
func openZipCryptoFile(f *zip.File, password string) (io.ReadCloser, error) {
	if f.Method != zip.Store && f.Method != zip.Deflate {
		return nil, fmt.Errorf("zipcrypto: unsupported compression method %d for %q", f.Method, f.Name)
	}
	if f.CompressedSize64 < zipCryptoHeaderLen {
		return nil, fmt.Errorf("zipcrypto: entry %q compressed size %d is smaller than 12-byte header", f.Name, f.CompressedSize64)
	}

	raw, err := f.OpenRaw()
	if err != nil {
		return nil, fmt.Errorf("zipcrypto: open raw payload for %q: %w", f.Name, err)
	}

	zc := &zipCryptoReader{
		raw:       raw,
		remaining: f.CompressedSize64 - zipCryptoHeaderLen,
		keys:      [3]uint32{0x12345678, 0x23456789, 0x34567890},
	}
	for i := 0; i < len(password); i++ {
		zc.updateKeys(password[i])
	}

	var hdr [zipCryptoHeaderLen]byte
	if _, err := io.ReadFull(raw, hdr[:]); err != nil {
		return nil, fmt.Errorf("zipcrypto: read encryption header for %q: %w", f.Name, err)
	}
	for i := range hdr {
		plain := hdr[i] ^ zc.decryptByte()
		zc.updateKeys(plain)
		hdr[i] = plain
	}

	var expectedCheck byte
	if f.Flags&zipFlagDataDescriptor != 0 {
		expectedCheck = byte(f.ModifiedTime >> 8)
	} else {
		expectedCheck = byte(f.CRC32 >> 24)
	}
	if hdr[zipCryptoHeaderLen-1] != expectedCheck {
		return nil, fmt.Errorf("zipcrypto: password check failed for %q", f.Name)
	}

	var (
		inner  io.Reader = zc
		closer io.Closer
	)
	if f.Method == zip.Deflate {
		fr := flate.NewReader(zc)
		inner = fr
		closer = fr
	}

	return &verifiedReadCloser{
		r:           inner,
		closer:      closer,
		crc:         crc32.NewIEEE(),
		expectedCRC: f.CRC32,
	}, nil
}

type zipCryptoReader struct {
	raw       io.Reader
	remaining uint64
	keys      [3]uint32
	err       error
}

func (z *zipCryptoReader) updateKeys(b byte) {
	z.keys[0] = zipCryptoCRC32(z.keys[0], b)
	z.keys[1] = (z.keys[1]+(z.keys[0]&0xff))*134775813 + 1
	z.keys[2] = zipCryptoCRC32(z.keys[2], byte(z.keys[1]>>24))
}

func (z *zipCryptoReader) decryptByte() byte {
	temp := uint16(z.keys[2]) | 2
	return byte((uint32(temp) * uint32(temp^1)) >> 8)
}

func zipCryptoCRC32(crc uint32, b byte) uint32 {
	return (crc >> 8) ^ crc32.IEEETable[(crc^uint32(b))&0xff]
}

func (z *zipCryptoReader) Read(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if z.remaining == 0 {
		z.err = io.EOF
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}

	toRead := len(p)
	if uint64(toRead) > z.remaining {
		toRead = int(z.remaining)
	}

	n, err := z.raw.Read(p[:toRead])
	if n > 0 {
		z.remaining -= uint64(n)
		for i := 0; i < n; i++ {
			plain := p[i] ^ z.decryptByte()
			z.updateKeys(plain)
			p[i] = plain
		}
	}

	if err != nil {
		if err == io.EOF && z.remaining > 0 {
			z.err = io.ErrUnexpectedEOF
			return n, z.err
		}
		if err != io.EOF {
			z.err = err
			return n, z.err
		}
	}

	if z.remaining == 0 {
		z.err = io.EOF
		return n, io.EOF
	}
	return n, nil
}

type verifiedReadCloser struct {
	r           io.Reader
	closer      io.Closer
	finish      func() error
	crc         hash.Hash32
	expectedCRC uint32
	finalErr    error
}

func (v *verifiedReadCloser) Read(p []byte) (int, error) {
	if v.finalErr != nil {
		return 0, v.finalErr
	}

	n, err := v.r.Read(p)
	if n > 0 && v.crc != nil {
		_, _ = v.crc.Write(p[:n])
	}

	if err == io.EOF {
		if v.finish != nil {
			if ferr := v.finish(); ferr != nil {
				v.finalErr = ferr
				return 0, ferr
			}
		}
		if v.crc != nil && v.crc.Sum32() != v.expectedCRC {
			v.finalErr = fmt.Errorf("zip: CRC32 mismatch (got %08x, want %08x)", v.crc.Sum32(), v.expectedCRC)
			return 0, v.finalErr
		}
		v.finalErr = io.EOF
		return n, io.EOF
	}

	if err != nil {
		v.finalErr = err
	}
	return n, err
}

func (v *verifiedReadCloser) Close() error {
	if v.closer != nil {
		return v.closer.Close()
	}
	return nil
}
