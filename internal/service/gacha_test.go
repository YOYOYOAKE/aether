package service

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/games/genshin"
)

func TestGachaServiceSummaryAndForUID(t *testing.T) {
	dataDir := t.TempDir()
	uigfPath := filepath.Join(t.TempDir(), "import.json")

	rawUIGF := `{
  "info": {
    "export_timestamp": 1735689600,
    "export_app": "Aether",
    "export_app_version": "0.1.0",
    "version": "v4.2"
  },
  "hk4e": [
    {
      "uid": "100000001",
      "timezone": 8,
      "lang": "zh-cn",
      "list": [
        {
          "uigf_gacha_type": "301",
          "gacha_type": "301",
          "item_id": "",
          "count": "1",
          "time": "2026-01-01 12:00:00",
          "name": "旅行者之剑",
          "item_type": "武器",
          "rank_type": "3",
          "id": "100"
        },
        {
          "uigf_gacha_type": "301",
          "gacha_type": "400",
          "item_id": "",
          "count": "1",
          "time": "2026-01-01 12:01:00",
          "name": "芙宁娜",
          "item_type": "角色",
          "rank_type": "5",
          "id": "101"
        }
      ]
    },
    {
      "uid": "100000002",
      "timezone": 8,
      "lang": "zh-cn",
      "list": [
        {
          "uigf_gacha_type": "302",
          "gacha_type": "302",
          "item_id": "",
          "count": "1",
          "time": "2026-01-02 10:00:00",
          "name": "静水流涌之辉",
          "item_type": "武器",
          "rank_type": "5",
          "id": "200"
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(uigfPath, []byte(rawUIGF), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := genshin.ImportUIGFFile(dataDir, uigfPath); err != nil {
		t.Fatalf("ImportUIGFFile: %v", err)
	}

	store := config.NewStore(filepath.Join(dataDir, "config.json"))
	reg := games.NewRegistry(genshin.New())
	svc := NewGachaService(store, reg, dataDir)

	sum, err := svc.GetSummary(genshin.GameID)
	if err != nil {
		t.Fatalf("GetSummary: %v", err)
	}
	if sum.Game != genshin.GameID {
		t.Fatalf("sum.Game = %q, want %q", sum.Game, genshin.GameID)
	}
	if len(sum.UIDs) != 2 {
		t.Fatalf("len(sum.UIDs) = %d, want 2 (%v)", len(sum.UIDs), sum.UIDs)
	}

	sum1, err := svc.GetSummaryForUID(genshin.GameID, "100000001")
	if err != nil {
		t.Fatalf("GetSummaryForUID(100000001): %v", err)
	}
	if sum1.UID != "100000001" || sum1.Total != 2 {
		t.Fatalf("unexpected sum1: %+v", sum1)
	}

	sum2, err := svc.GetSummaryForUID(genshin.GameID, "100000002")
	if err != nil {
		t.Fatalf("GetSummaryForUID(100000002): %v", err)
	}
	if sum2.UID != "100000002" || sum2.Total != 1 {
		t.Fatalf("unexpected sum2: %+v", sum2)
	}

	efSum, err := svc.GetSummary("endfield")
	if err != nil {
		t.Fatalf("GetSummary(endfield): %v", err)
	}
	if efSum.Game != "endfield" || efSum.Total != 0 {
		t.Fatalf("unexpected endfield summary: %+v", efSum)
	}
}

func TestGachaServiceEndfieldSummaryAndForUID(t *testing.T) {
	dataDir := t.TempDir()
	efImportPath := filepath.Join(t.TempDir(), "endfield.json")
	rawJSON := `{
  "schemaVersion": 1,
  "app": "Aether",
  "exportedAt": "2026-01-01T00:00:00Z",
  "uid": "200000001",
  "records": [
    {
      "seqId": "1",
      "poolKind": "character",
      "poolId": "p1",
      "poolName": "特许寻访",
      "poolType": "E_CharacterGachaPoolType_Special",
      "itemId": "c1",
      "itemName": "莱万汀",
      "rarity": 6,
      "isFree": false,
      "isNew": true,
      "gachaTs": "1735689600000"
    }
  ]
}`
	if err := os.WriteFile(efImportPath, []byte(rawJSON), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := endfield.ImportJSONFile(dataDir, efImportPath); err != nil {
		t.Fatalf("ImportJSONFile: %v", err)
	}

	store := config.NewStore(filepath.Join(dataDir, "config.json"))
	reg := games.NewRegistry(genshin.New(), endfield.New())
	svc := NewGachaService(store, reg, dataDir)

	sum, err := svc.GetSummary(endfield.GameID)
	if err != nil {
		t.Fatalf("GetSummary(endfield): %v", err)
	}
	if sum.Game != endfield.GameID || sum.Total != 1 || sum.UID != "200000001" {
		t.Fatalf("unexpected endfield summary: %+v", sum)
	}

	sumUID, err := svc.GetSummaryForUID(endfield.GameID, "200000001")
	if err != nil {
		t.Fatalf("GetSummaryForUID(endfield): %v", err)
	}
	if sumUID.Total != 1 || sumUID.UID != "200000001" {
		t.Fatalf("unexpected endfield UID summary: %+v", sumUID)
	}
}

func TestParseHGLoginCallbackToken(t *testing.T) {
	tests := []struct {
		name      string
		rawURL    string
		wantToken string
		wantOK    bool
	}{
		{
			name:      "encoded plus slash equals",
			rawURL:    "https://aether.local/hg-login-done?token=" + url.QueryEscape("abc+def/ghi=123=="),
			wantToken: "abc+def/ghi=123==",
			wantOK:    true,
		},
		{
			name:      "literal plus preserved",
			rawURL:    "https://aether.local/hg-login-done?token=abc+def/ghi=",
			wantToken: "abc+def/ghi=",
			wantOK:    true,
		},
		{
			name:      "non-matching host",
			rawURL:    "https://user.hypergryph.com/hg-login-done?token=abc",
			wantToken: "",
			wantOK:    false,
		},
		{
			name:      "non-matching path",
			rawURL:    "https://aether.local/other?token=abc",
			wantToken: "",
			wantOK:    false,
		},
		{
			name:      "missing token",
			rawURL:    "https://aether.local/hg-login-done",
			wantToken: "",
			wantOK:    false,
		},
		{
			name:      "empty token",
			rawURL:    "https://aether.local/hg-login-done?token=%20%20",
			wantToken: "",
			wantOK:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseHGLoginCallbackToken(tc.rawURL)
			if ok != tc.wantOK || got != tc.wantToken {
				t.Fatalf("parseHGLoginCallbackToken(%q) = (%q, %v), want (%q, %v)",
					tc.rawURL, got, ok, tc.wantToken, tc.wantOK)
			}
		})
	}
}

func TestSyncEndfieldFromLogFallbackToLoginFetcherCanceled(t *testing.T) {
	dataDir := t.TempDir()
	emptyGameDir := t.TempDir()

	store := config.NewStore(filepath.Join(dataDir, "config.json"))
	if _, err := store.Update(func(c *config.Config) {
		c.Games[endfield.GameID] = config.GameConfig{GameDir: emptyGameDir}
	}); err != nil {
		t.Fatalf("store.Update: %v", err)
	}
	reg := games.NewRegistry(endfield.New())
	svc := NewGachaService(store, reg, dataDir)

	var called bool
	wantErr := errors.New("已取消鹰角网页登录同步")
	SetEndfieldLoginFetcher(svc, func(ctx context.Context) (string, error) {
		called = true
		return "", wantErr
	})

	sum, err := svc.SyncEndfieldFromLog(context.Background(), nil)
	if !called {
		t.Fatalf("expected endfieldLogin fetcher to be called when local log has no credential")
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if sum.Game != endfield.GameID {
		t.Fatalf("sum.Game = %q, want %q", sum.Game, endfield.GameID)
	}
}
