package games

import (
	"context"
	"flag"

	"aether/internal/config"
	"aether/internal/model"
)

// Game defines the core contract implemented by every supported game adapter.
type Game interface {
	ID() string
	Meta() model.GameMeta
	Detect() model.DetectResult
	Status(cfg config.GameConfig) model.GameStatus
	Launch(cfg config.GameConfig, opts model.LaunchOptions) (int, error)
	OpenOfficialLauncher(cfg config.GameConfig) error
	RegisterLaunchFlags(fs *flag.FlagSet, extra map[string]any)
}

// GachaProvider is an optional interface implemented by games that support gacha summary reading.
type GachaProvider interface {
	GachaSummary(dataDir string) (model.GachaSummary, error)
}

// UpdaterProvider is an optional interface implemented by games that support version checking.
type UpdaterProvider interface {
	CheckUpdate(ctx context.Context, gameDir string) (model.VersionInfo, error)
}

// FPSUnlocker is an optional interface implemented by games that support FPS unlocking.
type FPSUnlocker interface {
	SupportsFPSUnlock() bool
}
