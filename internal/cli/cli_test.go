package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strconv"
	"testing"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/model"
)

type mockSignedParentGame struct {
	mockGame
	calledSignedParent bool
	signedParentErr    error
}

func (m *mockSignedParentGame) LaunchWithSignedParent(_ context.Context, cfg config.GameConfig, opts model.LaunchOptions) error {
	m.calledSignedParent = true
	m.gotCfg = cfg
	m.gotOpts = opts
	return m.signedParentErr
}

type mockFPSGame struct {
	mockGame
	calledFPS    bool
	gotDataDir   string
	gotTargetFPS int
	fpsErr       error
}

func (m *mockFPSGame) LaunchWithFPSUnlock(_ context.Context, dataDir string, cfg config.GameConfig, opts model.LaunchOptions, targetFPS int) error {
	m.calledFPS = true
	m.gotDataDir = dataDir
	m.gotCfg = cfg
	m.gotOpts = opts
	m.gotTargetFPS = targetFPS
	return m.fpsErr
}

type mockGame struct {
	id           string
	detectResult model.DetectResult
	launchErr    error
	launchPID    int

	registerFlags func(fs *flag.FlagSet, extra map[string]any)

	calledLaunch bool
	gotCfg       config.GameConfig
	gotOpts      model.LaunchOptions
}

func (m *mockGame) ID() string { return m.id }
func (m *mockGame) Meta() model.GameMeta {
	return model.GameMeta{ID: m.id, Name: m.id, ExeName: m.id + ".exe", Order: 1}
}
func (m *mockGame) Detect() model.DetectResult                  { return m.detectResult }
func (m *mockGame) Status(_ config.GameConfig) model.GameStatus { return model.GameStatus{GameID: m.id} }
func (m *mockGame) Launch(cfg config.GameConfig, opts model.LaunchOptions) (int, error) {
	m.calledLaunch = true
	m.gotCfg = cfg
	m.gotOpts = opts
	if m.launchErr != nil {
		return 0, m.launchErr
	}
	return m.launchPID, nil
}
func (m *mockGame) OpenOfficialLauncher(_ config.GameConfig) error { return nil }
func (m *mockGame) RegisterLaunchFlags(fs *flag.FlagSet, extra map[string]any) {
	if m.registerFlags != nil {
		m.registerFlags(fs, extra)
	}
}

func genshinLikeRegisterFlags(fs *flag.FlagSet, extra map[string]any) {
	fs.Var(&testNestedBoolFlag{target: extra, section: "fpsUnlock", key: "enabled"}, "fps-unlock", "fps-unlock")
	fs.Var(&testNestedIntFlag{target: extra, section: "fpsUnlock", key: "targetFPS"}, "unlocked-fps", "unlocked-fps")
}

func endfieldLikeRegisterFlags(fs *flag.FlagSet, extra map[string]any) {
	fs.Var(&testStringFlag{target: extra, key: "renderMode"}, "render-mode", "render-mode")
}

type testStringFlag struct {
	target map[string]any
	key    string
	val    string
}

func (f *testStringFlag) String() string { return f.val }
func (f *testStringFlag) Set(s string) error {
	f.val = s
	f.target[f.key] = s
	return nil
}

type testNestedBoolFlag struct {
	target  map[string]any
	section string
	key     string
	val     bool
}

func (f *testNestedBoolFlag) String() string   { return strconv.FormatBool(f.val) }
func (f *testNestedBoolFlag) IsBoolFlag() bool { return true }
func (f *testNestedBoolFlag) Set(s string) error {
	v, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	f.val = v
	m, _ := f.target[f.section].(map[string]any)
	if m == nil {
		m = make(map[string]any)
		f.target[f.section] = m
	}
	m[f.key] = v
	return nil
}

type testNestedIntFlag struct {
	target  map[string]any
	section string
	key     string
	val     int
}

func (f *testNestedIntFlag) String() string { return strconv.Itoa(f.val) }
func (f *testNestedIntFlag) Set(s string) error {
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return fmt.Errorf("invalid fps %q", s)
	}
	f.val = v
	m, _ := f.target[f.section].(map[string]any)
	if m == nil {
		m = make(map[string]any)
		f.target[f.section] = m
	}
	m[f.key] = v
	return nil
}

func baseGenshinConfig() config.GameConfig {
	return config.GameConfig{
		GameDir:      `C:\Games\Genshin`,
		LauncherPath: `C:\Games\launcher.exe`,
		RunAsAdmin:   true,
		Borderless:   true,
		Width:        2560,
		Height:       1440,
		ExtraArgs:    "-saved",
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          true,
				"targetFPS":        120,
				"acknowledgedRisk": true,
			},
		},
	}
}

func TestParseLaunchArgsCommonAndGameSpecific(t *testing.T) {
	g := &mockGame{id: "genshin", registerFlags: genshinLikeRegisterFlags}
	base := config.GameConfig{
		GameDir: `D:\Genshin`,
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          false,
				"targetFPS":        120,
				"acknowledgedRisk": true,
			},
		},
	}

	cfg, opts, err := ParseLaunchArgs("genshin", []string{
		"--borderless",
		"--width", "1920",
		"--height=1080",
		"--admin",
		"--extra-args", "-foo bar",
		"--fps-unlock",
		"--unlocked-fps", "100",
	}, base, g)
	if err != nil {
		t.Fatalf("ParseLaunchArgs failed: %v", err)
	}
	if !cfg.Borderless || cfg.Width != 1920 || cfg.Height != 1080 || !cfg.RunAsAdmin || cfg.ExtraArgs != "-foo bar" {
		t.Fatalf("unexpected merged cfg: %+v", cfg)
	}
	if !opts.Borderless || opts.Width != 1920 || opts.Height != 1080 || !opts.RunAsAdmin || opts.ExtraArgs != "-foo bar" {
		t.Fatalf("unexpected opts: %+v", opts)
	}
	fpsMap := opts.Extra["fpsUnlock"].(map[string]any)
	if fpsMap["enabled"] != true || fpsMap["targetFPS"] != 100 || fpsMap["acknowledgedRisk"] != true {
		t.Fatalf("unexpected fpsUnlock map: %#v", fpsMap)
	}
}

func TestParseLaunchArgsExplicitFalseOverridesAndInherits(t *testing.T) {
	g := &mockGame{id: "genshin", registerFlags: genshinLikeRegisterFlags}
	base := baseGenshinConfig()

	cfg, opts, err := ParseLaunchArgs("genshin", []string{
		"--borderless=false",
		"--fps-unlock=false",
	}, base, g)
	if err != nil {
		t.Fatalf("ParseLaunchArgs failed: %v", err)
	}
	if cfg.Borderless || opts.Borderless {
		t.Fatalf("expected --borderless=false to override saved true")
	}
	// Unspecified flags inherit saved config values.
	if cfg.Width != 2560 || cfg.Height != 1440 || !cfg.RunAsAdmin || cfg.ExtraArgs != "-saved" {
		t.Fatalf("expected unspecified flags to inherit base config, got %+v", cfg)
	}
	fpsMap := opts.Extra["fpsUnlock"].(map[string]any)
	if fpsMap["enabled"] != false {
		t.Fatalf("expected --fps-unlock=false to override saved true, got %#v", fpsMap["enabled"])
	}
	if fpsMap["targetFPS"] != 120 || fpsMap["acknowledgedRisk"] != true {
		t.Fatalf("expected unspecified fpsUnlock fields preserved, got %#v", fpsMap)
	}
	// Ensure base config was not mutated.
	origFPS := base.Extra["fpsUnlock"].(map[string]any)
	if origFPS["enabled"] != true {
		t.Fatalf("base config map was mutated: %#v", origFPS)
	}
}

func TestRunExitCodesAndMockLaunch(t *testing.T) {
	tmp := t.TempDir()
	store := config.NewStore(filepath.Join(tmp, "config.json"))
	cfg := config.Default()
	cfg.Games["genshin"] = baseGenshinConfig()
	if err := store.Save(cfg); err != nil {
		t.Fatalf("store.Save failed: %v", err)
	}

	g := &mockGame{
		id:            "genshin",
		launchPID:     4242,
		registerFlags: genshinLikeRegisterFlags,
	}
	reg := games.NewRegistry(g)

	var stdout, stderr bytes.Buffer

	// --help -> 0
	if code := runWithWriters([]string{"--help"}, store, reg, &stdout, &stderr); code != ExitOK {
		t.Fatalf("Run(--help) = %d, want %d", code, ExitOK)
	}
	stdout.Reset()
	stderr.Reset()
	if code := runWithWriters([]string{"genshin", "--help"}, store, reg, &stdout, &stderr); code != ExitOK {
		t.Fatalf("Run(genshin --help) = %d, want %d", code, ExitOK)
	}

	// unknown game -> 2
	stdout.Reset()
	stderr.Reset()
	if code := runWithWriters([]string{"unknown-game"}, store, reg, &stdout, &stderr); code != ExitUsage {
		t.Fatalf("Run(unknown-game) = %d, want %d", code, ExitUsage)
	}

	// invalid flag -> 2
	stdout.Reset()
	stderr.Reset()
	if code := runWithWriters([]string{"genshin", "--not-a-flag"}, store, reg, &stdout, &stderr); code != ExitUsage {
		t.Fatalf("Run(--not-a-flag) = %d, want %d", code, ExitUsage)
	}

	// optional launch subcommand + overrides -> 0 and calls Launch
	stdout.Reset()
	stderr.Reset()
	if code := runWithWriters([]string{"genshin", "launch", "--width", "1920"}, store, reg, &stdout, &stderr); code != ExitOK {
		t.Fatalf("Run(launch) = %d, want %d (stderr=%s)", code, ExitOK, stderr.String())
	}
	if !g.calledLaunch {
		t.Fatalf("expected Launch to be called")
	}
	if g.gotCfg.GameDir != `C:\Games\Genshin` || g.gotOpts.Width != 1920 || g.gotOpts.Height != 1440 || !g.gotOpts.Borderless {
		t.Fatalf("unexpected Launch args: cfg=%+v opts=%+v", g.gotCfg, g.gotOpts)
	}
}

func TestRunDetectFallbackAndRuntimeError(t *testing.T) {
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"))
	g := &mockGame{
		id:           "genshin",
		detectResult: model.DetectResult{GameID: "genshin", Found: true, GameDir: `E:\Detected\Genshin`},
		launchPID:    101,
	}
	reg := games.NewRegistry(g)

	var stdout, stderr bytes.Buffer
	if code := runWithWriters([]string{"genshin"}, store, reg, &stdout, &stderr); code != ExitOK {
		t.Fatalf("expected detect fallback success, got %d (stderr=%s)", code, stderr.String())
	}
	if g.gotCfg.GameDir != `E:\Detected\Genshin` {
		t.Fatalf("expected detected dir, got %q", g.gotCfg.GameDir)
	}

	// No dir and not detected -> exit code 1
	g.detectResult = model.DetectResult{GameID: "genshin", Found: false}
	g.calledLaunch = false
	if code := runWithWriters([]string{"genshin"}, store, reg, &stdout, &stderr); code != ExitRuntime {
		t.Fatalf("expected ExitRuntime when dir missing, got %d", code)
	}
	if g.calledLaunch {
		t.Fatalf("Launch should not be called when dir is missing")
	}
}

func TestRunFPSUnlockRouting(t *testing.T) {
	tmp := t.TempDir()
	store := config.NewStore(filepath.Join(tmp, "config.json"))
	cfg := config.Default()
	cfg.Games["genshin"] = baseGenshinConfig() // fpsUnlock.enabled = true, targetFPS = 120
	if err := store.Save(cfg); err != nil {
		t.Fatalf("store.Save failed: %v", err)
	}

	// 1. Passing --fps-unlock --unlocked-fps 144 routes to LaunchWithFPSUnlock(targetFPS=144).
	g1 := &mockFPSGame{
		mockGame: mockGame{id: "genshin", launchPID: 111, registerFlags: genshinLikeRegisterFlags},
	}
	reg1 := games.NewRegistry(g1)
	var stdout, stderr bytes.Buffer
	if code := runWithWriters([]string{"genshin", "--fps-unlock", "--unlocked-fps", "144"}, store, reg1, &stdout, &stderr); code != ExitOK {
		t.Fatalf("Run(--fps-unlock) = %d, want %d (stderr=%s)", code, ExitOK, stderr.String())
	}
	if !g1.calledFPS || g1.calledLaunch {
		t.Fatalf("expected LaunchWithFPSUnlock=true and Launch=false, got fps=%v launch=%v", g1.calledFPS, g1.calledLaunch)
	}
	if g1.gotTargetFPS != 144 {
		t.Fatalf("gotTargetFPS = %d, want 144", g1.gotTargetFPS)
	}
	if g1.gotDataDir != tmp {
		t.Fatalf("gotDataDir = %q, want %q", g1.gotDataDir, tmp)
	}

	// 2. Passing --fps-unlock=false over saved enabled=true routes to plain Launch.
	g2 := &mockFPSGame{
		mockGame: mockGame{id: "genshin", launchPID: 222, registerFlags: genshinLikeRegisterFlags},
	}
	reg2 := games.NewRegistry(g2)
	stdout.Reset()
	stderr.Reset()
	if code := runWithWriters([]string{"genshin", "--fps-unlock=false"}, store, reg2, &stdout, &stderr); code != ExitOK {
		t.Fatalf("Run(--fps-unlock=false) = %d, want %d (stderr=%s)", code, ExitOK, stderr.String())
	}
	if g2.calledFPS || !g2.calledLaunch {
		t.Fatalf("expected LaunchWithFPSUnlock=false and Launch=true, got fps=%v launch=%v", g2.calledFPS, g2.calledLaunch)
	}
}

func TestRunSignedParentRouting(t *testing.T) {
	tmp := t.TempDir()
	store := config.NewStore(filepath.Join(tmp, "config.json"))
	cfg := config.Default()
	cfg.Games["endfield"] = config.GameConfig{
		GameDir:    `C:\Games\Endfield`,
		Borderless: true,
		Width:      1920,
		Height:     1080,
		ExtraArgs:  "-saved-ef",
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("store.Save failed: %v", err)
	}

	g := &mockSignedParentGame{
		mockGame: mockGame{id: "endfield", launchPID: 333, registerFlags: endfieldLikeRegisterFlags},
	}
	reg := games.NewRegistry(g)

	var stdout, stderr bytes.Buffer
	if code := runWithWriters([]string{"endfield", "--width", "2560", "--height", "1440", "--render-mode", "dx11"}, store, reg, &stdout, &stderr); code != ExitOK {
		t.Fatalf("Run(endfield) = %d, want %d (stderr=%s)", code, ExitOK, stderr.String())
	}
	if !g.calledSignedParent || g.calledLaunch {
		t.Fatalf("expected LaunchWithSignedParent=true and Launch=false, got signedParent=%v launch=%v", g.calledSignedParent, g.calledLaunch)
	}
	if g.gotCfg.GameDir != `C:\Games\Endfield` || g.gotOpts.Width != 2560 || g.gotOpts.Height != 1440 || !g.gotOpts.Borderless || g.gotOpts.ExtraArgs != "-saved-ef" {
		t.Fatalf("unexpected LaunchWithSignedParent args: cfg=%+v opts=%+v", g.gotCfg, g.gotOpts)
	}
	if g.gotOpts.Extra["renderMode"] != "dx11" {
		t.Fatalf("expected renderMode=dx11, got %#v", g.gotOpts.Extra["renderMode"])
	}

	// Error from LaunchWithSignedParent maps to ExitRuntime.
	gErr := &mockSignedParentGame{
		mockGame:        mockGame{id: "endfield", launchPID: 444},
		signedParentErr: fmt.Errorf("parent spawn failed"),
	}
	regErr := games.NewRegistry(gErr)
	stdout.Reset()
	stderr.Reset()
	if code := runWithWriters([]string{"endfield"}, store, regErr, &stdout, &stderr); code != ExitRuntime {
		t.Fatalf("Run(endfield error) = %d, want %d", code, ExitRuntime)
	}
	if !gErr.calledSignedParent || gErr.calledLaunch {
		t.Fatalf("expected LaunchWithSignedParent=true and Launch=false on error")
	}
}
