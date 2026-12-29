package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"aether/internal/config"
)

func newTestBackgroundStore(t *testing.T, dataDir string) *config.Store {
	t.Helper()
	store := config.NewStore(filepath.Join(dataDir, "config.json"))
	if _, err := store.Load(); err != nil {
		t.Fatalf("store.Load(): %v", err)
	}
	return store
}

func TestGetBackgroundGenshinOfficialAndCache(t *testing.T) {
	dataDir := t.TempDir()
	store := newTestBackgroundStore(t, dataDir)

	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-genshin-v1")
	pngBytesV2 := []byte("\x89PNG\r\n\x1a\nfake-genshin-v2")
	var imgVersion atomic.Int32
	imgVersion.Store(1)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/genshin-api":
			imgPath := "/img/genshin-v1.png"
			if imgVersion.Load() == 2 {
				imgPath = "/img/genshin-v2.png"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"game_info_list": []map[string]any{
						{
							"game": map[string]any{"biz": "other_cn"},
							"backgrounds": []map[string]any{
								{"background": map[string]any{"url": srv.URL + "/img/wrong.png"}},
							},
						},
						{
							"game": map[string]any{"biz": "hk4e_cn"},
							"backgrounds": []map[string]any{
								{
									"background": map[string]any{"url": srv.URL + imgPath},
									"video":      map[string]any{"url": srv.URL + "/video.mp4"},
								},
							},
						},
					},
				},
			})
		case "/img/genshin-v1.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/img/genshin-v2.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytesV2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewBackgroundService(store, dataDir)
	svc.genshinAPI = srv.URL + "/genshin-api"
	svc.httpClient = srv.Client()

	info, err := svc.GetBackground(context.Background(), config.GameGenshin)
	if err != nil {
		t.Fatalf("GetBackground() error: %v", err)
	}
	if info.GameID != config.GameGenshin || info.IsCustom || info.Source != "official" {
		t.Fatalf("unexpected info: %+v", info)
	}
	wantV1 := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	if info.DataURL != wantV1 {
		t.Fatalf("DataURL mismatch on initial fetch")
	}

	// Switch official URL to v2; next call returns cached v1 immediately and refreshes in background.
	imgVersion.Store(2)
	cachedInfo, err := svc.GetBackground(context.Background(), config.GameGenshin)
	if err != nil {
		t.Fatalf("GetBackground() cache hit error: %v", err)
	}
	if cachedInfo.DataURL != wantV1 {
		t.Fatalf("expected immediate cache hit to return v1")
	}
	svc.wg.Wait()

	refreshedInfo, err := svc.GetBackground(context.Background(), config.GameGenshin)
	if err != nil {
		t.Fatalf("GetBackground() after refresh error: %v", err)
	}
	wantV2 := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytesV2)
	if refreshedInfo.DataURL != wantV2 {
		t.Fatalf("expected background refresh to update cached image to v2")
	}
	svc.wg.Wait()
}

func TestGetBackgroundEndfieldOfficial(t *testing.T) {
	dataDir := t.TempDir()
	store := newTestBackgroundStore(t, dataDir)

	webpBytes := []byte("RIFF\x00\x00\x00\x00WEBPendfield")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/endfield-api":
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode endfield request: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_main_bg_image",
						"get_main_bg_image_rsp": map[string]any{
							"main_bg_image": map[string]any{
								"url":       srv.URL + "/img/endfield.webp",
								"video_url": srv.URL + "/video.mp4",
							},
						},
					},
				},
			})
		case "/img/endfield.webp":
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(webpBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewBackgroundService(store, dataDir)
	svc.endfieldAPI = srv.URL + "/endfield-api"
	svc.httpClient = srv.Client()

	info, err := svc.GetBackground(context.Background(), config.GameEndfield)
	if err != nil {
		t.Fatalf("GetBackground(endfield) error: %v", err)
	}
	if info.IsCustom || info.Source != "official" {
		t.Fatalf("unexpected info: %+v", info)
	}
	want := "data:image/webp;base64," + base64.StdEncoding.EncodeToString(webpBytes)
	if info.DataURL != want {
		t.Fatalf("DataURL = %q, want %q", info.DataURL, want)
	}
}

func TestCustomBackgroundOverrideAndReset(t *testing.T) {
	dataDir := t.TempDir()
	store := newTestBackgroundStore(t, dataDir)

	customFile := filepath.Join(dataDir, "custom.jpg")
	customBytes := []byte("\xff\xd8\xff\xe0fake-jpeg")
	if err := os.WriteFile(customFile, customBytes, 0o644); err != nil {
		t.Fatalf("WriteFile custom: %v", err)
	}

	if _, err := store.Update(func(c *config.Config) {
		gc := c.Games[config.GameGenshin]
		gc.Extra["customBackground"] = customFile
		c.Games[config.GameGenshin] = gc
	}); err != nil {
		t.Fatalf("store.Update(): %v", err)
	}

	svc := NewBackgroundService(store, dataDir)
	svc.genshinAPI = "http://127.0.0.1:1/unreachable"

	info, err := svc.GetBackground(context.Background(), config.GameGenshin)
	if err != nil {
		t.Fatalf("GetBackground() custom error: %v", err)
	}
	if !info.IsCustom || info.Source != "custom" {
		t.Fatalf("expected custom source, got %+v", info)
	}
	if !strings.HasPrefix(info.DataURL, "data:image/jpeg;base64,") {
		t.Fatalf("unexpected custom DataURL prefix: %q", info.DataURL)
	}

	resetInfo, err := svc.ResetBackground(context.Background(), config.GameGenshin)
	if err != nil {
		t.Fatalf("ResetBackground() error: %v", err)
	}
	if resetInfo.IsCustom || resetInfo.DataURL != "" || resetInfo.Source != "" {
		t.Fatalf("expected empty fallback after reset offline, got %+v", resetInfo)
	}
	cfgAfter := store.Get()
	if _, exists := cfgAfter.Game(config.GameGenshin).Extra["customBackground"]; exists {
		t.Fatalf("expected customBackground key to be deleted")
	}
}

func TestGetBackgroundOfflineGracefulFallback(t *testing.T) {
	dataDir := t.TempDir()
	store := newTestBackgroundStore(t, dataDir)

	svc := NewBackgroundService(store, dataDir)
	svc.genshinAPI = "http://127.0.0.1:1/unreachable"

	info, err := svc.GetBackground(context.Background(), config.GameGenshin)
	if err != nil {
		t.Fatalf("expected nil error on offline fallback, got %v", err)
	}
	if info.GameID != config.GameGenshin || info.DataURL != "" || info.IsCustom || info.Source != "" {
		t.Fatalf("unexpected offline fallback info: %+v", info)
	}
}
