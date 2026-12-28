//go:build windows

package endfield

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"aether/internal/config"
	"aether/internal/model"
	"aether/internal/win32"
)

const (
	// SignedParentExeName is the executable file name required by OneChannelLC.dll.
	SignedParentExeName = "Games.exe"

	// Default CN official launcher arguments passed by Hypergryph Launcher's Games.exe.
	defaultLauncherLangArg       = "-launcher_lang=zh-cn"
	defaultLauncherSubChannelArg = "-launcher_sub_channel=1"
)

// signedParentSources lists publisher-signed executables inside the Endfield game directory
// that can stand in as a suspended Games.exe parent when the official Hypergryph Launcher
// is not installed. Ordered smallest/most lightweight first (matching EndfieldDirectLauncher),
// with Endfield.exe itself as final fallback.
var signedParentSources = []string{
	"PlatformProcess.exe",
	"QtWebEngineProcess.exe",
	"UnityCrashHandler64.exe",
	ExeName,
}

type gamesExeCandidate struct {
	path        string
	versionName string
	isVersioned bool
	modTime     time.Time
}

// FindSignedGamesExe locates a publisher-signed Games.exe suitable as a suspended parent
// process for Endfield.exe (OneChannelLC.dll checks only the parent image's base file name
// "Games.exe" and its publisher Authenticode signature).
//
// Resolution order:
//  1. Search the official Hypergryph Launcher root(s) derived from launcherPath and the
//     parent/grandparent of gameDir for Games.exe directly or inside versioned subdirectories
//     (e.g. 1.7.4\Games.exe), picking the highest semantic version (tie-broken by newest mtime).
//     In this case tempDirToCleanup is empty.
//  2. Fallback when official Games.exe is absent: copy a publisher-signed executable from
//     gameDir (PlatformProcess.exe, QtWebEngineProcess.exe, UnityCrashHandler64.exe, or
//     Endfield.exe) into a fresh per-run temp directory named Games.exe, returning
//     tempDirToCleanup so the caller removes it after the suspended parent exits.
func FindSignedGamesExe(gameDir, launcherPath string) (exePath string, tempDirToCleanup string, err error) {
	roots := candidateLauncherRoots(gameDir, launcherPath)
	if found := findOfficialGamesExe(roots); found != "" {
		return found, "", nil
	}

	if strings.TrimSpace(gameDir) == "" {
		return "", "", fmt.Errorf("未找到官方 %s，且未提供游戏目录以生成签名占位父进程", SignedParentExeName)
	}

	var sourcePath string
	for _, name := range signedParentSources {
		cand := filepath.Join(gameDir, name)
		if model.IsRegularFile(cand) {
			sourcePath = cand
			break
		}
	}
	if sourcePath == "" {
		return "", "", fmt.Errorf("未在官方启动器目录找到 %s，且游戏目录 %q 中缺少可用的签名可执行文件 (%s)",
			SignedParentExeName, gameDir, strings.Join(signedParentSources, ", "))
	}

	tempDir, err := os.MkdirTemp("", "aether-endfield-parent-*")
	if err != nil {
		return "", "", fmt.Errorf("创建临时父进程目录失败: %w", err)
	}

	stagedPath := filepath.Join(tempDir, SignedParentExeName)
	if err := copyFileTo(sourcePath, stagedPath); err != nil {
		_ = os.RemoveAll(tempDir)
		return "", "", fmt.Errorf("复制签名可执行文件 %s 到 %s 失败: %w", filepath.Base(sourcePath), stagedPath, err)
	}

	return stagedPath, tempDir, nil
}

func candidateLauncherRoots(gameDir, launcherPath string) []string {
	var roots []string
	seen := make(map[string]struct{})
	addRoot := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		// Never scan a filesystem drive root (e.g. C:\).
		if clean == filepath.Dir(clean) {
			return
		}
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		roots = append(roots, clean)
	}

	if lp := strings.TrimSpace(launcherPath); lp != "" {
		if info, err := os.Stat(lp); err == nil && info.IsDir() {
			addRoot(lp)
		} else {
			addRoot(filepath.Dir(lp))
		}
	}

	if gd := strings.TrimSpace(gameDir); gd != "" {
		cleanGameDir := filepath.Clean(gd)
		parent := filepath.Dir(cleanGameDir)
		grandparent := filepath.Dir(parent)
		addRoot(parent)
		addRoot(grandparent)
	}

	return roots
}

func findOfficialGamesExe(roots []string) string {
	for _, root := range roots {
		if best := findBestGamesExeInRoot(root); best != "" {
			return best
		}
	}
	return ""
}

func findBestGamesExeInRoot(root string) string {
	var candidates []gamesExeCandidate

	// 1. Direct <root>\Games.exe
	direct := filepath.Join(root, SignedParentExeName)
	if info, err := os.Stat(direct); err == nil && info.Mode().IsRegular() {
		candidates = append(candidates, gamesExeCandidate{
			path:    direct,
			modTime: info.ModTime(),
		})
	}

	// 2. Direct child subdirectories (e.g. <root>\1.7.4\Games.exe)
	entries, err := os.ReadDir(root)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			subExe := filepath.Join(root, entry.Name(), SignedParentExeName)
			info, statErr := os.Stat(subExe)
			if statErr != nil || !info.Mode().IsRegular() {
				continue
			}
			versioned := looksLikeVersionDir(entry.Name())
			candidates = append(candidates, gamesExeCandidate{
				path:        subExe,
				versionName: entry.Name(),
				isVersioned: versioned,
				modTime:     info.ModTime(),
			})
		}
	}

	if len(candidates) == 0 {
		return ""
	}

	best := candidates[0]
	for _, cand := range candidates[1:] {
		if isBetterGamesExeCandidate(cand, best) {
			best = cand
		}
	}
	return best.path
}

func isBetterGamesExeCandidate(a, b gamesExeCandidate) bool {
	if a.isVersioned != b.isVersioned {
		return a.isVersioned
	}
	if a.isVersioned && b.isVersioned {
		if cmp := CompareVersions(a.versionName, b.versionName); cmp != 0 {
			return cmp > 0
		}
	}
	if !a.modTime.Equal(b.modTime) {
		return a.modTime.After(b.modTime)
	}
	return a.path > b.path
}

func looksLikeVersionDir(name string) bool {
	s := strings.TrimSpace(name)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+_ "); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return false
			}
		}
	}
	return true
}

func copyFileTo(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

// LaunchWithSignedParent launches Endfield.exe with a suspended, publisher-signed Games.exe
// set as its parent process via PROC_THREAD_ATTRIBUTE_PARENT_PROCESS (zero DLL injection,
// zero memory patching) so OneChannelLC.dll's parent name + Authenticode signature check passes.
//
// Lifetime (verified against Kelcoin/EndfieldDirectLauncher):
//   - Games.exe is started with CREATE_SUSPENDED | CREATE_NO_WINDOW (zero instructions executed).
//   - Endfield.exe is started BEFORE attaching Games.exe to a KILL_ON_JOB_CLOSE job object so
//     the game does not inherit the cleanup job.
//   - The suspended Games.exe stays alive until Endfield.exe exits (or ctx is cancelled), then
//     Games.exe is terminated, all handles are closed, and any staged temp directory is removed.
//
// Because Endfield.exe declares requireAdministrator in its manifest, callers should run
// LaunchWithSignedParent inside an elevated process (such as Aether's elevated headless CLI).
func (g *Game) LaunchWithSignedParent(ctx context.Context, cfg config.GameConfig, opts model.LaunchOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !ValidateDir(cfg.GameDir) {
		return fmt.Errorf("invalid Endfield game directory: %q (missing %s)", cfg.GameDir, ExeName)
	}

	launcherPath := cfg.LauncherPath
	if launcherPath == "" {
		launcherPath = findNearbyLauncher(cfg.GameDir)
	}

	gamesExe, tempDirToCleanup, err := FindSignedGamesExe(cfg.GameDir, launcherPath)
	if err != nil {
		return err
	}
	defer removeDirWithRetry(tempDirToCleanup)

	parentHandle, err := startSuspendedParentProcess(gamesExe)
	if err != nil {
		return err
	}

	var jobHandle windows.Handle
	defer func() {
		if parentHandle != 0 {
			_ = windows.TerminateProcess(parentHandle, 0)
			_, _ = windows.WaitForSingleObject(parentHandle, 2000)
			_ = windows.CloseHandle(parentHandle)
			parentHandle = 0
		}
		if jobHandle != 0 {
			_ = windows.CloseHandle(jobHandle)
			jobHandle = 0
		}
	}()

	gameExe := filepath.Join(cfg.GameDir, ExeName)
	gameArgs := buildSignedParentGameArgs(cfg, opts)

	// Start Endfield.exe BEFORE assigning the suspended parent to a KILL_ON_JOB_CLOSE job:
	// child processes inherit the job of the parent named in PROC_THREAD_ATTRIBUTE_PARENT_PROCESS.
	gameHandle, err := startProcessWithParent(gameExe, cfg.GameDir, gameArgs, parentHandle)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(gameHandle)

	// Ensure the suspended placeholder cannot outlive this helper even on forced termination.
	jobHandle = attachKillOnCloseJob(parentHandle)

	return waitProcessHandle(ctx, gameHandle)
}

func buildSignedParentGameArgs(cfg config.GameConfig, opts model.LaunchOptions) []string {
	userArgs := BuildArgsWithConfig(cfg, opts)
	hasLang := false
	hasSubChannel := false
	for _, a := range userArgs {
		lower := strings.ToLower(strings.TrimSpace(a))
		if strings.HasPrefix(lower, "-launcher_lang=") || lower == "-launcher_lang" {
			hasLang = true
		}
		if strings.HasPrefix(lower, "-launcher_sub_channel=") || lower == "-launcher_sub_channel" {
			hasSubChannel = true
		}
	}

	args := make([]string, 0, len(userArgs)+2)
	if !hasLang {
		args = append(args, defaultLauncherLangArg)
	}
	if !hasSubChannel {
		args = append(args, defaultLauncherSubChannelArg)
	}
	args = append(args, userArgs...)
	return args
}

func buildWindowsCommandLine(exePath string, args []string) string {
	line := `"` + exePath + `"`
	if len(args) > 0 {
		line += " " + win32.JoinWindowsArgs(args)
	}
	return line
}

func startSuspendedParentProcess(gamesExe string) (windows.Handle, error) {
	appPtr, err := windows.UTF16PtrFromString(gamesExe)
	if err != nil {
		return 0, fmt.Errorf("encode parent exe path: %w", err)
	}
	cmdPtr, err := windows.UTF16PtrFromString(buildWindowsCommandLine(gamesExe, nil))
	if err != nil {
		return 0, fmt.Errorf("encode parent command line: %w", err)
	}
	cwdPtr, err := windows.UTF16PtrFromString(filepath.Dir(gamesExe))
	if err != nil {
		return 0, fmt.Errorf("encode parent working dir: %w", err)
	}

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE

	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW)
	if err := windows.CreateProcess(appPtr, cmdPtr, nil, nil, false, flags, nil, cwdPtr, &si, &pi); err != nil {
		return 0, fmt.Errorf("创建挂起父进程 %s 失败: %w", gamesExe, err)
	}
	_ = windows.CloseHandle(pi.Thread)
	return pi.Process, nil
}

func startProcessWithParent(exePath, workDir string, args []string, parentHandle windows.Handle) (windows.Handle, error) {
	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return 0, fmt.Errorf("InitializeProcThreadAttributeList 失败: %w", err)
	}
	defer attrList.Delete()

	parentPtr := new(windows.Handle)
	*parentPtr = parentHandle
	if err := attrList.Update(
		windows.PROC_THREAD_ATTRIBUTE_PARENT_PROCESS,
		unsafe.Pointer(parentPtr),
		unsafe.Sizeof(*parentPtr),
	); err != nil {
		return 0, fmt.Errorf("UpdateProcThreadAttribute(PARENT_PROCESS) 失败: %w", err)
	}

	appPtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return 0, fmt.Errorf("encode game exe path: %w", err)
	}
	cmdPtr, err := windows.UTF16PtrFromString(buildWindowsCommandLine(exePath, args))
	if err != nil {
		return 0, fmt.Errorf("encode game command line: %w", err)
	}
	cwdPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return 0, fmt.Errorf("encode game working dir: %w", err)
	}

	var siEx windows.StartupInfoEx
	siEx.StartupInfo.Cb = uint32(unsafe.Sizeof(siEx))
	siEx.StartupInfo.Flags = windows.STARTF_USESHOWWINDOW
	siEx.StartupInfo.ShowWindow = windows.SW_SHOWNORMAL
	siEx.ProcThreadAttributeList = attrList.List()

	var pi windows.ProcessInformation
	err = windows.CreateProcess(
		appPtr,
		cmdPtr,
		nil,
		nil,
		false,
		windows.EXTENDED_STARTUPINFO_PRESENT,
		nil,
		cwdPtr,
		&siEx.StartupInfo,
		&pi,
	)
	runtime.KeepAlive(parentPtr)
	runtime.KeepAlive(attrList)
	runtime.KeepAlive(&siEx)

	if err != nil {
		if errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) {
			return 0, fmt.Errorf("启动 %s 需要管理员权限 (ERROR_ELEVATION_REQUIRED): %w", exePath, err)
		}
		return 0, fmt.Errorf("使用签名父进程启动 %s 失败: %w", exePath, err)
	}

	_ = windows.CloseHandle(pi.Thread)
	return pi.Process, nil
}

func attachKillOnCloseJob(procHandle windows.Handle) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil || job == 0 {
		return 0
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

func waitProcessHandle(ctx context.Context, procHandle windows.Handle) error {
	for {
		event, err := windows.WaitForSingleObject(procHandle, 250)
		if err != nil {
			return fmt.Errorf("等待游戏进程退出失败: %w", err)
		}
		switch event {
		case windows.WAIT_OBJECT_0:
			return nil
		case uint32(windows.WAIT_TIMEOUT):
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
		default:
			return fmt.Errorf("等待游戏进程返回意外状态: 0x%08X", event)
		}
	}
}

func removeDirWithRetry(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	for attempt := 0; attempt < 10; attempt++ {
		err := os.RemoveAll(dir)
		if err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}
