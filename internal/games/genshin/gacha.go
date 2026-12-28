//go:build windows

package genshin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"aether/internal/gachastore"
	"aether/internal/model"
	"aether/internal/win32"
)

const (
	// DefaultCNGachaEndpoint is the canonical Genshin Impact CN official gacha API endpoint.
	DefaultCNGachaEndpoint = "https://public-operation-hk4e.mihoyo.com/gacha_info/api/getGachaLog"
	// DefaultRequestDelay is the polite delay between consecutive miHoYo gacha log requests.
	DefaultRequestDelay = 350 * time.Millisecond

	defaultPageSize = 20
	maxRateRetries  = 5
)

// ErrAuthKeyExpired is returned when miHoYo responds with retcode -101 (authkey timeout).
var ErrAuthKeyExpired = errors.New("抽卡链接已过期，请重新在游戏内打开祈愿历史记录")

type poolSpec struct {
	Key     string
	Name    string
	MaxPity int
}

// cnPools defines the canonical Genshin Impact CN official wish pools to query and summarize.
// Querying gacha_type=301 returns both 301 (Character Event Wish) and 400 (Character Event Wish-2).
var cnPools = []poolSpec{
	{Key: "301", Name: "角色活动祈愿", MaxPity: 90},
	{Key: "302", Name: "武器活动祈愿", MaxPity: 80},
	{Key: "200", Name: "常驻祈愿", MaxPity: 90},
	{Key: "500", Name: "集录祈愿", MaxPity: 90},
	{Key: "100", Name: "新手祈愿", MaxPity: 20},
}

var cnAuthURLPrefixes = [][]byte{
	[]byte("https://public-operation-hk4e.mihoyo.com/gacha_info/api/getGachaLog"),
	[]byte("https://hk4e-api.mihoyo.com/event/gacha_info/api/getGachaLog"),
	[]byte("https://webstatic.mihoyo.com/hk4e/event/e20190909gacha"),
}

// ExtractAuthURL locates the latest Genshin Impact CN official webCache data_2 file under gameDir,
// reads it with shared-access flags so a running game holding DELETE/WRITE access never causes
// sharing violations, and extracts the most recent CN official gacha API URL containing authkey=.
func ExtractAuthURL(gameDir string) (string, error) {
	if strings.TrimSpace(gameDir) == "" {
		return "", fmt.Errorf("未配置原神游戏目录")
	}

	cacheFile, err := findLatestWebCacheFile(gameDir)
	if err != nil {
		return "", err
	}

	data, err := win32.ReadFileShared(cacheFile)
	if err != nil {
		return "", fmt.Errorf("读取抽卡缓存文件失败: %w", err)
	}

	authURL, err := extractLatestCNAuthURLFromBytes(data)
	if err != nil {
		return "", err
	}
	return authURL, nil
}

func findLatestWebCacheFile(gameDir string) (string, error) {
	webCachesDir := filepath.Join(gameDir, DataDirName, "webCaches")
	entries, err := os.ReadDir(webCachesDir)
	if err != nil {
		return "", fmt.Errorf("未找到原神 webCaches 目录 (%s)，请先在游戏内打开祈愿历史记录: %w", webCachesDir, err)
	}

	type candidate struct {
		path    string
		ver     []int
		hasVer  bool
		modTime time.Time
	}

	var candidates []candidate
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		p := filepath.Join(webCachesDir, entry.Name(), "Cache", "Cache_Data", "data_2")
		info, statErr := os.Stat(p)
		if statErr != nil || info.IsDir() {
			continue
		}
		ver, ok := parseVersionDir(entry.Name())
		candidates = append(candidates, candidate{
			path:    p,
			ver:     ver,
			hasVer:  ok,
			modTime: info.ModTime(),
		})
	}

	// Fallback for legacy unversioned webCaches/Cache/Cache_Data/data_2 layout.
	legacyPath := filepath.Join(webCachesDir, "Cache", "Cache_Data", "data_2")
	if info, statErr := os.Stat(legacyPath); statErr == nil && !info.IsDir() {
		candidates = append(candidates, candidate{
			path:    legacyPath,
			hasVer:  false,
			modTime: info.ModTime(),
		})
	}

	if len(candidates) == 0 {
		return "", fmt.Errorf("未在 %s 中找到 Cache/Cache_Data/data_2，请先在游戏内打开祈愿历史记录", webCachesDir)
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].modTime.Equal(candidates[j].modTime) {
			return candidates[i].modTime.After(candidates[j].modTime)
		}
		if candidates[i].hasVer != candidates[j].hasVer {
			return candidates[i].hasVer
		}
		if candidates[i].hasVer && candidates[j].hasVer {
			cmp := compareVersionTuples(candidates[i].ver, candidates[j].ver)
			if cmp != 0 {
				return cmp > 0
			}
		}
		return candidates[i].path < candidates[j].path
	})

	return candidates[0].path, nil
}

func parseVersionDir(name string) ([]int, bool) {
	parts := strings.Split(strings.TrimSpace(name), ".")
	if len(parts) < 2 {
		return nil, false
	}
	nums := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, false
		}
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return nil, false
		}
		nums[i] = v
	}
	return nums, true
}

func compareVersionTuples(a, b []int) int {
	maxLen := len(a)
	if len(b) > maxLen {
		maxLen = len(b)
	}
	for i := 0; i < maxLen; i++ {
		var va, vb int
		if i < len(a) {
			va = a[i]
		}
		if i < len(b) {
			vb = b[i]
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return 0
}

func extractLatestCNAuthURLFromBytes(data []byte) (string, error) {
	bestOffset := -1
	bestURL := ""

	for _, prefix := range cnAuthURLPrefixes {
		searchStart := 0
		for searchStart < len(data) {
			idx := bytes.Index(data[searchStart:], prefix)
			if idx < 0 {
				break
			}
			absIdx := searchStart + idx
			end := absIdx + len(prefix)
			for end < len(data) && isValidCacheURLByte(data[end]) {
				end++
			}
			raw := string(data[absIdx:end])
			if cleaned, ok := cleanCNAuthURL(raw, true); ok {
				if absIdx > bestOffset {
					bestOffset = absIdx
					bestURL = cleaned
				}
			}
			searchStart = absIdx + len(prefix)
		}
	}

	if bestURL == "" {
		return "", fmt.Errorf("未在缓存中找到有效的原神国服抽卡链接，请先在游戏内打开祈愿历史记录")
	}
	return bestURL, nil
}

func isValidCacheURLByte(b byte) bool {
	if b <= 0x20 || b >= 0x7f {
		return false
	}
	switch b {
	case '"', '\'', '<', '>':
		return false
	default:
		return true
	}
}

// cleanCNAuthURL validates authkey presence, strips pagination params & fragment,
// and optionally canonicalizes the endpoint to DefaultCNGachaEndpoint.
func cleanCNAuthURL(raw string, canonicalizeCN bool) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}

	// Preserve raw '+' in authkey if a caller or cache emitted an unescaped '+' instead of '%2B'.
	raw = escapePlusInAuthKey(raw)

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", false
	}

	parsed.Fragment = ""
	q := parsed.Query()
	if strings.TrimSpace(q.Get("authkey")) == "" {
		return "", false
	}
	if biz := strings.TrimSpace(q.Get("game_biz")); biz != "" && biz != "hk4e_cn" {
		return "", false
	}

	q.Del("gacha_type")
	q.Del("page")
	q.Del("size")
	q.Del("end_id")
	if strings.TrimSpace(q.Get("lang")) == "" {
		q.Set("lang", "zh-cn")
	}

	hostLower := strings.ToLower(parsed.Host)
	if canonicalizeCN || hostLower == "webstatic.mihoyo.com" || hostLower == "hk4e-api.mihoyo.com" {
		base, err := url.Parse(DefaultCNGachaEndpoint)
		if err != nil {
			return "", false
		}
		base.RawQuery = q.Encode()
		return base.String(), true
	}

	parsed.RawQuery = q.Encode()
	return parsed.String(), true
}

func escapePlusInAuthKey(raw string) string {
	const key = "authkey="
	idx := strings.Index(raw, key)
	if idx < 0 {
		return raw
	}
	valStart := idx + len(key)
	valEnd := valStart
	for valEnd < len(raw) && raw[valEnd] != '&' && raw[valEnd] != '#' {
		valEnd++
	}
	val := raw[valStart:valEnd]
	if !strings.ContainsRune(val, '+') {
		return raw
	}
	return raw[:valStart] + strings.ReplaceAll(val, "+", "%2B") + raw[valEnd:]
}

// SyncGacha extracts the CN official auth URL from gameDir's webCache, incrementally fetches
// wish records across all CN pools, persists them to local JSONL storage, and returns the summary.
func SyncGacha(ctx context.Context, dataDir, gameDir string, progress func(model.SyncProgress)) (model.GachaSummary, error) {
	report := func(p model.SyncProgress) {
		if progress != nil {
			progress(p)
		}
	}

	report(model.SyncProgress{
		Game:    GameID,
		Stage:   "extract",
		Message: "正在从原神缓存中提取抽卡链接...",
	})

	authURL, err := ExtractAuthURL(gameDir)
	if err != nil {
		report(model.SyncProgress{
			Game:    GameID,
			Stage:   "error",
			Done:    true,
			Error:   err.Error(),
			Message: err.Error(),
		})
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
	}

	return SyncGachaWithClient(ctx, dataDir, authURL, nil, DefaultRequestDelay, progress)
}

type apiGachaResponse struct {
	Retcode int    `json:"retcode"`
	Message string `json:"message"`
	Data    *struct {
		Page   string          `json:"page"`
		Size   string          `json:"size"`
		Total  string          `json:"total"`
		List   []apiGachaEntry `json:"list"`
		Region string          `json:"region"`
	} `json:"data"`
}

type apiGachaEntry struct {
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

// SyncGachaWithClient performs incremental wish history synchronization using the provided authURL,
// HTTP client, and per-request rate-limit delay. It is exported so services and tests can inject
// mock endpoints and custom HTTP clients.
func SyncGachaWithClient(
	ctx context.Context,
	dataDir string,
	authURL string,
	httpClient *http.Client,
	reqDelay time.Duration,
	progress func(model.SyncProgress),
) (model.GachaSummary, error) {
	report := func(p model.SyncProgress) {
		if progress != nil {
			progress(p)
		}
	}

	cleanedURL, ok := cleanCNAuthURL(authURL, false)
	if !ok {
		err := fmt.Errorf("无效的原神抽卡链接（缺少 authkey）")
		report(model.SyncProgress{
			Game:    GameID,
			Stage:   "error",
			Done:    true,
			Error:   err.Error(),
			Message: err.Error(),
		})
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
	}

	baseURL, err := url.Parse(cleanedURL)
	if err != nil {
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, fmt.Errorf("解析抽卡链接失败: %w", err)
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	if reqDelay < 0 {
		reqDelay = DefaultRequestDelay
	}

	var (
		discoveredUID  string
		discoveredLang string
		discoveredReg  string
		existing       []Record
		existingIDs    map[string]struct{}
		fetched        []Record
		requestCount   int
	)

	for _, pool := range cnPools {
		endID := "0"
		page := 1

		for {
			if err := ctx.Err(); err != nil {
				return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
			}

			if requestCount > 0 && reqDelay > 0 {
				if err := sleepWithContext(ctx, reqDelay); err != nil {
					return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
				}
			}
			requestCount++

			report(model.SyncProgress{
				Game:    GameID,
				Stage:   "fetching",
				Pool:    pool.Name,
				Page:    page,
				Fetched: len(fetched),
				Message: fmt.Sprintf("正在同步 %s 第 %d 页...", pool.Name, page),
			})

			pageItems, region, err := fetchGachaPageWithRetry(ctx, httpClient, baseURL, pool, page, endID, reqDelay, len(fetched), report)
			if err != nil {
				report(model.SyncProgress{
					Game:    GameID,
					Stage:   "error",
					Pool:    pool.Name,
					Page:    page,
					Fetched: len(fetched),
					Done:    true,
					Error:   err.Error(),
					Message: err.Error(),
				})
				return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
			}

			if region != "" && discoveredReg == "" {
				discoveredReg = region
			}
			if len(pageItems) == 0 {
				break
			}

			// Discover UID on first non-empty response and load local records for incremental stop.
			if discoveredUID == "" {
				for _, item := range pageItems {
					if uid := strings.TrimSpace(item.UID); uid != "" {
						discoveredUID = uid
						if lang := strings.TrimSpace(item.Lang); lang != "" {
							discoveredLang = lang
						}
						break
					}
				}
				if discoveredUID != "" {
					localRecords, readErr := gachastore.ReadJSONL[Record](gachastore.FilePath(dataDir, GameID, discoveredUID))
					if readErr != nil {
						return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, readErr
					}
					existing = localRecords
					existingIDs = make(map[string]struct{}, len(existing))
					for _, rec := range existing {
						if rec.ID != "" {
							existingIDs[rec.ID] = struct{}{}
						}
					}
				}
			}

			hitExisting := false
			for _, item := range pageItems {
				if discoveredLang == "" && strings.TrimSpace(item.Lang) != "" {
					discoveredLang = strings.TrimSpace(item.Lang)
				}
				id := strings.TrimSpace(item.ID)
				if id != "" && existingIDs != nil {
					if _, exists := existingIDs[id]; exists {
						hitExisting = true
						continue
					}
				}
				fetched = append(fetched, normalizeRecord(Record{
					UIGFGachaType: NormalizeUIGFGachaType(item.GachaType),
					GachaType:     item.GachaType,
					ItemID:        item.ItemID,
					Count:         item.Count,
					Time:          item.Time,
					Name:          item.Name,
					ItemType:      item.ItemType,
					RankType:      item.RankType,
					ID:            id,
				}))
			}

			if hitExisting {
				break
			}
			if len(pageItems) < defaultPageSize {
				break
			}

			nextEndID := strings.TrimSpace(pageItems[len(pageItems)-1].ID)
			if nextEndID == "" || nextEndID == endID {
				break
			}
			endID = nextEndID
			page++
		}
	}

	if discoveredUID == "" {
		report(model.SyncProgress{
			Game:    GameID,
			Stage:   "done",
			Fetched: 0,
			Done:    true,
			Message: "同步完成（近 6 个月无新增抽卡记录）",
		})
		return GachaSummary(dataDir)
	}

	merged, appended, needsRewrite := MergeRecords(existing, fetched)
	storePath := gachastore.FilePath(dataDir, GameID, discoveredUID)
	if needsRewrite {
		if err := gachastore.WriteJSONLAtomic(storePath, merged); err != nil {
			return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
		}
	} else if len(appended) > 0 {
		if err := gachastore.AppendJSONL(storePath, appended); err != nil {
			return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
		}
	}

	if discoveredLang == "" {
		discoveredLang = "zh-cn"
	}
	if err := gachastore.UpsertUIDMeta(dataDir, GameID, gachastore.UIDMeta{
		UID:       discoveredUID,
		Timezone:  timezoneForRegion(discoveredReg),
		Lang:      discoveredLang,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}); err != nil {
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
	}

	newCount := len(merged) - len(existing)
	if newCount < 0 {
		newCount = 0
	}
	report(model.SyncProgress{
		Game:    GameID,
		Stage:   "done",
		Fetched: newCount,
		Done:    true,
		Message: fmt.Sprintf("同步完成，新增 %d 条记录（UID: %s）", newCount, discoveredUID),
	})

	return GachaSummaryForUID(dataDir, discoveredUID)
}

func fetchGachaPageWithRetry(
	ctx context.Context,
	httpClient *http.Client,
	baseURL *url.URL,
	pool poolSpec,
	page int,
	endID string,
	reqDelay time.Duration,
	fetchedSoFar int,
	report func(model.SyncProgress),
) ([]apiGachaEntry, string, error) {
	reqURL := *baseURL
	q := reqURL.Query()
	q.Set("gacha_type", pool.Key)
	q.Set("page", strconv.Itoa(page))
	q.Set("size", strconv.Itoa(defaultPageSize))
	q.Set("end_id", endID)
	reqURL.RawQuery = q.Encode()

	for attempt := 0; attempt <= maxRateRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL.String(), nil)
		if err != nil {
			return nil, "", fmt.Errorf("构造抽卡请求失败: %w", err)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, "", fmt.Errorf("请求米哈游抽卡接口失败: %w", err)
		}

		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, "", fmt.Errorf("读取抽卡接口响应失败: %w", readErr)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("米哈游抽卡接口 HTTP 状态异常: %d", resp.StatusCode)
		}

		var apiResp apiGachaResponse
		if err := json.Unmarshal(body, &apiResp); err != nil {
			return nil, "", fmt.Errorf("解析抽卡接口响应失败: %w", err)
		}

		switch apiResp.Retcode {
		case 0:
			if apiResp.Data == nil {
				return nil, "", nil
			}
			return apiResp.Data.List, strings.TrimSpace(apiResp.Data.Region), nil
		case -101:
			return nil, "", ErrAuthKeyExpired
		case -110:
			if attempt >= maxRateRetries {
				return nil, "", fmt.Errorf("米哈游抽卡接口限流重试次数已达上限 (retcode=-110): %s", apiResp.Message)
			}
			backoff := retryBackoff(reqDelay, attempt+1)
			report(model.SyncProgress{
				Game:    GameID,
				Stage:   "rate_limit",
				Pool:    pool.Name,
				Page:    page,
				Fetched: fetchedSoFar,
				Message: fmt.Sprintf("请求过于频繁，%dms 后重试 (%d/%d)...", backoff.Milliseconds(), attempt+1, maxRateRetries),
			})
			if err := sleepWithContext(ctx, backoff); err != nil {
				return nil, "", err
			}
			continue
		default:
			if strings.Contains(strings.ToLower(apiResp.Message), "authkey timeout") {
				return nil, "", ErrAuthKeyExpired
			}
			return nil, "", fmt.Errorf("米哈游抽卡接口返回错误 (retcode=%d): %s", apiResp.Retcode, apiResp.Message)
		}
	}

	return nil, "", fmt.Errorf("请求米哈游抽卡接口失败")
}

func retryBackoff(reqDelay time.Duration, attempt int) time.Duration {
	base := reqDelay * 3
	if base <= 0 {
		base = 10 * time.Millisecond
	}
	return base * time.Duration(attempt)
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func timezoneForRegion(region string) int {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "os_usa":
		return -5
	case "os_euro":
		return 1
	default:
		// CN official servers (cn_gf01, cn_qd01) use UTC+8.
		return 8
	}
}

// ImportUIGFFile imports a UIGF v4.x JSON file into local JSONL storage, deduplicating and merging
// with any existing records per UID, and returns the summary for the primary imported UID.
func ImportUIGFFile(dataDir, filePath string) (model.GachaSummary, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, fmt.Errorf("读取 UIGF 文件失败: %w", err)
	}

	doc, err := ParseUIGF(data)
	if err != nil {
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
	}

	now := time.Now().Format(time.RFC3339)
	primaryUID := doc.HK4E[0].UID

	for _, acc := range doc.HK4E {
		storePath := gachastore.FilePath(dataDir, GameID, acc.UID)
		existing, err := gachastore.ReadJSONL[Record](storePath)
		if err != nil {
			return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
		}

		merged, appended, needsRewrite := MergeRecords(existing, acc.List)
		if needsRewrite {
			if err := gachastore.WriteJSONLAtomic(storePath, merged); err != nil {
				return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
			}
		} else if len(appended) > 0 {
			if err := gachastore.AppendJSONL(storePath, appended); err != nil {
				return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
			}
		}

		lang := strings.TrimSpace(acc.Lang)
		if lang == "" {
			lang = "zh-cn"
		}
		if err := gachastore.UpsertUIDMeta(dataDir, GameID, gachastore.UIDMeta{
			UID:       acc.UID,
			Timezone:  acc.Timezone,
			Lang:      lang,
			UpdatedAt: now,
		}); err != nil {
			return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
		}
	}

	return GachaSummaryForUID(dataDir, primaryUID)
}

// ExportUIGFFile exports local Genshin Impact wish records to a formatted UIGF v4.2 JSON file.
// If uid is non-empty, only that UID is exported; otherwise all locally stored Genshin UIDs are exported.
func ExportUIGFFile(dataDir, uid, filePath string) error {
	meta, err := gachastore.LoadMeta(dataDir)
	if err != nil {
		return err
	}

	metaByUID := make(map[string]gachastore.UIDMeta)
	for _, entry := range meta.Games[GameID] {
		metaByUID[entry.UID] = entry
	}

	var targetUIDs []string
	uid = strings.TrimSpace(uid)
	if uid != "" {
		targetUIDs = []string{uid}
	} else {
		for _, entry := range meta.Games[GameID] {
			targetUIDs = append(targetUIDs, entry.UID)
		}
	}

	if len(targetUIDs) == 0 {
		return fmt.Errorf("本地暂无可导出的原神抽卡记录")
	}

	accounts := make([]UIGFHK4EAccount, 0, len(targetUIDs))
	for _, id := range targetUIDs {
		recs, err := gachastore.ReadJSONL[Record](gachastore.FilePath(dataDir, GameID, id))
		if err != nil {
			return err
		}
		entry, hasMeta := metaByUID[id]
		if len(recs) == 0 && !hasMeta {
			return fmt.Errorf("未找到 UID %s 的抽卡记录", id)
		}
		sortedRecs, _, _ := MergeRecords(nil, recs)
		tz := 8
		lang := "zh-cn"
		if hasMeta {
			if entry.Timezone != 0 {
				tz = entry.Timezone
			}
			if strings.TrimSpace(entry.Lang) != "" {
				lang = entry.Lang
			}
		}
		accounts = append(accounts, UIGFHK4EAccount{
			UID:      id,
			Timezone: tz,
			Lang:     lang,
			List:     sortedRecs,
		})
	}

	raw, err := BuildUIGF(accounts)
	if err != nil {
		return err
	}

	if dir := filepath.Dir(filePath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建导出目录失败: %w", err)
		}
	}
	if err := os.WriteFile(filePath, raw, 0o644); err != nil {
		return fmt.Errorf("写入 UIGF 文件失败: %w", err)
	}
	return nil
}

// GachaSummary implements games.GachaProvider by returning the gacha summary
// for the most recently updated local Genshin Impact UID.
func (g *Game) GachaSummary(dataDir string) (model.GachaSummary, error) {
	return GachaSummary(dataDir)
}

// GachaSummaryForUID returns the gacha summary for a specific UID on *Game.
func (g *Game) GachaSummaryForUID(dataDir, uid string) (model.GachaSummary, error) {
	return GachaSummaryForUID(dataDir, uid)
}

// GachaSummary returns the local gacha summary for the most recently updated Genshin Impact UID.
// If no local UIDs exist yet, an initialized empty summary is returned with nil error.
func GachaSummary(dataDir string) (model.GachaSummary, error) {
	meta, err := gachastore.LoadMeta(dataDir)
	if err != nil {
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
	}

	entries := meta.Games[GameID]
	if len(entries) == 0 {
		return model.GachaSummary{
			Game:  GameID,
			UIDs:  []string{},
			Pools: emptyPools(),
		}, nil
	}

	// Select the most recently updated UID (tie-break by deterministic order).
	selected := entries[0]
	for _, entry := range entries[1:] {
		if entry.UpdatedAt > selected.UpdatedAt {
			selected = entry
		}
	}

	return GachaSummaryForUID(dataDir, selected.UID)
}

// GachaSummaryForUID computes the full gacha summary and per-pool pity statistics for uid.
// Character Event Wish ("301") and Character Event Wish-2 ("400") share pity via uigf_gacha_type == "301".
func GachaSummaryForUID(dataDir, uid string) (model.GachaSummary, error) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return GachaSummary(dataDir)
	}

	meta, err := gachastore.LoadMeta(dataDir)
	if err != nil {
		return model.GachaSummary{Game: GameID, UIDs: []string{}, Pools: emptyPools()}, err
	}

	uids := make([]string, 0, len(meta.Games[GameID]))
	updatedAt := ""
	hasUID := false
	for _, entry := range meta.Games[GameID] {
		uids = append(uids, entry.UID)
		if entry.UID == uid {
			updatedAt = entry.UpdatedAt
			hasUID = true
		}
	}
	if !hasUID {
		uids = append(uids, uid)
		sort.Strings(uids)
	}

	records, err := gachastore.ReadJSONL[Record](gachastore.FilePath(dataDir, GameID, uid))
	if err != nil {
		return model.GachaSummary{Game: GameID, UIDs: uids, Pools: emptyPools()}, err
	}

	return summarizeRecords(uid, uids, updatedAt, records), nil
}

// summarizeRecords computes per-pool totals, shared pity, 5-star averages, and highlight items (newest first).
func summarizeRecords(uid string, uids []string, updatedAt string, records []Record) model.GachaSummary {
	sortedRecs, _, _ := MergeRecords(nil, records)

	byPool := make(map[string][]Record, len(cnPools))
	for _, rec := range sortedRecs {
		key := NormalizeUIGFGachaType(rec.UIGFGachaType)
		if key == "" {
			key = NormalizeUIGFGachaType(rec.GachaType)
		}
		byPool[key] = append(byPool[key], rec)
	}

	pools := make([]model.PoolSummary, 0, len(cnPools))
	totalPulls := 0

	for _, spec := range cnPools {
		poolRecs := byPool[spec.Key]
		totalPulls += len(poolRecs)

		pity := 0
		fiveStarCount := 0
		fiveStarPitySum := 0
		highlights := make([]model.HighlightItem, 0)

		for _, rec := range poolRecs {
			pity++
			rank, _ := strconv.Atoi(strings.TrimSpace(rec.RankType))
			if rank == 5 {
				fiveStarCount++
				fiveStarPitySum += pity
				highlights = append(highlights, model.HighlightItem{
					Name:     rec.Name,
					Rank:     5,
					Pity:     pity,
					Time:     rec.Time,
					Pool:     rec.GachaType,
					ItemType: rec.ItemType,
				})
				pity = 0
			}
		}

		// Present 5-star highlights newest-first for UI display.
		for i, j := 0, len(highlights)-1; i < j; i, j = i+1, j-1 {
			highlights[i], highlights[j] = highlights[j], highlights[i]
		}

		avg := 0.0
		if fiveStarCount > 0 {
			avg = math.Round(float64(fiveStarPitySum)/float64(fiveStarCount)*100) / 100
		}

		pools = append(pools, model.PoolSummary{
			PoolKey:       spec.Key,
			PoolName:      spec.Name,
			Total:         len(poolRecs),
			CurrentPity:   pity,
			MaxPity:       spec.MaxPity,
			FiveStarCount: fiveStarCount,
			AvgFiveStar:   avg,
			Items:         highlights,
		})
	}

	if uids == nil {
		uids = []string{}
	}

	return model.GachaSummary{
		Game:      GameID,
		UID:       uid,
		UIDs:      uids,
		Total:     totalPulls,
		UpdatedAt: updatedAt,
		Pools:     pools,
	}
}

func emptyPools() []model.PoolSummary {
	pools := make([]model.PoolSummary, 0, len(cnPools))
	for _, spec := range cnPools {
		pools = append(pools, model.PoolSummary{
			PoolKey:  spec.Key,
			PoolName: spec.Name,
			MaxPity:  spec.MaxPity,
			Items:    []model.HighlightItem{},
		})
	}
	return pools
}
