package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultValues(t *testing.T) {
	cfg := Default()
	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
	}
	if cfg.LastGame != GameGenshin {
		t.Fatalf("LastGame = %q, want %q", cfg.LastGame, GameGenshin)
	}
	if cfg.Theme != ThemeDark {
		t.Fatalf("Theme = %q, want %q", cfg.Theme, ThemeDark)
	}
	if cfg.Window.CloseAction != CloseActionQuit {
		t.Fatalf("CloseAction = %q, want %q", cfg.Window.CloseAction, CloseActionQuit)
	}
	if cfg.Window.AfterLaunch != AfterLaunchTray {
		t.Fatalf("AfterLaunch = %q, want %q", cfg.Window.AfterLaunch, AfterLaunchTray)
	}
	if cfg.Window.Material != MaterialMica {
		t.Fatalf("Material = %q, want %q", cfg.Window.Material, MaterialMica)
	}
	if !cfg.Window.ReopenAfterGameExit {
		t.Fatalf("ReopenAfterGameExit = false, want true")
	}
	if cfg.Window.Material != MaterialMica {
		t.Fatalf("Material = %q, want %q", cfg.Window.Material, MaterialMica)
	}
	if cfg.Download.MaxConcurrency != 4 {
		t.Fatalf("MaxConcurrency = %d, want 4", cfg.Download.MaxConcurrency)
	}
	if cfg.Download.SpeedLimitKBps != 0 {
		t.Fatalf("SpeedLimitKBps = %d, want 0", cfg.Download.SpeedLimitKBps)
	}

	g := cfg.Game(GameGenshin)
	if g.Extra == nil {
		t.Fatalf("expected genshin Extra map to be initialized")
	}
	if _, exists := g.Extra["useDX12"]; exists {
		t.Fatalf("expected genshin Extra.useDX12 to be removed, got %#v", g.Extra["useDX12"])
	}
	fps, ok := g.Extra["fpsUnlock"].(map[string]any)
	if !ok {
		t.Fatalf("genshin Extra.fpsUnlock missing or wrong type: %#v", g.Extra["fpsUnlock"])
	}
	if fps["enabled"] != false || fps["targetFPS"] != 120 || fps["acknowledgedRisk"] != false {
		t.Fatalf("unexpected genshin fpsUnlock defaults: %#v", fps)
	}

	ef, ok := cfg.Games[GameEndfield]
	if !ok {
		t.Fatalf("expected endfield entry in Games map")
	}
	if mode, ok := ef.Extra["renderMode"].(string); !ok || mode != "vulkan" {
		t.Fatalf("endfield Extra.renderMode = %#v, want \"vulkan\"", ef.Extra["renderMode"])
	}
}

func TestNormalizeMutualExclusion(t *testing.T) {
	cfg := Default()
	cfg.Window.AfterLaunch = AfterLaunchQuit
	cfg.Window.ReopenAfterGameExit = true
	cfg.Normalize()

	if cfg.Window.ReopenAfterGameExit {
		t.Fatalf("expected ReopenAfterGameExit to be forced false when AfterLaunch == quit")
	}

	cfg.Window.AfterLaunch = AfterLaunchTray
	cfg.Window.ReopenAfterGameExit = true
	cfg.Normalize()
	if !cfg.Window.ReopenAfterGameExit {
		t.Fatalf("expected ReopenAfterGameExit to remain true when AfterLaunch == tray")
	}

	cfg.Window.AfterLaunch = AfterLaunchNone
	cfg.Window.ReopenAfterGameExit = true
	cfg.Normalize()
	if !cfg.Window.ReopenAfterGameExit {
		t.Fatalf("expected ReopenAfterGameExit to remain true when AfterLaunch == none")
	}
}

func TestNormalizeGamesMap(t *testing.T) {
	cfg := Config{
		SchemaVersion: 0,
		LastGame:      "   ",
		Theme:         "sepia",
		Window: WindowConfig{
			CloseAction:         "invalid",
			AfterLaunch:         "invalid",
			ReopenAfterGameExit: true,
			Material:            "glass",
		},
		Download: DownloadConfig{
			MaxConcurrency: 0,
			SpeedLimitKBps: -10,
		},
		Games: nil,
	}
	cfg.Normalize()

	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
	}
	if cfg.LastGame != GameGenshin {
		t.Fatalf("LastGame = %q, want %q", cfg.LastGame, GameGenshin)
	}
	if cfg.Theme != ThemeDark {
		t.Fatalf("Theme = %q, want %q", cfg.Theme, ThemeDark)
	}
	if cfg.Window.CloseAction != CloseActionQuit {
		t.Fatalf("CloseAction = %q, want %q", cfg.Window.CloseAction, CloseActionQuit)
	}
	if cfg.Window.AfterLaunch != AfterLaunchTray {
		t.Fatalf("AfterLaunch = %q, want %q", cfg.Window.AfterLaunch, AfterLaunchTray)
	}
	if cfg.Window.Material != MaterialMica {
		t.Fatalf("Material = %q, want %q", cfg.Window.Material, MaterialMica)
	}
	if cfg.Download.MaxConcurrency != 4 {
		t.Fatalf("MaxConcurrency = %d, want 4", cfg.Download.MaxConcurrency)
	}
	if cfg.Download.SpeedLimitKBps != 0 {
		t.Fatalf("SpeedLimitKBps = %d, want 0", cfg.Download.SpeedLimitKBps)
	}
	if _, ok := cfg.Games[GameGenshin]; !ok {
		t.Fatalf("expected genshin default entry")
	}
	if _, ok := cfg.Games[GameEndfield]; !ok {
		t.Fatalf("expected endfield default entry")
	}
}

func TestGameHelper(t *testing.T) {
	cfg := Default()
	cfg.Games["custom"] = GameConfig{GameDir: `D:\Games\Custom`}
	if got := cfg.Game("custom"); got.GameDir != `D:\Games\Custom` {
		t.Fatalf("Game(custom).GameDir = %q, want %q", got.GameDir, `D:\Games\Custom`)
	}
	if got := cfg.Game("missing"); got.GameDir != "" || got.Extra != nil {
		t.Fatalf("Game(missing) = %+v, want zero value", got)
	}
	var nilCfg *Config
	if got := nilCfg.Game(GameGenshin); got.GameDir != "" {
		t.Fatalf("nilCfg.Game() should return zero value, got %+v", got)
	}
}

func TestLoadMissingFileReturnsDefault(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "config.json"))

	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.LastGame != GameGenshin || cfg.Theme != ThemeDark || cfg.Window.AfterLaunch != AfterLaunchTray {
		t.Fatalf("Load() = %+v, want defaults", cfg)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.json")
	store := NewStore(path)

	want := Default()
	want.LastGame = GameEndfield
	want.Theme = ThemeDark
	want.Window.CloseAction = CloseActionTray
	want.Window.AfterLaunch = AfterLaunchQuit
	want.Window.ReopenAfterGameExit = true // should normalize to false on Save
	want.Window.Material = MaterialAcrylic
	want.Download.MaxConcurrency = 8
	want.Download.SpeedLimitKBps = 20480
	want.Games[GameGenshin] = GameConfig{
		GameDir:    `D:\Games\Genshin Impact Game`,
		RunAsAdmin: true,
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          true,
				"targetFPS":        90,
				"acknowledgedRisk": true,
			},
		},
	}
	want.Games[GameEndfield] = GameConfig{
		GameDir:    `E:\Games\Endfield Game`,
		Borderless: true,
		Width:      2560,
		Height:     1440,
		Extra: map[string]any{
			"renderMode": "dx11",
		},
	}

	if err := store.Save(want); err != nil {
		t.Fatalf("Save() unexpected error: %v", err)
	}

	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no leftover .tmp file, stat err = %v", err)
	}

	store2 := NewStore(path)
	got, err := store2.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if got.LastGame != GameEndfield || got.Theme != ThemeDark {
		t.Fatalf("Load() header mismatch: %+v", got)
	}
	if got.Window.CloseAction != CloseActionTray || got.Window.AfterLaunch != AfterLaunchQuit || got.Window.ReopenAfterGameExit || got.Window.Material != MaterialAcrylic {
		t.Fatalf("Load() window mismatch: %+v", got.Window)
	}
	if got.Download.MaxConcurrency != 8 || got.Download.SpeedLimitKBps != 20480 {
		t.Fatalf("Load() download mismatch: %+v", got.Download)
	}
	g := got.Game(GameGenshin)
	if g.GameDir != `D:\Games\Genshin Impact Game` || !g.RunAsAdmin {
		t.Fatalf("Load() genshin mismatch: %+v", g)
	}
	ef := got.Game(GameEndfield)
	if ef.GameDir != `E:\Games\Endfield Game` || !ef.Borderless || ef.Width != 2560 || ef.Height != 1440 {
		t.Fatalf("Load() endfield mismatch: %+v", ef)
	}
	if ef.Extra["renderMode"] != "dx11" {
		t.Fatalf("Load() endfield Extra.renderMode = %#v, want \"dx11\"", ef.Extra["renderMode"])
	}
}

func TestLoadPartialJSONPreservesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{
		"theme": "sepia",
		"window": {"closeAction": "bogus", "afterLaunch": "quit", "reopenAfterGameExit": true},
		"download": {"maxConcurrency": 0},
		"games": {
			"genshin": {"width": -100, "extra": {"fpsUnlock": {"targetFPS": -5}}}
		}
	}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	store := NewStore(path)
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.LastGame != GameGenshin {
		t.Fatalf("LastGame = %q, want %q", cfg.LastGame, GameGenshin)
	}
	if cfg.Theme != ThemeDark {
		t.Fatalf("Theme = %q, want %q", cfg.Theme, ThemeDark)
	}
	if cfg.Window.CloseAction != CloseActionQuit {
		t.Fatalf("CloseAction = %q, want %q", cfg.Window.CloseAction, CloseActionQuit)
	}
	if cfg.Window.AfterLaunch != AfterLaunchQuit || cfg.Window.ReopenAfterGameExit {
		t.Fatalf("Window = %+v, want quit + reopen=false", cfg.Window)
	}
	if cfg.Window.Material != MaterialMica {
		t.Fatalf("Material = %q, want %q", cfg.Window.Material, MaterialMica)
	}
	if cfg.Download.MaxConcurrency != 4 {
		t.Fatalf("MaxConcurrency = %d, want 4", cfg.Download.MaxConcurrency)
	}
	g := cfg.Game(GameGenshin)
	if g.Width != 0 {
		t.Fatalf("genshin Width = %d, want 0", g.Width)
	}
	fps := g.Extra["fpsUnlock"].(map[string]any)
	if fps["targetFPS"] != 120 {
		t.Fatalf("targetFPS = %#v, want 120", fps["targetFPS"])
	}
}

func TestUpdate(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "config.json"))

	updated, err := store.Update(func(c *Config) {
		c.Theme = ThemeLight
		c.LastGame = GameEndfield
		c.Window.AfterLaunch = AfterLaunchQuit
		c.Window.ReopenAfterGameExit = true
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if updated.Theme != ThemeLight || updated.LastGame != GameEndfield {
		t.Fatalf("Update() = %+v, want light/endfield", updated)
	}
	if updated.Window.ReopenAfterGameExit {
		t.Fatalf("expected Update() to normalize ReopenAfterGameExit to false")
	}
}

func TestIsDevTempDir(t *testing.T) {
	cases := []struct {
		dir  string
		want bool
	}{
		{`C:\Users\dev\AppData\Local\Temp\go-build123456\b001\exe`, true},
		{`C:\Dev\aether\.mygo\dev`, true},
		{`C:\Dev\aether\.mygo`, true},
		{`C:\Games\Aether`, false},
		{`D:\Tools\Aether\bin`, false},
	}
	for _, tc := range cases {
		if got := isDevTempDir(tc.dir); got != tc.want {
			t.Errorf("isDevTempDir(%q) = %v, want %v", tc.dir, got, tc.want)
		}
	}
}
