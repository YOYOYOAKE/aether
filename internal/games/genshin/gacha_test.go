//go:build windows

package genshin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"aether/internal/gachastore"
	"aether/internal/games"
	"aether/internal/games/genshin"
	"aether/internal/model"
)

func TestGameImplementsGachaProvider(t *testing.T) {
	var _ games.GachaProvider = genshin.New()

	emptyDir := t.TempDir()
	summary, err := genshin.New().GachaSummary(emptyDir)
	if err != nil {
		t.Fatalf("GachaSummary on empty dir failed: %v", err)
	}
	if summary.Game != genshin.GameID || summary.Total != 0 || len(summary.Pools) != 5 {
		t.Fatalf("unexpected empty summary: %+v", summary)
	}
}

func TestExtractAuthURL_HighestSemverAndLatestMatch(t *testing.T) {
	gameDir := t.TempDir()

	// Create three versioned webCaches dirs to verify numeric semver ordering (2.28.0.0 > 2.4.0.0 > 2.19.1.0).
	oldDir := filepath.Join(gameDir, genshin.DataDirName, "webCaches", "2.4.0.0", "Cache", "Cache_Data")
	midDir := filepath.Join(gameDir, genshin.DataDirName, "webCaches", "2.19.1.0", "Cache", "Cache_Data")
	newDir := filepath.Join(gameDir, genshin.DataDirName, "webCaches", "2.28.0.0", "Cache", "Cache_Data")
	for _, d := range []string{oldDir, midDir, newDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("MkdirAll %s: %v", d, err)
		}
	}

	// Put a stale URL in 2.4.0.0 and 2.19.1.0 with older mtimes.
	baseTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	staleBytes := []byte("\x00\x01https://public-operation-hk4e.mihoyo.com/gacha_info/api/getGachaLog?authkey_ver=1&sign_type=2&auth_appid=webview_gacha&authkey=STALE_OLD&game_biz=hk4e_cn\x00")
	oldData2 := filepath.Join(oldDir, "data_2")
	midData2 := filepath.Join(midDir, "data_2")
	if err := os.WriteFile(oldData2, staleBytes, 0o644); err != nil {
		t.Fatalf("WriteFile old data_2: %v", err)
	}
	if err := os.Chtimes(oldData2, baseTime, baseTime); err != nil {
		t.Fatalf("Chtimes old data_2: %v", err)
	}
	if err := os.WriteFile(midData2, staleBytes, 0o644); err != nil {
		t.Fatalf("WriteFile mid data_2: %v", err)
	}
	if err := os.Chtimes(midData2, baseTime.Add(time.Minute), baseTime.Add(time.Minute)); err != nil {
		t.Fatalf("Chtimes mid data_2: %v", err)
	}

	// Build a binary data_2 with multiple embedded URLs:
	// 1. Legacy hk4e-api URL
	// 2. Newer public-operation URL without authkey (must be ignored)
	// 3. Latest CN official URL with pagination params and fragment that must be cleaned
	var buf bytes.Buffer
	buf.Write([]byte{0x00, 0xFF, 0x10, 0x20})
	buf.WriteString("1/0/https://hk4e-api.mihoyo.com/event/gacha_info/api/getGachaLog?authkey_ver=1&sign_type=2&auth_appid=webview_gacha&authkey=OLDER_KEY&gacha_type=301&page=1&size=20&end_id=0&game_biz=hk4e_cn")
	buf.WriteByte(0x00)
	buf.Write([]byte{0xDE, 0xAD, 0xBE, 0xEF})
	buf.WriteString("https://public-operation-hk4e.mihoyo.com/gacha_info/api/getGachaLog?authkey_ver=1&sign_type=2&auth_appid=webview_gacha&game_biz=hk4e_cn")
	buf.WriteByte(0x00)
	buf.WriteString("1/0/https://public-operation-hk4e.mihoyo.com/gacha_info/api/getGachaLog?authkey_ver=1&sign_type=2&auth_appid=webview_gacha&authkey=LATEST%2BKEY%3D%3D&lang=zh-cn&game_biz=hk4e_cn&gacha_type=301&page=2&size=20&end_id=12345#/log")
	buf.WriteByte(0x00)
	buf.Write([]byte("trailing-binary-garbage\x00"))

	latestData2 := filepath.Join(newDir, "data_2")
	if err := os.WriteFile(latestData2, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile latest data_2: %v", err)
	}
	if err := os.Chtimes(latestData2, baseTime.Add(2*time.Minute), baseTime.Add(2*time.Minute)); err != nil {
		t.Fatalf("Chtimes latest data_2: %v", err)
	}

	// Hold latest data_2 open with DELETE+WRITE access and full share flags (simulating Chromium/ZFGameBrowser lock).
	p16, err := windows.UTF16PtrFromString(latestData2)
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
	gotURL, err := genshin.ExtractAuthURL(gameDir)
	_ = windows.CloseHandle(lockHandle)
	if err != nil {
		t.Fatalf("ExtractAuthURL failed while data_2 held open: %v", err)
	}

	parsed, err := url.Parse(gotURL)
	if err != nil {
		t.Fatalf("url.Parse(%q) failed: %v", gotURL, err)
	}
	if parsed.Scheme != "https" || parsed.Host != "public-operation-hk4e.mihoyo.com" || parsed.Path != "/gacha_info/api/getGachaLog" {
		t.Fatalf("unexpected endpoint: %s", gotURL)
	}
	if parsed.Fragment != "" {
		t.Fatalf("expected fragment stripped, got %q", parsed.Fragment)
	}
	q := parsed.Query()
	if q.Get("authkey") != "LATEST+KEY==" {
		t.Fatalf("authkey = %q, want LATEST+KEY==", q.Get("authkey"))
	}
	for _, stripped := range []string{"gacha_type", "page", "size", "end_id"} {
		if q.Has(stripped) {
			t.Fatalf("expected pagination param %q to be stripped from %s", stripped, gotURL)
		}
	}

	// Verify source data_2 file is NOT locked after ExtractAuthURL returns (can be overwritten/removed).
	if err := os.Remove(latestData2); err != nil {
		t.Fatalf("expected source data_2 to be unlocked and removable, got: %v", err)
	}

	// Also verify webstatic.mihoyo.com webview cache URLs are normalized to the CN API endpoint.
	webstaticData := []byte("\x00https://webstatic.mihoyo.com/hk4e/event/e20190909gacha-v3/index.html?win_mode=fullscreen&authkey_ver=1&sign_type=2&auth_appid=webview_gacha&authkey=WEBSTATIC_KEY%3D&lang=zh-cn&game_biz=hk4e_cn#/log\x00")
	if err := os.WriteFile(latestData2, webstaticData, 0o644); err != nil {
		t.Fatalf("WriteFile webstatic data_2: %v", err)
	}
	gotWebstaticURL, err := genshin.ExtractAuthURL(gameDir)
	if err != nil {
		t.Fatalf("ExtractAuthURL(webstatic) failed: %v", err)
	}
	parsedWeb, err := url.Parse(gotWebstaticURL)
	if err != nil {
		t.Fatalf("url.Parse(%q) failed: %v", gotWebstaticURL, err)
	}
	if parsedWeb.Host != "public-operation-hk4e.mihoyo.com" || parsedWeb.Path != "/gacha_info/api/getGachaLog" || parsedWeb.Query().Get("authkey") != "WEBSTATIC_KEY=" {
		t.Fatalf("unexpected normalized webstatic URL: %s", gotWebstaticURL)
	}

	// Verify newest ModTime wins even when a lower-version folder has a more recent write.
	newerMtime := baseTime.Add(10 * time.Minute)
	if err := os.Chtimes(latestData2, baseTime.Add(2*time.Minute), baseTime.Add(2*time.Minute)); err != nil {
		t.Fatalf("Chtimes latest data_2: %v", err)
	}
	if err := os.Chtimes(oldData2, newerMtime, newerMtime); err != nil {
		t.Fatalf("Chtimes old data_2 newer: %v", err)
	}
	gotNewestMtimeURL, err := genshin.ExtractAuthURL(gameDir)
	if err != nil {
		t.Fatalf("ExtractAuthURL(newest mtime) failed: %v", err)
	}
	if !strings.Contains(gotNewestMtimeURL, "authkey=STALE_OLD") {
		t.Fatalf("expected newest-mtime data_2 (2.4.0.0) to win, got %s", gotNewestMtimeURL)
	}
}

func TestSyncGachaWithClient_MultiPageRateLimitAndIncrementalAppend(t *testing.T) {
	dataDir := t.TempDir()
	const uid = "100000001"

	// Prepare 25 records in pool 301 (newest-first as returned by miHoYo API: IDs 1025 down to 1001).
	// Include gacha_type=400 mixed into pool 301 query results to mirror real miHoYo API behavior.
	type mockItem struct {
		UID       string `json:"uid"`
		GachaType string `json:"gacha_type"`
		ItemID    string `json:"item_id"`
		Count     string `json:"count"`
		Time      string `json:"time"`
		Name      string `json:"name"`
		Lang      string `json:"lang"`
		ItemType  string `json:"item_type"`
		RankType  string `json:"rank_type"`
		ID        string `json:"id"`
	}

	buildPool301 := func(maxID int) []mockItem {
		var list []mockItem
		for id := maxID; id >= 1001; id-- {
			gt := "301"
			if id%5 == 0 {
				gt = "400"
			}
			rank := "3"
			name := fmt.Sprintf("三星武器-%d", id)
			itemType := "武器"
			if id == 1010 || id == 1025 || id == 1028 {
				rank = "5"
				name = fmt.Sprintf("五星角色-%d", id)
				itemType = "角色"
			}
			list = append(list, mockItem{
				UID:       uid,
				GachaType: gt,
				ItemID:    "",
				Count:     "1",
				Time:      fmt.Sprintf("2025-01-01 00:00:%02d", id%60),
				Name:      name,
				Lang:      "zh-cn",
				ItemType:  itemType,
				RankType:  rank,
				ID:        strconv.Itoa(id),
			})
		}
		return list
	}

	pool301Data := buildPool301(1025)
	// Use earlier monotonic IDs (901, 902) for weapon pool so new character pulls (1026..1028)
	// strictly exceed maxExistingID (1025), matching miHoYo's real global monotonic IDs and
	// exercising the O(new) AppendJSONL fast path on incremental sync.
	pool302Data := []mockItem{
		{
			UID: uid, GachaType: "302", Count: "1", Time: "2024-12-31 10:00:00",
			Name: "雾切之回光", Lang: "zh-cn", ItemType: "武器", RankType: "5", ID: "902",
		},
		{
			UID: uid, GachaType: "302", Count: "1", Time: "2024-12-31 09:59:00",
			Name: "黎明神剑", Lang: "zh-cn", ItemType: "武器", RankType: "3", ID: "901",
		},
	}

	var (
		injectRateLimitOnce atomic.Bool
		rateLimitHits       atomic.Int32
		pool301Requests     atomic.Int32
		returnExpired       atomic.Bool
	)
	injectRateLimitOnce.Store(true)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if returnExpired.Load() {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": -101,
				"message": "authkey timeout",
				"data":    nil,
			})
			return
		}

		q := r.URL.Query()
		gachaType := q.Get("gacha_type")
		endID := q.Get("end_id")
		size, _ := strconv.Atoi(q.Get("size"))
		if size <= 0 {
			size = 20
		}

		// Simulate a transient -110 rate-limit on the second page of pool 301.
		if gachaType == "301" && endID != "" && endID != "0" && injectRateLimitOnce.CompareAndSwap(true, false) {
			rateLimitHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": -110,
				"message": "visit too frequently",
				"data":    nil,
			})
			return
		}

		var source []mockItem
		switch gachaType {
		case "301":
			pool301Requests.Add(1)
			source = pool301Data
		case "302":
			source = pool302Data
		default:
			source = nil
		}

		startIdx := 0
		if endID != "" && endID != "0" {
			startIdx = len(source)
			for i, item := range source {
				if item.ID == endID {
					startIdx = i + 1
					break
				}
			}
		}
		endIdx := startIdx + size
		if endIdx > len(source) {
			endIdx = len(source)
		}
		pageSlice := []mockItem{}
		if startIdx < len(source) {
			pageSlice = source[startIdx:endIdx]
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"retcode": 0,
			"message": "OK",
			"data": map[string]any{
				"page":   q.Get("page"),
				"size":   strconv.Itoa(size),
				"total":  "0",
				"list":   pageSlice,
				"region": "cn_gf01",
			},
		})
	}))
	defer server.Close()

	authURL := server.URL + "/gacha_info/api/getGachaLog?authkey_ver=1&sign_type=2&auth_appid=webview_gacha&authkey=TESTKEY&lang=zh-cn&game_biz=hk4e_cn"

	var progressEvents []model.SyncProgress
	summary1, err := genshin.SyncGachaWithClient(context.Background(), dataDir, authURL, server.Client(), 0, func(p model.SyncProgress) {
		progressEvents = append(progressEvents, p)
	})
	if err != nil {
		t.Fatalf("first SyncGachaWithClient failed: %v", err)
	}
	if rateLimitHits.Load() != 1 {
		t.Fatalf("expected 1 -110 rate limit retry, got %d", rateLimitHits.Load())
	}
	if pool301Requests.Load() != 2 {
		t.Fatalf("expected 2 pages fetched for 25 records in pool 301, got %d", pool301Requests.Load())
	}
	if summary1.UID != uid || summary1.Total != 27 {
		t.Fatalf("unexpected first summary: uid=%q total=%d", summary1.UID, summary1.Total)
	}
	if len(progressEvents) == 0 || !progressEvents[len(progressEvents)-1].Done {
		t.Fatalf("expected final progress event with Done=true, got %+v", progressEvents)
	}

	// Record exact file bytes before second sync to verify true JSONL append behavior.
	jsonlPath := gachastore.FilePath(dataDir, genshin.GameID, uid)
	bytesBefore, err := os.ReadFile(jsonlPath)
	if err != nil {
		t.Fatalf("ReadFile %s: %v", jsonlPath, err)
	}

	// Add 3 brand-new pulls to pool 301 (IDs 1026, 1027, 1028) and reset request counter.
	// Second sync should hit existing ID 1025 on page 1 and stop early (only 1 request for pool 301!).
	pool301Data = buildPool301(1028)
	pool301Requests.Store(0)

	summary2, err := genshin.SyncGachaWithClient(context.Background(), dataDir, authURL, server.Client(), 0, nil)
	if err != nil {
		t.Fatalf("second incremental SyncGachaWithClient failed: %v", err)
	}
	if pool301Requests.Load() != 1 {
		t.Fatalf("expected incremental sync to stop on page 1 for pool 301, got %d requests", pool301Requests.Load())
	}
	if summary2.Total != 30 {
		t.Fatalf("expected total 30 after incremental sync, got %d", summary2.Total)
	}

	bytesAfter, err := os.ReadFile(jsonlPath)
	if err != nil {
		t.Fatalf("ReadFile after second sync: %v", err)
	}
	if len(bytesAfter) <= len(bytesBefore) || !bytes.HasPrefix(bytesAfter, bytesBefore) {
		t.Fatalf("expected second sync to append new JSONL lines cleanly after existing bytes (before=%d after=%d)", len(bytesBefore), len(bytesAfter))
	}
	appendedLines := strings.Split(strings.TrimSpace(string(bytesAfter[len(bytesBefore):])), "\n")
	if len(appendedLines) != 3 {
		t.Fatalf("expected 3 appended JSONL lines, got %d", len(appendedLines))
	}

	// Verify -101 authkey expired error returns the clear Chinese message.
	returnExpired.Store(true)
	_, err = genshin.SyncGachaWithClient(context.Background(), dataDir, authURL, server.Client(), 0, nil)
	if err == nil {
		t.Fatalf("expected error on retcode -101, got nil")
	}
	if !errors.Is(err, genshin.ErrAuthKeyExpired) || !strings.Contains(err.Error(), "抽卡链接已过期，请重新在游戏内打开祈愿历史记录") {
		t.Fatalf("unexpected -101 error: %v", err)
	}
}

func TestUIGFImportExportRoundTripAndOutOfOrderMerge(t *testing.T) {
	dataDir := t.TempDir()
	const uid = "100000002"

	// Seed local JSONL with newer records first (IDs 200 and 201).
	initial := []genshin.Record{
		{
			UIGFGachaType: "301", GachaType: "301", Count: "1", Time: "2025-02-01 12:00:00",
			Name: "芙宁娜", ItemType: "角色", RankType: "5", ID: "200",
		},
		{
			UIGFGachaType: "301", GachaType: "400", Count: "1", Time: "2025-02-01 12:00:01",
			Name: "弹弓", ItemType: "武器", RankType: "3", ID: "201",
		},
	}
	storePath := gachastore.FilePath(dataDir, genshin.GameID, uid)
	if err := gachastore.AppendJSONL(storePath, initial); err != nil {
		t.Fatalf("seed AppendJSONL: %v", err)
	}

	// Verify MergeRecords marks append-only vs rewrite accurately.
	mergedAppend, appended, needsRewrite := genshin.MergeRecords(initial, []genshin.Record{
		{GachaType: "400", Count: "1", Time: "2025-02-01 12:00:02", Name: "行秋", ItemType: "角色", RankType: "4", ID: "202"},
	})
	if needsRewrite || len(appended) != 1 || len(mergedAppend) != 3 || appended[0].UIGFGachaType != "301" {
		t.Fatalf("expected O(new) append merge, got needsRewrite=%v len(appended)=%d len(merged)=%d", needsRewrite, len(appended), len(mergedAppend))
	}

	// Import a UIGF v4.2 file with string export_timestamp, numeric uid (compatibility),
	// one overlapping duplicate (ID 200), and older historical records (IDs 100, 150) out of order.
	uigfPayload := `{
		"info": {
			"export_timestamp": "1740000000",
			"export_app": "Starward",
			"export_app_version": "0.14.0",
			"version": "v4.2"
		},
		"hk4e": [
			{
				"uid": 100000002,
				"timezone": 8,
				"lang": "zh-cn",
				"list": [
					{
						"uigf_gacha_type": "301",
						"gacha_type": "301",
						"item_id": "",
						"count": "1",
						"time": "2024-12-01 10:00:00",
						"name": "刻晴",
						"item_type": "角色",
						"rank_type": "5",
						"id": "150"
					},
					{
						"uigf_gacha_type": "400",
						"gacha_type": "400",
						"item_id": "",
						"count": "1",
						"time": "2024-11-01 10:00:00",
						"name": "冷刃",
						"item_type": "武器",
						"rank_type": "3",
						"id": "100"
					},
					{
						"uigf_gacha_type": "301",
						"gacha_type": "301",
						"item_id": "",
						"count": "1",
						"time": "2025-02-01 12:00:00",
						"name": "芙宁娜",
						"item_type": "角色",
						"rank_type": "5",
						"id": "200"
					}
				]
			}
		]
	}`

	importPath := filepath.Join(t.TempDir(), "import_v42.json")
	if err := os.WriteFile(importPath, []byte(uigfPayload), 0o644); err != nil {
		t.Fatalf("WriteFile import_v42.json: %v", err)
	}

	summary, err := genshin.ImportUIGFFile(dataDir, importPath)
	if err != nil {
		t.Fatalf("ImportUIGFFile failed: %v", err)
	}
	if summary.UID != uid || summary.Total != 4 {
		t.Fatalf("unexpected summary after import: uid=%q total=%d", summary.UID, summary.Total)
	}

	// Verify local JSONL was rewritten in ascending ID order with deduplication and normalized uigf_gacha_type.
	stored, err := gachastore.ReadJSONL[genshin.Record](storePath)
	if err != nil {
		t.Fatalf("ReadJSONL failed: %v", err)
	}
	wantIDs := []string{"100", "150", "200", "201"}
	if len(stored) != len(wantIDs) {
		t.Fatalf("stored len = %d, want %d", len(stored), len(wantIDs))
	}
	for i, wantID := range wantIDs {
		if stored[i].ID != wantID {
			t.Fatalf("stored[%d].ID = %q, want %q", i, stored[i].ID, wantID)
		}
		if stored[i].UIGFGachaType != "301" {
			t.Fatalf("stored[%d].UIGFGachaType = %q, want 301", i, stored[i].UIGFGachaType)
		}
	}

	// Export back to UIGF v4.2 and parse again to verify round-trip fidelity.
	exportPath := filepath.Join(t.TempDir(), "export_v42.json")
	if err := genshin.ExportUIGFFile(dataDir, uid, exportPath); err != nil {
		t.Fatalf("ExportUIGFFile failed: %v", err)
	}
	exportedBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("ReadFile exported UIGF: %v", err)
	}
	doc, err := genshin.ParseUIGF(exportedBytes)
	if err != nil {
		t.Fatalf("ParseUIGF on exported file failed: %v", err)
	}
	if doc.Info.Version != "v4.2" || doc.Info.ExportApp != "Aether" || doc.Info.ExportAppVersion != "0.1.0" || doc.Info.ExportTimestamp <= 0 {
		t.Fatalf("unexpected exported UIGF info: %+v", doc.Info)
	}
	if len(doc.HK4E) != 1 || doc.HK4E[0].UID != uid || len(doc.HK4E[0].List) != 4 {
		t.Fatalf("unexpected exported UIGF hk4e: %+v", doc.HK4E)
	}

	// Verify unsupported UIGF v3.0 documents are rejected cleanly.
	if _, err := genshin.ParseUIGF([]byte(`{"info":{"version":"v3.0"},"list":[]}`)); err == nil {
		t.Fatalf("expected ParseUIGF to reject v3.0 document")
	}
}

func TestGachaSummary_SharedPity301And400(t *testing.T) {
	dataDir := t.TempDir()
	const uid = "100000003"

	// Interleave pulls between gacha_type 301 and 400:
	// Pull 1 (301, 3*) -> pity 1
	// Pull 2 (400, 4*) -> pity 2
	// Pull 3 (400, 5* 纳西妲) -> 5* at pity 3 (resets to 0)
	// Pull 4 (301, 3*) -> pity 1
	// Pull 5 (400, 3*) -> pity 2
	// Pull 6 (301, 3*) -> pity 3
	// Pull 7 (400, 3*) -> pity 4
	// Pull 8 (301, 5* 芙宁娜) -> 5* at pity 5 (resets to 0)
	// Pull 9 (400, 3*) -> current pity 1
	// Pull 10 (301, 4*) -> current pity 2
	records := []genshin.Record{
		{UIGFGachaType: "301", GachaType: "301", Count: "1", Time: "2025-01-01 00:00:01", Name: "冷刃", ItemType: "武器", RankType: "3", ID: "1"},
		{UIGFGachaType: "301", GachaType: "400", Count: "1", Time: "2025-01-01 00:00:02", Name: "班尼特", ItemType: "角色", RankType: "4", ID: "2"},
		{UIGFGachaType: "301", GachaType: "400", Count: "1", Time: "2025-01-01 00:00:03", Name: "纳西妲", ItemType: "角色", RankType: "5", ID: "3"},
		{UIGFGachaType: "301", GachaType: "301", Count: "1", Time: "2025-01-01 00:00:04", Name: "黑缨枪", ItemType: "武器", RankType: "3", ID: "4"},
		{UIGFGachaType: "301", GachaType: "400", Count: "1", Time: "2025-01-01 00:00:05", Name: "弹弓", ItemType: "武器", RankType: "3", ID: "5"},
		{UIGFGachaType: "301", GachaType: "301", Count: "1", Time: "2025-01-01 00:00:06", Name: "魔导绪论", ItemType: "武器", RankType: "3", ID: "6"},
		{UIGFGachaType: "301", GachaType: "400", Count: "1", Time: "2025-01-01 00:00:07", Name: "讨龙英杰谭", ItemType: "武器", RankType: "3", ID: "7"},
		{UIGFGachaType: "301", GachaType: "301", Count: "1", Time: "2025-01-01 00:00:08", Name: "芙宁娜", ItemType: "角色", RankType: "5", ID: "8"},
		{UIGFGachaType: "301", GachaType: "400", Count: "1", Time: "2025-01-01 00:00:09", Name: "飞天御剑", ItemType: "武器", RankType: "3", ID: "9"},
		{UIGFGachaType: "301", GachaType: "301", Count: "1", Time: "2025-01-01 00:00:10", Name: "香菱", ItemType: "角色", RankType: "4", ID: "10"},
		// Also include one Weapon pool pull to verify MaxPity = 80 and pool isolation.
		{UIGFGachaType: "302", GachaType: "302", Count: "1", Time: "2025-01-01 00:01:00", Name: "护摩之杖", ItemType: "武器", RankType: "5", ID: "11"},
	}

	if err := gachastore.AppendJSONL(gachastore.FilePath(dataDir, genshin.GameID, uid), records); err != nil {
		t.Fatalf("AppendJSONL: %v", err)
	}
	if err := gachastore.UpsertUIDMeta(dataDir, genshin.GameID, gachastore.UIDMeta{
		UID:       uid,
		Timezone:  8,
		Lang:      "zh-cn",
		UpdatedAt: "2025-01-01T00:02:00Z",
	}); err != nil {
		t.Fatalf("UpsertUIDMeta: %v", err)
	}

	summary, err := genshin.GachaSummaryForUID(dataDir, uid)
	if err != nil {
		t.Fatalf("GachaSummaryForUID failed: %v", err)
	}
	if summary.Total != 11 {
		t.Fatalf("summary.Total = %d, want 11", summary.Total)
	}

	poolMap := make(map[string]model.PoolSummary, len(summary.Pools))
	for _, p := range summary.Pools {
		poolMap[p.PoolKey] = p
	}

	charPool := poolMap["301"]
	if charPool.Total != 10 {
		t.Fatalf("charPool.Total = %d, want 10", charPool.Total)
	}
	if charPool.MaxPity != 90 {
		t.Fatalf("charPool.MaxPity = %d, want 90", charPool.MaxPity)
	}
	if charPool.CurrentPity != 2 {
		t.Fatalf("charPool.CurrentPity = %d, want 2 (shared across 301 & 400)", charPool.CurrentPity)
	}
	if charPool.FiveStarCount != 2 {
		t.Fatalf("charPool.FiveStarCount = %d, want 2", charPool.FiveStarCount)
	}
	if charPool.AvgFiveStar != 4.0 {
		t.Fatalf("charPool.AvgFiveStar = %v, want 4.0 ((3+5)/2)", charPool.AvgFiveStar)
	}
	if len(charPool.Items) != 2 {
		t.Fatalf("len(charPool.Items) = %d, want 2", len(charPool.Items))
	}
	// Newest-first highlight order: 芙宁娜 (pity 5, pool 301), then 纳西妲 (pity 3, pool 400).
	if charPool.Items[0].Name != "芙宁娜" || charPool.Items[0].Pity != 5 || charPool.Items[0].Pool != "301" {
		t.Fatalf("charPool.Items[0] = %+v, want 芙宁娜 pity=5 pool=301", charPool.Items[0])
	}
	if charPool.Items[1].Name != "纳西妲" || charPool.Items[1].Pity != 3 || charPool.Items[1].Pool != "400" {
		t.Fatalf("charPool.Items[1] = %+v, want 纳西妲 pity=3 pool=400", charPool.Items[1])
	}

	weaponPool := poolMap["302"]
	if weaponPool.MaxPity != 80 || weaponPool.Total != 1 || weaponPool.CurrentPity != 0 || weaponPool.FiveStarCount != 1 {
		t.Fatalf("unexpected weaponPool: %+v", weaponPool)
	}
	if poolMap["200"].MaxPity != 90 || poolMap["500"].MaxPity != 90 || poolMap["100"].MaxPity != 20 {
		t.Fatalf("unexpected MaxPity for 200/500/100: %d/%d/%d", poolMap["200"].MaxPity, poolMap["500"].MaxPity, poolMap["100"].MaxPity)
	}
}
