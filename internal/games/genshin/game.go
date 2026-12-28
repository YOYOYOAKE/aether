//go:build windows

package genshin

import (
	"flag"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"

	"aether/internal/config"
	"aether/internal/model"
	"aether/internal/win32"
)

const (
	// GameID is the canonical registry ID for Genshin Impact (CN official).
	GameID = "genshin"
	// GameName is the display name for Genshin Impact (CN official).
	GameName = "原神"
	// GameOrder controls default sidebar ordering.
	GameOrder = 1

	// ExeName is the CN official server executable name for Genshin Impact.
	ExeName = "YuanShen.exe"
	// DataDirName is the CN official server data directory name.
	DataDirName = "YuanShen_Data"
	// ConfigFileName is the local game metadata INI file in the game directory.
	ConfigFileName = "config.ini"
)

// ConfigINI represents relevant fields from Genshin Impact's config.ini [general] section.
type ConfigINI struct {
	GameVersion string `json:"gameVersion"`
	Channel     string `json:"channel"`
	SubChannel  string `json:"subChannel"`
	CPS         string `json:"cps"`
}

// Game implements games.Game for Genshin Impact (CN official server only).
type Game struct{}

// New returns a new Genshin Impact (CN official) game adapter.
func New() *Game {
	return &Game{}
}

// ID returns the game identifier.
func (g *Game) ID() string {
	return GameID
}

// Meta returns static metadata and capabilities for Genshin Impact (CN official).
func (g *Game) Meta() model.GameMeta {
	return model.GameMeta{
		ID:      GameID,
		Name:    GameName,
		ExeName: ExeName,
		Order:   GameOrder,
		Capabilities: model.Capabilities{
			Launch:              true,
			Gacha:               true,
			GachaCredentialMode: "webcache",
			Updater:             true,
			FPSUnlock:           true,
		},
	}
}

// SupportsFPSUnlock reports that Genshin Impact supports FPS unlocking.
func (g *Game) SupportsFPSUnlock() bool {
	return true
}

// RegisterLaunchFlags registers Genshin-specific launch flags using standard Go flag conventions.
func (g *Game) RegisterLaunchFlags(fs *flag.FlagSet, extra map[string]any) {
	if fs == nil || extra == nil {
		return
	}
	fs.Var(&nestedBoolMapFlag{target: extra, section: "fpsUnlock", key: "enabled"}, "fps-unlock", "enable FPS unlock helper for Genshin Impact")
	fs.Var(&nestedIntMapFlag{target: extra, section: "fpsUnlock", key: "targetFPS"}, "unlocked-fps", "target FPS for Genshin Impact FPS unlock helper")
}

func ensureSectionMap(target map[string]any, section string) map[string]any {
	if existing, ok := target[section].(map[string]any); ok {
		return existing
	}
	m := make(map[string]any)
	target[section] = m
	return m
}

type nestedBoolMapFlag struct {
	target  map[string]any
	section string
	key     string
	val     bool
}

func (f *nestedBoolMapFlag) String() string {
	return strconv.FormatBool(f.val)
}

func (f *nestedBoolMapFlag) Set(s string) error {
	v, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	f.val = v
	ensureSectionMap(f.target, f.section)[f.key] = v
	return nil
}

func (f *nestedBoolMapFlag) IsBoolFlag() bool {
	return true
}

type nestedIntMapFlag struct {
	target  map[string]any
	section string
	key     string
	val     int
}

func (f *nestedIntMapFlag) String() string {
	return strconv.Itoa(f.val)
}

func (f *nestedIntMapFlag) Set(s string) error {
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return fmt.Errorf("invalid FPS value %q (must be a positive integer)", s)
	}
	f.val = v
	ensureSectionMap(f.target, f.section)[f.key] = v
	return nil
}

// ValidateDir reports whether dir is a valid Genshin Impact CN official server directory.
func ValidateDir(dir string) bool {
	if dir == "" {
		return false
	}
	return model.IsRegularFile(filepath.Join(dir, ExeName))
}

// ReadConfigINI reads and parses config.ini from a Genshin Impact game directory.
func ReadConfigINI(gameDir string) (ConfigINI, error) {
	sections, err := model.ParseINIFile(filepath.Join(gameDir, ConfigFileName))
	if err != nil {
		return ConfigINI{}, err
	}
	general := sections["general"]
	return ConfigINI{
		GameVersion: general["game_version"],
		Channel:     general["channel"],
		SubChannel:  general["sub_channel"],
		CPS:         general["cps"],
	}, nil
}

// ExtraBool reads a boolean value from a generic Extra map.
func ExtraBool(m map[string]any, key string) (bool, bool) {
	if m == nil {
		return false, false
	}
	raw, ok := m[key]
	if !ok {
		return false, false
	}
	v, ok := raw.(bool)
	return v, ok
}

// BuildArgs builds the direct launch arguments for YuanShen.exe.
func BuildArgs(opts model.LaunchOptions) []string {
	var args []string
	if opts.Borderless {
		args = append(args, "-popupwindow")
	}
	if opts.Width > 0 && opts.Height > 0 {
		args = append(args, "-screen-width", strconv.Itoa(opts.Width), "-screen-height", strconv.Itoa(opts.Height))
	}
	if strings.TrimSpace(opts.ExtraArgs) != "" {
		args = append(args, model.SplitExtraArgs(opts.ExtraArgs)...)
	}
	return args
}

// BuildArgsWithConfig builds launch arguments for YuanShen.exe using opts.
func BuildArgsWithConfig(_ config.GameConfig, opts model.LaunchOptions) []string {
	return BuildArgs(opts)
}

// Detect probes HoYoPlay/miHoYo CN registry keys and common install paths for Genshin Impact (CN official).
func (g *Game) Detect() model.DetectResult {
	var launcherPath string

	// 1. HoYoPlay CN registry (HKCU\SOFTWARE\miHoYo\HYP\1_1\hk4e_cn)
	if hypDir, ok := win32.ReadRegistryStringAny(
		[]registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE},
		[]string{`SOFTWARE\miHoYo\HYP\1_1\hk4e_cn`},
		"GameInstallPath",
	); ok {
		dir := filepath.Clean(hypDir)
		launcherPath = findLauncherFromHYP()
		if ValidateDir(dir) {
			return makeDetectResult(dir, launcherPath, "registry:hoyoplay-cn")
		}
	}

	// 2. Legacy miHoYo CN launcher registry
	if installPath, ok := win32.ReadRegistryStringAny(
		[]registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER},
		[]string{
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\原神`,
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\HYP_1_1_cn`,
			`SOFTWARE\miHoYo\原神`,
		},
		"InstallPath",
	); ok {
		clean := filepath.Clean(installPath)
		if launcherPath == "" {
			if cand := filepath.Join(clean, "launcher.exe"); model.IsRegularFile(cand) {
				launcherPath = cand
			}
		}
		candidates := []string{
			clean,
			filepath.Join(clean, "Genshin Impact Game"),
			filepath.Join(clean, "games", "Genshin Impact Game"),
		}
		for _, c := range candidates {
			if ValidateDir(c) {
				return makeDetectResult(c, launcherPath, "registry:mihoyo-cn")
			}
		}
	}

	if launcherPath == "" {
		launcherPath = findLauncherFromHYP()
	}

	// 3. Common CN install path probes across drives.
	drives := []string{`C:\`, `D:\`, `E:\`, `F:\`}
	relPaths := []string{
		`Program Files\miHoYo Launcher\games\Genshin Impact Game`,
		`miHoYo Launcher\games\Genshin Impact Game`,
		`Program Files\Genshin Impact\Genshin Impact Game`,
		`Genshin Impact\Genshin Impact Game`,
		`Games\Genshin Impact Game`,
	}
	for _, drive := range drives {
		for _, rel := range relPaths {
			cand := filepath.Join(drive, rel)
			if ValidateDir(cand) {
				if launcherPath == "" {
					if l := findNearbyLauncher(cand); l != "" {
						launcherPath = l
					}
				}
				return makeDetectResult(cand, launcherPath, "probe:common-path")
			}
		}
	}

	return model.DetectResult{
		GameID:       GameID,
		Found:        false,
		LauncherPath: launcherPath,
	}
}

func makeDetectResult(dir, launcherPath, source string) model.DetectResult {
	res := model.DetectResult{
		GameID:       GameID,
		Found:        true,
		GameDir:      dir,
		LauncherPath: launcherPath,
		Source:       source,
	}
	if res.LauncherPath == "" {
		res.LauncherPath = findNearbyLauncher(dir)
	}
	return res
}

func findLauncherFromHYP() string {
	if hypRoot, ok := win32.ReadRegistryStringAny(
		[]registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE},
		[]string{`SOFTWARE\miHoYo\HYP\1_1`},
		"InstallPath",
	); ok {
		cand := filepath.Join(filepath.Clean(hypRoot), "launcher.exe")
		if model.IsRegularFile(cand) {
			return cand
		}
	}
	return ""
}

func findNearbyLauncher(gameDir string) string {
	candidates := []string{
		filepath.Join(filepath.Dir(gameDir), "launcher.exe"),
		filepath.Join(filepath.Dir(filepath.Dir(gameDir)), "launcher.exe"),
	}
	for _, c := range candidates {
		if model.IsRegularFile(c) {
			return c
		}
	}
	return ""
}

// Status returns the current local status of Genshin Impact (CN official).
func (g *Game) Status(cfg config.GameConfig) model.GameStatus {
	st := model.GameStatus{
		GameID:       GameID,
		GameDir:      cfg.GameDir,
		LauncherPath: cfg.LauncherPath,
	}

	if !ValidateDir(st.GameDir) {
		if det := g.Detect(); det.Found {
			st.GameDir = det.GameDir
			if st.LauncherPath == "" {
				st.LauncherPath = det.LauncherPath
			}
		}
	}

	if ValidateDir(st.GameDir) {
		st.Installed = true
		st.ExePath = filepath.Join(st.GameDir, ExeName)
		if ini, err := ReadConfigINI(st.GameDir); err == nil {
			st.Version = ini.GameVersion
		}
		if st.LauncherPath == "" {
			st.LauncherPath = findNearbyLauncher(st.GameDir)
		}
	}

	if running, _, err := win32.IsProcessRunning(ExeName); err == nil {
		st.Running = running
	} else {
		st.Error = err.Error()
	}

	return st
}

// Launch directly starts YuanShen.exe with the specified launch options.
func (g *Game) Launch(cfg config.GameConfig, opts model.LaunchOptions) (int, error) {
	if !ValidateDir(cfg.GameDir) {
		return 0, fmt.Errorf("invalid Genshin Impact game directory: %q (missing %s)", cfg.GameDir, ExeName)
	}
	exePath := filepath.Join(cfg.GameDir, ExeName)
	args := BuildArgsWithConfig(cfg, opts)
	pid, err := win32.LaunchProcess(exePath, args, cfg.GameDir, opts.RunAsAdmin)
	return int(pid), err
}

// OpenOfficialLauncher launches the official HoYoPlay/miHoYo launcher as a fallback.
func (g *Game) OpenOfficialLauncher(cfg config.GameConfig) error {
	launcherPath := cfg.LauncherPath
	if launcherPath == "" || !model.IsRegularFile(launcherPath) {
		det := g.Detect()
		if det.LauncherPath == "" {
			return fmt.Errorf("official Genshin Impact launcher not found")
		}
		launcherPath = det.LauncherPath
	}
	_, err := win32.LaunchProcess(launcherPath, nil, filepath.Dir(launcherPath), cfg.RunAsAdmin)
	return err
}
