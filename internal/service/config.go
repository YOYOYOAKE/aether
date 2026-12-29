package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/model"
	"aether/internal/win32"
)

// ConfigService exposes configuration, game metadata, and native file/directory pickers.
type ConfigService struct {
	store             *config.Store
	registry          *games.Registry
	dataDir           string
	onThemeChanged    func(theme string)
	onMaterialChanged func(material string)
}

// SetOnMaterialChanged registers a callback invoked when window.material changes during SaveConfig.
// It is a package-level helper so it is not exposed as an IPC method by mygo.BindAs.
func SetOnMaterialChanged(s *ConfigService, fn func(material string)) {
	if s != nil {
		s.onMaterialChanged = fn
	}
}

// NewConfigService creates a ConfigService backed by store and registry.
func NewConfigService(store *config.Store, registry *games.Registry, dataDir string, onThemeChanged func(theme string)) *ConfigService {
	if dataDir == "" {
		dataDir = config.DataDir()
	}
	return &ConfigService{
		store:          store,
		registry:       registry,
		dataDir:        dataDir,
		onThemeChanged: onThemeChanged,
	}
}

// GetConfig returns the current configuration.
func (s *ConfigService) GetConfig() config.Config {
	return s.store.Get()
}

// SaveConfig normalizes and atomically persists cfg, updating the window theme/frame if changed.
func (s *ConfigService) SaveConfig(cfg config.Config) (config.Config, error) {
	prev := s.store.Get()
	cfg.Normalize()
	if err := s.store.Save(cfg); err != nil {
		return prev, err
	}
	saved := s.store.Get()
	if saved.Theme != prev.Theme && s.onThemeChanged != nil {
		s.onThemeChanged(saved.Theme)
	}
	if saved.Window.Material != prev.Window.Material && s.onMaterialChanged != nil {
		s.onMaterialChanged(saved.Window.Material)
	}
	return saved, nil
}

// ListGames returns metadata for all registered games sorted by display order.
func (s *ConfigService) ListGames() []model.GameMeta {
	if s.registry == nil {
		return nil
	}
	return s.registry.Metas()
}

// GetDataDir returns the portable data directory path.
func (s *ConfigService) GetDataDir() string {
	return s.dataDir
}

// OpenDataDir opens the portable data directory in Windows Explorer.
func (s *ConfigService) OpenDataDir() error {
	return win32.OpenInExplorer(s.dataDir)
}

// PickDirectory opens a native directory selection dialog.
func (s *ConfigService) PickDirectory(ctx context.Context, title string) (string, error) {
	_ = ctx
	if title == "" {
		title = "选择目录"
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     title,
		Directory: true,
	})
	if err != nil {
		return "", fmt.Errorf("open directory dialog: %w", err)
	}
	if len(paths) == 0 {
		return "", nil
	}
	return filepath.Clean(paths[0]), nil
}

// PickFile opens a native file selection dialog optionally filtered by extension (e.g. "exe" or ".json").
func (s *ConfigService) PickFile(ctx context.Context, title string, filterExt string) (string, error) {
	_ = ctx
	if title == "" {
		title = "选择文件"
	}
	opts := mygo.OpenDialogOptions{
		Title: title,
	}
	ext := strings.TrimPrefix(strings.TrimSpace(filterExt), ".")
	if ext != "" && ext != "*" {
		opts.Filters = []mygo.FileFilter{
			{
				Name:       strings.ToUpper(ext) + " 文件",
				Extensions: []string{ext},
			},
			{
				Name:       "所有文件",
				Extensions: []string{"*"},
			},
		}
	}
	paths, err := mygo.Dialog.Open(opts)
	if err != nil {
		return "", fmt.Errorf("open file dialog: %w", err)
	}
	if len(paths) == 0 {
		return "", nil
	}
	return filepath.Clean(paths[0]), nil
}
