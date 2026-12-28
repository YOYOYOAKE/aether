package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/games/genshin"
	"aether/internal/model"
)

// GachaService exposes gacha history summary, sync, import, and export APIs.
type GachaService struct {
	store         *config.Store
	registry      *games.Registry
	dataDir       string
	endfieldLogin EndfieldLoginTokenFetcher
}

// SetEndfieldLoginFetcher configures an optional ephemeral login fetcher used when
// no local Endfield gacha credential is found in logs or cache.
// Kept as a package-level function so mygo.BindAs does not attempt to expose it over IPC.
func SetEndfieldLoginFetcher(s *GachaService, fn EndfieldLoginTokenFetcher) {
	if s != nil {
		s.endfieldLogin = fn
	}
}

// NewGachaService creates a GachaService backed by store, registry, and dataDir.
func NewGachaService(store *config.Store, registry *games.Registry, dataDir string) *GachaService {
	if dataDir == "" {
		dataDir = config.DataDir()
	}
	return &GachaService{
		store:    store,
		registry: registry,
		dataDir:  dataDir,
	}
}

func (s *GachaService) lookupEndfield() *endfield.Game {
	if s.registry != nil {
		if g, ok := s.registry.Get(endfield.GameID); ok {
			if ef, ok := g.(*endfield.Game); ok {
				return ef
			}
		}
	}
	return endfield.New()
}

// GetSummary returns the local gacha summary for gameID.
func (s *GachaService) GetSummary(gameID string) (model.GachaSummary, error) {
	if s.registry != nil {
		if g, ok := s.registry.Get(gameID); ok {
			if provider, ok := g.(games.GachaProvider); ok {
				return provider.GachaSummary(s.dataDir)
			}
		}
	}
	return model.GachaSummary{
		Game:  gameID,
		Pools: []model.PoolSummary{},
	}, nil
}

// GetSummaryForUID returns the local gacha summary for a specific gameID and UID.
func (s *GachaService) GetSummaryForUID(gameID, uid string) (model.GachaSummary, error) {
	trimmed := strings.TrimSpace(uid)
	switch gameID {
	case genshin.GameID:
		return genshin.GachaSummaryForUID(s.dataDir, trimmed)
	case endfield.GameID:
		return endfield.GachaSummaryForUID(s.dataDir, trimmed)
	default:
		return s.GetSummary(gameID)
	}
}

// SyncGenshin synchronizes Genshin Impact wish records from local webCache.
func (s *GachaService) SyncGenshin(ctx context.Context, ch *mygo.Channel[model.SyncProgress]) (model.GachaSummary, error) {
	var gameDir string
	if s.store != nil {
		cfg := s.store.Get()
		gameDir = strings.TrimSpace(cfg.Game(genshin.GameID).GameDir)
	}
	if gameDir == "" {
		var det model.DetectResult
		if s.registry != nil {
			if g, ok := s.registry.Get(genshin.GameID); ok {
				det = g.Detect()
			}
		} else {
			det = genshin.New().Detect()
		}
		if det.Found {
			gameDir = det.GameDir
		}
	}
	if gameDir == "" {
		return model.GachaSummary{Game: genshin.GameID, Pools: []model.PoolSummary{}}, errors.New("未找到原神安装目录，请先在设置页配置或自动检测")
	}

	var progress func(model.SyncProgress)
	if ch != nil {
		progress = func(p model.SyncProgress) {
			_ = ch.Send(p)
		}
	}
	return genshin.SyncGacha(ctx, s.dataDir, gameDir, progress)
}

// ImportGenshinUIGF opens a native file dialog to import Genshin Impact wish records from a UIGF JSON file.
// Canceling the dialog returns the current summary with a nil error.
func (s *GachaService) ImportGenshinUIGF(ctx context.Context) (model.GachaSummary, error) {
	_ = ctx
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "导入原神抽卡记录 (UIGF v4.2)",
		Filters: []mygo.FileFilter{
			{Name: "UIGF JSON 文件", Extensions: []string{"json"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		},
	})
	if err != nil {
		return model.GachaSummary{Game: genshin.GameID, Pools: []model.PoolSummary{}}, fmt.Errorf("打开文件对话框失败: %w", err)
	}
	if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
		return genshin.GachaSummary(s.dataDir)
	}
	return genshin.ImportUIGFFile(s.dataDir, filepath.Clean(paths[0]))
}

// ExportGenshinUIGF opens a native save dialog to export Genshin Impact wish records to a UIGF v4.2 JSON file.
// Canceling the dialog returns ("", nil).
func (s *GachaService) ExportGenshinUIGF(ctx context.Context, uid string) (string, error) {
	_ = ctx
	targetUID := strings.TrimSpace(uid)
	if targetUID == "" {
		sum, err := genshin.GachaSummary(s.dataDir)
		if err != nil {
			return "", err
		}
		targetUID = strings.TrimSpace(sum.UID)
		if targetUID == "" && len(sum.UIDs) > 0 {
			targetUID = strings.TrimSpace(sum.UIDs[0])
		}
	}
	if targetUID == "" {
		return "", errors.New("暂无可导出的原神抽卡记录")
	}

	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出原神抽卡记录 (UIGF v4.2)",
		DefaultPath: fmt.Sprintf("aether_genshin_%s_uigf_v4.2.json", targetUID),
		Filters: []mygo.FileFilter{
			{Name: "UIGF JSON 文件", Extensions: []string{"json"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		},
	})
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	savePath = strings.TrimSpace(savePath)
	if savePath == "" {
		return "", nil
	}
	savePath = filepath.Clean(savePath)
	if err := genshin.ExportUIGFFile(s.dataDir, targetUID, savePath); err != nil {
		return "", err
	}
	return savePath, nil
}

// SyncEndfieldFromLog synchronizes Endfield gacha records using a token read from local logs/cache.
// Credentials are kept strictly in memory and never persisted.
func (s *GachaService) SyncEndfieldFromLog(ctx context.Context, ch *mygo.Channel[model.SyncProgress]) (model.GachaSummary, error) {
	ef := s.lookupEndfield()
	var gameDir string
	if s.store != nil {
		cfg := s.store.Get()
		gameDir = strings.TrimSpace(cfg.Game(endfield.GameID).GameDir)
	}
	if gameDir == "" {
		if det := ef.Detect(); det.Found {
			gameDir = strings.TrimSpace(det.GameDir)
		}
	}

	var progress func(model.SyncProgress)
	if ch != nil {
		progress = func(p model.SyncProgress) {
			_ = ch.Send(p)
		}
	}
	if s.endfieldLogin != nil {
		if _, detectErr := endfield.AutoDetectCredential(gameDir); detectErr != nil {
			if progress != nil {
				progress(model.SyncProgress{
					Game:    endfield.GameID,
					Pool:    "网页登录",
					Message: "请在弹出的鹰角官网窗口完成登录（仅本次同步，不保存账号）...",
				})
			}
			token, loginErr := s.endfieldLogin(ctx)
			if loginErr != nil {
				sum, _ := endfield.GachaSummary(s.dataDir)
				return sum, loginErr
			}
			return ef.SyncGachaWithAccountToken(ctx, s.dataDir, token, progress)
		}
	}
	return ef.SyncGachaFromLog(ctx, s.dataDir, gameDir, progress)
}

// SyncEndfieldWithInput synchronizes Endfield gacha records using a pasted one-time URL or token.
// rawInput is strictly memory-only and is never logged or persisted.
func (s *GachaService) SyncEndfieldWithInput(ctx context.Context, rawInput string, ch *mygo.Channel[model.SyncProgress]) (model.GachaSummary, error) {
	ef := s.lookupEndfield()
	var progress func(model.SyncProgress)
	if ch != nil {
		progress = func(p model.SyncProgress) {
			_ = ch.Send(p)
		}
	}
	return ef.SyncGachaWithInput(ctx, s.dataDir, rawInput, progress)
}

// ImportEndfieldJSON opens a native file dialog to import Endfield gacha records from a JSON file.
// Canceling the dialog returns the current summary with a nil error.
func (s *GachaService) ImportEndfieldJSON(ctx context.Context) (model.GachaSummary, error) {
	_ = ctx
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "导入终末地抽卡记录 (JSON)",
		Filters: []mygo.FileFilter{
			{Name: "JSON 文件", Extensions: []string{"json"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		},
	})
	if err != nil {
		return model.GachaSummary{Game: endfield.GameID, Pools: []model.PoolSummary{}}, fmt.Errorf("打开文件对话框失败: %w", err)
	}
	if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
		return endfield.GachaSummary(s.dataDir)
	}
	return endfield.ImportJSONFile(s.dataDir, filepath.Clean(paths[0]))
}

// ExportEndfieldJSON opens a native save dialog to export Endfield gacha records to a JSON file.
// Canceling the dialog returns ("", nil).
func (s *GachaService) ExportEndfieldJSON(ctx context.Context, uid string) (string, error) {
	_ = ctx
	targetUID := strings.TrimSpace(uid)
	if targetUID == "" {
		sum, err := endfield.GachaSummary(s.dataDir)
		if err != nil {
			return "", err
		}
		targetUID = strings.TrimSpace(sum.UID)
		if targetUID == "" && len(sum.UIDs) > 0 {
			targetUID = strings.TrimSpace(sum.UIDs[0])
		}
	}
	if targetUID == "" {
		return "", errors.New("暂无可导出的终末地抽卡记录")
	}

	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "导出终末地抽卡记录 (JSON)",
		DefaultPath: fmt.Sprintf("aether_endfield_%s.json", targetUID),
		Filters: []mygo.FileFilter{
			{Name: "JSON 文件", Extensions: []string{"json"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		},
	})
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	savePath = strings.TrimSpace(savePath)
	if savePath == "" {
		return "", nil
	}
	savePath = filepath.Clean(savePath)
	if err := endfield.ExportJSONFile(s.dataDir, targetUID, savePath); err != nil {
		return "", err
	}
	return savePath, nil
}
