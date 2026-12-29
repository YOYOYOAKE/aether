package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	"aether/internal/config"
	"aether/internal/downloader"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/games/genshin"
	"aether/internal/model"
)

const defaultUpdaterFallbackHint = "请点击「打开官方启动器」更新"

// UpdaterService exposes game version checking, downloading, verification, and cancellation.
type UpdaterService struct {
	store    *config.Store
	registry *games.Registry
	dataDir  string

	mu     sync.Mutex
	active map[string]context.CancelFunc
}

// NewUpdaterService creates an UpdaterService backed by store, registry, and dataDir.
func NewUpdaterService(store *config.Store, registry *games.Registry, dataDir string) *UpdaterService {
	if dataDir == "" {
		dataDir = config.DataDir()
	}
	return &UpdaterService{
		store:    store,
		registry: registry,
		dataDir:  dataDir,
		active:   make(map[string]context.CancelFunc),
	}
}

func (s *UpdaterService) resolveGameDir(gameID string) string {
	var gameDir string
	if s.store != nil {
		cfg := s.store.Get()
		gameDir = strings.TrimSpace(cfg.Game(gameID).GameDir)
	}
	if gameDir == "" && s.registry != nil {
		if g, ok := s.registry.Get(gameID); ok {
			if det := g.Detect(); det.Found {
				gameDir = strings.TrimSpace(det.GameDir)
			}
		}
	}
	return gameDir
}

func (s *UpdaterService) buildDownloadOptions() downloader.Options {
	if s.store == nil {
		return downloader.Options{}
	}
	dl := s.store.Get().Download
	return downloader.Options{
		MaxConcurrency: dl.MaxConcurrency,
		SpeedLimitKBps: dl.SpeedLimitKBps,
	}
}

func (s *UpdaterService) beginTask(parent context.Context, gameID string) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = make(map[string]context.CancelFunc)
	}
	if _, exists := s.active[gameID]; exists {
		return nil, nil, errors.New("该游戏已有更新或校验任务正在进行中")
	}
	if parent == nil {
		parent = context.Background()
	}
	taskCtx, cancel := context.WithCancel(parent)
	s.active[gameID] = cancel
	cleanup := func() {
		cancel()
		s.mu.Lock()
		delete(s.active, gameID)
		s.mu.Unlock()
	}
	return taskCtx, cleanup, nil
}

// HasActiveTask reports whether any game update or verification task is currently running.
func (s *UpdaterService) HasActiveTask() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.active) > 0
}

// CancelAll cancels all active update or verification tasks.
func (s *UpdaterService) CancelAll() {
	s.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.active))
	for _, fn := range s.active {
		cancels = append(cancels, fn)
	}
	s.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

// CheckUpdate checks the latest official version for gameID.
func (s *UpdaterService) CheckUpdate(ctx context.Context, gameID string) (model.VersionInfo, error) {
	if s.registry != nil {
		if g, ok := s.registry.Get(gameID); ok {
			if provider, ok := g.(games.UpdaterProvider); ok {
				gameDir := s.resolveGameDir(gameID)
				return provider.CheckUpdate(ctx, gameDir)
			}
		}
	}
	return model.VersionInfo{
		Game:         gameID,
		Status:       "error",
		Error:        fmt.Sprintf("未知游戏 %q 或暂不支持更新检测", gameID),
		FallbackHint: defaultUpdaterFallbackHint,
	}, nil
}

// UpdateGame downloads and applies available updates for gameID.
func (s *UpdaterService) UpdateGame(ctx context.Context, gameID string, ch *mygo.Channel[model.TaskProgress]) error {
	var progress func(model.TaskProgress)
	if ch != nil {
		progress = func(p model.TaskProgress) {
			_ = ch.Send(p)
		}
	}
	cacheDir := filepath.Join(s.dataDir, "cache")

	switch gameID {
	case genshin.GameID:
		g := s.lookupGenshin()
		gameDir := s.resolveGameDir(gameID)
		if gameDir == "" {
			return errors.New("未找到原神安装目录，请先在设置页配置或自动检测")
		}
		taskCtx, cleanup, err := s.beginTask(ctx, gameID)
		if err != nil {
			return err
		}
		defer cleanup()
		return g.UpdateGame(taskCtx, gameDir, cacheDir, s.buildDownloadOptions(), progress)

	case endfield.GameID:
		g := s.lookupEndfield()
		gameDir := s.resolveGameDir(gameID)
		if gameDir == "" {
			return errors.New("未找到终末地安装目录，请先在设置页配置或自动检测")
		}
		taskCtx, cleanup, err := s.beginTask(ctx, gameID)
		if err != nil {
			return err
		}
		defer cleanup()
		return g.UpdateGame(taskCtx, gameDir, cacheDir, s.buildDownloadOptions(), progress)

	default:
		return fmt.Errorf("未知游戏 %q 或暂不支持更新", gameID)
	}
}

// VerifyAndRepair verifies game files and repairs missing or corrupted files for gameID.
func (s *UpdaterService) VerifyAndRepair(ctx context.Context, gameID string, ch *mygo.Channel[model.TaskProgress]) error {
	return s.verifyWithRepairFlag(ctx, gameID, ch, true)
}

// VerifyIntegrity performs a strictly read-only integrity check of game files for gameID
// without downloading or modifying any files.
func (s *UpdaterService) VerifyIntegrity(ctx context.Context, gameID string, ch *mygo.Channel[model.TaskProgress]) error {
	return s.verifyWithRepairFlag(ctx, gameID, ch, false)
}

func (s *UpdaterService) verifyWithRepairFlag(ctx context.Context, gameID string, ch *mygo.Channel[model.TaskProgress], repair bool) error {
	var progress func(model.TaskProgress)
	if ch != nil {
		progress = func(p model.TaskProgress) {
			_ = ch.Send(p)
		}
	}
	cacheDir := filepath.Join(s.dataDir, "cache")

	switch gameID {
	case genshin.GameID:
		g := s.lookupGenshin()
		gameDir := s.resolveGameDir(gameID)
		if gameDir == "" {
			return errors.New("未找到原神安装目录，请先在设置页配置或自动检测")
		}
		taskCtx, cleanup, err := s.beginTask(ctx, gameID)
		if err != nil {
			return err
		}
		defer cleanup()
		return g.VerifyAndRepair(taskCtx, gameDir, cacheDir, s.buildDownloadOptions(), repair, progress)

	case endfield.GameID:
		g := s.lookupEndfield()
		gameDir := s.resolveGameDir(gameID)
		if gameDir == "" {
			return errors.New("未找到终末地安装目录，请先在设置页配置或自动检测")
		}
		taskCtx, cleanup, err := s.beginTask(ctx, gameID)
		if err != nil {
			return err
		}
		defer cleanup()
		return g.VerifyAndRepair(taskCtx, gameDir, cacheDir, s.buildDownloadOptions(), repair, progress)

	default:
		if repair {
			return fmt.Errorf("未知游戏 %q 或暂不支持校验修复", gameID)
		}
		return fmt.Errorf("未知游戏 %q 或暂不支持完整性检查", gameID)
	}
}

func (s *UpdaterService) lookupGenshin() *genshin.Game {
	if s.registry != nil {
		if g, ok := s.registry.Get(genshin.GameID); ok {
			if gg, ok := g.(*genshin.Game); ok {
				return gg
			}
		}
	}
	return genshin.New()
}

func (s *UpdaterService) lookupEndfield() *endfield.Game {
	if s.registry != nil {
		if g, ok := s.registry.Get(endfield.GameID); ok {
			if ef, ok := g.(*endfield.Game); ok {
				return ef
			}
		}
	}
	return endfield.New()
}

// CancelTask cancels an active update or verification task for gameID.
func (s *UpdaterService) CancelTask(gameID string) bool {
	s.mu.Lock()
	cancel, ok := s.active[gameID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}
