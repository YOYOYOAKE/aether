//go:build windows

package endfield_test

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/model"
)

func TestMetaAndInterfaces(t *testing.T) {
	g := endfield.New()
	var _ games.Game = g

	if g.ID() != "endfield" {
		t.Fatalf("ID() = %q, want endfield", g.ID())
	}
	meta := g.Meta()
	if meta.Name != "明日方舟：终末地" || meta.ExeName != "Endfield.exe" || meta.Order != 2 {
		t.Fatalf("unexpected Meta: %+v", meta)
	}
	if !meta.Capabilities.Launch || !meta.Capabilities.Gacha || !meta.Capabilities.Updater ||
		meta.Capabilities.FPSUnlock ||
		!reflect.DeepEqual(meta.Capabilities.RenderModes, []string{endfield.RenderModeVulkan, endfield.RenderModeDX11}) ||
		meta.Capabilities.GachaCredentialMode != "memory_input" {
		t.Fatalf("unexpected Capabilities: %+v", meta.Capabilities)
	}

	fs := flag.NewFlagSet("endfield", flag.ContinueOnError)
	extra := make(map[string]any)
	g.RegisterLaunchFlags(fs, extra)
	if fs.Lookup("render-mode") == nil {
		t.Fatalf("expected --render-mode flag to be registered")
	}
	if err := fs.Parse([]string{"--render-mode", "DX11"}); err != nil {
		t.Fatalf("fs.Parse(--render-mode DX11) failed: %v", err)
	}
	if extra["renderMode"] != endfield.RenderModeDX11 {
		t.Fatalf("extra[renderMode] = %#v, want %q", extra["renderMode"], endfield.RenderModeDX11)
	}
	if err := fs.Parse([]string{"--render-mode=vulkan"}); err != nil {
		t.Fatalf("fs.Parse(--render-mode=vulkan) failed: %v", err)
	}
	if extra["renderMode"] != endfield.RenderModeVulkan {
		t.Fatalf("extra[renderMode] = %#v, want %q", extra["renderMode"], endfield.RenderModeVulkan)
	}
	fsBad := flag.NewFlagSet("endfield", flag.ContinueOnError)
	extraBad := make(map[string]any)
	g.RegisterLaunchFlags(fsBad, extraBad)
	if err := fsBad.Parse([]string{"--render-mode", "opengl"}); err == nil {
		t.Fatalf("expected invalid render mode to fail parsing")
	}
}

func TestBuildArgs(t *testing.T) {
	// Default (unspecified renderMode) prepends -vulkan.
	opts := model.LaunchOptions{
		Borderless: true,
		Width:      1920,
		Height:     1080,
		ExtraArgs:  `--verbose "quoted arg"`,
		Extra:      map[string]any{"useDX12": true}, // ignored for endfield
	}
	got := endfield.BuildArgs(opts)
	want := []string{
		"-vulkan",
		"-popupwindow",
		"-screen-width", "1920",
		"-screen-height", "1080",
		"--verbose",
		"quoted arg",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildArgs = %#v, want %#v", got, want)
	}

	// Config fallback uses cfg.Extra["renderMode"] = "dx11".
	cfgDX11 := config.GameConfig{Extra: map[string]any{"renderMode": "dx11"}}
	gotDX11 := endfield.BuildArgsWithConfig(cfgDX11, model.LaunchOptions{Borderless: true})
	wantDX11 := []string{"-force-d3d11", "-popupwindow"}
	if !reflect.DeepEqual(gotDX11, wantDX11) {
		t.Fatalf("BuildArgsWithConfig(dx11) = %#v, want %#v", gotDX11, wantDX11)
	}

	// opts.Extra overrides cfg.Extra.
	gotOverride := endfield.BuildArgsWithConfig(cfgDX11, model.LaunchOptions{
		Extra: map[string]any{"renderMode": "vulkan"},
	})
	wantOverride := []string{"-vulkan"}
	if !reflect.DeepEqual(gotOverride, wantOverride) {
		t.Fatalf("BuildArgsWithConfig(override) = %#v, want %#v", gotOverride, wantOverride)
	}

	// User ExtraArgs renderer flags prevent prepending another renderer flag.
	for _, userFlag := range []string{"-vulkan", "-force-vulkan", "-force-d3d11", "-force-d3d12"} {
		gotUser := endfield.BuildArgsWithConfig(cfgDX11, model.LaunchOptions{
			Borderless: true,
			ExtraArgs:  userFlag + " -custom",
		})
		wantUser := []string{"-popupwindow", userFlag, "-custom"}
		if !reflect.DeepEqual(gotUser, wantUser) {
			t.Fatalf("BuildArgsWithConfig(user %s) = %#v, want %#v", userFlag, gotUser, wantUser)
		}
	}

	// Zero-value options default to -vulkan.
	if def := endfield.BuildArgs(model.LaunchOptions{GameID: endfield.GameID}); !reflect.DeepEqual(def, []string{"-vulkan"}) {
		t.Fatalf("BuildArgs(empty) = %#v, want [-vulkan]", def)
	}

	// Only one of Width/Height set emits no resolution args.
	if wOnly := endfield.BuildArgs(model.LaunchOptions{Width: 1920}); !reflect.DeepEqual(wOnly, []string{"-vulkan"}) {
		t.Fatalf("BuildArgs(width only) = %#v, want [-vulkan]", wOnly)
	}
	if hOnly := endfield.BuildArgs(model.LaunchOptions{Height: 1080}); !reflect.DeepEqual(hOnly, []string{"-vulkan"}) {
		t.Fatalf("BuildArgs(height only) = %#v, want [-vulkan]", hOnly)
	}
}

func TestValidateDirAndConfigINI(t *testing.T) {
	tmp := t.TempDir()
	if endfield.ValidateDir(tmp) {
		t.Fatalf("expected empty dir to be invalid")
	}
	if err := os.WriteFile(filepath.Join(tmp, endfield.ExeName), []byte("stub"), 0o644); err != nil {
		t.Fatalf("WriteFile %s: %v", endfield.ExeName, err)
	}
	if !endfield.ValidateDir(tmp) {
		t.Fatalf("expected dir with %s to be valid", endfield.ExeName)
	}

	content := "[general]\ngame_version=1.0.2\n"
	if err := os.WriteFile(filepath.Join(tmp, endfield.ConfigFileName), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile config.ini: %v", err)
	}
	m, err := endfield.ReadConfigINI(tmp)
	if err != nil {
		t.Fatalf("ReadConfigINI failed: %v", err)
	}
	if m["game_version"] != "1.0.2" {
		t.Fatalf("game_version = %q, want 1.0.2", m["game_version"])
	}
}

func TestModelHelpers(t *testing.T) {
	got := model.SplitExtraArgs(`-foo "bar baz" 'single quoted' --flag=1`)
	want := []string{"-foo", "bar baz", "single quoted", "--flag=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitExtraArgs = %#v, want %#v", got, want)
	}

	sections := model.ParseINI("top=value\n# comment\n[SectionA]\nKey = Val\n")
	if sections[""]["top"] != "value" {
		t.Fatalf("expected top=value, got %q", sections[""]["top"])
	}
	if sections["sectiona"]["key"] != "Val" {
		t.Fatalf("expected sectiona.key=Val, got %q", sections["sectiona"]["key"])
	}
}

func TestStatusEncryptedConfigINI(t *testing.T) {
	gameDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gameDir, endfield.ExeName), []byte("stub"), 0o644); err != nil {
		t.Fatalf("write %s: %v", endfield.ExeName, err)
	}

	encCfg, err := endfield.EncryptHypergryphData([]byte("version=1.7.2\nchannel=1\nsub_channel=1\n"))
	if err != nil {
		t.Fatalf("EncryptHypergryphData failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, endfield.ConfigFileName), encCfg, 0o644); err != nil {
		t.Fatalf("write encrypted config.ini: %v", err)
	}

	g := endfield.New()
	st := g.Status(config.GameConfig{GameDir: gameDir})
	if !st.Installed {
		t.Fatalf("expected Installed=true, got %+v", st)
	}
	if st.Version != "1.7.2" {
		t.Fatalf("Status().Version = %q, want 1.7.2", st.Version)
	}
}

func TestFindSignedGamesExe(t *testing.T) {
	t.Run("finds versioned 1.7.4/Games.exe from gameDir grandparent", func(t *testing.T) {
		launcherRoot := t.TempDir()
		gameDir := filepath.Join(launcherRoot, "games", "Endfield Game")
		if err := os.MkdirAll(gameDir, 0o755); err != nil {
			t.Fatalf("mkdir gameDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(gameDir, endfield.ExeName), []byte("endfield"), 0o644); err != nil {
			t.Fatalf("write Endfield.exe: %v", err)
		}

		wantExe := filepath.Join(launcherRoot, "1.7.4", endfield.SignedParentExeName)
		if err := os.MkdirAll(filepath.Dir(wantExe), 0o755); err != nil {
			t.Fatalf("mkdir 1.7.4: %v", err)
		}
		if err := os.WriteFile(wantExe, []byte("signed-games-1.7.4"), 0o644); err != nil {
			t.Fatalf("write Games.exe: %v", err)
		}

		gotExe, cleanupDir, err := endfield.FindSignedGamesExe(gameDir, "")
		if err != nil {
			t.Fatalf("FindSignedGamesExe failed: %v", err)
		}
		if gotExe != wantExe {
			t.Fatalf("exePath = %q, want %q", gotExe, wantExe)
		}
		if cleanupDir != "" {
			t.Fatalf("expected empty tempDirToCleanup for official launcher Games.exe, got %q", cleanupDir)
		}
	})

	t.Run("picks highest semver versioned subdir and breaks ties by mtime", func(t *testing.T) {
		launcherRoot := t.TempDir()
		launcherExe := filepath.Join(launcherRoot, "Hypergryph Launcher.exe")
		if err := os.WriteFile(launcherExe, []byte("launcher"), 0o644); err != nil {
			t.Fatalf("write launcher exe: %v", err)
		}

		writeVer := func(ver string, mod time.Time) string {
			p := filepath.Join(launcherRoot, ver, endfield.SignedParentExeName)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", ver, err)
			}
			if err := os.WriteFile(p, []byte("games-"+ver), 0o644); err != nil {
				t.Fatalf("write %s: %v", p, err)
			}
			if err := os.Chtimes(p, mod, mod); err != nil {
				t.Fatalf("chtimes %s: %v", p, err)
			}
			return p
		}

		now := time.Now().Truncate(time.Second)
		writeVer("1.7.2", now.Add(-2*time.Hour))
		writeVer("1.7.4", now) // newer mtime, lower semver than 1.10.0
		wantHighest := writeVer("1.10.0", now.Add(-1*time.Hour))

		// Also add a direct Games.exe to ensure versioned subdir still wins.
		if err := os.WriteFile(filepath.Join(launcherRoot, endfield.SignedParentExeName), []byte("direct"), 0o644); err != nil {
			t.Fatalf("write direct Games.exe: %v", err)
		}

		gameDir := t.TempDir()
		gotExe, cleanupDir, err := endfield.FindSignedGamesExe(gameDir, launcherExe)
		if err != nil {
			t.Fatalf("FindSignedGamesExe failed: %v", err)
		}
		if gotExe != wantHighest {
			t.Fatalf("exePath = %q, want %q", gotExe, wantHighest)
		}
		if cleanupDir != "" {
			t.Fatalf("expected empty cleanupDir, got %q", cleanupDir)
		}
	})

	t.Run("fallback copies PlatformProcess.exe to temp Games.exe when launcher absent", func(t *testing.T) {
		isolatedParent := t.TempDir()
		gameDir := filepath.Join(isolatedParent, "Endfield Game")
		if err := os.MkdirAll(gameDir, 0o755); err != nil {
			t.Fatalf("mkdir gameDir: %v", err)
		}

		platformBytes := []byte("signed-platform-process-payload")
		if err := os.WriteFile(filepath.Join(gameDir, "PlatformProcess.exe"), platformBytes, 0o644); err != nil {
			t.Fatalf("write PlatformProcess.exe: %v", err)
		}
		if err := os.WriteFile(filepath.Join(gameDir, endfield.ExeName), []byte("endfield-exe-payload"), 0o644); err != nil {
			t.Fatalf("write Endfield.exe: %v", err)
		}

		gotExe, cleanupDir, err := endfield.FindSignedGamesExe(gameDir, "")
		if err != nil {
			t.Fatalf("FindSignedGamesExe fallback failed: %v", err)
		}
		if cleanupDir == "" {
			t.Fatalf("expected non-empty tempDirToCleanup for fallback copy")
		}
		defer os.RemoveAll(cleanupDir)

		if filepath.Base(gotExe) != endfield.SignedParentExeName {
			t.Fatalf("staged exe base name = %q, want %q", filepath.Base(gotExe), endfield.SignedParentExeName)
		}
		if filepath.Dir(gotExe) != cleanupDir {
			t.Fatalf("staged exe dir = %q, want %q", filepath.Dir(gotExe), cleanupDir)
		}
		copied, err := os.ReadFile(gotExe)
		if err != nil {
			t.Fatalf("read staged Games.exe: %v", err)
		}
		if !bytes.Equal(copied, platformBytes) {
			t.Fatalf("staged Games.exe content mismatch: got %q, want %q", string(copied), string(platformBytes))
		}
	})

	t.Run("fallback uses Endfield.exe when PlatformProcess.exe is absent", func(t *testing.T) {
		isolatedParent := t.TempDir()
		gameDir := filepath.Join(isolatedParent, "Endfield Game")
		if err := os.MkdirAll(gameDir, 0o755); err != nil {
			t.Fatalf("mkdir gameDir: %v", err)
		}

		endfieldBytes := []byte("signed-endfield-exe-fallback")
		if err := os.WriteFile(filepath.Join(gameDir, endfield.ExeName), endfieldBytes, 0o644); err != nil {
			t.Fatalf("write Endfield.exe: %v", err)
		}

		gotExe, cleanupDir, err := endfield.FindSignedGamesExe(gameDir, "")
		if err != nil {
			t.Fatalf("FindSignedGamesExe fallback to Endfield.exe failed: %v", err)
		}
		if cleanupDir == "" {
			t.Fatalf("expected non-empty tempDirToCleanup")
		}
		defer os.RemoveAll(cleanupDir)

		copied, err := os.ReadFile(gotExe)
		if err != nil {
			t.Fatalf("read staged Games.exe: %v", err)
		}
		if !bytes.Equal(copied, endfieldBytes) {
			t.Fatalf("staged Games.exe content mismatch: got %q, want %q", string(copied), string(endfieldBytes))
		}
	})
}
