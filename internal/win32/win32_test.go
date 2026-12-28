//go:build windows

package win32

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestIsPIDRunningSelf(t *testing.T) {
	pid := uint32(os.Getpid())
	if !IsPIDRunning(pid) {
		t.Fatalf("expected current process pid %d to be running", pid)
	}
	if IsPIDRunning(0) {
		t.Fatalf("expected pid 0 not to be running")
	}
}

func TestIsProcessRunningSelf(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	base := filepath.Base(exe)
	running, pid, err := IsProcessRunning(base)
	if err != nil {
		t.Fatalf("IsProcessRunning(%q): %v", base, err)
	}
	if !running {
		t.Fatalf("expected %q to be running", base)
	}
	if pid == 0 {
		t.Fatalf("expected non-zero pid for %q", base)
	}
}

func TestReadRegistryStringProductName(t *testing.T) {
	val, err := ReadRegistryString(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, "ProductName")
	if err != nil {
		t.Fatalf("ReadRegistryString failed: %v", err)
	}
	if val == "" {
		t.Fatalf("expected non-empty ProductName")
	}
}

func TestWaitForProcessExitCancelled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	err := WaitForProcessExit(ctx, uint32(os.Getpid()))
	if err == nil {
		t.Fatalf("expected context deadline exceeded error")
	}
}

func TestJoinWindowsArgs(t *testing.T) {
	got := JoinWindowsArgs([]string{"-popupwindow", "-screen-width", "1920", `C:\My Game\YuanShen.exe`})
	if got == "" {
		t.Fatalf("expected non-empty joined args")
	}
}

func TestWaitForProcessExitOrExeNoTarget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	if err := WaitForProcessExitOrExe(ctx, 0, "", 20*time.Millisecond); err != nil {
		t.Fatalf("expected nil error with empty target, got %v", err)
	}
}

func TestWaitForProcessExitOrExeNonExistentExe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	if err := WaitForProcessExitOrExe(ctx, 0, "aether-definitely-not-running-99999.exe", 20*time.Millisecond); err != nil {
		t.Fatalf("expected nil error for non-existent exe, got %v", err)
	}
}

func TestWaitForProcessExitOrExeCancelled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()

	err := WaitForProcessExitOrExe(ctx, os.Getpid(), "", 20*time.Millisecond)
	if err == nil {
		t.Fatalf("expected context deadline exceeded error")
	}
}

func TestSetWindowDarkFrameZeroHWND(t *testing.T) {
	if err := SetWindowDarkFrame(0, true); err == nil {
		t.Fatalf("expected error for zero HWND")
	}
}

func TestIsElevationRequired(t *testing.T) {
	if !isElevationRequired(windows.ERROR_ELEVATION_REQUIRED) {
		t.Fatalf("expected true for windows.ERROR_ELEVATION_REQUIRED")
	}
	if !isElevationRequired(fmt.Errorf("wrapped: %w", syscall.Errno(740))) {
		t.Fatalf("expected true for wrapped syscall.Errno(740)")
	}
	if isElevationRequired(windows.ERROR_FILE_NOT_FOUND) {
		t.Fatalf("expected false for ERROR_FILE_NOT_FOUND")
	}
	if isElevationRequired(nil) {
		t.Fatalf("expected false for nil")
	}
}

func TestFormatElevatedLaunchError(t *testing.T) {
	err := formatElevatedLaunchError(`C:\Games\YuanShen.exe`, windows.ERROR_CANCELLED)
	if !errors.Is(err, windows.ERROR_CANCELLED) {
		t.Fatalf("expected wrapped windows.ERROR_CANCELLED, got %v", err)
	}
	if !strings.Contains(err.Error(), "已取消管理员权限授权") {
		t.Fatalf("expected user-friendly cancellation message, got %q", err.Error())
	}

	other := formatElevatedLaunchError(`C:\Games\YuanShen.exe`, windows.ERROR_ACCESS_DENIED)
	if !strings.Contains(other.Error(), "ShellExecuteExW runas") {
		t.Fatalf("expected ShellExecuteExW prefix for other error, got %q", other.Error())
	}
}

func TestReadFileSharedWhileLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data_2")
	want := "cached-gacha-url-payload-1234567890"
	if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatalf("UTF16PtrFromString: %v", err)
	}

	// Simulate Chromium/ZFGameBrowser holding the file open with READ | WRITE | DELETE access.
	h, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile lock simulation: %v", err)
	}
	defer windows.CloseHandle(h)

	got, err := ReadFileShared(path)
	if err != nil {
		t.Fatalf("ReadFileShared failed while file locked: %v", err)
	}
	if string(got) != want {
		t.Fatalf("ReadFileShared = %q, want %q", string(got), want)
	}
}
