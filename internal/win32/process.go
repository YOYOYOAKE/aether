//go:build windows

package win32

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

const (
	seeMaskNoCloseProcess = 0x00000040
	stillActive           = 259
)

type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         windows.Handle
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     windows.Handle
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    windows.Handle
	dwHotKey     uint32
	hIcon        windows.Handle
	hProcess     windows.Handle
}

// LaunchProcess starts an executable with optional arguments and working directory.
// When runAsAdmin is true, it invokes ShellExecuteExW with the "runas" verb (UAC prompt).
// Returns the spawned process PID (or 0 if Windows did not provide a process handle).
func LaunchProcess(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error) {
	if workDir == "" {
		workDir = filepath.Dir(exePath)
	}
	if runAsAdmin {
		return launchElevated(exePath, args, workDir)
	}

	cmd := exec.Command(exePath, args...)
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		if isElevationRequired(err) {
			return launchElevated(exePath, args, workDir)
		}
		return 0, fmt.Errorf("launch %s: %w", exePath, err)
	}
	pid := uint32(cmd.Process.Pid)
	_ = cmd.Process.Release()
	return pid, nil
}

func isElevationRequired(err error) bool {
	return errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) || errors.Is(err, syscall.Errno(740))
}

func formatElevatedLaunchError(exePath string, err error) error {
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return fmt.Errorf("已取消管理员权限授权 (%s): %w", filepath.Base(exePath), windows.ERROR_CANCELLED)
	}
	return fmt.Errorf("ShellExecuteExW runas %s: %w", exePath, err)
}

func launchElevated(exePath string, args []string, workDir string) (uint32, error) {
	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return 0, err
	}
	filePtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return 0, err
	}
	var paramsPtr *uint16
	if len(args) > 0 {
		joined := JoinWindowsArgs(args)
		paramsPtr, err = windows.UTF16PtrFromString(joined)
		if err != nil {
			return 0, err
		}
	}
	dirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return 0, err
	}

	sei := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramsPtr,
		lpDirectory:  dirPtr,
		nShow:        windows.SW_SHOWNORMAL,
	}
	sei.cbSize = uint32(unsafe.Sizeof(sei))

	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		return 0, formatElevatedLaunchError(exePath, callErr)
	}

	var pid uint32
	if sei.hProcess != 0 {
		pid, _ = windows.GetProcessId(sei.hProcess)
		_ = windows.CloseHandle(sei.hProcess)
	}
	return pid, nil
}

// JoinWindowsArgs quotes and joins arguments according to Windows command-line rules.
func JoinWindowsArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = windows.EscapeArg(a)
	}
	return strings.Join(quoted, " ")
}

// IsProcessRunning checks if a process with the given executable base name is running.
// Returns (true, pid, nil) for the first matching process found.
func IsProcessRunning(exeName string) (bool, uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, 0, fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))

	if err := windows.Process32First(snapshot, &entry); err != nil {
		return false, 0, fmt.Errorf("Process32First: %w", err)
	}

	target := strings.ToLower(exeName)
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if strings.ToLower(name) == target {
			return true, entry.ProcessID, nil
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if err == windows.ERROR_NO_MORE_FILES {
				break
			}
			return false, 0, fmt.Errorf("Process32Next: %w", err)
		}
	}
	return false, 0, nil
}

// IsPIDRunning reports whether the process identified by pid is currently alive.
func IsPIDRunning(pid uint32) bool {
	if pid == 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)

	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// WaitForProcessExit blocks until the given PID exits or ctx is cancelled.
func WaitForProcessExit(ctx context.Context, pid uint32) error {
	if pid == 0 {
		return nil
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)

	for {
		event, err := windows.WaitForSingleObject(h, 250)
		if err != nil {
			return fmt.Errorf("WaitForSingleObject(%d): %w", pid, err)
		}
		if event == windows.WAIT_OBJECT_0 {
			return nil
		}
		if event == uint32(windows.WAIT_TIMEOUT) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			continue
		}
		return fmt.Errorf("unexpected WaitForSingleObject event %d for pid %d", event, pid)
	}
}

// WaitForProcessExitOrExe waits for pid to exit (when pid > 0) and, if exeName is non-empty,
// continues polling until no process matching exeName remains running.
// This guards against launcher/stub processes that hand off execution to a child process.
func WaitForProcessExitOrExe(ctx context.Context, pid int, exeName string, pollInterval time.Duration) error {
	if pollInterval <= 0 {
		pollInterval = 500 * time.Millisecond
	}
	if pid > 0 {
		if err := WaitForProcessExit(ctx, uint32(pid)); err != nil {
			return err
		}
	}
	exeName = strings.TrimSpace(exeName)
	if exeName == "" {
		return nil
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		running, _, err := IsProcessRunning(exeName)
		if err != nil {
			return err
		}
		if !running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// OpenInExplorer opens a folder (or selects a file) in Windows Explorer.
func OpenInExplorer(path string) error {
	if path == "" {
		return fmt.Errorf("path is empty")
	}
	clean := filepath.Clean(path)
	info, err := os.Stat(clean)
	var cmd *exec.Cmd
	if err == nil && !info.IsDir() {
		cmd = exec.Command("explorer.exe", "/select,"+clean)
	} else {
		cmd = exec.Command("explorer.exe", clean)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open explorer for %s: %w", clean, err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = cmd.Process.Release()
	}()
	return nil
}

// OpenExternalURL opens an http(s) URL in the system default browser.
func OpenExternalURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return fmt.Errorf("invalid external URL: %q", rawURL)
	}
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(parsed.String())
	if err != nil {
		return err
	}
	sei := shellExecuteInfo{
		lpVerb: verbPtr,
		lpFile: filePtr,
		nShow:  windows.SW_SHOWNORMAL,
	}
	sei.cbSize = uint32(unsafe.Sizeof(sei))
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		return fmt.Errorf("open URL %s: %w", parsed.String(), callErr)
	}
	return nil
}
