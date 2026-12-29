//go:build windows

package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"aether/internal/cli"
	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/games/genshin"
	"aether/internal/service"
	"aether/internal/win32"
)

//go:embed resources/icon.png
var trayIconPNG []byte

type appState struct {
	mu                sync.Mutex
	store             *config.Store
	registry          *games.Registry
	dataDir           string
	win               *mygo.Window
	revealed          bool
	tray              *mygo.Tray
	quitting          bool
	suppressCloseQuit bool

	ctx    context.Context
	cancel context.CancelFunc

	windowSvc  *service.WindowService
	updaterSvc *service.UpdaterService
}

func main() {
	if len(os.Args) > 1 {
		store := config.NewStore(filepath.Join(config.DataDir(), "config.json"))
		_, _ = store.Load()
		reg := games.NewRegistry(genshin.New(), endfield.New())
		os.Exit(cli.Run(os.Args[1:], store, reg))
	}

	mygo.App.SetName("Aether")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	dataDir := config.DataDir()
	store := config.NewStore(filepath.Join(dataDir, "config.json"))
	if _, err := store.Load(); err != nil {
		log.Printf("warning: failed to load config: %v (using defaults)", err)
	}

	registry := games.NewRegistry(
		genshin.New(),
		endfield.New(),
	)

	ctx, cancel := context.WithCancel(context.Background())
	state := &appState{
		store:    store,
		registry: registry,
		dataDir:  dataDir,
		ctx:      ctx,
		cancel:   cancel,
	}

	state.windowSvc = service.NewWindowService(state.revealCurrentWindow)
	configSvc := service.NewConfigService(store, registry, dataDir, state.applyTheme)
	service.SetOnMaterialChanged(configSvc, state.applyMaterial)
	launcherSvc := service.NewLauncherService(store, registry, state)
	gachaSvc := service.NewGachaService(store, registry, dataDir)
	service.SetEndfieldLoginFetcher(gachaSvc, service.NewHypergryphEphemeralLoginFetcher(state.currentMainWindow))
	updaterSvc := service.NewUpdaterService(store, registry, dataDir)
	bgSvc := service.NewBackgroundService(store, dataDir)
	state.updaterSvc = updaterSvc

	mygo.BindAs("WindowService", state.windowSvc)
	mygo.BindAs("ConfigService", configSvc)
	mygo.BindAs("LauncherService", launcherSvc)
	mygo.BindAs("GachaService", gachaSvc)
	mygo.BindAs("UpdaterService", updaterSvc)
	mygo.BindAs("BackgroundService", bgSvc)

	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		_, _ = args, workingDir
		state.ShowMainWindow()
	})

	mygo.App.OnWindowAllClosed(func() {
		state.mu.Lock()
		quitting := state.quitting
		state.mu.Unlock()
		if quitting {
			mygo.App.Quit()
		}
	})

	mygo.App.OnWillQuit(func(e *mygo.QuitEvent) {
		_ = e
		if state.updaterSvc != nil {
			state.updaterSvc.CancelAll()
		}
		state.mu.Lock()
		state.quitting = true
		tray := state.tray
		state.tray = nil
		cancelFn := state.cancel
		state.mu.Unlock()
		if cancelFn != nil {
			cancelFn()
		}
		if tray != nil {
			tray.Destroy()
		}
	})

	mygo.App.WhenReady(func() {
		state.applyTheme(state.store.Get().Theme)
		if err := state.setupTray(); err != nil {
			log.Printf("warning: failed to initialize tray icon: %v", err)
		}
		state.ShowMainWindow()
	})

	if err := mygo.App.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Aether exited with error: %v\n", err)
		os.Exit(1)
	}
}

func (a *appState) AppContext() context.Context {
	return a.ctx
}

func (a *appState) setupTray() error {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "aether-main",
		Icon:    trayIconPNG,
		ToolTip: "Aether",
	})
	if err != nil {
		return err
	}

	menu := mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "显示 Aether",
			Click: func(item *mygo.MenuItem, win *mygo.Window) {
				_, _ = item, win
				a.ShowMainWindow()
			},
		},
		mygo.Separator(),
		{
			Label: "完全退出",
			Click: func(item *mygo.MenuItem, win *mygo.Window) {
				_, _ = item, win
				a.QuitApp()
			},
		},
	})

	tray.OnClick(func() {
		a.ShowMainWindow()
	})
	tray.OnRightClick(func() {
		tray.SetMenu(menu)
		defer tray.SetMenu(nil)
		tray.PopUpMenu()
	})

	a.mu.Lock()
	a.tray = tray
	a.mu.Unlock()
	return nil
}

func (a *appState) applyTheme(_ string) {
	// Aether uses a unified Dark Optical Fluent UI; keep the native frame dark
	// regardless of legacy config values to avoid any white flash.
	mygo.Theme.SetSource(mygo.ThemeDark)

	mygo.RunOnMain(func() {
		a.mu.Lock()
		win := a.win
		a.mu.Unlock()
		if win != nil {
			if hwnd := win.NativeHandle(); hwnd != 0 {
				_ = win32.SetWindowDarkFrame(hwnd, true)
			}
		}
	})
}

const solidWindowBg = "#0c1018"

func materialToVibrancy(material string) mygo.Vibrancy {
	switch material {
	case config.MaterialAcrylic:
		return mygo.VibrancyAcrylic
	case config.MaterialSolid:
		return mygo.VibrancyNone
	default:
		return mygo.VibrancyMica
	}
}

func (a *appState) applyMaterial(material string) {
	vibrancy := materialToVibrancy(material)
	mygo.RunOnMain(func() {
		a.mu.Lock()
		win := a.win
		a.mu.Unlock()
		if win == nil {
			return
		}
		win.SetVibrancy(vibrancy)
		if material == config.MaterialSolid {
			win.SetBackgroundColor(solidWindowBg)
		} else {
			win.SetBackgroundColor("transparent")
		}
	})
}

func (a *appState) MinimizeToTray() {
	mygo.RunOnMain(func() {
		a.mu.Lock()
		win := a.win
		if win == nil {
			a.mu.Unlock()
			return
		}
		a.suppressCloseQuit = true
		a.mu.Unlock()

		win.Close()
	})
}

func (a *appState) ShowMainWindow() {
	mygo.RunOnMain(func() {
		a.mu.Lock()
		win := a.win
		a.mu.Unlock()

		if win != nil {
			win.Restore()
			if !win.IsVisible() {
				win.Show()
			}
			win.Focus()
			return
		}

		cfg := a.store.Get()
		opts := mygo.WindowOptions{
			Title:             "Aether",
			URL:               "/",
			Width:             1120,
			Height:            660,
			MinWidth:          1120,
			MinHeight:         660,
			MaxWidth:          1120,
			MaxHeight:         660,
			DisableResize:     true,
			DisableMaximize:   true,
			Hidden:            true,
			TitleBarStyle:     mygo.TitleBarHidden,
			TitleBarHeight:    44,
			HideWindowButtons: true,
		}
		switch cfg.Window.Material {
		case config.MaterialAcrylic:
			opts.Transparent = true
			opts.Vibrancy = mygo.VibrancyAcrylic
		case config.MaterialSolid:
			opts.Transparent = false
			opts.BackgroundColor = solidWindowBg
		default:
			opts.Transparent = true
			opts.Vibrancy = mygo.VibrancyMica
		}
		win = mygo.NewWindow(opts)

		if hwnd := win.NativeHandle(); hwnd != 0 {
			_ = win32.SetWindowDarkFrame(hwnd, true)
		}

		a.mu.Lock()
		a.win = win
		a.revealed = false
		a.mu.Unlock()

		win.OnClose(func(e *mygo.CloseEvent) {
			a.mu.Lock()
			quitting := a.quitting
			suppressQuit := a.suppressCloseQuit
			a.suppressCloseQuit = false
			a.mu.Unlock()

			if quitting || suppressQuit {
				a.mu.Lock()
				a.win = nil
				a.revealed = false
				a.mu.Unlock()
				return
			}

			if a.store.Get().Window.CloseAction == config.CloseActionQuit {
				if a.updaterSvc != nil && a.updaterSvc.HasActiveTask() {
					res, err := mygo.Dialog.Message(mygo.MessageOptions{
						Parent:             win,
						Title:              "Aether",
						Message:            "当前有更新或校验任务正在进行，是否缩进托盘继续？",
						Buttons:            []string{"缩进托盘继续", "取消任务并退出", "留在此窗口"},
						DefaultButton:      0,
						CancelButton:       2,
						DestructiveButtons: []int{1},
					})
					if err == nil {
						switch res.Button {
						case 0:
							// Allow window close so task continues running in tray.
							a.mu.Lock()
							a.win = nil
							a.revealed = false
							a.mu.Unlock()
							return
						case 1:
							a.updaterSvc.CancelAll()
							a.mu.Lock()
							a.quitting = true
							a.win = nil
							a.revealed = false
							a.mu.Unlock()
							go mygo.App.Quit()
							return
						default:
							e.PreventDefault()
							return
						}
					}
					e.PreventDefault()
					return
				}

				a.mu.Lock()
				a.win = nil
				a.revealed = false
				a.mu.Unlock()
				a.QuitApp()
				return
			}

			// Otherwise allow the window to be destroyed so WebView2 is freed while staying in tray.
			a.mu.Lock()
			a.win = nil
			a.revealed = false
			a.mu.Unlock()
		})

		// Fallback reveal in case the frontend fails to call WindowService.Reveal promptly.
		go func(target *mygo.Window) {
			time.Sleep(1200 * time.Millisecond)
			a.revealWindow(target)
		}(win)
	})
}

func (a *appState) currentMainWindow() *mygo.Window {
	a.mu.Lock()
	win := a.win
	a.mu.Unlock()
	return win
}

func (a *appState) revealCurrentWindow() {
	a.mu.Lock()
	win := a.win
	a.mu.Unlock()
	if win != nil {
		a.revealWindow(win)
	}
}

func (a *appState) revealWindow(target *mygo.Window) {
	a.mu.Lock()
	if a.win != target || a.revealed {
		a.mu.Unlock()
		return
	}
	a.revealed = true
	a.mu.Unlock()

	mygo.RunOnMain(func() {
		a.mu.Lock()
		stillCurrent := a.win == target
		a.mu.Unlock()
		if !stillCurrent {
			return
		}
		target.Show()
		target.Focus()
	})
}

func (a *appState) QuitApp() {
	a.mu.Lock()
	a.quitting = true
	cancelFn := a.cancel
	a.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	mygo.App.Quit()
}
