//go:build windows

package genshin

import (
	"context"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"aether/internal/config"
	"aether/internal/model"
)

const (
	// DefaultTargetFPS is the default unlocked frame rate when targetFPS <= 0.
	DefaultTargetFPS = 120
	// MinTargetFPS is the minimum allowed target FPS.
	MinTargetFPS = 60
	// MaxTargetFPS is the maximum allowed target FPS.
	MaxTargetFPS = 360

	fpsLogFileName      = "fps-unlock.log"
	legacyUnityDLLName  = "UnityPlayer.dll"
	maxJumpChainHops    = 16
	minSaneCurrentFPS   = -1
	maxSaneCurrentFPS   = 1000
	imageScnMemWrite    = 0x80000000
	moduleWaitTimeout   = 30 * time.Second
	modulePollInterval  = 500 * time.Millisecond
	maintainWaitTimeout = 1000 // milliseconds for WaitForSingleObject
)

// Patterns derived from 34736384/genshin-fps-unlock (UnlockerStub/dllmain.cpp & legacy ProcessService.cs):
// - Modern merged YuanShen.exe (v4.8+ / v5.x-v7.x): "B9 3C 00 00 00 E8" inside PE section "il2cpp"
//   (`mov ecx, 60; call rel32` -> target begins with 0xE9 -> follow 0xE8/0xE9 chain -> RIP-relative int32).
// - Legacy UnityPlayer.dll fallback: "7F 0F 8B 05 ? ? ? ?" inside ".text".
var (
	modernFPSPattern = []byte{0xB9, 0x3C, 0x00, 0x00, 0x00, 0xE8}
	modernFPSMask    = []byte("xxxxxx")

	legacyUnityPattern = []byte{0x7F, 0x0F, 0x8B, 0x05, 0x00, 0x00, 0x00, 0x00}
	legacyUnityMask    = []byte("xxxx????")
)

// FPSUnlockOptions represents Genshin Impact FPS unlock configuration extracted from Extra maps.
type FPSUnlockOptions struct {
	TargetFPS        int
	AcknowledgedRisk bool
	Enabled          bool
}

// ClampTargetFPS clamps fps to safe bounds [60, 360] (defaults to 120 when <= 0).
func ClampTargetFPS(fps int) int {
	if fps <= 0 {
		return DefaultTargetFPS
	}
	if fps < MinTargetFPS {
		return MinTargetFPS
	}
	if fps > MaxTargetFPS {
		return MaxTargetFPS
	}
	return fps
}

// ParseFPSUnlockConfig extracts FPSUnlockOptions from a GameConfig/LaunchOptions Extra map cleanly.
func ParseFPSUnlockConfig(extra map[string]any) FPSUnlockOptions {
	out := FPSUnlockOptions{
		TargetFPS: DefaultTargetFPS,
	}
	if extra == nil {
		return out
	}
	raw, ok := extra["fpsUnlock"]
	if !ok || raw == nil {
		return out
	}

	switch v := raw.(type) {
	case FPSUnlockOptions:
		v.TargetFPS = ClampTargetFPS(v.TargetFPS)
		return v
	case *FPSUnlockOptions:
		if v == nil {
			return out
		}
		cp := *v
		cp.TargetFPS = ClampTargetFPS(cp.TargetFPS)
		return cp
	case map[string]any:
		if b, ok := parseAnyBool(v["enabled"]); ok {
			out.Enabled = b
		}
		if b, ok := parseAnyBool(v["acknowledgedRisk"]); ok {
			out.AcknowledgedRisk = b
		}
		if n, ok := parseAnyInt(v["targetFPS"]); ok {
			out.TargetFPS = ClampTargetFPS(n)
		}
		return out
	default:
		return out
	}
}

func parseAnyBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(x))
		if err == nil {
			return b, true
		}
	}
	return false, false
}

func parseAnyInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int32:
		return int(x), true
	case int64:
		return int(x), true
	case uint:
		return int(x), true
	case uint32:
		return int(x), true
	case uint64:
		return int(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int(math.Round(x)), true
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return int(i), true
		}
		if f, err := x.Float64(); err == nil {
			return int(math.Round(f)), true
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return i, true
		}
	}
	return 0, false
}

// PatternScan scans buf for all occurrences of pattern using mask.
// A mask byte of '?' or 0 acts as a wildcard; any other byte (e.g. 'x' or 1) requires an exact match.
func PatternScan(buf []byte, pattern []byte, mask []byte) []int {
	if len(pattern) == 0 || len(pattern) != len(mask) || len(buf) < len(pattern) {
		return nil
	}

	limit := len(buf) - len(pattern)
	firstWild := mask[0] == '?' || mask[0] == 0
	firstByte := pattern[0]

	var matches []int
	for i := 0; i <= limit; i++ {
		if !firstWild && buf[i] != firstByte {
			continue
		}
		matched := true
		for j := 1; j < len(pattern); j++ {
			if mask[j] == '?' || mask[j] == 0 {
				continue
			}
			if buf[i+j] != pattern[j] {
				matched = false
				break
			}
		}
		if matched {
			matches = append(matches, i)
		}
	}
	return matches
}

// rvaImage abstracts reading bytes by relative virtual address (RVA) from a PE image
// (either synthetic buffer, on-disk PE file, or remote process memory).
type rvaImage interface {
	ReadAtRVA(rva uint64, size int) ([]byte, bool)
	ImageSize() uint64
}

type flatRVAImage struct {
	data []byte
}

func (f *flatRVAImage) ReadAtRVA(rva uint64, size int) ([]byte, bool) {
	if size < 0 || rva > uint64(len(f.data)) || uint64(size) > uint64(len(f.data))-rva {
		return nil, false
	}
	return f.data[rva : rva+uint64(size)], true
}

func (f *flatRVAImage) ImageSize() uint64 {
	return uint64(len(f.data))
}

type peSectionInfo struct {
	name            string
	virtualAddress  uint64
	virtualSize     uint64
	rawOffset       uint64
	rawSize         uint64
	characteristics uint32
}

type peDiskImage struct {
	file      *os.File
	sections  []peSectionInfo
	imageSize uint64
}

func openPEDiskImage(path string) (*peDiskImage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	pf, err := pe.NewFile(f)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("parse PE %s: %w", path, err)
	}

	var imageSize uint64
	if opt64, ok := pf.OptionalHeader.(*pe.OptionalHeader64); ok {
		imageSize = uint64(opt64.SizeOfImage)
	} else if opt32, ok := pf.OptionalHeader.(*pe.OptionalHeader32); ok {
		imageSize = uint64(opt32.SizeOfImage)
	}

	sections := make([]peSectionInfo, 0, len(pf.Sections))
	for _, s := range pf.Sections {
		vsize := uint64(s.VirtualSize)
		if vsize == 0 {
			vsize = uint64(s.Size)
		}
		end := uint64(s.VirtualAddress) + vsize
		if end > imageSize {
			imageSize = end
		}
		sections = append(sections, peSectionInfo{
			name:            strings.TrimRight(s.Name, "\x00"),
			virtualAddress:  uint64(s.VirtualAddress),
			virtualSize:     vsize,
			rawOffset:       uint64(s.Offset),
			rawSize:         uint64(s.Size),
			characteristics: s.Characteristics,
		})
	}

	return &peDiskImage{
		file:      f,
		sections:  sections,
		imageSize: imageSize,
	}, nil
}

func (p *peDiskImage) Close() error {
	if p == nil || p.file == nil {
		return nil
	}
	return p.file.Close()
}

func (p *peDiskImage) ImageSize() uint64 {
	return p.imageSize
}

func (p *peDiskImage) FindSection(name string) (peSectionInfo, bool) {
	for _, s := range p.sections {
		if s.name == name {
			return s, true
		}
	}
	return peSectionInfo{}, false
}

func (p *peDiskImage) ReadSectionBytes(sec peSectionInfo) ([]byte, error) {
	if sec.rawSize == 0 {
		return nil, fmt.Errorf("PE section %q has zero raw size", sec.name)
	}
	buf := make([]byte, sec.rawSize)
	if _, err := p.file.ReadAt(buf, int64(sec.rawOffset)); err != nil {
		return nil, fmt.Errorf("read PE section %q: %w", sec.name, err)
	}
	return buf, nil
}

func (p *peDiskImage) ReadAtRVA(rva uint64, size int) ([]byte, bool) {
	if size <= 0 || rva >= p.imageSize {
		return nil, false
	}
	for _, s := range p.sections {
		if rva >= s.virtualAddress && rva < s.virtualAddress+s.rawSize {
			rel := rva - s.virtualAddress
			if uint64(size) > s.rawSize-rel {
				return nil, false
			}
			buf := make([]byte, size)
			if _, err := p.file.ReadAt(buf, int64(s.rawOffset+rel)); err != nil {
				return nil, false
			}
			return buf, true
		}
	}
	return nil, false
}

func (p *peDiskImage) IsWritableRVA(rva uint64, size uint64) bool {
	for _, s := range p.sections {
		span := s.virtualSize
		if s.rawSize > span {
			span = s.rawSize
		}
		if rva >= s.virtualAddress && rva+size <= s.virtualAddress+span {
			return (s.characteristics & imageScnMemWrite) != 0
		}
	}
	return false
}

// ResolveModernFPSRVAFromBuffer scans scanBuf (located at scanBaseRVA inside the virtual image imgBuf)
// using the 34736384/genshin-fps-unlock v4.8+ / v5.x-v7.x il2cpp signature and RIP-relative chain resolver.
func ResolveModernFPSRVAFromBuffer(imgBuf []byte, scanBaseRVA uint64, scanSize uint64) (uint64, error) {
	if scanBaseRVA > uint64(len(imgBuf)) || scanSize > uint64(len(imgBuf))-scanBaseRVA {
		return 0, fmt.Errorf("scan range [0x%x, 0x%x) exceeds image size 0x%x", scanBaseRVA, scanBaseRVA+scanSize, len(imgBuf))
	}
	img := &flatRVAImage{data: imgBuf}
	return resolveModernFPSRVA(img, imgBuf[scanBaseRVA:scanBaseRVA+scanSize], scanBaseRVA)
}

// ResolveLegacyUnityFPSRVAFromBuffer scans scanBuf (located at scanBaseRVA inside imgBuf)
// using the legacy UnityPlayer.dll FPS signature ("7F 0F 8B 05 ? ? ? ?").
func ResolveLegacyUnityFPSRVAFromBuffer(imgBuf []byte, scanBaseRVA uint64, scanSize uint64) (uint64, error) {
	if scanBaseRVA > uint64(len(imgBuf)) || scanSize > uint64(len(imgBuf))-scanBaseRVA {
		return 0, fmt.Errorf("scan range [0x%x, 0x%x) exceeds image size 0x%x", scanBaseRVA, scanBaseRVA+scanSize, len(imgBuf))
	}
	img := &flatRVAImage{data: imgBuf}
	return resolveLegacyUnityFPSRVA(img, imgBuf[scanBaseRVA:scanBaseRVA+scanSize], scanBaseRVA)
}

func resolveModernFPSRVA(img rvaImage, scanBuf []byte, scanBaseRVA uint64) (uint64, error) {
	hits := PatternScan(scanBuf, modernFPSPattern, modernFPSMask)
	if len(hits) == 0 {
		return 0, fmt.Errorf("未找到现代原神 FPS 特征码 (B9 3C 00 00 00 E8)")
	}

	var matchedCallRVA uint64
	found := false
	for _, off := range hits {
		callRVA := scanBaseRVA + uint64(off) + 5
		callBytes, ok := img.ReadAtRVA(callRVA, 5)
		if !ok || callBytes[0] != 0xE8 {
			continue
		}
		disp := int32(binary.LittleEndian.Uint32(callBytes[1:5]))
		dest := int64(callRVA) + int64(disp) + 5
		if dest < 0 || uint64(dest) >= img.ImageSize() {
			continue
		}
		destByte, ok := img.ReadAtRVA(uint64(dest), 1)
		if !ok || destByte[0] != 0xE9 {
			continue
		}
		matchedCallRVA = callRVA
		found = true
		break
	}
	if !found {
		return 0, fmt.Errorf("特征码命中 %d 处，但无匹配 0xE9 跳转链的有效入口", len(hits))
	}

	rip := matchedCallRVA
	for hop := 0; hop < maxJumpChainHops; hop++ {
		ins, ok := img.ReadAtRVA(rip, 5)
		if !ok {
			return 0, fmt.Errorf("跳转链解析越界 (rip=0x%x)", rip)
		}
		if ins[0] != 0xE8 && ins[0] != 0xE9 {
			break
		}
		disp := int32(binary.LittleEndian.Uint32(ins[1:5]))
		next := int64(rip) + int64(disp) + 5
		if next < 0 || uint64(next) >= img.ImageSize() {
			return 0, fmt.Errorf("跳转链目标 RVA 越界 (rip=0x%x -> next=0x%x, imageSize=0x%x)", rip, next, img.ImageSize())
		}
		rip = uint64(next)
		if hop == maxJumpChainHops-1 {
			return 0, fmt.Errorf("跳转链超过最大深度 (%d)", maxJumpChainHops)
		}
	}

	// Expect a 6-byte RIP-relative 32-bit mov instruction: 89/8B <mod=00, rm=101> <disp32>
	finalIns, ok := img.ReadAtRVA(rip, 6)
	if !ok {
		return 0, fmt.Errorf("无法读取最终指令字节 (rip=0x%x)", rip)
	}
	if (finalIns[0] != 0x89 && finalIns[0] != 0x8B) || (finalIns[1]&0xC7) != 0x05 {
		return 0, fmt.Errorf("最终指令不是预期的 RIP 相对寻址 mov (rip=0x%x, bytes=%02X %02X)", rip, finalIns[0], finalIns[1])
	}

	disp := int32(binary.LittleEndian.Uint32(finalIns[2:6]))
	target := int64(rip) + int64(disp) + 6
	if target <= 0 || uint64(target)+4 > img.ImageSize() {
		return 0, fmt.Errorf("解析出的 FPS RVA 越界 (target=0x%x, imageSize=0x%x)", target, img.ImageSize())
	}
	return uint64(target), nil
}

func resolveLegacyUnityFPSRVA(img rvaImage, scanBuf []byte, scanBaseRVA uint64) (uint64, error) {
	hits := PatternScan(scanBuf, legacyUnityPattern, legacyUnityMask)
	if len(hits) == 0 {
		return 0, fmt.Errorf("未找到 UnityPlayer.dll FPS 特征码 (7F 0F 8B 05 ? ? ? ?)")
	}

	for _, off := range hits {
		rip := scanBaseRVA + uint64(off) + 2
		ins, ok := img.ReadAtRVA(rip, 6)
		if !ok || ins[0] != 0x8B || ins[1] != 0x05 {
			continue
		}
		disp := int32(binary.LittleEndian.Uint32(ins[2:6]))
		target := int64(rip) + int64(disp) + 6
		if target <= 0 || uint64(target)+4 > img.ImageSize() {
			continue
		}
		return uint64(target), nil
	}
	return 0, fmt.Errorf("UnityPlayer.dll 特征码解析结果全部越界")
}

type fpsTargetPlan struct {
	moduleName string
	rva        uint64
	source     string
	il2cppSec  *peSectionInfo
}

func resolveFPSTargetFromDisk(gameDir string) (fpsTargetPlan, error) {
	exePath := filepath.Join(gameDir, ExeName)
	peImg, err := openPEDiskImage(exePath)
	if err != nil {
		return fpsTargetPlan{}, err
	}
	defer peImg.Close()

	if sec, ok := peImg.FindSection("il2cpp"); ok {
		secCopy := sec
		secBytes, readErr := peImg.ReadSectionBytes(sec)
		if readErr == nil {
			if rva, scanErr := resolveModernFPSRVA(peImg, secBytes, sec.virtualAddress); scanErr == nil {
				if peImg.IsWritableRVA(rva, 4) {
					return fpsTargetPlan{
						moduleName: ExeName,
						rva:        rva,
						source:     "YuanShen.exe(disk:il2cpp)",
						il2cppSec:  &secCopy,
					}, nil
				}
				return fpsTargetPlan{moduleName: ExeName, il2cppSec: &secCopy}, fmt.Errorf("磁盘 PE 解析的 RVA 0x%x 不在可写节内", rva)
			} else {
				// Return il2cpp section metadata so live-process fallback can check decrypted il2cpp if needed.
				return fpsTargetPlan{moduleName: ExeName, il2cppSec: &secCopy}, scanErr
			}
		}
		return fpsTargetPlan{moduleName: ExeName, il2cppSec: &secCopy}, readErr
	}

	// Fallback for pre-4.8 installations that still ship a separate UnityPlayer.dll.
	unityPath := filepath.Join(gameDir, legacyUnityDLLName)
	if model.IsRegularFile(unityPath) {
		unityPE, uErr := openPEDiskImage(unityPath)
		if uErr != nil {
			return fpsTargetPlan{}, fmt.Errorf("YuanShen.exe 无 il2cpp 节，且解析 UnityPlayer.dll 失败: %w", uErr)
		}
		defer unityPE.Close()

		textSec, hasText := unityPE.FindSection(".text")
		if !hasText {
			return fpsTargetPlan{}, fmt.Errorf("UnityPlayer.dll 缺少 .text 节")
		}
		textBytes, readErr := unityPE.ReadSectionBytes(textSec)
		if readErr != nil {
			return fpsTargetPlan{}, readErr
		}
		rva, scanErr := resolveLegacyUnityFPSRVA(unityPE, textBytes, textSec.virtualAddress)
		if scanErr != nil {
			return fpsTargetPlan{}, scanErr
		}
		if !unityPE.IsWritableRVA(rva, 4) {
			return fpsTargetPlan{}, fmt.Errorf("UnityPlayer.dll 解析的 RVA 0x%x 不在可写节内", rva)
		}
		return fpsTargetPlan{
			moduleName: legacyUnityDLLName,
			rva:        rva,
			source:     "UnityPlayer.dll(disk:.text)",
		}, nil
	}

	return fpsTargetPlan{}, fmt.Errorf("YuanShen.exe 中未找到 il2cpp 节，且不存在 UnityPlayer.dll")
}

// processMemory abstracts safe memory read/write/protection inspection for both real processes and unit tests.
type processMemory interface {
	ReadInt32(addr uintptr) (int32, error)
	WriteInt32(addr uintptr, val int32) error
	IsWritable(addr uintptr) (bool, error)
}

func isSaneFPSValue(val int32) bool {
	return val == minSaneCurrentFPS || (val >= 0 && val <= maxSaneCurrentFPS)
}

// safeApplyFPS validates address bounds, writable page protection, and current int32 sanity
// before ever writing targetFPS to memory.
// Returns (written, currentBefore, err). On any safety failure, written is guaranteed false.
func safeApplyFPS(mem processMemory, moduleBase uintptr, moduleSize uint32, rva uint64, targetFPS int) (bool, int32, error) {
	if moduleBase == 0 || moduleSize == 0 {
		return false, 0, fmt.Errorf("无效的模块基址或大小 (base=0x%x, size=0x%x)", moduleBase, moduleSize)
	}
	if rva == 0 || rva+4 > uint64(moduleSize) {
		return false, 0, fmt.Errorf("目标 RVA 0x%x 超出模块映像边界 (size=0x%x)", rva, moduleSize)
	}

	targetAddr := moduleBase + uintptr(rva)
	moduleEnd := moduleBase + uintptr(moduleSize)
	if targetAddr < moduleBase || targetAddr+4 > moduleEnd {
		return false, 0, fmt.Errorf("目标地址 0x%x 超出模块范围 [0x%x, 0x%x)", targetAddr, moduleBase, moduleEnd)
	}

	writable, err := mem.IsWritable(targetAddr)
	if err != nil {
		return false, 0, fmt.Errorf("检查目标内存页保护属性失败 (addr=0x%x): %w", targetAddr, err)
	}
	if !writable {
		return false, 0, fmt.Errorf("目标地址 0x%x 所在内存页不可写，已中止写入", targetAddr)
	}

	current, err := mem.ReadInt32(targetAddr)
	if err != nil {
		return false, 0, fmt.Errorf("读取当前 FPS 值失败 (addr=0x%x): %w", targetAddr, err)
	}
	if !isSaneFPSValue(current) {
		return false, current, fmt.Errorf("目标地址 0x%x 当前值 %d 超出安全合理范围 [-1, 1000]，已中止写入", targetAddr, current)
	}

	desired := int32(ClampTargetFPS(targetFPS))
	if current == desired {
		return false, current, nil
	}
	if err := mem.WriteInt32(targetAddr, desired); err != nil {
		return false, current, fmt.Errorf("写入目标 FPS=%d 失败 (addr=0x%x): %w", desired, targetAddr, err)
	}
	return true, current, nil
}

type winProcessMemory struct {
	handle windows.Handle
}

func (m *winProcessMemory) ReadInt32(addr uintptr) (int32, error) {
	var buf [4]byte
	var n uintptr
	if err := windows.ReadProcessMemory(m.handle, addr, &buf[0], uintptr(len(buf)), &n); err != nil {
		return 0, err
	}
	if n != 4 {
		return 0, fmt.Errorf("short ReadProcessMemory: got %d bytes", n)
	}
	return int32(binary.LittleEndian.Uint32(buf[:])), nil
}

func (m *winProcessMemory) WriteInt32(addr uintptr, val int32) error {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], uint32(val))
	var n uintptr
	if err := windows.WriteProcessMemory(m.handle, addr, &buf[0], uintptr(len(buf)), &n); err != nil {
		return err
	}
	if n != 4 {
		return fmt.Errorf("short WriteProcessMemory: wrote %d bytes", n)
	}
	return nil
}

func (m *winProcessMemory) IsWritable(addr uintptr) (bool, error) {
	var mbi windows.MemoryBasicInformation
	if err := windows.VirtualQueryEx(m.handle, addr, &mbi, unsafe.Sizeof(mbi)); err != nil {
		return false, err
	}
	if mbi.State != windows.MEM_COMMIT {
		return false, nil
	}
	if (mbi.Protect & windows.PAGE_GUARD) != 0 {
		return false, nil
	}
	baseProtect := mbi.Protect & 0xFF
	switch baseProtect {
	case windows.PAGE_READWRITE,
		windows.PAGE_WRITECOPY,
		windows.PAGE_EXECUTE_READWRITE,
		windows.PAGE_EXECUTE_WRITECOPY:
		return true, nil
	default:
		return false, nil
	}
}

type remoteRVAImage struct {
	handle     windows.Handle
	moduleBase uintptr
	moduleSize uint64
}

func (r *remoteRVAImage) ReadAtRVA(rva uint64, size int) ([]byte, bool) {
	if size <= 0 || rva >= r.moduleSize || uint64(size) > r.moduleSize-rva {
		return nil, false
	}
	buf := make([]byte, size)
	var n uintptr
	if err := windows.ReadProcessMemory(r.handle, r.moduleBase+uintptr(rva), &buf[0], uintptr(size), &n); err != nil || n != uintptr(size) {
		return nil, false
	}
	return buf, true
}

func (r *remoteRVAImage) ImageSize() uint64 {
	return r.moduleSize
}

func findProcessModule(pid uint32, moduleName string) (base uintptr, size uint32, ok bool, err error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
	if err != nil {
		return 0, 0, false, err
	}
	defer windows.CloseHandle(snap)

	var me windows.ModuleEntry32
	me.Size = uint32(unsafe.Sizeof(me))
	if err := windows.Module32First(snap, &me); err != nil {
		return 0, 0, false, err
	}

	target := strings.ToLower(moduleName)
	for {
		name := strings.ToLower(windows.UTF16ToString(me.Module[:]))
		if name == target {
			return me.ModBaseAddr, me.ModBaseSize, true, nil
		}
		if err := windows.Module32Next(snap, &me); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return 0, 0, false, err
		}
	}
	return 0, 0, false, nil
}

func waitForProcessModule(ctx context.Context, hProc windows.Handle, pid uint32, moduleName string, timeout time.Duration) (uintptr, uint32, error) {
	deadline := time.Now().Add(timeout)
	for {
		if !isHandleAlive(hProc) {
			return 0, 0, fmt.Errorf("游戏进程 (PID=%d) 在模块 %s 加载前已退出", pid, moduleName)
		}
		base, size, ok, _ := findProcessModule(pid, moduleName)
		if ok && base != 0 && size > 0 {
			return base, size, nil
		}
		if time.Now().After(deadline) {
			return 0, 0, fmt.Errorf("等待模块 %s 加载超时 (%v)", moduleName, timeout)
		}
		if err := sleepWithContext(ctx, modulePollInterval); err != nil {
			return 0, 0, err
		}
	}
}

func isHandleAlive(h windows.Handle) bool {
	if h == 0 {
		return false
	}
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

func appendFPSLog(dataDir, format string, args ...any) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return
	}
	line := fmt.Sprintf("[%s] %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
	f, err := os.OpenFile(filepath.Join(dataDir, fpsLogFileName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

// LaunchWithFPSUnlock launches YuanShen.exe (using cfg + opts) and runs the pure-Go headless FPS maintenance loop
// until YuanShen.exe exits (or ctx is canceled). Writes diagnostic log to `<dataDir>/fps-unlock.log` on error/exit.
//
// SAFETY INVARIANT: If signature scanning fails or resolves an invalid/out-of-range/non-writable/insane address,
// it NEVER writes memory — it logs a clear diagnostic reason and exits cleanly without disturbing the running game.
func (g *Game) LaunchWithFPSUnlock(ctx context.Context, dataDir string, cfg config.GameConfig, opts model.LaunchOptions, targetFPS int) error {
	if !ValidateDir(cfg.GameDir) {
		err := fmt.Errorf("无效的原神安装目录: %q (缺少 %s)", cfg.GameDir, ExeName)
		appendFPSLog(dataDir, "ERROR: %v", err)
		return err
	}

	targetFPS = ClampTargetFPS(targetFPS)
	exePath := filepath.Join(cfg.GameDir, ExeName)
	args := BuildArgsWithConfig(cfg, opts)

	// Pre-scan disk PE before launching so we avoid bulk remote process reads whenever possible.
	plan, diskScanErr := resolveFPSTargetFromDisk(cfg.GameDir)
	if diskScanErr != nil {
		appendFPSLog(dataDir, "INFO: 磁盘 PE 特征码预扫描未命中 (%v)，启动后将尝试安全校验", diskScanErr)
	} else {
		appendFPSLog(dataDir, "INFO: 磁盘 PE 预扫描命中 module=%s rva=0x%x source=%s", plan.moduleName, plan.rva, plan.source)
	}

	cmd := exec.Command(exePath, args...)
	cmd.Dir = cfg.GameDir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		err = fmt.Errorf("启动 %s 失败: %w", ExeName, err)
		appendFPSLog(dataDir, "ERROR: %v", err)
		return err
	}

	pid := uint32(cmd.Process.Pid)
	_ = cmd.Process.Release()
	appendFPSLog(dataDir, "INFO: 已启动 %s (PID=%d, targetFPS=%d)", ExeName, pid, targetFPS)

	const desiredAccess = windows.PROCESS_VM_READ |
		windows.PROCESS_VM_WRITE |
		windows.PROCESS_VM_OPERATION |
		windows.PROCESS_QUERY_INFORMATION |
		windows.SYNCHRONIZE

	hProc, err := windows.OpenProcess(desiredAccess, false, pid)
	if err != nil {
		err = fmt.Errorf("无法打开原神进程句柄 (PID=%d，请确认以管理员权限运行): %w", pid, err)
		appendFPSLog(dataDir, "ERROR: %v (安全退出，未写入内存，游戏继续运行)", err)
		return err
	}
	defer windows.CloseHandle(hProc)

	targetModule := plan.moduleName
	if targetModule == "" {
		targetModule = ExeName
	}

	moduleBase, moduleSize, err := waitForProcessModule(ctx, hProc, pid, targetModule, moduleWaitTimeout)
	if err != nil {
		appendFPSLog(dataDir, "ERROR: %v (安全退出，未写入内存)", err)
		return err
	}
	appendFPSLog(dataDir, "INFO: 已定位模块 %s base=0x%x size=0x%x", targetModule, moduleBase, moduleSize)

	// If disk PE scan failed but YuanShen.exe has an il2cpp section (e.g., decrypted in memory after launch),
	// attempt a bounded live-section scan (with brief startup retry) before giving up safely.
	targetRVA := plan.rva
	if targetRVA == 0 && plan.il2cppSec != nil {
		remoteImg := &remoteRVAImage{
			handle:     hProc,
			moduleBase: moduleBase,
			moduleSize: uint64(moduleSize),
		}
		sec := plan.il2cppSec
		scanSize := sec.virtualSize
		if scanSize == 0 {
			scanSize = sec.rawSize
		}
		scanDeadline := time.Now().Add(15 * time.Second)
		var lastLiveErr error
		for {
			if !isHandleAlive(hProc) {
				appendFPSLog(dataDir, "INFO: %s (PID=%d) 在扫描完成前已退出，结束 FPS 助手", ExeName, pid)
				return nil
			}
			if secBuf, ok := remoteImg.ReadAtRVA(sec.virtualAddress, int(scanSize)); ok {
				rva, liveErr := resolveModernFPSRVA(remoteImg, secBuf, sec.virtualAddress)
				if liveErr == nil {
					targetRVA = rva
					appendFPSLog(dataDir, "INFO: 运行时 il2cpp 节扫描命中 rva=0x%x", targetRVA)
					break
				}
				lastLiveErr = liveErr
			} else {
				lastLiveErr = fmt.Errorf("无法读取运行时 il2cpp 节 (rva=0x%x, size=0x%x)", sec.virtualAddress, scanSize)
			}
			if time.Now().After(scanDeadline) {
				appendFPSLog(dataDir, "ERROR: 运行时 il2cpp 节扫描失败: %v (安全退出，未写入内存，游戏继续运行)", lastLiveErr)
				return fmt.Errorf("FPS 特征码扫描失败（游戏版本可能已更新）: %w", lastLiveErr)
			}
			if err := sleepWithContext(ctx, modulePollInterval); err != nil {
				appendFPSLog(dataDir, "INFO: 收到取消信号 (%v)，安全退出 FPS 助手", err)
				return err
			}
		}
	}

	if targetRVA == 0 {
		err := fmt.Errorf("FPS 特征码未匹配（游戏版本可能已更新），已安全退出且未写入内存: %v", diskScanErr)
		appendFPSLog(dataDir, "ERROR: %v", err)
		return err
	}

	mem := &winProcessMemory{handle: hProc}

	// Perform initial safety-validated apply (allow a short warm-up if memory page is not yet initialized).
	appliedOnce := false
	warmupDeadline := time.Now().Add(15 * time.Second)
	for {
		if !isHandleAlive(hProc) {
			appendFPSLog(dataDir, "INFO: %s (PID=%d) 已退出，结束 FPS 维护循环", ExeName, pid)
			return nil
		}
		written, prev, applyErr := safeApplyFPS(mem, moduleBase, moduleSize, targetRVA, targetFPS)
		if applyErr == nil {
			appliedOnce = true
			if written {
				appendFPSLog(dataDir, "INFO: 已应用目标帧率 %d (原值=%d, addr=0x%x)", targetFPS, prev, moduleBase+uintptr(targetRVA))
			}
			break
		}
		if time.Now().After(warmupDeadline) {
			appendFPSLog(dataDir, "ERROR: 安全校验未通过: %v (安全退出，未写入内存，游戏继续运行)", applyErr)
			return applyErr
		}
		if err := sleepWithContext(ctx, modulePollInterval); err != nil {
			appendFPSLog(dataDir, "INFO: 收到取消信号 (%v)，安全退出 FPS 维护循环", err)
			return err
		}
	}

	// Low-CPU maintenance loop: WaitForSingleObject blocks up to 1s per cycle and wakes immediately on game exit.
	for {
		event, waitErr := windows.WaitForSingleObject(hProc, maintainWaitTimeout)
		if waitErr != nil {
			appendFPSLog(dataDir, "ERROR: 等待进程退出失败: %v", waitErr)
			return waitErr
		}
		if event == windows.WAIT_OBJECT_0 {
			appendFPSLog(dataDir, "INFO: %s (PID=%d) 已退出，FPS 解锁助手正常结束", ExeName, pid)
			return nil
		}
		select {
		case <-ctx.Done():
			appendFPSLog(dataDir, "INFO: 收到取消信号 (%v)，FPS 解锁助手退出 (applied=%v)", ctx.Err(), appliedOnce)
			return ctx.Err()
		default:
		}

		written, prev, applyErr := safeApplyFPS(mem, moduleBase, moduleSize, targetRVA, targetFPS)
		if applyErr != nil {
			// If the game process exited mid-read, exit cleanly.
			if !isHandleAlive(hProc) {
				appendFPSLog(dataDir, "INFO: %s (PID=%d) 已退出，FPS 解锁助手正常结束", ExeName, pid)
				return nil
			}
			appendFPSLog(dataDir, "ERROR: 维护循环安全校验失败: %v (立即停止写入并安全退出)", applyErr)
			return applyErr
		}
		if written {
			appendFPSLog(dataDir, "INFO: 检测到游戏重置帧率 (%d -> %d)，已重新应用", prev, targetFPS)
		}
	}
}
