//go:build windows

package hpatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

//go:embed bin/hpatchz_windows_amd64.exe
var embeddedHPatchz []byte

var (
	embeddedSHAOnce sync.Once
	embeddedSHA256  [sha256.Size]byte
	extractMu       sync.Mutex
)

// ErrNotFound is returned when hpatchz.exe cannot be located.
var ErrNotFound = errors.New("未找到差分补丁工具 hpatchz.exe")

func getEmbeddedSHA256() [sha256.Size]byte {
	embeddedSHAOnce.Do(func() {
		embeddedSHA256 = sha256.Sum256(embeddedHPatchz)
	})
	return embeddedSHA256
}

// FindHPatchz ensures the embedded hpatchz.exe is extracted and verified against its SHA256.
// Target path is <first non-empty extraSearchDirs>/tools/hpatchz.exe, or
// <os.TempDir()>/aether-tools/hpatchz.exe if no extraSearchDirs entry is provided.
// An existing file with a matching SHA256 is reused without rewriting.
func FindHPatchz(extraSearchDirs ...string) (string, error) {
	if len(embeddedHPatchz) == 0 {
		return "", ErrNotFound
	}

	targetDir := ""
	for _, dir := range extraSearchDirs {
		if trimmed := strings.TrimSpace(dir); trimmed != "" {
			targetDir = filepath.Join(trimmed, "tools")
			break
		}
	}
	if targetDir == "" {
		targetDir = filepath.Join(os.TempDir(), "aether-tools")
	}

	targetPath := filepath.Join(targetDir, "hpatchz.exe")
	if abs, err := filepath.Abs(targetPath); err == nil {
		targetPath = abs
	}

	wantSum := getEmbeddedSHA256()

	extractMu.Lock()
	defer extractMu.Unlock()

	if fileMatchesSHA256(targetPath, wantSum) {
		return targetPath, nil
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return "", fmt.Errorf("创建 hpatchz 目录失败: %w", err)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(targetPath), ".hpatchz-*.tmp")
	if err != nil {
		return "", fmt.Errorf("创建临时 hpatchz 文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(embeddedHPatchz); err != nil {
		_ = tmpFile.Close()
		return "", fmt.Errorf("写入 hpatchz 失败: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return "", fmt.Errorf("同步 hpatchz 文件失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("关闭临时 hpatchz 文件失败: %w", err)
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		return "", fmt.Errorf("替换 hpatchz 文件失败: %w", err)
	}
	cleanupTmp = false
	return targetPath, nil
}

func fileMatchesSHA256(path string, want [sha256.Size]byte) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() != int64(len(embeddedHPatchz)) {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	var got [sha256.Size]byte
	copy(got[:], h.Sum(nil))
	return got == want
}

// ApplyPatch invokes `hpatchz.exe -f <oldPath> <diffFile> <outPath>` silently (CREATE_NO_WINDOW).
//   - Ensures parent directory of outPath exists.
//   - Writes to a temp file next to outPath and renames into place on success (if hpatchz fails,
//     cleans up the temp file so outPath is never left partially written or corrupted).
//   - If oldPath == "", passes "" as the oldPath arg (hpatchz supports creating new files from diff).
//   - Honors ctx cancellation (exec.CommandContext) and captures stderr/stdout for clear error reporting.
func ApplyPatch(ctx context.Context, hpatchzExe, oldPath, diffFile, outPath string) error {
	if strings.TrimSpace(hpatchzExe) == "" {
		return ErrNotFound
	}
	if strings.TrimSpace(diffFile) == "" {
		return errors.New("差分文件路径不能为空")
	}
	if strings.TrimSpace(outPath) == "" {
		return errors.New("输出文件路径不能为空")
	}

	parentDir := filepath.Dir(outPath)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("创建输出目录失败: %w", err)
	}

	tmpFile, err := os.CreateTemp(parentDir, ".hpatch-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时输出文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("关闭临时输出文件失败: %w", err)
	}
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	cmd := exec.CommandContext(ctx, hpatchzExe, "-f", oldPath, diffFile, tmpPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW,
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			if detail != "" {
				return fmt.Errorf("hpatchz 已取消或超时 (%s): %w", detail, ctxErr)
			}
			return fmt.Errorf("hpatchz 已取消或超时: %w", ctxErr)
		}
		if detail != "" {
			return fmt.Errorf("hpatchz 执行失败: %w: %s", err, detail)
		}
		return fmt.Errorf("hpatchz 执行失败: %w", err)
	}

	if err := os.Rename(tmpPath, outPath); err != nil {
		return fmt.Errorf("替换输出文件失败: %w", err)
	}
	tmpPath = ""
	return nil
}
