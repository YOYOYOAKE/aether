package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/model"
)

type fpsUnlockLauncher interface {
	LaunchWithFPSUnlock(ctx context.Context, dataDir string, cfg config.GameConfig, opts model.LaunchOptions, targetFPS int) error
}

type signedParentLauncher interface {
	LaunchWithSignedParent(ctx context.Context, cfg config.GameConfig, opts model.LaunchOptions) error
}

const (
	ExitOK      = 0
	ExitRuntime = 1
	ExitUsage   = 2
)

// Run executes headless direct-launch commands (`Aether.exe <game-id> [flags]`).
// Exit codes: 0 = success, 1 = runtime error, 2 = usage/flag/unknown-game error.
func Run(args []string, store *config.Store, reg *games.Registry) int {
	return runWithWriters(args, store, reg, os.Stdout, os.Stderr)
}

func runWithWriters(args []string, store *config.Store, reg *games.Registry, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr, reg)
		return ExitUsage
	}

	first := args[0]
	if first == "-h" || first == "--help" || first == "help" {
		printUsage(stdout, reg)
		return ExitOK
	}

	if reg == nil {
		fmt.Fprintln(stderr, "error: game registry is nil")
		return ExitRuntime
	}

	gameID := first
	rest := args[1:]
	if len(rest) > 0 && rest[0] == "launch" {
		rest = rest[1:]
	}

	g, ok := reg.Get(gameID)
	if !ok {
		fmt.Fprintf(stderr, "error: unknown game %q\n", gameID)
		printUsage(stderr, reg)
		return ExitUsage
	}

	var base config.GameConfig
	if store != nil {
		cfg := store.Get()
		base = cfg.Game(gameID)
	}

	mergedCfg, opts, err := parseLaunchArgs(gameID, rest, base, g, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitUsage
	}

	if mergedCfg.GameDir == "" {
		det := g.Detect()
		if det.Found {
			mergedCfg.GameDir = det.GameDir
			if mergedCfg.LauncherPath == "" {
				mergedCfg.LauncherPath = det.LauncherPath
			}
		}
	}
	if mergedCfg.GameDir == "" {
		fmt.Fprintf(stderr, "error: game directory for %q is not configured or detected (pass --dir <path>)\n", gameID)
		return ExitRuntime
	}

	if u, ok := g.(fpsUnlockLauncher); ok {
		if enabled, targetFPS := parseFPSUnlockExtra(opts.Extra); enabled {
			dataDir := config.DataDir()
			if store != nil && store.Path() != "" {
				dataDir = filepath.Dir(store.Path())
			}
			if err := u.LaunchWithFPSUnlock(context.Background(), dataDir, mergedCfg, opts, targetFPS); err != nil {
				fmt.Fprintf(stderr, "error: failed to launch %q with fps-unlock: %v\n", gameID, err)
				return ExitRuntime
			}
			fmt.Fprintf(stdout, "launched %s with fps-unlock (targetFPS=%d)\n", gameID, targetFPS)
			return ExitOK
		}
	}

	if sp, ok := g.(signedParentLauncher); ok {
		if err := sp.LaunchWithSignedParent(context.Background(), mergedCfg, opts); err != nil {
			fmt.Fprintf(stderr, "error: failed to launch %q with signed parent: %v\n", gameID, err)
			return ExitRuntime
		}
		fmt.Fprintf(stdout, "launched %s with signed parent\n", gameID)
		return ExitOK
	}

	pid, err := g.Launch(mergedCfg, opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: failed to launch %q: %v\n", gameID, err)
		return ExitRuntime
	}

	fmt.Fprintf(stdout, "launched %s (pid=%d)\n", gameID, pid)
	return ExitOK
}

// ParseLaunchArgs parses standard Go flags for a game launch and overlays only explicitly
// provided flags on top of base config.
func ParseLaunchArgs(gameID string, args []string, base config.GameConfig, g games.Game) (config.GameConfig, model.LaunchOptions, error) {
	return parseLaunchArgs(gameID, args, base, g, io.Discard)
}

func parseLaunchArgs(gameID string, args []string, base config.GameConfig, g games.Game, output io.Writer) (config.GameConfig, model.LaunchOptions, error) {
	fs := flag.NewFlagSet(gameID, flag.ContinueOnError)
	if output != nil {
		fs.SetOutput(output)
	}

	var (
		dirVal        string
		borderlessVal bool
		widthVal      int
		heightVal     int
		adminVal      bool
		extraArgsVal  string
	)

	fs.StringVar(&dirVal, "dir", base.GameDir, "game installation directory")
	fs.BoolVar(&borderlessVal, "borderless", base.Borderless, "launch in borderless window mode")
	fs.IntVar(&widthVal, "width", base.Width, "window width in pixels")
	fs.IntVar(&heightVal, "height", base.Height, "window height in pixels")
	fs.BoolVar(&adminVal, "admin", base.RunAsAdmin, "launch game as administrator")
	fs.StringVar(&extraArgsVal, "extra-args", base.ExtraArgs, "additional command-line arguments passed to the game")

	extraOverrides := make(map[string]any)
	if g != nil {
		g.RegisterLaunchFlags(fs, extraOverrides)
	}

	if err := fs.Parse(args); err != nil {
		return config.GameConfig{}, model.LaunchOptions{}, err
	}
	if fs.NArg() > 0 {
		return config.GameConfig{}, model.LaunchOptions{}, fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}

	mergedCfg := base
	mergedCfg.Extra = cloneMap(base.Extra)

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "dir":
			mergedCfg.GameDir = dirVal
		case "borderless":
			mergedCfg.Borderless = borderlessVal
		case "width":
			mergedCfg.Width = widthVal
		case "height":
			mergedCfg.Height = heightVal
		case "admin":
			mergedCfg.RunAsAdmin = adminVal
		case "extra-args":
			mergedCfg.ExtraArgs = extraArgsVal
		}
	})

	if len(extraOverrides) > 0 {
		if mergedCfg.Extra == nil {
			mergedCfg.Extra = make(map[string]any, len(extraOverrides))
		}
		deepMergeMap(mergedCfg.Extra, extraOverrides)
	}

	opts := model.LaunchOptions{
		GameID:     gameID,
		RunAsAdmin: mergedCfg.RunAsAdmin,
		Borderless: mergedCfg.Borderless,
		Width:      mergedCfg.Width,
		Height:     mergedCfg.Height,
		ExtraArgs:  mergedCfg.ExtraArgs,
		Extra:      cloneMap(mergedCfg.Extra),
	}

	return mergedCfg, opts, nil
}

func printUsage(w io.Writer, reg *games.Registry) {
	fmt.Fprintln(w, "Usage: Aether.exe <game-id> [--dir <path>] [--borderless] [--width <N>] [--height <N>] [--admin] [--extra-args \"...\"] [<game-flags>]")
	if reg == nil {
		return
	}
	metas := reg.Metas()
	if len(metas) == 0 {
		return
	}
	ids := make([]string, len(metas))
	for i, m := range metas {
		ids[i] = m.ID
	}
	fmt.Fprintf(w, "Available games: %s\n", strings.Join(ids, ", "))
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		if sub, ok := v.(map[string]any); ok {
			dst[k] = cloneMap(sub)
		} else {
			dst[k] = v
		}
	}
	return dst
}

func deepMergeMap(dst, src map[string]any) {
	for k, v := range src {
		if srcSub, ok := v.(map[string]any); ok {
			if dstSub, ok := dst[k].(map[string]any); ok {
				deepMergeMap(dstSub, srcSub)
				continue
			}
			dst[k] = cloneMap(srcSub)
			continue
		}
		dst[k] = v
	}
}

func parseFPSUnlockExtra(extra map[string]any) (enabled bool, targetFPS int) {
	targetFPS = 120
	if extra == nil {
		return false, targetFPS
	}
	sub, ok := extra["fpsUnlock"].(map[string]any)
	if !ok {
		return false, targetFPS
	}
	if v, ok := sub["enabled"].(bool); ok {
		enabled = v
	}
	switch v := sub["targetFPS"].(type) {
	case int:
		targetFPS = v
	case int64:
		targetFPS = int(v)
	case float64:
		targetFPS = int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			targetFPS = int(n)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			targetFPS = n
		}
	}
	if targetFPS <= 0 {
		targetFPS = 120
	} else if targetFPS < 60 {
		targetFPS = 60
	} else if targetFPS > 360 {
		targetFPS = 360
	}
	return enabled, targetFPS
}
