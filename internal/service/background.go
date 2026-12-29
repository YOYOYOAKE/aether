package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"aether/internal/config"
)

const (
	defaultGenshinBgAPI  = "https://hyp-api.mihoyo.com/hyp/hyp-connect/api/getAllGameBasicInfo?launcher_id=jGHBHlcOq1&language=zh-cn"
	defaultEndfieldBgAPI = "https://launcher.hypergryph.com/api/proxy/web/batch_proxy"
	maxBackgroundBytes   = 25 << 20 // 25 MB
	bgRequestTimeout     = 15 * time.Second
)

var allowedBgExts = []string{".webp", ".png", ".jpg", ".jpeg"}

// BackgroundInfo describes the resolved background image for a game view.
type BackgroundInfo struct {
	GameID   string `json:"gameId"`
	DataURL  string `json:"dataUrl"`
	IsCustom bool   `json:"isCustom"`
	Source   string `json:"source"` // "custom", "official", ""
}

// BackgroundService fetches, caches, and exposes per-game background images.
type BackgroundService struct {
	store       *config.Store
	dataDir     string
	genshinAPI  string
	endfieldAPI string
	httpClient  *http.Client

	mu         sync.Mutex
	refreshing map[string]bool
	wg         sync.WaitGroup
}

// NewBackgroundService creates a BackgroundService storing cached assets under <dataDir>/cache/backgrounds.
func NewBackgroundService(store *config.Store, dataDir string) *BackgroundService {
	if dataDir == "" {
		dataDir = config.DataDir()
	}
	return &BackgroundService{
		store:       store,
		dataDir:     dataDir,
		genshinAPI:  defaultGenshinBgAPI,
		endfieldAPI: defaultEndfieldBgAPI,
		httpClient:  &http.Client{Timeout: bgRequestTimeout},
		refreshing:  make(map[string]bool),
	}
}

func (s *BackgroundService) cacheDir() string {
	return filepath.Join(s.dataDir, "cache", "backgrounds")
}

// GetBackground resolves the background image for gameID:
//  1. Custom background configured in extra["customBackground"]
//  2. Cached official static image (with asynchronous background refresh)
//  3. Synchronous fetch of official static image (gracefully falling back to empty DataURL if offline)
func (s *BackgroundService) GetBackground(ctx context.Context, gameID string) (BackgroundInfo, error) {
	id := sanitizeGameID(gameID)
	if id == "" {
		return BackgroundInfo{GameID: gameID}, nil
	}

	if s.store != nil {
		cfg := s.store.Get()
		if customPath, _ := cfg.Game(id).Extra["customBackground"].(string); strings.TrimSpace(customPath) != "" {
			if dataURL, ok := readImageAsDataURL(strings.TrimSpace(customPath)); ok {
				return BackgroundInfo{
					GameID:   id,
					DataURL:  dataURL,
					IsCustom: true,
					Source:   "custom",
				}, nil
			}
		}
	}

	if cachedPath, ok := s.findCachedImage(id); ok {
		if dataURL, ok := readImageAsDataURL(cachedPath); ok {
			s.triggerBackgroundRefresh(id)
			return BackgroundInfo{
				GameID:   id,
				DataURL:  dataURL,
				IsCustom: false,
				Source:   "official",
			}, nil
		}
	}

	reqCtx := ctx
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(reqCtx, bgRequestTimeout)
	defer cancel()

	cachedPath, err := s.fetchAndCacheOfficial(reqCtx, id)
	if err != nil {
		return BackgroundInfo{GameID: id}, nil
	}
	dataURL, ok := readImageAsDataURL(cachedPath)
	if !ok {
		return BackgroundInfo{GameID: id}, nil
	}
	return BackgroundInfo{
		GameID:   id,
		DataURL:  dataURL,
		IsCustom: false,
		Source:   "official",
	}, nil
}

// PickCustomBackground opens a native image picker and saves the selection to extra["customBackground"].
func (s *BackgroundService) PickCustomBackground(ctx context.Context, gameID string) (BackgroundInfo, error) {
	id := sanitizeGameID(gameID)
	if id == "" {
		return BackgroundInfo{GameID: gameID}, nil
	}

	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: "选择游戏背景图片",
		Filters: []mygo.FileFilter{
			{
				Name:       "图片文件",
				Extensions: []string{"png", "jpg", "jpeg", "webp"},
			},
		},
	})
	if err != nil {
		return BackgroundInfo{GameID: id}, fmt.Errorf("open background image dialog: %w", err)
	}
	if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
		return s.GetBackground(ctx, id)
	}

	cleanPath := filepath.Clean(paths[0])
	if _, err := s.store.Update(func(c *config.Config) {
		if c.Games == nil {
			c.Games = make(map[string]config.GameConfig)
		}
		gc := c.Games[id]
		if gc.Extra == nil {
			gc.Extra = make(map[string]any)
		}
		gc.Extra["customBackground"] = cleanPath
		c.Games[id] = gc
	}); err != nil {
		return BackgroundInfo{GameID: id}, fmt.Errorf("save custom background config: %w", err)
	}

	return s.GetBackground(ctx, id)
}

// ResetBackground clears any custom background override and returns the official/cached background.
func (s *BackgroundService) ResetBackground(ctx context.Context, gameID string) (BackgroundInfo, error) {
	id := sanitizeGameID(gameID)
	if id == "" {
		return BackgroundInfo{GameID: gameID}, nil
	}

	if _, err := s.store.Update(func(c *config.Config) {
		if c.Games == nil {
			return
		}
		gc, ok := c.Games[id]
		if !ok || gc.Extra == nil {
			return
		}
		delete(gc.Extra, "customBackground")
		c.Games[id] = gc
	}); err != nil {
		return BackgroundInfo{GameID: id}, fmt.Errorf("reset background config: %w", err)
	}

	return s.GetBackground(ctx, id)
}

func (s *BackgroundService) triggerBackgroundRefresh(gameID string) {
	s.mu.Lock()
	if s.refreshing[gameID] {
		s.mu.Unlock()
		return
	}
	s.refreshing[gameID] = true
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.refreshing, gameID)
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), bgRequestTimeout)
		defer cancel()
		_, _ = s.fetchAndCacheOfficial(ctx, gameID)
	}()
}

func (s *BackgroundService) fetchAndCacheOfficial(ctx context.Context, gameID string) (string, error) {
	imgURL, err := s.fetchOfficialImageURL(ctx, gameID)
	if err != nil {
		return "", err
	}
	imgURL = strings.TrimSpace(imgURL)
	if imgURL == "" {
		return "", errors.New("empty official background url")
	}

	urlFile := filepath.Join(s.cacheDir(), gameID+".url")
	if existingPath, ok := s.findCachedImage(gameID); ok {
		if prevURL, err := os.ReadFile(urlFile); err == nil && strings.TrimSpace(string(prevURL)) == imgURL {
			return existingPath, nil
		}
	}

	data, contentType, err := s.downloadImage(ctx, imgURL)
	if err != nil {
		return "", err
	}

	ext := detectImageExt(imgURL, contentType, data)
	if err := os.MkdirAll(s.cacheDir(), 0o755); err != nil {
		return "", fmt.Errorf("create background cache dir: %w", err)
	}

	targetPath := filepath.Join(s.cacheDir(), gameID+ext)
	if err := atomicWriteFile(targetPath, data); err != nil {
		return "", fmt.Errorf("write cached background: %w", err)
	}
	if err := atomicWriteFile(urlFile, []byte(imgURL)); err != nil {
		return "", fmt.Errorf("write cached background url: %w", err)
	}

	// Clean up stale cached files with different extensions.
	for _, otherExt := range allowedBgExts {
		if otherExt == ext {
			continue
		}
		_ = os.Remove(filepath.Join(s.cacheDir(), gameID+otherExt))
	}

	return targetPath, nil
}

func (s *BackgroundService) fetchOfficialImageURL(ctx context.Context, gameID string) (string, error) {
	switch gameID {
	case config.GameGenshin:
		return s.fetchGenshinBackgroundURL(ctx)
	case config.GameEndfield:
		return s.fetchEndfieldBackgroundURL(ctx)
	default:
		return "", fmt.Errorf("unsupported game id %q", gameID)
	}
}

func (s *BackgroundService) fetchGenshinBackgroundURL(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.genshinAPI, nil)
	if err != nil {
		return "", err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("genshin bg api returned status %d", resp.StatusCode)
	}

	var payload struct {
		Data struct {
			GameInfoList []struct {
				Game struct {
					Biz string `json:"biz"`
				} `json:"game"`
				Backgrounds []struct {
					Background struct {
						URL string `json:"url"`
					} `json:"background"`
				} `json:"backgrounds"`
			} `json:"game_info_list"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return "", fmt.Errorf("decode genshin bg response: %w", err)
	}

	for _, item := range payload.Data.GameInfoList {
		if item.Game.Biz == "hk4e_cn" && len(item.Backgrounds) > 0 {
			if bgURL := strings.TrimSpace(item.Backgrounds[0].Background.URL); bgURL != "" {
				return bgURL, nil
			}
		}
	}
	return "", errors.New("genshin static background url not found")
}

func (s *BackgroundService) fetchEndfieldBackgroundURL(ctx context.Context) (string, error) {
	body := map[string]any{
		"seq": "5",
		"proxy_reqs": []map[string]any{
			{
				"kind": "get_main_bg_image",
				"get_main_bg_image_req": map[string]any{
					"appcode":     "6LL0KJuqHBVz33WK",
					"channel":     "1",
					"sub_channel": "1",
					"language":    "zh-cn",
					"platform":    "Windows",
					"source":      "launcher",
				},
			},
		},
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endfieldAPI, bytes.NewReader(encoded))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("endfield bg api returned status %d", resp.StatusCode)
	}

	var payload struct {
		ProxyRsps []struct {
			Kind               string `json:"kind"`
			GetMainBgImageRsp  struct {
				MainBgImage struct {
					URL string `json:"url"`
				} `json:"main_bg_image"`
			} `json:"get_main_bg_image_rsp"`
		} `json:"proxy_rsps"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return "", fmt.Errorf("decode endfield bg response: %w", err)
	}

	for _, rsp := range payload.ProxyRsps {
		if rsp.Kind == "get_main_bg_image" {
			if bgURL := strings.TrimSpace(rsp.GetMainBgImageRsp.MainBgImage.URL); bgURL != "" {
				return bgURL, nil
			}
		}
	}
	return "", errors.New("endfield static background url not found")
}

func (s *BackgroundService) downloadImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("download background returned status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBackgroundBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", errors.New("downloaded background is empty")
	}
	if len(data) > maxBackgroundBytes {
		return nil, "", fmt.Errorf("background image exceeds %d bytes", maxBackgroundBytes)
	}
	return data, resp.Header.Get("Content-Type"), nil
}

func (s *BackgroundService) findCachedImage(gameID string) (string, bool) {
	for _, ext := range allowedBgExts {
		candidate := filepath.Join(s.cacheDir(), gameID+ext)
		info, err := os.Stat(candidate)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxBackgroundBytes {
			return candidate, true
		}
	}
	return "", false
}

func readImageAsDataURL(filePath string) (string, bool) {
	info, err := os.Stat(filePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBackgroundBytes {
		return "", false
	}
	data, err := os.ReadFile(filePath)
	if err != nil || len(data) == 0 || len(data) > maxBackgroundBytes {
		return "", false
	}
	mime := detectImageMIME(filePath, data)
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), true
}

func detectImageMIME(filePath string, data []byte) string {
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	default:
		if ct := http.DetectContentType(data); strings.HasPrefix(ct, "image/") {
			return ct
		}
		return "image/png"
	}
}

func detectImageExt(rawURL, contentType string, data []byte) string {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch ct {
	case "image/webp":
		return ".webp"
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	}

	if parsed, err := url.Parse(rawURL); err == nil {
		switch strings.ToLower(path.Ext(parsed.Path)) {
		case ".webp":
			return ".webp"
		case ".png":
			return ".png"
		case ".jpg", ".jpeg":
			return ".jpg"
		}
	}

	switch http.DetectContentType(data) {
	case "image/webp":
		return ".webp"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	default:
		return ".png"
	}
}

func atomicWriteFile(dest string, data []byte) error {
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func sanitizeGameID(gameID string) string {
	id := strings.TrimSpace(strings.ToLower(gameID))
	if id == "" {
		return ""
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return ""
		}
	}
	return id
}
