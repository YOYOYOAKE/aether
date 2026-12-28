//go:build windows

package endfield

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
	// GameID is the canonical registry ID for Arknights: Endfield (CN official).
	GameID = "endfield"
	// GameName is the display name for Arknights: Endfield (CN official).
	GameName = "明日方舟：终末地"
	// GameOrder controls default sidebar ordering.
	GameOrder = 2

	// ExeName is the CN official server executable name for Arknights: Endfield.
	ExeName = "Endfield.exe"
	// ConfigFileName is the local game metadata INI file in the game directory (if present).
	ConfigFileName = "config.ini"

	// RenderModeVulkan launches Endfield with Vulkan (-vulkan).
	RenderModeVulkan = "vulkan"
	// RenderModeDX11 launches Endfield with DirectX 11 (-force-d3d11).
	RenderModeDX11 = "dx11"
)

var launcherExeNames = []string{
	"Hypergryph Launcher.exe",
	"Launcher.exe",
	"launcher.exe",
}

// Game implements games.Game for Arknights: Endfield (CN official server only).
type Game struct{}

// New returns a new Arknights: Endfield (CN official) game adapter.
func New() *Game {
	return &Game{}
}

// ID returns the game identifier.
func (g *Game) ID() string {
	return GameID
}

// Meta returns static metadata and capabilities for Arknights: Endfield (CN official).
func (g *Game) Meta() model.GameMeta {
	return model.GameMeta{
		ID:      GameID,
		Name:    GameName,
		ExeName: ExeName,
		Order:   GameOrder,
		Capabilities: model.Capabilities{
			Launch:              true,
			Gacha:               true,
			GachaCredentialMode: "memory_input",
			Updater:             true,
			RenderModes:         []string{RenderModeVulkan, RenderModeDX11},
		},
	}
}

// RegisterLaunchFlags registers Endfield-specific launch flags using standard Go flag conventions.
func (g *Game) RegisterLaunchFlags(fs *flag.FlagSet, extra map[string]any) {
	if fs == nil || extra == nil {
		return
	}
	fs.Var(&renderModeMapFlag{target: extra, key: "renderMode"}, "render-mode", "graphics API for Arknights: Endfield (vulkan or dx11)")
}

type renderModeMapFlag struct {
	target map[string]any
	key    string
	val    string
}

func (f *renderModeMapFlag) String() string {
	return f.val
}

func (f *renderModeMapFlag) Set(s string) error {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case RenderModeVulkan:
		f.val = RenderModeVulkan
	case RenderModeDX11:
		f.val = RenderModeDX11
	default:
		return fmt.Errorf("invalid render mode %q (must be %q or %q)", s, RenderModeVulkan, RenderModeDX11)
	}
	f.target[f.key] = f.val
	return nil
}

// ResolveRenderMode returns the effective render mode ("vulkan" or "dx11"),
// preferring optsExtra["renderMode"] over cfgExtra["renderMode"] and defaulting to "vulkan".
func ResolveRenderMode(cfgExtra, optsExtra map[string]any) string {
	if mode, ok := parseRenderMode(optsExtra); ok {
		return mode
	}
	if mode, ok := parseRenderMode(cfgExtra); ok {
		return mode
	}
	return RenderModeVulkan
}

func parseRenderMode(m map[string]any) (string, bool) {
	if m == nil {
		return "", false
	}
	raw, ok := m["renderMode"].(string)
	if !ok {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case RenderModeVulkan:
		return RenderModeVulkan, true
	case RenderModeDX11:
		return RenderModeDX11, true
	default:
		return "", false
	}
}

func hasUserRendererFlag(args []string) bool {
	for _, a := range args {
		switch strings.ToLower(strings.TrimSpace(a)) {
		case "-vulkan", "-force-vulkan", "-force-d3d11", "-force-d3d12":
			return true
		}
	}
	return false
}

// ValidateDir reports whether dir is a valid Arknights: Endfield CN official server directory.
func ValidateDir(dir string) bool {
	if dir == "" {
		return false
	}
	return model.IsRegularFile(filepath.Join(dir, ExeName))
}

// ReadConfigINI reads and parses config.ini from an Endfield game directory if present.
func ReadConfigINI(gameDir string) (map[string]string, error) {
	sections, err := model.ParseINIFile(filepath.Join(gameDir, ConfigFileName))
	if err != nil {
		return nil, err
	}
	if gen, ok := sections["general"]; ok {
		return gen, nil
	}
	return sections[""], nil
}

// BuildArgs builds the direct launch arguments for Endfield.exe.
func BuildArgs(opts model.LaunchOptions) []string {
	return BuildArgsWithConfig(config.GameConfig{}, opts)
}

// BuildArgsWithConfig builds launch arguments for Endfield.exe using opts,
// falling back to cfg.Extra["renderMode"] when opts.Extra omits "renderMode".
func BuildArgsWithConfig(cfg config.GameConfig, opts model.LaunchOptions) []string {
	var args []string
	var extraArgs []string
	if strings.TrimSpace(opts.ExtraArgs) != "" {
		extraArgs = model.SplitExtraArgs(opts.ExtraArgs)
	}
	if !hasUserRendererFlag(extraArgs) {
		switch ResolveRenderMode(cfg.Extra, opts.Extra) {
		case RenderModeDX11:
			args = append(args, "-force-d3d11")
		default:
			args = append(args, "-vulkan")
		}
	}
	if opts.Borderless {
		args = append(args, "-popupwindow")
	}
	if opts.Width > 0 && opts.Height > 0 {
		args = append(args, "-screen-width", strconv.Itoa(opts.Width), "-screen-height", strconv.Itoa(opts.Height))
	}
	if len(extraArgs) > 0 {
		args = append(args, extraArgs...)
	}
	return args
}

// Detect probes Hypergryph CN registry keys and common install paths for Arknights: Endfield (CN official).
func (g *Game) Detect() model.DetectResult {
	// 1. Direct Hypergryph CN registry keys
	if installPath, ok := win32.ReadRegistryStringAny(
		[]registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE},
		[]string{
			`SOFTWARE\Hypergryph\Endfield`,
			`SOFTWARE\Hypergryph\Launcher`,
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Hypergryph Launcher`,
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Endfield`,
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\明日方舟：终末地`,
		},
		"InstallLocation",
	); ok {
		if res, ok := probeBaseDir(filepath.Clean(installPath), "registry:hypergryph-cn"); ok {
			return res
		}
	}

	if installPath, ok := win32.ReadRegistryStringAny(
		[]registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE},
		[]string{
			`SOFTWARE\Hypergryph\Endfield`,
			`SOFTWARE\Hypergryph\Launcher`,
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Hypergryph Launcher`,
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Endfield`,
			`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\明日方舟：终末地`,
		},
		"InstallPath",
	); ok {
		if res, ok := probeBaseDir(filepath.Clean(installPath), "registry:hypergryph-cn"); ok {
			return res
		}
	}

	// 2. Scan Uninstall subkeys matching Hypergryph / Endfield / 终末地
	const uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	if names, err := win32.ListRegistrySubKeys(registry.LOCAL_MACHINE, uninstallKey); err == nil {
		for _, name := range names {
			lower := strings.ToLower(name)
			if !strings.Contains(lower, "endfield") && !strings.Contains(lower, "hypergryph") && !strings.Contains(name, "终末地") {
				continue
			}
			full := uninstallKey + `\` + name
			for _, valueName := range []string{"InstallLocation", "InstallPath"} {
				if val, err := win32.ReadRegistryString(registry.LOCAL_MACHINE, full, valueName); err == nil && strings.TrimSpace(val) != "" {
					if res, ok := probeBaseDir(filepath.Clean(val), "registry:uninstall-scan"); ok {
						return res
					}
				}
			}
		}
	}

	// 3. Common CN install path probes across drives.
	drives := []string{`C:\`, `D:\`, `E:\`, `F:\`}
	relPaths := []string{
		`Program Files\Hypergryph Launcher\games\Endfield Game`,
		`Hypergryph Launcher\games\Endfield Game`,
		`Program Files\Arknights Endfield`,
		`Arknights Endfield`,
		`Games\Endfield Game`,
		`Games\Arknights Endfield`,
	}
	for _, drive := range drives {
		for _, rel := range relPaths {
			cand := filepath.Join(drive, rel)
			if ValidateDir(cand) {
				return makeDetectResult(cand, findNearbyLauncher(cand), "probe:common-path")
			}
		}
	}

	return model.DetectResult{
		GameID: GameID,
		Found:  false,
	}
}

func probeBaseDir(base, source string) (model.DetectResult, bool) {
	candidates := []string{
		base,
		filepath.Join(base, "Endfield Game"),
		filepath.Join(base, "games", "Endfield Game"),
	}
	launcher := findLauncherInDir(base)
	for _, c := range candidates {
		if ValidateDir(c) {
			return makeDetectResult(c, launcher, source), true
		}
	}
	return model.DetectResult{}, false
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

func findLauncherInDir(dir string) string {
	for _, name := range launcherExeNames {
		cand := filepath.Join(dir, name)
		if model.IsRegularFile(cand) {
			return cand
		}
	}
	return ""
}

func findNearbyLauncher(gameDir string) string {
	dirs := []string{
		filepath.Dir(gameDir),
		filepath.Dir(filepath.Dir(gameDir)),
	}
	for _, d := range dirs {
		if l := findLauncherInDir(d); l != "" {
			return l
		}
	}
	return ""
}

// Status returns the current local status of Arknights: Endfield (CN official).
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
		st.Version = ReadLocalVersion(st.GameDir)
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

// Launch directly starts Endfield.exe with the specified launch options.
func (g *Game) Launch(cfg config.GameConfig, opts model.LaunchOptions) (int, error) {
	if !ValidateDir(cfg.GameDir) {
		return 0, fmt.Errorf("invalid Endfield game directory: %q (missing %s)", cfg.GameDir, ExeName)
	}
	exePath := filepath.Join(cfg.GameDir, ExeName)
	args := BuildArgsWithConfig(cfg, opts)
	pid, err := win32.LaunchProcess(exePath, args, cfg.GameDir, opts.RunAsAdmin)
	return int(pid), err
}

// OpenOfficialLauncher launches the official Hypergryph launcher as a fallback.
func (g *Game) OpenOfficialLauncher(cfg config.GameConfig) error {
	launcherPath := cfg.LauncherPath
	if launcherPath == "" || !model.IsRegularFile(launcherPath) {
		det := g.Detect()
		if det.LauncherPath == "" {
			return fmt.Errorf("official Hypergryph launcher not found")
		}
		launcherPath = det.LauncherPath
	}
	_, err := win32.LaunchProcess(launcherPath, nil, filepath.Dir(launcherPath), cfg.RunAsAdmin)
	return err
}
