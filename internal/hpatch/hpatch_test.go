//go:build windows

package hpatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestFindHPatchz(t *testing.T) {
	wantSum := sha256.Sum256(embeddedHPatchz)

	// Default fallback extracts to <TempDir>/aether-tools/hpatchz.exe.
	exe, err := FindHPatchz()
	if err != nil {
		t.Fatalf("FindHPatchz() failed: %v", err)
	}
	if !strings.EqualFold(filepath.Base(exe), "hpatchz.exe") {
		t.Fatalf("expected hpatchz.exe, got %q", exe)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("read %q failed: %v", exe, err)
	}
	if gotSum := sha256.Sum256(data); gotSum != wantSum {
		t.Fatalf("default extracted sha256 mismatch: got %x, want %x", gotSum, wantSum)
	}

	// Extra search dir extracts to <dir>/tools/hpatchz.exe with matching SHA256.
	tmpDir := t.TempDir()
	wantPath := filepath.Join(tmpDir, "tools", "hpatchz.exe")
	got, err := FindHPatchz(tmpDir)
	if err != nil {
		t.Fatalf("FindHPatchz(extraDir) failed: %v", err)
	}
	if got != wantPath {
		t.Fatalf("expected %q, got %q", wantPath, got)
	}
	data, err = os.ReadFile(got)
	if err != nil {
		t.Fatalf("read extracted %q failed: %v", got, err)
	}
	if gotSum := sha256.Sum256(data); gotSum != wantSum {
		t.Fatalf("extracted sha256 mismatch: got %x, want %x", gotSum, wantSum)
	}

	// Repeated call reuses the existing verified file without rewriting (modtime unchanged).
	infoBefore, err := os.Stat(got)
	if err != nil {
		t.Fatalf("stat before reuse failed: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	gotAgain, err := FindHPatchz(tmpDir)
	if err != nil {
		t.Fatalf("FindHPatchz(extraDir) repeat failed: %v", err)
	}
	if gotAgain != wantPath {
		t.Fatalf("expected %q, got %q", wantPath, gotAgain)
	}
	infoAfter, err := os.Stat(gotAgain)
	if err != nil {
		t.Fatalf("stat after reuse failed: %v", err)
	}
	if !infoAfter.ModTime().Equal(infoBefore.ModTime()) {
		t.Fatalf("expected modtime unchanged on reuse: before=%v after=%v", infoBefore.ModTime(), infoAfter.ModTime())
	}

	// Corrupted file (same size or different size) is detected by SHA256 mismatch and re-extracted.
	if err := os.WriteFile(wantPath, []byte("corrupted"), 0o755); err != nil {
		t.Fatal(err)
	}
	gotFixed, err := FindHPatchz(tmpDir)
	if err != nil {
		t.Fatalf("FindHPatchz(extraDir) after corruption failed: %v", err)
	}
	if gotFixed != wantPath {
		t.Fatalf("expected %q, got %q", wantPath, gotFixed)
	}
	data, err = os.ReadFile(gotFixed)
	if err != nil {
		t.Fatalf("read re-extracted %q failed: %v", gotFixed, err)
	}
	if gotSum := sha256.Sum256(data); gotSum != wantSum {
		t.Fatalf("re-extracted sha256 mismatch: got %x, want %x", gotSum, wantSum)
	}

	// Same-size corruption is also caught by SHA256 verification.
	corruptSameSize := bytes.Repeat([]byte{0xAA}, len(embeddedHPatchz))
	if err := os.WriteFile(wantPath, corruptSameSize, 0o755); err != nil {
		t.Fatal(err)
	}
	gotFixed2, err := FindHPatchz(tmpDir)
	if err != nil {
		t.Fatalf("FindHPatchz(extraDir) after same-size corruption failed: %v", err)
	}
	data, err = os.ReadFile(gotFixed2)
	if err != nil {
		t.Fatalf("read re-extracted (same-size) %q failed: %v", gotFixed2, err)
	}
	if gotSum := sha256.Sum256(data); gotSum != wantSum {
		t.Fatalf("re-extracted (same-size) sha256 mismatch: got %x, want %x", gotSum, wantSum)
	}
}

func TestHPatchzHelpRunsCleanly(t *testing.T) {
	exe, err := FindHPatchz()
	if err != nil {
		t.Fatalf("FindHPatchz() failed: %v", err)
	}
	cmd := exec.CommandContext(context.Background(), exe, "-h")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("hpatchz -h failed: %v\noutput: %s", err, string(out))
	}
	if !bytes.Contains(out, []byte("hpatchz")) {
		t.Fatalf("unexpected hpatchz -h output: %s", string(out))
	}
}

func TestApplyPatchInvalidAndMissingDiff(t *testing.T) {
	exe, err := FindHPatchz()
	if err != nil {
		t.Fatalf("FindHPatchz() failed: %v", err)
	}

	tmpDir := t.TempDir()
	oldFile := filepath.Join(tmpDir, "old.bin")
	if err := os.WriteFile(oldFile, []byte("hello old world"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Missing diff file.
	outMissing := filepath.Join(tmpDir, "sub", "out_missing.bin")
	if err := ApplyPatch(context.Background(), exe, oldFile, filepath.Join(tmpDir, "does_not_exist.diff"), outMissing); err == nil {
		t.Fatalf("expected error for missing diff file")
	}
	if _, err := os.Stat(outMissing); !os.IsNotExist(err) {
		t.Fatalf("expected no output file left behind for missing diff, stat err=%v", err)
	}
	assertNoTempFiles(t, filepath.Dir(outMissing))

	// Invalid diff file.
	badDiff := filepath.Join(tmpDir, "bad.diff")
	if err := os.WriteFile(badDiff, []byte("not a valid hdiff file"), 0o644); err != nil {
		t.Fatal(err)
	}
	outBad := filepath.Join(tmpDir, "out_bad.bin")
	if err := ApplyPatch(context.Background(), exe, oldFile, badDiff, outBad); err == nil {
		t.Fatalf("expected error for invalid diff file")
	}
	if _, err := os.Stat(outBad); !os.IsNotExist(err) {
		t.Fatalf("expected no output file left behind for invalid diff, stat err=%v", err)
	}
	assertNoTempFiles(t, tmpDir)
}

func TestApplyPatchValidHDIFF13(t *testing.T) {
	exe, err := FindHPatchz()
	if err != nil {
		t.Fatalf("FindHPatchz() failed: %v", err)
	}

	tmpDir := t.TempDir()
	oldData := []byte("hello ")
	newData := []byte("hello world!")

	oldFile := filepath.Join(tmpDir, "old.bin")
	if err := os.WriteFile(oldFile, oldData, 0o644); err != nil {
		t.Fatal(err)
	}

	// Minimal uncompressed HDIFF13 diff:
	//   1 cover: oldPos=0, newPos=0, length=len(oldData) ("hello ")
	//   rle_ctrlBuf: kByteRleType_rle0 (type 0) for len(oldData) bytes of 0x00 delta
	//   newDataDiff: "world!"
	diffBytes := buildMinimalHDIFF13(oldData, newData)
	diffFile := filepath.Join(tmpDir, "patch.hdiff")
	if err := os.WriteFile(diffFile, diffBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	outFile := filepath.Join(tmpDir, "nested", "new.bin")
	if err := ApplyPatch(context.Background(), exe, oldFile, diffFile, outFile); err != nil {
		t.Fatalf("ApplyPatch() failed: %v", err)
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read outFile failed: %v", err)
	}
	if !bytes.Equal(got, newData) {
		t.Fatalf("patched content mismatch: got %q, want %q", got, newData)
	}
	assertNoTempFiles(t, filepath.Dir(outFile))
}

func TestApplyPatchCancelledContext(t *testing.T) {
	exe, err := FindHPatchz()
	if err != nil {
		t.Fatalf("FindHPatchz() failed: %v", err)
	}
	tmpDir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	outFile := filepath.Join(tmpDir, "out_cancel.bin")
	err = ApplyPatch(ctx, exe, "", filepath.Join(tmpDir, "diff.bin"), outFile)
	if err == nil {
		t.Fatalf("expected error for canceled context")
	}
	if _, statErr := os.Stat(outFile); !os.IsNotExist(statErr) {
		t.Fatalf("expected no output file left behind, stat err=%v", statErr)
	}
	assertNoTempFiles(t, tmpDir)
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".hpatch-") && strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file found: %s", filepath.Join(dir, e.Name()))
		}
	}
}

// packUInt encodes v using HDiffPatch's big-endian 7-bit continuation varint.
func packUInt(buf *bytes.Buffer, v uint64) {
	var tmp [10]byte
	n := 0
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if n > 0 {
			b |= 0x80
		}
		tmp[n] = b
		n++
		if v == 0 {
			break
		}
	}
	for i := n - 1; i >= 0; i-- {
		buf.WriteByte(tmp[i])
	}
}

// buildMinimalHDIFF13 constructs a valid uncompressed HDIFF13 patch that copies
// oldData verbatim (cover at oldPos=0, newPos=0, len=len(oldData)) and appends
// newData[len(oldData):] via newDataDiff.
func buildMinimalHDIFF13(oldData, newData []byte) []byte {
	var coverBuf bytes.Buffer
	// inc_oldPos (sign bit 0 + 0)
	coverBuf.WriteByte(0x00)
	// inc_newPos = 0
	packUInt(&coverBuf, 0)
	// length = len(oldData)
	packUInt(&coverBuf, uint64(len(oldData)))

	var rleCtrlBuf bytes.Buffer
	// kByteRleType_rle0 (top 2 bits = 00) covers all newDataSize bytes of 0x00 delta.
	// Header byte encodes (type << 6) | (value with 1-bit continuation flag at bit 5).
	count := uint64(len(newData) - 1)
	if count < 32 {
		rleCtrlBuf.WriteByte(byte(count))
	} else {
		rleCtrlBuf.WriteByte(byte(0x20 | (count & 0x1f)))
		packUInt(&rleCtrlBuf, count>>5)
	}

	newDataDiff := newData[len(oldData):]

	var out bytes.Buffer
	out.WriteString("HDIFF13&")
	out.WriteByte(0x00) // empty compressType
	packUInt(&out, uint64(len(newData)))
	packUInt(&out, uint64(len(oldData)))
	packUInt(&out, 1) // coverCount
	packUInt(&out, uint64(coverBuf.Len()))
	packUInt(&out, 0) // compressed cover_buf size
	packUInt(&out, uint64(rleCtrlBuf.Len()))
	packUInt(&out, 0) // compressed rle_ctrlBuf size
	packUInt(&out, 0) // rle_codeBuf size
	packUInt(&out, 0) // compressed rle_codeBuf size
	packUInt(&out, uint64(len(newDataDiff)))
	packUInt(&out, 0) // compressed newDataDiff size

	out.Write(coverBuf.Bytes())
	out.Write(rleCtrlBuf.Bytes())
	out.Write(newDataDiff)
	return out.Bytes()
}
