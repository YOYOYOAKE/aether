package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/games/genshin"
	"aether/internal/model"
	"aether/internal/win32"
)

// Lifecycle abstracts application window/tray/quit operations used after launching a game.
type Lifecycle interface {
	QuitApp()
	MinimizeToTray()
	ShowMainWindow()
	AppContext() context.Context
}

// LauncherService provides game detection, status queries, and launch actions.
type LauncherService struct {
	store          *config.Store
	registry       *games.Registry
	lifecycle      Lifecycle
	waitForExit    func(ctx context.Context, pid int, exeName string, pollInterval time.Duration) error
	selfExePath    func() (string, error)
	launchElevated func(exePath string, args []string, workDir string, runAsAdmin bool) (uint32, error)
	actionDelay    time.Duration
	pollInterval   time.Duration
}

// NewLauncherService creates a LauncherService backed by store, registry, and optional lifecycle hooks.
func NewLauncherService(store *config.Store, registry *games.Registry, lifecycle Lifecycle) *LauncherService {
	return &LauncherService{
		store:          store,
		registry:       registry,
		lifecycle:      lifecycle,
		waitForExit:    win32.WaitForProcessExitOrExe,
		selfExePath:    os.Executable,
		launchElevated: win32.LaunchProcess,
		actionDelay:    150 * time.Millisecond,
		pollInterval:   2 * time.Second,
	}
}

func (s *LauncherService) lookupGame(gameID string) (games.Game, error) {
	if s.registry == nil {
		return nil, fmt.Errorf("game registry is not initialized")
	}
	g, ok := s.registry.Get(gameID)
	if !ok {
		return nil, fmt.Errorf("unknown game %q", gameID)
	}
	return g, nil
}

// GetStatus returns the installation and running status for gameID.
func (s *LauncherService) GetStatus(gameID string) (model.GameStatus, error) {
	g, err := s.lookupGame(gameID)
	if err != nil {
		return model.GameStatus{GameID: gameID, Error: err.Error()}, err
	}
	cfg := s.store.Get()
	return g.Status(cfg.Game(gameID)), nil
}

// DetectGame attempts to automatically locate the CN official installation for gameID.
// It does not overwrite an existing user-configured path.
func (s *LauncherService) DetectGame(gameID string) (model.DetectResult, error) {
	g, err := s.lookupGame(gameID)
	if err != nil {
		return model.DetectResult{GameID: gameID}, err
	}
	return g.Detect(), nil
}

// LaunchGame launches the configured game executable and applies post-launch window lifecycle rules.
func (s *LauncherService) LaunchGame(opts model.LaunchOptions) (string, error) {
	g, err := s.lookupGame(opts.GameID)
	if err != nil {
		return "", err
	}
	cfg := s.store.Get()
	gameCfg := cfg.Game(opts.GameID)

	if gameCfg.GameDir == "" {
		if det := g.Detect(); det.Found {
			gameCfg.GameDir = det.GameDir
			if gameCfg.LauncherPath == "" {
				gameCfg.LauncherPath = det.LauncherPath
			}
			_, _ = s.store.Update(func(c *config.Config) {
				if c.Games == nil {
					c.Games = make(map[string]config.GameConfig)
				}
				c.Games[opts.GameID] = gameCfg
			})
		}
	}

	st := g.Status(gameCfg)
	if !st.Installed {
		if st.Error != "" {
			return "", fmt.Errorf("%s 未安装或路径无效: %s", g.Meta().Name, st.Error)
		}
		return "", fmt.Errorf("%s 未安装或路径无效", g.Meta().Name)
	}
	if st.Running {
		return "", fmt.Errorf("%s 已在运行中", g.Meta().Name)
	}

	var pid int
	if opts.GameID == genshin.GameID {
		fpsCfg := resolveGenshinFPSUnlock(gameCfg.Extra, opts.Extra)
		if fpsCfg.Enabled {
			if !fpsCfg.AcknowledgedRisk {
				return "", errors.New("请先在界面确认帧率解锁的风险与管理员权限提示")
			}
			selfExeFn := s.selfExePath
			if selfExeFn == nil {
				selfExeFn = os.Executable
			}
			selfExe, err := selfExeFn()
			if err != nil {
				return "", fmt.Errorf("locate Aether executable: %w", err)
			}
			launchFn := s.launchElevated
			if launchFn == nil {
				launchFn = win32.LaunchProcess
			}
			cliArgs := buildGenshinFPSCLIArgs(gameCfg, opts, fpsCfg.TargetFPS)
			u32pid, err := launchFn(selfExe, cliArgs, "", true)
			if err != nil {
				return "", err
			}
			pid = int(u32pid)
			s.applyPostLaunchLifecycle(cfg.Window, pid, g.Meta().ExeName)
			if pid > 0 {
				return fmt.Sprintf("已启动 %s（解锁帧率 %d FPS，PID: %d）", g.Meta().Name, fpsCfg.TargetFPS, pid), nil
			}
			return fmt.Sprintf("已启动 %s（解锁帧率 %d FPS）", g.Meta().Name, fpsCfg.TargetFPS), nil
		}
	}

	if opts.GameID == endfield.GameID {
		selfExeFn := s.selfExePath
		if selfExeFn == nil {
			selfExeFn = os.Executable
		}
		selfExe, err := selfExeFn()
		if err != nil {
			return "", fmt.Errorf("locate Aether executable: %w", err)
		}
		launchFn := s.launchElevated
		if launchFn == nil {
			launchFn = win32.LaunchProcess
		}
		cliArgs := buildEndfieldCLIArgs(gameCfg, opts)
		u32pid, err := launchFn(selfExe, cliArgs, "", true)
		if err != nil {
			return "", err
		}
		pid = int(u32pid)
		s.applyPostLaunchLifecycle(cfg.Window, pid, g.Meta().ExeName)
		if pid > 0 {
			return fmt.Sprintf("已启动 %s (PID: %d)", g.Meta().Name, pid), nil
		}
		return fmt.Sprintf("已启动 %s", g.Meta().Name), nil
	}

	pid, err = g.Launch(gameCfg, opts)
	if err != nil {
		return "", err
	}

	s.applyPostLaunchLifecycle(cfg.Window, pid, g.Meta().ExeName)

	if pid > 0 {
		return fmt.Sprintf("已启动 %s (PID: %d)", g.Meta().Name, pid), nil
	}
	return fmt.Sprintf("已启动 %s", g.Meta().Name), nil
}

func resolveGenshinFPSUnlock(gameExtra, optsExtra map[string]any) genshin.FPSUnlockOptions {
	base := genshin.ParseFPSUnlockConfig(gameExtra)
	if optsExtra == nil {
		return base
	}
	raw, ok := optsExtra["fpsUnlock"].(map[string]any)
	if !ok || raw == nil {
		return base
	}
	if v, exists := raw["enabled"]; exists {
		if b, ok := v.(bool); ok {
			base.Enabled = b
		}
	}
	if v, exists := raw["acknowledgedRisk"]; exists {
		if b, ok := v.(bool); ok {
			base.AcknowledgedRisk = b
		}
	}
	if v, exists := raw["targetFPS"]; exists {
		switch n := v.(type) {
		case int:
			base.TargetFPS = genshin.ClampTargetFPS(n)
		case int64:
			base.TargetFPS = genshin.ClampTargetFPS(int(n))
		case float64:
			base.TargetFPS = genshin.ClampTargetFPS(int(n))
		case json.Number:
			if parsed, err := n.Int64(); err == nil {
				base.TargetFPS = genshin.ClampTargetFPS(int(parsed))
			}
		}
	}
	return base
}

func buildGenshinFPSCLIArgs(gameCfg config.GameConfig, opts model.LaunchOptions, targetFPS int) []string {
	clampedFPS := genshin.ClampTargetFPS(targetFPS)
	args := []string{
		genshin.GameID,
		"--dir", gameCfg.GameDir,
		"--fps-unlock",
		"--unlocked-fps", strconv.Itoa(clampedFPS),
		fmt.Sprintf("--borderless=%t", opts.Borderless),
	}
	if opts.Width > 0 && opts.Height > 0 {
		args = append(args, "--width", strconv.Itoa(opts.Width), "--height", strconv.Itoa(opts.Height))
	}
	if extraArgs := strings.TrimSpace(opts.ExtraArgs); extraArgs != "" {
		args = append(args, "--extra-args", extraArgs)
	}
	return args
}

func buildEndfieldCLIArgs(gameCfg config.GameConfig, opts model.LaunchOptions) []string {
	mode := endfield.ResolveRenderMode(gameCfg.Extra, opts.Extra)
	args := []string{
		endfield.GameID,
		"--dir", gameCfg.GameDir,
		fmt.Sprintf("--borderless=%t", opts.Borderless),
		"--render-mode", mode,
	}
	if opts.Width > 0 && opts.Height > 0 {
		args = append(args, "--width", strconv.Itoa(opts.Width), "--height", strconv.Itoa(opts.Height))
	}
	if extraArgs := strings.TrimSpace(opts.ExtraArgs); extraArgs != "" {
		args = append(args, "--extra-args", extraArgs)
	}
	return args
}

func (s *LauncherService) applyPostLaunchLifecycle(winCfg config.WindowConfig, pid int, exeName string) {
	if s.lifecycle == nil {
		return
	}

	appCtx := s.lifecycle.AppContext()
	if appCtx == nil {
		appCtx = context.Background()
	}

	delay := s.actionDelay
	if delay < 0 {
		delay = 0
	}

	trayDone := make(chan struct{})

	switch winCfg.AfterLaunch {
	case config.AfterLaunchQuit:
		close(trayDone)
		go func() {
			if delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-appCtx.Done():
					return
				}
			}
			if appCtx.Err() == nil {
				s.lifecycle.QuitApp()
			}
		}()
		return

	case config.AfterLaunchTray:
		go func() {
			defer close(trayDone)
			if delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-appCtx.Done():
					return
				}
			}
			if appCtx.Err() == nil {
				s.lifecycle.MinimizeToTray()
			}
		}()

	default: // AfterLaunchNone
		close(trayDone)
	}

	if winCfg.ReopenAfterGameExit {
		waitFn := s.waitForExit
		if waitFn == nil {
			waitFn = win32.WaitForProcessExitOrExe
		}
		pollInterval := s.pollInterval
		go func() {
			_ = waitFn(appCtx, pid, exeName, pollInterval)
			<-trayDone
			if appCtx.Err() == nil {
				s.lifecycle.ShowMainWindow()
			}
		}()
	}
}

// OpenOfficialLauncher opens the official launcher executable for gameID.
func (s *LauncherService) OpenOfficialLauncher(gameID string) error {
	g, err := s.lookupGame(gameID)
	if err != nil {
		return err
	}
	cfg := s.store.Get()
	return g.OpenOfficialLauncher(cfg.Game(gameID))
}
