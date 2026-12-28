//go:build windows

package genshin

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClampTargetFPS(t *testing.T) {
	cases := []struct {
		in   int
		want int
	}{
		{-10, 120},
		{0, 120},
		{30, 60},
		{59, 60},
		{60, 60},
		{90, 90},
		{120, 120},
		{240, 240},
		{360, 360},
		{500, 360},
	}
	for _, tc := range cases {
		if got := ClampTargetFPS(tc.in); got != tc.want {
			t.Fatalf("ClampTargetFPS(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseFPSUnlockConfig(t *testing.T) {
	// Nil/missing extra defaults to disabled + targetFPS=120.
	def := ParseFPSUnlockConfig(nil)
	if def.Enabled || def.AcknowledgedRisk || def.TargetFPS != 120 {
		t.Fatalf("unexpected default FPSUnlockOptions: %+v", def)
	}

	// JSON-style float64 map values (as produced by encoding/json unmarshaling into map[string]any).
	parsed := ParseFPSUnlockConfig(map[string]any{
		"fpsUnlock": map[string]any{
			"enabled":          true,
			"acknowledgedRisk": true,
			"targetFPS":        float64(144),
		},
	})
	if !parsed.Enabled || !parsed.AcknowledgedRisk || parsed.TargetFPS != 144 {
		t.Fatalf("unexpected parsed FPSUnlockOptions: %+v", parsed)
	}

	// Out-of-range targetFPS gets clamped, json.Number supported.
	clamped := ParseFPSUnlockConfig(map[string]any{
		"fpsUnlock": map[string]any{
			"enabled":   true,
			"targetFPS": json.Number("999"),
		},
	})
	if !clamped.Enabled || clamped.AcknowledgedRisk || clamped.TargetFPS != 360 {
		t.Fatalf("unexpected clamped FPSUnlockOptions: %+v", clamped)
	}
}

func TestPatternScan(t *testing.T) {
	buf := []byte{
		0x90, 0xB9, 0x3C, 0x00, 0x00, 0x00, 0xE8, 0x11,
		0x90, 0x7F, 0x0F, 0x8B, 0x05, 0xAA, 0xBB, 0xCC, 0xDD,
		0x90, 0xB9, 0x3C, 0x00, 0x00, 0x00, 0xE8, 0x22,
	}

	// Multiple exact hits
	hits := PatternScan(buf, []byte{0xB9, 0x3C, 0x00, 0x00, 0x00, 0xE8}, []byte("xxxxxx"))
	want := []int{1, 18}
	if !reflect.DeepEqual(hits, want) {
		t.Fatalf("PatternScan multiple hits = %v, want %v", hits, want)
	}

	// Single wildcard hit ('?' mask)
	wildHits := PatternScan(buf, []byte{0x7F, 0x0F, 0x8B, 0x05, 0x00, 0x00, 0x00, 0x00}, []byte("xxxx????"))
	if !reflect.DeepEqual(wildHits, []int{9}) {
		t.Fatalf("PatternScan wildcard hit = %v, want [9]", wildHits)
	}

	// Single wildcard hit (binary 1/0 mask)
	binWildHits := PatternScan(buf, []byte{0x7F, 0x0F, 0x8B, 0x05, 0x99, 0x99, 0x99, 0x99}, []byte{1, 1, 1, 1, 0, 0, 0, 0})
	if !reflect.DeepEqual(binWildHits, []int{9}) {
		t.Fatalf("PatternScan binary mask hit = %v, want [9]", binWildHits)
	}

	// Zero hits
	noHits := PatternScan(buf, []byte{0xDE, 0xAD, 0xBE, 0xEF}, []byte("xxxx"))
	if len(noHits) != 0 {
		t.Fatalf("PatternScan zero hits = %v, want empty", noHits)
	}
}

func TestResolveModernFPSRVA_ValidChainAndFailureModes(t *testing.T) {
	// Construct a synthetic 4KB x64 PE virtual image matching 34736384/genshin-fps-unlock's il2cpp chain:
	//   0x100: false positive B9 3C 00 00 00 E8 -> calls 0x180 which starts with 0xC3 (ret, NOT 0xE9 -> skipped!)
	//   0x120: real match    B9 3C 00 00 00 E8 -> calls 0x200 (starts with 0xE9 jmp -> 0x300)
	//   0x300:               E9 jmp -> 0x400 (second trampoline hop)
	//   0x400:               89 0D <disp32> (mov [rip+disp32], ecx) -> resolves to 0x800 (int32 FPS address)
	img := make([]byte, 0x1000)

	// False positive at 0x100 -> call 0x180
	copy(img[0x100:], []byte{0xB9, 0x3C, 0x00, 0x00, 0x00, 0xE8})
	binary.LittleEndian.PutUint32(img[0x106:], uint32(int32(0x180-(0x105+5))))
	img[0x180] = 0xC3 // ret (must be filtered out because not 0xE9)

	// True match at 0x120 -> call 0x200
	copy(img[0x120:], []byte{0xB9, 0x3C, 0x00, 0x00, 0x00, 0xE8})
	binary.LittleEndian.PutUint32(img[0x126:], uint32(int32(0x200-(0x125+5))))

	// Hop 1 at 0x200: E9 jmp -> 0x300
	img[0x200] = 0xE9
	binary.LittleEndian.PutUint32(img[0x201:], uint32(int32(0x300-(0x200+5))))

	// Hop 2 at 0x300: E9 jmp -> 0x400
	img[0x300] = 0xE9
	binary.LittleEndian.PutUint32(img[0x301:], uint32(int32(0x400-(0x300+5))))

	// Final instruction at 0x400: 89 0D <disp32> -> 0x800
	const wantTargetRVA = uint64(0x800)
	img[0x400] = 0x89
	img[0x401] = 0x0D
	binary.LittleEndian.PutUint32(img[0x402:], uint32(int32(wantTargetRVA-(0x400+6))))

	gotRVA, err := ResolveModernFPSRVAFromBuffer(img, 0x100, 0x100)
	if err != nil {
		t.Fatalf("ResolveModernFPSRVAFromBuffer valid chain failed: %v", err)
	}
	if gotRVA != wantTargetRVA {
		t.Fatalf("resolved RVA = 0x%x, want 0x%x", gotRVA, wantTargetRVA)
	}

	// Failure mode 1: out-of-bounds target RVA (points past end of 0x1000 image).
	badOOB := append([]byte(nil), img...)
	binary.LittleEndian.PutUint32(badOOB[0x402:], uint32(int32(0x2000-(0x400+6))))
	if _, err := ResolveModernFPSRVAFromBuffer(badOOB, 0x100, 0x100); err == nil {
		t.Fatalf("expected error for out-of-bounds target RVA, got nil")
	}

	// Failure mode 2: mismatched final opcode (not RIP-relative mov).
	badOp := append([]byte(nil), img...)
	badOp[0x400] = 0x90
	badOp[0x401] = 0x90
	if _, err := ResolveModernFPSRVAFromBuffer(badOp, 0x100, 0x100); err == nil {
		t.Fatalf("expected error for unexpected final opcode, got nil")
	}

	// Failure mode 3: no pattern match in buffer.
	emptyImg := make([]byte, 0x1000)
	if _, err := ResolveModernFPSRVAFromBuffer(emptyImg, 0x100, 0x100); err == nil {
		t.Fatalf("expected error on mismatched/empty buffer, got nil")
	}
}

func TestResolveLegacyUnityFPSRVA(t *testing.T) {
	img := make([]byte, 0x1000)
	// At 0x150: 7F 0F 8B 05 <disp32> -> resolves to 0x920
	const wantRVA = uint64(0x920)
	copy(img[0x150:], []byte{0x7F, 0x0F, 0x8B, 0x05})
	binary.LittleEndian.PutUint32(img[0x154:], uint32(int32(wantRVA-(0x152+6))))

	gotRVA, err := ResolveLegacyUnityFPSRVAFromBuffer(img, 0x100, 0x200)
	if err != nil {
		t.Fatalf("ResolveLegacyUnityFPSRVAFromBuffer failed: %v", err)
	}
	if gotRVA != wantRVA {
		t.Fatalf("legacy RVA = 0x%x, want 0x%x", gotRVA, wantRVA)
	}
}

type fakeProcessMemory struct {
	values     map[uintptr]int32
	writable   bool
	writeCalls int
}

func (f *fakeProcessMemory) ReadInt32(addr uintptr) (int32, error) {
	return f.values[addr], nil
}

func (f *fakeProcessMemory) WriteInt32(addr uintptr, val int32) error {
	f.writeCalls++
	f.values[addr] = val
	return nil
}

func (f *fakeProcessMemory) IsWritable(addr uintptr) (bool, error) {
	return f.writable, nil
}

func TestSafeApplyFPS_SafetyInvariantsZeroWritesOnFailure(t *testing.T) {
	const (
		modBase = uintptr(0x7FF600000000)
		modSize = uint32(0x10000)
		rva     = uint64(0x800)
		addr    = modBase + uintptr(rva)
	)

	// 1. Out-of-bounds RVA -> error, zero writes.
	mem := &fakeProcessMemory{values: map[uintptr]int32{addr: 60}, writable: true}
	if written, _, err := safeApplyFPS(mem, modBase, modSize, uint64(modSize)+0x10, 120); err == nil || written || mem.writeCalls != 0 {
		t.Fatalf("OOB RVA: written=%v err=%v writeCalls=%d; expected error and 0 writes", written, err, mem.writeCalls)
	}

	// 2. Non-writable page -> error, zero writes.
	memNonWritable := &fakeProcessMemory{values: map[uintptr]int32{addr: 60}, writable: false}
	if written, _, err := safeApplyFPS(memNonWritable, modBase, modSize, rva, 120); err == nil || written || memNonWritable.writeCalls != 0 {
		t.Fatalf("non-writable page: written=%v err=%v writeCalls=%d; expected error and 0 writes", written, err, memNonWritable.writeCalls)
	}

	// 3. Insane current int32 value (e.g. pointer/garbage 0x12345678) -> error, zero writes!
	memInsane := &fakeProcessMemory{values: map[uintptr]int32{addr: 0x12345678}, writable: true}
	if written, _, err := safeApplyFPS(memInsane, modBase, modSize, rva, 120); err == nil || written || memInsane.writeCalls != 0 {
		t.Fatalf("insane current value: written=%v err=%v writeCalls=%d; expected error and 0 writes", written, err, memInsane.writeCalls)
	}

	// 4. Valid current value (60) -> writes 120 once, then skips redundant write on second call.
	memOK := &fakeProcessMemory{values: map[uintptr]int32{addr: 60}, writable: true}
	written, prev, err := safeApplyFPS(memOK, modBase, modSize, rva, 120)
	if err != nil || !written || prev != 60 || memOK.values[addr] != 120 || memOK.writeCalls != 1 {
		t.Fatalf("valid write failed: written=%v prev=%d err=%v val=%d writeCalls=%d", written, prev, err, memOK.values[addr], memOK.writeCalls)
	}
	written2, prev2, err2 := safeApplyFPS(memOK, modBase, modSize, rva, 120)
	if err2 != nil || written2 || prev2 != 120 || memOK.writeCalls != 1 {
		t.Fatalf("idempotent check failed: written=%v prev=%d err=%v writeCalls=%d", written2, prev2, err2, memOK.writeCalls)
	}

	// 5. Unity default -1 is accepted as sane and updated to targetFPS.
	memNegOne := &fakeProcessMemory{values: map[uintptr]int32{addr: -1}, writable: true}
	written3, prev3, err3 := safeApplyFPS(memNegOne, modBase, modSize, rva, 144)
	if err3 != nil || !written3 || prev3 != -1 || memNegOne.values[addr] != 144 {
		t.Fatalf("-1 default write failed: written=%v prev=%d err=%v val=%d", written3, prev3, err3, memNegOne.values[addr])
	}
}

func TestAppendFPSLog(t *testing.T) {
	dir := t.TempDir()
	appendFPSLog(dir, "ERROR: pattern mismatch %d", 42)
	raw, err := os.ReadFile(filepath.Join(dir, fpsLogFileName))
	if err != nil {
		t.Fatalf("ReadFile fps-unlock.log failed: %v", err)
	}
	if !strings.Contains(string(raw), "ERROR: pattern mismatch 42") {
		t.Fatalf("unexpected log contents: %q", string(raw))
	}
}

