//go:build windows

package endfield

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"

	"aether/internal/downloader"
	"aether/internal/hpatch"
	"aether/internal/model"
)

const (
	// CNAPIBaseURL is the Hypergryph CN official launcher API base URL.
	// Verified from Hi3Helper.Plugin.Hypergryph EndfieldCnPresetConfig.cs.
	CNAPIBaseURL = "https://launcher.hypergryph.com/api"
	// CNBatchProxyPath is the batch proxy endpoint path under CNAPIBaseURL.
	CNBatchProxyPath = "/proxy/batch_proxy"
	// CNAppCode is the Hypergryph CN official Arknights: Endfield appcode.
	CNAppCode = "6LL0KJuqHBVz33WK"
	// CNLauncherAppCode is the Hypergryph CN official launcher appcode.
	CNLauncherAppCode = "abYeZZ16BPluCFyT"
	// CNChannel is the Hypergryph CN official channel ID.
	CNChannel = "1"
	// CNSubChannel is the Hypergryph CN official sub_channel ID.
	CNSubChannel = "1"
	// CNBatchSeq is the default sequence number used by the CN official launcher batch_proxy request.
	CNBatchSeq = "5"
	// GameFilesManifestName is the per-file integrity manifest stored under pkg.file_path.
	GameFilesManifestName = "game_files"
	// VersionFallbackFileName is an optional plaintext version marker checked if config.ini is absent.
	VersionFallbackFileName = "version"

	// OfficialLauncherFallbackHint is shown when automatic check, verify, or update fails.
	OfficialLauncherFallbackHint = "请点击「打开官方启动器」改用鹰角启动器更新"

	updaterUserAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	httpMaxRetryAttempt = 3
)

var httpRetryBackoffs = []time.Duration{
	200 * time.Millisecond,
	500 * time.Millisecond,
}

// Hypergryph CN launcher AES-256-CBC key & IV used for local config.ini and CDN game_files manifests.
// Verified from Hi3Helper.Plugin.Hypergryph HgCrypto.cs.
var (
	hgAESKey = []byte{
		0xC0, 0xF3, 0x0E, 0x1C, 0xE7, 0x63, 0xBB, 0xC2, 0x1C, 0xC3, 0x55, 0xA3, 0x43, 0x03, 0xAC, 0x50,
		0x39, 0x94, 0x44, 0xBF, 0xF6, 0x8C, 0x4A, 0x22, 0xAF, 0x39, 0x8C, 0x0A, 0x16, 0x6E, 0xE1, 0x43,
	}
	hgAESIV = []byte{
		0x33, 0x46, 0x78, 0x61, 0x19, 0x27, 0x50, 0x64, 0x95, 0x01, 0x93, 0x72, 0x64, 0x60, 0x84, 0x00,
	}
)

// UpdaterClient queries Hypergryph CN official launcher APIs and executes Endfield verify/repair/update tasks.
// BaseURL, HTTPClient, and PatchRunner can be overridden for local httptest unit testing.
type UpdaterClient struct {
	BaseURL         string
	AppCode         string
	LauncherAppCode string
	Channel         string
	SubChannel      string
	Seq             string
	HTTPClient      *http.Client
	PatchRunner     func(ctx context.Context, oldPath, diffFile, outPath string) error
}

// NewUpdaterClient creates an UpdaterClient configured for Arknights: Endfield CN official server.
func NewUpdaterClient() *UpdaterClient {
	return &UpdaterClient{
		BaseURL:         CNAPIBaseURL,
		AppCode:         CNAppCode,
		LauncherAppCode: CNLauncherAppCode,
		Channel:         CNChannel,
		SubChannel:      CNSubChannel,
		Seq:             CNBatchSeq,
		HTTPClient:      &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *UpdaterClient) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *UpdaterClient) batchProxyURL() string {
	base := CNAPIBaseURL
	if c != nil && strings.TrimSpace(c.BaseURL) != "" {
		base = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	}
	if strings.HasSuffix(base, "/batch_proxy") {
		return base
	}
	return base + CNBatchProxyPath
}

func (c *UpdaterClient) appCode() string {
	if c != nil && strings.TrimSpace(c.AppCode) != "" {
		return strings.TrimSpace(c.AppCode)
	}
	return CNAppCode
}

func (c *UpdaterClient) launcherAppCode() string {
	if c != nil && strings.TrimSpace(c.LauncherAppCode) != "" {
		return strings.TrimSpace(c.LauncherAppCode)
	}
	return CNLauncherAppCode
}

func (c *UpdaterClient) channel() string {
	if c != nil && strings.TrimSpace(c.Channel) != "" {
		return strings.TrimSpace(c.Channel)
	}
	return CNChannel
}

func (c *UpdaterClient) subChannel() string {
	if c != nil && strings.TrimSpace(c.SubChannel) != "" {
		return strings.TrimSpace(c.SubChannel)
	}
	return CNSubChannel
}

func (c *UpdaterClient) seq() string {
	if c != nil && strings.TrimSpace(c.Seq) != "" {
		return strings.TrimSpace(c.Seq)
	}
	return CNBatchSeq
}

// Hypergryph batch_proxy wire types (verified from EndfieldCnPresetConfig / HgApiStructs / LLauncher).

type hgBatchRequest struct {
	Seq       string           `json:"seq"`
	ProxyReqs []hgProxyRequest `json:"proxy_reqs"`
}

type hgProxyRequest struct {
	Kind             string              `json:"kind"`
	GetLatestGameReq *hgGetLatestGameReq `json:"get_latest_game_req,omitempty"`
}

type hgGetLatestGameReq struct {
	AppCode         string `json:"appcode"`
	LauncherAppCode string `json:"launcher_appcode,omitempty"`
	Channel         string `json:"channel"`
	SubChannel      string `json:"sub_channel"`
	Version         string `json:"version"`
}

type hgBatchResponse struct {
	ProxyRsps []hgProxyResponse `json:"proxy_rsps"`
}

type hgProxyResponse struct {
	Kind             string              `json:"kind"`
	GetLatestGameRsp *hgGetLatestGameRsp `json:"get_latest_game_rsp"`
}

type hgGetLatestGameRsp struct {
	Action         int          `json:"action"`
	Version        string       `json:"version"`
	RequestVersion string       `json:"request_version"`
	Pkg            *hgPkgInfo   `json:"pkg"`
	Patch          *hgPatchInfo `json:"patch"`
}

type hgPkgInfo struct {
	Packs        []hgPack `json:"packs"`
	TotalSize    string   `json:"total_size"`
	GameFilesMD5 string   `json:"game_files_md5"`
	FilePath     string   `json:"file_path"`
}

type hgPack struct {
	URL         string `json:"url"`
	MD5         string `json:"md5"`
	PackageSize string `json:"package_size"`
}

type hgPatchInfo struct {
	URL                  string   `json:"url"`
	MD5                  string   `json:"md5"`
	PackageSize          string   `json:"package_size"`
	TotalSize            string   `json:"total_size"`
	FileID               string   `json:"file_id"`
	Patches              []hgPack `json:"patches"`
	Version              string   `json:"version"`
	CDKey                string   `json:"cd_key"`
	V2PatchInfoURL       string   `json:"v2_patch_info_url"`
	V2PatchInfoSize      string   `json:"v2_patch_info_size"`
	V2PatchInfoMD5       string   `json:"v2_patch_info_md5"`
	V2VerifyFilesURL     string   `json:"v2_verify_files_url"`
	V2VerifyFilesSize    string   `json:"v2_verify_files_size"`
	V2VerifyFilesMD5     string   `json:"v2_verify_files_md5"`
	V2VerifyCategoryList []string `json:"v2_verify_category_list"`
}

// ManifestEntry represents one file record in Hypergryph's game_files integrity manifest.
type ManifestEntry struct {
	Path string
	MD5  string
	Size int64
}

type rawManifestNode struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	MD5      string `json:"md5"`
	Size     *int64 `json:"size"`
	FileSize *int64 `json:"file_size"`
}

type rawManifestWrapper struct {
	Files []rawManifestNode `json:"files"`
}

// EncryptHypergryphData encrypts plaintext bytes with the Hypergryph CN AES-256-CBC PKCS#7 cipher.
func EncryptHypergryphData(plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(hgAESKey)
	if err != nil {
		return nil, err
	}
	padLen := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := make([]byte, len(plain)+padLen)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, hgAESIV).CryptBlocks(out, padded)
	return out, nil
}

// DecryptHypergryphData decrypts ciphertext bytes with the Hypergryph CN AES-256-CBC PKCS#7 cipher.
func DecryptHypergryphData(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid AES-256-CBC ciphertext length: %d", len(ciphertext))
	}
	block, err := aes.NewCipher(hgAESKey)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, hgAESIV).CryptBlocks(plain, ciphertext)

	padLen := int(plain[len(plain)-1])
	if padLen == 0 || padLen > aes.BlockSize || padLen > len(plain) {
		return nil, fmt.Errorf("invalid PKCS#7 padding")
	}
	for i := len(plain) - padLen; i < len(plain); i++ {
		if int(plain[i]) != padLen {
			return nil, fmt.Errorf("invalid PKCS#7 padding bytes")
		}
	}
	return plain[:len(plain)-padLen], nil
}

// CompareVersions compares two dot-separated version strings (e.g. "1.2.0" vs "1.10.0") numerically.
// Returns -1 if a < b, 0 if a == b, and +1 if a > b.
func CompareVersions(a, b string) int {
	pa := parseVersionParts(a)
	pb := parseVersionParts(b)
	maxLen := len(pa)
	if len(pb) > maxLen {
		maxLen = len(pb)
	}
	for i := 0; i < maxLen; i++ {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func parseVersionParts(raw string) []int {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+_ "); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err == nil {
			out[i] = n
		}
	}
	return out
}

// ReadLocalVersion reads the locally installed Endfield version from config.ini
// (supporting both Hypergryph AES-256-CBC encrypted and plaintext INI formats),
// falling back to a plaintext version file if present.
func ReadLocalVersion(gameDir string) string {
	if !ValidateDir(gameDir) {
		return ""
	}
	cfgPath := filepath.Join(gameDir, ConfigFileName)
	if raw, err := os.ReadFile(cfgPath); err == nil && len(raw) > 0 {
		content, _ := decodeConfigContent(raw)
		if v := extractVersionFromINI(content); v != "" {
			return v
		}
	}
	verPath := filepath.Join(gameDir, VersionFallbackFileName)
	if raw, err := os.ReadFile(verPath); err == nil {
		v := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
		if v != "" {
			return v
		}
	}
	return ""
}

// decodeConfigContent decodes config.ini bytes, automatically handling Hypergryph AES-256-CBC encryption
// or plaintext UTF-8 INI. Returns the decoded text and whether the source was encrypted.
func decodeConfigContent(raw []byte) (string, bool) {
	if dec, err := DecryptHypergryphData(raw); err == nil && utf8.Valid(dec) {
		s := string(dec)
		if extractVersionFromINI(s) != "" || strings.Contains(s, "=") {
			return s, true
		}
	}
	return string(raw), false
}

func extractVersionFromINI(content string) string {
	sections := model.ParseINI(content)
	for _, secName := range []string{"general", ""} {
		sec, ok := sections[secName]
		if !ok {
			continue
		}
		if v := strings.TrimSpace(sec["version"]); v != "" {
			return v
		}
		if v := strings.TrimSpace(sec["game_version"]); v != "" {
			return v
		}
	}
	for _, sec := range sections {
		if v := strings.TrimSpace(sec["version"]); v != "" {
			return v
		}
		if v := strings.TrimSpace(sec["game_version"]); v != "" {
			return v
		}
	}
	return ""
}

// ParseGameFilesManifest parses a Hypergryph game_files manifest (AES-256-CBC encrypted or plaintext).
// Supports newline-delimited JSON objects, JSON arrays, or {"files":[...]} payloads.
func ParseGameFilesManifest(raw []byte) ([]ManifestEntry, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("校验清单 game_files 为空")
	}

	text := ""
	if dec, err := DecryptHypergryphData(raw); err == nil && utf8.Valid(dec) && looksLikeManifestText(string(dec)) {
		text = string(dec)
	} else if utf8.Valid(raw) && looksLikeManifestText(string(raw)) {
		text = string(raw)
	} else {
		return nil, fmt.Errorf("无法解密或识别校验清单 game_files 格式")
	}

	text = strings.TrimSpace(strings.TrimPrefix(text, "\uFEFF"))
	var nodes []rawManifestNode

	switch {
	case strings.HasPrefix(text, "["):
		if err := json.Unmarshal([]byte(text), &nodes); err != nil {
			return nil, fmt.Errorf("解析校验清单 JSON 数组失败: %w", err)
		}
	default:
		// Try single JSON object wrapper {"files":[...]} first when there is a single object or wrapped payload.
		var wrapper rawManifestWrapper
		if err := json.Unmarshal([]byte(text), &wrapper); err == nil && len(wrapper.Files) > 0 {
			nodes = wrapper.Files
		} else {
			scanner := bufio.NewScanner(strings.NewReader(text))
			// Allow long lines in large manifests.
			scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					continue
				}
				var node rawManifestNode
				if err := json.Unmarshal([]byte(line), &node); err != nil {
					return nil, fmt.Errorf("解析校验清单行失败: %w", err)
				}
				nodes = append(nodes, node)
			}
			if err := scanner.Err(); err != nil {
				return nil, fmt.Errorf("读取校验清单失败: %w", err)
			}
		}
	}

	entries := make([]ManifestEntry, 0, len(nodes))
	seen := make(map[string]struct{}, len(nodes))

	for _, n := range nodes {
		p := strings.TrimSpace(n.Path)
		if p == "" {
			p = strings.TrimSpace(n.Name)
		}
		if p == "" {
			return nil, fmt.Errorf("校验清单包含空路径条目")
		}
		// Skip config.ini just like official Hypergryph repairer (local metadata managed separately).
		if strings.EqualFold(filepath.ToSlash(p), ConfigFileName) {
			continue
		}
		size := int64(0)
		if n.Size != nil {
			size = *n.Size
		} else if n.FileSize != nil {
			size = *n.FileSize
		}
		if size < 0 {
			return nil, fmt.Errorf("校验清单条目 %q 文件大小非法 (%d)", p, size)
		}
		md5Hex := strings.ToLower(strings.TrimSpace(n.MD5))
		if md5Hex != "" && !isValidMD5Hex(md5Hex) {
			return nil, fmt.Errorf("校验清单条目 %q 的 MD5 非法 (%q)", p, n.MD5)
		}
		normKey := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
		if _, dup := seen[normKey]; dup {
			return nil, fmt.Errorf("校验清单包含重复路径条目: %q", p)
		}
		seen[normKey] = struct{}{}
		entries = append(entries, ManifestEntry{
			Path: p,
			MD5:  md5Hex,
			Size: size,
		})
	}

	if len(entries) == 0 {
		return nil, fmt.Errorf("校验清单中不包含任何有效游戏文件")
	}
	return entries, nil
}

func looksLikeManifestText(s string) bool {
	trimmed := strings.TrimSpace(strings.TrimPrefix(s, "\uFEFF"))
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

func isValidMD5Hex(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// CheckUpdate implements games.UpdaterProvider by comparing local Endfield version against Hypergryph CN API.
func (g *Game) CheckUpdate(ctx context.Context, gameDir string) (model.VersionInfo, error) {
	return NewUpdaterClient().CheckUpdate(ctx, gameDir)
}

// VerifyAndRepair verifies Endfield CN files against Hypergryph game_files manifest and optionally repairs mismatches.
func (g *Game) VerifyAndRepair(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	repair bool,
	onProgress func(model.TaskProgress),
) error {
	return NewUpdaterClient().VerifyAndRepair(ctx, gameDir, cacheDir, dlOpts, repair, onProgress)
}

// UpdateGame updates an Endfield CN official installation from Hypergryph CN packs or file manifest
// and atomically updates local version metadata.
func (g *Game) UpdateGame(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	onProgress func(model.TaskProgress),
) error {
	return NewUpdaterClient().UpdateGame(ctx, gameDir, cacheDir, dlOpts, onProgress)
}

func (c *UpdaterClient) fetchLatestGame(ctx context.Context, localVersion string) (*hgGetLatestGameRsp, error) {
	payload := hgBatchRequest{
		Seq: c.seq(),
		ProxyReqs: []hgProxyRequest{
			{
				Kind: "get_latest_game",
				GetLatestGameReq: &hgGetLatestGameReq{
					AppCode:         c.appCode(),
					LauncherAppCode: c.launcherAppCode(),
					Channel:         c.channel(),
					SubChannel:      c.subChannel(),
					Version:         localVersion,
				},
			},
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化鹰角启动器请求失败: %w", err)
	}

	endpoint := c.batchProxyURL()
	rawResp, statusCode, err := c.doHTTPWithRetry(ctx, func() (*http.Request, error) {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return nil, fmt.Errorf("构造鹰角启动器请求失败: %w", reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", updaterUserAgent)
		return req, nil
	})
	if err != nil {
		return nil, fmt.Errorf("请求鹰角国服版本接口失败: %w", err)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("鹰角国服版本接口返回 HTTP %d", statusCode)
	}

	var batch hgBatchResponse
	if err := json.Unmarshal(rawResp, &batch); err != nil {
		return nil, fmt.Errorf("解析鹰角国服版本响应 JSON 失败: %w", err)
	}

	for _, pr := range batch.ProxyRsps {
		if pr.GetLatestGameRsp != nil && (pr.Kind == "" || pr.Kind == "get_latest_game") {
			return pr.GetLatestGameRsp, nil
		}
	}
	return nil, fmt.Errorf("鹰角国服响应中缺少 get_latest_game_rsp 数据")
}

func (c *UpdaterClient) getBytes(ctx context.Context, endpoint string) ([]byte, error) {
	body, statusCode, err := c.doHTTPWithRetry(ctx, func() (*http.Request, error) {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if reqErr != nil {
			return nil, reqErr
		}
		req.Header.Set("User-Agent", updaterUserAgent)
		return req, nil
	})
	if err != nil {
		return nil, err
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d (%s)", statusCode, endpoint)
	}
	return body, nil
}

// doHTTPWithRetry executes an HTTP request up to httpMaxRetryAttempt times on transient network
// failures (io.EOF, io.ErrUnexpectedEOF, connection resets, etc.). When an EOF / broken-stream
// error occurs, subsequent retries switch to a cloned HTTP/1.1 transport with HTTP/2 and
// keep-alives disabled so stale HTTP/2 or proxy/TUN connections recover immediately.
func (c *UpdaterClient) doHTTPWithRetry(
	ctx context.Context,
	buildReq func() (*http.Request, error),
) ([]byte, int, error) {
	baseClient := c.httpClient()
	client := baseClient
	var fallbackTransport *http.Transport
	defer func() {
		if fallbackTransport != nil {
			fallbackTransport.CloseIdleConnections()
		}
	}()

	var lastErr error
	for attempt := 0; attempt < httpMaxRetryAttempt; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}

		req, err := buildReq()
		if err != nil {
			return nil, 0, err
		}
		if fallbackTransport != nil {
			req.Close = true
		}

		resp, err := client.Do(req)
		if err == nil {
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr == nil {
				return body, resp.StatusCode, nil
			}
			err = readErr
		}

		lastErr = err
		if ctx.Err() != nil || !isRetryableHTTPError(err) || attempt == httpMaxRetryAttempt-1 {
			break
		}

		// On EOF / connection reset, downgrade the retry client to fresh HTTP/1.1 connections.
		if fallbackTransport == nil && shouldFallbackHTTP1(err) {
			client, fallbackTransport = buildHTTP1FallbackClient(baseClient)
		}

		backoff := httpRetryBackoffs[len(httpRetryBackoffs)-1]
		if attempt < len(httpRetryBackoffs) {
			backoff = httpRetryBackoffs[attempt]
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, 0, ctx.Err()
		case <-timer.C:
		}
	}

	return nil, 0, lastErr
}

func buildHTTP1FallbackClient(base *http.Client) (*http.Client, *http.Transport) {
	cloned := *base
	var tr *http.Transport
	switch orig := base.Transport.(type) {
	case nil:
		if def, ok := http.DefaultTransport.(*http.Transport); ok {
			tr = def.Clone()
		} else {
			tr = &http.Transport{}
		}
	case *http.Transport:
		tr = orig.Clone()
	default:
		return &cloned, nil
	}
	tr.TLSNextProto = make(map[string]func(authority string, c *tls.Conn) http.RoundTripper)
	tr.ForceAttemptHTTP2 = false
	tr.DisableKeepAlives = true
	cloned.Transport = tr
	return &cloned, tr
}

func isRetryableHTTPError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, windows.WSAECONNRESET) || errors.Is(err, windows.WSAECONNABORTED) ||
		errors.Is(err, windows.WSAETIMEDOUT) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"eof",
		"connection reset",
		"forcibly closed",
		"broken pipe",
		"http2:",
		"stream error",
		"use of closed network connection",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func shouldFallbackHTTP1(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, windows.WSAECONNRESET) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"eof",
		"connection reset",
		"forcibly closed",
		"http2:",
		"stream error",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// CheckUpdate compares the local Endfield installation against Hypergryph CN's latest game version.
func (c *UpdaterClient) CheckUpdate(ctx context.Context, gameDir string) (model.VersionInfo, error) {
	info := model.VersionInfo{
		Game: GameID,
	}

	if !ValidateDir(gameDir) {
		info.Status = "not_installed"
		return info, nil
	}

	info.LocalVersion = ReadLocalVersion(gameDir)

	latest, err := c.fetchLatestGame(ctx, info.LocalVersion)
	if err != nil {
		info.Status = "error"
		info.FallbackHint = OfficialLauncherFallbackHint
		info.Error = err.Error()
		return info, err
	}

	info.RemoteVersion = strings.TrimSpace(latest.Version)
	if info.RemoteVersion == "" {
		err := fmt.Errorf("鹰角国服响应中缺少远端版本号")
		info.Status = "error"
		info.FallbackHint = OfficialLauncherFallbackHint
		info.Error = err.Error()
		return info, err
	}

	if info.LocalVersion == "" || CompareVersions(info.LocalVersion, info.RemoteVersion) < 0 {
		info.Status = "update_available"
	} else {
		info.Status = "up_to_date"
	}
	return info, nil
}

// VerifyAndRepair checks every file listed in Hypergryph CN's game_files manifest against gameDir.
// When repair is true, only missing or mismatched files are downloaded into <cacheDir>/endfield/,
// verified by size and MD5, and atomically replaced into gameDir.
func (c *UpdaterClient) VerifyAndRepair(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	repair bool,
	onProgress func(model.TaskProgress),
) error {
	report := func(p model.TaskProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	fail := func(stage string, err error) error {
		wrapped := wrapFallbackError(err)
		report(model.TaskProgress{
			Game:  GameID,
			Stage: stage,
			Done:  true,
			Error: wrapped.Error(),
		})
		return wrapped
	}

	if !ValidateDir(gameDir) {
		return fail("prepare", fmt.Errorf("无效的终末地安装目录: %q (缺少 %s)", gameDir, ExeName))
	}

	report(model.TaskProgress{
		Game:  GameID,
		Stage: "fetching_manifest",
	})

	// Request with empty version so Hypergryph returns full pkg.file_path for manifest verification.
	latest, err := c.fetchLatestGame(ctx, "")
	if err != nil {
		return fail("fetching_manifest", err)
	}
	if latest.Pkg == nil || strings.TrimSpace(latest.Pkg.FilePath) == "" {
		return fail("fetching_manifest", fmt.Errorf("鹰角国服响应未提供文件校验资源地址 (pkg.file_path)"))
	}

	if err := c.syncViaGameFiles(ctx, gameDir, cacheDir, dlOpts, latest.Pkg.FilePath, latest.Pkg.GameFilesMD5, repair, report); err != nil {
		return fail("repairing", err)
	}

	report(model.TaskProgress{
		Game:  GameID,
		Stage: "done",
		Done:  true,
	})
	return nil
}

// UpdateGame updates the local Endfield CN installation to the latest version returned by Hypergryph CN API.
// Priority order:
//  1. True Hypergryph v2 delta patch (latest.Patch.Patches + hpatchz / PatchRunner).
//  2. File-level MD5 incremental sync (pkg.FilePath / game_files) so only changed files are downloaded.
//  3. Full ZIP pack archives (pkg.Packs, including split ZIP packs) as last resort.
func (c *UpdaterClient) UpdateGame(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	onProgress func(model.TaskProgress),
) error {
	report := func(p model.TaskProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	fail := func(stage string, err error) error {
		wrapped := wrapFallbackError(err)
		report(model.TaskProgress{
			Game:  GameID,
			Stage: stage,
			Done:  true,
			Error: wrapped.Error(),
		})
		return wrapped
	}

	if !ValidateDir(gameDir) {
		return fail("prepare", fmt.Errorf("无效的终末地安装目录: %q (缺少 %s)", gameDir, ExeName))
	}

	report(model.TaskProgress{
		Game:  GameID,
		Stage: "fetching_manifest",
	})

	localVersion := ReadLocalVersion(gameDir)
	latest, err := c.fetchLatestGame(ctx, localVersion)
	if err != nil {
		return fail("fetching_manifest", err)
	}
	remoteVersion := strings.TrimSpace(latest.Version)
	if remoteVersion == "" {
		return fail("fetching_manifest", fmt.Errorf("鹰角国服响应中缺少远端版本号"))
	}

	if localVersion != "" && CompareVersions(localVersion, remoteVersion) >= 0 {
		report(model.TaskProgress{
			Game:  GameID,
			Stage: "done",
			Done:  true,
		})
		return nil
	}

	// Priority 1: True Hypergryph v2 delta patching when patch parts and hpatchz/PatchRunner are available.
	appliedDelta := false
	if latest.Patch != nil && len(latest.Patch.Patches) > 0 {
		hpatchzExe := ""
		canApplyDelta := c.PatchRunner != nil
		if !canApplyDelta {
			var extraDirs []string
			if strings.TrimSpace(cacheDir) != "" {
				extraDirs = append(extraDirs, filepath.Dir(cacheDir))
			}
			if found, findErr := hpatch.FindHPatchz(extraDirs...); findErr == nil {
				hpatchzExe = found
				canApplyDelta = true
			}
		}
		if canApplyDelta {
			if err := c.applyV2DeltaPatch(ctx, gameDir, cacheDir, dlOpts, latest.Patch, hpatchzExe, report); err != nil {
				return fail("updating", err)
			}
			appliedDelta = true
		}
	}

	if !appliedDelta {
		pkg := latest.Pkg
		if pkg == nil || (strings.TrimSpace(pkg.FilePath) == "" && len(pkg.Packs) == 0) {
			// Re-query with empty version to obtain full package metadata when incremental response omits pkg.
			fullLatest, fullErr := c.fetchLatestGame(ctx, "")
			if fullErr != nil {
				return fail("fetching_manifest", fullErr)
			}
			if strings.TrimSpace(fullLatest.Version) != "" {
				remoteVersion = strings.TrimSpace(fullLatest.Version)
			}
			pkg = fullLatest.Pkg
		}

		if pkg == nil || (strings.TrimSpace(pkg.FilePath) == "" && len(pkg.Packs) == 0) {
			return fail("fetching_manifest", fmt.Errorf("鹰角国服响应中未包含可用的更新包或文件清单"))
		}

		// Priority 2: File-level MD5 incremental sync via pkg.FilePath (downloads only changed files).
		if strings.TrimSpace(pkg.FilePath) != "" {
			if err := c.syncViaGameFiles(ctx, gameDir, cacheDir, dlOpts, pkg.FilePath, pkg.GameFilesMD5, true, report); err != nil {
				return fail("updating", err)
			}
		} else {
			// Priority 3: Full ZIP packs as last resort.
			if err := c.applyZipPacks(ctx, gameDir, cacheDir, dlOpts, pkg.Packs, report); err != nil {
				return fail("updating", err)
			}
		}
	}

	report(model.TaskProgress{
		Game:  GameID,
		Stage: "finalizing",
	})
	if err := writeLocalVersionAtomically(gameDir, remoteVersion); err != nil {
		return fail("finalizing", err)
	}

	report(model.TaskProgress{
		Game:  GameID,
		Stage: "done",
		Done:  true,
	})
	return nil
}

func (c *UpdaterClient) syncViaGameFiles(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	filePathBase string,
	expectedManifestMD5 string,
	repair bool,
	report func(model.TaskProgress),
) error {
	baseURL := strings.TrimRight(strings.TrimSpace(filePathBase), "/")
	manifestURL := baseURL + "/" + GameFilesManifestName

	rawManifest, err := c.getBytes(ctx, manifestURL)
	if err != nil {
		return fmt.Errorf("下载校验清单 game_files 失败: %w", err)
	}
	if exp := strings.ToLower(strings.TrimSpace(expectedManifestMD5)); exp != "" {
		sum := md5.Sum(rawManifest)
		actual := hex.EncodeToString(sum[:])
		if actual != exp {
			return fmt.Errorf("校验清单 game_files 的 MD5 不匹配 (实际 %s，期望 %s)", actual, exp)
		}
	}

	entries, err := ParseGameFilesManifest(rawManifest)
	if err != nil {
		return err
	}

	// Validate every manifest path BEFORE touching disk.
	destPaths := make([]string, len(entries))
	for i, e := range entries {
		dest, pathErr := safeJoinGamePath(gameDir, e.Path)
		if pathErr != nil {
			return pathErr
		}
		destPaths[i] = dest
	}

	totalFiles := len(entries)
	var brokenIdx []int
	var totalDownloadBytes int64

	for i, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "verifying",
			CurrentFile:    e.Path,
			CompletedFiles: i,
			TotalFiles:     totalFiles,
		})

		ok, verifyErr := downloader.VerifyFile(destPaths[i], e.Size, e.MD5, "")
		if verifyErr != nil {
			return fmt.Errorf("校验文件 %s 失败: %w", e.Path, verifyErr)
		}
		if !ok {
			brokenIdx = append(brokenIdx, i)
			if e.Size > 0 {
				totalDownloadBytes += e.Size
			}
		}
	}

	report(model.TaskProgress{
		Game:           GameID,
		Stage:          "verifying",
		CompletedFiles: totalFiles,
		TotalFiles:     totalFiles,
	})

	if !repair || len(brokenIdx) == 0 {
		return nil
	}

	endfieldCache := resolveEndfieldCacheDir(cacheDir)
	if err := os.MkdirAll(endfieldCache, 0o755); err != nil {
		return fmt.Errorf("创建缓存目录失败: %w", err)
	}
	stagingDir, err := os.MkdirTemp(endfieldCache, "files-stage-*")
	if err != nil {
		return fmt.Errorf("创建暂存目录失败: %w", err)
	}
	defer os.RemoveAll(stagingDir)

	tasks := make([]downloader.FileTask, 0, len(brokenIdx))
	stagedFiles := make([]struct {
		stagedPath string
		destPath   string
		entry      ManifestEntry
	}, 0, len(brokenIdx))

	for idx, entryIdx := range brokenIdx {
		e := entries[entryIdx]
		stagedPath := filepath.Join(stagingDir, fmt.Sprintf("%06d_%s", idx, sanitizeFlatName(e.Path)))
		fileURL := joinRemoteURL(baseURL, e.Path)
		tasks = append(tasks, downloader.FileTask{
			URL:          fileURL,
			DestPath:     stagedPath,
			ExpectedSize: e.Size,
			ExpectedMD5:  e.MD5,
			RelName:      e.Path,
		})
		stagedFiles = append(stagedFiles, struct {
			stagedPath string
			destPath   string
			entry      ManifestEntry
		}{
			stagedPath: stagedPath,
			destPath:   destPaths[entryIdx],
			entry:      e,
		})
	}

	if dlOpts.HTTPClient == nil {
		dlOpts.HTTPClient = c.httpClient()
	}
	dlOpts.StagingDir = filepath.Join(stagingDir, "parts")

	if err := downloader.DownloadBatch(ctx, tasks, dlOpts, func(p downloader.Progress) {
		report(model.TaskProgress{
			Game:             GameID,
			Stage:            "downloading",
			CurrentFile:      p.CurrentFile,
			CompletedFiles:   p.CompletedFiles,
			TotalFiles:       p.TotalFiles,
			DownloadedBytes:  p.DownloadedBytes,
			TotalBytes:       maxInt64(p.TotalBytes, totalDownloadBytes),
			SpeedBytesPerSec: float64(p.SpeedBytesPerSec),
		})
	}); err != nil {
		return fmt.Errorf("下载修复文件失败: %w", err)
	}

	// Verify every staged file strictly BEFORE committing any replacement into gameDir.
	for _, item := range stagedFiles {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, verifyErr := downloader.VerifyFile(item.stagedPath, item.entry.Size, item.entry.MD5, "")
		if verifyErr != nil {
			return fmt.Errorf("复核下载文件 %s 失败: %w", item.entry.Path, verifyErr)
		}
		if !ok {
			return fmt.Errorf("下载文件 %s 完整性校验失败，已保留原有文件", item.entry.Path)
		}
	}

	// Atomically replace each file into gameDir.
	for i, item := range stagedFiles {
		if err := ctx.Err(); err != nil {
			return err
		}
		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "replacing",
			CurrentFile:    item.entry.Path,
			CompletedFiles: i,
			TotalFiles:     len(stagedFiles),
		})
		if err := replaceFileAtomically(item.stagedPath, item.destPath, item.entry.Size, item.entry.MD5); err != nil {
			return fmt.Errorf("替换游戏文件 %s 失败: %w", item.entry.Path, err)
		}
	}

	return nil
}

func (c *UpdaterClient) applyZipPacks(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	packs []hgPack,
	report func(model.TaskProgress),
) error {
	endfieldCache := resolveEndfieldCacheDir(cacheDir)
	packsDir := filepath.Join(endfieldCache, "packs")
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		return fmt.Errorf("创建更新包缓存目录失败: %w", err)
	}

	partStagingDir, err := os.MkdirTemp(endfieldCache, "packs-part-*")
	if err != nil {
		return fmt.Errorf("创建下载暂存目录失败: %w", err)
	}
	defer os.RemoveAll(partStagingDir)

	type resolvedPack struct {
		pack         hgPack
		localPath    string
		expectedSize int64
		expectedMD5  string
		displayName  string
	}

	resolved := make([]resolvedPack, 0, len(packs))
	var tasks []downloader.FileTask
	var totalBytes int64

	for i, p := range packs {
		if strings.TrimSpace(p.URL) == "" {
			return fmt.Errorf("更新包 #%d 缺少下载地址", i+1)
		}
		expSize, _ := strconv.ParseInt(strings.TrimSpace(p.PackageSize), 10, 64)
		if expSize < 0 {
			expSize = 0
		}
		expMD5 := strings.ToLower(strings.TrimSpace(p.MD5))
		if expMD5 != "" && !isValidMD5Hex(expMD5) {
			return fmt.Errorf("更新包 #%d 的 MD5 字段非法 (%q)", i+1, p.MD5)
		}

		name := packFileNameFromURL(p.URL, i)
		localPath := filepath.Join(packsDir, name)
		rp := resolvedPack{
			pack:         p,
			localPath:    localPath,
			expectedSize: expSize,
			expectedMD5:  expMD5,
			displayName:  name,
		}
		resolved = append(resolved, rp)
		totalBytes += expSize

		// Reuse already verified cached pack if size and MD5 match.
		if (expSize > 0 || expMD5 != "") && model.IsRegularFile(localPath) {
			if ok, _ := downloader.VerifyFile(localPath, expSize, expMD5, ""); ok {
				continue
			}
		}

		tasks = append(tasks, downloader.FileTask{
			URL:          p.URL,
			DestPath:     localPath,
			ExpectedSize: expSize,
			ExpectedMD5:  expMD5,
			RelName:      name,
		})
	}

	if dlOpts.HTTPClient == nil {
		dlOpts.HTTPClient = c.httpClient()
	}
	dlOpts.StagingDir = partStagingDir

	if len(tasks) > 0 {
		if err := downloader.DownloadBatch(ctx, tasks, dlOpts, func(p downloader.Progress) {
			report(model.TaskProgress{
				Game:             GameID,
				Stage:            "downloading",
				CurrentFile:      p.CurrentFile,
				CompletedFiles:   p.CompletedFiles,
				TotalFiles:       p.TotalFiles,
				DownloadedBytes:  p.DownloadedBytes,
				TotalBytes:       maxInt64(p.TotalBytes, totalBytes),
				SpeedBytesPerSec: float64(p.SpeedBytesPerSec),
			})
		}); err != nil {
			return fmt.Errorf("下载游戏更新包失败: %w", err)
		}
	}

	// Strictly verify every downloaded pack's size and MD5 BEFORE extraction.
	packPaths := make([]string, len(resolved))
	for i, rp := range resolved {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, verifyErr := downloader.VerifyFile(rp.localPath, rp.expectedSize, rp.expectedMD5, "")
		if verifyErr != nil {
			return fmt.Errorf("校验更新包 %s 失败: %w", rp.displayName, verifyErr)
		}
		if !ok {
			_ = os.Remove(rp.localPath)
			return fmt.Errorf("更新包 %s 的 MD5 或大小校验失败，已终止更新并保留原文件", rp.displayName)
		}
		packPaths[i] = rp.localPath
	}

	extractDir, err := os.MkdirTemp(endfieldCache, "extract-stage-*")
	if err != nil {
		return fmt.Errorf("创建解压暂存目录失败: %w", err)
	}
	defer os.RemoveAll(extractDir)

	extractedFiles, err := extractPacksToStaging(ctx, packPaths, gameDir, extractDir, report)
	if err != nil {
		return err
	}

	// Commit non-config.ini files atomically first, then defer any config.ini from the pack.
	var deferredConfig *stagedExtractFile
	totalCommit := len(extractedFiles)
	for i := range extractedFiles {
		if err := ctx.Err(); err != nil {
			return err
		}
		ef := extractedFiles[i]
		if strings.EqualFold(filepath.ToSlash(ef.relPath), ConfigFileName) {
			copied := ef
			deferredConfig = &copied
			continue
		}
		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "replacing",
			CurrentFile:    ef.relPath,
			CompletedFiles: i,
			TotalFiles:     totalCommit,
		})
		if err := replaceFileAtomically(ef.stagedPath, ef.destPath, ef.size, ef.md5Hex); err != nil {
			return fmt.Errorf("替换更新文件 %s 失败: %w", ef.relPath, err)
		}
	}

	if deferredConfig != nil {
		if err := replaceFileAtomically(deferredConfig.stagedPath, deferredConfig.destPath, deferredConfig.size, deferredConfig.md5Hex); err != nil {
			return fmt.Errorf("替换 %s 失败: %w", ConfigFileName, err)
		}
	}

	return nil
}

type stagedExtractFile struct {
	relPath    string
	stagedPath string
	destPath   string
	size       int64
	md5Hex     string
}

func extractPacksToStaging(
	ctx context.Context,
	packPaths []string,
	gameDir string,
	extractDir string,
	report func(model.TaskProgress),
) ([]stagedExtractFile, error) {
	if len(packPaths) == 0 {
		return nil, fmt.Errorf("没有可解压的更新包")
	}

	// Try multi-part split zip first when multiple packs are provided and the first pack is not a standalone zip.
	if len(packPaths) > 1 {
		if _, singleErr := zip.OpenReader(packPaths[0]); singleErr != nil {
			mr, err := openMultiFileReaderAt(packPaths)
			if err != nil {
				return nil, fmt.Errorf("打开分卷更新包失败: %w", err)
			}
			defer mr.Close()

			zr, err := zip.NewReader(mr, mr.Size())
			if err != nil {
				return nil, fmt.Errorf("解析分卷 ZIP 更新包失败: %w", err)
			}
			return extractZipReaderToStaging(ctx, zr, gameDir, extractDir, report)
		}
	}

	var all []stagedExtractFile
	seenDest := make(map[string]int)

	for _, p := range packPaths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rc, err := zip.OpenReader(p)
		if err != nil {
			return nil, fmt.Errorf("打开 ZIP 更新包 %s 失败: %w", filepath.Base(p), err)
		}
		extracted, extractErr := extractZipReaderToStaging(ctx, &rc.Reader, gameDir, extractDir, report)
		_ = rc.Close()
		if extractErr != nil {
			return nil, extractErr
		}
		for _, ef := range extracted {
			key := strings.ToLower(ef.destPath)
			if prevIdx, exists := seenDest[key]; exists {
				all[prevIdx] = ef
			} else {
				seenDest[key] = len(all)
				all = append(all, ef)
			}
		}
	}
	return all, nil
}

func extractZipReaderToStaging(
	ctx context.Context,
	zr *zip.Reader,
	gameDir string,
	extractDir string,
	report func(model.TaskProgress),
) ([]stagedExtractFile, error) {
	// Pass 1: strictly validate ALL zip entries (zip-slip, absolute paths, drive letters, symlinks)
	// BEFORE extracting a single byte.
	type validatedEntry struct {
		file       *zip.File
		destPath   string
		stagedPath string
		relPath    string
	}
	entries := make([]validatedEntry, 0, len(zr.File))
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("拒绝解压包含符号链接的压缩包条目: %q", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, "\\") {
			// Still validate directory entry names against path traversal!
			trimmed := strings.TrimRight(f.Name, "/\\")
			if trimmed != "" {
				if _, err := safeJoinGamePath(gameDir, trimmed); err != nil {
					return nil, fmt.Errorf("检测到压缩包目录路径穿越 (zip-slip): %w", err)
				}
			}
			continue
		}

		destPath, err := safeJoinGamePath(gameDir, f.Name)
		if err != nil {
			return nil, fmt.Errorf("检测到压缩包路径穿越 (zip-slip): %w", err)
		}
		stagedPath, err := safeJoinGamePath(extractDir, f.Name)
		if err != nil {
			return nil, fmt.Errorf("检测到压缩包暂存路径穿越 (zip-slip): %w", err)
		}
		entries = append(entries, validatedEntry{
			file:       f,
			destPath:   destPath,
			stagedPath: stagedPath,
			relPath:    filepath.ToSlash(filepath.Clean(strings.ReplaceAll(f.Name, "\\", "/"))),
		})
	}

	// Pass 2: extract validated entries into staging directory while computing MD5.
	out := make([]stagedExtractFile, 0, len(entries))
	total := len(entries)
	for i, ent := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "extracting",
			CurrentFile:    ent.relPath,
			CompletedFiles: i,
			TotalFiles:     total,
		})

		if err := os.MkdirAll(filepath.Dir(ent.stagedPath), 0o755); err != nil {
			return nil, fmt.Errorf("创建解压暂存目录失败: %w", err)
		}

		src, err := ent.file.Open()
		if err != nil {
			return nil, fmt.Errorf("打开压缩包条目 %s 失败: %w", ent.relPath, err)
		}

		dst, err := os.OpenFile(ent.stagedPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = src.Close()
			return nil, fmt.Errorf("创建解压暂存文件 %s 失败: %w", ent.relPath, err)
		}

		h := md5.New()
		written, copyErr := copyWithContext(ctx, io.MultiWriter(dst, h), src)
		closeSrcErr := src.Close()
		syncErr := dst.Sync()
		closeDstErr := dst.Close()

		if copyErr != nil {
			return nil, fmt.Errorf("解压文件 %s 失败: %w", ent.relPath, copyErr)
		}
		if closeSrcErr != nil {
			return nil, fmt.Errorf("关闭压缩包条目 %s 失败: %w", ent.relPath, closeSrcErr)
		}
		if syncErr != nil {
			return nil, fmt.Errorf("刷盘暂存文件 %s 失败: %w", ent.relPath, syncErr)
		}
		if closeDstErr != nil {
			return nil, fmt.Errorf("关闭暂存文件 %s 失败: %w", ent.relPath, closeDstErr)
		}

		out = append(out, stagedExtractFile{
			relPath:    ent.relPath,
			stagedPath: ent.stagedPath,
			destPath:   ent.destPath,
			size:       written,
			md5Hex:     hex.EncodeToString(h.Sum(nil)),
		})
	}

	return out, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			wn, werr := dst.Write(buf[:n])
			total += int64(wn)
			if werr != nil {
				return total, werr
			}
			if wn != n {
				return total, io.ErrShortWrite
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return total, nil
			}
			return total, rerr
		}
	}
}

// multiFileReaderAt exposes concatenated split archive files (e.g. .zip.001, .zip.002) as a single io.ReaderAt.
type multiFileReaderAt struct {
	files     []*os.File
	offsets   []int64
	sizes     []int64
	totalSize int64
}

func openMultiFileReaderAt(paths []string) (*multiFileReaderAt, error) {
	m := &multiFileReaderAt{
		files:   make([]*os.File, 0, len(paths)),
		offsets: make([]int64, 0, len(paths)),
		sizes:   make([]int64, 0, len(paths)),
	}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			_ = m.Close()
			return nil, err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			_ = m.Close()
			return nil, err
		}
		m.files = append(m.files, f)
		m.offsets = append(m.offsets, m.totalSize)
		m.sizes = append(m.sizes, info.Size())
		m.totalSize += info.Size()
	}
	return m, nil
}

func (m *multiFileReaderAt) Size() int64 {
	return m.totalSize
}

func (m *multiFileReaderAt) Close() error {
	var firstErr error
	for _, f := range m.files {
		if err := f.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *multiFileReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset: %d", off)
	}
	if off >= m.totalSize {
		return 0, io.EOF
	}
	totalRead := 0
	for len(p) > 0 && off < m.totalSize {
		idx := -1
		for i := range m.files {
			if off >= m.offsets[i] && off < m.offsets[i]+m.sizes[i] {
				idx = i
				break
			}
		}
		if idx < 0 {
			return totalRead, io.EOF
		}
		localOff := off - m.offsets[idx]
		avail := m.sizes[idx] - localOff
		chunk := p
		if int64(len(chunk)) > avail {
			chunk = p[:avail]
		}
		n, err := m.files[idx].ReadAt(chunk, localOff)
		totalRead += n
		off += int64(n)
		p = p[n:]
		if err != nil && !errors.Is(err, io.EOF) {
			return totalRead, err
		}
		if n == 0 {
			break
		}
	}
	if len(p) > 0 {
		return totalRead, io.EOF
	}
	return totalRead, nil
}

// replaceFileAtomically copies srcPath into a same-volume temporary file beside destPath,
// verifies exact size and MD5 before committing, and atomically replaces destPath via os.Rename.
// On any error, the temporary file is removed and any existing destPath remains untouched.
func replaceFileAtomically(srcPath, destPath string, expectedSize int64, expectedMD5 string) error {
	destDir := filepath.Dir(destPath)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("创建目标目录 %s 失败: %w", destDir, err)
	}

	src, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("打开暂存文件失败: %w", err)
	}
	defer src.Close()

	stageFile, err := os.CreateTemp(destDir, ".aether-stage-*")
	if err != nil {
		return fmt.Errorf("创建同盘暂存文件失败: %w", err)
	}
	stagePath := stageFile.Name()
	committed := false
	defer func() {
		if !committed {
			_ = stageFile.Close()
			_ = os.Remove(stagePath)
		}
	}()

	h := md5.New()
	written, err := io.Copy(io.MultiWriter(stageFile, h), src)
	if err != nil {
		return fmt.Errorf("写入暂存文件失败: %w", err)
	}
	if err := stageFile.Sync(); err != nil {
		return fmt.Errorf("刷盘暂存文件失败: %w", err)
	}
	if err := stageFile.Close(); err != nil {
		return fmt.Errorf("关闭暂存文件失败: %w", err)
	}

	if expectedSize > 0 && written != expectedSize {
		return fmt.Errorf("暂存文件大小不匹配: 实际 %d，期望 %d", written, expectedSize)
	}
	if exp := strings.ToLower(strings.TrimSpace(expectedMD5)); exp != "" {
		actual := hex.EncodeToString(h.Sum(nil))
		if actual != exp {
			return fmt.Errorf("暂存文件 MD5 校验失败: 实际 %s，期望 %s", actual, exp)
		}
	}

	if err := os.Rename(stagePath, destPath); err != nil {
		// Retry once after clearing read-only attribute on existing target file (Windows NTFS).
		if model.IsRegularFile(destPath) {
			_ = os.Chmod(destPath, 0o644)
			err = os.Rename(stagePath, destPath)
		}
		if err != nil {
			return fmt.Errorf("原子替换目标文件失败: %w", err)
		}
	}
	committed = true
	return nil
}

// writeLocalVersionAtomically updates config.ini with newVersion while preserving its existing
// encryption format (Hypergryph AES-256-CBC vs plaintext INI) and all unrelated keys.
func writeLocalVersionAtomically(gameDir, newVersion string) error {
	newVersion = strings.TrimSpace(newVersion)
	if newVersion == "" {
		return nil
	}

	cfgPath := filepath.Join(gameDir, ConfigFileName)
	var (
		content   string
		encrypted bool
	)

	if raw, err := os.ReadFile(cfgPath); err == nil && len(raw) > 0 {
		content, encrypted = decodeConfigContent(raw)
	}

	updated := updateINIContentVersion(content, newVersion)
	var outBytes []byte
	if encrypted {
		var err error
		outBytes, err = EncryptHypergryphData([]byte(updated))
		if err != nil {
			return fmt.Errorf("加密 %s 失败: %w", ConfigFileName, err)
		}
	} else {
		outBytes = []byte(updated)
	}

	tmpFile, err := os.CreateTemp(gameDir, ".aether-config-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时 %s 失败: %w", ConfigFileName, err)
	}
	tmpPath := tmpFile.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(outBytes); err != nil {
		return fmt.Errorf("写入临时 %s 失败: %w", ConfigFileName, err)
	}
	if err := tmpFile.Sync(); err != nil {
		return fmt.Errorf("刷盘临时 %s 失败: %w", ConfigFileName, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("关闭临时 %s 失败: %w", ConfigFileName, err)
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		if model.IsRegularFile(cfgPath) {
			_ = os.Chmod(cfgPath, 0o644)
			err = os.Rename(tmpPath, cfgPath)
		}
		if err != nil {
			return fmt.Errorf("原子替换 %s 失败: %w", ConfigFileName, err)
		}
	}
	committed = true
	return nil
}

func updateINIContentVersion(content, newVersion string) string {
	if strings.TrimSpace(content) == "" {
		return "[General]\nversion=" + newVersion + "\ngame_version=" + newVersion + "\n"
	}

	hasBOM := strings.HasPrefix(content, "\uFEFF")
	if hasBOM {
		content = strings.TrimPrefix(content, "\uFEFF")
	}
	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inGeneral := false
	generalSectionIdx := -1
	replacedVersion := false
	replacedGameVersion := false

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			sec := strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			inGeneral = sec == "general"
			if inGeneral {
				generalSectionIdx = i
			}
			continue
		}
		if inGeneral || generalSectionIdx == -1 {
			if eq := strings.IndexByte(line, '='); eq > 0 {
				key := strings.ToLower(strings.TrimSpace(line[:eq]))
				switch key {
				case "version":
					lines[i] = "version=" + newVersion
					replacedVersion = true
				case "game_version":
					lines[i] = "game_version=" + newVersion
					replacedGameVersion = true
				}
			}
		}
	}

	if !replacedVersion && !replacedGameVersion {
		if generalSectionIdx >= 0 {
			insertAt := generalSectionIdx + 1
			lines = append(lines[:insertAt], append([]string{"version=" + newVersion}, lines[insertAt:]...)...)
		} else {
			lines = append([]string{"version=" + newVersion}, lines...)
		}
	}

	updated := strings.Join(lines, lineEnding)
	if hasBOM {
		updated = "\uFEFF" + updated
	}
	return updated
}

// safeJoinGamePath resolves relName strictly inside baseDir, rejecting zip-slip traversal,
// rooted/absolute paths, Windows drive prefixes, UNC paths, NUL bytes, and NTFS alternate data streams.
func safeJoinGamePath(baseDir, relName string) (string, error) {
	if strings.TrimSpace(relName) == "" || strings.ContainsRune(relName, 0) {
		return "", fmt.Errorf("非法的资源相对路径: %q", relName)
	}
	if strings.HasPrefix(relName, "/") || strings.HasPrefix(relName, "\\") {
		return "", fmt.Errorf("禁止绝对或根相对资源路径: %q", relName)
	}
	if filepath.VolumeName(relName) != "" || strings.ContainsRune(relName, ':') {
		return "", fmt.Errorf("禁止包含盘符或冒号的资源路径: %q", relName)
	}

	normalized := strings.ReplaceAll(relName, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("检测到越界资源路径: %q", relName)
		}
	}

	cleaned := filepath.Clean(filepath.FromSlash(normalized))
	if cleaned == "" || cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) || filepath.VolumeName(cleaned) != "" {
		return "", fmt.Errorf("非法的资源相对路径: %q", relName)
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(absBase, cleaned)
	rel, err := filepath.Rel(absBase, joined)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("检测到越界资源路径: %q", relName)
	}
	return joined, nil
}

func resolveEndfieldCacheDir(cacheDir string) string {
	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = filepath.Join(os.TempDir(), "aether-cache")
	}
	return filepath.Join(cacheDir, GameID)
}

func joinRemoteURL(baseURL, relPath string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	cleaned := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"), "/")
	parts := strings.Split(cleaned, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return base + "/" + strings.Join(parts, "/")
}

func packFileNameFromURL(rawURL string, idx int) string {
	if u, err := url.Parse(rawURL); err == nil {
		base := path.Base(u.Path)
		if base != "" && base != "." && base != "/" {
			return sanitizeFlatName(base)
		}
	}
	return fmt.Sprintf("pack_%03d.zip", idx)
}

func sanitizeFlatName(name string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "..", "_", " ", "_")
	out := replacer.Replace(strings.TrimSpace(name))
	if out == "" {
		return "file"
	}
	return out
}

func wrapFallbackError(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), OfficialLauncherFallbackHint) {
		return err
	}
	return fmt.Errorf("%w（%s）", err, OfficialLauncherFallbackHint)
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
