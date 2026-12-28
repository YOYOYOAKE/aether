//go:build windows

package genshin

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"aether/internal/downloader"
	"aether/internal/hpatch"
	"aether/internal/model"
)

const (
	// CNLauncherID is the HoYoPlay CN official launcher identifier (Starward LauncherId.ChinaOfficial).
	CNLauncherID = "jGHBHlcOq1"
	// CNGameID is the HoYoPlay CN official Genshin Impact game identifier (Starward GameId.hk4e_cn).
	CNGameID = "1Z8W5NHUQb"
	// CNGameBiz is the CN official Genshin Impact game_biz code.
	CNGameBiz = "hk4e_cn"
	// CNHypAPIBaseURL is the CN official HoYoPlay API base URL.
	CNHypAPIBaseURL = "https://hyp-api.mihoyo.com/hyp/hyp-connect/api"
	// CNSophonAPIBaseURL is the CN official Sophon chunk downloader API base URL.
	CNSophonAPIBaseURL = "https://downloader-api.mihoyo.com/downloader/sophon_chunk/api"
	// OfficialLauncherFallbackHint is displayed when automatic check/update fails.
	OfficialLauncherFallbackHint = "请点击「打开官方启动器」改用米哈游启动器更新"
)

// UpdaterClient queries HoYoPlay CN official APIs and executes Sophon-based verify/repair/update.
// Base URLs, HTTPClient, and PatchRunner can be overridden for local httptest unit testing.
type UpdaterClient struct {
	HypAPIBaseURL    string
	SophonAPIBaseURL string
	LauncherID       string
	GameID           string
	GameBiz          string
	Language         string
	HTTPClient       *http.Client
	PatchRunner      func(ctx context.Context, oldPath, diffFile, outPath string) error
}

// NewUpdaterClient creates an UpdaterClient configured for Genshin Impact CN official server (hk4e_cn).
func NewUpdaterClient() *UpdaterClient {
	return &UpdaterClient{
		HypAPIBaseURL:    CNHypAPIBaseURL,
		SophonAPIBaseURL: CNSophonAPIBaseURL,
		LauncherID:       CNLauncherID,
		GameID:           CNGameID,
		GameBiz:          CNGameBiz,
		Language:         "zh-cn",
		HTTPClient:       &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *UpdaterClient) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *UpdaterClient) hypBase() string {
	if c != nil && strings.TrimSpace(c.HypAPIBaseURL) != "" {
		return strings.TrimRight(c.HypAPIBaseURL, "/")
	}
	return CNHypAPIBaseURL
}

func (c *UpdaterClient) sophonBase() string {
	if c != nil && strings.TrimSpace(c.SophonAPIBaseURL) != "" {
		return strings.TrimRight(c.SophonAPIBaseURL, "/")
	}
	return CNSophonAPIBaseURL
}

func (c *UpdaterClient) launcherID() string {
	if c != nil && strings.TrimSpace(c.LauncherID) != "" {
		return c.LauncherID
	}
	return CNLauncherID
}

func (c *UpdaterClient) gameID() string {
	if c != nil && strings.TrimSpace(c.GameID) != "" {
		return c.GameID
	}
	return CNGameID
}

func (c *UpdaterClient) language() string {
	if c != nil && strings.TrimSpace(c.Language) != "" {
		return c.Language
	}
	return "zh-cn"
}

type hypAPIResponse[T any] struct {
	Retcode int    `json:"retcode"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type hypGameBranchesData struct {
	GameBranches []hypGameBranch `json:"game_branches"`
}

type hypGameBranch struct {
	Game struct {
		ID  string `json:"id"`
		Biz string `json:"biz"`
	} `json:"game"`
	Main *hypBranchPackage `json:"main"`
}

type hypBranchPackage struct {
	PackageID string   `json:"package_id"`
	Branch    string   `json:"branch"`
	Password  string   `json:"password"`
	Tag       string   `json:"tag"`
	DiffTags  []string `json:"diff_tags"`
}

type sophonBuildData struct {
	BuildID   string                `json:"build_id"`
	Tag       string                `json:"tag"`
	Manifests []sophonBuildManifest `json:"manifests"`
}

type sophonBuildManifest struct {
	CategoryID       string                 `json:"category_id"`
	CategoryName     string                 `json:"category_name"`
	MatchingField    string                 `json:"matching_field"`
	Manifest         sophonManifestFileInfo `json:"manifest"`
	ChunkDownload    sophonDownloadPrefix   `json:"chunk_download"`
	ManifestDownload sophonDownloadPrefix   `json:"manifest_download"`
}

type sophonPatchBuildData struct {
	BuildID   string                     `json:"build_id"`
	PatchID   string                     `json:"patch_id"`
	Tag       string                     `json:"tag"`
	Manifests []sophonPatchBuildManifest `json:"manifests"`
}

type sophonPatchBuildManifest struct {
	CategoryID       string                 `json:"category_id"`
	CategoryName     string                 `json:"category_name"`
	MatchingField    string                 `json:"matching_field"`
	Manifest         sophonManifestFileInfo `json:"manifest"`
	DiffDownload     sophonDownloadPrefix   `json:"diff_download"`
	ManifestDownload sophonDownloadPrefix   `json:"manifest_download"`
}

type sophonManifestFileInfo struct {
	ID               string          `json:"id"`
	Checksum         string          `json:"checksum"`
	CompressedSize   json.RawMessage `json:"compressed_size"`
	UncompressedSize json.RawMessage `json:"uncompressed_size"`
}

type sophonDownloadPrefix struct {
	Encryption  int    `json:"encryption"`
	Password    string `json:"password"`
	Compression int    `json:"compression"`
	URLPrefix   string `json:"url_prefix"`
	URLSuffix   string `json:"url_suffix"`
}

func (p sophonDownloadPrefix) buildURL(id string) string {
	base := strings.TrimRight(p.URLPrefix, "/") + "/" + strings.TrimLeft(id, "/")
	suffix := strings.TrimPrefix(strings.TrimSpace(p.URLSuffix), "?")
	if suffix != "" {
		return base + "?" + suffix
	}
	return base
}

func (c *UpdaterClient) fetchMainBranch(ctx context.Context) (hypBranchPackage, error) {
	q := url.Values{}
	q.Set("launcher_id", c.launcherID())
	q.Set("language", c.language())
	q.Add("game_ids[]", c.gameID())

	endpoint := fmt.Sprintf("%s/getGameBranches?%s", c.hypBase(), q.Encode())
	var resp hypAPIResponse[hypGameBranchesData]
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return hypBranchPackage{}, fmt.Errorf("查询 HoYoPlay 版本分支失败: %w", err)
	}
	if resp.Retcode != 0 {
		return hypBranchPackage{}, fmt.Errorf("HoYoPlay 接口返回错误 (retcode=%d): %s", resp.Retcode, resp.Message)
	}
	for _, b := range resp.Data.GameBranches {
		if b.Main == nil {
			continue
		}
		if b.Game.ID == c.gameID() || b.Game.Biz == CNGameBiz || len(resp.Data.GameBranches) == 1 {
			return *b.Main, nil
		}
	}
	return hypBranchPackage{}, fmt.Errorf("HoYoPlay 响应中未找到国服原神 (%s) 版本分支", c.gameID())
}

func (c *UpdaterClient) fetchSophonBuild(ctx context.Context, branch hypBranchPackage) (sophonBuildData, error) {
	q := url.Values{}
	q.Set("branch", branch.Branch)
	q.Set("package_id", branch.PackageID)
	q.Set("password", branch.Password)
	if strings.TrimSpace(branch.Tag) != "" {
		q.Set("tag", branch.Tag)
	}

	endpoint := fmt.Sprintf("%s/getBuild?%s", c.sophonBase(), q.Encode())
	var resp hypAPIResponse[sophonBuildData]
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return sophonBuildData{}, fmt.Errorf("获取 Sophon 构建信息失败: %w", err)
	}
	if resp.Retcode != 0 {
		return sophonBuildData{}, fmt.Errorf("Sophon 构建接口返回错误 (retcode=%d): %s", resp.Retcode, resp.Message)
	}
	if len(resp.Data.Manifests) == 0 {
		return sophonBuildData{}, fmt.Errorf("Sophon 构建信息中未包含任何资源清单")
	}
	return resp.Data, nil
}

func (c *UpdaterClient) fetchSophonPatchBuild(ctx context.Context, branch hypBranchPackage) (sophonPatchBuildData, error) {
	q := url.Values{}
	q.Set("branch", branch.Branch)
	q.Set("package_id", branch.PackageID)
	q.Set("password", branch.Password)

	endpoint := fmt.Sprintf("%s/getPatchBuild?%s", c.sophonBase(), q.Encode())
	var resp hypAPIResponse[sophonPatchBuildData]
	if err := c.postJSON(ctx, endpoint, &resp); err != nil {
		return sophonPatchBuildData{}, fmt.Errorf("获取 Sophon 差分补丁构建信息失败: %w", err)
	}
	if resp.Retcode != 0 {
		return sophonPatchBuildData{}, fmt.Errorf("Sophon 差分补丁接口返回错误 (retcode=%d): %s", resp.Retcode, resp.Message)
	}
	if len(resp.Data.Manifests) == 0 {
		return sophonPatchBuildData{}, fmt.Errorf("Sophon 差分补丁构建信息中未包含任何资源清单")
	}
	return resp.Data, nil
}

func (c *UpdaterClient) getJSON(ctx context.Context, endpoint string, out any) error {
	return c.doJSON(ctx, http.MethodGet, endpoint, out)
}

func (c *UpdaterClient) postJSON(ctx context.Context, endpoint string, out any) error {
	return c.doJSON(ctx, http.MethodPost, endpoint, out)
}

func (c *UpdaterClient) doJSON(ctx context.Context, method, endpoint string, out any) error {
	body, err := c.doBytes(ctx, method, endpoint)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析响应 JSON 失败: %w", err)
	}
	return nil
}

func (c *UpdaterClient) getBytes(ctx context.Context, endpoint string) ([]byte, error) {
	return c.doBytes(ctx, http.MethodGet, endpoint)
}

func (c *UpdaterClient) doBytes(ctx context.Context, method, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d (%s)", resp.StatusCode, endpoint)
	}
	return body, nil
}

// CompareVersions compares two dot-separated version strings (e.g. "7.2.0" vs "7.10.0") numerically.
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

// CheckUpdate implements games.UpdaterProvider by comparing local config.ini against CN HoYoPlay latest version.
func (g *Game) CheckUpdate(ctx context.Context, gameDir string) (model.VersionInfo, error) {
	return NewUpdaterClient().CheckUpdate(ctx, gameDir)
}

// VerifyAndRepair verifies game files against CN Sophon manifests and optionally repairs missing/corrupted files.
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

// UpdateGame updates a Genshin Impact CN official installation via Sophon manifests and updates config.ini.
func (g *Game) UpdateGame(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	onProgress func(model.TaskProgress),
) error {
	return NewUpdaterClient().UpdateGame(ctx, gameDir, cacheDir, dlOpts, onProgress)
}

// CheckUpdate compares local config.ini game_version with the remote CN HoYoPlay branch tag.
func (c *UpdaterClient) CheckUpdate(ctx context.Context, gameDir string) (model.VersionInfo, error) {
	info := model.VersionInfo{
		Game: GameID,
	}

	if !ValidateDir(gameDir) {
		info.Status = "not_installed"
		return info, nil
	}

	ini, err := ReadConfigINI(gameDir)
	if err == nil {
		info.LocalVersion = strings.TrimSpace(ini.GameVersion)
	}

	branch, err := c.fetchMainBranch(ctx)
	if err != nil {
		info.Status = "error"
		info.FallbackHint = OfficialLauncherFallbackHint
		info.Error = err.Error()
		return info, err
	}

	info.RemoteVersion = strings.TrimSpace(branch.Tag)
	if info.RemoteVersion == "" {
		err := fmt.Errorf("HoYoPlay 响应中缺少远端版本号")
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

// VerifyAndRepair checks all files in the relevant CN Sophon manifests (main game + installed audio packs).
// When repair is true, missing or mismatched files are safely restored via chunk download, staged assembly,
// full MD5 verification, and atomic rename.
func (c *UpdaterClient) VerifyAndRepair(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	repair bool,
	onProgress func(model.TaskProgress),
) error {
	_, err := c.syncViaSophon(ctx, gameDir, cacheDir, dlOpts, repair, false, onProgress)
	return err
}

// UpdateGame updates a Genshin Impact CN official installation, preferring Sophon byte-level delta patching
// when the local version is listed in branch.Main.DiffTags and hpatchz (or a custom PatchRunner) is available,
// and seamlessly falling back to Sophon chunk-level incremental sync otherwise.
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
		wrapped := fmt.Errorf("%w（%s）", err, OfficialLauncherFallbackHint)
		report(model.TaskProgress{
			Game:  GameID,
			Stage: stage,
			Done:  true,
			Error: wrapped.Error(),
		})
		return wrapped
	}

	if !ValidateDir(gameDir) {
		return fail("prepare", fmt.Errorf("无效的原神安装目录: %q (缺少 %s)", gameDir, ExeName))
	}

	report(model.TaskProgress{
		Game:  GameID,
		Stage: "fetching_manifest",
	})

	var localVersion string
	if ini, err := ReadConfigINI(gameDir); err == nil {
		localVersion = strings.TrimSpace(ini.GameVersion)
	}

	branch, err := c.fetchMainBranch(ctx)
	if err != nil {
		return fail("fetching_manifest", err)
	}

	if localVersion != "" && containsVersionTag(branch.DiffTags, localVersion) {
		if runner := c.resolvePatchRunner(cacheDir); runner != nil {
			return c.updateViaSophonPatch(ctx, gameDir, cacheDir, dlOpts, branch, localVersion, runner, onProgress)
		}
	}

	_, err = c.syncViaSophonWithBranch(ctx, gameDir, cacheDir, dlOpts, &branch, true, true, onProgress)
	return err
}

func (c *UpdaterClient) resolvePatchRunner(cacheDir string) func(ctx context.Context, oldPath, diffFile, outPath string) error {
	if c != nil && c.PatchRunner != nil {
		return c.PatchRunner
	}
	var extraDirs []string
	if strings.TrimSpace(cacheDir) != "" {
		extraDirs = append(extraDirs, filepath.Dir(cacheDir))
	}
	hpatchzExe, err := hpatch.FindHPatchz(extraDirs...)
	if err != nil {
		return nil
	}
	return func(ctx context.Context, oldPath, diffFile, outPath string) error {
		return hpatch.ApplyPatch(ctx, hpatchzExe, oldPath, diffFile, outPath)
	}
}

func containsVersionTag(tags []string, version string) bool {
	target := strings.TrimSpace(version)
	if target == "" {
		return false
	}
	for _, t := range tags {
		if strings.TrimSpace(t) == target {
			return true
		}
	}
	return false
}

type patchManifestAssetItem struct {
	asset        SophonPatchAsset
	diffDownload sophonDownloadPrefix
	patchMode    int32
}

type plannedPatchItem struct {
	asset        SophonPatchAsset
	patch        SophonPatchInfo
	diffDownload sophonDownloadPrefix
	patchMode    int32
	destPath     string
	origPath     string
}

func (c *UpdaterClient) updateViaSophonPatch(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	branch hypBranchPackage,
	localVersion string,
	patchRunner func(ctx context.Context, oldPath, diffFile, outPath string) error,
	onProgress func(model.TaskProgress),
) error {
	report := func(p model.TaskProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	fail := func(stage string, err error) error {
		wrapped := fmt.Errorf("%w（%s）", err, OfficialLauncherFallbackHint)
		report(model.TaskProgress{
			Game:  GameID,
			Stage: stage,
			Done:  true,
			Error: wrapped.Error(),
		})
		return wrapped
	}

	patchBuild, err := c.fetchSophonPatchBuild(ctx, branch)
	if err != nil {
		return fail("fetching_manifest", err)
	}

	selectedFields := detectSelectedMatchingFields(gameDir)
	selectedManifests := selectPatchBuildManifests(patchBuild.Manifests, selectedFields)
	if len(selectedManifests) == 0 {
		return fail("fetching_manifest", fmt.Errorf("未匹配到任何可用的 Sophon 差分补丁清单"))
	}

	var allAssets []patchManifestAssetItem
	targetPathSet := make(map[string]struct{})
	deletePathSet := make(map[string]struct{})
	var deletePaths []string

	for _, m := range selectedManifests {
		if err := ctx.Err(); err != nil {
			return fail("fetching_manifest", err)
		}
		if m.ManifestDownload.Encryption != 0 || m.DiffDownload.Encryption != 0 {
			return fail("fetching_manifest", fmt.Errorf("暂不支持加密的 Sophon 差分清单/补丁"))
		}
		manifestURL := m.ManifestDownload.buildURL(m.Manifest.ID)
		rawManifest, err := c.getBytes(ctx, manifestURL)
		if err != nil {
			return fail("fetching_manifest", fmt.Errorf("下载 Sophon 差分清单 %s 失败: %w", m.MatchingField, err))
		}
		decoded, err := DecodeSophonPatchManifest(rawManifest)
		if err != nil {
			return fail("fetching_manifest", fmt.Errorf("解析 Sophon 差分清单 %s 失败: %w", m.MatchingField, err))
		}

		for _, asset := range decoded.PatchAssets {
			destPath, pathErr := safeJoinGamePath(gameDir, asset.AssetName)
			if pathErr != nil {
				return fail("fetching_manifest", pathErr)
			}
			targetPathSet[strings.ToLower(filepath.Clean(destPath))] = struct{}{}
			allAssets = append(allAssets, patchManifestAssetItem{
				asset:        asset,
				diffDownload: m.DiffDownload,
				patchMode:    decoded.PatchMode,
			})
		}

		for _, delGroup := range decoded.DeleteAssets {
			if strings.TrimSpace(delGroup.VersionTag) != localVersion {
				continue
			}
			for _, relDel := range delGroup.Files {
				delPath, pathErr := safeJoinGamePath(gameDir, relDel)
				if pathErr != nil {
					return fail("fetching_manifest", pathErr)
				}
				key := strings.ToLower(filepath.Clean(delPath))
				if _, seen := deletePathSet[key]; !seen {
					deletePathSet[key] = struct{}{}
					deletePaths = append(deletePaths, delPath)
				}
			}
		}
	}

	totalFiles := len(allAssets)
	var (
		patchPlan          []plannedPatchItem
		needsFallback      bool
		totalDownloadBytes int64
	)

	for idx, item := range allAssets {
		if err := ctx.Err(); err != nil {
			return fail("verifying", err)
		}
		destPath, err := safeJoinGamePath(gameDir, item.asset.AssetName)
		if err != nil {
			return fail("verifying", err)
		}

		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "verifying",
			CurrentFile:    item.asset.AssetName,
			CompletedFiles: idx,
			TotalFiles:     totalFiles,
		})

		ok, verifyErr := downloader.VerifyFile(destPath, item.asset.AssetSize, strings.ToLower(strings.TrimSpace(item.asset.AssetHashMD5)), "")
		if verifyErr != nil {
			return fail("verifying", fmt.Errorf("校验文件 %s 失败: %w", item.asset.AssetName, verifyErr))
		}
		if ok {
			continue
		}

		patchInfo, hasPatch := item.asset.Patches[localVersion]
		if !hasPatch || strings.TrimSpace(patchInfo.PatchName) == "" {
			needsFallback = true
			continue
		}

		var origPath string
		if strings.TrimSpace(patchInfo.OriginalFileName) != "" {
			origPath, err = safeJoinGamePath(gameDir, patchInfo.OriginalFileName)
			if err != nil {
				return fail("verifying", err)
			}
			origOK, origErr := downloader.VerifyFile(
				origPath,
				patchInfo.OriginalFileSize,
				strings.ToLower(strings.TrimSpace(patchInfo.OriginalFileMD5)),
				"",
			)
			if origErr != nil || !origOK {
				// Base file missing or corrupt locally: defer to Sophon chunk fallback.
				needsFallback = true
				continue
			}
		}

		patchPlan = append(patchPlan, plannedPatchItem{
			asset:        item.asset,
			patch:        patchInfo,
			diffDownload: item.diffDownload,
			patchMode:    item.patchMode,
			destPath:     destPath,
			origPath:     origPath,
		})
	}

	if len(patchPlan) > 0 {
		if strings.TrimSpace(cacheDir) == "" {
			cacheDir = filepath.Join(os.TempDir(), "aether-genshin-cache")
		}
		patchCacheDir := filepath.Join(cacheDir, "genshin-patch")
		if err := os.MkdirAll(patchCacheDir, 0o755); err != nil {
			return fail("downloading", fmt.Errorf("创建补丁缓存目录失败: %w", err))
		}

		seenBundles := make(map[string]struct{})
		var tasks []downloader.FileTask
		for _, item := range patchPlan {
			bundleName := safeChunkFilename(item.patch.PatchName)
			if _, dup := seenBundles[bundleName]; dup {
				continue
			}
			seenBundles[bundleName] = struct{}{}

			bundlePath := filepath.Join(patchCacheDir, bundleName)
			if item.patch.PatchFileSize > 0 || strings.TrimSpace(item.patch.PatchFileMD5) != "" {
				if ok, _ := downloader.VerifyFile(bundlePath, item.patch.PatchFileSize, strings.ToLower(strings.TrimSpace(item.patch.PatchFileMD5)), ""); ok {
					continue
				}
			}
			if item.patch.PatchFileSize > 0 {
				totalDownloadBytes += item.patch.PatchFileSize
			}
			tasks = append(tasks, downloader.FileTask{
				URL:          item.diffDownload.buildURL(item.patch.PatchName),
				DestPath:     bundlePath,
				ExpectedSize: item.patch.PatchFileSize,
				ExpectedMD5:  strings.ToLower(strings.TrimSpace(item.patch.PatchFileMD5)),
				RelName:      item.asset.AssetName,
			})
		}

		if dlOpts.HTTPClient == nil {
			dlOpts.HTTPClient = c.httpClient()
		}

		if len(tasks) > 0 {
			dlErr := downloader.DownloadBatch(ctx, tasks, dlOpts, func(p downloader.Progress) {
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
			})
			if dlErr != nil {
				return fail("downloading", fmt.Errorf("下载 Sophon 差分补丁失败: %w", dlErr))
			}
		}

		var renamedOriginals []string
		for idx, item := range patchPlan {
			if err := ctx.Err(); err != nil {
				return fail("patching", err)
			}
			report(model.TaskProgress{
				Game:           GameID,
				Stage:          "patching",
				CurrentFile:    item.asset.AssetName,
				CompletedFiles: idx,
				TotalFiles:     len(patchPlan),
			})

			if err := applySophonPatchAsset(ctx, patchCacheDir, item, patchRunner); err != nil {
				return fail("patching", err)
			}
			if item.origPath != "" {
				origKey := strings.ToLower(filepath.Clean(item.origPath))
				destKey := strings.ToLower(filepath.Clean(item.destPath))
				if origKey != destKey {
					renamedOriginals = append(renamedOriginals, item.origPath)
				}
			}
		}

		for _, origPath := range renamedOriginals {
			key := strings.ToLower(filepath.Clean(origPath))
			if _, isTarget := targetPathSet[key]; isTarget {
				continue
			}
			if _, seen := deletePathSet[key]; !seen {
				deletePathSet[key] = struct{}{}
				deletePaths = append(deletePaths, origPath)
			}
		}
	}

	if needsFallback {
		forwardProgress := func(p model.TaskProgress) {
			if p.Done && p.Error == "" {
				return
			}
			report(p)
		}
		if _, err := c.syncViaSophonWithBranch(ctx, gameDir, cacheDir, dlOpts, &branch, true, false, forwardProgress); err != nil {
			return err
		}
	}

	// Remove deprecated files ONLY after all patched (and fallback-repaired) assets have succeeded.
	for _, delPath := range deletePaths {
		if err := ctx.Err(); err != nil {
			return fail("finalizing", err)
		}
		if err := os.Remove(delPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail("finalizing", fmt.Errorf("删除过期文件 %s 失败: %w", delPath, err))
		}
	}

	targetVersion := strings.TrimSpace(patchBuild.Tag)
	if targetVersion == "" {
		targetVersion = strings.TrimSpace(branch.Tag)
	}
	if targetVersion != "" {
		if err := updateConfigINIVersion(gameDir, targetVersion); err != nil {
			return fail("finalizing", err)
		}
	}

	report(model.TaskProgress{
		Game:            GameID,
		Stage:           "done",
		CompletedFiles:  totalFiles,
		TotalFiles:      totalFiles,
		DownloadedBytes: totalDownloadBytes,
		TotalBytes:      totalDownloadBytes,
		Done:            true,
	})
	return nil
}

func applySophonPatchAsset(
	ctx context.Context,
	patchCacheDir string,
	item plannedPatchItem,
	patchRunner func(ctx context.Context, oldPath, diffFile, outPath string) error,
) error {
	bundlePath := filepath.Join(patchCacheDir, safeChunkFilename(item.patch.PatchName))
	diffSlicePath, cleanupSlice, err := extractPatchSlice(bundlePath, patchCacheDir, item.patch.PatchOffset, item.patch.PatchLength)
	if err != nil {
		return fmt.Errorf("提取补丁分片 %s 失败: %w", item.asset.AssetName, err)
	}
	defer cleanupSlice()

	destDir := filepath.Dir(item.destPath)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("创建目标目录 %s 失败: %w", destDir, err)
	}

	stageFile, err := os.CreateTemp(destDir, ".aether-patch-stage-*")
	if err != nil {
		return fmt.Errorf("创建补丁暂存文件失败: %w", err)
	}
	stagePath := stageFile.Name()
	if err := stageFile.Close(); err != nil {
		_ = os.Remove(stagePath)
		return fmt.Errorf("关闭补丁暂存文件失败: %w", err)
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.Remove(stagePath)
		}
	}()

	if item.origPath == "" && item.patchMode != SophonPatchModeHdiffZstd {
		if err := copyFileContents(diffSlicePath, stagePath); err != nil {
			return fmt.Errorf("复制新资源文件 %s 失败: %w", item.asset.AssetName, err)
		}
	} else {
		if err := patchRunner(ctx, item.origPath, diffSlicePath, stagePath); err != nil {
			return fmt.Errorf("应用差分补丁 %s 失败: %w", item.asset.AssetName, err)
		}
	}

	// Strictly verify patched output size & MD5 BEFORE atomically replacing destPath.
	ok, err := downloader.VerifyFile(stagePath, item.asset.AssetSize, strings.ToLower(strings.TrimSpace(item.asset.AssetHashMD5)), "")
	if err != nil {
		return fmt.Errorf("校验差分补丁输出文件 %s 失败: %w", item.asset.AssetName, err)
	}
	if !ok {
		return fmt.Errorf("差分补丁输出文件 %s 的完整 MD5/大小校验失败，已保留原文件未修改", item.asset.AssetName)
	}

	if err := os.Rename(stagePath, item.destPath); err != nil {
		return fmt.Errorf("原子替换补丁目标文件 %s 失败: %w", item.asset.AssetName, err)
	}
	cleanupStage = false
	return nil
}

func extractPatchSlice(bundlePath, tempDir string, offset, length int64) (string, func(), error) {
	if offset < 0 || length < 0 {
		return "", nil, fmt.Errorf("非法补丁切片范围: offset=%d length=%d", offset, length)
	}
	info, err := os.Stat(bundlePath)
	if err != nil {
		return "", nil, err
	}
	bundleSize := info.Size()
	if offset > bundleSize || (length > 0 && offset+length > bundleSize) {
		return "", nil, fmt.Errorf("补丁切片范围越界: offset=%d length=%d bundleSize=%d", offset, length, bundleSize)
	}

	if offset == 0 && (length == 0 || length == bundleSize) {
		return bundlePath, func() {}, nil
	}

	sliceLen := length
	if sliceLen == 0 {
		sliceLen = bundleSize - offset
	}

	src, err := os.Open(bundlePath)
	if err != nil {
		return "", nil, err
	}
	defer src.Close()

	if _, err := src.Seek(offset, io.SeekStart); err != nil {
		return "", nil, err
	}

	tmp, err := os.CreateTemp(tempDir, ".aether-diff-slice-*")
	if err != nil {
		return "", nil, err
	}
	tmpPath := tmp.Name()
	if _, err := io.CopyN(tmp, src, sliceLen); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, err
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func copyFileContents(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

type manifestAssetItem struct {
	asset         SophonAsset
	chunkDownload sophonDownloadPrefix
}

func (c *UpdaterClient) syncViaSophon(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	repair bool,
	updateVersionINI bool,
	onProgress func(model.TaskProgress),
) (string, error) {
	return c.syncViaSophonWithBranch(ctx, gameDir, cacheDir, dlOpts, nil, repair, updateVersionINI, onProgress)
}

func (c *UpdaterClient) syncViaSophonWithBranch(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	preFetchedBranch *hypBranchPackage,
	repair bool,
	updateVersionINI bool,
	onProgress func(model.TaskProgress),
) (string, error) {
	report := func(p model.TaskProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	fail := func(stage string, err error) (string, error) {
		wrapped := fmt.Errorf("%w（%s）", err, OfficialLauncherFallbackHint)
		report(model.TaskProgress{
			Game:  GameID,
			Stage: stage,
			Done:  true,
			Error: wrapped.Error(),
		})
		return "", wrapped
	}

	if !ValidateDir(gameDir) {
		return fail("prepare", fmt.Errorf("无效的原神安装目录: %q (缺少 %s)", gameDir, ExeName))
	}

	report(model.TaskProgress{
		Game:  GameID,
		Stage: "fetching_manifest",
	})

	var (
		branch hypBranchPackage
		err    error
	)
	if preFetchedBranch != nil {
		branch = *preFetchedBranch
	} else {
		branch, err = c.fetchMainBranch(ctx)
		if err != nil {
			return fail("fetching_manifest", err)
		}
	}
	build, err := c.fetchSophonBuild(ctx, branch)
	if err != nil {
		return fail("fetching_manifest", err)
	}

	selectedFields := detectSelectedMatchingFields(gameDir)
	selectedManifests := selectBuildManifests(build.Manifests, selectedFields)
	if len(selectedManifests) == 0 {
		return fail("fetching_manifest", fmt.Errorf("未匹配到任何可用的 Sophon 资源清单"))
	}

	var allAssets []manifestAssetItem
	for _, m := range selectedManifests {
		if err := ctx.Err(); err != nil {
			return fail("fetching_manifest", err)
		}
		if m.ManifestDownload.Encryption != 0 || m.ChunkDownload.Encryption != 0 {
			return fail("fetching_manifest", fmt.Errorf("暂不支持加密的 Sophon 清单/分块"))
		}
		manifestURL := m.ManifestDownload.buildURL(m.Manifest.ID)
		rawManifest, err := c.getBytes(ctx, manifestURL)
		if err != nil {
			return fail("fetching_manifest", fmt.Errorf("下载 Sophon 清单 %s 失败: %w", m.MatchingField, err))
		}
		decoded, err := DecodeSophonManifest(rawManifest)
		if err != nil {
			return fail("fetching_manifest", fmt.Errorf("解析 Sophon 清单 %s 失败: %w", m.MatchingField, err))
		}
		for _, asset := range decoded.Assets {
			if asset.Type == SophonAssetTypeDir {
				continue
			}
			if _, pathErr := safeJoinGamePath(gameDir, asset.Name); pathErr != nil {
				return fail("fetching_manifest", pathErr)
			}
			allAssets = append(allAssets, manifestAssetItem{
				asset:         asset,
				chunkDownload: m.ChunkDownload,
			})
		}
	}

	totalFiles := len(allAssets)
	var brokenAssets []manifestAssetItem
	var totalDownloadBytes int64

	for idx, item := range allAssets {
		if err := ctx.Err(); err != nil {
			return fail("verifying", err)
		}
		destPath, err := safeJoinGamePath(gameDir, item.asset.Name)
		if err != nil {
			return fail("verifying", err)
		}

		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "verifying",
			CurrentFile:    item.asset.Name,
			CompletedFiles: idx,
			TotalFiles:     totalFiles,
		})

		ok, verifyErr := downloader.VerifyFile(destPath, item.asset.Size, strings.ToLower(item.asset.MD5), "")
		if verifyErr != nil {
			return fail("verifying", fmt.Errorf("校验文件 %s 失败: %w", item.asset.Name, verifyErr))
		}
		if !ok {
			brokenAssets = append(brokenAssets, item)
			for _, ch := range item.asset.Chunks {
				if ch.CompressedSize > 0 {
					totalDownloadBytes += ch.CompressedSize
				} else if ch.DecompressedSize > 0 {
					totalDownloadBytes += ch.DecompressedSize
				}
			}
		}
	}

	if !repair || len(brokenAssets) == 0 {
		if updateVersionINI && strings.TrimSpace(build.Tag) != "" {
			if err := updateConfigINIVersion(gameDir, strings.TrimSpace(build.Tag)); err != nil {
				return fail("finalizing", err)
			}
		}
		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "done",
			CompletedFiles: totalFiles,
			TotalFiles:     totalFiles,
			Done:           true,
		})
		return strings.TrimSpace(build.Tag), nil
	}

	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = filepath.Join(os.TempDir(), "aether-genshin-cache")
	}
	chunkCacheDir := filepath.Join(cacheDir, "genshin-chunks")
	if err := os.MkdirAll(chunkCacheDir, 0o755); err != nil {
		return fail("downloading", fmt.Errorf("创建分块缓存目录失败: %w", err))
	}

	// Build deduplicated chunk download batch for missing/mismatched assets only.
	seenChunks := make(map[string]struct{})
	var tasks []downloader.FileTask
	for _, item := range brokenAssets {
		for _, ch := range item.asset.Chunks {
			if ch.ID == "" {
				return fail("downloading", fmt.Errorf("资源 %s 包含空分块 ID", item.asset.Name))
			}
			if _, dup := seenChunks[ch.ID]; dup {
				continue
			}
			seenChunks[ch.ID] = struct{}{}

			chunkPath := filepath.Join(chunkCacheDir, safeChunkFilename(ch.ID))
			if ch.CompressedSize > 0 || ch.CompressedMD5 != "" {
				if ok, _ := downloader.VerifyFile(chunkPath, ch.CompressedSize, strings.ToLower(ch.CompressedMD5), ""); ok {
					continue
				}
			}
			tasks = append(tasks, downloader.FileTask{
				URL:          item.chunkDownload.buildURL(ch.ID),
				DestPath:     chunkPath,
				ExpectedSize: ch.CompressedSize,
				ExpectedMD5:  strings.ToLower(ch.CompressedMD5),
				RelName:      item.asset.Name,
			})
		}
	}

	if dlOpts.HTTPClient == nil {
		dlOpts.HTTPClient = c.httpClient()
	}

	if len(tasks) > 0 {
		dlErr := downloader.DownloadBatch(ctx, tasks, dlOpts, func(p downloader.Progress) {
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
		})
		if dlErr != nil {
			return fail("downloading", fmt.Errorf("下载 Sophon 分块失败: %w", dlErr))
		}
	}

	// Stage, verify full MD5, and atomically replace each broken asset.
	for idx, item := range brokenAssets {
		if err := ctx.Err(); err != nil {
			return fail("assembling", err)
		}
		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "assembling",
			CurrentFile:    item.asset.Name,
			CompletedFiles: idx,
			TotalFiles:     len(brokenAssets),
		})

		if err := assembleAndReplaceAsset(gameDir, chunkCacheDir, item.asset); err != nil {
			return fail("assembling", err)
		}
	}

	if updateVersionINI && strings.TrimSpace(build.Tag) != "" {
		if err := updateConfigINIVersion(gameDir, strings.TrimSpace(build.Tag)); err != nil {
			return fail("finalizing", err)
		}
	}

	report(model.TaskProgress{
		Game:            GameID,
		Stage:           "done",
		CompletedFiles:  totalFiles,
		TotalFiles:      totalFiles,
		DownloadedBytes: totalDownloadBytes,
		TotalBytes:      totalDownloadBytes,
		Done:            true,
	})
	return strings.TrimSpace(build.Tag), nil
}

func assembleAndReplaceAsset(gameDir, chunkCacheDir string, asset SophonAsset) error {
	destPath, err := safeJoinGamePath(gameDir, asset.Name)
	if err != nil {
		return err
	}
	destDir := filepath.Dir(destPath)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("创建目标目录 %s 失败: %w", destDir, err)
	}

	stageFile, err := os.CreateTemp(destDir, ".aether-stage-*")
	if err != nil {
		return fmt.Errorf("创建暂存文件失败: %w", err)
	}
	stagePath := stageFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = stageFile.Close()
			_ = os.Remove(stagePath)
		}
	}()

	if asset.Size > 0 {
		if err := stageFile.Truncate(asset.Size); err != nil {
			return fmt.Errorf("预分配暂存文件 %s 失败: %w", asset.Name, err)
		}
	}

	for _, ch := range asset.Chunks {
		chunkPath := filepath.Join(chunkCacheDir, safeChunkFilename(ch.ID))
		rawChunk, err := os.ReadFile(chunkPath)
		if err != nil {
			return fmt.Errorf("读取分块 %s 失败: %w", ch.ID, err)
		}

		payload := rawChunk
		if IsZstdCompressed(rawChunk) {
			payload, err = DecompressZstd(rawChunk)
			if err != nil {
				_ = os.Remove(chunkPath)
				return fmt.Errorf("解压分块 %s 失败: %w", ch.ID, err)
			}
		}

		if ch.DecompressedSize > 0 && int64(len(payload)) != ch.DecompressedSize {
			_ = os.Remove(chunkPath)
			return fmt.Errorf("分块 %s 解压大小不匹配: 实际 %d，期望 %d", ch.ID, len(payload), ch.DecompressedSize)
		}
		if expectedChunkMD5 := strings.ToLower(strings.TrimSpace(ch.DecompressedMD5)); expectedChunkMD5 != "" {
			sum := md5.Sum(payload)
			actualChunkMD5 := hex.EncodeToString(sum[:])
			if actualChunkMD5 != expectedChunkMD5 {
				_ = os.Remove(chunkPath)
				return fmt.Errorf("分块 %s 解压 MD5 校验失败: 实际 %s，期望 %s", ch.ID, actualChunkMD5, expectedChunkMD5)
			}
		}

		if ch.Offset < 0 {
			return fmt.Errorf("分块 %s 偏移量非法 (%d)", ch.ID, ch.Offset)
		}
		if _, err := stageFile.WriteAt(payload, ch.Offset); err != nil {
			return fmt.Errorf("写入暂存文件 %s (offset=%d) 失败: %w", asset.Name, ch.Offset, err)
		}
	}

	if err := stageFile.Sync(); err != nil {
		return fmt.Errorf("刷盘暂存文件 %s 失败: %w", asset.Name, err)
	}
	if err := stageFile.Close(); err != nil {
		return fmt.Errorf("关闭暂存文件 %s 失败: %w", asset.Name, err)
	}

	// Verify assembled file's full size and MD5 strictly BEFORE replacing destPath.
	ok, err := downloader.VerifyFile(stagePath, asset.Size, strings.ToLower(strings.TrimSpace(asset.MD5)), "")
	if err != nil {
		return fmt.Errorf("校验拼装文件 %s 失败: %w", asset.Name, err)
	}
	if !ok {
		return fmt.Errorf("拼装文件 %s 的完整 MD5/大小校验失败，已保留原文件未修改", asset.Name)
	}

	if err := os.Rename(stagePath, destPath); err != nil {
		return fmt.Errorf("原子替换目标文件 %s 失败: %w", asset.Name, err)
	}
	cleanup = false
	return nil
}

func safeJoinGamePath(gameDir, relName string) (string, error) {
	cleaned := filepath.Clean(filepath.FromSlash(strings.TrimSpace(relName)))
	if cleaned == "" || cleaned == "." || filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("非法的资源相对路径: %q", relName)
	}
	absBase, err := filepath.Abs(gameDir)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(absBase, cleaned)
	rel, err := filepath.Rel(absBase, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("检测到越界资源路径: %q", relName)
	}
	return joined, nil
}

func safeChunkFilename(chunkID string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "..", "_")
	return replacer.Replace(strings.TrimSpace(chunkID))
}

var audioFolderToMatchingField = map[string]string{
	"Chinese":     "zh-cn",
	"English(US)": "en-us",
	"Japanese":    "ja-jp",
	"Korean":      "ko-kr",
}

func detectSelectedMatchingFields(gameDir string) map[string]bool {
	selected := map[string]bool{
		"game": true,
	}
	foundAudio := false

	// 1. Check YuanShen_Data/StreamingAssets/AudioAssets/<Lang> and Audio_<Lang>_pkg_version
	for folder, field := range audioFolderToMatchingField {
		audioDir := filepath.Join(gameDir, DataDirName, "StreamingAssets", "AudioAssets", folder)
		if info, err := os.Stat(audioDir); err == nil && info.IsDir() {
			selected[field] = true
			foundAudio = true
		}
		pkgVer := filepath.Join(gameDir, fmt.Sprintf("Audio_%s_pkg_version", folder))
		if model.IsRegularFile(pkgVer) {
			selected[field] = true
			foundAudio = true
		}
	}

	// 2. Check YuanShen_Data/Persistent/audio_lang_* marker files
	persistentDir := filepath.Join(gameDir, DataDirName, "Persistent")
	if entries, err := os.ReadDir(persistentDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasPrefix(strings.ToLower(entry.Name()), "audio_lang_") {
				continue
			}
			raw, readErr := os.ReadFile(filepath.Join(persistentDir, entry.Name()))
			if readErr != nil {
				continue
			}
			sc := bufio.NewScanner(strings.NewReader(string(raw)))
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if field, ok := audioFolderToMatchingField[line]; ok {
					selected[field] = true
					foundAudio = true
				}
			}
		}
	}

	// Default to zh-cn for CN official server if no audio pack markers exist yet.
	if !foundAudio {
		selected["zh-cn"] = true
	}
	return selected
}

func selectBuildManifests(manifests []sophonBuildManifest, selectedFields map[string]bool) []sophonBuildManifest {
	var out []sophonBuildManifest
	for _, m := range manifests {
		mf := strings.ToLower(strings.TrimSpace(m.MatchingField))
		if mf == "" || selectedFields[mf] {
			out = append(out, m)
		}
	}
	return out
}

func selectPatchBuildManifests(manifests []sophonPatchBuildManifest, selectedFields map[string]bool) []sophonPatchBuildManifest {
	var out []sophonPatchBuildManifest
	for _, m := range manifests {
		mf := strings.ToLower(strings.TrimSpace(m.MatchingField))
		if mf == "" || selectedFields[mf] {
			out = append(out, m)
		}
	}
	return out
}

// updateConfigINIVersion atomically updates game_version in config.ini while preserving all other keys and sections.
func updateConfigINIVersion(gameDir, newVersion string) error {
	cfgPath := filepath.Join(gameDir, ConfigFileName)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", ConfigFileName, err)
	}

	content := string(raw)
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
	replaced := false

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
				if key == "game_version" {
					lines[i] = "game_version=" + newVersion
					replaced = true
					break
				}
			}
		}
	}

	if !replaced {
		if generalSectionIdx >= 0 {
			insertAt := generalSectionIdx + 1
			lines = append(lines[:insertAt], append([]string{"game_version=" + newVersion}, lines[insertAt:]...)...)
		} else {
			lines = append([]string{"[General]", "game_version=" + newVersion}, lines...)
		}
	}

	updated := strings.Join(lines, lineEnding)
	if hasBOM {
		updated = "\uFEFF" + updated
	}

	tmpPath := cfgPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("创建临时 %s 失败: %w", tmpPath, err)
	}
	if _, err := f.WriteString(updated); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("写入临时 %s 失败: %w", tmpPath, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("刷盘临时 %s 失败: %w", tmpPath, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("关闭临时 %s 失败: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("原子替换 %s 失败: %w", ConfigFileName, err)
	}
	return nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
