package service

import (
	"context"
	"errors"
	"flag"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/model"
)

type mockGame struct {
	meta        model.GameMeta
	detectRes   model.DetectResult
	status      model.GameStatus
	launchPID   int
	launchErr   error
	launchCalls int
}

func (m *mockGame) ID() string                                          { return m.meta.ID }
func (m *mockGame) Meta() model.GameMeta                                { return m.meta }
func (m *mockGame) Detect() model.DetectResult                          { return m.detectRes }
func (m *mockGame) Status(cfg config.GameConfig) model.GameStatus       { return m.status }
func (m *mockGame) OpenOfficialLauncher(cfg config.GameConfig) error    { return nil }
func (m *mockGame) RegisterLaunchFlags(fs *flag.FlagSet, _ map[string]any) {}
func (m *mockGame) Launch(cfg config.GameConfig, opts model.LaunchOptions) (int, error) {
	m.launchCalls++
	return m.launchPID, m.launchErr
}

type mockLifecycle struct {
	mu     sync.Mutex
	ctx    context.Context
	events []string
	notify chan string
}

func newMockLifecycle(ctx context.Context) *mockLifecycle {
	return &mockLifecycle{
		ctx:    ctx,
		notify: make(chan string, 10),
	}
}

func (m *mockLifecycle) record(ev string) {
	m.mu.Lock()
	m.events = append(m.events, ev)
	m.mu.Unlock()
	m.notify <- ev
}

func (m *mockLifecycle) QuitApp()                    { m.record("quit") }
func (m *mockLifecycle) MinimizeToTray()             { m.record("tray") }
func (m *mockLifecycle) ShowMainWindow()             { m.record("show") }
func (m *mockLifecycle) AppContext() context.Context { return m.ctx }

func (m *mockLifecycle) waitEvent(t *testing.T, want string, timeout time.Duration) {
	t.Helper()
	select {
	case got := <-m.notify:
		if got != want {
			t.Fatalf("got lifecycle event %q, want %q", got, want)
		}
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for lifecycle event %q", want)
	}
}

func (m *mockLifecycle) assertNoEvent(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case got := <-m.notify:
		t.Fatalf("unexpected lifecycle event %q", got)
	case <-time.After(wait):
	}
}

func newTestLauncher(t *testing.T, g *mockGame, winCfg config.WindowConfig, lc *mockLifecycle, waitFn func(context.Context, int, string, time.Duration) error) *LauncherService {
	t.Helper()
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	cfg := config.Default()
	cfg.Window = winCfg
	cfg.Games[g.meta.ID] = config.GameConfig{GameDir: `C:\Games\Mock`}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reg := games.NewRegistry(g)
	svc := NewLauncherService(store, reg, lc)
	svc.actionDelay = 10 * time.Millisecond
	svc.pollInterval = 10 * time.Millisecond
	if waitFn != nil {
		svc.waitForExit = waitFn
	} else {
		svc.waitForExit = func(context.Context, int, string, time.Duration) error { return nil }
	}
	return svc
}

func TestLaunchFailureNoLifecycleAction(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchErr: errors.New("boom"),
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchTray,
		ReopenAfterGameExit: true,
	}, lc, nil)

	if _, err := svc.LaunchGame(model.LaunchOptions{GameID: "genshin"}); err == nil {
		t.Fatalf("expected launch error")
	}
	lc.assertNoEvent(t, 80*time.Millisecond)
}

func TestLaunchAfterLaunchQuit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchPID: 1234,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchQuit,
		ReopenAfterGameExit: true, // normalized to false by Store.Save
	}, lc, nil)

	if _, err := svc.LaunchGame(model.LaunchOptions{GameID: "genshin"}); err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	lc.waitEvent(t, "quit", 300*time.Millisecond)
	lc.assertNoEvent(t, 80*time.Millisecond)
}

func TestLaunchAfterLaunchTrayWithReopen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exitCh := make(chan struct{})
	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchPID: 1234,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchTray,
		ReopenAfterGameExit: true,
	}, lc, func(ctx context.Context, _ int, _ string, _ time.Duration) error {
		select {
		case <-exitCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	if _, err := svc.LaunchGame(model.LaunchOptions{GameID: "genshin"}); err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	lc.waitEvent(t, "tray", 300*time.Millisecond)
	lc.assertNoEvent(t, 50*time.Millisecond)

	close(exitCh)
	lc.waitEvent(t, "show", 300*time.Millisecond)
}

func TestLaunchAfterLaunchTrayWithoutReopen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchPID: 1234,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchTray,
		ReopenAfterGameExit: false,
	}, lc, nil)

	if _, err := svc.LaunchGame(model.LaunchOptions{GameID: "genshin"}); err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	lc.waitEvent(t, "tray", 300*time.Millisecond)
	lc.assertNoEvent(t, 80*time.Millisecond)
}

func TestLaunchAfterLaunchNoneWithReopen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exitCh := make(chan struct{})
	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "endfield", Name: "明日方舟：终末地", ExeName: "Endfield.exe"},
		status:    model.GameStatus{GameID: "endfield", Installed: true},
		launchPID: 5678,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchNone,
		ReopenAfterGameExit: true,
	}, lc, func(ctx context.Context, _ int, _ string, _ time.Duration) error {
		select {
		case <-exitCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	svc.selfExePath = func() (string, error) { return `C:\Tools\Aether.exe`, nil }
	svc.launchElevated = func(string, []string, string, bool) (uint32, error) { return 5678, nil }

	if _, err := svc.LaunchGame(model.LaunchOptions{GameID: "endfield"}); err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	lc.assertNoEvent(t, 50*time.Millisecond)

	close(exitCh)
	lc.waitEvent(t, "show", 300*time.Millisecond)
}

func TestLaunchNotInstalledOrRunning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lc := newMockLifecycle(ctx)

	notInstalled := &mockGame{
		meta:   model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status: model.GameStatus{GameID: "genshin", Installed: false, Error: "missing exe"},
	}
	svc1 := newTestLauncher(t, notInstalled, config.WindowConfig{AfterLaunch: config.AfterLaunchQuit}, lc, nil)
	if _, err := svc1.LaunchGame(model.LaunchOptions{GameID: "genshin"}); err == nil {
		t.Fatalf("expected error for not installed game")
	}

	running := &mockGame{
		meta:   model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status: model.GameStatus{GameID: "genshin", Installed: true, Running: true},
	}
	svc2 := newTestLauncher(t, running, config.WindowConfig{AfterLaunch: config.AfterLaunchQuit}, lc, nil)
	if _, err := svc2.LaunchGame(model.LaunchOptions{GameID: "genshin"}); err == nil {
		t.Fatalf("expected error for already running game")
	}

	lc.assertNoEvent(t, 60*time.Millisecond)
}

func TestLaunchFPSUnlockRequiresAcknowledgedRisk(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchPID: 1111,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchTray,
		ReopenAfterGameExit: true,
	}, lc, nil)

	elevatedCalls := 0
	svc.launchElevated = func(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error) {
		elevatedCalls++
		return 2222, nil
	}

	_, err := svc.LaunchGame(model.LaunchOptions{
		GameID: "genshin",
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          true,
				"targetFPS":        120,
				"acknowledgedRisk": false,
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "确认帧率解锁的风险") {
		t.Fatalf("expected risk acknowledgment error, got %v", err)
	}
	if elevatedCalls != 0 || g.launchCalls != 0 {
		t.Fatalf("expected zero launch calls, got elevated=%d direct=%d", elevatedCalls, g.launchCalls)
	}
	lc.assertNoEvent(t, 60*time.Millisecond)
}

func TestLaunchFPSUnlockElevatedSelfCLIAndLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exitCh := make(chan struct{})
	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchPID: 1111,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchTray,
		ReopenAfterGameExit: true,
	}, lc, func(ctx context.Context, pid int, exeName string, _ time.Duration) error {
		if pid != 4321 || exeName != "YuanShen.exe" {
			t.Errorf("unexpected wait args: pid=%d exeName=%q", pid, exeName)
		}
		select {
		case <-exitCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	svc.selfExePath = func() (string, error) { return `C:\Tools\Aether.exe`, nil }

	var gotExe string
	var gotArgs []string
	var gotAdmin bool
	svc.launchElevated = func(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error) {
		gotExe = exePath
		gotArgs = append([]string(nil), args...)
		gotAdmin = runAsAdmin
		return 4321, nil
	}

	msg, err := svc.LaunchGame(model.LaunchOptions{
		GameID:     "genshin",
		Borderless: true,
		Width:      0,
		Height:     0,
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          true,
				"targetFPS":        120,
				"acknowledgedRisk": true,
			},
		},
	})
	if err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	if !strings.Contains(msg, "解锁帧率 120 FPS") {
		t.Fatalf("unexpected status message: %q", msg)
	}
	if g.launchCalls != 0 {
		t.Fatalf("expected direct g.Launch not to be called, got %d", g.launchCalls)
	}
	if gotExe != `C:\Tools\Aether.exe` || !gotAdmin {
		t.Fatalf("unexpected elevated launch: exe=%q admin=%v", gotExe, gotAdmin)
	}
	wantArgs := []string{
		"genshin", "--dir", `C:\Games\Mock`,
		"--fps-unlock", "--unlocked-fps", "120",
		"--borderless=true",
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("cliArgs = %#v, want %#v", gotArgs, wantArgs)
	}

	lc.waitEvent(t, "tray", 300*time.Millisecond)
	close(exitCh)
	lc.waitEvent(t, "show", 300*time.Millisecond)
}

func TestLaunchFPSUnlockDisabledUsesDirectLaunch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchPID: 9999,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchNone,
		ReopenAfterGameExit: false,
	}, lc, nil)

	elevatedCalls := 0
	svc.launchElevated = func(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error) {
		elevatedCalls++
		return 2222, nil
	}

	if _, err := svc.LaunchGame(model.LaunchOptions{
		GameID: "genshin",
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          false,
				"targetFPS":        120,
				"acknowledgedRisk": true,
			},
		},
	}); err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	if g.launchCalls != 1 || elevatedCalls != 0 {
		t.Fatalf("expected direct=1 elevated=0, got direct=%d elevated=%d", g.launchCalls, elevatedCalls)
	}
}

func TestLaunchFPSUnlockPartialOverlayPreservesAcknowledgedRisk(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "genshin", Name: "原神", ExeName: "YuanShen.exe"},
		status:    model.GameStatus{GameID: "genshin", Installed: true},
		launchPID: 1111,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchNone,
		ReopenAfterGameExit: false,
	}, lc, nil)

	// Persist acknowledgedRisk: true in config.json.
	if _, err := svc.store.Update(func(c *config.Config) {
		gc := c.Games["genshin"]
		gc.Extra = map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          false,
				"targetFPS":        120,
				"acknowledgedRisk": true,
			},
		}
		c.Games["genshin"] = gc
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	svc.selfExePath = func() (string, error) { return `C:\Tools\Aether.exe`, nil }

	var gotArgs []string
	svc.launchElevated = func(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error) {
		gotArgs = append([]string(nil), args...)
		return 5555, nil
	}

	// Pass only enabled + targetFPS, omitting acknowledgedRisk.
	if _, err := svc.LaunchGame(model.LaunchOptions{
		GameID: "genshin",
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":   true,
				"targetFPS": 100,
			},
		},
	}); err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	if g.launchCalls != 0 {
		t.Fatalf("expected direct g.Launch not to be called, got %d", g.launchCalls)
	}
	wantArgs := []string{
		"genshin", "--dir", `C:\Games\Mock`,
		"--fps-unlock", "--unlocked-fps", "100",
		"--borderless=false",
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("cliArgs = %#v, want %#v", gotArgs, wantArgs)
	}
}

func TestLaunchEndfieldElevatedSelfCLIAndLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exitCh := make(chan struct{})
	lc := newMockLifecycle(ctx)
	g := &mockGame{
		meta:      model.GameMeta{ID: "endfield", Name: "明日方舟：终末地", ExeName: "Endfield.exe"},
		status:    model.GameStatus{GameID: "endfield", Installed: true},
		launchPID: 1111,
	}
	svc := newTestLauncher(t, g, config.WindowConfig{
		AfterLaunch:         config.AfterLaunchTray,
		ReopenAfterGameExit: true,
	}, lc, func(ctx context.Context, pid int, exeName string, _ time.Duration) error {
		if pid != 6789 || exeName != "Endfield.exe" {
			t.Errorf("unexpected wait args: pid=%d exeName=%q", pid, exeName)
		}
		select {
		case <-exitCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	svc.selfExePath = func() (string, error) { return `C:\Tools\Aether.exe`, nil }

	var gotExe string
	var gotArgs []string
	var gotAdmin bool
	svc.launchElevated = func(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error) {
		gotExe = exePath
		gotArgs = append([]string(nil), args...)
		gotAdmin = runAsAdmin
		return 6789, nil
	}

	// Zero width/height must be omitted.
	msg, err := svc.LaunchGame(model.LaunchOptions{
		GameID:     "endfield",
		Borderless: true,
		Width:      0,
		Height:     0,
		ExtraArgs:  "  -force-d3d11  ",
	})
	if err != nil {
		t.Fatalf("LaunchGame unexpected error: %v", err)
	}
	if !strings.Contains(msg, "已启动 明日方舟：终末地 (PID: 6789)") {
		t.Fatalf("unexpected status message: %q", msg)
	}
	if g.launchCalls != 0 {
		t.Fatalf("expected direct g.Launch not to be called, got %d", g.launchCalls)
	}
	if gotExe != `C:\Tools\Aether.exe` || !gotAdmin {
		t.Fatalf("unexpected elevated launch: exe=%q admin=%v", gotExe, gotAdmin)
	}
	wantArgs := []string{
		"endfield", "--dir", `C:\Games\Mock`,
		"--borderless=true",
		"--render-mode", "vulkan",
		"--extra-args", "-force-d3d11",
	}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("cliArgs = %#v, want %#v", gotArgs, wantArgs)
	}

	lc.waitEvent(t, "tray", 300*time.Millisecond)
	close(exitCh)
	lc.waitEvent(t, "show", 300*time.Millisecond)
}

func TestBuildEndfieldCLIArgsWithDimensions(t *testing.T) {
	gameCfg := config.GameConfig{
		GameDir: `D:\Games\Endfield`,
		Extra:   map[string]any{"renderMode": "dx11"},
	}
	opts := model.LaunchOptions{
		GameID:     "endfield",
		Borderless: false,
		Width:      1920,
		Height:     1080,
		ExtraArgs:  "-windowed",
	}
	got := buildEndfieldCLIArgs(gameCfg, opts)
	want := []string{
		"endfield", "--dir", `D:\Games\Endfield`,
		"--borderless=false",
		"--render-mode", "dx11",
		"--width", "1920", "--height", "1080",
		"--extra-args", "-windowed",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildEndfieldCLIArgs = %#v, want %#v", got, want)
	}

	// Only one dimension > 0 should omit both width and height.
	optsPartial := model.LaunchOptions{
		GameID:     "endfield",
		Borderless: true,
		Width:      1920,
		Height:     0,
		Extra:      map[string]any{"renderMode": "vulkan"},
	}
	gotPartial := buildEndfieldCLIArgs(gameCfg, optsPartial)
	wantPartial := []string{
		"endfield", "--dir", `D:\Games\Endfield`,
		"--borderless=true",
		"--render-mode", "vulkan",
	}
	if !reflect.DeepEqual(gotPartial, wantPartial) {
		t.Fatalf("buildEndfieldCLIArgs(partial) = %#v, want %#v", gotPartial, wantPartial)
	}
}
