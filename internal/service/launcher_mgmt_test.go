package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/model"
)

func newMgmtTestLauncher(t *testing.T, gameID, exeName, gameDir string, running bool) (*LauncherService, *config.Store) {
	t.Helper()
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	cfg := config.Default()
	cfg.Games[gameID] = config.GameConfig{GameDir: gameDir}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	g := &mockGame{
		meta: model.GameMeta{ID: gameID, Name: "MockGame", ExeName: exeName},
		status: model.GameStatus{
			GameID:    gameID,
			Installed: gameDir != "",
			Running:   running,
			GameDir:   gameDir,
		},
	}
	reg := games.NewRegistry(g)
	svc := NewLauncherService(store, reg, nil)
	return svc, store
}

func TestGetGameDirSize(t *testing.T) {
	t.Run("empty or missing returns 0", func(t *testing.T) {
		svcEmpty, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", "", false)
		size, err := svcEmpty.GetGameDirSize(context.Background(), "genshin")
		if err != nil || size != 0 {
			t.Fatalf("empty dir: got (%d, %v), want (0, nil)", size, err)
		}

		missing := filepath.Join(t.TempDir(), "does-not-exist")
		svcMissing, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", missing, false)
		size, err = svcMissing.GetGameDirSize(context.Background(), "genshin")
		if err != nil || size != 0 {
			t.Fatalf("missing dir: got (%d, %v), want (0, nil)", size, err)
		}
	})

	t.Run("sums regular files recursively", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "Data")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "YuanShen.exe"), make([]byte, 120), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "chunk.bin"), make([]byte, 300), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", dir, false)
		size, err := svc.GetGameDirSize(context.Background(), "genshin")
		if err != nil {
			t.Fatalf("GetGameDirSize error: %v", err)
		}
		if size != 420 {
			t.Fatalf("size = %d, want 420", size)
		}
	})

	t.Run("respects cancelled context", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 10), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", dir, false)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := svc.GetGameDirSize(ctx, "genshin"); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

func TestInspectUninstall(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "YuanShen.exe"), make([]byte, 50), 0o644); err != nil {
		t.Fatal(err)
	}
	uninst := filepath.Join(dir, "Uninstall.EXE")
	if err := os.WriteFile(uninst, make([]byte, 25), 0o644); err != nil {
		t.Fatal(err)
	}

	svc, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", dir, true)
	info, err := svc.InspectUninstall(context.Background(), "genshin")
	if err != nil {
		t.Fatalf("InspectUninstall error: %v", err)
	}
	if info.Game != "genshin" || info.GameDir != dir {
		t.Fatalf("unexpected identity fields: %+v", info)
	}
	if !info.Running {
		t.Fatalf("expected Running=true")
	}
	if !info.HasOfficialUninstaller || info.UninstallerPath != uninst {
		t.Fatalf("expected official uninstaller %q, got %+v", uninst, info)
	}
	if info.SizeBytes != 75 {
		t.Fatalf("SizeBytes = %d, want 75", info.SizeBytes)
	}
}

func TestUninstallGameSafetyGuards(t *testing.T) {
	t.Run("rejects running game", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "YuanShen.exe"), []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", dir, true)
		_, err := svc.UninstallGame(context.Background(), "genshin", true)
		if err == nil || !strings.Contains(err.Error(), "正在运行") {
			t.Fatalf("expected running error, got %v", err)
		}
	})

	t.Run("rejects missing expected executable", func(t *testing.T) {
		dir := t.TempDir()
		svc, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", dir, false)
		_, err := svc.UninstallGame(context.Background(), "genshin", true)
		if err == nil || !strings.Contains(err.Error(), "YuanShen.exe") {
			t.Fatalf("expected missing exe error, got %v", err)
		}
	})

	t.Run("isSafeGameDirForUninstall rejects drive root and system dirs", func(t *testing.T) {
		cases := []string{
			`C:\`,
			`D:\`,
			`C:\Windows`,
			`c:\windows\`,
			`C:\Program Files`,
			`C:\Program Files (x86)`,
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cases = append(cases, home)
		}
		for _, c := range cases {
			if isSafeGameDirForUninstall(c) {
				t.Errorf("isSafeGameDirForUninstall(%q) = true, want false", c)
			}
		}
		if !isSafeGameDirForUninstall(t.TempDir()) {
			t.Errorf("expected temp dir to be considered safe")
		}
	})

	t.Run("rejects drive root via UninstallGame", func(t *testing.T) {
		svc, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", `C:\`, false)
		_, err := svc.UninstallGame(context.Background(), "genshin", true)
		if err == nil || !strings.Contains(err.Error(), "安全") {
			t.Fatalf("expected safety rejection for drive root, got %v", err)
		}
	})

	t.Run("rejects unconfirmed deletion when no official uninstaller", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "YuanShen.exe"), []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", dir, false)
		_, err := svc.UninstallGame(context.Background(), "genshin", false)
		if err == nil || !strings.Contains(err.Error(), "二次确认") {
			t.Fatalf("expected confirmation error, got %v", err)
		}
		if _, statErr := os.Stat(dir); statErr != nil {
			t.Fatalf("directory should not be deleted without confirmation: %v", statErr)
		}
	})

	t.Run("launches official uninstaller without deleting dir", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "YuanShen.exe"), []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
		uninst := filepath.Join(dir, "unins000.exe")
		if err := os.WriteFile(uninst, []byte("uninst"), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, store := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", dir, false)
		var launchedPath, launchedWorkDir string
		var launchedAdmin bool
		svc.launchElevated = func(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error) {
			launchedPath = exePath
			launchedWorkDir = workDir
			launchedAdmin = runAsAdmin
			return 42, nil
		}

		msg, err := svc.UninstallGame(context.Background(), "genshin", false)
		if err != nil {
			t.Fatalf("UninstallGame error: %v", err)
		}
		if !strings.Contains(msg, "官方卸载程序") {
			t.Fatalf("unexpected message: %q", msg)
		}
		if launchedPath != uninst || launchedWorkDir != dir || launchedAdmin {
			t.Fatalf("unexpected launch: path=%q dir=%q admin=%v", launchedPath, launchedWorkDir, launchedAdmin)
		}
		if _, statErr := os.Stat(dir); statErr != nil {
			t.Fatalf("directory should still exist after launching official uninstaller: %v", statErr)
		}
		cfg := store.Get()
		if got := cfg.Game("genshin").GameDir; got != dir {
			t.Fatalf("GameDir should not be cleared when launching official uninstaller, got %q", got)
		}
	})

	t.Run("confirmed deletion removes temp dir and clears config", func(t *testing.T) {
		parent := t.TempDir()
		gameDir := filepath.Join(parent, "GenshinImpact")
		if err := os.MkdirAll(gameDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gameDir, "YuanShen.exe"), []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
		svc, store := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", gameDir, false)

		msg, err := svc.UninstallGame(context.Background(), "genshin", true)
		if err != nil {
			t.Fatalf("UninstallGame error: %v", err)
		}
		if !strings.Contains(msg, "已删除游戏安装目录") {
			t.Fatalf("unexpected message: %q", msg)
		}
		if _, statErr := os.Stat(gameDir); !os.IsNotExist(statErr) {
			t.Fatalf("expected gameDir to be removed, stat err = %v", statErr)
		}
		cfg := store.Get()
		if got := cfg.Game("genshin").GameDir; got != "" {
			t.Fatalf("expected GameDir to be cleared in config, got %q", got)
		}
	})
}

func TestOpenGameDirErrors(t *testing.T) {
	svcEmpty, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", "", false)
	if err := svcEmpty.OpenGameDir("genshin"); err == nil {
		t.Fatalf("expected error for empty gameDir")
	}

	missing := filepath.Join(t.TempDir(), "missing")
	svcMissing, _ := newMgmtTestLauncher(t, "genshin", "YuanShen.exe", missing, false)
	if err := svcMissing.OpenGameDir("genshin"); err == nil {
		t.Fatalf("expected error for missing gameDir")
	}
}
