//go:build windows

package endfield_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"aether/internal/gachastore"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/model"
)

func TestGameImplementsGachaProvider(t *testing.T) {
	var _ games.GachaProvider = endfield.New()

	emptyDir := t.TempDir()
	summary, err := endfield.New().GachaSummary(emptyDir)
	if err != nil {
		t.Fatalf("GachaSummary on empty dir failed: %v", err)
	}
	if summary.Game != endfield.GameID || summary.Total != 0 || len(summary.Pools) != 6 {
		t.Fatalf("unexpected empty summary: %+v", summary)
	}
	if summary.Pools[0].PoolKey != endfield.PoolTypeCharSpecial || summary.Pools[0].MaxPity != endfield.CharSmallPityMax {
		t.Fatalf("unexpected first pool: %+v", summary.Pools[0])
	}
	if summary.Pools[4].PoolKey != endfield.PoolTypeCharBeginner || summary.Pools[4].MaxPity != endfield.CharBeginnerPityMax {
		t.Fatalf("unexpected beginner pool: %+v", summary.Pools[4])
	}
	if summary.Pools[5].PoolKey != endfield.PoolKindWeapon || summary.Pools[5].MaxPity != endfield.WeaponSmallPityMax {
		t.Fatalf("unexpected weapon pool: %+v", summary.Pools[5])
	}
}

func TestParseCredential(t *testing.T) {
	t.Run("full_webview_url_with_plus_and_uid", func(t *testing.T) {
		raw := "https://ef-webview.hypergryph.com/page/gacha_char?pool_id=special_1_0_1&u8_token=ABC+DEF/123==&server_id=1&lang=zh-cn&uid=80001234&role_id=99001"
		cred, err := endfield.ParseCredential(raw)
		if err != nil {
			t.Fatalf("ParseCredential failed: %v", err)
		}
		if cred.Token != "ABC+DEF/123==" {
			t.Fatalf("Token = %q, want ABC+DEF/123==", cred.Token)
		}
		if cred.ServerID != "1" || cred.Lang != "zh-cn" || cred.UID != "80001234" || cred.RoleID != "99001" {
			t.Fatalf("unexpected cred: %+v", cred)
		}
	})

	t.Run("api_url_with_token_param_embedded_in_log_line", func(t *testing.T) {
		raw := `[2026-02-01 12:00:00] [WebView] Navigate -> https://ef-webview.hypergryph.com/api/record/char?token=EMBEDDED_TOK_888&server=1`
		cred, err := endfield.ParseCredential(raw)
		if err != nil {
			t.Fatalf("ParseCredential failed: %v", err)
		}
		if cred.Token != "EMBEDDED_TOK_888" || cred.ServerID != "1" || cred.Lang != "zh-cn" {
			t.Fatalf("unexpected cred: %+v", cred)
		}
	})

	t.Run("json_top_level_and_nested", func(t *testing.T) {
		cred1, err := endfield.ParseCredential(`{"u8_token":"JSON_TOK_001","server_id":"1","lang":"zh-cn","uid":"70001"}`)
		if err != nil {
			t.Fatalf("ParseCredential JSON top-level failed: %v", err)
		}
		if cred1.Token != "JSON_TOK_001" || cred1.UID != "70001" || cred1.ServerID != "1" || cred1.IsAccountToken {
			t.Fatalf("unexpected cred1: %+v", cred1)
		}

		cred2, err := endfield.ParseCredential(`{"code":0,"data":{"token":"NESTED_TOK_002","serverId":"1"}}`)
		if err != nil {
			t.Fatalf("ParseCredential JSON nested failed: %v", err)
		}
		if cred2.Token != "NESTED_TOK_002" || cred2.ServerID != "1" || cred2.Lang != "zh-cn" || cred2.IsAccountToken {
			t.Fatalf("unexpected cred2: %+v", cred2)
		}
	})

	t.Run("account_info_hg_json_sets_is_account_token", func(t *testing.T) {
		cred1, err := endfield.ParseCredential(`{"code":0,"data":{"content":"shortAccountToken123456"}}`)
		if err != nil {
			t.Fatalf("ParseCredential account/info/hg nested failed: %v", err)
		}
		if cred1.Token != "shortAccountToken123456" || cred1.ServerID != "1" || cred1.Lang != "zh-cn" || !cred1.IsAccountToken {
			t.Fatalf("unexpected cred1: %+v", cred1)
		}

		cred2, err := endfield.ParseCredential(`{"content":"shortAccountToken654321"}`)
		if err != nil {
			t.Fatalf("ParseCredential account/info/hg top-level failed: %v", err)
		}
		if cred2.Token != "shortAccountToken654321" || cred2.ServerID != "1" || cred2.Lang != "zh-cn" || !cred2.IsAccountToken {
			t.Fatalf("unexpected cred2: %+v", cred2)
		}
	})

	t.Run("raw_token", func(t *testing.T) {
		cred, err := endfield.ParseCredential("  RAW_U8_TOKEN_1234567890  ")
		if err != nil {
			t.Fatalf("ParseCredential raw token failed: %v", err)
		}
		if cred.Token != "RAW_U8_TOKEN_1234567890" || cred.ServerID != "1" || cred.Lang != "zh-cn" || !cred.IsAccountToken {
			t.Fatalf("unexpected short raw cred: %+v", cred)
		}

		longU8 := strings.Repeat("A", 184)
		longCred, err := endfield.ParseCredential(longU8)
		if err != nil {
			t.Fatalf("ParseCredential long u8_token failed: %v", err)
		}
		if longCred.Token != longU8 || longCred.ServerID != "1" || longCred.Lang != "zh-cn" || longCred.IsAccountToken {
			t.Fatalf("unexpected long raw cred: IsAccountToken=%v len=%d", longCred.IsAccountToken, len(longCred.Token))
		}
	})

	t.Run("invalid_and_non_cn_rejected", func(t *testing.T) {
		invalidCases := []string{
			"",
			"   \t\n ",
			"short",
			"has spaces inside token",
			"{}",
			`{"code":0,"data":{}}`,
			`{"broken":`,
			"https://ef-webview.hypergryph.com/page/gacha_char?pool_id=special_1_0_1",
			"https://ef-webview.gryphline.com/page/gacha_char?u8_token=GLOBAL_TOKEN_12345&server_id=2",
		}
		for _, tc := range invalidCases {
			if cred, err := endfield.ParseCredential(tc); err == nil {
				t.Fatalf("expected error for input %q, got cred=%+v", tc, cred)
			}
		}
	})
}

func TestAutoDetectCredential_LockedLogAndCache(t *testing.T) {
	gameDir := t.TempDir()
	logDir := filepath.Join(gameDir, "sdklogs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	logPath := filepath.Join(logDir, "HGWebview.log")
	logContent := strings.Join([]string{
		`[2026-02-01 10:00:00] Open url: https://ef-webview.hypergryph.com/page/gacha_char?pool_id=special_1_0_1&u8_token=OLDER_TOKEN_111111&server_id=1&lang=zh-cn`,
		`[2026-02-01 10:05:00] Open url: https://ef-webview.hypergryph.com/page/gacha_char?pool_id=special_1_0_2`, // missing token -> ignored
		`[2026-02-01 10:10:00] Open url: https://ef-webview.hypergryph.com/page/gacha_char?pool_id=special_1_0_2&u8_token=LATEST_LOCKED_TOKEN_999&server_id=1&lang=zh-cn`,
	}, "\r\n")
	if err := os.WriteFile(logPath, []byte(logContent), 0o644); err != nil {
		t.Fatalf("WriteFile HGWebview.log: %v", err)
	}

	// Hold HGWebview.log open with GENERIC_READ | GENERIC_WRITE | DELETE access to simulate a running game process.
	p16, err := windows.UTF16PtrFromString(logPath)
	if err != nil {
		t.Fatalf("UTF16PtrFromString: %v", err)
	}
	lockHandle, err := windows.CreateFile(
		p16,
		windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile lock simulation: %v", err)
	}

	gotURL, detectErr := endfield.AutoDetectCredential(gameDir)
	_ = windows.CloseHandle(lockHandle)
	if detectErr != nil {
		t.Fatalf("AutoDetectCredential failed on locked HGWebview.log: %v", detectErr)
	}

	cred, err := endfield.ParseCredential(gotURL)
	if err != nil {
		t.Fatalf("ParseCredential(AutoDetectCredential) failed: %v", err)
	}
	if cred.Token != "LATEST_LOCKED_TOKEN_999" || cred.ServerID != "1" {
		t.Fatalf("unexpected detected credential: %+v", cred)
	}

	// Verify handle was closed cleanly by removing the log file and falling back to webCaches data_2.
	if err := os.Remove(logPath); err != nil {
		t.Fatalf("expected HGWebview.log to be unlocked and removable: %v", err)
	}

	cacheDir := filepath.Join(gameDir, "Endfield_Data", "webCaches", "1.0.0.0", "Cache", "Cache_Data")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatalf("MkdirAll cacheDir: %v", err)
	}
	var binBuf bytes.Buffer
	binBuf.Write([]byte{0x00, 0xFF, 0x01, 0x02})
	binBuf.WriteString("1/0/https://ef-webview.hypergryph.com/api/record/char?lang=zh-cn&token=CACHE_TOKEN_777777&server_id=1&pool_type=E_CharacterGachaPoolType_Special")
	binBuf.WriteByte(0x00)
	if err := os.WriteFile(filepath.Join(cacheDir, "data_2"), binBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile data_2: %v", err)
	}

	cacheURL, err := endfield.AutoDetectCredential(gameDir)
	if err != nil {
		t.Fatalf("AutoDetectCredential(webCaches) failed: %v", err)
	}
	cacheCred, err := endfield.ParseCredential(cacheURL)
	if err != nil {
		t.Fatalf("ParseCredential(cacheURL) failed: %v", err)
	}
	if cacheCred.Token != "CACHE_TOKEN_777777" {
		t.Fatalf("cache Token = %q, want CACHE_TOKEN_777777", cacheCred.Token)
	}
}

func TestSyncEndfield_MultiPageIncrementalAppendPityAndExportImport(t *testing.T) {
	dataDir := t.TempDir()
	const (
		sentinelToken = "AETHER_SECRET_TOKEN_DO_NOT_PERSIST_999"
		expectedUID   = "10086_90001"
	)

	type mockChar struct {
		CharID      string `json:"charId"`
		CharName    string `json:"charName"`
		GachaTs     string `json:"gachaTs"`
		Kind        string `json:"kind,omitempty"`
		IsFree      bool   `json:"isFree"`
		IsNew       bool   `json:"isNew"`
		PoolID      string `json:"poolId"`
		PoolName    string `json:"poolName"`
		Rarity      int    `json:"rarity"`
		SeqID       string `json:"seqId"`
		PoolVersion int    `json:"poolVersion,omitempty"`
		PoolType    string `json:"poolType,omitempty"`
	}

	type mockWeapon struct {
		PoolID      string `json:"poolId"`
		PoolName    string `json:"poolName"`
		WeaponID    string `json:"weaponId"`
		WeaponName  string `json:"weaponName"`
		WeaponType  string `json:"weaponType"`
		Rarity      int    `json:"rarity"`
		IsNew       bool   `json:"isNew"`
		GachaTs     string `json:"gachaTs"`
		SeqID       string `json:"seqId"`
		Kind        string `json:"kind,omitempty"`
		PoolVersion int    `json:"poolVersion,omitempty"`
		PoolType    string `json:"poolType,omitempty"`
	}

	// Build initial dataset (newest-first, matching real CN API pagination):
	// Weapon pulls have lower seqIds (101..104) and character Special pulls have seqIds (201..208)
	// so on the 2nd sync, new character pulls (209..210) strictly follow maxExistingSeqID (208),
	// exercising the O(new) gachastore.AppendJSONL fast path!
	//
	// Special character pulls (ascending seqId 201..208):
	//   201: 4★ (paid #1, pity=1)
	//   202: 5★ (paid #2, pity=2)
	//   203: 6★ 莱万汀 (paid #3, pity=3 -> reset to 0)
	//   204: 6★ 赠礼角色 (kind="gift_reward" -> excluded from stats!)
	//   205: 6★ 伊冯 (isFree=true -> counts in total, pity stays 0, highlight pity=0!)
	//   206: 4★ (paid #1, pity=1)
	//   207: 5★ (paid #2, pity=2)
	//   208: 4★ (paid #3, pity=3)
	// After sync #1: Special Total=7 (8 minus 1 gift), 6★ count=2, Paid 6★ avg=3.0, CurrentPity=3.
	buildSpecialChars := func(includeSecondSync bool) []mockChar {
		asc := []mockChar{
			{SeqID: "201", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_4_1", CharName: "四星干员A", Rarity: 4, GachaTs: "1737500001000"},
			{SeqID: "202", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_5_1", CharName: "五星干员B", Rarity: 5, GachaTs: "1737500002000"},
			{SeqID: "203", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_0016_laevat", CharName: "莱万汀", Rarity: 6, IsNew: true, GachaTs: "1737500003000"},
			{SeqID: "204", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_gift", CharName: "寻访情报书", Rarity: 6, Kind: "gift_item", GachaTs: "1737500004000"},
			{SeqID: "205", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_0017_yvonne", CharName: "伊冯", Rarity: 6, IsFree: true, IsNew: true, GachaTs: "1737500005000"},
			{SeqID: "206", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_4_2", CharName: "四星干员C", Rarity: 4, GachaTs: "1737500006000"},
			{SeqID: "207", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_5_2", CharName: "五星干员D", Rarity: 5, GachaTs: "1737500007000"},
			{SeqID: "208", PoolID: "special_1_0_1", PoolName: "熔火灼痕", CharID: "chr_4_3", CharName: "四星干员E", Rarity: 4, GachaTs: "1737500008000"},
		}
		if includeSecondSync {
			// On 2nd sync:
			//   209: 6★ 洁尔佩塔 (paid #4 since 203 -> pity=4, reset to 0)
			//   210: 4★ (paid #1 -> CurrentPity=1)
			// Paid 6★ avg becomes (3 + 4) / 2 = 3.5!
			asc = append(asc,
				mockChar{SeqID: "209", PoolID: "special_1_0_2", PoolName: "轻飘飘的信使", CharID: "chr_0013_aglina", CharName: "洁尔佩塔", Rarity: 6, IsNew: true, GachaTs: "1737500009000"},
				mockChar{SeqID: "210", PoolID: "special_1_0_2", PoolName: "轻飘飘的信使", CharID: "chr_4_4", CharName: "四星干员F", Rarity: 4, GachaTs: "1737500010000"},
			)
		}
		// Reverse to newest-first as returned by Hypergryph API.
		desc := make([]mockChar, len(asc))
		for i := range asc {
			desc[len(asc)-1-i] = asc[i]
		}
		return desc
	}

	// Weapon pools:
	//   Independent pool weponbox_1_0_1 (seqIds 101..102): 101=4★, 102=6★ 熔铸之刃 (pity=2)
	//   Rerun pool rerun_wpn_yvonne (seqIds 103..104): 103=5★, 104=4★ (currentPity=2)
	weaponIndepDesc := []mockWeapon{
		{SeqID: "102", PoolID: "weponbox_1_0_1", PoolName: "熔铸申领", WeaponID: "wpn_sword_0006", WeaponName: "熔铸之刃", WeaponType: "sword", Rarity: 6, IsNew: true, GachaTs: "1737400002000", PoolType: "special"},
		{SeqID: "101", PoolID: "weponbox_1_0_1", PoolName: "熔铸申领", WeaponID: "wpn_sword_0001", WeaponName: "四星长剑", WeaponType: "sword", Rarity: 4, GachaTs: "1737400001000", PoolType: "special"},
	}
	weaponRerunDesc := []mockWeapon{
		{SeqID: "104", PoolID: "rerun_wpn_yvonne", PoolName: "点绘申领", WeaponID: "wpn_pistol_0002", WeaponName: "四星手枪", WeaponType: "pistol", Rarity: 4, GachaTs: "1737400004000", PoolVersion: 1, PoolType: "rerun"},
		{SeqID: "103", PoolID: "rerun_wpn_yvonne", PoolName: "点绘申领", WeaponID: "wpn_pistol_0005", WeaponName: "五星手枪", WeaponType: "pistol", Rarity: 5, GachaTs: "1737400003000", PoolVersion: 1, PoolType: "rerun"},
	}

	var (
		secondSyncEnabled   atomic.Bool
		specialCharRequests atomic.Int32
		returnAuthExpired   atomic.Bool
	)

	const pageSize = 5

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/game/role/v1/query_role_list" {
			var reqBody struct {
				Token    string `json:"token"`
				ServerID string `json:"serverId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			if reqBody.Token != sentinelToken || reqBody.ServerID != "1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 0,
				"msg":    "OK",
				"data": map[string]any{
					"uid": "10086",
					"roles": []map[string]any{
						{"roleId": "90001", "serverId": "1", "nickname": "管理员", "serverName": "China"},
					},
				},
			})
			return
		}

		q := r.URL.Query()
		if returnAuthExpired.Load() || q.Get("token") != sentinelToken {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 10001,
				"msg":  "token expired",
				"data": nil,
			})
			return
		}
		if q.Get("server_id") != "1" || q.Get("lang") != "zh-cn" {
			t.Errorf("unexpected query params: server_id=%q lang=%q", q.Get("server_id"), q.Get("lang"))
		}

		switch r.URL.Path {
		case "/api/record/char/meta":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "",
				"data": map[string]any{
					"tabs": []map[string]any{
						{"poolType": endfield.PoolTypeCharSpecial},
						{"poolType": endfield.PoolTypeCharStandard},
					},
				},
			})
		case "/api/record/char":
			poolType := q.Get("pool_type")
			seqCursor := q.Get("seq_id")
			var source []mockChar
			if poolType == endfield.PoolTypeCharSpecial {
				specialCharRequests.Add(1)
				source = buildSpecialChars(secondSyncEnabled.Load())
			}
			start := 0
			if seqCursor != "" {
				start = len(source)
				for i, item := range source {
					if item.SeqID == seqCursor {
						start = i + 1
						break
					}
				}
			}
			end := start + pageSize
			if end > len(source) {
				end = len(source)
			}
			pageItems := source[start:end]
			hasMore := end < len(source)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "",
				"data": map[string]any{
					"list":    pageItems,
					"hasMore": hasMore,
				},
			})
		case "/api/record/weapon/pool":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "",
				"data": []map[string]any{
					{"poolId": "weponbox_1_0_1", "poolName": "熔铸申领", "poolType": "special", "online": true},
					{"poolId": "rerun_wpn_yvonne", "poolName": "点绘申领", "poolType": "rerun", "online": true},
				},
			})
		case "/api/record/weapon":
			poolID := q.Get("pool_id")
			poolIDs := q.Get("pool_ids")
			var source []mockWeapon
			switch {
			case poolID == "weponbox_1_0_1":
				source = weaponIndepDesc
			case poolIDs == "rerun_wpn_yvonne":
				source = weaponRerunDesc
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "",
				"data": map[string]any{
					"list":    source,
					"hasMore": false,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := &endfield.GachaClient{
		BaseURL:      server.URL,
		U8BaseURL:    server.URL,
		HTTPClient:   server.Client(),
		RequestDelay: 0,
	}

	rawURLInput := fmt.Sprintf("https://ef-webview.hypergryph.com/page/gacha_char?pool_id=special_1_0_1&u8_token=%s&server_id=1&lang=zh-cn", sentinelToken)

	// --- Sync #1: Full multi-page sync ---
	var progressEvents []model.SyncProgress
	sum1, err := client.SyncWithInput(context.Background(), dataDir, rawURLInput, func(p model.SyncProgress) {
		progressEvents = append(progressEvents, p)
	})
	if err != nil {
		t.Fatalf("Sync #1 failed: %v", err)
	}
	if sum1.Game != endfield.GameID || sum1.UID != expectedUID {
		t.Fatalf("unexpected Game/UID: %+v", sum1)
	}
	// Special (7 statistical pulls) + Weapon (4 pulls) = 11 total pulls (gift record excluded from stats).
	if sum1.Total != 11 {
		t.Fatalf("sum1.Total = %d, want 11", sum1.Total)
	}
	if specialCharRequests.Load() != 2 {
		t.Fatalf("expected 2 pages fetched for special char pool on sync #1, got %d", specialCharRequests.Load())
	}

	// Verify Special pool stats after sync #1.
	specialPool := findPool(t, sum1.Pools, endfield.PoolTypeCharSpecial)
	if specialPool.Total != 7 || specialPool.CurrentPity != 3 || specialPool.MaxPity != 80 || specialPool.FiveStarCount != 2 || specialPool.AvgFiveStar != 3.0 {
		t.Fatalf("unexpected special pool after sync #1: %+v", specialPool)
	}
	if len(specialPool.Items) != 2 || specialPool.Items[0].Name != "伊冯" || specialPool.Items[0].Pity != 0 || specialPool.Items[1].Name != "莱万汀" || specialPool.Items[1].Pity != 3 || specialPool.Items[1].Rank != 6 {
		t.Fatalf("unexpected special pool highlights: %+v", specialPool.Items)
	}

	// Verify Weapon pool stats after sync #1.
	weaponPool := findPool(t, sum1.Pools, endfield.PoolKindWeapon)
	if weaponPool.Total != 4 || weaponPool.CurrentPity != 2 || weaponPool.MaxPity != 40 || weaponPool.FiveStarCount != 1 || weaponPool.AvgFiveStar != 2.0 {
		t.Fatalf("unexpected weapon pool after sync #1: %+v", weaponPool)
	}
	if len(weaponPool.Items) != 1 || weaponPool.Items[0].Name != "熔铸之刃" || weaponPool.Items[0].Pity != 2 || weaponPool.Items[0].Rank != 6 {
		t.Fatalf("unexpected weapon highlights: %+v", weaponPool.Items)
	}

	// Snapshot exact JSONL bytes after sync #1 to verify true append on sync #2.
	jsonlPath := gachastore.FilePath(dataDir, endfield.GameID, expectedUID)
	beforeBytes, err := os.ReadFile(jsonlPath)
	if err != nil {
		t.Fatalf("ReadFile jsonl before sync #2: %v", err)
	}

	// --- Sync #2: Incremental early-stop + O(new) JSONL append ---
	secondSyncEnabled.Store(true)
	specialCharRequests.Store(0)

	sum2, err := client.SyncWithInput(context.Background(), dataDir, rawURLInput, nil)
	if err != nil {
		t.Fatalf("Sync #2 failed: %v", err)
	}
	// Page 1 returns [210, 209, 208, 207, 206]; hitting existing seqId 208 MUST stop immediately without requesting page 2!
	if specialCharRequests.Load() != 1 {
		t.Fatalf("expected early stop on page 1 during sync #2, got %d requests", specialCharRequests.Load())
	}

	afterBytes, err := os.ReadFile(jsonlPath)
	if err != nil {
		t.Fatalf("ReadFile jsonl after sync #2: %v", err)
	}
	if !bytes.HasPrefix(afterBytes, beforeBytes) || len(afterBytes) <= len(beforeBytes) {
		t.Fatalf("expected O(new) append to preserve existing prefix bytes and grow file (before=%d, after=%d)", len(beforeBytes), len(afterBytes))
	}

	specialPool2 := findPool(t, sum2.Pools, endfield.PoolTypeCharSpecial)
	if specialPool2.Total != 9 || specialPool2.CurrentPity != 1 || specialPool2.FiveStarCount != 3 || specialPool2.AvgFiveStar != 3.5 {
		t.Fatalf("unexpected special pool after sync #2: %+v", specialPool2)
	}
	if len(specialPool2.Items) != 3 || specialPool2.Items[0].Name != "洁尔佩塔" || specialPool2.Items[0].Pity != 4 {
		t.Fatalf("unexpected special highlights after sync #2: %+v", specialPool2.Items)
	}

	// --- Export / Import round-trip ---
	exportPath := filepath.Join(dataDir, "endfield_export.json")
	if err := endfield.ExportJSONFile(dataDir, expectedUID, exportPath); err != nil {
		t.Fatalf("ExportJSONFile failed: %v", err)
	}

	// Verify ExportDocument structure.
	exportRaw, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("ReadFile export: %v", err)
	}
	var doc endfield.ExportDocument
	if err := json.Unmarshal(exportRaw, &doc); err != nil {
		t.Fatalf("Unmarshal ExportDocument: %v", err)
	}
	if doc.SchemaVersion != endfield.ExportSchemaVersion || doc.App != endfield.ExportAppName || doc.UID != expectedUID || len(doc.Records) != 14 {
		t.Fatalf("unexpected ExportDocument header/count: schema=%d app=%q uid=%q len=%d", doc.SchemaVersion, doc.App, doc.UID, len(doc.Records))
	}

	importDataDir := t.TempDir()
	importedSum, err := endfield.ImportJSONFile(importDataDir, exportPath)
	if err != nil {
		t.Fatalf("ImportJSONFile failed: %v", err)
	}
	if importedSum.Total != sum2.Total || importedSum.UID != sum2.UID {
		t.Fatalf("imported summary mismatch: got Total=%d UID=%q, want Total=%d UID=%q", importedSum.Total, importedSum.UID, sum2.Total, sum2.UID)
	}
	impSpecial := findPool(t, importedSum.Pools, endfield.PoolTypeCharSpecial)
	if impSpecial.CurrentPity != specialPool2.CurrentPity || impSpecial.FiveStarCount != specialPool2.FiveStarCount || impSpecial.AvgFiveStar != specialPool2.AvgFiveStar {
		t.Fatalf("imported special pool mismatch: got %+v, want %+v", impSpecial, specialPool2)
	}

	// --- Verify expired token returns ErrTokenExpired and NEVER echoes sentinel token ---
	returnAuthExpired.Store(true)
	_, expErr := client.SyncWithInput(context.Background(), dataDir, rawURLInput, nil)
	if !errors.Is(expErr, endfield.ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired, got %v", expErr)
	}
	if strings.Contains(expErr.Error(), sentinelToken) {
		t.Fatalf("SECURITY VIOLATION: error message leaked sentinel token: %s", expErr.Error())
	}

	// Verify progress messages NEVER leaked sentinel token either.
	for _, ev := range progressEvents {
		if strings.Contains(ev.Message, sentinelToken) || strings.Contains(ev.Error, sentinelToken) {
			t.Fatalf("SECURITY VIOLATION: SyncProgress leaked sentinel token: %+v", ev)
		}
	}

	// --- MANDATORY ZERO-DISK-PERSISTENCE SECURITY TEST (Mode A) ---
	// Walk EVERY file under dataDir (JSONL, meta.json, export JSON, etc.) and assert ZERO occurrences of sentinelToken.
	inspectedFiles := 0
	walkErr := filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		inspectedFiles++
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if bytes.Contains(content, []byte(sentinelToken)) {
			t.Fatalf("SECURITY VIOLATION (Mode A): file %s persisted sentinel token %q", path, sentinelToken)
		}
		if bytes.Contains(content, []byte("u8_token")) || bytes.Contains(content, []byte("ef-webview.hypergryph.com")) {
			t.Fatalf("SECURITY VIOLATION (Mode A): file %s persisted credential URL/field", path)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("WalkDir(%s) failed: %v", dataDir, walkErr)
	}
	if inspectedFiles < 3 {
		t.Fatalf("expected at least 3 persisted files inspected under dataDir (jsonl, meta.json, export), got %d", inspectedFiles)
	}
}

func TestMergeRecords_DeduplicationAndOutOfOrderRewrite(t *testing.T) {
	// Same numeric SeqID ("10") across PoolKindCharacter and PoolKindWeapon MUST both survive deduplication!
	existing := []endfield.Record{
		{SeqID: "10", PoolKind: endfield.PoolKindCharacter, PoolID: "special_1_0_1", ItemName: "干员10", Rarity: 4},
		{SeqID: "20", PoolKind: endfield.PoolKindCharacter, PoolID: "special_1_0_1", ItemName: "干员20", Rarity: 5},
	}

	// Strictly newer records -> O(new) append path (needsRewrite == false).
	merged1, appended1, rewrite1 := endfield.MergeRecords(existing, []endfield.Record{
		{SeqID: "100", PoolKind: endfield.PoolKindCharacter, PoolID: "special_1_0_1", ItemName: "干员100", Rarity: 6},
		{SeqID: "20", PoolKind: endfield.PoolKindCharacter, PoolID: "special_1_0_1", ItemName: "重复干员20", Rarity: 5},
	})
	if rewrite1 {
		t.Fatalf("expected needsRewrite=false for strictly newer record, got true")
	}
	if len(appended1) != 1 || appended1[0].SeqID != "100" || len(merged1) != 3 {
		t.Fatalf("unexpected append merge result: appended=%+v merged=%+v", appended1, merged1)
	}

	// Out-of-order historical record + same SeqID in weapon pool -> atomic rewrite path (needsRewrite == true).
	merged2, appended2, rewrite2 := endfield.MergeRecords(merged1, []endfield.Record{
		{SeqID: "5", PoolKind: endfield.PoolKindCharacter, PoolID: "special_1_0_1", ItemName: "历史干员5", Rarity: 4},
		{SeqID: "10", PoolKind: endfield.PoolKindWeapon, PoolID: "weponbox_1_0_1", ItemName: "武器10", Rarity: 6},
	})
	if !rewrite2 || appended2 != nil {
		t.Fatalf("expected needsRewrite=true and appended=nil for historical insert, got rewrite=%v appended=%+v", rewrite2, appended2)
	}
	if len(merged2) != 5 {
		t.Fatalf("expected 5 deduplicated records across (PoolKind, SeqID), got %d: %+v", len(merged2), merged2)
	}
	// Numeric ascending order check: 5, 10(char), 10(weapon), 20, 100 (NOT lexicographical 10, 100, 20, 5).
	wantSeqs := []string{"5", "10", "10", "20", "100"}
	for i, w := range wantSeqs {
		if merged2[i].SeqID != w {
			t.Fatalf("merged2[%d].SeqID = %q, want %q (full=%+v)", i, merged2[i].SeqID, w, merged2)
		}
	}
	if merged2[1].PoolKind != endfield.PoolKindCharacter || merged2[2].PoolKind != endfield.PoolKindWeapon {
		t.Fatalf("expected deterministic tie-break (character before weapon) at seqId=10: %+v", merged2[1:3])
	}
}

func TestSyncContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"list": []any{}, "hasMore": false}})
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	client := &endfield.GachaClient{
		BaseURL:      server.URL,
		U8BaseURL:    server.URL,
		HTTPClient:   server.Client(),
		RequestDelay: 0,
	}
	_, err := client.SyncWithCredential(ctx, t.TempDir(), endfield.Credential{
		Token:    "CANCEL_TEST_TOKEN_123456",
		ServerID: "1",
		Lang:     "zh-cn",
		UID:      "10001",
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestExchangeAccountToken_EndToEndSyncAndInputs(t *testing.T) {
	const (
		sentinelAccountToken = "HG_ACC_TOK_SECRET_24CHAR"
		sentinelOAuthToken   = "HG_OAUTH_SECRET_TOKEN_XYZ+123=="
		sentinelU8Token      = "U8_EXCHANGED_SECRET_TOKEN_" +
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" +
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		expectedUID = "20086_88001"
	)

	// Verify NewGachaClient initializes ASBaseURL and BindingBaseURL to official defaults.
	defaultClient := endfield.NewGachaClient()
	if defaultClient.ASBaseURL != endfield.DefaultCNASBaseURL {
		t.Fatalf("NewGachaClient().ASBaseURL = %q, want %q", defaultClient.ASBaseURL, endfield.DefaultCNASBaseURL)
	}
	if defaultClient.BindingBaseURL != endfield.DefaultCNBindingBaseURL {
		t.Fatalf("NewGachaClient().BindingBaseURL = %q, want %q", defaultClient.BindingBaseURL, endfield.DefaultCNBindingBaseURL)
	}

	var (
		grantHits        atomic.Int32
		bindingHits      atomic.Int32
		u8TokenHits      atomic.Int32
		queryRoleHits    atomic.Int32
		omitBindingRoles atomic.Bool
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/user/oauth2/v2/grant":
			grantHits.Add(1)
			if r.Method != http.MethodPost {
				t.Errorf("grant method = %s, want POST", r.Method)
			}
			if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
				t.Errorf("grant Content-Type = %q", r.Header.Get("Content-Type"))
			}
			if strings.TrimSpace(r.Header.Get("User-Agent")) == "" {
				t.Errorf("grant missing User-Agent")
			}
			var body struct {
				Token   string `json:"token"`
				AppCode string `json:"appCode"`
				Type    int    `json:"type"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode grant body: %v", err)
			}
			if body.Token != sentinelAccountToken || body.AppCode != endfield.DefaultCNLauncherAppCode || body.Type != 1 {
				t.Errorf("unexpected grant payload: %+v", body)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 0,
				"msg":    "OK",
				"data":   map[string]any{"token": sentinelOAuthToken},
			})

		case "/account/binding/v1/binding_list":
			bindingHits.Add(1)
			if r.Method != http.MethodGet {
				t.Errorf("binding_list method = %s, want GET", r.Method)
			}
			q := r.URL.Query()
			if q.Get("token") != sentinelOAuthToken || q.Get("appCode") != endfield.DefaultCNEndfieldAppCode {
				t.Errorf("unexpected binding_list query: token=%q appCode=%q", q.Get("token"), q.Get("appCode"))
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			roles := []map[string]any{
				{"serverId": 1, "serverName": "官服", "nickName": "管理员", "roleId": 88001},
			}
			if omitBindingRoles.Load() {
				roles = nil
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 0,
				"msg":    "OK",
				"data": map[string]any{
					"list": []map[string]any{
						{
							"appCode": "arknights",
							"bindingList": []map[string]any{
								{"uid": "99999", "channelMasterId": 1, "isOfficial": true},
							},
						},
						{
							"appCode": "endfield",
							"bindingList": []map[string]any{
								{
									"uid":             "bili_12345",
									"channelMasterId": 2,
									"isOfficial":      false,
									"roles":           []map[string]any{{"serverId": "2", "roleId": "77777"}},
								},
								{
									"uid":             "20086",
									"channelMasterId": 1,
									"isOfficial":      true,
									"roles":           roles,
								},
							},
						},
					},
				},
			})

		case "/account/binding/v1/u8_token_by_uid":
			u8TokenHits.Add(1)
			if r.Method != http.MethodPost {
				t.Errorf("u8_token_by_uid method = %s, want POST", r.Method)
			}
			var body struct {
				UID   string `json:"uid"`
				Token string `json:"token"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode u8_token_by_uid body: %v", err)
			}
			if body.UID != "20086" || body.Token != sentinelOAuthToken {
				t.Errorf("unexpected u8_token_by_uid payload: %+v", body)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 0,
				"msg":    "OK",
				"data":   map[string]any{"token": sentinelU8Token},
			})

		case "/game/role/v1/query_role_list":
			queryRoleHits.Add(1)
			var body struct {
				Token    string `json:"token"`
				ServerID string `json:"serverId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Token != sentinelU8Token || body.ServerID != "1" {
				t.Errorf("unexpected query_role_list payload: %+v", body)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 0,
				"msg":    "OK",
				"data": map[string]any{
					"uid": "20086",
					"roles": []map[string]any{
						{"roleId": "88001", "serverId": "1", "nickname": "管理员", "serverName": "China"},
					},
				},
			})

		case "/api/record/char/meta":
			if r.URL.Query().Get("token") != sentinelU8Token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"tabs": []map[string]any{
						{"poolType": endfield.PoolTypeCharSpecial},
					},
				},
			})

		case "/api/record/char":
			if r.URL.Query().Get("token") != sentinelU8Token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"list": []map[string]any{
						{
							"seqId":    "501",
							"poolId":   "special_1_0_1",
							"poolName": "熔火灼痕",
							"charId":   "chr_0016_laevat",
							"charName": "莱万汀",
							"rarity":   6,
							"isNew":    true,
							"gachaTs":  "1737500001000",
						},
					},
					"hasMore": false,
				},
			})

		case "/api/record/weapon/pool":
			if r.URL.Query().Get("token") != sentinelU8Token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{"poolId": "weponbox_1_0_1", "poolName": "熔铸申领", "poolType": "special", "online": true},
				},
			})

		case "/api/record/weapon":
			if r.URL.Query().Get("token") != sentinelU8Token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"list": []map[string]any{
						{
							"seqId":      "601",
							"poolId":     "weponbox_1_0_1",
							"poolName":   "熔铸申领",
							"weaponId":   "wpn_sword_0006",
							"weaponName": "熔铸之刃",
							"weaponType": "sword",
							"rarity":     6,
							"isNew":      true,
							"gachaTs":    "1737500002000",
							"poolType":   "special",
						},
					},
					"hasMore": false,
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := &endfield.GachaClient{
		BaseURL:        server.URL,
		U8BaseURL:      server.URL,
		ASBaseURL:      server.URL,
		BindingBaseURL: server.URL,
		HTTPClient:     server.Client(),
		RequestDelay:   0,
	}

	assertNoTokenOnDisk := func(t *testing.T, dir string) {
		t.Helper()
		secrets := []string{sentinelAccountToken, sentinelOAuthToken, sentinelU8Token}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			for _, sec := range secrets {
				if bytes.Contains(raw, []byte(sec)) {
					t.Fatalf("SECURITY VIOLATION (Mode A): file %s leaked secret token", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("WalkDir(%s): %v", dir, err)
		}
	}

	// Subtest 1: Direct ExchangeAccountToken returns full u8_token Credential with numeric JSON fields decoded.
	t.Run("exchange_direct_with_numeric_fields", func(t *testing.T) {
		cred, err := client.ExchangeAccountToken(context.Background(), "  "+sentinelAccountToken+"  ")
		if err != nil {
			t.Fatalf("ExchangeAccountToken failed: %v", err)
		}
		if cred.Token != sentinelU8Token || cred.UID != "20086" || cred.RoleID != "88001" || cred.ServerID != "1" || cred.Lang != endfield.DefaultCNLang || cred.IsAccountToken {
			t.Fatalf("unexpected exchanged credential: %+v", cred)
		}
	})

	// Subtest 2: Full end-to-end chain grant -> binding_list -> u8_token_by_uid -> query_role_list -> char & weapon.
	t.Run("sync_with_account_token_full_chain", func(t *testing.T) {
		grantHits.Store(0)
		bindingHits.Store(0)
		u8TokenHits.Store(0)
		queryRoleHits.Store(0)
		omitBindingRoles.Store(true)
		defer omitBindingRoles.Store(false)

		dataDir := t.TempDir()
		var events []model.SyncProgress
		summary, err := client.SyncWithAccountToken(context.Background(), dataDir, sentinelAccountToken, func(p model.SyncProgress) {
			events = append(events, p)
		})
		if err != nil {
			t.Fatalf("SyncWithAccountToken failed: %v", err)
		}
		if grantHits.Load() != 1 || bindingHits.Load() != 1 || u8TokenHits.Load() != 1 || queryRoleHits.Load() != 1 {
			t.Fatalf("expected 1 hit each for grant/binding/u8_token/query_role_list, got %d/%d/%d/%d",
				grantHits.Load(), bindingHits.Load(), u8TokenHits.Load(), queryRoleHits.Load())
		}
		if summary.UID != expectedUID || summary.Total != 2 {
			t.Fatalf("unexpected summary: UID=%q Total=%d", summary.UID, summary.Total)
		}
		sawAuthStage := false
		for _, ev := range events {
			if ev.Stage == "auth" && ev.Message == "正在换取终末地寻访查询凭证..." {
				sawAuthStage = true
			}
			for _, sec := range []string{sentinelAccountToken, sentinelOAuthToken, sentinelU8Token} {
				if strings.Contains(ev.Message, sec) || strings.Contains(ev.Error, sec) {
					t.Fatalf("SECURITY VIOLATION: SyncProgress leaked secret token: %+v", ev)
				}
			}
		}
		if !sawAuthStage {
			t.Fatalf("expected Stage='auth' progress event, got %+v", events)
		}
		assertNoTokenOnDisk(t, dataDir)
	})

	// Subtest 3: SyncWithInput with account/info/hg JSON triggers 3-step exchange automatically.
	t.Run("sync_with_input_account_info_hg_json", func(t *testing.T) {
		grantHits.Store(0)
		bindingHits.Store(0)
		u8TokenHits.Store(0)

		dataDir := t.TempDir()
		rawJSON := fmt.Sprintf(`{"code":0,"data":{"content":%q}}`, sentinelAccountToken)
		summary, err := client.SyncWithInput(context.Background(), dataDir, rawJSON, nil)
		if err != nil {
			t.Fatalf("SyncWithInput(account/info/hg JSON) failed: %v", err)
		}
		if grantHits.Load() != 1 || bindingHits.Load() != 1 || u8TokenHits.Load() != 1 {
			t.Fatalf("expected 3-step exchange to run once, got %d/%d/%d", grantHits.Load(), bindingHits.Load(), u8TokenHits.Load())
		}
		if summary.UID != expectedUID || summary.Total != 2 {
			t.Fatalf("unexpected summary: UID=%q Total=%d", summary.UID, summary.Total)
		}
		assertNoTokenOnDisk(t, dataDir)
	})

	// Subtest 4: SyncWithInput with raw short account token triggers 3-step exchange automatically.
	t.Run("sync_with_input_raw_short_account_token", func(t *testing.T) {
		grantHits.Store(0)
		bindingHits.Store(0)
		u8TokenHits.Store(0)

		dataDir := t.TempDir()
		summary, err := client.SyncWithInput(context.Background(), dataDir, sentinelAccountToken, nil)
		if err != nil {
			t.Fatalf("SyncWithInput(raw short token) failed: %v", err)
		}
		if grantHits.Load() != 1 || bindingHits.Load() != 1 || u8TokenHits.Load() != 1 {
			t.Fatalf("expected 3-step exchange to run once, got %d/%d/%d", grantHits.Load(), bindingHits.Load(), u8TokenHits.Load())
		}
		if summary.UID != expectedUID || summary.Total != 2 {
			t.Fatalf("unexpected summary: UID=%q Total=%d", summary.UID, summary.Total)
		}
		assertNoTokenOnDisk(t, dataDir)
	})
}

func TestExchangeAccountToken_ErrorsAndNoTokenLeak(t *testing.T) {
	const (
		sentinelAccountToken = "SECRET_ACC_ERR_TOKEN_999"
		sentinelOAuthToken   = "SECRET_OAUTH_ERR_TOKEN_888"
	)

	assertNoSecretInErr := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("expected error, got nil")
		}
		msg := err.Error()
		for _, sec := range []string{sentinelAccountToken, sentinelOAuthToken} {
			if strings.Contains(msg, sec) {
				t.Fatalf("SECURITY VIOLATION: error leaked secret %q: %s", sec, msg)
			}
		}
	}

	// Verify exact exported method signature on *Game and empty token rejection.
	t.Run("game_sync_empty_account_token_rejected", func(t *testing.T) {
		var syncFn func(context.Context, string, string, func(model.SyncProgress)) (model.GachaSummary, error) = endfield.New().SyncGachaWithAccountToken
		dataDir := t.TempDir()
		_, err := syncFn(context.Background(), dataDir, "   ", nil)
		assertNoSecretInErr(t, err)
	})

	t.Run("grant_invalid_status_no_leak", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 3,
				"msg":    "invalid token: " + sentinelAccountToken,
				"data":   nil,
			})
		}))
		defer srv.Close()

		client := &endfield.GachaClient{
			ASBaseURL:      srv.URL,
			BindingBaseURL: srv.URL,
			HTTPClient:     srv.Client(),
		}
		_, err := client.ExchangeAccountToken(context.Background(), sentinelAccountToken)
		assertNoSecretInErr(t, err)
	})

	t.Run("binding_list_no_endfield_binding", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/user/oauth2/v2/grant":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 0,
					"data":   map[string]any{"token": sentinelOAuthToken},
				})
			case "/account/binding/v1/binding_list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 0,
					"data": map[string]any{
						"list": []map[string]any{
							{"appCode": "endfield", "bindingList": []any{}},
						},
					},
				})
			}
		}))
		defer srv.Close()

		client := &endfield.GachaClient{
			ASBaseURL:      srv.URL,
			BindingBaseURL: srv.URL,
			HTTPClient:     srv.Client(),
		}
		_, err := client.ExchangeAccountToken(context.Background(), sentinelAccountToken)
		assertNoSecretInErr(t, err)
		if !strings.Contains(err.Error(), "该鹰角账号下未找到终末地国服角色绑定信息") {
			t.Fatalf("unexpected error message: %v", err)
		}
	})

	t.Run("u8_token_by_uid_error_no_leak_and_no_disk_write", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/user/oauth2/v2/grant":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 0,
					"data":   map[string]any{"token": sentinelOAuthToken},
				})
			case "/account/binding/v1/binding_list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 0,
					"data": map[string]any{
						"list": []map[string]any{
							{
								"appCode": "endfield",
								"bindingList": []map[string]any{
									{"uid": "20086", "channelMasterId": "1", "isOfficial": false},
								},
							},
						},
					},
				})
			case "/account/binding/v1/u8_token_by_uid":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 1002,
					"msg":    "oauth expired: " + sentinelOAuthToken,
					"data":   nil,
				})
			}
		}))
		defer srv.Close()

		dataDir := t.TempDir()
		client := &endfield.GachaClient{
			BaseURL:        srv.URL,
			U8BaseURL:      srv.URL,
			ASBaseURL:      srv.URL,
			BindingBaseURL: srv.URL,
			HTTPClient:     srv.Client(),
			RequestDelay:   0,
		}
		_, err := client.SyncWithAccountToken(context.Background(), dataDir, sentinelAccountToken, nil)
		assertNoSecretInErr(t, err)

		// Verify no files containing any token were written under dataDir.
		entries, readErr := os.ReadDir(dataDir)
		if readErr != nil {
			t.Fatalf("ReadDir: %v", readErr)
		}
		if len(entries) != 0 {
			t.Fatalf("expected empty dataDir on auth failure, found %d entries", len(entries))
		}
	})

	t.Run("binding_list_network_error_strips_query_token", func(t *testing.T) {
		closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := closedSrv.URL
		closedSrv.Close()

		grantSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 0,
				"data":   map[string]any{"token": sentinelOAuthToken},
			})
		}))
		defer grantSrv.Close()

		client := &endfield.GachaClient{
			ASBaseURL:      grantSrv.URL,
			BindingBaseURL: closedURL,
			HTTPClient:     grantSrv.Client(),
		}
		_, err := client.ExchangeAccountToken(context.Background(), sentinelAccountToken)
		assertNoSecretInErr(t, err)
	})
}

func findPool(t *testing.T, pools []model.PoolSummary, key string) model.PoolSummary {
	t.Helper()
	for _, p := range pools {
		if p.PoolKey == key {
			return p
		}
	}
	t.Fatalf("pool %q not found in %+v", key, pools)
	return model.PoolSummary{}
}
