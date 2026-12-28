//go:build windows

package genshin_test

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/games/genshin"
	"aether/internal/model"
)

func TestMetaAndInterfaces(t *testing.T) {
	g := genshin.New()
	var _ games.Game = g
	var _ games.FPSUnlocker = g

	if g.ID() != "genshin" {
		t.Fatalf("ID() = %q, want genshin", g.ID())
	}
	meta := g.Meta()
	if meta.Name != "原神" || meta.ExeName != "YuanShen.exe" || meta.Order != 1 {
		t.Fatalf("unexpected Meta: %+v", meta)
	}
	if !meta.Capabilities.Launch || !meta.Capabilities.Gacha || !meta.Capabilities.Updater ||
		!meta.Capabilities.FPSUnlock || len(meta.Capabilities.RenderModes) != 0 ||
		meta.Capabilities.GachaCredentialMode != "webcache" {
		t.Fatalf("unexpected Capabilities: %+v", meta.Capabilities)
	}
	if !g.SupportsFPSUnlock() {
		t.Fatalf("expected SupportsFPSUnlock() == true")
	}
}

func TestRegisterLaunchFlags(t *testing.T) {
	g := genshin.New()
	fs := flag.NewFlagSet("genshin", flag.ContinueOnError)
	extra := make(map[string]any)
	g.RegisterLaunchFlags(fs, extra)

	for _, name := range []string{"fps-unlock", "unlocked-fps"} {
		if fs.Lookup(name) == nil {
			t.Fatalf("expected flag %q to be registered", name)
		}
	}
	if fs.Lookup("dx12") != nil {
		t.Fatalf("expected flag \"dx12\" to be removed")
	}

	if err := fs.Parse([]string{"--fps-unlock=true", "--unlocked-fps", "100"}); err != nil {
		t.Fatalf("fs.Parse failed: %v", err)
	}
	fpsMap, ok := extra["fpsUnlock"].(map[string]any)
	if !ok {
		t.Fatalf("extra[fpsUnlock] = %#v, want map[string]any", extra["fpsUnlock"])
	}
	if fpsMap["enabled"] != true {
		t.Fatalf("fpsUnlock[enabled] = %#v, want true", fpsMap["enabled"])
	}
	if fpsMap["targetFPS"] != 100 {
		t.Fatalf("fpsUnlock[targetFPS] = %#v, want 100", fpsMap["targetFPS"])
	}
}

func TestBuildArgs(t *testing.T) {
	opts := model.LaunchOptions{
		Borderless: true,
		Width:      2560,
		Height:     1440,
		ExtraArgs:  `-screen-fullscreen 0 -custom "a b"`,
		Extra:      map[string]any{"useDX12": true}, // legacy field ignored
	}
	got := genshin.BuildArgs(opts)
	want := []string{
		"-popupwindow",
		"-screen-width", "2560",
		"-screen-height", "1440",
		"-screen-fullscreen", "0",
		"-custom", "a b",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildArgs = %#v, want %#v", got, want)
	}

	// BuildArgsWithConfig also ignores legacy useDX12.
	cfg := config.GameConfig{Extra: map[string]any{"useDX12": true}}
	gotFromCfg := genshin.BuildArgsWithConfig(cfg, model.LaunchOptions{Borderless: true})
	wantFromCfg := []string{"-popupwindow"}
	if !reflect.DeepEqual(gotFromCfg, wantFromCfg) {
		t.Fatalf("BuildArgsWithConfig = %#v, want %#v", gotFromCfg, wantFromCfg)
	}

	// Zero-value options emit no launch args (100% follow in-game settings).
	if empty := genshin.BuildArgs(model.LaunchOptions{GameID: genshin.GameID}); len(empty) != 0 {
		t.Fatalf("BuildArgs(empty) = %#v, want empty", empty)
	}

	// Only one of Width/Height set emits no resolution args.
	if wOnly := genshin.BuildArgs(model.LaunchOptions{Width: 1920}); len(wOnly) != 0 {
		t.Fatalf("BuildArgs(width only) = %#v, want empty", wOnly)
	}
	if hOnly := genshin.BuildArgs(model.LaunchOptions{Height: 1080}); len(hOnly) != 0 {
		t.Fatalf("BuildArgs(height only) = %#v, want empty", hOnly)
	}
}

func TestValidateDirAndConfigINI(t *testing.T) {
	tmp := t.TempDir()
	if genshin.ValidateDir(tmp) {
		t.Fatalf("expected empty dir to be invalid")
	}

	if err := os.WriteFile(filepath.Join(tmp, genshin.ExeName), []byte("stub"), 0o644); err != nil {
		t.Fatalf("WriteFile %s: %v", genshin.ExeName, err)
	}
	if !genshin.ValidateDir(tmp) {
		t.Fatalf("expected dir with %s to be valid", genshin.ExeName)
	}

	content := "\uFEFF; sample comment\n[General]\nchannel=1\ncps=mihoyo\ngame_version=5.4.0\nsub_channel=0\n"
	if err := os.WriteFile(filepath.Join(tmp, genshin.ConfigFileName), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile config.ini: %v", err)
	}
	ini, err := genshin.ReadConfigINI(tmp)
	if err != nil {
		t.Fatalf("ReadConfigINI failed: %v", err)
	}
	if ini.GameVersion != "5.4.0" || ini.Channel != "1" || ini.SubChannel != "0" || ini.CPS != "mihoyo" {
		t.Fatalf("unexpected ConfigINI: %+v", ini)
	}
}
