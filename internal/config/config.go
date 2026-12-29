package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// CurrentSchemaVersion is the current config.json schema version.
	CurrentSchemaVersion = 1

	GameGenshin  = "genshin"
	GameEndfield = "endfield"

	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"

	CloseActionQuit = "quit"
	CloseActionTray = "tray"

	AfterLaunchQuit = "quit"
	AfterLaunchTray = "tray"
	AfterLaunchNone = "none"

	MaterialMica    = "mica"
	MaterialAcrylic = "acrylic"
	MaterialSolid   = "solid"
)

// WindowConfig holds window close, material, and post-launch lifecycle settings.
type WindowConfig struct {
	CloseAction         string `json:"closeAction"`
	AfterLaunch         string `json:"afterLaunch"`
	ReopenAfterGameExit bool   `json:"reopenAfterGameExit"`
	Material            string `json:"material"`
}

// DownloadConfig holds download concurrency and throttling settings.
type DownloadConfig struct {
	MaxConcurrency int `json:"maxConcurrency"`
	SpeedLimitKBps int `json:"speedLimitKBps"`
}

// GameConfig holds per-game launcher and display settings.
type GameConfig struct {
	GameDir      string         `json:"gameDir"`
	LauncherPath string         `json:"launcherPath"`
	RunAsAdmin   bool           `json:"runAsAdmin"`
	Borderless   bool           `json:"borderless"`
	Width        int            `json:"width"`
	Height       int            `json:"height"`
	ExtraArgs    string         `json:"extraArgs"`
	Extra        map[string]any `json:"extra,omitempty"`
}

// Config represents the persisted Aether configuration.
type Config struct {
	SchemaVersion int                   `json:"schemaVersion"`
	LastGame      string                `json:"lastGame"`
	Theme         string                `json:"theme"`
	Window        WindowConfig          `json:"window"`
	Download      DownloadConfig        `json:"download"`
	Games         map[string]GameConfig `json:"games"`
}

// Default returns a Config populated with safe default values.
func Default() Config {
	return Config{
		SchemaVersion: CurrentSchemaVersion,
		LastGame:      GameGenshin,
		Theme:         ThemeDark,
		Window: WindowConfig{
			CloseAction:         CloseActionQuit,
			AfterLaunch:         AfterLaunchTray,
			ReopenAfterGameExit: true,
			Material:            MaterialMica,
		},
		Download: DownloadConfig{
			MaxConcurrency: 4,
			SpeedLimitKBps: 0,
		},
		Games: map[string]GameConfig{
			GameGenshin:  defaultGenshinConfig(),
			GameEndfield: defaultEndfieldConfig(),
		},
	}
}

func defaultGenshinConfig() GameConfig {
	return GameConfig{
		Extra: map[string]any{
			"fpsUnlock": map[string]any{
				"enabled":          false,
				"targetFPS":        120,
				"acknowledgedRisk": false,
			},
		},
	}
}

func defaultEndfieldConfig() GameConfig {
	return GameConfig{
		Extra: map[string]any{
			"renderMode": "vulkan",
		},
	}
}

// Game returns the GameConfig for id, or a zero GameConfig if not present.
func (c *Config) Game(id string) GameConfig {
	if c == nil || c.Games == nil {
		return GameConfig{}
	}
	return c.Games[id]
}

// Normalize fills in missing or invalid fields with sensible defaults.
func (c *Config) Normalize() {
	if c.SchemaVersion <= 0 {
		c.SchemaVersion = CurrentSchemaVersion
	}
	c.LastGame = strings.TrimSpace(c.LastGame)
	if c.LastGame == "" {
		c.LastGame = GameGenshin
	}
	switch c.Theme {
	case ThemeSystem, ThemeLight, ThemeDark:
	default:
		c.Theme = ThemeDark
	}
	switch c.Window.CloseAction {
	case CloseActionQuit, CloseActionTray:
	default:
		c.Window.CloseAction = CloseActionQuit
	}
	switch c.Window.AfterLaunch {
	case AfterLaunchQuit, AfterLaunchTray, AfterLaunchNone:
	default:
		c.Window.AfterLaunch = AfterLaunchTray
	}
	// Mutual exclusion: exiting the process after launch cannot reopen the window on game exit.
	if c.Window.AfterLaunch == AfterLaunchQuit {
		c.Window.ReopenAfterGameExit = false
	}
	switch c.Window.Material {
	case MaterialMica, MaterialAcrylic, MaterialSolid:
	default:
		c.Window.Material = MaterialMica
	}
	if c.Download.MaxConcurrency <= 0 {
		c.Download.MaxConcurrency = 4
	}
	if c.Download.SpeedLimitKBps < 0 {
		c.Download.SpeedLimitKBps = 0
	}

	if c.Games == nil {
		c.Games = make(map[string]GameConfig)
	}
	if _, ok := c.Games[GameGenshin]; !ok {
		c.Games[GameGenshin] = defaultGenshinConfig()
	}
	if _, ok := c.Games[GameEndfield]; !ok {
		c.Games[GameEndfield] = defaultEndfieldConfig()
	}

	for id, gc := range c.Games {
		if gc.Width < 0 {
			gc.Width = 0
		}
		if gc.Height < 0 {
			gc.Height = 0
		}
		if id == GameGenshin {
			if gc.Extra == nil {
				gc.Extra = make(map[string]any)
			}
			fpsRaw, ok := gc.Extra["fpsUnlock"].(map[string]any)
			if !ok || fpsRaw == nil {
				gc.Extra["fpsUnlock"] = map[string]any{
					"enabled":          false,
					"targetFPS":        120,
					"acknowledgedRisk": false,
				}
			} else {
				if _, exists := fpsRaw["enabled"]; !exists {
					fpsRaw["enabled"] = false
				}
				if _, exists := fpsRaw["acknowledgedRisk"]; !exists {
					fpsRaw["acknowledgedRisk"] = false
				}
				switch v := fpsRaw["targetFPS"].(type) {
				case int:
					if v <= 0 {
						fpsRaw["targetFPS"] = 120
					}
				case float64:
					if v <= 0 {
						fpsRaw["targetFPS"] = 120
					}
				default:
					fpsRaw["targetFPS"] = 120
				}
			}
		} else if id == GameEndfield {
			if gc.Extra == nil {
				gc.Extra = make(map[string]any)
			}
			mode, _ := gc.Extra["renderMode"].(string)
			switch strings.ToLower(strings.TrimSpace(mode)) {
			case "dx11":
				gc.Extra["renderMode"] = "dx11"
			default:
				gc.Extra["renderMode"] = "vulkan"
			}
		}
		c.Games[id] = gc
	}
}

func cloneConfig(cfg Config) Config {
	out := cfg
	if cfg.Games != nil {
		out.Games = make(map[string]GameConfig, len(cfg.Games))
		for k, v := range cfg.Games {
			gc := v
			if v.Extra != nil {
				gc.Extra = cloneAnyMap(v.Extra)
			}
			out.Games[k] = gc
		}
	}
	return out
}

func cloneAnyMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		if m, ok := v.(map[string]any); ok {
			dst[k] = cloneAnyMap(m)
		} else {
			dst[k] = v
		}
	}
	return dst
}

// DataDir resolves the portable data directory.
// In production it returns <exeDir>/data.
// When running from a temporary development build (.mygo or go-build), it returns <cwd>/data.
func DataDir() string {
	exe, err := os.Executable()
	if err != nil {
		if cwd, cerr := os.Getwd(); cerr == nil {
			return filepath.Join(cwd, "data")
		}
		return "data"
	}
	exeDir := filepath.Dir(exe)
	if isDevTempDir(exeDir) {
		if cwd, cerr := os.Getwd(); cerr == nil {
			return filepath.Join(cwd, "data")
		}
	}
	return filepath.Join(exeDir, "data")
}

func isDevTempDir(dir string) bool {
	lower := strings.ToLower(filepath.ToSlash(dir))
	return strings.Contains(lower, "/.mygo/") ||
		strings.HasSuffix(lower, "/.mygo") ||
		strings.Contains(lower, "/go-build") ||
		strings.Contains(lower, "\\go-build")
}

// Store manages thread-safe atomic reads and writes of config.json.
type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

// NewStore creates a new Store backed by the given file path.
// If path is empty, it defaults to <DataDir()>/config.json.
func NewStore(path string) *Store {
	if path == "" {
		path = filepath.Join(DataDir(), "config.json")
	}
	return &Store{
		path: path,
		cfg:  Default(),
	}
}

// Path returns the backing file path of the store.
func (s *Store) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path
}

// Get returns a copy of the currently cached configuration.
func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneConfig(s.cfg)
}

// Load reads and normalizes the configuration from disk.
// If the file does not exist, Default() is returned without error.
func (s *Store) Load() (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.cfg = Default()
			return cloneConfig(s.cfg), nil
		}
		return cloneConfig(s.cfg), fmt.Errorf("read config %s: %w", s.path, err)
	}

	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cloneConfig(s.cfg), fmt.Errorf("parse config %s: %w", s.path, err)
	}
	cfg.Normalize()
	s.cfg = cfg
	return cloneConfig(cfg), nil
}

// Save atomically persists cfg to disk (write .tmp -> sync -> close -> rename).
func (s *Store) Save(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(cfg)
}

// Update applies fn to the cached configuration and atomically saves it.
func (s *Store) Update(fn func(*Config)) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := cloneConfig(s.cfg)
	fn(&next)
	if err := s.saveLocked(next); err != nil {
		return cloneConfig(s.cfg), err
	}
	return cloneConfig(s.cfg), nil
}

func (s *Store) saveLocked(cfg Config) error {
	cfg = cloneConfig(cfg)
	cfg.Normalize()

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmpPath := s.path + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open temp config %s: %w", tmpPath, err)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temp config %s: %w", tmpPath, err)
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sync temp config %s: %w", tmpPath, err)
	}

	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp config %s: %w", tmpPath, err)
	}

	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename temp config %s -> %s: %w", tmpPath, s.path, err)
	}

	s.cfg = cfg
	return nil
}
