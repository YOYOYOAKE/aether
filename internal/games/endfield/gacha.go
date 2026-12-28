//go:build windows

package endfield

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
	// DefaultCNGachaBaseURL is the canonical Arknights: Endfield CN official gacha webview API host.
	DefaultCNGachaBaseURL = "https://ef-webview.hypergryph.com"
	// DefaultCNU8BaseURL is the canonical Hypergryph CN u8 role lookup host.
	DefaultCNU8BaseURL = "https://u8.hypergryph.com"
	// DefaultCNASBaseURL is the canonical Hypergryph CN account/OAuth host.
	DefaultCNASBaseURL = "https://as.hypergryph.com"
	// DefaultCNBindingBaseURL is the canonical Hypergryph CN account binding & u8_token host.
	DefaultCNBindingBaseURL = "https://binding-api-account-prod.hypergryph.com"
	// DefaultCNLauncherAppCode is the Hypergryph CN launcher appCode used for OAuth2 grant exchange.
	DefaultCNLauncherAppCode = "be36d44aa36bfb5b"
	// DefaultCNEndfieldAppCode is the Hypergryph CN appCode for Arknights: Endfield binding lookup.
	DefaultCNEndfieldAppCode = "endfield"
	// DefaultCNServerID is the CN official server ID for Arknights: Endfield.
	DefaultCNServerID = "1"
	// DefaultCNLang is the default query language for CN official server requests.
	DefaultCNLang = "zh-cn"
	// DefaultUID is the fallback UID when neither the input nor role lookup supplies a UID.
	DefaultUID = "default"
	// DefaultRequestDelay is the polite delay between consecutive Endfield CN gacha API requests.
	DefaultRequestDelay = 500 * time.Millisecond

	// PoolKindCharacter identifies character gacha records.
	PoolKindCharacter = "character"
	// PoolKindWeapon identifies weapon gacha records.
	PoolKindWeapon = "weapon"

	// Canonical CN official character pool types (verified against bhaoo/endfield-gacha).
	PoolTypeCharSpecial  = "E_CharacterGachaPoolType_Special"
	PoolTypeCharRerun    = "E_CharacterGachaPoolType_Rerun"
	PoolTypeCharJoint    = "E_CharacterGachaPoolType_Joint"
	PoolTypeCharStandard = "E_CharacterGachaPoolType_Standard"
	PoolTypeCharBeginner = "E_CharacterGachaPoolType_Beginner"

	// Canonical weapon pool type labels.
	WeaponPoolTypeSpecial  = "special"
	WeaponPoolTypeConstant = "constant"
	WeaponPoolTypeRerun    = "rerun"

	// Endfield 6-star pity rules (verified against bhaoo/endfield-gacha).
	CharSmallPityMax     = 80
	CharBeginnerPityMax  = 40
	WeaponSmallPityMax   = 40
	WeaponBigPityMax     = 80
	CharBigPityMax       = 120
	TopRarity            = 6
	ExportSchemaVersion  = 1
	ExportAppName        = "Aether"

	defaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.6422.112 Safari/537.36"
	maxPageRetries   = 3
)

// ErrTokenExpired is returned when the CN official gacha API rejects an expired or invalid token.
var ErrTokenExpired = errors.New("终末地抽卡凭证已过期或无效，请在游戏内重新打开寻访记录后重试")

// Record represents a single persisted Arknights: Endfield CN official gacha pull in JSONL.
// Security invariant (Mode A): NEVER add token, URL, cookie, or any credential field to Record.
type Record struct {
	SeqID       string `json:"seqId"`
	PoolKind    string `json:"poolKind"`
	PoolType    string `json:"poolType,omitempty"`
	PoolID      string `json:"poolId"`
	PoolName    string `json:"poolName"`
	ItemID      string `json:"itemId"`
	ItemName    string `json:"itemName"`
	WeaponType  string `json:"weaponType,omitempty"`
	Rarity      int    `json:"rarity"`
	IsFree      bool   `json:"isFree"`
	IsNew       bool   `json:"isNew"`
	GachaTs     string `json:"gachaTs"`
	Kind        string `json:"kind,omitempty"`
	PoolVersion int    `json:"poolVersion,omitempty"`
}

// ExportDocument is the clean JSON export/import schema for Endfield CN gacha records.
// Security invariant (Mode A): contains ZERO credentials.
type ExportDocument struct {
	SchemaVersion int      `json:"schemaVersion"`
	App           string   `json:"app"`
	ExportedAt    string   `json:"exportedAt"`
	UID           string   `json:"uid"`
	Records       []Record `json:"records"`
}

// Credential holds transient in-memory credentials for a single sync operation.
// Security invariant (Mode A): NEVER serialize or write Credential to disk or logs.
type Credential struct {
	Token          string
	ServerID       string
	Lang           string
	UID            string
	RoleID         string
	IsAccountToken bool
}

// GachaClient talks to the Arknights: Endfield CN official gacha API.
// Exported fields allow unit tests to inject httptest.Server URLs, HTTP clients, and zero delays.
type GachaClient struct {
	BaseURL        string
	U8BaseURL      string
	ASBaseURL      string
	BindingBaseURL string
	HTTPClient     *http.Client
	RequestDelay   time.Duration
	UserAgent      string
}

type poolSpec struct {
	Key     string
	Name    string
	MaxPity int
}

var defaultCharPoolTypes = []string{
	PoolTypeCharSpecial,
	PoolTypeCharRerun,
	PoolTypeCharJoint,
	PoolTypeCharStandard,
	PoolTypeCharBeginner,
}

var charPoolSpecs = []poolSpec{
	{Key: PoolTypeCharSpecial, Name: "特许寻访", MaxPity: CharSmallPityMax},
	{Key: PoolTypeCharRerun, Name: "重构寻访", MaxPity: CharSmallPityMax},
	{Key: PoolTypeCharJoint, Name: "辉光庆典", MaxPity: CharSmallPityMax},
	{Key: PoolTypeCharStandard, Name: "基础寻访", MaxPity: CharSmallPityMax},
	{Key: PoolTypeCharBeginner, Name: "启程寻访", MaxPity: CharBeginnerPityMax},
}

var charPoolNameByKey = map[string]string{
	PoolTypeCharSpecial:  "特许寻访",
	PoolTypeCharRerun:    "重构寻访",
	PoolTypeCharJoint:    "辉光庆典",
	PoolTypeCharStandard: "基础寻访",
	PoolTypeCharBeginner: "启程寻访",
}

var cnURLPrefixes = [][]byte{
	[]byte("https://ef-webview.hypergryph.com/page/gacha_"),
	[]byte("https://ef-webview.hypergryph.com/api/record/"),
	[]byte("https://ef-webview.hypergryph.com/"),
}

// NewGachaClient returns a GachaClient configured for the Endfield CN official server.
func NewGachaClient() *GachaClient {
	return &GachaClient{
		BaseURL:        DefaultCNGachaBaseURL,
		U8BaseURL:      DefaultCNU8BaseURL,
		ASBaseURL:      DefaultCNASBaseURL,
		BindingBaseURL: DefaultCNBindingBaseURL,
		HTTPClient:     &http.Client{Timeout: 15 * time.Second},
		RequestDelay:   DefaultRequestDelay,
		UserAgent:      defaultUserAgent,
	}
}

// AutoDetectCredential scans local Endfield CN log and webview cache files (using shared read
// handles so a running game never triggers ERROR_SHARING_VIOLATION) and returns the latest CN
// official gacha URL in memory.
func AutoDetectCredential(gameDir string) (string, error) {
	gameDir = strings.TrimSpace(gameDir)

	// 1. Scan gameDir-scoped logs/caches first when provided (enables deterministic detection
	//    and isolated testing against synthetic game directories).
	if gameDir != "" {
		gameCandidates := collectCandidateFilesInDir(gameDir)
		if rawURL, ok := scanCandidatesForCNURL(gameCandidates); ok {
			return rawURL, nil
		}
	}

	// 2. Scan the canonical Windows LocalLow path used by Arknights: Endfield CN official client:
	//    %USERPROFILE%\AppData\LocalLow\Hypergryph\Endfield\sdklogs\HGWebview.log
	if homeDir, err := os.UserHomeDir(); err == nil && strings.TrimSpace(homeDir) != "" {
		localLowBase := filepath.Join(homeDir, "AppData", "LocalLow", "Hypergryph", "Endfield")
		localCandidates := collectCandidateFilesInDir(localLowBase)
		if rawURL, ok := scanCandidatesForCNURL(localCandidates); ok {
			return rawURL, nil
		}
	}

	return "", fmt.Errorf("未在本地日志或缓存中找到终末地国服抽卡链接，请先在游戏内打开寻访记录页面，或手动粘贴链接/Token")
}

type cacheCandidate struct {
	path    string
	modTime time.Time
}

func collectCandidateFilesInDir(baseDir string) []cacheCandidate {
	var candidates []cacheCandidate
	seen := make(map[string]struct{})

	addFile := func(p string) {
		clean := filepath.Clean(p)
		if _, dup := seen[clean]; dup {
			return
		}
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() {
			return
		}
		seen[clean] = struct{}{}
		candidates = append(candidates, cacheCandidate{
			path:    clean,
			modTime: info.ModTime(),
		})
	}

	// Canonical HGWebview.log paths.
	addFile(filepath.Join(baseDir, "sdklogs", "HGWebview.log"))
	addFile(filepath.Join(baseDir, "Endfield_Data", "sdklogs", "HGWebview.log"))
	addFile(filepath.Join(baseDir, "HGWebview.log"))

	// Webview cache directories (versioned and unversioned).
	webCacheRoots := []string{
		filepath.Join(baseDir, "webCaches"),
		filepath.Join(baseDir, "Endfield_Data", "webCaches"),
	}
	cacheDataNames := []string{"data_2", "data_1", "data_3"}
	for _, root := range webCacheRoots {
		for _, name := range cacheDataNames {
			addFile(filepath.Join(root, "Cache", "Cache_Data", name))
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			for _, name := range cacheDataNames {
				addFile(filepath.Join(root, entry.Name(), "Cache", "Cache_Data", name))
			}
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].modTime.Equal(candidates[j].modTime) {
			return candidates[i].modTime.After(candidates[j].modTime)
		}
		return candidates[i].path < candidates[j].path
	})
	return candidates
}

func scanCandidatesForCNURL(candidates []cacheCandidate) (string, bool) {
	for _, cand := range candidates {
		data, err := win32.ReadFileShared(cand.path)
		if err != nil || len(data) == 0 {
			continue
		}
		if rawURL, ok := extractLatestCNURLFromBytes(data); ok {
			return rawURL, true
		}
	}
	return "", false
}

func extractLatestCNURLFromBytes(data []byte) (string, bool) {
	bestOffset := -1
	bestURL := ""

	for _, prefix := range cnURLPrefixes {
		searchStart := 0
		for searchStart < len(data) {
			idx := bytes.Index(data[searchStart:], prefix)
			if idx < 0 {
				break
			}
			absIdx := searchStart + idx
			end := absIdx + len(prefix)
			for end < len(data) && isValidURLByte(data[end]) {
				end++
			}
			candidate := strings.TrimRight(string(data[absIdx:end]), `.,;)]}"'`)
			if _, err := parseCredentialURL(candidate); err == nil {
				if absIdx >= bestOffset {
					bestOffset = absIdx
					bestURL = candidate
				}
			}
			searchStart = absIdx + len(prefix)
		}
	}

	return bestURL, bestURL != ""
}

func isValidURLByte(b byte) bool {
	if b <= 0x20 || b >= 0x7f {
		return false
	}
	switch b {
	case '"', '\'', '<', '>', '\\':
		return false
	default:
		return true
	}
}

// ParseCredential parses user input into a memory-only Credential.
// Supported formats:
//  1. Full Endfield CN gacha URL (containing u8_token= or token=, optional server_id, lang, uid).
//  2. JSON object snippet containing u8_token / u8Token / token (top-level or under "data"),
//     or Hypergryph account/info/hg JSON containing "content" (marked as IsAccountToken=true).
//  3. Raw token string (short tokens <= 64 chars are treated as Hypergryph account tokens;
//     longer tokens such as 184-char u8_tokens are used directly).
func ParseCredential(rawInput string) (Credential, error) {
	trimmed := strings.TrimSpace(rawInput)
	trimmed = strings.TrimPrefix(trimmed, "\uFEFF")
	if trimmed == "" {
		return Credential{}, fmt.Errorf("输入内容为空，请粘贴终末地抽卡链接、JSON 或 Token")
	}

	// 1. JSON object snippet
	if strings.HasPrefix(trimmed, "{") {
		return parseCredentialJSON(trimmed)
	}

	// 2. Full URL or text snippet embedding an HTTP(S) URL (including log lines starting with "[timestamp]")
	if strings.HasPrefix(strings.ToLower(trimmed), "http://") || strings.HasPrefix(strings.ToLower(trimmed), "https://") {
		return parseCredentialURL(trimmed)
	}
	if extracted, ok := extractEmbeddedURL(trimmed); ok {
		return parseCredentialURL(extracted)
	}

	if strings.HasPrefix(trimmed, "[") {
		return Credential{}, fmt.Errorf("JSON 凭证格式无效，请提供包含 u8_token/token 字段的 JSON 对象")
	}

	// 3. Raw token string (reject whitespace / control chars / obviously invalid short strings)
	if strings.ContainsAny(trimmed, " \t\r\n\"'<>") {
		return Credential{}, fmt.Errorf("无法识别输入的抽卡凭证格式，请粘贴完整抽卡链接、JSON 或纯 Token")
	}
	if len(trimmed) < 8 {
		return Credential{}, fmt.Errorf("输入的 Token 格式无效（长度过短）")
	}

	return Credential{
		Token:          trimmed,
		ServerID:       DefaultCNServerID,
		Lang:           DefaultCNLang,
		IsAccountToken: len(trimmed) <= 64,
	}, nil
}

func extractEmbeddedURL(s string) (string, bool) {
	for _, scheme := range []string{"https://", "http://"} {
		idx := strings.Index(strings.ToLower(s), scheme)
		if idx < 0 {
			continue
		}
		end := idx + len(scheme)
		for end < len(s) && isValidURLByte(s[end]) {
			end++
		}
		cand := strings.TrimRight(s[idx:end], `.,;)]}"'`)
		if len(cand) > len(scheme) {
			return cand, true
		}
	}
	return "", false
}

func parseCredentialURL(rawURL string) (Credential, error) {
	escaped := preservePlusInTokenQuery(strings.TrimSpace(rawURL))
	parsed, err := url.Parse(escaped)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return Credential{}, fmt.Errorf("无效的抽卡链接格式")
	}

	hostLower := strings.ToLower(parsed.Hostname())
	if strings.Contains(hostLower, "gryphline.com") {
		return Credential{}, fmt.Errorf("当前仅支持终末地国服官服（ef-webview.hypergryph.com），不支持国际服链接")
	}

	q := parsed.Query()
	token := firstNonEmpty(q.Get("u8_token"), q.Get("token"))
	if token == "" {
		return Credential{}, fmt.Errorf("抽卡链接中缺少 u8_token 或 token 参数")
	}

	serverID := firstNonEmpty(
		q.Get("server_id"),
		q.Get("serverId"),
		q.Get("serverid"),
		q.Get("server"),
		DefaultCNServerID,
	)
	lang := firstNonEmpty(q.Get("lang"), DefaultCNLang)
	uid := firstNonEmpty(q.Get("uid"), q.Get("user_id"))
	roleID := firstNonEmpty(q.Get("role_id"), q.Get("roleId"))

	return Credential{
		Token:    token,
		ServerID: serverID,
		Lang:     lang,
		UID:      uid,
		RoleID:   roleID,
	}, nil
}

func preservePlusInTokenQuery(raw string) string {
	for _, key := range []string{"u8_token=", "token="} {
		idx := strings.Index(raw, key)
		if idx < 0 {
			continue
		}
		// Ensure key starts at query boundary (? or &).
		if idx > 0 && raw[idx-1] != '?' && raw[idx-1] != '&' {
			continue
		}
		valStart := idx + len(key)
		valEnd := valStart
		for valEnd < len(raw) && raw[valEnd] != '&' && raw[valEnd] != '#' {
			valEnd++
		}
		val := raw[valStart:valEnd]
		if strings.ContainsRune(val, '+') {
			raw = raw[:valStart] + strings.ReplaceAll(val, "+", "%2B") + raw[valEnd:]
		}
	}
	return raw
}

func parseCredentialJSON(rawJSON string) (Credential, error) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &obj); err != nil {
		return Credential{}, fmt.Errorf("JSON 凭证解析失败")
	}

	extract := func(m map[string]any) Credential {
		if m == nil {
			return Credential{}
		}
		token := firstNonEmpty(
			jsonStringField(m, "u8_token"),
			jsonStringField(m, "u8Token"),
			jsonStringField(m, "token"),
		)
		isAccountToken := false
		if token == "" {
			if content := jsonStringField(m, "content"); content != "" {
				token = content
				isAccountToken = true
			}
		}
		return Credential{
			Token: token,
			ServerID: firstNonEmpty(
				jsonStringField(m, "server_id"),
				jsonStringField(m, "serverId"),
				jsonStringField(m, "serverid"),
				jsonStringField(m, "server"),
			),
			Lang: firstNonEmpty(
				jsonStringField(m, "lang"),
			),
			UID: firstNonEmpty(
				jsonStringField(m, "uid"),
				jsonStringField(m, "user_id"),
			),
			RoleID: firstNonEmpty(
				jsonStringField(m, "role_id"),
				jsonStringField(m, "roleId"),
			),
			IsAccountToken: isAccountToken,
		}
	}

	cred := extract(obj)
	if cred.Token == "" {
		if dataMap, ok := obj["data"].(map[string]any); ok {
			nested := extract(dataMap)
			if nested.Token != "" {
				cred.Token = nested.Token
				cred.IsAccountToken = nested.IsAccountToken
			}
			cred.ServerID = firstNonEmpty(cred.ServerID, nested.ServerID)
			cred.Lang = firstNonEmpty(cred.Lang, nested.Lang)
			cred.UID = firstNonEmpty(cred.UID, nested.UID)
			cred.RoleID = firstNonEmpty(cred.RoleID, nested.RoleID)
		}
	}
	if cred.Token == "" {
		// Also accept a JSON object containing a "url" field with the full gacha URL.
		if u := firstNonEmpty(jsonStringField(obj, "url"), jsonStringField(obj, "uri")); u != "" {
			return parseCredentialURL(u)
		}
		return Credential{}, fmt.Errorf("JSON 中缺少 u8_token 或 token 字段")
	}

	if cred.ServerID == "" {
		cred.ServerID = DefaultCNServerID
	}
	if cred.Lang == "" {
		cred.Lang = DefaultCNLang
	}
	return cred, nil
}

func jsonStringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case float64:
		if val == math.Trunc(val) {
			return strconv.FormatInt(int64(val), 10)
		}
		return strconv.FormatFloat(val, 'f', -1, 64)
	default:
		return ""
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// SyncGachaFromLog auto-detects the Endfield CN credential from local logs/caches into memory
// (Mode A zero-disk-persistence) and performs an incremental gacha sync.
func (g *Game) SyncGachaFromLog(ctx context.Context, dataDir, gameDir string, progress func(model.SyncProgress)) (model.GachaSummary, error) {
	return NewGachaClient().SyncFromLog(ctx, dataDir, gameDir, progress)
}

// SyncGachaWithInput parses rawInput (URL, JSON snippet, or raw token) into memory only
// (Mode A zero-disk-persistence) and performs an incremental gacha sync.
func (g *Game) SyncGachaWithInput(ctx context.Context, dataDir, rawInput string, progress func(model.SyncProgress)) (model.GachaSummary, error) {
	return NewGachaClient().SyncWithInput(ctx, dataDir, rawInput, progress)
}

// SyncGachaWithAccountToken exchanges a Hypergryph CN account token into a transient u8_token
// in memory (Mode A zero-disk-persistence) and performs an incremental gacha sync across all
// character and weapon pools.
func (g *Game) SyncGachaWithAccountToken(ctx context.Context, dataDir, accountToken string, onProgress func(model.SyncProgress)) (model.GachaSummary, error) {
	return NewGachaClient().SyncWithAccountToken(ctx, dataDir, accountToken, onProgress)
}

// SyncWithAccountToken exchanges accountToken in memory via Hypergryph CN's 3-step auth flow
// and performs an incremental gacha sync via c.
func (c *GachaClient) SyncWithAccountToken(ctx context.Context, dataDir, accountToken string, onProgress func(model.SyncProgress)) (model.GachaSummary, error) {
	report := makeProgressReporter(onProgress)
	trimmed := strings.TrimSpace(accountToken)
	if trimmed == "" {
		err := fmt.Errorf("缺少有效的鹰角账号 Token")
		reportError(report, "", 0, 0, err)
		return emptySummary(), err
	}
	cred := Credential{
		Token:          trimmed,
		ServerID:       DefaultCNServerID,
		Lang:           DefaultCNLang,
		IsAccountToken: true,
	}
	return c.SyncWithCredential(ctx, dataDir, cred, onProgress)
}

// SyncFromLog detects credentials from local logs/caches and syncs via c.
func (c *GachaClient) SyncFromLog(ctx context.Context, dataDir, gameDir string, progress func(model.SyncProgress)) (model.GachaSummary, error) {
	report := makeProgressReporter(progress)
	report(model.SyncProgress{
		Game:    GameID,
		Stage:   "extract",
		Message: "正在从终末地本地日志/缓存中读取抽卡链接...",
	})

	rawURL, err := AutoDetectCredential(gameDir)
	if err != nil {
		reportError(report, "", 0, 0, err)
		return emptySummary(), err
	}
	return c.SyncWithInput(ctx, dataDir, rawURL, progress)
}

// SyncWithInput parses rawInput into a transient Credential and syncs via c.
func (c *GachaClient) SyncWithInput(ctx context.Context, dataDir, rawInput string, progress func(model.SyncProgress)) (model.GachaSummary, error) {
	report := makeProgressReporter(progress)
	cred, err := ParseCredential(rawInput)
	if err != nil {
		reportError(report, "", 0, 0, err)
		return emptySummary(), err
	}
	return c.SyncWithCredential(ctx, dataDir, cred, progress)
}

// SyncWithCredential incrementally fetches CN official character and weapon gacha records
// using cred kept strictly in memory, merges them into local JSONL storage, and returns the summary.
func (c *GachaClient) SyncWithCredential(ctx context.Context, dataDir string, cred Credential, progress func(model.SyncProgress)) (model.GachaSummary, error) {
	report := makeProgressReporter(progress)

	cred.Token = strings.TrimSpace(cred.Token)
	if cred.Token == "" {
		err := fmt.Errorf("缺少有效的抽卡 Token")
		reportError(report, "", 0, 0, err)
		return emptySummary(), err
	}
	if strings.TrimSpace(cred.ServerID) == "" {
		cred.ServerID = DefaultCNServerID
	}
	if strings.TrimSpace(cred.Lang) == "" {
		cred.Lang = DefaultCNLang
	}

	if cred.IsAccountToken {
		report(model.SyncProgress{
			Game:    GameID,
			Stage:   "auth",
			Message: "正在换取终末地寻访查询凭证...",
		})
		exchanged, err := c.ExchangeAccountToken(ctx, cred.Token)
		if err != nil {
			reportError(report, "", 0, 0, err)
			return emptySummary(), err
		}
		if strings.TrimSpace(exchanged.ServerID) == "" {
			exchanged.ServerID = cred.ServerID
		}
		if strings.TrimSpace(exchanged.Lang) == "" {
			exchanged.Lang = cred.Lang
		}
		cred = exchanged
	}

	baseURL := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultCNGachaBaseURL
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	reqDelay := c.RequestDelay
	if reqDelay < 0 {
		reqDelay = DefaultRequestDelay
	}
	userAgent := strings.TrimSpace(c.UserAgent)
	if userAgent == "" {
		userAgent = defaultUserAgent
	}

	// Resolve UID (and RoleID) in memory if not already present in the credential.
	uid := strings.TrimSpace(cred.UID)
	roleID := strings.TrimSpace(cred.RoleID)
	if uid == "" || roleID == "" {
		resolvedUID, resolvedRoleID, err := c.resolveRoleUID(ctx, httpClient, baseURL, userAgent, cred)
		if err == nil {
			if uid == "" && resolvedUID != "" {
				uid = resolvedUID
			}
			if roleID == "" && resolvedRoleID != "" {
				roleID = resolvedRoleID
			}
		}
	}
	if uid == "" {
		uid = DefaultUID
	} else if roleID != "" && roleID != uid && !strings.Contains(uid, "_") {
		uid = uid + "_" + roleID
	}

	storePath := gachastore.FilePath(dataDir, GameID, uid)
	existing, err := gachastore.ReadJSONL[Record](storePath)
	if err != nil {
		reportError(report, "", 0, 0, err)
		return emptySummary(), err
	}

	existingKeys := make(map[recordKey]struct{}, len(existing))
	for _, rec := range existing {
		norm := normalizeRecord(rec)
		if norm.SeqID != "" {
			existingKeys[recordKey{PoolKind: norm.PoolKind, SeqID: norm.SeqID}] = struct{}{}
		}
	}

	var (
		fetched      []Record
		requestCount int
	)

	waitSlot := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if requestCount > 0 && reqDelay > 0 {
			if err := sleepWithContext(ctx, reqDelay); err != nil {
				return err
			}
		}
		requestCount++
		return nil
	}

	// Stage 1: Discover character pool types via /api/record/char/meta (falling back to built-in CN list).
	if err := waitSlot(); err != nil {
		return emptySummary(), err
	}
	poolTypes, metaErr := c.fetchCharPoolTypes(ctx, httpClient, baseURL, userAgent, cred)
	if metaErr != nil {
		if errors.Is(metaErr, ErrTokenExpired) || errors.Is(metaErr, context.Canceled) || errors.Is(metaErr, context.DeadlineExceeded) {
			reportError(report, "干员卡池列表", 1, len(fetched), metaErr)
			return emptySummary(), metaErr
		}
		poolTypes = append([]string(nil), defaultCharPoolTypes...)
	}
	if len(poolTypes) == 0 {
		poolTypes = append([]string(nil), defaultCharPoolTypes...)
	}

	// Stage 2: Fetch each character pool incrementally.
	for _, poolType := range poolTypes {
		poolLabel := charPoolNameByKey[poolType]
		if poolLabel == "" {
			poolLabel = poolType
		}

		nextSeqID := ""
		page := 0
		for {
			page++
			if err := waitSlot(); err != nil {
				return emptySummary(), err
			}

			report(model.SyncProgress{
				Game:    GameID,
				Stage:   "fetching",
				Pool:    poolLabel,
				Page:    page,
				Fetched: len(fetched),
				Message: fmt.Sprintf("正在同步 %s 第 %d 页...", poolLabel, page),
			})

			items, hasMore, err := c.fetchCharPageWithRetry(ctx, httpClient, baseURL, userAgent, cred, poolType, nextSeqID, reqDelay)
			if err != nil {
				reportError(report, poolLabel, page, len(fetched), err)
				return emptySummary(), err
			}
			if len(items) == 0 {
				break
			}

			hitExisting := false
			for _, item := range items {
				seqID := strings.TrimSpace(item.SeqID)
				if seqID == "" {
					continue
				}
				if _, exists := existingKeys[recordKey{PoolKind: PoolKindCharacter, SeqID: seqID}]; exists {
					hitExisting = true
					continue
				}
				recPoolType := strings.TrimSpace(item.PoolType)
				if recPoolType == "" {
					recPoolType = poolType
				}
				fetched = append(fetched, normalizeRecord(Record{
					SeqID:       seqID,
					PoolKind:    PoolKindCharacter,
					PoolType:    recPoolType,
					PoolID:      item.PoolID,
					PoolName:    item.PoolName,
					ItemID:      item.CharID,
					ItemName:    item.CharName,
					Rarity:      item.Rarity,
					IsFree:      item.IsFree,
					IsNew:       item.IsNew,
					GachaTs:     item.GachaTs,
					Kind:        item.Kind,
					PoolVersion: item.PoolVersion,
				}))
			}

			if hitExisting || !hasMore {
				break
			}
			lastSeqID := strings.TrimSpace(items[len(items)-1].SeqID)
			if lastSeqID == "" || lastSeqID == nextSeqID {
				break
			}
			nextSeqID = lastSeqID
		}
	}

	// Stage 3: Fetch weapon pool list and then each weapon pool incrementally.
	if err := waitSlot(); err != nil {
		return emptySummary(), err
	}
	report(model.SyncProgress{
		Game:    GameID,
		Stage:   "fetching",
		Pool:    "武器申领",
		Page:    1,
		Fetched: len(fetched),
		Message: "正在获取武器申领卡池列表...",
	})

	weaponPools, err := c.fetchWeaponPoolsWithRetry(ctx, httpClient, baseURL, userAgent, cred, reqDelay)
	if err != nil {
		reportError(report, "武器申领", 1, len(fetched), err)
		return emptySummary(), err
	}

	var independentPools []apiWeaponPoolItem
	var rerunPoolIDs []string
	seenRerun := make(map[string]struct{})
	for _, wp := range weaponPools {
		pid := strings.TrimSpace(wp.PoolID)
		if pid == "" {
			continue
		}
		if isRerunWeaponPool(pid, wp.PoolType) {
			if _, dup := seenRerun[pid]; !dup {
				seenRerun[pid] = struct{}{}
				rerunPoolIDs = append(rerunPoolIDs, pid)
			}
		} else {
			independentPools = append(independentPools, wp)
		}
	}

	fetchWeaponQuery := func(extraParams map[string]string, label string) error {
		nextSeqID := ""
		page := 0
		for {
			page++
			if err := waitSlot(); err != nil {
				return err
			}

			report(model.SyncProgress{
				Game:    GameID,
				Stage:   "fetching",
				Pool:    label,
				Page:    page,
				Fetched: len(fetched),
				Message: fmt.Sprintf("正在同步武器池「%s」第 %d 页...", label, page),
			})

			items, hasMore, err := c.fetchWeaponPageWithRetry(ctx, httpClient, baseURL, userAgent, cred, extraParams, nextSeqID, reqDelay)
			if err != nil {
				reportError(report, label, page, len(fetched), err)
				return err
			}
			if len(items) == 0 {
				break
			}

			hitExisting := false
			for _, item := range items {
				seqID := strings.TrimSpace(item.SeqID)
				if seqID == "" {
					continue
				}
				if _, exists := existingKeys[recordKey{PoolKind: PoolKindWeapon, SeqID: seqID}]; exists {
					hitExisting = true
					continue
				}
				wPoolType := strings.TrimSpace(item.PoolType)
				if wPoolType == "" {
					wPoolType = resolveWeaponPoolType(item.PoolID)
				}
				fetched = append(fetched, normalizeRecord(Record{
					SeqID:       seqID,
					PoolKind:    PoolKindWeapon,
					PoolType:    wPoolType,
					PoolID:      item.PoolID,
					PoolName:    item.PoolName,
					ItemID:      item.WeaponID,
					ItemName:    item.WeaponName,
					WeaponType:  item.WeaponType,
					Rarity:      item.Rarity,
					IsFree:      false,
					IsNew:       item.IsNew,
					GachaTs:     item.GachaTs,
					Kind:        item.Kind,
					PoolVersion: item.PoolVersion,
				}))
			}

			if hitExisting || !hasMore {
				break
			}
			lastSeqID := strings.TrimSpace(items[len(items)-1].SeqID)
			if lastSeqID == "" || lastSeqID == nextSeqID {
				break
			}
			nextSeqID = lastSeqID
		}
		return nil
	}

	for _, wp := range independentPools {
		pid := strings.TrimSpace(wp.PoolID)
		label := strings.TrimSpace(wp.PoolName)
		if label == "" {
			label = pid
		}
		if err := fetchWeaponQuery(map[string]string{"pool_id": pid}, label); err != nil {
			return emptySummary(), err
		}
	}

	if len(rerunPoolIDs) > 0 {
		if err := fetchWeaponQuery(map[string]string{"pool_ids": strings.Join(rerunPoolIDs, ",")}, "重构申领"); err != nil {
			return emptySummary(), err
		}
	}

	// Stage 4: Merge & persist cleanly using O(new) AppendJSONL or WriteJSONLAtomic.
	merged, appended, needsRewrite := MergeRecords(existing, fetched)
	if needsRewrite {
		if err := gachastore.WriteJSONLAtomic(storePath, merged); err != nil {
			reportError(report, "", 0, len(fetched), err)
			return emptySummary(), err
		}
	} else if len(appended) > 0 {
		if err := gachastore.AppendJSONL(storePath, appended); err != nil {
			reportError(report, "", 0, len(fetched), err)
			return emptySummary(), err
		}
	}

	if err := gachastore.UpsertUIDMeta(dataDir, GameID, gachastore.UIDMeta{
		UID:       uid,
		Timezone:  8,
		Lang:      cred.Lang,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}); err != nil {
		reportError(report, "", 0, len(fetched), err)
		return emptySummary(), err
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
		Message: fmt.Sprintf("同步完成，新增 %d 条记录（UID: %s）", newCount, uid),
	})

	return GachaSummaryForUID(dataDir, uid)
}

type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = flexString(strings.TrimSpace(s))
		return nil
	}
	var num json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&num); err == nil {
		*f = flexString(strings.TrimSpace(num.String()))
		return nil
	}
	*f = flexString(strings.TrimSpace(string(trimmed)))
	return nil
}

type apiOAuthGrantRequest struct {
	Token   string `json:"token"`
	AppCode string `json:"appCode"`
	Type    int    `json:"type"`
}

type apiTokenResponse struct {
	Status int    `json:"status"`
	Msg    string `json:"msg"`
	Data   *struct {
		Token string `json:"token"`
	} `json:"data"`
}

type apiBindingRole struct {
	ServerID   flexString `json:"serverId"`
	ServerName string     `json:"serverName"`
	NickName   string     `json:"nickName"`
	Nickname   string     `json:"nickname"`
	RoleID     flexString `json:"roleId"`
}

type apiBindingEntry struct {
	UID             flexString       `json:"uid"`
	ChannelMasterID flexString       `json:"channelMasterId"`
	IsOfficial      bool             `json:"isOfficial"`
	Roles           []apiBindingRole `json:"roles"`
}

type apiBindingAppGroup struct {
	AppCode     string            `json:"appCode"`
	BindingList []apiBindingEntry `json:"bindingList"`
}

type apiBindingListResponse struct {
	Status int    `json:"status"`
	Msg    string `json:"msg"`
	Data   *struct {
		List []apiBindingAppGroup `json:"list"`
	} `json:"data"`
}

type apiU8TokenRequest struct {
	UID   string `json:"uid"`
	Token string `json:"token"`
}

// ExchangeAccountToken performs the official Hypergryph CN 3-step exchange in memory:
//  1. POST <ASBaseURL>/user/oauth2/v2/grant -> oauthToken
//  2. GET  <BindingBaseURL>/account/binding/v1/binding_list -> uid, roleId, serverId
//  3. POST <BindingBaseURL>/account/binding/v1/u8_token_by_uid -> u8Token
//
// Security invariant (Mode A): NEVER logs, writes to disk, or embeds any token in returned errors.
func (c *GachaClient) ExchangeAccountToken(ctx context.Context, accountToken string) (Credential, error) {
	accountToken = strings.TrimSpace(accountToken)
	if accountToken == "" {
		return Credential{}, fmt.Errorf("缺少有效的鹰角账号 Token")
	}
	if err := ctx.Err(); err != nil {
		return Credential{}, err
	}

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	userAgent := strings.TrimSpace(c.UserAgent)
	if userAgent == "" {
		userAgent = defaultUserAgent
	}

	baseURL := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	asBase := strings.TrimRight(strings.TrimSpace(c.ASBaseURL), "/")
	if asBase == "" {
		if baseURL != "" && baseURL != DefaultCNGachaBaseURL {
			asBase = baseURL
		} else {
			asBase = DefaultCNASBaseURL
		}
	}
	bindingBase := strings.TrimRight(strings.TrimSpace(c.BindingBaseURL), "/")
	if bindingBase == "" {
		if baseURL != "" && baseURL != DefaultCNGachaBaseURL {
			bindingBase = baseURL
		} else {
			bindingBase = DefaultCNBindingBaseURL
		}
	}

	// Step 1: OAuth2 grant (accountToken -> oauthToken)
	grantBody, grantStatus, err := doPostJSON(ctx, httpClient, asBase+"/user/oauth2/v2/grant", userAgent, apiOAuthGrantRequest{
		Token:   accountToken,
		AppCode: DefaultCNLauncherAppCode,
		Type:    1,
	})
	if err != nil {
		return Credential{}, err
	}
	if grantStatus != http.StatusOK {
		return Credential{}, fmt.Errorf("换取鹰角登录授权失败（HTTP %d）", grantStatus)
	}
	var grantResp apiTokenResponse
	if err := json.Unmarshal(grantBody, &grantResp); err != nil {
		return Credential{}, fmt.Errorf("解析鹰角登录授权响应失败")
	}
	if grantResp.Status != 0 {
		return Credential{}, formatAuthAPIError("换取鹰角登录授权失败", grantResp.Status, grantResp.Msg, accountToken)
	}
	if grantResp.Data == nil || strings.TrimSpace(grantResp.Data.Token) == "" {
		return Credential{}, fmt.Errorf("换取鹰角登录授权失败：未返回有效授权凭证")
	}
	oauthToken := strings.TrimSpace(grantResp.Data.Token)

	// Step 2: Binding list (oauthToken -> uid, roleId, serverId)
	bindingURL := fmt.Sprintf(
		"%s/account/binding/v1/binding_list?token=%s&appCode=%s",
		bindingBase,
		url.QueryEscape(oauthToken),
		url.QueryEscape(DefaultCNEndfieldAppCode),
	)
	bindingBody, bindingStatus, err := doGet(ctx, httpClient, bindingURL, userAgent)
	if err != nil {
		return Credential{}, err
	}
	if bindingStatus != http.StatusOK {
		return Credential{}, fmt.Errorf("获取终末地国服账号绑定信息失败（HTTP %d）", bindingStatus)
	}
	var bindingResp apiBindingListResponse
	if err := json.Unmarshal(bindingBody, &bindingResp); err != nil {
		return Credential{}, fmt.Errorf("解析终末地国服账号绑定信息失败")
	}
	if bindingResp.Status != 0 {
		return Credential{}, formatAuthAPIError("获取终末地国服账号绑定信息失败", bindingResp.Status, bindingResp.Msg, accountToken, oauthToken)
	}
	if bindingResp.Data == nil || len(bindingResp.Data.List) == 0 {
		return Credential{}, errors.New("该鹰角账号下未找到终末地国服角色绑定信息")
	}

	selectedGroup := bindingResp.Data.List[0]
	for _, group := range bindingResp.Data.List {
		if strings.EqualFold(strings.TrimSpace(group.AppCode), DefaultCNEndfieldAppCode) {
			selectedGroup = group
			break
		}
	}

	var (
		selectedBinding apiBindingEntry
		foundBinding    bool
	)
	for _, entry := range selectedGroup.BindingList {
		if strings.TrimSpace(string(entry.UID)) == "" {
			continue
		}
		if entry.IsOfficial || strings.TrimSpace(string(entry.ChannelMasterID)) == "1" {
			selectedBinding = entry
			foundBinding = true
			break
		}
	}
	if !foundBinding {
		for _, entry := range selectedGroup.BindingList {
			if strings.TrimSpace(string(entry.UID)) != "" {
				selectedBinding = entry
				foundBinding = true
				break
			}
		}
	}
	if !foundBinding {
		return Credential{}, errors.New("该鹰角账号下未找到终末地国服角色绑定信息")
	}

	uid := strings.TrimSpace(string(selectedBinding.UID))
	roleID := ""
	serverID := DefaultCNServerID
	if len(selectedBinding.Roles) > 0 {
		roleID = strings.TrimSpace(string(selectedBinding.Roles[0].RoleID))
		if sid := strings.TrimSpace(string(selectedBinding.Roles[0].ServerID)); sid != "" {
			serverID = sid
		}
	}

	// Step 3: U8 token by UID (uid + oauthToken -> u8Token)
	u8Body, u8Status, err := doPostJSON(ctx, httpClient, bindingBase+"/account/binding/v1/u8_token_by_uid", userAgent, apiU8TokenRequest{
		UID:   uid,
		Token: oauthToken,
	})
	if err != nil {
		return Credential{}, err
	}
	if u8Status != http.StatusOK {
		return Credential{}, fmt.Errorf("换取终末地寻访查询凭证失败（HTTP %d）", u8Status)
	}
	var u8Resp apiTokenResponse
	if err := json.Unmarshal(u8Body, &u8Resp); err != nil {
		return Credential{}, fmt.Errorf("解析终末地寻访查询凭证响应失败")
	}
	if u8Resp.Status != 0 {
		return Credential{}, formatAuthAPIError("换取终末地寻访查询凭证失败", u8Resp.Status, u8Resp.Msg, accountToken, oauthToken)
	}
	if u8Resp.Data == nil || strings.TrimSpace(u8Resp.Data.Token) == "" {
		return Credential{}, fmt.Errorf("换取终末地寻访查询凭证失败：未返回有效查询凭证")
	}
	u8Token := strings.TrimSpace(u8Resp.Data.Token)

	return Credential{
		Token:          u8Token,
		ServerID:       serverID,
		Lang:           DefaultCNLang,
		UID:            uid,
		RoleID:         roleID,
		IsAccountToken: false,
	}, nil
}

func doPostJSON(ctx context.Context, httpClient *http.Client, endpoint, userAgent string, bodyObj any) ([]byte, int, error) {
	payload, err := json.Marshal(bodyObj)
	if err != nil {
		return nil, 0, fmt.Errorf("编码请求体失败: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, resp.StatusCode, fmt.Errorf("读取接口响应失败: %w", readErr)
	}
	return body, resp.StatusCode, nil
}

func redactSecrets(s string, secrets ...string) string {
	out := strings.TrimSpace(s)
	for _, secret := range secrets {
		secret = strings.TrimSpace(secret)
		if secret == "" {
			continue
		}
		out = strings.ReplaceAll(out, secret, "[REDACTED]")
		if escaped := url.QueryEscape(secret); escaped != secret {
			out = strings.ReplaceAll(out, escaped, "[REDACTED]")
		}
	}
	return out
}

func formatAuthAPIError(action string, status int, msg string, secrets ...string) error {
	cleanMsg := redactSecrets(msg, secrets...)
	if cleanMsg != "" {
		return fmt.Errorf("%s（status=%d）：%s", action, status, cleanMsg)
	}
	return fmt.Errorf("%s（status=%d）", action, status)
}

type apiRoleListRequest struct {
	Token    string `json:"token"`
	ServerID string `json:"serverId"`
}

type apiRoleListResponse struct {
	Status int    `json:"status"`
	Msg    string `json:"msg"`
	Data   *struct {
		UID   string `json:"uid"`
		Roles []struct {
			RoleID     string `json:"roleId"`
			ServerID   string `json:"serverId"`
			Nickname   string `json:"nickname"`
			NickName   string `json:"nickName"`
			ServerName string `json:"serverName"`
		} `json:"roles"`
	} `json:"data"`
}

func (c *GachaClient) resolveRoleUID(
	ctx context.Context,
	httpClient *http.Client,
	baseURL string,
	userAgent string,
	cred Credential,
) (string, string, error) {
	u8Base := strings.TrimRight(strings.TrimSpace(c.U8BaseURL), "/")
	if u8Base == "" {
		if baseURL == DefaultCNGachaBaseURL {
			u8Base = DefaultCNU8BaseURL
		} else {
			// When BaseURL is injected (e.g. httptest.Server), probe it instead of hitting real internet.
			u8Base = baseURL
		}
	}

	payload, err := json.Marshal(apiRoleListRequest{
		Token:    cred.Token,
		ServerID: cred.ServerID,
	})
	if err != nil {
		return "", "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u8Base+"/game/role/v1/query_role_list", bytes.NewReader(payload))
	if err != nil {
		return "", "", sanitizeError(err)
	}
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("User-Agent", userAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", sanitizeError(err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		return "", "", readErr
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("query_role_list HTTP %d", resp.StatusCode)
	}

	var parsed apiRoleListResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", err
	}
	if parsed.Status != 0 || parsed.Data == nil {
		return "", "", fmt.Errorf("query_role_list status=%d", parsed.Status)
	}

	uid := strings.TrimSpace(parsed.Data.UID)
	roleID := ""
	for _, r := range parsed.Data.Roles {
		if strings.TrimSpace(r.ServerID) == cred.ServerID {
			roleID = strings.TrimSpace(r.RoleID)
			break
		}
	}
	if roleID == "" && len(parsed.Data.Roles) > 0 {
		roleID = strings.TrimSpace(parsed.Data.Roles[0].RoleID)
	}
	return uid, roleID, nil
}

type apiCharMetaResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		Tabs []struct {
			PoolType string `json:"poolType"`
		} `json:"tabs"`
	} `json:"data"`
}

func (c *GachaClient) fetchCharPoolTypes(
	ctx context.Context,
	httpClient *http.Client,
	baseURL string,
	userAgent string,
	cred Credential,
) ([]string, error) {
	q := url.Values{}
	q.Set("lang", cred.Lang)
	q.Set("token", cred.Token)
	q.Set("server_id", cred.ServerID)

	body, statusCode, err := doGet(ctx, httpClient, baseURL+"/api/record/char/meta?"+q.Encode(), userAgent)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, ErrTokenExpired
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("char meta HTTP %d", statusCode)
	}

	var parsed apiCharMetaResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析干员卡池元数据失败: %w", err)
	}
	if parsed.Code != 0 {
		if isAuthError(parsed.Code, parsed.Msg) {
			return nil, ErrTokenExpired
		}
		return nil, fmt.Errorf("干员卡池元数据接口错误 (code=%d): %s", parsed.Code, parsed.Msg)
	}
	if parsed.Data == nil {
		return nil, nil
	}

	var out []string
	seen := make(map[string]struct{})
	for _, tab := range parsed.Data.Tabs {
		pt := strings.TrimSpace(tab.PoolType)
		if pt == "" {
			continue
		}
		if _, dup := seen[pt]; !dup {
			seen[pt] = struct{}{}
			out = append(out, pt)
		}
	}
	return out, nil
}

type apiCharItem struct {
	CharID      string `json:"charId"`
	CharName    string `json:"charName"`
	GachaTs     string `json:"gachaTs"`
	Kind        string `json:"kind"`
	IsFree      bool   `json:"isFree"`
	IsNew       bool   `json:"isNew"`
	PoolID      string `json:"poolId"`
	PoolName    string `json:"poolName"`
	Rarity      int    `json:"rarity"`
	SeqID       string `json:"seqId"`
	PoolVersion int    `json:"poolVersion"`
	PoolType    string `json:"poolType"`
}

type apiCharPageResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		List    []apiCharItem `json:"list"`
		HasMore bool          `json:"hasMore"`
	} `json:"data"`
}

func (c *GachaClient) fetchCharPageWithRetry(
	ctx context.Context,
	httpClient *http.Client,
	baseURL string,
	userAgent string,
	cred Credential,
	poolType string,
	seqID string,
	reqDelay time.Duration,
) ([]apiCharItem, bool, error) {
	q := url.Values{}
	q.Set("lang", cred.Lang)
	q.Set("token", cred.Token)
	q.Set("server_id", cred.ServerID)
	q.Set("pool_type", poolType)
	if seqID != "" {
		q.Set("seq_id", seqID)
	}
	endpoint := baseURL + "/api/record/char?" + q.Encode()

	var lastErr error
	for attempt := 1; attempt <= maxPageRetries; attempt++ {
		body, statusCode, err := doGet(ctx, httpClient, endpoint, userAgent)
		if err == nil {
			if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
				return nil, false, ErrTokenExpired
			}
			if statusCode == http.StatusOK {
				var parsed apiCharPageResponse
				if uerr := json.Unmarshal(body, &parsed); uerr != nil {
					lastErr = fmt.Errorf("解析角色抽卡分页响应失败: %w", uerr)
				} else if parsed.Code != 0 {
					if isAuthError(parsed.Code, parsed.Msg) {
						return nil, false, ErrTokenExpired
					}
					lastErr = fmt.Errorf("角色抽卡接口返回错误 (code=%d): %s", parsed.Code, parsed.Msg)
				} else if parsed.Data == nil {
					return nil, false, nil
				} else {
					return parsed.Data.List, parsed.Data.HasMore, nil
				}
			} else {
				lastErr = fmt.Errorf("角色抽卡接口 HTTP 状态异常: %d", statusCode)
			}
		} else {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, false, err
			}
			lastErr = err
		}

		if attempt < maxPageRetries {
			if err := sleepWithContext(ctx, retryDelay(reqDelay, attempt)); err != nil {
				return nil, false, err
			}
		}
	}
	return nil, false, lastErr
}

type apiWeaponPoolItem struct {
	PoolID   string `json:"poolId"`
	PoolName string `json:"poolName"`
	PoolType string `json:"poolType"`
	Online   bool   `json:"online"`
}

type apiWeaponPoolListResponse struct {
	Code int                 `json:"code"`
	Msg  string              `json:"msg"`
	Data []apiWeaponPoolItem `json:"data"`
}

func (c *GachaClient) fetchWeaponPoolsWithRetry(
	ctx context.Context,
	httpClient *http.Client,
	baseURL string,
	userAgent string,
	cred Credential,
	reqDelay time.Duration,
) ([]apiWeaponPoolItem, error) {
	q := url.Values{}
	q.Set("lang", cred.Lang)
	q.Set("token", cred.Token)
	q.Set("server_id", cred.ServerID)
	endpoint := baseURL + "/api/record/weapon/pool?" + q.Encode()

	var lastErr error
	for attempt := 1; attempt <= maxPageRetries; attempt++ {
		body, statusCode, err := doGet(ctx, httpClient, endpoint, userAgent)
		if err == nil {
			if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
				return nil, ErrTokenExpired
			}
			if statusCode == http.StatusOK {
				var parsed apiWeaponPoolListResponse
				if uerr := json.Unmarshal(body, &parsed); uerr != nil {
					lastErr = fmt.Errorf("解析武器池列表响应失败: %w", uerr)
				} else if parsed.Code != 0 {
					if isAuthError(parsed.Code, parsed.Msg) {
						return nil, ErrTokenExpired
					}
					lastErr = fmt.Errorf("获取武器池列表失败 (code=%d): %s", parsed.Code, parsed.Msg)
				} else {
					return parsed.Data, nil
				}
			} else {
				lastErr = fmt.Errorf("获取武器池列表 HTTP 状态异常: %d", statusCode)
			}
		} else {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			lastErr = err
		}

		if attempt < maxPageRetries {
			if err := sleepWithContext(ctx, retryDelay(reqDelay, attempt)); err != nil {
				return nil, err
			}
		}
	}
	return nil, lastErr
}

type apiWeaponItem struct {
	PoolID      string `json:"poolId"`
	PoolName    string `json:"poolName"`
	WeaponID    string `json:"weaponId"`
	WeaponName  string `json:"weaponName"`
	WeaponType  string `json:"weaponType"`
	Rarity      int    `json:"rarity"`
	IsNew       bool   `json:"isNew"`
	GachaTs     string `json:"gachaTs"`
	SeqID       string `json:"seqId"`
	Kind        string `json:"kind"`
	PoolVersion int    `json:"poolVersion"`
	PoolType    string `json:"poolType"`
}

type apiWeaponPageResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		List    []apiWeaponItem `json:"list"`
		HasMore bool            `json:"hasMore"`
	} `json:"data"`
}

func (c *GachaClient) fetchWeaponPageWithRetry(
	ctx context.Context,
	httpClient *http.Client,
	baseURL string,
	userAgent string,
	cred Credential,
	extraParams map[string]string,
	seqID string,
	reqDelay time.Duration,
) ([]apiWeaponItem, bool, error) {
	q := url.Values{}
	q.Set("lang", cred.Lang)
	q.Set("token", cred.Token)
	q.Set("server_id", cred.ServerID)
	for k, v := range extraParams {
		q.Set(k, v)
	}
	if seqID != "" {
		q.Set("seq_id", seqID)
	}
	endpoint := baseURL + "/api/record/weapon?" + q.Encode()

	var lastErr error
	for attempt := 1; attempt <= maxPageRetries; attempt++ {
		body, statusCode, err := doGet(ctx, httpClient, endpoint, userAgent)
		if err == nil {
			if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
				return nil, false, ErrTokenExpired
			}
			if statusCode == http.StatusOK {
				var parsed apiWeaponPageResponse
				if uerr := json.Unmarshal(body, &parsed); uerr != nil {
					lastErr = fmt.Errorf("解析武器抽卡分页响应失败: %w", uerr)
				} else if parsed.Code != 0 {
					if isAuthError(parsed.Code, parsed.Msg) {
						return nil, false, ErrTokenExpired
					}
					lastErr = fmt.Errorf("武器抽卡接口返回错误 (code=%d): %s", parsed.Code, parsed.Msg)
				} else if parsed.Data == nil {
					return nil, false, nil
				} else {
					return parsed.Data.List, parsed.Data.HasMore, nil
				}
			} else {
				lastErr = fmt.Errorf("武器抽卡接口 HTTP 状态异常: %d", statusCode)
			}
		} else {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, false, err
			}
			lastErr = err
		}

		if attempt < maxPageRetries {
			if err := sleepWithContext(ctx, retryDelay(reqDelay, attempt)); err != nil {
				return nil, false, err
			}
		}
	}
	return nil, false, lastErr
}

func doGet(ctx context.Context, httpClient *http.Client, endpoint, userAgent string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, sanitizeError(err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, resp.StatusCode, fmt.Errorf("读取抽卡接口响应失败: %w", readErr)
	}
	return body, resp.StatusCode, nil
}

// sanitizeError strips *url.Error URL strings so tokens in query parameters never leak into error messages.
func sanitizeError(err error) error {
	if err == nil {
		return nil
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return fmt.Errorf("请求终末地抽卡接口失败: %w", uerr.Err)
	}
	return err
}

func isAuthError(code int, msg string) bool {
	if code == 401 || code == 403 || code == 10001 || code == 10002 {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(msg))
	return strings.Contains(lower, "token") ||
		strings.Contains(lower, "auth") ||
		strings.Contains(lower, "expired") ||
		strings.Contains(lower, "unauthorized")
}

func retryDelay(reqDelay time.Duration, attempt int) time.Duration {
	base := reqDelay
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

type recordKey struct {
	PoolKind string
	SeqID    string
}

func normalizeRecord(r Record) Record {
	r.SeqID = strings.TrimSpace(r.SeqID)
	r.PoolKind = strings.ToLower(strings.TrimSpace(r.PoolKind))
	if r.PoolKind != PoolKindWeapon {
		r.PoolKind = PoolKindCharacter
	}
	r.PoolType = strings.TrimSpace(r.PoolType)
	r.PoolID = strings.TrimSpace(r.PoolID)
	r.PoolName = strings.TrimSpace(r.PoolName)
	r.ItemID = strings.TrimSpace(r.ItemID)
	r.ItemName = strings.TrimSpace(r.ItemName)
	r.WeaponType = strings.TrimSpace(r.WeaponType)
	r.GachaTs = strings.TrimSpace(r.GachaTs)
	r.Kind = strings.TrimSpace(r.Kind)

	if r.PoolKind == PoolKindCharacter && r.PoolType == "" {
		r.PoolType = inferCharacterPoolType(r.PoolID, r.PoolName)
	}
	if r.PoolKind == PoolKindWeapon && r.PoolType == "" {
		r.PoolType = resolveWeaponPoolType(r.PoolID)
	}
	return r
}

func inferCharacterPoolType(poolID, poolName string) string {
	id := strings.ToLower(strings.TrimSpace(poolID))
	switch {
	case strings.HasPrefix(id, "special"):
		return PoolTypeCharSpecial
	case strings.HasPrefix(id, "rerun"):
		return PoolTypeCharRerun
	case strings.HasPrefix(id, "joint"):
		return PoolTypeCharJoint
	case strings.Contains(id, "beginner") || strings.Contains(id, "newbie"):
		return PoolTypeCharBeginner
	case strings.Contains(id, "standard") || strings.Contains(id, "constant"):
		return PoolTypeCharStandard
	}
	switch strings.TrimSpace(poolName) {
	case "重构寻访":
		return PoolTypeCharRerun
	case "辉光庆典":
		return PoolTypeCharJoint
	case "基础寻访":
		return PoolTypeCharStandard
	case "启程寻访":
		return PoolTypeCharBeginner
	default:
		return PoolTypeCharSpecial
	}
}

func resolveWeaponPoolType(poolID string) string {
	v := strings.ToLower(strings.TrimSpace(poolID))
	if strings.Contains(v, WeaponPoolTypeConstant) {
		return WeaponPoolTypeConstant
	}
	if strings.HasPrefix(v, "rerun") || strings.Contains(v, "rerun_") {
		return WeaponPoolTypeRerun
	}
	return WeaponPoolTypeSpecial
}

func isRerunWeaponPool(poolID, poolType string) bool {
	if strings.EqualFold(strings.TrimSpace(poolType), WeaponPoolTypeRerun) {
		return true
	}
	return resolveWeaponPoolType(poolID) == WeaponPoolTypeRerun
}

func isGiftRecord(r Record) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Kind)), "gift")
}

// compareSeqID compares two seqIds numerically when both are pure ASCII digits (avoiding int64 overflow),
// falling back to lexicographical comparison otherwise.
func compareSeqID(a, b string) int {
	if a == b {
		return 0
	}
	aDigits := isASCIIUint(a)
	bDigits := isASCIIUint(b)
	if aDigits && bDigits {
		na := strings.TrimLeft(a, "0")
		nb := strings.TrimLeft(b, "0")
		if len(na) != len(nb) {
			if len(na) < len(nb) {
				return -1
			}
			return 1
		}
		return strings.Compare(na, nb)
	}
	if aDigits != bDigits {
		if aDigits {
			return 1
		}
		return -1
	}
	return strings.Compare(a, b)
}

func isASCIIUint(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareRecordOrder(a, b Record) int {
	if cmp := compareSeqID(a.SeqID, b.SeqID); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.PoolKind, b.PoolKind)
}

// MergeRecords merges incoming Endfield records into existing records.
// It deduplicates by (PoolKind, SeqID) and sorts ascending by numeric SeqID.
//
// When existing is already sorted & deduplicated and every newly added record strictly follows
// the maximum existing record in sort order, needsRewrite is false and appended contains the
// exact newly added records in ascending order for O(new) gachastore.AppendJSONL.
// Otherwise, needsRewrite is true and callers should use gachastore.WriteJSONLAtomic.
func MergeRecords(existing, incoming []Record) (merged []Record, appended []Record, needsRewrite bool) {
	seen := make(map[recordKey]struct{}, len(existing)+len(incoming))
	cleanExisting := make([]Record, 0, len(existing))
	existingUnordered := false
	var maxExisting Record
	hasMaxExisting := false

	for _, raw := range existing {
		r := normalizeRecord(raw)
		if r.SeqID == "" {
			existingUnordered = true
			continue
		}
		key := recordKey{PoolKind: r.PoolKind, SeqID: r.SeqID}
		if _, dup := seen[key]; dup {
			existingUnordered = true
			continue
		}
		seen[key] = struct{}{}
		if len(cleanExisting) > 0 && compareRecordOrder(cleanExisting[len(cleanExisting)-1], r) >= 0 {
			existingUnordered = true
		}
		if !hasMaxExisting || compareRecordOrder(r, maxExisting) > 0 {
			maxExisting = r
			hasMaxExisting = true
		}
		cleanExisting = append(cleanExisting, r)
	}

	newRecords := make([]Record, 0, len(incoming))
	allStrictlyAfter := true
	for _, raw := range incoming {
		r := normalizeRecord(raw)
		if r.SeqID == "" {
			continue
		}
		key := recordKey{PoolKind: r.PoolKind, SeqID: r.SeqID}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if hasMaxExisting && compareRecordOrder(r, maxExisting) <= 0 {
			allStrictlyAfter = false
		}
		newRecords = append(newRecords, r)
	}

	sort.Slice(newRecords, func(i, j int) bool {
		return compareRecordOrder(newRecords[i], newRecords[j]) < 0
	})

	if !existingUnordered && allStrictlyAfter {
		merged = make([]Record, 0, len(cleanExisting)+len(newRecords))
		merged = append(merged, cleanExisting...)
		merged = append(merged, newRecords...)
		return merged, newRecords, false
	}

	merged = make([]Record, 0, len(cleanExisting)+len(newRecords))
	merged = append(merged, cleanExisting...)
	merged = append(merged, newRecords...)
	sort.Slice(merged, func(i, j int) bool {
		return compareRecordOrder(merged[i], merged[j]) < 0
	})
	return merged, nil, true
}

// GachaSummary implements games.GachaProvider by returning the gacha summary
// for the most recently updated local Endfield UID.
func (g *Game) GachaSummary(dataDir string) (model.GachaSummary, error) {
	return GachaSummary(dataDir)
}

// GachaSummaryForUID returns the gacha summary for a specific UID on *Game.
func (g *Game) GachaSummaryForUID(dataDir, uid string) (model.GachaSummary, error) {
	return GachaSummaryForUID(dataDir, uid)
}

// GachaSummary returns the local gacha summary for the most recently updated Endfield UID.
// If no local UIDs exist yet, an initialized empty summary is returned with nil error.
func GachaSummary(dataDir string) (model.GachaSummary, error) {
	meta, err := gachastore.LoadMeta(dataDir)
	if err != nil {
		return emptySummary(), err
	}

	entries := meta.Games[GameID]
	if len(entries) == 0 {
		return emptySummary(), nil
	}

	selected := entries[0]
	for _, entry := range entries[1:] {
		if entry.UpdatedAt > selected.UpdatedAt {
			selected = entry
		}
	}
	return GachaSummaryForUID(dataDir, selected.UID)
}

// GachaSummaryForUID computes total pulls, per-pool 6-star pity statistics, and 6-star highlights for uid.
// Per unified top-rarity UI conventions, 6-star counts are stored in model.PoolSummary.FiveStarCount
// and average pulls per 6-star in model.PoolSummary.AvgFiveStar.
func GachaSummaryForUID(dataDir, uid string) (model.GachaSummary, error) {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return GachaSummary(dataDir)
	}

	meta, err := gachastore.LoadMeta(dataDir)
	if err != nil {
		return emptySummary(), err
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

func summarizeRecords(uid string, uids []string, updatedAt string, records []Record) model.GachaSummary {
	sortedRecs, _, _ := MergeRecords(nil, records)

	charByType := make(map[string][]Record, len(charPoolSpecs))
	var weaponRecs []Record

	for _, rec := range sortedRecs {
		if isGiftRecord(rec) {
			continue
		}
		if rec.PoolKind == PoolKindWeapon {
			weaponRecs = append(weaponRecs, rec)
			continue
		}
		pt := rec.PoolType
		if pt == "" {
			pt = inferCharacterPoolType(rec.PoolID, rec.PoolName)
		}
		charByType[pt] = append(charByType[pt], rec)
	}

	pools := make([]model.PoolSummary, 0, len(charPoolSpecs)+1)
	totalPulls := 0

	for _, spec := range charPoolSpecs {
		poolRecs := charByType[spec.Key]
		summary := summarizeCharacterPool(spec, poolRecs)
		totalPulls += summary.Total
		pools = append(pools, summary)
	}

	weaponSummary := summarizeWeaponPool(weaponRecs)
	totalPulls += weaponSummary.Total
	pools = append(pools, weaponSummary)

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

func summarizeCharacterPool(spec poolSpec, poolRecs []Record) model.PoolSummary {
	pity := 0
	sixStarCount := 0
	paidSixStarCount := 0
	sixStarPitySum := 0
	highlights := make([]model.HighlightItem, 0)
	lastJointPoolID := ""

	for _, rec := range poolRecs {
		// Joint banners do not carry pity across distinct poolIds (per bhaoo/endfield-gacha).
		if spec.Key == PoolTypeCharJoint && lastJointPoolID != "" && rec.PoolID != lastJointPoolID {
			pity = 0
		}
		if rec.PoolID != "" {
			lastJointPoolID = rec.PoolID
		}

		if !rec.IsFree {
			pity++
		}

		if rec.Rarity == TopRarity {
			sixStarCount++
			recordedPity := pity
			if rec.IsFree {
				recordedPity = 0
			} else {
				paidSixStarCount++
				sixStarPitySum += pity
			}
			poolLabel := rec.PoolName
			if poolLabel == "" {
				poolLabel = spec.Name
			}
			highlights = append(highlights, model.HighlightItem{
				Name:     rec.ItemName,
				Rank:     TopRarity,
				Pity:     recordedPity,
				Time:     formatGachaTs(rec.GachaTs),
				Pool:     poolLabel,
				ItemType: "干员",
			})
			if !rec.IsFree {
				pity = 0
			}
		}
	}

	reverseHighlights(highlights)

	avg := 0.0
	if paidSixStarCount > 0 {
		avg = math.Round(float64(sixStarPitySum)/float64(paidSixStarCount)*100) / 100
	}

	return model.PoolSummary{
		PoolKey:       spec.Key,
		PoolName:      spec.Name,
		Total:         len(poolRecs),
		CurrentPity:   pity,
		MaxPity:       spec.MaxPity,
		FiveStarCount: sixStarCount,
		AvgFiveStar:   avg,
		Items:         highlights,
	}
}

func summarizeWeaponPool(weaponRecs []Record) model.PoolSummary {
	type weaponHighlight struct {
		seqID string
		item  model.HighlightItem
	}

	byPoolID := make(map[string][]Record)
	poolOrder := make([]string, 0)
	latestPoolID := ""

	for _, rec := range weaponRecs {
		pid := rec.PoolID
		if pid == "" {
			pid = "weapon"
		}
		if _, exists := byPoolID[pid]; !exists {
			poolOrder = append(poolOrder, pid)
		}
		byPoolID[pid] = append(byPoolID[pid], rec)
		latestPoolID = pid
	}

	sixStarCount := 0
	sixStarPitySum := 0
	currentPity := 0
	var rawHighlights []weaponHighlight

	for _, pid := range poolOrder {
		recs := byPoolID[pid]
		isRerun := resolveWeaponPoolType(pid) == WeaponPoolTypeRerun
		pity := 0
		lastVersion := 0
		hasVersion := false

		for _, rec := range recs {
			if isRerun && rec.PoolVersion > 0 {
				if hasVersion && rec.PoolVersion != lastVersion {
					pity = 0
				}
				lastVersion = rec.PoolVersion
				hasVersion = true
			}
			pity++
			if rec.Rarity == TopRarity {
				sixStarCount++
				sixStarPitySum += pity
				poolLabel := rec.PoolName
				if poolLabel == "" {
					poolLabel = pid
				}
				rawHighlights = append(rawHighlights, weaponHighlight{
					seqID: rec.SeqID,
					item: model.HighlightItem{
						Name:     rec.ItemName,
						Rank:     TopRarity,
						Pity:     pity,
						Time:     formatGachaTs(rec.GachaTs),
						Pool:     poolLabel,
						ItemType: "武器",
					},
				})
				pity = 0
			}
		}

		if pid == latestPoolID {
			currentPity = pity
		}
	}

	// Sort weapon 6-star highlights newest-first by SeqID.
	sort.Slice(rawHighlights, func(i, j int) bool {
		return compareSeqID(rawHighlights[i].seqID, rawHighlights[j].seqID) > 0
	})
	highlights := make([]model.HighlightItem, len(rawHighlights))
	for i, h := range rawHighlights {
		highlights[i] = h.item
	}

	avg := 0.0
	if sixStarCount > 0 {
		avg = math.Round(float64(sixStarPitySum)/float64(sixStarCount)*100) / 100
	}

	return model.PoolSummary{
		PoolKey:       PoolKindWeapon,
		PoolName:      "武器申领",
		Total:         len(weaponRecs),
		CurrentPity:   currentPity,
		MaxPity:       WeaponSmallPityMax,
		FiveStarCount: sixStarCount,
		AvgFiveStar:   avg,
		Items:         highlights,
	}
}

func reverseHighlights(items []model.HighlightItem) {
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
}

var cnLocation = time.FixedZone("CST", 8*3600)

func formatGachaTs(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if isASCIIUint(raw) {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if len(raw) >= 13 {
				return time.UnixMilli(v).In(cnLocation).Format("2006-01-02 15:04:05")
			}
			if len(raw) >= 10 {
				return time.Unix(v, 0).In(cnLocation).Format("2006-01-02 15:04:05")
			}
		}
	}
	return raw
}

// ExportJSONFile exports local Endfield CN gacha records for uid to filePath as a clean ExportDocument.
// If uid is empty, the most recently updated local Endfield UID is exported.
func ExportJSONFile(dataDir, uid, filePath string) error {
	meta, err := gachastore.LoadMeta(dataDir)
	if err != nil {
		return err
	}

	targetUID := strings.TrimSpace(uid)
	if targetUID == "" {
		entries := meta.Games[GameID]
		if len(entries) == 0 {
			return fmt.Errorf("本地暂无可导出的终末地抽卡记录")
		}
		selected := entries[0]
		for _, entry := range entries[1:] {
			if entry.UpdatedAt > selected.UpdatedAt {
				selected = entry
			}
		}
		targetUID = selected.UID
	}

	records, err := gachastore.ReadJSONL[Record](gachastore.FilePath(dataDir, GameID, targetUID))
	if err != nil {
		return err
	}
	hasMeta := false
	for _, entry := range meta.Games[GameID] {
		if entry.UID == targetUID {
			hasMeta = true
			break
		}
	}
	if len(records) == 0 && !hasMeta {
		return fmt.Errorf("未找到 UID %s 的终末地抽卡记录", targetUID)
	}

	sortedRecs, _, _ := MergeRecords(nil, records)
	if sortedRecs == nil {
		sortedRecs = []Record{}
	}

	doc := ExportDocument{
		SchemaVersion: ExportSchemaVersion,
		App:           ExportAppName,
		ExportedAt:    time.Now().Format(time.RFC3339),
		UID:           targetUID,
		Records:       sortedRecs,
	}

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化导出文件失败: %w", err)
	}
	raw = append(raw, '\n')

	if dir := filepath.Dir(filePath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建导出目录失败: %w", err)
		}
	}
	if err := os.WriteFile(filePath, raw, 0o644); err != nil {
		return fmt.Errorf("写入导出文件失败: %w", err)
	}
	return nil
}

// ImportJSONFile imports an ExportDocument JSON file into local JSONL storage,
// merging and deduplicating with existing records for that UID, and returns the updated summary.
func ImportJSONFile(dataDir, filePath string) (model.GachaSummary, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return emptySummary(), fmt.Errorf("读取终末地导出文件失败: %w", err)
	}

	var doc ExportDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return emptySummary(), fmt.Errorf("解析终末地导出文件失败: %w", err)
	}

	uid := strings.TrimSpace(doc.UID)
	if uid == "" {
		return emptySummary(), fmt.Errorf("终末地导出文件缺少 uid 字段")
	}
	if doc.SchemaVersion <= 0 {
		return emptySummary(), fmt.Errorf("无效的终末地导出文件版本 (schemaVersion=%d)", doc.SchemaVersion)
	}

	storePath := gachastore.FilePath(dataDir, GameID, uid)
	existing, err := gachastore.ReadJSONL[Record](storePath)
	if err != nil {
		return emptySummary(), err
	}

	merged, appended, needsRewrite := MergeRecords(existing, doc.Records)
	if needsRewrite {
		if err := gachastore.WriteJSONLAtomic(storePath, merged); err != nil {
			return emptySummary(), err
		}
	} else if len(appended) > 0 {
		if err := gachastore.AppendJSONL(storePath, appended); err != nil {
			return emptySummary(), err
		}
	}

	if err := gachastore.UpsertUIDMeta(dataDir, GameID, gachastore.UIDMeta{
		UID:       uid,
		Timezone:  8,
		Lang:      DefaultCNLang,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}); err != nil {
		return emptySummary(), err
	}

	return GachaSummaryForUID(dataDir, uid)
}

func emptyPools() []model.PoolSummary {
	pools := make([]model.PoolSummary, 0, len(charPoolSpecs)+1)
	for _, spec := range charPoolSpecs {
		pools = append(pools, model.PoolSummary{
			PoolKey:  spec.Key,
			PoolName: spec.Name,
			MaxPity:  spec.MaxPity,
			Items:    []model.HighlightItem{},
		})
	}
	pools = append(pools, model.PoolSummary{
		PoolKey:  PoolKindWeapon,
		PoolName: "武器申领",
		MaxPity:  WeaponSmallPityMax,
		Items:    []model.HighlightItem{},
	})
	return pools
}

func emptySummary() model.GachaSummary {
	return model.GachaSummary{
		Game:  GameID,
		UIDs:  []string{},
		Pools: emptyPools(),
	}
}

func makeProgressReporter(progress func(model.SyncProgress)) func(model.SyncProgress) {
	return func(p model.SyncProgress) {
		if progress != nil {
			progress(p)
		}
	}
}

func reportError(report func(model.SyncProgress), pool string, page, fetched int, err error) {
	report(model.SyncProgress{
		Game:    GameID,
		Stage:   "error",
		Pool:    pool,
		Page:    page,
		Fetched: fetched,
		Done:    true,
		Error:   err.Error(),
		Message: err.Error(),
	})
}
