//go:build windows

package endfield

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	patchManifestFileName = "patch.json"
	patchDeleteListName   = "delete_files.txt"
	patchCacheSubDirName  = "endfield-patch"
	gameStageDirName      = ".aether-stage"
	progressChunkSize     = 256 * 1024
	progressEmitInterval  = 150 * time.Millisecond
)

// hgPatchManifest represents Hypergryph's v2/patch.json delta patch manifest.
// Verified against Hi3Helper.Plugin.Hypergryph HgApiStructs.cs and live Endfield CN v2/patch.json.
type hgPatchManifest struct {
	SchemaVersion int               `json:"schema_version"`
	Version       string            `json:"version"`
	VFSBasePath   *string           `json:"vfs_base_path"`
	Files         []hgPatchFileNode `json:"files"`
}

type hgPatchFileNode struct {
	Name      string            `json:"name"`
	NamePath  string            `json:"name_path"`
	MD5       string            `json:"md5"`
	Size      int64             `json:"size"`
	DiffType  int               `json:"diffType"`
	LocalPath string            `json:"local_path"`
	Patches   []hgPatchDiffInfo `json:"patch"`
}

type hgPatchDiffInfo struct {
	BaseFile     string `json:"base_file"`
	BaseFilePath string `json:"base_file_path"`
	BaseMD5      string `json:"base_md5"`
	BaseSize     int64  `json:"base_size"`
	PatchPath    string `json:"patch"`
	PatchFile    string `json:"patch_path"`
	PatchSize    int64  `json:"patch_size"`
}

// ExtractPasswordZipPacks extracts a single or multi-part split ZIP archive (optionally encrypted
// with password / Hypergryph cd_key) into destDir using stdlib archive/zip, WinZip AES/ZipCrypto
// decryption, and multiFileReaderAt.
// Every archive entry is strictly validated against zip-slip traversal and symlinks before any byte is written.
func ExtractPasswordZipPacks(
	ctx context.Context,
	partPaths []string,
	destDir string,
	password string,
	onProgress func(model.TaskProgress),
) error {
	if len(partPaths) == 0 {
		return fmt.Errorf("没有可解压的增量补丁分卷包")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	report := func(p model.TaskProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}

	mr, err := openMultiFileReaderAt(partPaths)
	if err != nil {
		return fmt.Errorf("打开分卷补丁包失败: %w", err)
	}
	defer mr.Close()

	zr, err := zip.NewReader(mr, mr.Size())
	if err != nil {
		return fmt.Errorf("解析加密分卷 ZIP 补丁包失败: %w", err)
	}

	type validatedEntry struct {
		file     *zip.File
		destPath string
		relPath  string
		size     int64
	}

	// Pass 1: validate ALL archive entries against zip-slip and symlinks BEFORE writing anything.
	entries := make([]validatedEntry, 0, len(zr.File))
	var totalBytes int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("拒绝解压包含符号链接的补丁压缩包条目: %q", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, "\\") {
			trimmed := strings.TrimRight(f.Name, "/\\")
			if trimmed != "" {
				if _, err := safeJoinGamePath(destDir, trimmed); err != nil {
					return fmt.Errorf("检测到补丁压缩包目录路径穿越 (zip-slip): %w", err)
				}
			}
			continue
		}

		destPath, err := safeJoinGamePath(destDir, f.Name)
		if err != nil {
			return fmt.Errorf("检测到补丁压缩包路径穿越 (zip-slip): %w", err)
		}
		sz := int64(f.UncompressedSize64)
		if sz < 0 {
			sz = 0
		}
		totalBytes += sz
		entries = append(entries, validatedEntry{
			file:     f,
			destPath: destPath,
			relPath:  filepath.ToSlash(filepath.Clean(strings.ReplaceAll(f.Name, "\\", "/"))),
			size:     sz,
		})
	}

	// Pass 2: decrypt and extract validated entries into destDir with progress and ctx cancellation.
	var extractedBytes int64
	totalFiles := len(entries)
	extractStart := time.Now()
	lastReport := time.Time{}
	calcSpeed := func(bytesDone int64) float64 {
		elapsed := time.Since(extractStart).Seconds()
		if elapsed <= 0 {
			return 0
		}
		return float64(bytesDone) / elapsed
	}

	for i, ent := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := time.Now()
		report(model.TaskProgress{
			Game:             GameID,
			Stage:            "extracting",
			CurrentFile:      ent.relPath,
			CompletedFiles:   i,
			TotalFiles:       totalFiles,
			DownloadedBytes:  extractedBytes,
			TotalBytes:       maxInt64(totalBytes, extractedBytes),
			SpeedBytesPerSec: calcSpeed(extractedBytes),
		})
		lastReport = now

		if ent.file.Flags&zipFlagEncrypted != 0 && password == "" {
			return fmt.Errorf("补丁压缩包条目 %s 已加密，但缺少解压密钥 cd_key", ent.relPath)
		}

		if err := os.MkdirAll(filepath.Dir(ent.destPath), 0o755); err != nil {
			return fmt.Errorf("创建补丁解压目录失败: %w", err)
		}

		src, err := openArchiveFile(ent.file, password)
		if err != nil {
			return fmt.Errorf("打开加密补丁条目 %s 失败: %w", ent.relPath, err)
		}

		dst, err := os.OpenFile(ent.destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = src.Close()
			return fmt.Errorf("创建补丁解压文件 %s 失败: %w", ent.relPath, err)
		}

		var entryBytes int64
		written, copyErr := copyWithProgress(ctx, dst, src, func(delta int64) {
			entryBytes += delta
			curTotal := extractedBytes + entryBytes
			if time.Since(lastReport) >= progressEmitInterval {
				lastReport = time.Now()
				report(model.TaskProgress{
					Game:             GameID,
					Stage:            "extracting",
					CurrentFile:      ent.relPath,
					CompletedFiles:   i,
					TotalFiles:       totalFiles,
					DownloadedBytes:  curTotal,
					TotalBytes:       maxInt64(totalBytes, curTotal),
					SpeedBytesPerSec: calcSpeed(curTotal),
				})
			}
		})
		closeSrcErr := src.Close()
		syncErr := dst.Sync()
		closeDstErr := dst.Close()

		if copyErr != nil {
			_ = os.Remove(ent.destPath)
			return fmt.Errorf("解压补丁文件 %s 失败: %w", ent.relPath, copyErr)
		}
		if closeSrcErr != nil {
			_ = os.Remove(ent.destPath)
			return fmt.Errorf("校验加密补丁文件 %s 失败（密钥或数据异常）: %w", ent.relPath, closeSrcErr)
		}
		if syncErr != nil {
			_ = os.Remove(ent.destPath)
			return fmt.Errorf("刷盘补丁解压文件 %s 失败: %w", ent.relPath, syncErr)
		}
		if closeDstErr != nil {
			_ = os.Remove(ent.destPath)
			return fmt.Errorf("关闭补丁解压文件 %s 失败: %w", ent.relPath, closeDstErr)
		}

		extractedBytes += written
	}

	report(model.TaskProgress{
		Game:             GameID,
		Stage:            "extracting",
		CompletedFiles:   totalFiles,
		TotalFiles:       totalFiles,
		DownloadedBytes:  extractedBytes,
		TotalBytes:       maxInt64(totalBytes, extractedBytes),
		SpeedBytesPerSec: calcSpeed(extractedBytes),
	})
	return nil
}

func resolveEndfieldPatchCacheDir(cacheDir string) string {
	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = filepath.Join(os.TempDir(), "aether-cache")
	}
	return filepath.Join(cacheDir, patchCacheSubDirName)
}

// applyV2DeltaPatch executes the full Hypergryph Endfield v2 delta patch pipeline:
//  1. Download only patch.Patches into <cacheDir>/endfield-patch/downloads/ (resumable + MD5-verified).
//  2. Extract the password-protected split ZIP archive (using patch.CDKey) into <cacheDir>/endfield-patch/extract/.
//  3. Parse patch.json (prefer local extracted patch.json; fallback to patch.V2PatchInfoURL with MD5 check).
//  4. Stage static files and hpatchz-patched VFS files into same-volume <gameDir>/.aether-stage, verifying every target MD5.
//  5. Pre-validate delete_files.txt, atomically commit all staged files into gameDir, then delete obsolete files.
//  6. Clean up temporary patch directories.
func (c *UpdaterClient) applyV2DeltaPatch(
	ctx context.Context,
	gameDir string,
	cacheDir string,
	dlOpts downloader.Options,
	patch *hgPatchInfo,
	hpatchzExe string,
	report func(model.TaskProgress),
) error {
	if patch == nil || len(patch.Patches) == 0 {
		return fmt.Errorf("增量补丁信息为空")
	}

	patchRoot := resolveEndfieldPatchCacheDir(cacheDir)
	downloadsDir := filepath.Join(patchRoot, "downloads")
	extractDir := filepath.Join(patchRoot, "extract")
	// Stage on the same volume as gameDir so final commit uses atomic os.Rename without double copying.
	stageDir := filepath.Join(gameDir, gameStageDirName)

	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		return fmt.Errorf("创建增量补丁下载缓存目录失败: %w", err)
	}

	// Step 1: Download only patch.Patches (resumable + MD5 verified).
	partPaths, err := c.downloadPatchParts(ctx, downloadsDir, dlOpts, patch.Patches, report)
	if err != nil {
		return err
	}

	// Step 2: Extract password-protected split ZIP archive using patch.CDKey.
	_ = os.RemoveAll(extractDir)
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return fmt.Errorf("创建增量补丁解压目录失败: %w", err)
	}
	defer os.RemoveAll(extractDir)

	if err := ExtractPasswordZipPacks(ctx, partPaths, extractDir, patch.CDKey, report); err != nil {
		return err
	}

	// Step 3: Load patch.json (prefer local extracted patch.json, fallback to patch.V2PatchInfoURL).
	manifest, err := c.loadV2PatchManifest(ctx, extractDir, patch)
	if err != nil {
		return err
	}

	// Step 4: Prepare same-volume staging directory and stage all static + VFS delta files.
	_ = os.RemoveAll(stageDir)
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return fmt.Errorf("创建增量补丁暂存目录失败: %w", err)
	}
	defer os.RemoveAll(stageDir)

	stagedMap := make(map[string]stagedDeltaEntry)

	// 4a. Copy static files from extractDir to stageDir (excluding vfs_files, diff_*, patch.json, delete_files.txt, config.ini).
	if err := stageStaticPatchFiles(ctx, extractDir, gameDir, stageDir, stagedMap, report); err != nil {
		return err
	}

	// 4b. Apply patch.json entries (LocalPath copies + hpatchz binary diffs) into stageDir with full MD5 verification.
	if manifest != nil {
		if err := c.stageV2PatchManifestFiles(ctx, extractDir, gameDir, stageDir, manifest, hpatchzExe, stagedMap, report); err != nil {
			return err
		}
	}

	// 4c. Pre-validate delete_files.txt BEFORE committing anything into gameDir.
	deletePlan, err := buildPatchDeletePlan(extractDir, gameDir, stagedMap)
	if err != nil {
		return err
	}

	// Step 5: Atomically commit all staged files into gameDir (only reached after ALL patches & MD5 checks passed).
	stagedList := make([]stagedDeltaEntry, 0, len(stagedMap))
	for _, entry := range stagedMap {
		stagedList = append(stagedList, entry)
	}
	totalCommit := len(stagedList)
	for i, item := range stagedList {
		if err := ctx.Err(); err != nil {
			return err
		}
		report(model.TaskProgress{
			Game:           GameID,
			Stage:          "replacing",
			CurrentFile:    item.relPath,
			CompletedFiles: i,
			TotalFiles:     totalCommit,
		})
		if err := commitStagedFileAtomically(item.stagedPath, item.destPath, item.size, item.md5Hex); err != nil {
			return fmt.Errorf("提交增量更新文件 %s 失败: %w", item.relPath, err)
		}
	}
	report(model.TaskProgress{
		Game:           GameID,
		Stage:          "replacing",
		CompletedFiles: totalCommit,
		TotalFiles:     totalCommit,
	})

	// Delete deprecated files listed in delete_files.txt ONLY AFTER all staged files are committed.
	for _, del := range deletePlan {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := removeFileIfExists(del.targetPath); err != nil {
			return fmt.Errorf("清理旧版废弃文件 %s 失败: %w", del.relPath, err)
		}
	}

	// Step 6: Remove temporary patch cache dirs cleanly after full commit succeeds.
	_ = os.RemoveAll(stageDir)
	_ = os.RemoveAll(extractDir)
	_ = os.RemoveAll(patchRoot)
	return nil
}

type stagedDeltaEntry struct {
	relPath    string
	stagedPath string
	destPath   string
	size       int64
	md5Hex     string
}

type patchDeleteEntry struct {
	relPath    string
	targetPath string
}

func (c *UpdaterClient) downloadPatchParts(
	ctx context.Context,
	downloadsDir string,
	dlOpts downloader.Options,
	packs []hgPack,
	report func(model.TaskProgress),
) ([]string, error) {
	partStagingDir, err := os.MkdirTemp(downloadsDir, ".parts-*")
	if err != nil {
		return nil, fmt.Errorf("创建补丁下载暂存目录失败: %w", err)
	}
	defer os.RemoveAll(partStagingDir)

	type resolvedPart struct {
		localPath    string
		expectedSize int64
		expectedMD5  string
		displayName  string
	}

	resolved := make([]resolvedPart, 0, len(packs))
	var totalBytes int64

	for i, p := range packs {
		if strings.TrimSpace(p.URL) == "" {
			return nil, fmt.Errorf("增量补丁分卷 #%d 缺少下载地址", i+1)
		}
		expSize, _ := strconv.ParseInt(strings.TrimSpace(p.PackageSize), 10, 64)
		if expSize < 0 {
			expSize = 0
		}
		expMD5 := strings.ToLower(strings.TrimSpace(p.MD5))
		if expMD5 != "" && !isValidMD5Hex(expMD5) {
			return nil, fmt.Errorf("增量补丁分卷 #%d 的 MD5 字段非法 (%q)", i+1, p.MD5)
		}

		name := packFileNameFromURL(p.URL, i)
		localPath := filepath.Join(downloadsDir, name)
		resolved = append(resolved, resolvedPart{
			localPath:    localPath,
			expectedSize: expSize,
			expectedMD5:  expMD5,
			displayName:  name,
		})
		totalBytes += expSize
	}

	alreadyVerified := make([]bool, len(resolved))
	var (
		verifiedFiles int
		verifiedBytes int64
		verifyStart   time.Time
		lastReport    time.Time
	)
	calcVerifySpeed := func(bytesDone int64) float64 {
		if verifyStart.IsZero() {
			return 0
		}
		elapsed := time.Since(verifyStart).Seconds()
		if elapsed <= 0 {
			return 0
		}
		return float64(bytesDone) / elapsed
	}
	ensureVerifyStart := func() {
		if verifyStart.IsZero() {
			verifyStart = time.Now()
		}
	}

	// Pass 1: verify already-cached split volumes with live progress reporting.
	var tasks []downloader.FileTask
	for i, rp := range resolved {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if (rp.expectedSize > 0 || rp.expectedMD5 != "") && model.IsRegularFile(rp.localPath) {
			info, statErr := os.Stat(rp.localPath)
			sizeMatches := statErr == nil && (rp.expectedSize == 0 || info.Size() == rp.expectedSize)
			if sizeMatches {
				ensureVerifyStart()
				report(model.TaskProgress{
					Game:             GameID,
					Stage:            "verifying",
					CurrentFile:      rp.displayName,
					CompletedFiles:   verifiedFiles,
					TotalFiles:       len(resolved),
					DownloadedBytes:  verifiedBytes,
					TotalBytes:       maxInt64(totalBytes, verifiedBytes),
					SpeedBytesPerSec: calcVerifySpeed(verifiedBytes),
				})
				lastReport = time.Now()

				var fileBytes int64
				ok, verifyErr := verifyFileWithProgress(ctx, rp.localPath, rp.expectedSize, rp.expectedMD5, func(delta int64) {
					fileBytes += delta
					curTotal := verifiedBytes + fileBytes
					if time.Since(lastReport) >= progressEmitInterval {
						lastReport = time.Now()
						report(model.TaskProgress{
							Game:             GameID,
							Stage:            "verifying",
							CurrentFile:      rp.displayName,
							CompletedFiles:   verifiedFiles,
							TotalFiles:       len(resolved),
							DownloadedBytes:  curTotal,
							TotalBytes:       maxInt64(totalBytes, curTotal),
							SpeedBytesPerSec: calcVerifySpeed(curTotal),
						})
					}
				})
				if verifyErr != nil && (errors.Is(verifyErr, context.Canceled) || errors.Is(verifyErr, context.DeadlineExceeded)) {
					return nil, verifyErr
				}
				if ok {
					alreadyVerified[i] = true
					verifiedFiles++
					if fileBytes > 0 {
						verifiedBytes += fileBytes
					} else if rp.expectedSize > 0 {
						verifiedBytes += rp.expectedSize
					} else {
						verifiedBytes += info.Size()
					}
					report(model.TaskProgress{
						Game:             GameID,
						Stage:            "verifying",
						CurrentFile:      rp.displayName,
						CompletedFiles:   verifiedFiles,
						TotalFiles:       len(resolved),
						DownloadedBytes:  verifiedBytes,
						TotalBytes:       maxInt64(totalBytes, verifiedBytes),
						SpeedBytesPerSec: calcVerifySpeed(verifiedBytes),
					})
					lastReport = time.Now()
					continue
				}
			}
		}

		tasks = append(tasks, downloader.FileTask{
			URL:          packs[i].URL,
			DestPath:     rp.localPath,
			ExpectedSize: rp.expectedSize,
			ExpectedMD5:  rp.expectedMD5,
			RelName:      rp.displayName,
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
			return nil, fmt.Errorf("下载增量补丁包失败: %w", err)
		}
	}

	// Pass 2: verify only newly downloaded files (skip alreadyVerified to avoid redundant multi-GB disk reads).
	partPaths := make([]string, len(resolved))
	for i, rp := range resolved {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if alreadyVerified[i] {
			partPaths[i] = rp.localPath
			continue
		}

		ensureVerifyStart()
		report(model.TaskProgress{
			Game:             GameID,
			Stage:            "verifying",
			CurrentFile:      rp.displayName,
			CompletedFiles:   verifiedFiles,
			TotalFiles:       len(resolved),
			DownloadedBytes:  verifiedBytes,
			TotalBytes:       maxInt64(totalBytes, verifiedBytes),
			SpeedBytesPerSec: calcVerifySpeed(verifiedBytes),
		})
		lastReport = time.Now()

		var fileBytes int64
		ok, verifyErr := verifyFileWithProgress(ctx, rp.localPath, rp.expectedSize, rp.expectedMD5, func(delta int64) {
			fileBytes += delta
			curTotal := verifiedBytes + fileBytes
			if time.Since(lastReport) >= progressEmitInterval {
				lastReport = time.Now()
				report(model.TaskProgress{
					Game:             GameID,
					Stage:            "verifying",
					CurrentFile:      rp.displayName,
					CompletedFiles:   verifiedFiles,
					TotalFiles:       len(resolved),
					DownloadedBytes:  curTotal,
					TotalBytes:       maxInt64(totalBytes, curTotal),
					SpeedBytesPerSec: calcVerifySpeed(curTotal),
				})
			}
		})
		if verifyErr != nil {
			return nil, fmt.Errorf("校验增量补丁分卷 %s 失败: %w", rp.displayName, verifyErr)
		}
		if !ok {
			_ = os.Remove(rp.localPath)
			return nil, fmt.Errorf("增量补丁分卷 %s 的 MD5 或大小校验失败，已终止更新并保留原文件", rp.displayName)
		}
		verifiedFiles++
		if fileBytes > 0 {
			verifiedBytes += fileBytes
		} else if rp.expectedSize > 0 {
			verifiedBytes += rp.expectedSize
		}
		report(model.TaskProgress{
			Game:             GameID,
			Stage:            "verifying",
			CurrentFile:      rp.displayName,
			CompletedFiles:   verifiedFiles,
			TotalFiles:       len(resolved),
			DownloadedBytes:  verifiedBytes,
			TotalBytes:       maxInt64(totalBytes, verifiedBytes),
			SpeedBytesPerSec: calcVerifySpeed(verifiedBytes),
		})
		lastReport = time.Now()
		partPaths[i] = rp.localPath
	}
	return partPaths, nil
}

func (c *UpdaterClient) loadV2PatchManifest(
	ctx context.Context,
	extractDir string,
	patch *hgPatchInfo,
) (*hgPatchManifest, error) {
	localPath := filepath.Join(extractDir, patchManifestFileName)
	var localErr error
	if info, err := os.Lstat(localPath); err == nil && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 && info.Size() > 0 {
		raw, readErr := os.ReadFile(localPath)
		if readErr == nil {
			manifest, parseErr := parseV2PatchManifest(raw)
			if parseErr == nil {
				return manifest, nil
			}
			localErr = parseErr
		} else {
			localErr = readErr
		}
	}

	remoteURL := strings.TrimSpace(patch.V2PatchInfoURL)
	if remoteURL != "" {
		raw, err := c.getBytes(ctx, remoteURL)
		if err != nil {
			return nil, fmt.Errorf("下载增量补丁清单 patch.json 失败: %w", err)
		}
		if expSize, err := strconv.ParseInt(strings.TrimSpace(patch.V2PatchInfoSize), 10, 64); err == nil && expSize > 0 {
			if int64(len(raw)) != expSize {
				return nil, fmt.Errorf("增量补丁清单 patch.json 大小不匹配 (实际 %d，期望 %d)", len(raw), expSize)
			}
		}
		if expMD5 := strings.ToLower(strings.TrimSpace(patch.V2PatchInfoMD5)); expMD5 != "" {
			if !isValidMD5Hex(expMD5) {
				return nil, fmt.Errorf("增量补丁清单 patch.json 的期望 MD5 非法 (%q)", patch.V2PatchInfoMD5)
			}
			sum := md5.Sum(raw)
			actual := hex.EncodeToString(sum[:])
			if actual != expMD5 {
				return nil, fmt.Errorf("增量补丁清单 patch.json 的 MD5 不匹配 (实际 %s，期望 %s)", actual, expMD5)
			}
		}
		manifest, err := parseV2PatchManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("解析远端增量补丁清单 patch.json 失败: %w", err)
		}
		return manifest, nil
	}

	if localErr != nil {
		return nil, fmt.Errorf("解析本地增量补丁清单 patch.json 失败: %w", localErr)
	}
	// Neither local patch.json nor V2PatchInfoURL provided: treat as static-only delta update.
	return nil, nil
}

func parseV2PatchManifest(raw []byte) (*hgPatchManifest, error) {
	trimmed := bytes.TrimPrefix(bytes.TrimSpace(raw), []byte("\xEF\xBB\xBF"))
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("patch.json 内容为空")
	}
	var manifest hgPatchManifest
	if err := json.Unmarshal(trimmed, &manifest); err != nil {
		return nil, err
	}
	if manifest.Files == nil {
		return nil, fmt.Errorf("patch.json 缺少 files 字段")
	}
	return &manifest, nil
}

func isReservedPatchArchiveFile(relSlash string) bool {
	lower := strings.ToLower(strings.TrimPrefix(relSlash, "./"))
	if lower == "patch.json" || lower == "delete_files.txt" || lower == strings.ToLower(ConfigFileName) {
		return true
	}
	if lower == "vfs_files" || strings.HasPrefix(lower, "vfs_files/") {
		return true
	}
	if strings.HasPrefix(lower, "diff_") {
		return true
	}
	return false
}

func stageStaticPatchFiles(
	ctx context.Context,
	extractDir string,
	gameDir string,
	stageDir string,
	stagedMap map[string]stagedDeltaEntry,
	report func(model.TaskProgress),
) error {
	type staticFileEntry struct {
		srcPath    string
		stagedPath string
		destPath   string
		relSlash   string
		size       int64
	}

	var files []staticFileEntry
	var totalBytes int64
	if err := filepath.WalkDir(extractDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("补丁解压目录包含非法符号链接: %s", path)
		}
		if d.IsDir() {
			return nil
		}

		relOS, err := filepath.Rel(extractDir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(filepath.Clean(relOS))
		if isReservedPatchArchiveFile(relSlash) {
			return nil
		}

		destPath, err := safeJoinGamePath(gameDir, relSlash)
		if err != nil {
			return fmt.Errorf("静态补丁文件路径越界: %w", err)
		}
		stagedPath, err := safeJoinGamePath(stageDir, relSlash)
		if err != nil {
			return fmt.Errorf("静态补丁暂存路径越界: %w", err)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sz := info.Size()
		if sz < 0 {
			sz = 0
		}
		totalBytes += sz
		files = append(files, staticFileEntry{
			srcPath:    path,
			stagedPath: stagedPath,
			destPath:   destPath,
			relSlash:   relSlash,
			size:       sz,
		})
		return nil
	}); err != nil {
		return err
	}

	totalFiles := len(files)
	if totalFiles == 0 {
		return nil
	}

	var stagedBytes int64
	stageStart := time.Now()
	lastReport := time.Time{}
	calcSpeed := func(bytesDone int64) float64 {
		elapsed := time.Since(stageStart).Seconds()
		if elapsed <= 0 {
			return 0
		}
		return float64(bytesDone) / elapsed
	}

	for i, item := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		report(model.TaskProgress{
			Game:             GameID,
			Stage:            "staging",
			CurrentFile:      item.relSlash,
			CompletedFiles:   i,
			TotalFiles:       totalFiles,
			DownloadedBytes:  stagedBytes,
			TotalBytes:       maxInt64(totalBytes, stagedBytes),
			SpeedBytesPerSec: calcSpeed(stagedBytes),
		})
		lastReport = time.Now()

		var fileBytes int64
		written, sumHex, err := copyFileWithMD5Progress(ctx, item.srcPath, item.stagedPath, func(delta int64) {
			fileBytes += delta
			curTotal := stagedBytes + fileBytes
			if time.Since(lastReport) >= progressEmitInterval {
				lastReport = time.Now()
				report(model.TaskProgress{
					Game:             GameID,
					Stage:            "staging",
					CurrentFile:      item.relSlash,
					CompletedFiles:   i,
					TotalFiles:       totalFiles,
					DownloadedBytes:  curTotal,
					TotalBytes:       maxInt64(totalBytes, curTotal),
					SpeedBytesPerSec: calcSpeed(curTotal),
				})
			}
		})
		if err != nil {
			return fmt.Errorf("暂存静态补丁文件 %s 失败: %w", item.relSlash, err)
		}

		stagedMap[strings.ToLower(item.relSlash)] = stagedDeltaEntry{
			relPath:    item.relSlash,
			stagedPath: item.stagedPath,
			destPath:   item.destPath,
			size:       written,
			md5Hex:     sumHex,
		}
		stagedBytes += written
	}

	report(model.TaskProgress{
		Game:             GameID,
		Stage:            "staging",
		CompletedFiles:   totalFiles,
		TotalFiles:       totalFiles,
		DownloadedBytes:  stagedBytes,
		TotalBytes:       maxInt64(totalBytes, stagedBytes),
		SpeedBytesPerSec: calcSpeed(stagedBytes),
	})
	return nil
}

func (c *UpdaterClient) stageV2PatchManifestFiles(
	ctx context.Context,
	extractDir string,
	gameDir string,
	stageDir string,
	manifest *hgPatchManifest,
	hpatchzExe string,
	stagedMap map[string]stagedDeltaEntry,
	report func(model.TaskProgress),
) error {
	vfsRel := ""
	if manifest.VFSBasePath != nil {
		vfsRel = strings.Trim(strings.ReplaceAll(strings.TrimSpace(*manifest.VFSBasePath), "\\", "/"), "/")
	}
	if vfsRel != "" {
		if _, err := safeJoinGamePath(gameDir, vfsRel); err != nil {
			return fmt.Errorf("patch.json 的 vfs_base_path 越界: %w", err)
		}
		if _, err := safeJoinGamePath(stageDir, vfsRel); err != nil {
			return fmt.Errorf("patch.json 的 vfs_base_path 越界: %w", err)
		}
	}

	// Pass 1: validate ALL manifest paths, MD5 formats, and output uniqueness BEFORE processing.
	reservedOutputs := make(map[string]struct{}, len(manifest.Files))
	var actionableCount int
	var totalActionableBytes int64

	for i, node := range manifest.Files {
		name := strings.TrimSpace(node.Name)
		if name == "" {
			return fmt.Errorf("patch.json 第 %d 项缺少文件名称 (name)", i+1)
		}
		targetRel := joinVFSRelPath(vfsRel, name)
		destPath, err := safeJoinGamePath(gameDir, targetRel)
		if err != nil {
			return fmt.Errorf("patch.json 目标路径越界 (%q): %w", node.Name, err)
		}
		stagedPath, err := safeJoinGamePath(stageDir, targetRel)
		if err != nil {
			return fmt.Errorf("patch.json 暂存路径越界 (%q): %w", node.Name, err)
		}
		if strings.EqualFold(filepath.ToSlash(targetRel), ConfigFileName) {
			return fmt.Errorf("patch.json 不允许直接覆写 %s", ConfigFileName)
		}
		key := strings.ToLower(stagedPath)
		if _, dup := reservedOutputs[key]; dup {
			return fmt.Errorf("patch.json 存在重复目标路径: %q", targetRel)
		}
		reservedOutputs[key] = struct{}{}

		if md5Hex := strings.ToLower(strings.TrimSpace(node.MD5)); md5Hex != "" && !isValidMD5Hex(md5Hex) {
			return fmt.Errorf("patch.json 条目 %q 的 MD5 非法 (%q)", node.Name, node.MD5)
		}
		if node.Size < 0 {
			return fmt.Errorf("patch.json 条目 %q 的文件大小非法 (%d)", node.Name, node.Size)
		}

		if lp := strings.TrimSpace(node.LocalPath); lp != "" {
			if _, err := safeJoinGamePath(extractDir, lp); err != nil {
				return fmt.Errorf("patch.json local_path 越界 (%q): %w", lp, err)
			}
			actionableCount++
			totalActionableBytes += node.Size
		} else if len(node.Patches) > 0 {
			for _, pn := range node.Patches {
				bf := strings.TrimSpace(pn.BaseFile)
				pp := strings.TrimSpace(pn.PatchPath)
				if bf == "" || pp == "" {
					return fmt.Errorf("patch.json 条目 %q 的差分节点缺少 base_file 或 patch 路径", node.Name)
				}
				if _, err := safeJoinGamePath(gameDir, joinVFSRelPath(vfsRel, bf)); err != nil {
					return fmt.Errorf("patch.json base_file 越界 (%q): %w", bf, err)
				}
				if _, err := safeJoinGamePath(extractDir, pp); err != nil {
					return fmt.Errorf("patch.json patch 路径越界 (%q): %w", pp, err)
				}
				if bmd5 := strings.ToLower(strings.TrimSpace(pn.BaseMD5)); bmd5 != "" && !isValidMD5Hex(bmd5) {
					return fmt.Errorf("patch.json 条目 %q 的 base_md5 非法 (%q)", node.Name, pn.BaseMD5)
				}
			}
			actionableCount++
			totalActionableBytes += node.Size
		}
		_ = destPath
	}

	// Build basename fallback lookup map for extractDir (matching Hi3Helper.Plugin.Hypergryph).
	extractFileMap := make(map[string]string)
	_ = filepath.WalkDir(extractDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		base := strings.ToLower(filepath.Base(path))
		if _, exists := extractFileMap[base]; !exists {
			extractFileMap[base] = path
		}
		return nil
	})

	// Pass 2: execute LocalPath copies and hpatchz binary patches into stageDir.
	completed := 0
	var completedBytes int64

	for _, node := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		targetRel := filepath.ToSlash(filepath.Clean(joinVFSRelPath(vfsRel, strings.TrimSpace(node.Name))))
		destPath, err := safeJoinGamePath(gameDir, targetRel)
		if err != nil {
			return err
		}
		stagedPath, err := safeJoinGamePath(stageDir, targetRel)
		if err != nil {
			return err
		}
		expMD5 := strings.ToLower(strings.TrimSpace(node.MD5))

		switch {
		case strings.TrimSpace(node.LocalPath) != "":
			report(model.TaskProgress{
				Game:            GameID,
				Stage:           "patching",
				CurrentFile:     targetRel,
				CompletedFiles:  completed,
				TotalFiles:      actionableCount,
				DownloadedBytes: completedBytes,
				TotalBytes:      totalActionableBytes,
			})

			srcPath, resolveErr := resolveExtractedFile(extractDir, extractFileMap, node.LocalPath)
			if resolveErr != nil {
				return fmt.Errorf("补丁缺少新增/替换文件 %s (%s): %w", targetRel, node.LocalPath, resolveErr)
			}

			written, actualMD5, copyErr := copyFileWithMD5(ctx, srcPath, stagedPath)
			if copyErr != nil {
				return fmt.Errorf("复制补丁文件 %s 失败: %w", targetRel, copyErr)
			}
			if node.Size > 0 && written != node.Size {
				_ = os.Remove(stagedPath)
				return fmt.Errorf("补丁文件 %s 大小校验失败 (实际 %d，期望 %d)", targetRel, written, node.Size)
			}
			if expMD5 != "" && actualMD5 != expMD5 {
				_ = os.Remove(stagedPath)
				return fmt.Errorf("补丁文件 %s 的 MD5 校验失败 (实际 %s，期望 %s)", targetRel, actualMD5, expMD5)
			}

			stagedMap[strings.ToLower(targetRel)] = stagedDeltaEntry{
				relPath:    targetRel,
				stagedPath: stagedPath,
				destPath:   destPath,
				size:       written,
				md5Hex:     actualMD5,
			}
			completed++
			completedBytes += written

		case len(node.Patches) > 0:
			report(model.TaskProgress{
				Game:            GameID,
				Stage:           "patching",
				CurrentFile:     targetRel,
				CompletedFiles:  completed,
				TotalFiles:      actionableCount,
				DownloadedBytes: completedBytes,
				TotalBytes:      totalActionableBytes,
			})

			patchNode, baseFilePath, diffFilePath, pickErr := selectPatchCandidate(gameDir, extractDir, extractFileMap, vfsRel, node.Patches)
			if pickErr != nil {
				return fmt.Errorf("无法为目标文件 %s 匹配差分基准文件: %w", targetRel, pickErr)
			}

			if bmd5 := strings.ToLower(strings.TrimSpace(patchNode.BaseMD5)); bmd5 != "" {
				ok, verifyErr := downloader.VerifyFile(baseFilePath, 0, bmd5, "")
				if verifyErr != nil {
					return fmt.Errorf("校验基准文件 %s 失败: %w", patchNode.BaseFile, verifyErr)
				}
				if !ok {
					return fmt.Errorf("基准文件 %s 的 MD5 与补丁要求不匹配，无法应用差分到 %s", patchNode.BaseFile, targetRel)
				}
			}

			diffInfo, statErr := os.Stat(diffFilePath)
			if statErr != nil {
				return fmt.Errorf("读取差分文件 %s 失败: %w", patchNode.PatchPath, statErr)
			}

			if diffInfo.Size() == 0 {
				// Empty diff file means direct copy from base file (matching Hi3Helper.Plugin.Hypergryph).
				if _, _, copyErr := copyFileWithMD5(ctx, baseFilePath, stagedPath); copyErr != nil {
					return fmt.Errorf("复制空差分目标文件 %s 失败: %w", targetRel, copyErr)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(stagedPath), 0o755); err != nil {
					return fmt.Errorf("创建差分暂存目录失败: %w", err)
				}
				var patchErr error
				if c.PatchRunner != nil {
					patchErr = c.PatchRunner(ctx, baseFilePath, diffFilePath, stagedPath)
				} else {
					patchErr = hpatch.ApplyPatch(ctx, hpatchzExe, baseFilePath, diffFilePath, stagedPath)
				}
				if patchErr != nil {
					_ = os.Remove(stagedPath)
					return fmt.Errorf("应用差分补丁到 %s 失败: %w", targetRel, patchErr)
				}
			}

			// Strictly verify patched output size and MD5 BEFORE staging is ever committed to gameDir.
			actualMD5, written, hashErr := downloader.HashFileMD5(stagedPath)
			if hashErr != nil {
				_ = os.Remove(stagedPath)
				return fmt.Errorf("校验差分输出文件 %s 失败: %w", targetRel, hashErr)
			}
			if node.Size > 0 && written != node.Size {
				_ = os.Remove(stagedPath)
				return fmt.Errorf("差分输出文件 %s 大小校验失败 (实际 %d，期望 %d)，已中止更新并保留原文件", targetRel, written, node.Size)
			}
			if expMD5 != "" && actualMD5 != expMD5 {
				_ = os.Remove(stagedPath)
				return fmt.Errorf("差分输出文件 %s 的 MD5 校验失败 (实际 %s，期望 %s)，已中止更新并保留原文件", targetRel, actualMD5, expMD5)
			}

			stagedMap[strings.ToLower(targetRel)] = stagedDeltaEntry{
				relPath:    targetRel,
				stagedPath: stagedPath,
				destPath:   destPath,
				size:       written,
				md5Hex:     actualMD5,
			}
			completed++
			completedBytes += written

		default:
			// Verify-only / unchanged file in gameDir: nothing to stage.
		}
	}

	report(model.TaskProgress{
		Game:            GameID,
		Stage:           "patching",
		CompletedFiles:  actionableCount,
		TotalFiles:      actionableCount,
		DownloadedBytes: completedBytes,
		TotalBytes:      maxInt64(totalActionableBytes, completedBytes),
	})
	return nil
}

func joinVFSRelPath(vfsRel, entryPath string) string {
	cleanEntry := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(entryPath), "\\", "/"), "/")
	if vfsRel == "" {
		return cleanEntry
	}
	prefix := vfsRel + "/"
	if strings.HasPrefix(strings.ToLower(cleanEntry), strings.ToLower(prefix)) {
		return cleanEntry
	}
	return prefix + cleanEntry
}

func resolveExtractedFile(extractDir string, extractFileMap map[string]string, relPath string) (string, error) {
	p, err := safeJoinGamePath(extractDir, strings.TrimSpace(relPath))
	if err != nil {
		return "", err
	}
	if model.IsRegularFile(p) {
		return p, nil
	}
	if fallback, ok := extractFileMap[strings.ToLower(filepath.Base(p))]; ok && model.IsRegularFile(fallback) {
		return fallback, nil
	}
	return "", os.ErrNotExist
}

func selectPatchCandidate(
	gameDir string,
	extractDir string,
	extractFileMap map[string]string,
	vfsRel string,
	candidates []hgPatchDiffInfo,
) (hgPatchDiffInfo, string, string, error) {
	var firstErr error
	for _, cand := range candidates {
		basePath, err := safeJoinGamePath(gameDir, joinVFSRelPath(vfsRel, cand.BaseFile))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !model.IsRegularFile(basePath) {
			if firstErr == nil {
				firstErr = fmt.Errorf("本地基准文件不存在: %s", cand.BaseFile)
			}
			continue
		}
		diffPath, err := resolveExtractedFile(extractDir, extractFileMap, cand.PatchPath)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("补丁差分文件不存在: %s", cand.PatchPath)
			}
			continue
		}
		// If multiple candidates exist, prefer one whose BaseMD5 matches.
		if len(candidates) > 1 && strings.TrimSpace(cand.BaseMD5) != "" {
			if ok, _ := downloader.VerifyFile(basePath, 0, cand.BaseMD5, ""); !ok {
				if firstErr == nil {
					firstErr = fmt.Errorf("基准文件 %s 的 MD5 不匹配", cand.BaseFile)
				}
				continue
			}
		}
		return cand, basePath, diffPath, nil
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("没有可用的差分候选节点")
	}
	return hgPatchDiffInfo{}, "", "", firstErr
}

func buildPatchDeletePlan(
	extractDir string,
	gameDir string,
	stagedMap map[string]stagedDeltaEntry,
) ([]patchDeleteEntry, error) {
	deleteListPath := filepath.Join(extractDir, patchDeleteListName)
	info, err := os.Lstat(deleteListPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("检查 %s 失败: %w", patchDeleteListName, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("拒绝读取符号链接形式的 %s", patchDeleteListName)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s 不应为目录", patchDeleteListName)
	}

	raw, err := os.ReadFile(deleteListPath)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", patchDeleteListName, err)
	}
	content := strings.TrimPrefix(string(raw), "\uFEFF")

	var plan []patchDeleteEntry
	seen := make(map[string]struct{})
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		norm := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(line, "\\", "/")))
		if strings.EqualFold(norm, ConfigFileName) {
			continue
		}
		// Strict traversal guard on EVERY line in delete_files.txt!
		targetPath, pathErr := safeJoinGamePath(gameDir, line)
		if pathErr != nil {
			return nil, fmt.Errorf("%s 包含越界删除路径 (%q): %w", patchDeleteListName, line, pathErr)
		}
		key := strings.ToLower(norm)
		// Never delete a file that was newly staged/replaced in this update.
		if _, staged := stagedMap[key]; staged {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		plan = append(plan, patchDeleteEntry{
			relPath:    norm,
			targetPath: targetPath,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", patchDeleteListName, err)
	}
	return plan, nil
}

func verifyFileWithProgress(
	ctx context.Context,
	path string,
	expectedSize int64,
	expectedMD5 string,
	onDelta func(int64),
) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if info.IsDir() {
		return false, nil
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return false, nil
	}
	expMD5 := strings.ToLower(strings.TrimSpace(expectedMD5))
	if expMD5 == "" {
		return true, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	h := md5.New()
	buf := make([]byte, progressChunkSize)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
			if onDelta != nil {
				onDelta(int64(n))
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return false, rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)) == expMD5, nil
}

func copyWithProgress(ctx context.Context, dst io.Writer, src io.Reader, onDelta func(int64)) (int64, error) {
	buf := make([]byte, progressChunkSize)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			wn, werr := dst.Write(buf[:n])
			total += int64(wn)
			if onDelta != nil && wn > 0 {
				onDelta(int64(wn))
			}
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

func copyFileWithMD5(ctx context.Context, srcPath, destPath string) (int64, string, error) {
	return copyFileWithMD5Progress(ctx, srcPath, destPath, nil)
}

func copyFileWithMD5Progress(ctx context.Context, srcPath, destPath string, onDelta func(int64)) (int64, string, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, "", err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return 0, "", err
	}
	defer src.Close()

	dst, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, "", err
	}
	h := md5.New()
	written, copyErr := copyWithProgress(ctx, io.MultiWriter(dst, h), src, onDelta)
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(destPath)
		return 0, "", copyErr
	}
	if syncErr != nil {
		_ = os.Remove(destPath)
		return 0, "", syncErr
	}
	if closeErr != nil {
		_ = os.Remove(destPath)
		return 0, "", closeErr
	}
	return written, hex.EncodeToString(h.Sum(nil)), nil
}

func commitStagedFileAtomically(stagedPath, destPath string, expectedSize int64, expectedMD5 string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return fmt.Errorf("创建目标目录失败: %w", err)
	}
	// Try fast same-volume atomic rename first.
	if err := os.Rename(stagedPath, destPath); err == nil {
		return nil
	}
	if model.IsRegularFile(destPath) {
		_ = os.Chmod(destPath, 0o644)
		if err := os.Rename(stagedPath, destPath); err == nil {
			return nil
		}
	}
	// Fallback to verified copy+rename if rename fails (e.g. cross-volume edge case).
	return replaceFileAtomically(stagedPath, destPath, expectedSize, expectedMD5)
}

func removeFileIfExists(targetPath string) error {
	info, err := os.Lstat(targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		return nil
	}
	if err := os.Remove(targetPath); err != nil {
		_ = os.Chmod(targetPath, 0o644)
		if err2 := os.Remove(targetPath); err2 != nil && !errors.Is(err2, os.ErrNotExist) {
			return err2
		}
	}
	return nil
}
