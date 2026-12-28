//go:build windows

package genshin_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/klauspost/compress/zstd"

	"aether/internal/downloader"
	"aether/internal/games"
	"aether/internal/games/genshin"
	"aether/internal/model"
)

func TestGameImplementsUpdaterProvider(t *testing.T) {
	var _ games.UpdaterProvider = genshin.New()
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"7.2.0", "7.3.0", -1},
		{"7.2.0", "7.10.0", -1},
		{"7.3.0", "7.3.0", 0},
		{"7.3", "7.3.0", 0},
		{"v7.4.0", "7.3.1", 1},
	}
	for _, tc := range cases {
		if got := genshin.CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckUpdateStates(t *testing.T) {
	var (
		remoteTag   atomic.Value
		returnError atomic.Bool
	)
	remoteTag.Store("7.3.0")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if returnError.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"retcode":-1,"message":"server busy"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"retcode": 0,
			"message": "OK",
			"data": map[string]any{
				"game_branches": []map[string]any{
					{
						"game": map[string]any{"id": genshin.CNGameID, "biz": genshin.CNGameBiz},
						"main": map[string]any{
							"package_id": "pkg_cn_1",
							"branch":     "main",
							"password":   "pwd_1",
							"tag":        remoteTag.Load().(string),
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	client := &genshin.UpdaterClient{
		HypAPIBaseURL:    srv.URL,
		SophonAPIBaseURL: srv.URL,
		HTTPClient:       srv.Client(),
	}

	// 1. not_installed
	emptyDir := t.TempDir()
	info, err := client.CheckUpdate(context.Background(), emptyDir)
	if err != nil {
		t.Fatalf("CheckUpdate(not_installed) unexpected err: %v", err)
	}
	if info.Status != "not_installed" {
		t.Fatalf("status = %q, want not_installed", info.Status)
	}

	// Prepare installed mock game dir with config.ini game_version=7.2.0
	gameDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gameDir, genshin.ExeName), []byte("stub"), 0o644); err != nil {
		t.Fatalf("WriteFile YuanShen.exe: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, genshin.ConfigFileName), []byte("[General]\nchannel=1\ngame_version=7.2.0\nsub_channel=0\n"), 0o644); err != nil {
		t.Fatalf("WriteFile config.ini: %v", err)
	}

	// 2. update_available
	info, err = client.CheckUpdate(context.Background(), gameDir)
	if err != nil {
		t.Fatalf("CheckUpdate(update_available) failed: %v", err)
	}
	if info.Status != "update_available" || info.LocalVersion != "7.2.0" || info.RemoteVersion != "7.3.0" {
		t.Fatalf("unexpected update_available info: %+v", info)
	}

	// 3. up_to_date
	remoteTag.Store("7.2.0")
	info, err = client.CheckUpdate(context.Background(), gameDir)
	if err != nil {
		t.Fatalf("CheckUpdate(up_to_date) failed: %v", err)
	}
	if info.Status != "up_to_date" {
		t.Fatalf("status = %q, want up_to_date", info.Status)
	}

	// 4. API error populates Status="error" and FallbackHint
	returnError.Store(true)
	info, err = client.CheckUpdate(context.Background(), gameDir)
	if err == nil {
		t.Fatalf("expected error on HTTP 500, got nil")
	}
	if info.Status != "error" || !strings.Contains(info.FallbackHint, "打开官方启动器") {
		t.Fatalf("unexpected error VersionInfo: %+v", info)
	}
}

func TestDecodeSophonManifest_ProtobufZstdRoundTrip(t *testing.T) {
	want := genshin.SophonManifest{
		Assets: []genshin.SophonAsset{
			{
				Name: "YuanShen_Data/data.bin",
				Type: 0,
				Size: 1024,
				MD5:  "0123456789abcdef0123456789abcdef",
				Chunks: []genshin.SophonChunk{
					{
						ID:               "chunk_a",
						DecompressedMD5:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
						Offset:           0,
						CompressedSize:   256,
						DecompressedSize: 512,
						CompressedMD5:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
					},
					{
						ID:               "chunk_b",
						DecompressedMD5:  "cccccccccccccccccccccccccccccccc",
						Offset:           512,
						CompressedSize:   200,
						DecompressedSize: 512,
					},
				},
			},
			{
				Name: "YuanShen_Data/EmptyDir",
				Type: genshin.SophonAssetTypeDir,
				Size: 0,
			},
		},
	}

	rawProto := encodeSophonManifestProto(want)
	compressed := mustZstdCompress(t, rawProto)

	// Decode from zstd-compressed bytes
	gotZstd, err := genshin.DecodeSophonManifest(compressed)
	if err != nil {
		t.Fatalf("DecodeSophonManifest(zstd) failed: %v", err)
	}
	assertManifestEqual(t, gotZstd, &want)

	// Decode from raw uncompressed protobuf bytes
	gotRaw, err := genshin.DecodeSophonManifest(rawProto)
	if err != nil {
		t.Fatalf("DecodeSophonManifest(raw) failed: %v", err)
	}
	assertManifestEqual(t, gotRaw, &want)
}

func TestSophonVerifyRepairUpdateAndFailureSafety(t *testing.T) {
	// Construct 3 synthetic game assets:
	// 1. valid.bin   -> already valid on disk (must NOT be downloaded!)
	// 2. corrupt.bin -> wrong bytes on disk (must be repaired from 2 zstd chunks)
	// 3. missing.bin -> missing on disk (must be downloaded & created)
	validBytes := []byte("valid-existing-game-file-content-unchanged")
	corruptChunk0 := []byte("REPAIRED-FIRST-HALF-")
	corruptChunk1 := []byte("REPAIRED-SECOND-HALF-OK!")
	corruptFull := append(append([]byte(nil), corruptChunk0...), corruptChunk1...)
	missingBytes := []byte("brand-new-7.3.0-asset-payload")

	chunkMap := map[string][]byte{
		"chunk_valid":     mustZstdCompress(t, validBytes),
		"chunk_corrupt_0": mustZstdCompress(t, corruptChunk0),
		"chunk_corrupt_1": mustZstdCompress(t, corruptChunk1),
		"chunk_missing":   mustZstdCompress(t, missingBytes),
	}

	manifest := genshin.SophonManifest{
		Assets: []genshin.SophonAsset{
			{
				Name: "YuanShen_Data/valid.bin",
				Type: 0,
				Size: int64(len(validBytes)),
				MD5:  md5Hex(validBytes),
				Chunks: []genshin.SophonChunk{
					{
						ID:               "chunk_valid",
						DecompressedMD5:  md5Hex(validBytes),
						Offset:           0,
						CompressedSize:   int64(len(chunkMap["chunk_valid"])),
						DecompressedSize: int64(len(validBytes)),
					},
				},
			},
			{
				Name: "YuanShen_Data/corrupt.bin",
				Type: 0,
				Size: int64(len(corruptFull)),
				MD5:  md5Hex(corruptFull),
				Chunks: []genshin.SophonChunk{
					{
						ID:               "chunk_corrupt_0",
						DecompressedMD5:  md5Hex(corruptChunk0),
						Offset:           0,
						CompressedSize:   int64(len(chunkMap["chunk_corrupt_0"])),
						DecompressedSize: int64(len(corruptChunk0)),
					},
					{
						ID:               "chunk_corrupt_1",
						DecompressedMD5:  md5Hex(corruptChunk1),
						Offset:           int64(len(corruptChunk0)),
						CompressedSize:   int64(len(chunkMap["chunk_corrupt_1"])),
						DecompressedSize: int64(len(corruptChunk1)),
					},
				},
			},
			{
				Name: "YuanShen_Data/missing.bin",
				Type: 0,
				Size: int64(len(missingBytes)),
				MD5:  md5Hex(missingBytes),
				Chunks: []genshin.SophonChunk{
					{
						ID:               "chunk_missing",
						DecompressedMD5:  md5Hex(missingBytes),
						Offset:           0,
						CompressedSize:   int64(len(chunkMap["chunk_missing"])),
						DecompressedSize: int64(len(missingBytes)),
					},
				},
			},
		},
	}
	manifestBytes := mustZstdCompress(t, encodeSophonManifestProto(manifest))

	var (
		validChunkRequested atomic.Int32
		corruptChunkServe   atomic.Bool
	)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/getGameBranches":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"message": "OK",
				"data": map[string]any{
					"game_branches": []map[string]any{
						{
							"game": map[string]any{"id": genshin.CNGameID, "biz": genshin.CNGameBiz},
							"main": map[string]any{
								"package_id": "pkg_cn_730",
								"branch":     "main",
								"password":   "secret",
								"tag":        "7.3.0",
							},
						},
					},
				},
			})
		case r.URL.Path == "/getBuild":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"message": "OK",
				"data": map[string]any{
					"build_id": "build_730",
					"tag":      "7.3.0",
					"manifests": []map[string]any{
						{
							"category_id":    "1",
							"category_name":  "game",
							"matching_field": "game",
							"manifest": map[string]any{
								"id":                "manifest_game_730",
								"checksum":          md5Hex(encodeSophonManifestProto(manifest)),
								"compressed_size":   len(manifestBytes),
								"uncompressed_size": len(encodeSophonManifestProto(manifest)),
							},
							"manifest_download": map[string]any{
								"compression": 1,
								"url_prefix":  srvURL + "/manifests",
							},
							"chunk_download": map[string]any{
								"compression": 1,
								"url_prefix":  srvURL + "/chunks",
							},
						},
					},
				},
			})
		case r.URL.Path == "/manifests/manifest_game_730":
			_, _ = w.Write(manifestBytes)
		case strings.HasPrefix(r.URL.Path, "/chunks/"):
			id := strings.TrimPrefix(r.URL.Path, "/chunks/")
			if id == "chunk_valid" {
				validChunkRequested.Add(1)
			}
			if corruptChunkServe.Load() && id == "chunk_corrupt_1" {
				bad := mustZstdCompress(t, []byte("TAMPERED-BAD-MD5-CONTENT"))
				_, _ = w.Write(bad)
				return
			}
			data, ok := chunkMap[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	client := &genshin.UpdaterClient{
		HypAPIBaseURL:    srv.URL,
		SophonAPIBaseURL: srv.URL,
		HTTPClient:       srv.Client(),
	}

	setupGameDir := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, genshin.ExeName), []byte("stub"), 0o644); err != nil {
			t.Fatalf("WriteFile YuanShen.exe: %v", err)
		}
		iniContent := "[General]\nchannel=1\ncps=mihoyo\ngame_version=7.2.0\nsub_channel=0\n"
		if err := os.WriteFile(filepath.Join(dir, genshin.ConfigFileName), []byte(iniContent), 0o644); err != nil {
			t.Fatalf("WriteFile config.ini: %v", err)
		}
		dataSub := filepath.Join(dir, genshin.DataDirName)
		if err := os.MkdirAll(dataSub, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dataSub, "valid.bin"), validBytes, 0o644); err != nil {
			t.Fatalf("WriteFile valid.bin: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dataSub, "corrupt.bin"), []byte("OLD-CORRUPT-BYTES"), 0o644); err != nil {
			t.Fatalf("WriteFile corrupt.bin: %v", err)
		}
		return dir
	}

	// Subtest 1: Failure-safety — bad chunk MD5 must fail AND preserve existing corrupt.bin untouched.
	t.Run("FailureSafetyPreservesExistingFile", func(t *testing.T) {
		gameDir := setupGameDir(t)
		cacheDir := t.TempDir()
		corruptChunkServe.Store(true)
		defer corruptChunkServe.Store(false)

		err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, nil)
		if err == nil {
			t.Fatalf("expected UpdateGame to fail on bad chunk MD5, got nil")
		}
		if !strings.Contains(err.Error(), "打开官方启动器") {
			t.Fatalf("expected fallback hint in error, got: %v", err)
		}

		// Verify existing corrupt.bin was NOT modified or truncated.
		stillOld, readErr := os.ReadFile(filepath.Join(gameDir, genshin.DataDirName, "corrupt.bin"))
		if readErr != nil {
			t.Fatalf("ReadFile corrupt.bin: %v", readErr)
		}
		if string(stillOld) != "OLD-CORRUPT-BYTES" {
			t.Fatalf("existing file was modified on failed update: got %q", string(stillOld))
		}
		// config.ini must still be 7.2.0
		ini, err := genshin.ReadConfigINI(gameDir)
		if err != nil || ini.GameVersion != "7.2.0" {
			t.Fatalf("expected config.ini version unchanged (7.2.0), got %+v err=%v", ini, err)
		}
	})

	// Subtest 2: Verify-only (repair=false) leaves files untouched and does not download chunks.
	t.Run("VerifyOnlyDoesNotModifyFiles", func(t *testing.T) {
		gameDir := setupGameDir(t)
		cacheDir := t.TempDir()
		validChunkRequested.Store(0)

		var sawDone bool
		err := client.VerifyAndRepair(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, false, func(p model.TaskProgress) {
			if p.Done {
				sawDone = true
			}
		})
		if err != nil {
			t.Fatalf("VerifyAndRepair(repair=false) failed: %v", err)
		}
		if !sawDone {
			t.Fatalf("expected Done progress callback")
		}
		if _, err := os.Stat(filepath.Join(gameDir, genshin.DataDirName, "missing.bin")); !os.IsNotExist(err) {
			t.Fatalf("expected missing.bin to remain absent when repair=false")
		}
	})

	// Subtest 3: Full UpdateGame skips valid file, repairs corrupt + missing files, and updates config.ini preserving other keys.
	t.Run("UpdateGameRepairsAndUpdatesConfigINI", func(t *testing.T) {
		gameDir := setupGameDir(t)
		cacheDir := t.TempDir()
		validChunkRequested.Store(0)

		var stages []string
		err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, func(p model.TaskProgress) {
			stages = append(stages, p.Stage)
		})
		if err != nil {
			t.Fatalf("UpdateGame failed: %v", err)
		}
		if validChunkRequested.Load() != 0 {
			t.Fatalf("expected valid file chunk to be skipped, but chunk_valid was requested %d times", validChunkRequested.Load())
		}

		// Verify all 3 files match expected exact bytes & MD5.
		for rel, wantBytes := range map[string][]byte{
			"valid.bin":   validBytes,
			"corrupt.bin": corruptFull,
			"missing.bin": missingBytes,
		} {
			gotBytes, readErr := os.ReadFile(filepath.Join(gameDir, genshin.DataDirName, rel))
			if readErr != nil {
				t.Fatalf("ReadFile %s: %v", rel, readErr)
			}
			if !bytes.Equal(gotBytes, wantBytes) {
				t.Fatalf("%s content mismatch: got %q, want %q", rel, string(gotBytes), string(wantBytes))
			}
		}

		// Verify config.ini updated game_version to 7.3.0 while preserving channel, sub_channel, cps.
		ini, err := genshin.ReadConfigINI(gameDir)
		if err != nil {
			t.Fatalf("ReadConfigINI after update failed: %v", err)
		}
		if ini.GameVersion != "7.3.0" || ini.Channel != "1" || ini.SubChannel != "0" || ini.CPS != "mihoyo" {
			t.Fatalf("unexpected config.ini after update: %+v", ini)
		}
		if len(stages) == 0 || stages[len(stages)-1] != "done" {
			t.Fatalf("expected final stage 'done', got stages=%v", stages)
		}
	})

	// Subtest 4: Context cancellation exits cleanly without modifying files.
	t.Run("ContextCancellationExitsCleanly", func(t *testing.T) {
		gameDir := setupGameDir(t)
		cacheDir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := client.UpdateGame(ctx, gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, nil)
		if err == nil {
			t.Fatalf("expected cancellation error, got nil")
		}
		stillOld, _ := os.ReadFile(filepath.Join(gameDir, genshin.DataDirName, "corrupt.bin"))
		if string(stillOld) != "OLD-CORRUPT-BYTES" {
			t.Fatalf("expected file untouched on canceled update, got %q", string(stillOld))
		}
	})
}

// --- Pure-Go protobuf encoder test helpers for Sophon manifest round-trip tests ---

func encodeSophonManifestProto(m genshin.SophonManifest) []byte {
	var out []byte
	for _, asset := range m.Assets {
		ab := encodeSophonAssetProto(asset)
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, ab)
	}
	return out
}

func encodeSophonAssetProto(a genshin.SophonAsset) []byte {
	var out []byte
	if a.Name != "" {
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, []byte(a.Name))
	}
	for _, ch := range a.Chunks {
		cb := encodeSophonChunkProto(ch)
		out = appendProtoTag(out, 2, 2)
		out = appendProtoBytes(out, cb)
	}
	if a.Type != 0 {
		out = appendProtoTag(out, 3, 0)
		out = binary.AppendUvarint(out, uint64(a.Type))
	}
	if a.Size != 0 {
		out = appendProtoTag(out, 4, 0)
		out = binary.AppendUvarint(out, uint64(a.Size))
	}
	if a.MD5 != "" {
		out = appendProtoTag(out, 5, 2)
		out = appendProtoBytes(out, []byte(a.MD5))
	}
	return out
}

func encodeSophonChunkProto(c genshin.SophonChunk) []byte {
	var out []byte
	if c.ID != "" {
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, []byte(c.ID))
	}
	if c.DecompressedMD5 != "" {
		out = appendProtoTag(out, 2, 2)
		out = appendProtoBytes(out, []byte(c.DecompressedMD5))
	}
	if c.Offset != 0 {
		out = appendProtoTag(out, 3, 0)
		out = binary.AppendUvarint(out, uint64(c.Offset))
	}
	if c.CompressedSize != 0 {
		out = appendProtoTag(out, 4, 0)
		out = binary.AppendUvarint(out, uint64(c.CompressedSize))
	}
	if c.DecompressedSize != 0 {
		out = appendProtoTag(out, 5, 0)
		out = binary.AppendUvarint(out, uint64(c.DecompressedSize))
	}
	if c.CompressedMD5 != "" {
		out = appendProtoTag(out, 7, 2)
		out = appendProtoBytes(out, []byte(c.CompressedMD5))
	}
	return out
}

func appendProtoTag(dst []byte, fieldNum uint64, wireType uint8) []byte {
	return binary.AppendUvarint(dst, (fieldNum<<3)|uint64(wireType))
}

func appendProtoBytes(dst, data []byte) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(data)))
	return append(dst, data...)
}

func mustZstdCompress(t *testing.T, data []byte) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	defer enc.Close()
	return enc.EncodeAll(data, nil)
}

func md5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

func assertManifestEqual(t *testing.T, got, want *genshin.SophonManifest) {
	t.Helper()
	if len(got.Assets) != len(want.Assets) {
		t.Fatalf("Assets len = %d, want %d", len(got.Assets), len(want.Assets))
	}
	for i := range want.Assets {
		ga, wa := got.Assets[i], want.Assets[i]
		if ga.Name != wa.Name || ga.Type != wa.Type || ga.Size != wa.Size || ga.MD5 != wa.MD5 || len(ga.Chunks) != len(wa.Chunks) {
			t.Fatalf("asset[%d] mismatch:\n got=%+v\nwant=%+v", i, ga, wa)
		}
		for j := range wa.Chunks {
			if ga.Chunks[j] != wa.Chunks[j] {
				t.Fatalf("asset[%d].chunk[%d] mismatch:\n got=%+v\nwant=%+v", i, j, ga.Chunks[j], wa.Chunks[j])
			}
		}
	}
}

func TestDecodeSophonPatchManifest_ProtobufZstdRoundTrip(t *testing.T) {
	want := genshin.SophonPatchManifest{
		PatchMode: genshin.SophonPatchModeHdiffZstd,
		PatchAssets: []genshin.SophonPatchAsset{
			{
				AssetName:    "YuanShen_Data/StreamingAssets/blk_01.blk",
				AssetSize:    4096,
				AssetHashMD5: "11111111111111111111111111111111",
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:        "ldiff_bundle_a",
						PatchVersionTag:  "7.3.0",
						PatchBuildID:     "build_730",
						PatchFileSize:    2048,
						PatchFileMD5:     "22222222222222222222222222222222",
						PatchOffset:      128,
						PatchLength:      512,
						OriginalFileName: "YuanShen_Data/StreamingAssets/blk_01.blk",
						OriginalFileSize: 3800,
						OriginalFileMD5:  "33333333333333333333333333333333",
					},
					"7.1.0": {
						PatchName:        "ldiff_bundle_b",
						PatchVersionTag:  "7.3.0",
						PatchBuildID:     "build_730",
						PatchFileSize:    4096,
						PatchFileMD5:     "44444444444444444444444444444444",
						PatchOffset:      0,
						PatchLength:      900,
						OriginalFileName: "YuanShen_Data/StreamingAssets/blk_old.blk",
						OriginalFileSize: 3500,
						OriginalFileMD5:  "55555555555555555555555555555555",
					},
				},
			},
			{
				AssetName:    "YuanShen_Data/new_asset.bin",
				AssetSize:    64,
				AssetHashMD5: "66666666666666666666666666666666",
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:       "ldiff_bundle_a",
						PatchVersionTag: "7.3.0",
						PatchBuildID:    "build_730",
						PatchFileSize:   2048,
						PatchFileMD5:    "22222222222222222222222222222222",
						PatchOffset:     640,
						PatchLength:     64,
					},
				},
			},
		},
		DeleteAssets: []genshin.SophonDeleteAsset{
			{
				VersionTag: "7.2.0",
				Files: []string{
					"YuanShen_Data/obsolete_a.bin",
					"YuanShen_Data/obsolete_b.bin",
				},
			},
			{
				VersionTag: "7.1.0",
				Files: []string{
					"YuanShen_Data/legacy_710.bin",
				},
			},
		},
	}

	rawProto := encodeSophonPatchManifestProto(want)
	compressed := mustZstdCompress(t, rawProto)

	gotZstd, err := genshin.DecodeSophonPatchManifest(compressed)
	if err != nil {
		t.Fatalf("DecodeSophonPatchManifest(zstd) failed: %v", err)
	}
	assertPatchManifestEqual(t, gotZstd, &want)

	gotRaw, err := genshin.DecodeSophonPatchManifest(rawProto)
	if err != nil {
		t.Fatalf("DecodeSophonPatchManifest(raw) failed: %v", err)
	}
	assertPatchManifestEqual(t, gotRaw, &want)
}

func TestSophonDeltaPatchUpdate_EndToEndAndSafety(t *testing.T) {
	// Synthetic files for 7.2.0 -> 7.3.0 delta update:
	// 1. unchanged.bin -> already matches 7.3.0 MD5, skipped
	// 2. patched_a.bin -> patched via PatchRunner from slice [0 : len(diffA)]
	// 3. patched_b.bin -> patched via PatchRunner from slice [offsetB : offsetB+len(diffB)] (non-zero offset!)
	// 4. new_direct.bin -> OriginalFileName == "" & PatchMode == 0 -> copied directly from slice [offsetNew : offsetNew+len(newDirect)]
	// 5. deprecated_720.bin -> in DeleteAssets["7.2.0"] -> deleted ONLY after patches succeed
	// 6. keep_710.bin -> in DeleteAssets["7.1.0"] -> must NOT be deleted when upgrading from 7.2.0
	unchangedBytes := []byte("unchanged-asset-content-v730")
	oldABytes := []byte("OLD-A-7.2.0-PAYLOAD")
	newABytes := []byte("NEW-A-7.3.0-PATCHED-PAYLOAD")
	diffASlice := []byte("DIFF-SLICE-FOR-A-EXACT-BYTES")

	oldBBytes := []byte("OLD-B-7.2.0-PAYLOAD")
	newBBytes := []byte("NEW-B-7.3.0-PATCHED-PAYLOAD-LONGER")
	diffBSlice := []byte("DIFF-SLICE-FOR-B-AT-OFFSET")

	newDirectBytes := []byte("BRAND-NEW-7.3.0-DIRECT-COPY-FILE")

	// Pack all 3 slices into a single shared patch bundle file with padding between them!
	var bundleBuf bytes.Buffer
	offsetA := int64(bundleBuf.Len())
	bundleBuf.Write(diffASlice)
	bundleBuf.Write([]byte("PAD-1"))
	offsetB := int64(bundleBuf.Len())
	bundleBuf.Write(diffBSlice)
	bundleBuf.Write([]byte("PAD-22"))
	offsetNew := int64(bundleBuf.Len())
	bundleBuf.Write(newDirectBytes)
	bundleBytes := bundleBuf.Bytes()
	bundleMD5 := md5Hex(bundleBytes)

	patchManifest := genshin.SophonPatchManifest{
		PatchMode: 0,
		PatchAssets: []genshin.SophonPatchAsset{
			{
				AssetName:    "YuanShen_Data/unchanged.bin",
				AssetSize:    int64(len(unchangedBytes)),
				AssetHashMD5: md5Hex(unchangedBytes),
			},
			{
				AssetName:    "YuanShen_Data/patched_a.bin",
				AssetSize:    int64(len(newABytes)),
				AssetHashMD5: md5Hex(newABytes),
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:        "bundle_720_to_730",
						PatchVersionTag:  "7.3.0",
						PatchBuildID:     "build_730",
						PatchFileSize:    int64(len(bundleBytes)),
						PatchFileMD5:     bundleMD5,
						PatchOffset:      offsetA,
						PatchLength:      int64(len(diffASlice)),
						OriginalFileName: "YuanShen_Data/patched_a.bin",
						OriginalFileSize: int64(len(oldABytes)),
						OriginalFileMD5:  md5Hex(oldABytes),
					},
				},
			},
			{
				AssetName:    "YuanShen_Data/patched_b.bin",
				AssetSize:    int64(len(newBBytes)),
				AssetHashMD5: md5Hex(newBBytes),
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:        "bundle_720_to_730",
						PatchVersionTag:  "7.3.0",
						PatchBuildID:     "build_730",
						PatchFileSize:    int64(len(bundleBytes)),
						PatchFileMD5:     bundleMD5,
						PatchOffset:      offsetB,
						PatchLength:      int64(len(diffBSlice)),
						OriginalFileName: "YuanShen_Data/patched_b.bin",
						OriginalFileSize: int64(len(oldBBytes)),
						OriginalFileMD5:  md5Hex(oldBBytes),
					},
				},
			},
			{
				AssetName:    "YuanShen_Data/new_direct.bin",
				AssetSize:    int64(len(newDirectBytes)),
				AssetHashMD5: md5Hex(newDirectBytes),
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:       "bundle_720_to_730",
						PatchVersionTag: "7.3.0",
						PatchBuildID:    "build_730",
						PatchFileSize:   int64(len(bundleBytes)),
						PatchFileMD5:    bundleMD5,
						PatchOffset:     offsetNew,
						PatchLength:     int64(len(newDirectBytes)),
					},
				},
			},
		},
		DeleteAssets: []genshin.SophonDeleteAsset{
			{
				VersionTag: "7.2.0",
				Files:      []string{"YuanShen_Data/deprecated_720.bin"},
			},
			{
				VersionTag: "7.1.0",
				Files:      []string{"YuanShen_Data/keep_710.bin"},
			},
		},
	}
	patchManifestRaw := encodeSophonPatchManifestProto(patchManifest)
	patchManifestZstd := mustZstdCompress(t, patchManifestRaw)

	var (
		getBuildCalls      atomic.Int32
		getPatchBuildCalls atomic.Int32
		bundleDownloads    atomic.Int32
		lastPatchMethod    atomic.Value
		lastPatchQuery     atomic.Value
	)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/getGameBranches":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"message": "OK",
				"data": map[string]any{
					"game_branches": []map[string]any{
						{
							"game": map[string]any{"id": genshin.CNGameID, "biz": genshin.CNGameBiz},
							"main": map[string]any{
								"package_id": "pkg_cn_730",
								"branch":     "main",
								"password":   "secret_pwd",
								"tag":        "7.3.0",
								"diff_tags":  []string{"7.2.0", "7.1.0"},
							},
						},
					},
				},
			})
		case r.URL.Path == "/getPatchBuild":
			getPatchBuildCalls.Add(1)
			lastPatchMethod.Store(r.Method)
			lastPatchQuery.Store(r.URL.RawQuery)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"message": "OK",
				"data": map[string]any{
					"build_id": "build_730",
					"patch_id": "patch_730",
					"tag":      "7.3.0",
					"manifests": []map[string]any{
						{
							"category_id":    "1",
							"category_name":  "game",
							"matching_field": "game",
							"manifest": map[string]any{
								"id":                "patch_manifest_730",
								"checksum":          md5Hex(patchManifestRaw),
								"compressed_size":   len(patchManifestZstd),
								"uncompressed_size": len(patchManifestRaw),
							},
							"manifest_download": map[string]any{
								"compression": 1,
								"url_prefix":  srvURL + "/patch-manifests",
							},
							"diff_download": map[string]any{
								"compression": 0,
								"url_prefix":  srvURL + "/diffs",
							},
						},
					},
				},
			})
		case r.URL.Path == "/getBuild":
			getBuildCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case r.URL.Path == "/patch-manifests/patch_manifest_730":
			_, _ = w.Write(patchManifestZstd)
		case r.URL.Path == "/diffs/bundle_720_to_730":
			bundleDownloads.Add(1)
			_, _ = w.Write(bundleBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	setupDir := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, genshin.ExeName), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, genshin.ConfigFileName), []byte("[General]\nchannel=1\ncps=mihoyo\ngame_version=7.2.0\nsub_channel=0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dataDir := filepath.Join(dir, genshin.DataDirName)
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string][]byte{
			"unchanged.bin":      unchangedBytes,
			"patched_a.bin":      oldABytes,
			"patched_b.bin":      oldBBytes,
			"deprecated_720.bin": []byte("delete-me"),
			"keep_710.bin":       []byte("keep-me"),
		} {
			if err := os.WriteFile(filepath.Join(dataDir, name), content, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	t.Run("DeltaPathSlicesDeletesAndUpdatesConfigINI", func(t *testing.T) {
		gameDir := setupDir(t)
		cacheDir := t.TempDir()
		getBuildCalls.Store(0)
		getPatchBuildCalls.Store(0)
		bundleDownloads.Store(0)

		var (
			mu         sync.Mutex
			seenSlices = make(map[string][]byte)
		)
		client := &genshin.UpdaterClient{
			HypAPIBaseURL:    srv.URL,
			SophonAPIBaseURL: srv.URL,
			HTTPClient:       srv.Client(),
			PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error {
				diffData, err := os.ReadFile(diffFile)
				if err != nil {
					return err
				}
				oldData, err := os.ReadFile(oldPath)
				if err != nil {
					return err
				}
				base := filepath.Base(oldPath)
				mu.Lock()
				seenSlices[base] = append([]byte(nil), diffData...)
				mu.Unlock()

				switch {
				case bytes.Equal(oldData, oldABytes) && bytes.Equal(diffData, diffASlice):
					return os.WriteFile(outPath, newABytes, 0o644)
				case bytes.Equal(oldData, oldBBytes) && bytes.Equal(diffData, diffBSlice):
					return os.WriteFile(outPath, newBBytes, 0o644)
				default:
					t.Errorf("unexpected PatchRunner inputs: oldPath=%s diff=%q", oldPath, string(diffData))
					return os.ErrInvalid
				}
			},
		}

		var stages []string
		err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, func(p model.TaskProgress) {
			stages = append(stages, p.Stage)
		})
		if err != nil {
			t.Fatalf("UpdateGame delta failed: %v", err)
		}

		if getPatchBuildCalls.Load() != 1 {
			t.Fatalf("getPatchBuild calls = %d, want 1", getPatchBuildCalls.Load())
		}
		if gotMethod, _ := lastPatchMethod.Load().(string); gotMethod != http.MethodPost {
			t.Fatalf("getPatchBuild HTTP method = %q, want POST", gotMethod)
		}
		if gotQuery, _ := lastPatchQuery.Load().(string); !strings.Contains(gotQuery, "branch=main") || !strings.Contains(gotQuery, "package_id=pkg_cn_730") || !strings.Contains(gotQuery, "password=secret_pwd") {
			t.Fatalf("unexpected getPatchBuild query: %q", gotQuery)
		}
		if getBuildCalls.Load() != 0 {
			t.Fatalf("expected getBuild NEVER called on clean delta update, got %d calls", getBuildCalls.Load())
		}
		if bundleDownloads.Load() != 1 {
			t.Fatalf("expected deduplicated patch bundle download once, got %d", bundleDownloads.Load())
		}

		// Verify exact diff slices received by PatchRunner.
		if !bytes.Equal(seenSlices["patched_a.bin"], diffASlice) {
			t.Fatalf("patched_a diff slice mismatch: got %q, want %q", seenSlices["patched_a.bin"], diffASlice)
		}
		if !bytes.Equal(seenSlices["patched_b.bin"], diffBSlice) {
			t.Fatalf("patched_b diff slice mismatch: got %q, want %q", seenSlices["patched_b.bin"], diffBSlice)
		}

		// Verify updated & new files on disk.
		for name, want := range map[string][]byte{
			"unchanged.bin":  unchangedBytes,
			"patched_a.bin":  newABytes,
			"patched_b.bin":  newBBytes,
			"new_direct.bin": newDirectBytes,
			"keep_710.bin":   []byte("keep-me"),
		} {
			got, readErr := os.ReadFile(filepath.Join(gameDir, genshin.DataDirName, name))
			if readErr != nil {
				t.Fatalf("ReadFile %s: %v", name, readErr)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s mismatch: got %q, want %q", name, got, want)
			}
		}

		// Verify deprecated file for 7.2.0 was deleted.
		if _, statErr := os.Stat(filepath.Join(gameDir, genshin.DataDirName, "deprecated_720.bin")); !os.IsNotExist(statErr) {
			t.Fatalf("expected deprecated_720.bin deleted, statErr=%v", statErr)
		}

		// Verify config.ini updated to 7.3.0 preserving other keys.
		ini, err := genshin.ReadConfigINI(gameDir)
		if err != nil {
			t.Fatalf("ReadConfigINI failed: %v", err)
		}
		if ini.GameVersion != "7.3.0" || ini.Channel != "1" || ini.SubChannel != "0" || ini.CPS != "mihoyo" {
			t.Fatalf("unexpected config.ini: %+v", ini)
		}
		if len(stages) == 0 || stages[len(stages)-1] != "done" {
			t.Fatalf("expected final stage 'done', got %v", stages)
		}
	})

	t.Run("SafetyMD5MismatchLeavesOriginalUntouched", func(t *testing.T) {
		gameDir := setupDir(t)
		cacheDir := t.TempDir()

		client := &genshin.UpdaterClient{
			HypAPIBaseURL:    srv.URL,
			SophonAPIBaseURL: srv.URL,
			HTTPClient:       srv.Client(),
			PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error {
				// Write corrupt bytes whose MD5 mismatches AssetHashMD5!
				return os.WriteFile(outPath, []byte("CORRUPTED-PATCH-OUTPUT-BAD-MD5"), 0o644)
			},
		}

		err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, nil)
		if err == nil {
			t.Fatalf("expected UpdateGame to fail on patched output MD5 mismatch, got nil")
		}
		if !strings.Contains(err.Error(), "打开官方启动器") {
			t.Fatalf("expected fallback hint in error, got: %v", err)
		}

		// Original files must be 100% untouched.
		gotA, readErr := os.ReadFile(filepath.Join(gameDir, genshin.DataDirName, "patched_a.bin"))
		if readErr != nil || !bytes.Equal(gotA, oldABytes) {
			t.Fatalf("patched_a.bin was modified on failed patch: got=%q err=%v", gotA, readErr)
		}
		gotB, readErr := os.ReadFile(filepath.Join(gameDir, genshin.DataDirName, "patched_b.bin"))
		if readErr != nil || !bytes.Equal(gotB, oldBBytes) {
			t.Fatalf("patched_b.bin was modified on failed patch: got=%q err=%v", gotB, readErr)
		}
		// Deprecated file must NOT have been deleted because patch failed.
		if _, statErr := os.Stat(filepath.Join(gameDir, genshin.DataDirName, "deprecated_720.bin")); statErr != nil {
			t.Fatalf("deprecated_720.bin should NOT be deleted on failed patch: %v", statErr)
		}
		// config.ini must remain 7.2.0.
		ini, err := genshin.ReadConfigINI(gameDir)
		if err != nil || ini.GameVersion != "7.2.0" {
			t.Fatalf("config.ini should stay 7.2.0, got %+v err=%v", ini, err)
		}
		// Verify no leftover staging temp files.
		entries, _ := os.ReadDir(filepath.Join(gameDir, genshin.DataDirName))
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".aether-patch-stage-") {
				t.Fatalf("leftover staging file found: %s", e.Name())
			}
		}
	})
}

func TestSophonDeltaPatchUpdate_FallbackCases(t *testing.T) {
	goodOld := []byte("GOOD-BASE-7.2.0")
	goodNew := []byte("GOOD-TARGET-7.3.0")
	goodDiff := []byte("GOOD-DIFF-SLICE")

	corruptNew := []byte("REPAIRED-VIA-CHUNK-FALLBACK-7.3.0")
	corruptChunkZstd := mustZstdCompress(t, corruptNew)
	goodChunkZstd := mustZstdCompress(t, goodNew)

	patchManifest := genshin.SophonPatchManifest{
		PatchAssets: []genshin.SophonPatchAsset{
			{
				AssetName:    "YuanShen_Data/good.bin",
				AssetSize:    int64(len(goodNew)),
				AssetHashMD5: md5Hex(goodNew),
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:        "bundle_fb",
						PatchVersionTag:  "7.3.0",
						PatchFileSize:    int64(len(goodDiff)),
						PatchFileMD5:     md5Hex(goodDiff),
						PatchOffset:      0,
						PatchLength:      int64(len(goodDiff)),
						OriginalFileName: "YuanShen_Data/good.bin",
						OriginalFileSize: int64(len(goodOld)),
						OriginalFileMD5:  md5Hex(goodOld),
					},
				},
			},
			{
				AssetName:    "YuanShen_Data/corrupt_base.bin",
				AssetSize:    int64(len(corruptNew)),
				AssetHashMD5: md5Hex(corruptNew),
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:        "bundle_fb",
						PatchVersionTag:  "7.3.0",
						PatchFileSize:    int64(len(goodDiff)),
						PatchFileMD5:     md5Hex(goodDiff),
						PatchOffset:      0,
						PatchLength:      int64(len(goodDiff)),
						OriginalFileName: "YuanShen_Data/corrupt_base.bin",
						OriginalFileSize: 12,
						OriginalFileMD5:  md5Hex([]byte("EXPECTED-OLD")),
					},
				},
			},
		},
		DeleteAssets: []genshin.SophonDeleteAsset{
			{VersionTag: "7.2.0", Files: []string{"YuanShen_Data/old_del.bin"}},
		},
	}
	patchManifestBytes := mustZstdCompress(t, encodeSophonPatchManifestProto(patchManifest))

	chunkManifest := genshin.SophonManifest{
		Assets: []genshin.SophonAsset{
			{
				Name: "YuanShen_Data/good.bin",
				Size: int64(len(goodNew)),
				MD5:  md5Hex(goodNew),
				Chunks: []genshin.SophonChunk{
					{
						ID:               "chunk_good",
						DecompressedMD5:  md5Hex(goodNew),
						Offset:           0,
						CompressedSize:   int64(len(goodChunkZstd)),
						DecompressedSize: int64(len(goodNew)),
					},
				},
			},
			{
				Name: "YuanShen_Data/corrupt_base.bin",
				Size: int64(len(corruptNew)),
				MD5:  md5Hex(corruptNew),
				Chunks: []genshin.SophonChunk{
					{
						ID:               "chunk_corrupt",
						DecompressedMD5:  md5Hex(corruptNew),
						Offset:           0,
						CompressedSize:   int64(len(corruptChunkZstd)),
						DecompressedSize: int64(len(corruptNew)),
					},
				},
			},
		},
	}
	chunkManifestBytes := mustZstdCompress(t, encodeSophonManifestProto(chunkManifest))

	var (
		getPatchBuildCalls atomic.Int32
		getBuildCalls      atomic.Int32
		goodChunkCalls     atomic.Int32
		corruptChunkCalls  atomic.Int32
	)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/getGameBranches":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"message": "OK",
				"data": map[string]any{
					"game_branches": []map[string]any{
						{
							"game": map[string]any{"id": genshin.CNGameID, "biz": genshin.CNGameBiz},
							"main": map[string]any{
								"package_id": "pkg_cn_730",
								"branch":     "main",
								"password":   "secret",
								"tag":        "7.3.0",
								"diff_tags":  []string{"7.2.0"},
							},
						},
					},
				},
			})
		case r.URL.Path == "/getPatchBuild":
			getPatchBuildCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"message": "OK",
				"data": map[string]any{
					"build_id": "build_730",
					"tag":      "7.3.0",
					"manifests": []map[string]any{
						{
							"category_id":    "1",
							"category_name":  "game",
							"matching_field": "game",
							"manifest":       map[string]any{"id": "pm_fb"},
							"manifest_download": map[string]any{
								"url_prefix": srvURL + "/patch-manifests",
							},
							"diff_download": map[string]any{
								"url_prefix": srvURL + "/diffs",
							},
						},
					},
				},
			})
		case r.URL.Path == "/getBuild":
			getBuildCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"message": "OK",
				"data": map[string]any{
					"build_id": "build_730",
					"tag":      "7.3.0",
					"manifests": []map[string]any{
						{
							"category_id":    "1",
							"category_name":  "game",
							"matching_field": "game",
							"manifest":       map[string]any{"id": "cm_fb"},
							"manifest_download": map[string]any{
								"url_prefix": srvURL + "/manifests",
							},
							"chunk_download": map[string]any{
								"url_prefix": srvURL + "/chunks",
							},
						},
					},
				},
			})
		case r.URL.Path == "/patch-manifests/pm_fb":
			_, _ = w.Write(patchManifestBytes)
		case r.URL.Path == "/diffs/bundle_fb":
			_, _ = w.Write(goodDiff)
		case r.URL.Path == "/manifests/cm_fb":
			_, _ = w.Write(chunkManifestBytes)
		case r.URL.Path == "/chunks/chunk_good":
			goodChunkCalls.Add(1)
			_, _ = w.Write(goodChunkZstd)
		case r.URL.Path == "/chunks/chunk_corrupt":
			corruptChunkCalls.Add(1)
			_, _ = w.Write(corruptChunkZstd)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	// Case 1: localVersion NOT in DiffTags ("7.0.0") -> skips getPatchBuild completely and uses chunk update.
	t.Run("NotInDiffTagsUsesChunkUpdate", func(t *testing.T) {
		gameDir := t.TempDir()
		cacheDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(gameDir, genshin.ExeName), []byte("stub"), 0o644)
		_ = os.WriteFile(filepath.Join(gameDir, genshin.ConfigFileName), []byte("[General]\ngame_version=7.0.0\n"), 0o644)

		getPatchBuildCalls.Store(0)
		getBuildCalls.Store(0)
		goodChunkCalls.Store(0)
		corruptChunkCalls.Store(0)

		client := &genshin.UpdaterClient{
			HypAPIBaseURL:    srv.URL,
			SophonAPIBaseURL: srv.URL,
			HTTPClient:       srv.Client(),
			PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error {
				t.Fatalf("PatchRunner must not be called when localVersion is not in DiffTags")
				return nil
			},
		}

		if err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, nil); err != nil {
			t.Fatalf("UpdateGame fallback failed: %v", err)
		}
		if getPatchBuildCalls.Load() != 0 {
			t.Fatalf("expected getPatchBuild not called, got %d", getPatchBuildCalls.Load())
		}
		if getBuildCalls.Load() != 1 {
			t.Fatalf("expected getBuild called once, got %d", getBuildCalls.Load())
		}
		ini, _ := genshin.ReadConfigINI(gameDir)
		if ini.GameVersion != "7.3.0" {
			t.Fatalf("config.ini version = %q, want 7.3.0", ini.GameVersion)
		}
	})

	// Case 2: localVersion IS in DiffTags ("7.2.0"), one file patches cleanly, one corrupt base file falls back to chunk download.
	t.Run("CorruptBaseFileFallsBackOnlyForMismatchedFile", func(t *testing.T) {
		gameDir := t.TempDir()
		cacheDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(gameDir, genshin.ExeName), []byte("stub"), 0o644)
		_ = os.WriteFile(filepath.Join(gameDir, genshin.ConfigFileName), []byte("[General]\ngame_version=7.2.0\n"), 0o644)
		dataDir := filepath.Join(gameDir, genshin.DataDirName)
		_ = os.MkdirAll(dataDir, 0o755)
		_ = os.WriteFile(filepath.Join(dataDir, "good.bin"), goodOld, 0o644)
		_ = os.WriteFile(filepath.Join(dataDir, "corrupt_base.bin"), []byte("BROKEN-LOCAL"), 0o644)
		_ = os.WriteFile(filepath.Join(dataDir, "old_del.bin"), []byte("del"), 0o644)

		getPatchBuildCalls.Store(0)
		getBuildCalls.Store(0)
		goodChunkCalls.Store(0)
		corruptChunkCalls.Store(0)

		client := &genshin.UpdaterClient{
			HypAPIBaseURL:    srv.URL,
			SophonAPIBaseURL: srv.URL,
			HTTPClient:       srv.Client(),
			PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error {
				return os.WriteFile(outPath, goodNew, 0o644)
			},
		}

		if err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, nil); err != nil {
			t.Fatalf("UpdateGame partial fallback failed: %v", err)
		}
		if getPatchBuildCalls.Load() != 1 || getBuildCalls.Load() != 1 {
			t.Fatalf("expected 1 getPatchBuild and 1 fallback getBuild, got patch=%d build=%d", getPatchBuildCalls.Load(), getBuildCalls.Load())
		}
		if goodChunkCalls.Load() != 0 {
			t.Fatalf("already-patched good.bin must NOT be re-downloaded via chunk fallback (calls=%d)", goodChunkCalls.Load())
		}
		if corruptChunkCalls.Load() != 1 {
			t.Fatalf("corrupt_base.bin should be repaired via chunk fallback once, got %d", corruptChunkCalls.Load())
		}
		gotGood, _ := os.ReadFile(filepath.Join(dataDir, "good.bin"))
		gotCorrupt, _ := os.ReadFile(filepath.Join(dataDir, "corrupt_base.bin"))
		if !bytes.Equal(gotGood, goodNew) || !bytes.Equal(gotCorrupt, corruptNew) {
			t.Fatalf("unexpected final contents: good=%q corrupt=%q", gotGood, gotCorrupt)
		}
		if _, statErr := os.Stat(filepath.Join(dataDir, "old_del.bin")); !os.IsNotExist(statErr) {
			t.Fatalf("expected old_del.bin deleted after fallback succeeded")
		}
	})
}

func TestSophonDeltaPatchUpdate_RealHPatchz(t *testing.T) {
	oldData := []byte("genshin-7.2.0-asset-")
	newData := []byte("genshin-7.2.0-asset-upgraded-to-7.3.0!")
	hdiffSlice := buildMinimalHDIFF13ForTest(oldData, newData)

	// Place the real HDIFF13 diff at a non-zero offset inside a bundle.
	prefixPad := []byte("HEADER-PADDING-0123456789")
	bundle := append(append([]byte(nil), prefixPad...), hdiffSlice...)

	patchManifest := genshin.SophonPatchManifest{
		PatchMode: genshin.SophonPatchModeHdiffZstd,
		PatchAssets: []genshin.SophonPatchAsset{
			{
				AssetName:    "YuanShen_Data/real_hpatch.bin",
				AssetSize:    int64(len(newData)),
				AssetHashMD5: md5Hex(newData),
				Patches: map[string]genshin.SophonPatchInfo{
					"7.2.0": {
						PatchName:        "real_bundle",
						PatchVersionTag:  "7.3.0",
						PatchFileSize:    int64(len(bundle)),
						PatchFileMD5:     md5Hex(bundle),
						PatchOffset:      int64(len(prefixPad)),
						PatchLength:      int64(len(hdiffSlice)),
						OriginalFileName: "YuanShen_Data/real_hpatch.bin",
						OriginalFileSize: int64(len(oldData)),
						OriginalFileMD5:  md5Hex(oldData),
					},
				},
			},
		},
	}
	patchManifestZstd := mustZstdCompress(t, encodeSophonPatchManifestProto(patchManifest))

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getGameBranches":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"data": map[string]any{
					"game_branches": []map[string]any{
						{
							"game": map[string]any{"id": genshin.CNGameID, "biz": genshin.CNGameBiz},
							"main": map[string]any{
								"package_id": "pkg_real",
								"branch":     "main",
								"password":   "pwd",
								"tag":        "7.3.0",
								"diff_tags":  []string{"7.2.0"},
							},
						},
					},
				},
			})
		case "/getPatchBuild":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"data": map[string]any{
					"build_id": "b_real",
					"tag":      "7.3.0",
					"manifests": []map[string]any{
						{
							"category_id":       "1",
							"matching_field":    "game",
							"manifest":          map[string]any{"id": "pm_real"},
							"manifest_download": map[string]any{"url_prefix": srvURL + "/pm"},
							"diff_download":     map[string]any{"url_prefix": srvURL + "/diffs"},
						},
					},
				},
			})
		case "/pm/pm_real":
			_, _ = w.Write(patchManifestZstd)
		case "/diffs/real_bundle":
			_, _ = w.Write(bundle)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := t.TempDir()
	cacheDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(gameDir, genshin.ExeName), []byte("stub"), 0o644)
	_ = os.WriteFile(filepath.Join(gameDir, genshin.ConfigFileName), []byte("[General]\ngame_version=7.2.0\n"), 0o644)
	dataDir := filepath.Join(gameDir, genshin.DataDirName)
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.WriteFile(filepath.Join(dataDir, "real_hpatch.bin"), oldData, 0o644)

	// PatchRunner intentionally nil -> uses real bundled hpatchz.exe via hpatch.FindHPatchz + hpatch.ApplyPatch!
	client := &genshin.UpdaterClient{
		HypAPIBaseURL:    srv.URL,
		SophonAPIBaseURL: srv.URL,
		HTTPClient:       srv.Client(),
	}
	if err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{HTTPClient: srv.Client()}, nil); err != nil {
		t.Fatalf("UpdateGame with real hpatchz.exe failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dataDir, "real_hpatch.bin"))
	if err != nil {
		t.Fatalf("ReadFile real_hpatch.bin: %v", err)
	}
	if !bytes.Equal(got, newData) {
		t.Fatalf("real hpatchz output mismatch: got %q, want %q", got, newData)
	}
	ini, _ := genshin.ReadConfigINI(gameDir)
	if ini.GameVersion != "7.3.0" {
		t.Fatalf("config.ini version = %q, want 7.3.0", ini.GameVersion)
	}
}

func TestSophonDeltaPatchUpdate_PathTraversalRejected(t *testing.T) {
	cases := []struct {
		name     string
		manifest genshin.SophonPatchManifest
	}{
		{
			name: "AssetNameTraversal",
			manifest: genshin.SophonPatchManifest{
				PatchAssets: []genshin.SophonPatchAsset{
					{AssetName: "../escape.bin", AssetSize: 4, AssetHashMD5: md5Hex([]byte("evil"))},
				},
			},
		},
		{
			name: "OriginalFileNameTraversal",
			manifest: genshin.SophonPatchManifest{
				PatchAssets: []genshin.SophonPatchAsset{
					{
						AssetName:    "YuanShen_Data/ok.bin",
						AssetSize:    4,
						AssetHashMD5: md5Hex([]byte("good")),
						Patches: map[string]genshin.SophonPatchInfo{
							"7.2.0": {
								PatchName:        "b1",
								OriginalFileName: "../../secret.txt",
							},
						},
					},
				},
			},
		},
		{
			name: "DeleteAssetTraversal",
			manifest: genshin.SophonPatchManifest{
				DeleteAssets: []genshin.SophonDeleteAsset{
					{VersionTag: "7.2.0", Files: []string{"../outside.txt"}},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifestBytes := mustZstdCompress(t, encodeSophonPatchManifestProto(tc.manifest))
			var srvURL string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/getGameBranches":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"retcode": 0,
						"data": map[string]any{
							"game_branches": []map[string]any{
								{
									"game": map[string]any{"id": genshin.CNGameID, "biz": genshin.CNGameBiz},
									"main": map[string]any{
										"package_id": "pkg_sec",
										"branch":     "main",
										"password":   "pwd",
										"tag":        "7.3.0",
										"diff_tags":  []string{"7.2.0"},
									},
								},
							},
						},
					})
				case "/getPatchBuild":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"retcode": 0,
						"data": map[string]any{
							"build_id": "b_sec",
							"tag":      "7.3.0",
							"manifests": []map[string]any{
								{
									"category_id":       "1",
									"matching_field":    "game",
									"manifest":          map[string]any{"id": "pm_sec"},
									"manifest_download": map[string]any{"url_prefix": srvURL + "/pm"},
									"diff_download":     map[string]any{"url_prefix": srvURL + "/diffs"},
								},
							},
						},
					})
				case "/pm/pm_sec":
					_, _ = w.Write(manifestBytes)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			srvURL = srv.URL

			gameDir := t.TempDir()
			_ = os.WriteFile(filepath.Join(gameDir, genshin.ExeName), []byte("stub"), 0o644)
			_ = os.WriteFile(filepath.Join(gameDir, genshin.ConfigFileName), []byte("[General]\ngame_version=7.2.0\n"), 0o644)

			client := &genshin.UpdaterClient{
				HypAPIBaseURL:    srv.URL,
				SophonAPIBaseURL: srv.URL,
				HTTPClient:       srv.Client(),
				PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error {
					t.Fatalf("PatchRunner must not run for traversal path")
					return nil
				},
			}
			err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{HTTPClient: srv.Client()}, nil)
			if err == nil {
				t.Fatalf("expected path traversal rejection error, got nil")
			}
		})
	}
}

// --- Pure-Go protobuf encoder helpers for SophonPatchManifest round-trip tests ---

func encodeSophonPatchManifestProto(m genshin.SophonPatchManifest) []byte {
	var out []byte
	for _, asset := range m.PatchAssets {
		ab := encodeSophonPatchAssetProto(asset)
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, ab)
	}
	for _, del := range m.DeleteAssets {
		db := encodeSophonDeleteAssetProto(del)
		out = appendProtoTag(out, 2, 2)
		out = appendProtoBytes(out, db)
	}
	if m.PatchMode != 0 {
		out = appendProtoTag(out, 3, 0)
		out = binary.AppendUvarint(out, uint64(m.PatchMode))
	}
	return out
}

func encodeSophonPatchAssetProto(a genshin.SophonPatchAsset) []byte {
	var out []byte
	if a.AssetName != "" {
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, []byte(a.AssetName))
	}
	if a.AssetSize != 0 {
		out = appendProtoTag(out, 2, 0)
		out = binary.AppendUvarint(out, uint64(a.AssetSize))
	}
	if a.AssetHashMD5 != "" {
		out = appendProtoTag(out, 3, 2)
		out = appendProtoBytes(out, []byte(a.AssetHashMD5))
	}
	tags := make([]string, 0, len(a.Patches))
	for tag := range a.Patches {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for _, tag := range tags {
		entry := encodeSophonDiffInfoProto(tag, a.Patches[tag])
		out = appendProtoTag(out, 4, 2)
		out = appendProtoBytes(out, entry)
	}
	return out
}

func encodeSophonDiffInfoProto(tag string, info genshin.SophonPatchInfo) []byte {
	var out []byte
	if tag != "" {
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, []byte(tag))
	}
	fb := encodeSophonPatchInfoProto(info)
	out = appendProtoTag(out, 2, 2)
	out = appendProtoBytes(out, fb)
	return out
}

func encodeSophonPatchInfoProto(p genshin.SophonPatchInfo) []byte {
	var out []byte
	if p.PatchName != "" {
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, []byte(p.PatchName))
	}
	if p.PatchVersionTag != "" {
		out = appendProtoTag(out, 2, 2)
		out = appendProtoBytes(out, []byte(p.PatchVersionTag))
	}
	if p.PatchBuildID != "" {
		out = appendProtoTag(out, 3, 2)
		out = appendProtoBytes(out, []byte(p.PatchBuildID))
	}
	if p.PatchFileSize != 0 {
		out = appendProtoTag(out, 4, 0)
		out = binary.AppendUvarint(out, uint64(p.PatchFileSize))
	}
	if p.PatchFileMD5 != "" {
		out = appendProtoTag(out, 5, 2)
		out = appendProtoBytes(out, []byte(p.PatchFileMD5))
	}
	if p.PatchOffset != 0 {
		out = appendProtoTag(out, 6, 0)
		out = binary.AppendUvarint(out, uint64(p.PatchOffset))
	}
	if p.PatchLength != 0 {
		out = appendProtoTag(out, 7, 0)
		out = binary.AppendUvarint(out, uint64(p.PatchLength))
	}
	if p.OriginalFileName != "" {
		out = appendProtoTag(out, 8, 2)
		out = appendProtoBytes(out, []byte(p.OriginalFileName))
	}
	if p.OriginalFileSize != 0 {
		out = appendProtoTag(out, 9, 0)
		out = binary.AppendUvarint(out, uint64(p.OriginalFileSize))
	}
	if p.OriginalFileMD5 != "" {
		out = appendProtoTag(out, 10, 2)
		out = appendProtoBytes(out, []byte(p.OriginalFileMD5))
	}
	return out
}

func encodeSophonDeleteAssetProto(d genshin.SophonDeleteAsset) []byte {
	var out []byte
	if d.VersionTag != "" {
		out = appendProtoTag(out, 1, 2)
		out = appendProtoBytes(out, []byte(d.VersionTag))
	}
	var coll []byte
	for _, f := range d.Files {
		var df []byte
		df = appendProtoTag(df, 1, 2)
		df = appendProtoBytes(df, []byte(f))
		coll = appendProtoTag(coll, 1, 2)
		coll = appendProtoBytes(coll, df)
	}
	out = appendProtoTag(out, 2, 2)
	out = appendProtoBytes(out, coll)
	return out
}

func assertPatchManifestEqual(t *testing.T, got, want *genshin.SophonPatchManifest) {
	t.Helper()
	if got.PatchMode != want.PatchMode {
		t.Fatalf("PatchMode = %d, want %d", got.PatchMode, want.PatchMode)
	}
	if len(got.PatchAssets) != len(want.PatchAssets) {
		t.Fatalf("PatchAssets len = %d, want %d", len(got.PatchAssets), len(want.PatchAssets))
	}
	for i := range want.PatchAssets {
		ga, wa := got.PatchAssets[i], want.PatchAssets[i]
		if ga.AssetName != wa.AssetName || ga.AssetSize != wa.AssetSize || ga.AssetHashMD5 != wa.AssetHashMD5 || len(ga.Patches) != len(wa.Patches) {
			t.Fatalf("patchAsset[%d] mismatch:\n got=%+v\nwant=%+v", i, ga, wa)
		}
		for tag, wp := range wa.Patches {
			gp, ok := ga.Patches[tag]
			if !ok || gp != wp {
				t.Fatalf("patchAsset[%d].Patches[%q] mismatch:\n got=%+v (ok=%v)\nwant=%+v", i, tag, gp, ok, wp)
			}
		}
	}
	if len(got.DeleteAssets) != len(want.DeleteAssets) {
		t.Fatalf("DeleteAssets len = %d, want %d", len(got.DeleteAssets), len(want.DeleteAssets))
	}
	for i := range want.DeleteAssets {
		gd, wd := got.DeleteAssets[i], want.DeleteAssets[i]
		if gd.VersionTag != wd.VersionTag || len(gd.Files) != len(wd.Files) {
			t.Fatalf("deleteAsset[%d] mismatch:\n got=%+v\nwant=%+v", i, gd, wd)
		}
		for j := range wd.Files {
			if gd.Files[j] != wd.Files[j] {
				t.Fatalf("deleteAsset[%d].Files[%d] = %q, want %q", i, j, gd.Files[j], wd.Files[j])
			}
		}
	}
}

func packHDiffUInt(buf *bytes.Buffer, v uint64) {
	var tmp [10]byte
	n := 0
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if n > 0 {
			b |= 0x80
		}
		tmp[n] = b
		n++
		if v == 0 {
			break
		}
	}
	for i := n - 1; i >= 0; i-- {
		buf.WriteByte(tmp[i])
	}
}

func packHDiffUIntWithTag(buf *bytes.Buffer, v uint64, tag byte) {
	if v < 32 {
		buf.WriteByte((tag << 6) | byte(v))
		return
	}
	var tail [10]byte
	n := 0
	for v >= 32 {
		b := byte(v & 0x7f)
		v >>= 7
		if n > 0 {
			b |= 0x80
		}
		tail[n] = b
		n++
	}
	buf.WriteByte((tag << 6) | 0x20 | byte(v))
	for i := n - 1; i >= 0; i-- {
		buf.WriteByte(tail[i])
	}
}

func buildMinimalHDIFF13ForTest(oldData, newData []byte) []byte {
	var coverBuf bytes.Buffer
	coverBuf.WriteByte(0x00)
	packHDiffUInt(&coverBuf, 0)
	packHDiffUInt(&coverBuf, uint64(len(oldData)))

	var rleCtrlBuf bytes.Buffer
	packHDiffUIntWithTag(&rleCtrlBuf, uint64(len(newData)-1), 0)

	newDataDiff := newData[len(oldData):]

	var out bytes.Buffer
	out.WriteString("HDIFF13&")
	out.WriteByte(0x00)
	packHDiffUInt(&out, uint64(len(newData)))
	packHDiffUInt(&out, uint64(len(oldData)))
	packHDiffUInt(&out, 1)
	packHDiffUInt(&out, uint64(coverBuf.Len()))
	packHDiffUInt(&out, 0)
	packHDiffUInt(&out, uint64(rleCtrlBuf.Len()))
	packHDiffUInt(&out, 0)
	packHDiffUInt(&out, 0)
	packHDiffUInt(&out, 0)
	packHDiffUInt(&out, uint64(len(newDataDiff)))
	packHDiffUInt(&out, 0)
	out.Write(coverBuf.Bytes())
	out.Write(rleCtrlBuf.Bytes())
	out.Write(newDataDiff)
	return out.Bytes()
}
