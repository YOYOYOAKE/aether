//go:build windows

package endfield_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"crypto/aes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aether/internal/downloader"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/model"
)

func md5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

func buildMockZipBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func buildRawZipWithHeader(t *testing.T, header *zip.FileHeader, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(header)
	if err != nil {
		t.Fatalf("zip CreateHeader %q: %v", header.Name, err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatalf("zip write %q: %v", header.Name, err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func seedGameDir(t *testing.T, configBytes []byte) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, endfield.ExeName), []byte("endfield-exe-stub"), 0o644); err != nil {
		t.Fatalf("write %s: %v", endfield.ExeName, err)
	}
	if configBytes != nil {
		if err := os.WriteFile(filepath.Join(dir, endfield.ConfigFileName), configBytes, 0o644); err != nil {
			t.Fatalf("write %s: %v", endfield.ConfigFileName, err)
		}
	}
	return dir
}

func TestGameImplementsUpdaterProvider(t *testing.T) {
	var _ games.UpdaterProvider = endfield.New()
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.2", "1.0.10", -1},
		{"1.0.14", "1.3.0", -1},
		{"1.3.0", "1.3.0", 0},
		{"1.3", "1.3.0", 0},
		{"v1.4.1", "1.3.9", 1},
		{"1.3.0-beta", "1.3.0", 0},
	}
	for _, tc := range cases {
		if got := endfield.CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestHypergryphCryptoAndLocalVersionReading(t *testing.T) {
	plain := "version=1.2.3\nchannel=1\nsub_channel=1\n"
	enc, err := endfield.EncryptHypergryphData([]byte(plain))
	if err != nil {
		t.Fatalf("EncryptHypergryphData failed: %v", err)
	}
	dec, err := endfield.DecryptHypergryphData(enc)
	if err != nil {
		t.Fatalf("DecryptHypergryphData failed: %v", err)
	}
	if string(dec) != plain {
		t.Fatalf("round-trip mismatch: got %q, want %q", string(dec), plain)
	}

	// 1. Encrypted config.ini (official Hypergryph CN launcher format)
	encDir := seedGameDir(t, enc)
	if got := endfield.ReadLocalVersion(encDir); got != "1.2.3" {
		t.Fatalf("ReadLocalVersion(encrypted) = %q, want 1.2.3", got)
	}

	// 2. Plaintext INI config.ini
	plainDir := seedGameDir(t, []byte("[General]\ngame_version=1.1.0\n"))
	if got := endfield.ReadLocalVersion(plainDir); got != "1.1.0" {
		t.Fatalf("ReadLocalVersion(plaintext) = %q, want 1.1.0", got)
	}

	// 3. Fallback plaintext version file when config.ini is absent
	verDir := seedGameDir(t, nil)
	if err := os.WriteFile(filepath.Join(verDir, endfield.VersionFallbackFileName), []byte("1.0.9\n"), 0o644); err != nil {
		t.Fatalf("write version file: %v", err)
	}
	if got := endfield.ReadLocalVersion(verDir); got != "1.0.9" {
		t.Fatalf("ReadLocalVersion(version fallback) = %q, want 1.0.9", got)
	}
}

func TestCheckUpdateStates(t *testing.T) {
	var (
		remoteVersion atomic.Value
		returnError   atomic.Bool
		seenReqMu     sync.Mutex
		seenAppCode   string
		seenChannel   string
		seenSubChan   string
		seenLauncher  string
		seenPath      string
	)
	remoteVersion.Store("1.3.0")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenReqMu.Lock()
		seenPath = r.URL.Path
		seenReqMu.Unlock()

		var body struct {
			Seq       string `json:"seq"`
			ProxyReqs []struct {
				Kind             string `json:"kind"`
				GetLatestGameReq *struct {
					AppCode         string `json:"appcode"`
					LauncherAppCode string `json:"launcher_appcode"`
					Channel         string `json:"channel"`
					SubChannel      string `json:"sub_channel"`
					Version         string `json:"version"`
				} `json:"get_latest_game_req"`
			} `json:"proxy_reqs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil && len(body.ProxyReqs) > 0 && body.ProxyReqs[0].GetLatestGameReq != nil {
			req := body.ProxyReqs[0].GetLatestGameReq
			seenReqMu.Lock()
			seenAppCode = req.AppCode
			seenChannel = req.Channel
			seenSubChan = req.SubChannel
			seenLauncher = req.LauncherAppCode
			seenReqMu.Unlock()
		}

		w.Header().Set("Content-Type", "application/json")
		if returnError.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"upstream unavailable"}`))
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"proxy_rsps": []map[string]any{
				{
					"kind": "get_latest_game",
					"get_latest_game_rsp": map[string]any{
						"action":  1,
						"version": remoteVersion.Load().(string),
						"pkg": map[string]any{
							"packs":     []any{},
							"file_path": "http://example.invalid/files",
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	// 1. not_installed
	emptyDir := t.TempDir()
	info, err := client.CheckUpdate(context.Background(), emptyDir)
	if err != nil {
		t.Fatalf("CheckUpdate(not_installed) unexpected err: %v", err)
	}
	if info.Status != "not_installed" || info.Game != endfield.GameID {
		t.Fatalf("unexpected not_installed info: %+v", info)
	}

	// Prepare installed dir with AES-256-CBC encrypted config.ini at 1.2.0
	encCfg, err := endfield.EncryptHypergryphData([]byte("version=1.2.0\n"))
	if err != nil {
		t.Fatalf("encrypt config.ini: %v", err)
	}
	gameDir := seedGameDir(t, encCfg)

	// 2. update_available
	info, err = client.CheckUpdate(context.Background(), gameDir)
	if err != nil {
		t.Fatalf("CheckUpdate(update_available) failed: %v", err)
	}
	if info.Status != "update_available" || info.LocalVersion != "1.2.0" || info.RemoteVersion != "1.3.0" {
		t.Fatalf("unexpected update_available info: %+v", info)
	}

	// Verify exact CN official batch_proxy endpoint and payload constants.
	seenReqMu.Lock()
	if seenPath != endfield.CNBatchProxyPath ||
		seenAppCode != endfield.CNAppCode ||
		seenLauncher != endfield.CNLauncherAppCode ||
		seenChannel != endfield.CNChannel ||
		seenSubChan != endfield.CNSubChannel {
		seenReqMu.Unlock()
		t.Fatalf("unexpected CN API request: path=%q appcode=%q launcher=%q channel=%q sub=%q",
			seenPath, seenAppCode, seenLauncher, seenChannel, seenSubChan)
	}
	seenReqMu.Unlock()

	// 3. up_to_date
	remoteVersion.Store("1.2.0")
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
	if info.Status != "error" || info.FallbackHint != endfield.OfficialLauncherFallbackHint {
		t.Fatalf("unexpected error VersionInfo: %+v", info)
	}
}

func TestVerifyAndRepair_ValidCorruptedMissing(t *testing.T) {
	validBytes := []byte("valid-existing-endfield-asset-unchanged")
	repairedBytes := []byte("repaired-endfield-asset-content-exact-md5")
	missingBytes := []byte("missing-endfield-vfs-chunk-restored")

	manifestJSONL := strings.Join([]string{
		fmt.Sprintf(`{"path":"Endfield_Data/valid.bin","md5":"%s","size":%d}`, md5Hex(validBytes), len(validBytes)),
		fmt.Sprintf(`{"path":"Endfield_Data/corrupt.bin","md5":"%s","size":%d}`, md5Hex(repairedBytes), len(repairedBytes)),
		fmt.Sprintf(`{"path":"Endfield_Data/VFS/missing.chk","md5":"%s","size":%d}`, md5Hex(missingBytes), len(missingBytes)),
		`{"path":"config.ini","md5":"00000000000000000000000000000000","size":999}`, // must be skipped
	}, "\n") + "\n"

	// Encrypt game_files manifest using official Hypergryph AES-256-CBC format.
	encryptedManifest, err := endfield.EncryptHypergryphData([]byte(manifestJSONL))
	if err != nil {
		t.Fatalf("encrypt game_files: %v", err)
	}

	var (
		dlMu          sync.Mutex
		downloadedURL = make(map[string]int)
		srvURL        string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.3.0",
							"pkg": map[string]any{
								"file_path":      srvURL + "/cdn/files",
								"game_files_md5": md5Hex(encryptedManifest),
							},
						},
					},
				},
			})
		case "/cdn/files/game_files":
			_, _ = w.Write(encryptedManifest)
		case "/cdn/files/Endfield_Data/valid.bin":
			dlMu.Lock()
			downloadedURL[r.URL.Path]++
			dlMu.Unlock()
			_, _ = w.Write(validBytes)
		case "/cdn/files/Endfield_Data/corrupt.bin":
			dlMu.Lock()
			downloadedURL[r.URL.Path]++
			dlMu.Unlock()
			_, _ = w.Write(repairedBytes)
		case "/cdn/files/Endfield_Data/VFS/missing.chk":
			dlMu.Lock()
			downloadedURL[r.URL.Path]++
			dlMu.Unlock()
			_, _ = w.Write(missingBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := seedGameDir(t, []byte("[General]\nversion=1.3.0\n"))
	if err := os.MkdirAll(filepath.Join(gameDir, "Endfield_Data"), 0o755); err != nil {
		t.Fatalf("mkdir Endfield_Data: %v", err)
	}
	// Seed 1 valid file, 1 corrupted file, and leave 1 file missing.
	if err := os.WriteFile(filepath.Join(gameDir, "Endfield_Data", "valid.bin"), validBytes, 0o644); err != nil {
		t.Fatalf("write valid.bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "Endfield_Data", "corrupt.bin"), []byte("CORRUPTED!"), 0o644); err != nil {
		t.Fatalf("write corrupt.bin: %v", err)
	}

	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	// First test verify-only mode (repair=false): downloads nothing and leaves corrupt.bin unchanged.
	if err := client.VerifyAndRepair(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 2}, false, nil); err != nil {
		t.Fatalf("VerifyAndRepair(repair=false) failed: %v", err)
	}
	dlMu.Lock()
	if len(downloadedURL) != 0 {
		dlMu.Unlock()
		t.Fatalf("verify-only mode should not download any files, got %v", downloadedURL)
	}
	dlMu.Unlock()

	// Now run repair=true.
	var sawDone bool
	err = client.VerifyAndRepair(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 2}, true, func(p model.TaskProgress) {
		if p.Done && p.Error == "" {
			sawDone = true
		}
	})
	if err != nil {
		t.Fatalf("VerifyAndRepair(repair=true) failed: %v", err)
	}
	if !sawDone {
		t.Fatalf("expected Done progress event")
	}

	// Valid file MUST NOT have been downloaded; only corrupted and missing files downloaded.
	dlMu.Lock()
	if downloadedURL["/cdn/files/Endfield_Data/valid.bin"] != 0 {
		dlMu.Unlock()
		t.Fatalf("valid.bin should not be re-downloaded")
	}
	if downloadedURL["/cdn/files/Endfield_Data/corrupt.bin"] != 1 || downloadedURL["/cdn/files/Endfield_Data/VFS/missing.chk"] != 1 {
		dlMu.Unlock()
		t.Fatalf("unexpected download counts: %v", downloadedURL)
	}
	dlMu.Unlock()

	// Verify exact repaired contents & MD5 on disk.
	gotCorrupt, err := os.ReadFile(filepath.Join(gameDir, "Endfield_Data", "corrupt.bin"))
	if err != nil || !bytes.Equal(gotCorrupt, repairedBytes) {
		t.Fatalf("corrupt.bin not repaired accurately: err=%v got=%q", err, string(gotCorrupt))
	}
	gotMissing, err := os.ReadFile(filepath.Join(gameDir, "Endfield_Data", "VFS", "missing.chk"))
	if err != nil || !bytes.Equal(gotMissing, missingBytes) {
		t.Fatalf("missing.chk not restored accurately: err=%v got=%q", err, string(gotMissing))
	}
}

func TestUpdateGame_ZipPackAndSplitZipAndVersionUpdate(t *testing.T) {
	newExe := []byte("endfield-exe-v1.4.0-binary")
	newData := []byte("endfield-v1.4.0-game-payload")
	zipBytes := buildMockZipBytes(t, map[string][]byte{
		"Endfield.exe":           newExe,
		"Endfield_Data/main.pak": newData,
	})
	// Split the zip archive into 2 parts to verify multi-part split-zip support as well.
	splitAt := len(zipBytes) / 2
	part1 := zipBytes[:splitAt]
	part2 := zipBytes[splitAt:]

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.4.0",
							"pkg": map[string]any{
								"packs": []map[string]any{
									{
										"url":          srvURL + "/packs/endfield_1.4.0.zip.001",
										"md5":          md5Hex(part1),
										"package_size": strconv.Itoa(len(part1)),
									},
									{
										"url":          srvURL + "/packs/endfield_1.4.0.zip.002",
										"md5":          md5Hex(part2),
										"package_size": strconv.Itoa(len(part2)),
									},
								},
							},
						},
					},
				},
			})
		case "/packs/endfield_1.4.0.zip.001":
			_, _ = w.Write(part1)
		case "/packs/endfield_1.4.0.zip.002":
			_, _ = w.Write(part2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	// Seed with encrypted config.ini at 1.3.0 so we also verify encrypted config.ini atomic update.
	encCfg, err := endfield.EncryptHypergryphData([]byte("version=1.3.0\nchannel=1\n"))
	if err != nil {
		t.Fatalf("encrypt config.ini: %v", err)
	}
	gameDir := seedGameDir(t, encCfg)
	cacheDir := t.TempDir()

	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	if err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{MaxConcurrency: 2}, nil); err != nil {
		t.Fatalf("UpdateGame failed: %v", err)
	}

	gotExe, err := os.ReadFile(filepath.Join(gameDir, endfield.ExeName))
	if err != nil || !bytes.Equal(gotExe, newExe) {
		t.Fatalf("Endfield.exe not updated: err=%v got=%q", err, string(gotExe))
	}
	gotData, err := os.ReadFile(filepath.Join(gameDir, "Endfield_Data", "main.pak"))
	if err != nil || !bytes.Equal(gotData, newData) {
		t.Fatalf("main.pak not extracted: err=%v got=%q", err, string(gotData))
	}

	// Verify local version metadata was updated atomically AND preserved encrypted config.ini format + other keys.
	if v := endfield.ReadLocalVersion(gameDir); v != "1.4.0" {
		t.Fatalf("ReadLocalVersion after update = %q, want 1.4.0", v)
	}
	rawCfg, err := os.ReadFile(filepath.Join(gameDir, endfield.ConfigFileName))
	if err != nil {
		t.Fatalf("read config.ini: %v", err)
	}
	decCfg, err := endfield.DecryptHypergryphData(rawCfg)
	if err != nil {
		t.Fatalf("updated config.ini should remain AES-256-CBC encrypted: %v", err)
	}
	if !strings.Contains(string(decCfg), "version=1.4.0") || !strings.Contains(string(decCfg), "channel=1") {
		t.Fatalf("unexpected decrypted config.ini content: %q", string(decCfg))
	}
}

func TestUpdateGame_ZipSlipAndSymlinkRejection(t *testing.T) {
	cases := []struct {
		name     string
		zipBytes []byte
	}{
		{
			name: "parent traversal",
			zipBytes: buildMockZipBytes(t, map[string][]byte{
				"../escaped.txt": []byte("evil"),
			}),
		},
		{
			name: "nested parent traversal",
			zipBytes: buildMockZipBytes(t, map[string][]byte{
				"Endfield_Data/../../escaped.txt": []byte("evil"),
			}),
		},
		{
			name: "windows backslash traversal",
			zipBytes: buildMockZipBytes(t, map[string][]byte{
				`Endfield_Data\..\..\escaped.txt`: []byte("evil"),
			}),
		},
		{
			name: "leading slash rooted path",
			zipBytes: buildMockZipBytes(t, map[string][]byte{
				"/escaped.txt": []byte("evil"),
			}),
		},
		{
			name: "windows drive prefix",
			zipBytes: buildMockZipBytes(t, map[string][]byte{
				`C:\Windows\Temp\escaped.txt`: []byte("evil"),
			}),
		},
		{
			name: "windows drive relative",
			zipBytes: buildMockZipBytes(t, map[string][]byte{
				`C:escaped.txt`: []byte("evil"),
			}),
		},
		{
			name: "symlink entry",
			zipBytes: func() []byte {
				hdr := &zip.FileHeader{Name: "Endfield_Data/link.txt", Method: zip.Deflate}
				hdr.SetMode(os.ModeSymlink | 0o777)
				return buildRawZipWithHeader(t, hdr, []byte("../escaped.txt"))
			}(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var srvURL string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case endfield.CNBatchProxyPath:
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"proxy_rsps": []map[string]any{
							{
								"kind": "get_latest_game",
								"get_latest_game_rsp": map[string]any{
									"action":  1,
									"version": "1.5.0",
									"pkg": map[string]any{
										"packs": []map[string]any{
											{
												"url":          srvURL + "/evil.zip",
												"md5":          md5Hex(tc.zipBytes),
												"package_size": strconv.Itoa(len(tc.zipBytes)),
											},
										},
									},
								},
							},
						},
					})
				case "/evil.zip":
					_, _ = w.Write(tc.zipBytes)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			srvURL = srv.URL

			parent := t.TempDir()
			gameDir := filepath.Join(parent, "game")
			if err := os.MkdirAll(gameDir, 0o755); err != nil {
				t.Fatalf("mkdir game: %v", err)
			}
			origExe := []byte("original-exe-untouched")
			if err := os.WriteFile(filepath.Join(gameDir, endfield.ExeName), origExe, 0o644); err != nil {
				t.Fatalf("write exe: %v", err)
			}
			if err := os.WriteFile(filepath.Join(gameDir, endfield.ConfigFileName), []byte("[General]\nversion=1.3.0\n"), 0o644); err != nil {
				t.Fatalf("write config: %v", err)
			}

			client := &endfield.UpdaterClient{
				BaseURL:    srv.URL,
				HTTPClient: srv.Client(),
			}

			err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 1}, nil)
			if err == nil {
				t.Fatalf("expected zip-slip/symlink error for %q, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), endfield.OfficialLauncherFallbackHint) {
				t.Fatalf("error missing fallback hint: %v", err)
			}
			// Verify nothing escaped into parent directory.
			if _, statErr := os.Stat(filepath.Join(parent, "escaped.txt")); !os.IsNotExist(statErr) {
				t.Fatalf("zip-slip wrote escaped.txt outside gameDir!")
			}
			// Verify version and original exe remain untouched.
			if v := endfield.ReadLocalVersion(gameDir); v != "1.3.0" {
				t.Fatalf("version mutated on failed update: got %q, want 1.3.0", v)
			}
			gotExe, _ := os.ReadFile(filepath.Join(gameDir, endfield.ExeName))
			if !bytes.Equal(gotExe, origExe) {
				t.Fatalf("original Endfield.exe was modified on zip-slip failure")
			}
		})
	}
}

func TestFailureSafety_CorruptedDownloadMD5LeavesGameUntouched(t *testing.T) {
	originalPayload := []byte("precious-existing-game-file-100-percent-intact")
	expectedGoodBytes := []byte("expected-new-payload-with-different-md5")
	corruptedServerPayload := []byte("corrupted-bytes-served-by-bad-cdn-mirror")

	manifestJSONL := fmt.Sprintf(`{"path":"Endfield_Data/critical.pak","md5":"%s","size":%d}`,
		md5Hex(expectedGoodBytes), len(expectedGoodBytes))

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.5.0",
							"pkg": map[string]any{
								"file_path": srvURL + "/cdn/files",
							},
						},
					},
				},
			})
		case "/cdn/files/game_files":
			_, _ = w.Write([]byte(manifestJSONL))
		case "/cdn/files/Endfield_Data/critical.pak":
			_, _ = w.Write(corruptedServerPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := seedGameDir(t, []byte("[General]\nversion=1.3.0\n"))
	targetPath := filepath.Join(gameDir, "Endfield_Data", "critical.pak")
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(targetPath, originalPayload, 0o644); err != nil {
		t.Fatalf("write critical.pak: %v", err)
	}

	cacheDir := t.TempDir()
	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{MaxConcurrency: 1, MaxRetries: 1}, nil)
	if err == nil {
		t.Fatalf("expected MD5 integrity failure, got nil")
	}
	if !strings.Contains(err.Error(), endfield.OfficialLauncherFallbackHint) {
		t.Fatalf("expected fallback hint in error, got: %v", err)
	}

	// Existing game file MUST be 100% untouched.
	got, readErr := os.ReadFile(targetPath)
	if readErr != nil || !bytes.Equal(got, originalPayload) {
		t.Fatalf("existing file was corrupted! err=%v got=%q want=%q", readErr, string(got), string(originalPayload))
	}
	// Version MUST NOT advance on failed update.
	if v := endfield.ReadLocalVersion(gameDir); v != "1.3.0" {
		t.Fatalf("local version mutated on failed update: got %q, want 1.3.0", v)
	}
	// Staging temp dirs under <cacheDir>/endfield must be cleaned up.
	entries, _ := os.ReadDir(filepath.Join(cacheDir, endfield.GameID))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "files-stage-") || strings.HasPrefix(e.Name(), "extract-stage-") {
			t.Fatalf("leftover staging temp dir was not cleaned up: %s", e.Name())
		}
	}
}

func TestFailureSafety_CorruptedZipPackMD5LeavesGameUntouched(t *testing.T) {
	origExe := []byte("original-endfield-exe-must-stay-intact")
	goodZip := buildMockZipBytes(t, map[string][]byte{
		"Endfield.exe": []byte("new-exe-never-written"),
	})
	badZip := []byte("corrupted-zip-payload-from-cdn")

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.6.0",
							"pkg": map[string]any{
								"packs": []map[string]any{
									{
										"url":          srvURL + "/packs/update.zip",
										"md5":          md5Hex(goodZip),
										"package_size": strconv.Itoa(len(goodZip)),
									},
								},
							},
						},
					},
				},
			})
		case "/packs/update.zip":
			_, _ = w.Write(badZip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gameDir, endfield.ExeName), origExe, 0o644); err != nil {
		t.Fatalf("write exe: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, endfield.ConfigFileName), []byte("[General]\ngame_version=1.3.0\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 1, MaxRetries: 1}, nil)
	if err == nil {
		t.Fatalf("expected corrupted zip MD5 failure, got nil")
	}
	if !strings.Contains(err.Error(), endfield.OfficialLauncherFallbackHint) {
		t.Fatalf("missing fallback hint in error: %v", err)
	}
	gotExe, _ := os.ReadFile(filepath.Join(gameDir, endfield.ExeName))
	if !bytes.Equal(gotExe, origExe) {
		t.Fatalf("Endfield.exe was modified on zip MD5 failure")
	}
	if v := endfield.ReadLocalVersion(gameDir); v != "1.3.0" {
		t.Fatalf("version mutated on failed zip update: %q", v)
	}
}

func TestUpdateGame_SingleZipAndFileListMode(t *testing.T) {
	// Part A: single standalone zip pack updating plaintext config.ini
	singlePayload := []byte("single-zip-updated-asset")
	singleZip := buildMockZipBytes(t, map[string][]byte{
		"Endfield_Data/asset.dat": singlePayload,
	})
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.3.5",
							"pkg": map[string]any{
								"packs": []map[string]any{
									{
										"url":          srvURL + "/single.zip",
										"md5":          md5Hex(singleZip),
										"package_size": strconv.Itoa(len(singleZip)),
									},
								},
							},
						},
					},
				},
			})
		case "/single.zip":
			_, _ = w.Write(singleZip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := seedGameDir(t, []byte("[General]\ngame_version=1.3.0\n"))
	client := &endfield.UpdaterClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	if err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 1}, nil); err != nil {
		t.Fatalf("single-zip UpdateGame failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(gameDir, "Endfield_Data", "asset.dat"))
	if err != nil || !bytes.Equal(got, singlePayload) {
		t.Fatalf("asset.dat mismatch: err=%v got=%q", err, string(got))
	}
	if v := endfield.ReadLocalVersion(gameDir); v != "1.3.5" {
		t.Fatalf("version after single-zip update = %q, want 1.3.5", v)
	}
}

func TestContextCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-release:
		case <-time.After(5 * time.Second):
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	gameDir := seedGameDir(t, []byte("[General]\nversion=1.2.0\n"))
	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()

	info, err := client.CheckUpdate(ctx, gameDir)
	if err == nil {
		t.Fatalf("expected context cancellation error, got nil")
	}
	if info.Status != "error" || info.FallbackHint != endfield.OfficialLauncherFallbackHint {
		t.Fatalf("unexpected cancelled VersionInfo: %+v", info)
	}

	// Also test cancelled context during UpdateGame.
	cancelledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := client.UpdateGame(cancelledCtx, gameDir, t.TempDir(), downloader.Options{}, nil); err == nil {
		t.Fatalf("expected UpdateGame cancellation error, got nil")
	}
}

func TestCheckUpdate_EOFRetryAndHTTP1Fallback(t *testing.T) {
	var (
		attempts     atomic.Int32
		seenUA       atomic.Value
		seenConnHdr  atomic.Value
		seenReqValid atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			// Abruptly close the underlying TCP connection without sending any HTTP response,
			// reproducing the real-world batch_proxy io.EOF failure.
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Errorf("ResponseWriter does not support Hijacker")
				return
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Errorf("Hijack failed: %v", err)
				return
			}
			_ = conn.Close()
			return
		}

		seenUA.Store(r.Header.Get("User-Agent"))
		seenConnHdr.Store(strings.ToLower(r.Header.Get("Connection")))

		var body struct {
			Seq       string `json:"seq"`
			ProxyReqs []struct {
				Kind string `json:"kind"`
			} `json:"proxy_reqs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil &&
			body.Seq == endfield.CNBatchSeq &&
			len(body.ProxyReqs) == 1 &&
			body.ProxyReqs[0].Kind == "get_latest_game" {
			seenReqValid.Store(true)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"proxy_rsps": []map[string]any{
				{
					"kind": "get_latest_game",
					"get_latest_game_rsp": map[string]any{
						"action":  1,
						"version": "1.7.5",
						"pkg": map[string]any{
							"packs":     []any{},
							"file_path": "http://example.invalid/files",
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	encCfg, err := endfield.EncryptHypergryphData([]byte("version=1.7.2\n"))
	if err != nil {
		t.Fatalf("encrypt config.ini: %v", err)
	}
	gameDir := seedGameDir(t, encCfg)

	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	info, err := client.CheckUpdate(context.Background(), gameDir)
	if err != nil {
		t.Fatalf("CheckUpdate should succeed after EOF retry, got error: %v", err)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected exactly 2 HTTP attempts (1 EOF + 1 retry), got %d", got)
	}
	if info.Status != "update_available" || info.LocalVersion != "1.7.2" || info.RemoteVersion != "1.7.5" {
		t.Fatalf("unexpected VersionInfo after retry: %+v", info)
	}
	if !seenReqValid.Load() {
		t.Fatalf("retried POST request body was missing or malformed")
	}
	ua, _ := seenUA.Load().(string)
	if strings.TrimSpace(ua) == "" || strings.HasPrefix(ua, "Go-http-client") {
		t.Fatalf("expected clean custom User-Agent header, got %q", ua)
	}
	connHdr, _ := seenConnHdr.Load().(string)
	if connHdr != "close" {
		t.Fatalf("expected HTTP/1.1 fallback retry to disable keep-alives (Connection: close), got %q", connHdr)
	}
}

type testZipEncKind int

const (
	testEncWinZipAES256 testZipEncKind = iota
	testEncZipCrypto
)

func testWinZipAESEncryptEntry(
	t *testing.T,
	zw *zip.Writer,
	name string,
	plaintext []byte,
	password string,
	aeVersion uint16,
	strength byte,
	actualMethod uint16,
) {
	t.Helper()

	var saltLen, keyLen int
	switch strength {
	case 1:
		saltLen, keyLen = 8, 16
	case 2:
		saltLen, keyLen = 12, 24
	case 3:
		saltLen, keyLen = 16, 32
	default:
		t.Fatalf("unsupported AES strength: %d", strength)
	}

	var compBytes []byte
	switch actualMethod {
	case zip.Store:
		compBytes = plaintext
	case zip.Deflate:
		var cb bytes.Buffer
		fw, err := flate.NewWriter(&cb, flate.DefaultCompression)
		if err != nil {
			t.Fatalf("flate.NewWriter: %v", err)
		}
		if _, err := fw.Write(plaintext); err != nil {
			t.Fatalf("flate write: %v", err)
		}
		if err := fw.Close(); err != nil {
			t.Fatalf("flate close: %v", err)
		}
		compBytes = cb.Bytes()
	default:
		t.Fatalf("unsupported actualMethod: %d", actualMethod)
	}

	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		t.Fatalf("rand salt: %v", err)
	}

	dk, err := pbkdf2.Key(sha1.New, password, salt, 1000, 2*keyLen+2)
	if err != nil {
		t.Fatalf("pbkdf2.Key: %v", err)
	}
	encKey := dk[:keyLen]
	macKey := dk[keyLen : 2*keyLen]
	pwVerify := dk[2*keyLen:]

	block, err := aes.NewCipher(encKey)
	if err != nil {
		t.Fatalf("aes.NewCipher: %v", err)
	}

	ciphertext := make([]byte, len(compBytes))
	var counter [aes.BlockSize]byte
	var keystream [aes.BlockSize]byte
	counter[0] = 1
	for off := 0; off < len(compBytes); off += aes.BlockSize {
		block.Encrypt(keystream[:], counter[:])
		for i := 0; i < aes.BlockSize; i++ {
			counter[i]++
			if counter[i] != 0 {
				break
			}
		}
		end := off + aes.BlockSize
		if end > len(compBytes) {
			end = len(compBytes)
		}
		for i := off; i < end; i++ {
			ciphertext[i] = compBytes[i] ^ keystream[i-off]
		}
	}

	mac := hmac.New(sha1.New, macKey)
	_, _ = mac.Write(ciphertext)
	authCode := mac.Sum(nil)[:10]

	rawPayload := make([]byte, 0, len(salt)+len(pwVerify)+len(ciphertext)+len(authCode))
	rawPayload = append(rawPayload, salt...)
	rawPayload = append(rawPayload, pwVerify...)
	rawPayload = append(rawPayload, ciphertext...)
	rawPayload = append(rawPayload, authCode...)

	var extra [11]byte
	binary.LittleEndian.PutUint16(extra[0:2], 0x9901)
	binary.LittleEndian.PutUint16(extra[2:4], 7)
	binary.LittleEndian.PutUint16(extra[4:6], aeVersion)
	extra[6] = 'A'
	extra[7] = 'E'
	extra[8] = strength
	binary.LittleEndian.PutUint16(extra[9:11], actualMethod)

	var crcVal uint32
	if aeVersion == 1 {
		crcVal = crc32.ChecksumIEEE(plaintext)
	}

	fh := &zip.FileHeader{
		Name:               name,
		Flags:              0x0001,
		Method:             99,
		CRC32:              crcVal,
		CompressedSize64:   uint64(len(rawPayload)),
		UncompressedSize64: uint64(len(plaintext)),
		Extra:              extra[:],
		Modified:           time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC),
	}
	w, err := zw.CreateRaw(fh)
	if err != nil {
		t.Fatalf("CreateRaw(%q): %v", name, err)
	}
	if _, err := w.Write(rawPayload); err != nil {
		t.Fatalf("write raw payload(%q): %v", name, err)
	}
}

func testZipCryptoEncryptEntry(
	t *testing.T,
	zw *zip.Writer,
	name string,
	plaintext []byte,
	password string,
	method uint16,
	useDataDescriptorCheck bool,
) {
	t.Helper()

	var compBytes []byte
	switch method {
	case zip.Store:
		compBytes = plaintext
	case zip.Deflate:
		var cb bytes.Buffer
		fw, err := flate.NewWriter(&cb, flate.DefaultCompression)
		if err != nil {
			t.Fatalf("flate.NewWriter: %v", err)
		}
		if _, err := fw.Write(plaintext); err != nil {
			t.Fatalf("flate write: %v", err)
		}
		if err := fw.Close(); err != nil {
			t.Fatalf("flate close: %v", err)
		}
		compBytes = cb.Bytes()
	default:
		t.Fatalf("unsupported method: %d", method)
	}

	crcVal := crc32.ChecksumIEEE(plaintext)
	modTime := time.Date(2026, 3, 15, 14, 22, 30, 0, time.UTC)
	dosTime := uint16(modTime.Second()/2 + modTime.Minute()<<5 + modTime.Hour()<<11)

	keys := [3]uint32{0x12345678, 0x23456789, 0x34567890}
	zcCRC := func(c uint32, b byte) uint32 {
		return (c >> 8) ^ crc32.IEEETable[(c^uint32(b))&0xff]
	}
	update := func(b byte) {
		keys[0] = zcCRC(keys[0], b)
		keys[1] = (keys[1]+(keys[0]&0xff))*134775813 + 1
		keys[2] = zcCRC(keys[2], byte(keys[1]>>24))
	}
	streamByte := func() byte {
		tmp := uint16(keys[2]) | 2
		return byte((uint32(tmp) * uint32(tmp^1)) >> 8)
	}
	for i := 0; i < len(password); i++ {
		update(password[i])
	}

	var encHeader [12]byte
	if _, err := io.ReadFull(rand.Reader, encHeader[:11]); err != nil {
		t.Fatalf("rand zipcrypto header: %v", err)
	}
	var flags uint16 = 0x0001
	if useDataDescriptorCheck {
		flags |= 0x0008
		encHeader[11] = byte(dosTime >> 8)
	} else {
		encHeader[11] = byte(crcVal >> 24)
	}

	rawPayload := make([]byte, 12+len(compBytes))
	for i := 0; i < 12; i++ {
		p := encHeader[i]
		rawPayload[i] = p ^ streamByte()
		update(p)
	}
	for i := 0; i < len(compBytes); i++ {
		p := compBytes[i]
		rawPayload[12+i] = p ^ streamByte()
		update(p)
	}

	fh := &zip.FileHeader{
		Name:               name,
		Flags:              flags,
		Method:             method,
		CRC32:              crcVal,
		CompressedSize64:   uint64(len(rawPayload)),
		UncompressedSize64: uint64(len(plaintext)),
		Modified:           modTime,
		ModifiedTime:       dosTime,
	}
	w, err := zw.CreateRaw(fh)
	if err != nil {
		t.Fatalf("CreateRaw(%q): %v", name, err)
	}
	if _, err := w.Write(rawPayload); err != nil {
		t.Fatalf("write zipcrypto raw(%q): %v", name, err)
	}
}

func buildEncryptedZipBytes(t *testing.T, password string, enc testZipEncKind, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		if password == "" {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatalf("zip create %q: %v", name, err)
			}
			if _, err := w.Write(content); err != nil {
				t.Fatalf("zip write %q: %v", name, err)
			}
			continue
		}
		switch enc {
		case testEncWinZipAES256:
			testWinZipAESEncryptEntry(t, zw, name, content, password, 2, 3, zip.Deflate)
		case testEncZipCrypto:
			testZipCryptoEncryptEntry(t, zw, name, content, password, zip.Deflate, false)
		default:
			t.Fatalf("unsupported testZipEncKind: %d", enc)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractPasswordZipPacks_SplitEncryptedAndZipSlip(t *testing.T) {
	const cdKey = "test-zip-password-0123456789abcd"
	expectedFiles := map[string][]byte{
		"Endfield.exe":                               []byte("encrypted-endfield-exe-v1.7.2"),
		"diff_1.7.2_1.6.4/chunk01.chk_patch":         []byte("binary-hdiff-payload-0123456789abcdef"),
		"vfs_files/files/Endfield_Data/VFS/test.blc": []byte("new-blc-table-payload"),
		"patch.json":                                 []byte(`{"version":"1.7.2","vfs_base_path":"","files":[]}`),
	}

	for _, tc := range []struct {
		name string
		enc  testZipEncKind
	}{
		{name: "AES256", enc: testEncWinZipAES256},
		{name: "StandardZipCrypto", enc: testEncZipCrypto},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rawZip := buildEncryptedZipBytes(t, cdKey, tc.enc, expectedFiles)
			splitAt := len(rawZip) / 2
			partsDir := t.TempDir()
			part1 := filepath.Join(partsDir, "patch_1_7_2_1_6_4.zip.001")
			part2 := filepath.Join(partsDir, "patch_1_7_2_1_6_4.zip.002")
			if err := os.WriteFile(part1, rawZip[:splitAt], 0o644); err != nil {
				t.Fatalf("write part1: %v", err)
			}
			if err := os.WriteFile(part2, rawZip[splitAt:], 0o644); err != nil {
				t.Fatalf("write part2: %v", err)
			}

			destDir := t.TempDir()
			var sawProgress bool
			err := endfield.ExtractPasswordZipPacks(context.Background(), []string{part1, part2}, destDir, cdKey, func(p model.TaskProgress) {
				if p.Stage == "extracting" && p.TotalFiles == len(expectedFiles) {
					sawProgress = true
				}
			})
			if err != nil {
				t.Fatalf("ExtractPasswordZipPacks(%s) failed: %v", tc.name, err)
			}
			if !sawProgress {
				t.Fatalf("expected extracting progress callbacks")
			}

			for rel, want := range expectedFiles {
				got, readErr := os.ReadFile(filepath.Join(destDir, filepath.FromSlash(rel)))
				if readErr != nil || !bytes.Equal(got, want) {
					t.Fatalf("extracted %q mismatch: err=%v got=%q want=%q", rel, readErr, string(got), string(want))
				}
			}

			// Missing password must fail cleanly.
			noPassDir := t.TempDir()
			if err := endfield.ExtractPasswordZipPacks(context.Background(), []string{part1, part2}, noPassDir, "", nil); err == nil {
				t.Fatalf("expected error when extracting encrypted split zip without password")
			}

			// Wrong password must fail cleanly (AES HMAC or ZipCrypto check).
			wrongPassDir := t.TempDir()
			if err := endfield.ExtractPasswordZipPacks(context.Background(), []string{part1, part2}, wrongPassDir, "wrong-cd-key-123456", nil); err == nil {
				t.Fatalf("expected error when extracting %s split zip with wrong password", tc.name)
			}
		})
	}

	// Zip-slip and symlink rejection in password-protected archives.
	t.Run("ZipSlipAndSymlinkRejection", func(t *testing.T) {
		evilCases := []struct {
			name string
			data []byte
		}{
			{
				name: "parent traversal",
				data: buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
					"../escaped.txt": []byte("evil"),
				}),
			},
			{
				name: "windows drive prefix",
				data: buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
					`C:\escaped.txt`: []byte("evil"),
				}),
			},
			{
				name: "leading slash",
				data: buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
					"/escaped.txt": []byte("evil"),
				}),
			},
			{
				name: "symlink entry",
				data: func() []byte {
					hdr := &zip.FileHeader{Name: "Endfield_Data/link.txt", Method: zip.Deflate}
					hdr.SetMode(os.ModeSymlink | 0o777)
					return buildRawZipWithHeader(t, hdr, []byte("../escaped.txt"))
				}(),
			},
		}

		for _, ec := range evilCases {
			t.Run(ec.name, func(t *testing.T) {
				parent := t.TempDir()
				dest := filepath.Join(parent, "extract")
				zipPath := filepath.Join(parent, "evil.zip")
				if err := os.WriteFile(zipPath, ec.data, 0o644); err != nil {
					t.Fatalf("write evil.zip: %v", err)
				}
				if err := endfield.ExtractPasswordZipPacks(context.Background(), []string{zipPath}, dest, cdKey, nil); err == nil {
					t.Fatalf("expected error for %s, got nil", ec.name)
				}
				if _, statErr := os.Stat(filepath.Join(parent, "escaped.txt")); !os.IsNotExist(statErr) {
					t.Fatalf("zip-slip created escaped.txt outside destDir!")
				}
			})
		}
	})
}

func TestUpdateGame_V2DeltaPatch_EndToEnd(t *testing.T) {
	const cdKey = "test-zip-password-0123456789abcd"

	oldBaseChk := []byte("old-1.6.4-vfs-chunk-base-content-for-delta-patching")
	diffBytes := []byte("synthetic-hdiff13-delta-bytes-from-1.6.4-to-1.7.2")
	newPatchedChk := []byte("patched-1.7.2-vfs-chunk-exact-output-bytes-verified")
	newBlcBytes := []byte("new-1.7.2-vfs-blc-table-from-local-path")
	newExeBytes := []byte("endfield-exe-1.7.2-static-binary")
	newStaticBytes := []byte("static-1.7.2-readme-preserved-even-if-in-delete-list")
	unchangedBytes := []byte("unchanged-1.6.4-vfs-chunk-verify-only")

	patchManifestJSON, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"version":        "1.7.2",
		"vfs_base_path":  "",
		"files": []map[string]any{
			{
				"name":     "Endfield_Data/StreamingAssets/VFS/A63D7E6A/unchanged.chk",
				"md5":      md5Hex(unchangedBytes),
				"size":     len(unchangedBytes),
				"diffType": 1,
			},
			{
				"name":       "Endfield_Data/StreamingAssets/VFS/F84BF5E6/F84BF5E6.blc",
				"md5":        md5Hex(newBlcBytes),
				"size":       len(newBlcBytes),
				"diffType":   2,
				"local_path": "vfs_files/files/Endfield_Data/StreamingAssets/VFS/F84BF5E6/F84BF5E6.blc",
			},
			{
				"name":     "Endfield_Data/StreamingAssets/VFS/0CE8FA57/new_172.chk",
				"md5":      md5Hex(newPatchedChk),
				"size":     len(newPatchedChk),
				"diffType": 1,
				"patch": []map[string]any{
					{
						"base_file":  "Endfield_Data/StreamingAssets/VFS/0CE8FA57/old_164.chk",
						"base_md5":   md5Hex(oldBaseChk),
						"base_size":  len(oldBaseChk),
						"patch":      "diff_1.7.2_1.6.4/0CE8FA57_new_172.chk_patch",
						"patch_size": len(diffBytes),
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal patch.json: %v", err)
	}

	deleteList := strings.Join([]string{
		"Endfield_Data/deprecated_1.6.4.bin",
		"Endfield_Data/StreamingAssets/VFS/0CE8FA57/old_164.chk",
		"Endfield_Data/new_static.txt", // Newly staged: must NOT be deleted!
		"config.ini",                   // Must NEVER be deleted!
	}, "\n") + "\n"

	encryptedPatchZip := buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
		"Endfield.exe":                                                       newExeBytes,
		"Endfield_Data/new_static.txt":                                       newStaticBytes,
		"config.ini":                                                         []byte("version=should-not-overwrite-encrypted\n"),
		"vfs_files/files/Endfield_Data/StreamingAssets/VFS/F84BF5E6/F84BF5E6.blc": newBlcBytes,
		"diff_1.7.2_1.6.4/0CE8FA57_new_172.chk_patch":                        diffBytes,
		"patch.json":                                                         patchManifestJSON,
		"delete_files.txt":                                                   []byte(deleteList),
	})
	splitAt := len(encryptedPatchZip) / 2
	part1 := encryptedPatchZip[:splitAt]
	part2 := encryptedPatchZip[splitAt:]

	var (
		srvURL            string
		fullPackRequested atomic.Bool
		filePathRequested atomic.Bool
		patchPartsFetched atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.7.2",
							"pkg": map[string]any{
								"file_path": srvURL + "/sentinel/full_files",
								"packs": []map[string]any{
									{
										"url":          srvURL + "/sentinel/full_62gb.zip.001",
										"md5":          "00000000000000000000000000000000",
										"package_size": "66679370000",
									},
								},
							},
							"patch": map[string]any{
								"package_size":        strconv.Itoa(len(encryptedPatchZip)),
								"total_size":          strconv.Itoa(len(encryptedPatchZip) * 2),
								"cd_key":              cdKey,
								"v2_patch_info_url":   srvURL + "/patch/v2/patch.json",
								"v2_patch_info_size":  strconv.Itoa(len(patchManifestJSON)),
								"v2_patch_info_md5":   md5Hex(patchManifestJSON),
								"v2_verify_files_url": srvURL + "/patch/v2/verify_files",
								"v2_verify_files_md5": "87def702ed10d0b3090e81e5575d56c1",
								"patches": []map[string]any{
									{
										"url":          srvURL + "/patch/v2/endfield_1_7_2_1_6_4.zip.001",
										"md5":          md5Hex(part1),
										"package_size": strconv.Itoa(len(part1)),
									},
									{
										"url":          srvURL + "/patch/v2/endfield_1_7_2_1_6_4.zip.002",
										"md5":          md5Hex(part2),
										"package_size": strconv.Itoa(len(part2)),
									},
								},
							},
						},
					},
				},
			})
		case "/patch/v2/endfield_1_7_2_1_6_4.zip.001":
			patchPartsFetched.Add(1)
			_, _ = w.Write(part1)
		case "/patch/v2/endfield_1_7_2_1_6_4.zip.002":
			patchPartsFetched.Add(1)
			_, _ = w.Write(part2)
		case "/sentinel/full_62gb.zip.001":
			fullPackRequested.Store(true)
			t.Errorf("full 62GB pkg.packs URL must NEVER be requested when v2 delta patch is available!")
			http.Error(w, "sentinel hit", http.StatusInternalServerError)
		case "/sentinel/full_files/game_files":
			filePathRequested.Store(true)
			t.Errorf("pkg.file_path must NEVER be requested when v2 delta patch is available!")
			http.Error(w, "sentinel hit", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	// Seed existing 1.6.4 game directory with encrypted config.ini, base VFS file, unchanged file, and deprecated file.
	encCfg, err := endfield.EncryptHypergryphData([]byte("version=1.6.4\nchannel=1\n"))
	if err != nil {
		t.Fatalf("encrypt config.ini: %v", err)
	}
	gameDir := seedGameDir(t, encCfg)
	cacheDir := t.TempDir()

	seedFile := func(rel string, data []byte) {
		p := filepath.Join(gameDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	seedFile("Endfield_Data/StreamingAssets/VFS/0CE8FA57/old_164.chk", oldBaseChk)
	seedFile("Endfield_Data/StreamingAssets/VFS/A63D7E6A/unchanged.chk", unchangedBytes)
	seedFile("Endfield_Data/deprecated_1.6.4.bin", []byte("obsolete-1.6.4-file"))

	var patchRunnerCalls atomic.Int32
	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
		PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error {
			patchRunnerCalls.Add(1)
			gotOld, err := os.ReadFile(oldPath)
			if err != nil || !bytes.Equal(gotOld, oldBaseChk) {
				return fmt.Errorf("unexpected oldPath content: err=%v got=%q", err, string(gotOld))
			}
			gotDiff, err := os.ReadFile(diffFile)
			if err != nil || !bytes.Equal(gotDiff, diffBytes) {
				return fmt.Errorf("unexpected diffFile content: err=%v got=%q", err, string(gotDiff))
			}
			return os.WriteFile(outPath, newPatchedChk, 0o644)
		},
	}

	if err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{MaxConcurrency: 2}, nil); err != nil {
		t.Fatalf("UpdateGame v2 delta patch failed: %v", err)
	}

	if fullPackRequested.Load() {
		t.Fatalf("full 62GB pkg.packs was requested")
	}
	if filePathRequested.Load() {
		t.Fatalf("pkg.file_path was requested")
	}
	if patchPartsFetched.Load() != 2 {
		t.Fatalf("expected 2 patch parts downloaded, got %d", patchPartsFetched.Load())
	}
	if patchRunnerCalls.Load() != 1 {
		t.Fatalf("expected PatchRunner to be invoked once, got %d", patchRunnerCalls.Load())
	}

	// Verify static + local_path + patched + unchanged files.
	assertFile := func(rel string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(gameDir, filepath.FromSlash(rel)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("file %q mismatch: err=%v got=%q want=%q", rel, err, string(got), string(want))
		}
	}
	assertFile("Endfield.exe", newExeBytes)
	assertFile("Endfield_Data/new_static.txt", newStaticBytes)
	assertFile("Endfield_Data/StreamingAssets/VFS/F84BF5E6/F84BF5E6.blc", newBlcBytes)
	assertFile("Endfield_Data/StreamingAssets/VFS/0CE8FA57/new_172.chk", newPatchedChk)
	assertFile("Endfield_Data/StreamingAssets/VFS/A63D7E6A/unchanged.chk", unchangedBytes)

	// Verify deprecated files were deleted.
	for _, delRel := range []string{
		"Endfield_Data/deprecated_1.6.4.bin",
		"Endfield_Data/StreamingAssets/VFS/0CE8FA57/old_164.chk",
	} {
		if _, err := os.Stat(filepath.Join(gameDir, filepath.FromSlash(delRel))); !os.IsNotExist(err) {
			t.Fatalf("expected deprecated file %q to be deleted, stat err=%v", delRel, err)
		}
	}

	// Verify encrypted config.ini was updated atomically to 1.7.2 while keeping AES encryption & channel=1.
	if v := endfield.ReadLocalVersion(gameDir); v != "1.7.2" {
		t.Fatalf("ReadLocalVersion after v2 delta = %q, want 1.7.2", v)
	}
	rawCfg, err := os.ReadFile(filepath.Join(gameDir, endfield.ConfigFileName))
	if err != nil {
		t.Fatalf("read config.ini: %v", err)
	}
	decCfg, err := endfield.DecryptHypergryphData(rawCfg)
	if err != nil {
		t.Fatalf("config.ini must remain AES-256-CBC encrypted: %v", err)
	}
	if !strings.Contains(string(decCfg), "version=1.7.2") || !strings.Contains(string(decCfg), "channel=1") {
		t.Fatalf("unexpected decrypted config.ini: %q", string(decCfg))
	}

	// Verify temp patch dirs were cleaned up cleanly.
	if _, err := os.Stat(filepath.Join(cacheDir, "endfield-patch")); !os.IsNotExist(err) {
		t.Fatalf("expected <cacheDir>/endfield-patch to be removed after update, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, ".aether-stage")); !os.IsNotExist(err) {
		t.Fatalf("expected <gameDir>/.aether-stage to be removed after update, stat err=%v", err)
	}
}

func TestUpdateGame_V2DeltaPatch_MD5MismatchAbortsBeforeCommit(t *testing.T) {
	const cdKey = "TestKeyMismatchSafety123456"

	origExe := []byte("original-1.6.4-exe-must-stay-100-percent-untouched")
	oldBaseChk := []byte("original-1.6.4-base-vfs-chunk")
	expectedPatchedChk := []byte("expected-good-patched-output-md5")
	corruptPatchedChk := []byte("corrupted-hpatchz-output-wrong-md5")
	diffBytes := []byte("diff-bytes")

	patchManifestJSON, _ := json.Marshal(map[string]any{
		"version":       "1.7.2",
		"vfs_base_path": "",
		"files": []map[string]any{
			{
				"name":     "Endfield_Data/StreamingAssets/VFS/0CE8FA57/chunk.chk",
				"md5":      md5Hex(expectedPatchedChk),
				"size":     len(expectedPatchedChk),
				"diffType": 1,
				"patch": []map[string]any{
					{
						"base_file": "Endfield_Data/StreamingAssets/VFS/0CE8FA57/chunk.chk",
						"base_md5":  md5Hex(oldBaseChk),
						"patch":     "diff_1.7.2_1.6.4/chunk.chk_patch",
					},
				},
			},
		},
	})

	patchZip := buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
		"Endfield.exe":                   []byte("new-exe-must-NOT-be-committed"),
		"diff_1.7.2_1.6.4/chunk.chk_patch": diffBytes,
		"patch.json":                     patchManifestJSON,
		"delete_files.txt":               []byte("Endfield_Data/keep_me_on_failure.bin\n"),
	})

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.7.2",
							"patch": map[string]any{
								"cd_key": cdKey,
								"patches": []map[string]any{
									{
										"url":          srvURL + "/patch/delta.zip.001",
										"md5":          md5Hex(patchZip),
										"package_size": strconv.Itoa(len(patchZip)),
									},
								},
							},
						},
					},
				},
			})
		case "/patch/delta.zip.001":
			_, _ = w.Write(patchZip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gameDir, endfield.ExeName), origExe, 0o644); err != nil {
		t.Fatalf("write exe: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, endfield.ConfigFileName), []byte("[General]\nversion=1.6.4\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	chunkPath := filepath.Join(gameDir, "Endfield_Data", "StreamingAssets", "VFS", "0CE8FA57", "chunk.chk")
	if err := os.MkdirAll(filepath.Dir(chunkPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(chunkPath, oldBaseChk, 0o644); err != nil {
		t.Fatalf("write chunk: %v", err)
	}
	keepPath := filepath.Join(gameDir, "Endfield_Data", "keep_me_on_failure.bin")
	if err := os.WriteFile(keepPath, []byte("still-here"), 0o644); err != nil {
		t.Fatalf("write keep file: %v", err)
	}

	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
		PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error {
			// Intentionally produce corrupt output whose MD5 mismatches patch.json.
			return os.WriteFile(outPath, corruptPatchedChk, 0o644)
		},
	}

	err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 1}, nil)
	if err == nil {
		t.Fatalf("expected MD5 mismatch error on patched output, got nil")
	}
	if !strings.Contains(err.Error(), endfield.OfficialLauncherFallbackHint) {
		t.Fatalf("expected fallback hint in error, got: %v", err)
	}

	// Verify ALL original files remain 100% untouched (abort happened strictly before commit!).
	gotExe, _ := os.ReadFile(filepath.Join(gameDir, endfield.ExeName))
	if !bytes.Equal(gotExe, origExe) {
		t.Fatalf("Endfield.exe was mutated despite patch MD5 failure!")
	}
	gotChunk, _ := os.ReadFile(chunkPath)
	if !bytes.Equal(gotChunk, oldBaseChk) {
		t.Fatalf("base VFS chunk was mutated despite patch MD5 failure!")
	}
	if _, statErr := os.Stat(keepPath); statErr != nil {
		t.Fatalf("deprecated file was deleted despite patch MD5 failure: %v", statErr)
	}
	if v := endfield.ReadLocalVersion(gameDir); v != "1.6.4" {
		t.Fatalf("version mutated on failed patch: got %q, want 1.6.4", v)
	}
	if _, statErr := os.Stat(filepath.Join(gameDir, ".aether-stage")); !os.IsNotExist(statErr) {
		t.Fatalf("staging dir .aether-stage was not cleaned up after failure")
	}
}

func TestUpdateGame_V2DeltaPatch_RemoteManifestFallbackAndDeleteTraversalGuard(t *testing.T) {
	const cdKey = "RemoteManifestKey12345"

	t.Run("RemotePatchJSONFallback", func(t *testing.T) {
		newBlc := []byte("remote-manifest-blc-bytes")
		patchManifestJSON, _ := json.Marshal(map[string]any{
			"version":       "1.7.2",
			"vfs_base_path": "Endfield_Data/StreamingAssets/VFS",
			"files": []map[string]any{
				{
					"name":       "F84BF5E6/F84BF5E6.blc",
					"md5":        md5Hex(newBlc),
					"size":       len(newBlc),
					"diffType":   2,
					"local_path": "vfs_files/files/F84BF5E6.blc",
				},
			},
		})
		// Omit local patch.json from the zip so updater fetches v2_patch_info_url + verifies MD5!
		patchZip := buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
			"vfs_files/files/F84BF5E6.blc": newBlc,
		})

		var (
			srvURL        string
			remoteFetched atomic.Bool
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case endfield.CNBatchProxyPath:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"proxy_rsps": []map[string]any{
						{
							"kind": "get_latest_game",
							"get_latest_game_rsp": map[string]any{
								"action":  1,
								"version": "1.7.2",
								"patch": map[string]any{
									"cd_key":             cdKey,
									"v2_patch_info_url":  srvURL + "/v2/patch.json",
									"v2_patch_info_size": strconv.Itoa(len(patchManifestJSON)),
									"v2_patch_info_md5":  md5Hex(patchManifestJSON),
									"patches": []map[string]any{
										{
											"url":          srvURL + "/v2/delta.zip.001",
											"md5":          md5Hex(patchZip),
											"package_size": strconv.Itoa(len(patchZip)),
										},
									},
								},
							},
						},
					},
				})
			case "/v2/delta.zip.001":
				_, _ = w.Write(patchZip)
			case "/v2/patch.json":
				remoteFetched.Store(true)
				_, _ = w.Write(patchManifestJSON)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		srvURL = srv.URL

		gameDir := seedGameDir(t, []byte("[General]\nversion=1.6.4\n"))
		client := &endfield.UpdaterClient{
			BaseURL:     srv.URL,
			HTTPClient:  srv.Client(),
			PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error { return nil },
		}

		if err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 1}, nil); err != nil {
			t.Fatalf("remote patch.json fallback failed: %v", err)
		}
		if !remoteFetched.Load() {
			t.Fatalf("expected remote v2_patch_info_url to be fetched")
		}
		got, err := os.ReadFile(filepath.Join(gameDir, "Endfield_Data", "StreamingAssets", "VFS", "F84BF5E6", "F84BF5E6.blc"))
		if err != nil || !bytes.Equal(got, newBlc) {
			t.Fatalf("vfs_base_path + local_path file mismatch: err=%v got=%q", err, string(got))
		}
		if v := endfield.ReadLocalVersion(gameDir); v != "1.7.2" {
			t.Fatalf("version = %q, want 1.7.2", v)
		}
	})

	t.Run("DeleteFilesTraversalGuard", func(t *testing.T) {
		patchZip := buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
			"Endfield.exe":     []byte("new-exe-must-not-commit"),
			"delete_files.txt": []byte("../outside_precious.txt\n"),
		})
		var srvURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case endfield.CNBatchProxyPath:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"proxy_rsps": []map[string]any{
						{
							"kind": "get_latest_game",
							"get_latest_game_rsp": map[string]any{
								"action":  1,
								"version": "1.7.2",
								"patch": map[string]any{
									"cd_key": cdKey,
									"patches": []map[string]any{
										{
											"url":          srvURL + "/v2/delta.zip.001",
											"md5":          md5Hex(patchZip),
											"package_size": strconv.Itoa(len(patchZip)),
										},
									},
								},
							},
						},
					},
				})
			case "/v2/delta.zip.001":
				_, _ = w.Write(patchZip)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		srvURL = srv.URL

		parent := t.TempDir()
		outsidePath := filepath.Join(parent, "outside_precious.txt")
		if err := os.WriteFile(outsidePath, []byte("precious"), 0o644); err != nil {
			t.Fatalf("write outside file: %v", err)
		}
		gameDir := filepath.Join(parent, "game")
		if err := os.MkdirAll(gameDir, 0o755); err != nil {
			t.Fatalf("mkdir game: %v", err)
		}
		origExe := []byte("orig-exe")
		_ = os.WriteFile(filepath.Join(gameDir, endfield.ExeName), origExe, 0o644)
		_ = os.WriteFile(filepath.Join(gameDir, endfield.ConfigFileName), []byte("[General]\nversion=1.6.4\n"), 0o644)

		client := &endfield.UpdaterClient{
			BaseURL:     srv.URL,
			HTTPClient:  srv.Client(),
			PatchRunner: func(ctx context.Context, oldPath, diffFile, outPath string) error { return nil },
		}

		if err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 1}, nil); err == nil {
			t.Fatalf("expected delete_files.txt traversal error, got nil")
		}
		if _, err := os.Stat(outsidePath); err != nil {
			t.Fatalf("outside_precious.txt was deleted or damaged: %v", err)
		}
		gotExe, _ := os.ReadFile(filepath.Join(gameDir, endfield.ExeName))
		if !bytes.Equal(gotExe, origExe) {
			t.Fatalf("Endfield.exe was modified despite delete_files.txt traversal rejection")
		}
	})
}

func TestUpdateGame_NonPatchPriorityPrefersFilePathOverPacks(t *testing.T) {
	unchangedBytes := []byte("unchanged-file-stays-cached-locally")
	changedNewBytes := []byte("changed-file-downloaded-via-file-path")

	manifestJSONL := strings.Join([]string{
		fmt.Sprintf(`{"path":"Endfield_Data/unchanged.bin","md5":"%s","size":%d}`, md5Hex(unchangedBytes), len(unchangedBytes)),
		fmt.Sprintf(`{"path":"Endfield_Data/changed.bin","md5":"%s","size":%d}`, md5Hex(changedNewBytes), len(changedNewBytes)),
	}, "\n") + "\n"
	encManifest, err := endfield.EncryptHypergryphData([]byte(manifestJSONL))
	if err != nil {
		t.Fatalf("encrypt manifest: %v", err)
	}

	var (
		srvURL            string
		packsRequested    atomic.Bool
		unchangedFetched  atomic.Bool
		changedFetched    atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.7.2",
							"patch":   nil,
							"pkg": map[string]any{
								"file_path":      srvURL + "/cdn/files",
								"game_files_md5": md5Hex(encManifest),
								"packs": []map[string]any{
									{
										"url":          srvURL + "/cdn/full_62gb.zip.001",
										"md5":          "00000000000000000000000000000000",
										"package_size": "66679370000",
									},
								},
							},
						},
					},
				},
			})
		case "/cdn/files/game_files":
			_, _ = w.Write(encManifest)
		case "/cdn/files/Endfield_Data/unchanged.bin":
			unchangedFetched.Store(true)
			_, _ = w.Write(unchangedBytes)
		case "/cdn/files/Endfield_Data/changed.bin":
			changedFetched.Add(1)
			_, _ = w.Write(changedNewBytes)
		case "/cdn/full_62gb.zip.001":
			packsRequested.Store(true)
			t.Errorf("pkg.packs must NOT be requested when pkg.file_path is available!")
			http.Error(w, "packs sentinel hit", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := seedGameDir(t, []byte("[General]\nversion=1.5.0\n"))
	dataDir := filepath.Join(gameDir, "Endfield_Data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "unchanged.bin"), unchangedBytes, 0o644); err != nil {
		t.Fatalf("write unchanged: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "changed.bin"), []byte("old-1.5.0-content"), 0o644); err != nil {
		t.Fatalf("write changed: %v", err)
	}

	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	if err := client.UpdateGame(context.Background(), gameDir, t.TempDir(), downloader.Options{MaxConcurrency: 2}, nil); err != nil {
		t.Fatalf("UpdateGame non-patch file_path priority failed: %v", err)
	}

	if packsRequested.Load() {
		t.Fatalf("pkg.packs was requested instead of pkg.file_path")
	}
	if unchangedFetched.Load() {
		t.Fatalf("unchanged.bin should not be downloaded when local MD5 matches")
	}
	if changedFetched.Load() != 1 {
		t.Fatalf("expected changed.bin to be downloaded once, got %d", changedFetched.Load())
	}
	gotChanged, err := os.ReadFile(filepath.Join(dataDir, "changed.bin"))
	if err != nil || !bytes.Equal(gotChanged, changedNewBytes) {
		t.Fatalf("changed.bin not updated: err=%v got=%q", err, string(gotChanged))
	}
	if v := endfield.ReadLocalVersion(gameDir); v != "1.7.2" {
		t.Fatalf("version = %q, want 1.7.2", v)
	}
}

func TestOpenArchiveFile_WinZipAESVariantsAndValidation(t *testing.T) {
	const password = "WinZipAES-Test-Password!#2026"
	payload := bytes.Repeat([]byte("Arknights:Endfield-AES-CTR-LE-counter-block-test-0123456789!"), 128)

	cases := []struct {
		name      string
		aeVersion uint16
		strength  byte
		method    uint16
		data      []byte
	}{
		{name: "AES256_AE1_Store", aeVersion: 1, strength: 3, method: zip.Store, data: payload},
		{name: "AES256_AE1_Deflate", aeVersion: 1, strength: 3, method: zip.Deflate, data: payload},
		{name: "AES256_AE2_Store", aeVersion: 2, strength: 3, method: zip.Store, data: payload},
		{name: "AES256_AE2_Deflate", aeVersion: 2, strength: 3, method: zip.Deflate, data: payload},
		{name: "AES128_AE1_Deflate", aeVersion: 1, strength: 1, method: zip.Deflate, data: payload},
		{name: "AES128_AE2_Store", aeVersion: 2, strength: 1, method: zip.Store, data: payload},
		{name: "AES192_AE2_Deflate", aeVersion: 2, strength: 2, method: zip.Deflate, data: payload},
		{name: "AES256_AE2_EmptyStore", aeVersion: 2, strength: 3, method: zip.Store, data: nil},
		{name: "AES256_AE1_EmptyDeflate", aeVersion: 1, strength: 3, method: zip.Deflate, data: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			testWinZipAESEncryptEntry(t, zw, "entry.bin", tc.data, password, tc.aeVersion, tc.strength, tc.method)
			if err := zw.Close(); err != nil {
				t.Fatalf("zw.Close: %v", err)
			}

			zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			if err != nil {
				t.Fatalf("zip.NewReader: %v", err)
			}
			rc, err := endfield.OpenArchiveFile(zr.File[0], password)
			if err != nil {
				t.Fatalf("OpenArchiveFile: %v", err)
			}
			// Read with odd small buffer size to exercise keystream offset across block boundaries.
			var out bytes.Buffer
			smallBuf := make([]byte, 13)
			for {
				n, rerr := rc.Read(smallBuf)
				if n > 0 {
					out.Write(smallBuf[:n])
				}
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					_ = rc.Close()
					t.Fatalf("Read failed: %v", rerr)
				}
			}
			if err := rc.Close(); err != nil {
				t.Fatalf("Close failed: %v", err)
			}
			if !bytes.Equal(out.Bytes(), tc.data) {
				t.Fatalf("decrypted mismatch: got %d bytes, want %d bytes", out.Len(), len(tc.data))
			}

			// Wrong password must fail.
			if rcWrong, werr := endfield.OpenArchiveFile(zr.File[0], password+"-wrong"); werr == nil {
				_, rerr := io.ReadAll(rcWrong)
				_ = rcWrong.Close()
				if rerr == nil {
					t.Fatalf("expected error with wrong password, got nil")
				}
			}

			// Empty password must fail.
			if _, eerr := endfield.OpenArchiveFile(zr.File[0], ""); eerr == nil {
				t.Fatalf("expected error with empty password, got nil")
			}
		})
	}

	// Unencrypted entry should work cleanly, while unencrypted entries carrying AES metadata must be rejected.
	t.Run("UnencryptedAndInconsistentMetadata", func(t *testing.T) {
		raw := buildMockZipBytes(t, map[string][]byte{"plain.txt": []byte("hello world")})
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("zip.NewReader: %v", err)
		}
		rc, err := endfield.OpenArchiveFile(zr.File[0], "")
		if err != nil {
			t.Fatalf("OpenArchiveFile(unencrypted): %v", err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || string(got) != "hello world" {
			t.Fatalf("unencrypted read mismatch: err=%v got=%q", err, string(got))
		}

		// Craft an unencrypted entry with Method=99 and 0x9901 extra field: must be rejected.
		var extra [11]byte
		binary.LittleEndian.PutUint16(extra[0:2], 0x9901)
		binary.LittleEndian.PutUint16(extra[2:4], 7)
		binary.LittleEndian.PutUint16(extra[4:6], 2)
		extra[6], extra[7], extra[8] = 'A', 'E', 3
		binary.LittleEndian.PutUint16(extra[9:11], zip.Store)

		var badBuf bytes.Buffer
		zw := zip.NewWriter(&badBuf)
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name:               "inconsistent.bin",
			Flags:              0, // unencrypted
			Method:             99,
			Extra:              extra[:],
			CompressedSize64:   4,
			UncompressedSize64: 4,
		})
		if err != nil {
			t.Fatalf("CreateRaw: %v", err)
		}
		_, _ = w.Write([]byte("abcd"))
		if err := zw.Close(); err != nil {
			t.Fatalf("zw.Close: %v", err)
		}
		badZR, err := zip.NewReader(bytes.NewReader(badBuf.Bytes()), int64(badBuf.Len()))
		if err != nil {
			t.Fatalf("zip.NewReader(bad): %v", err)
		}
		if _, err := endfield.OpenArchiveFile(badZR.File[0], password); err == nil {
			t.Fatalf("expected error for unencrypted entry with AES metadata, got nil")
		}
	})
}

func TestOpenArchiveFile_TamperedCiphertextAndAuthTag(t *testing.T) {
	const password = "TamperDetectionKey-2026"
	payload := bytes.Repeat([]byte("IntegrityCheckPayload-WinZip-HMAC-SHA1-80!"), 64)

	for _, method := range []uint16{zip.Store, zip.Deflate} {
		methodName := "Store"
		if method == zip.Deflate {
			methodName = "Deflate"
		}
		t.Run(methodName, func(t *testing.T) {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			testWinZipAESEncryptEntry(t, zw, "secret.dat", payload, password, 2, 3, method)
			if err := zw.Close(); err != nil {
				t.Fatalf("zw.Close: %v", err)
			}
			orig := buf.Bytes()

			zr, err := zip.NewReader(bytes.NewReader(orig), int64(len(orig)))
			if err != nil {
				t.Fatalf("zip.NewReader: %v", err)
			}
			dataOff, err := zr.File[0].DataOffset()
			if err != nil {
				t.Fatalf("DataOffset: %v", err)
			}
			compSize := int64(zr.File[0].CompressedSize64)

			// 1. Tamper 1 byte inside ciphertext (after 16B salt + 2B pwVerify).
			tamperedCipher := append([]byte(nil), orig...)
			tamperedCipher[dataOff+16+2+5] ^= 0x01
			zr1, err := zip.NewReader(bytes.NewReader(tamperedCipher), int64(len(tamperedCipher)))
			if err != nil {
				t.Fatalf("zip.NewReader(tamperedCipher): %v", err)
			}
			rc1, err := endfield.OpenArchiveFile(zr1.File[0], password)
			if err != nil {
				t.Fatalf("OpenArchiveFile(tamperedCipher) unexpected open err: %v", err)
			}
			_, readErr := io.ReadAll(rc1)
			_ = rc1.Close()
			if readErr == nil {
				t.Fatalf("expected HMAC/decompression error for tampered ciphertext, got nil")
			}

			// 2. Tamper 1 byte inside the trailing 10-byte HMAC auth tag.
			tamperedTag := append([]byte(nil), orig...)
			tamperedTag[dataOff+compSize-1] ^= 0x80
			zr2, err := zip.NewReader(bytes.NewReader(tamperedTag), int64(len(tamperedTag)))
			if err != nil {
				t.Fatalf("zip.NewReader(tamperedTag): %v", err)
			}
			rc2, err := endfield.OpenArchiveFile(zr2.File[0], password)
			if err != nil {
				t.Fatalf("OpenArchiveFile(tamperedTag) unexpected open err: %v", err)
			}
			_, tagErr := io.ReadAll(rc2)
			_ = rc2.Close()
			if tagErr == nil {
				t.Fatalf("expected HMAC auth tag mismatch error, got nil")
			}
		})
	}
}

func TestOpenArchiveFile_LegacyZipCrypto(t *testing.T) {
	const password = "LegacyZipCryptoPassword123!"
	payload := bytes.Repeat([]byte("PKWARE-Traditional-ZipCrypto-Test-Vector-"), 40)

	cases := []struct {
		name               string
		method             uint16
		useDataDescriptor  bool
	}{
		{name: "Store_CRCCheck", method: zip.Store, useDataDescriptor: false},
		{name: "Deflate_CRCCheck", method: zip.Deflate, useDataDescriptor: false},
		{name: "Deflate_ModTimeCheck", method: zip.Deflate, useDataDescriptor: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			testZipCryptoEncryptEntry(t, zw, "legacy.dat", payload, password, tc.method, tc.useDataDescriptor)
			if err := zw.Close(); err != nil {
				t.Fatalf("zw.Close: %v", err)
			}

			zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			if err != nil {
				t.Fatalf("zip.NewReader: %v", err)
			}
			rc, err := endfield.OpenArchiveFile(zr.File[0], password)
			if err != nil {
				t.Fatalf("OpenArchiveFile(ZipCrypto): %v", err)
			}
			got, err := io.ReadAll(rc)
			closeErr := rc.Close()
			if err != nil || closeErr != nil {
				t.Fatalf("read/close ZipCrypto failed: read=%v close=%v", err, closeErr)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("ZipCrypto payload mismatch: got %d bytes, want %d bytes", len(got), len(payload))
			}

			// Wrong password must fail either at header check or CRC/flate check.
			if rcBad, berr := endfield.OpenArchiveFile(zr.File[0], "wrong-password-xyz"); berr == nil {
				_, rerr := io.ReadAll(rcBad)
				_ = rcBad.Close()
				if rerr == nil {
					t.Fatalf("expected ZipCrypto error with wrong password, got nil")
				}
			}
		})
	}
}

type sparseTailReaderAt struct {
	prefixLen int64
	tail      []byte
}

func (s *sparseTailReaderAt) Size() int64 {
	return s.prefixLen + int64(len(s.tail))
}

func (s *sparseTailReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset %d", off)
	}
	total := s.Size()
	if off >= total {
		return 0, io.EOF
	}
	n := len(p)
	var err error
	if off+int64(n) > total {
		n = int(total - off)
		err = io.EOF
	}
	// Fill prefix region [0, prefixLen) with zeros without allocating 4 GiB.
	written := 0
	if off < s.prefixLen {
		zeroEnd := s.prefixLen - off
		if zeroEnd > int64(n) {
			zeroEnd = int64(n)
		}
		clear(p[:zeroEnd])
		written = int(zeroEnd)
		off += zeroEnd
	}
	if written < n {
		tailOff := off - s.prefixLen
		copied := copy(p[written:n], s.tail[tailOff:])
		written += copied
	}
	return written, err
}

func TestOpenArchiveFile_ZIP64Beyond4GiB(t *testing.T) {
	const (
		// Exact >4 GiB local header offset where yeka/zip failed on Endfield's 6.9 GB split patch.
		entryOffset int64 = 4_651_455_339
		password          = "test-zip-password-0123456789abcd"
	)

	storePayload := bytes.Repeat([]byte("ZIP64-AES256-Store-Entry-Beyond-4GiB-Offset!"), 256)
	deflatePayload := bytes.Repeat([]byte("ZIP64-AES256-Deflate-Entry-Beyond-4GiB-Offset-Endfield-VFS-Chunk!"), 512)

	var tailBuf bytes.Buffer
	zw := zip.NewWriter(&tailBuf)
	zw.SetOffset(entryOffset)
	testWinZipAESEncryptEntry(t, zw, "vfs_files/files/Endfield_Data/StreamingAssets/VFS/775A31D1/033CCE71F231BD7DC5CADD95C96B688D.chk", deflatePayload, password, 2, 3, zip.Deflate)
	testWinZipAESEncryptEntry(t, zw, "vfs_files/files/Endfield_Data/StreamingAssets/VFS/775A31D1/stored_over_4gib.chk", storePayload, password, 1, 3, zip.Store)
	if err := zw.Close(); err != nil {
		t.Fatalf("zw.Close: %v", err)
	}

	sparse := &sparseTailReaderAt{
		prefixLen: entryOffset,
		tail:      tailBuf.Bytes(),
	}
	if sparse.Size() <= 1<<32 {
		t.Fatalf("expected virtual archive size > 4 GiB, got %d", sparse.Size())
	}

	zr, err := zip.NewReader(sparse, sparse.Size())
	if err != nil {
		t.Fatalf("zip.NewReader(>4GiB ZIP64): %v", err)
	}
	if len(zr.File) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(zr.File))
	}

	wants := [][]byte{deflatePayload, storePayload}
	for i, f := range zr.File {
		dataOff, err := f.DataOffset()
		if err != nil {
			t.Fatalf("entry[%d] DataOffset: %v", i, err)
		}
		if dataOff <= entryOffset {
			t.Fatalf("entry[%d] expected DataOffset > %d, got %d", i, entryOffset, dataOff)
		}
		rc, err := endfield.OpenArchiveFile(f, password)
		if err != nil {
			t.Fatalf("entry[%d] OpenArchiveFile failed at offset %d: %v", i, dataOff, err)
		}
		got, readErr := io.ReadAll(rc)
		closeErr := rc.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("entry[%d] read/close failed: read=%v close=%v", i, readErr, closeErr)
		}
		if !bytes.Equal(got, wants[i]) {
			t.Fatalf("entry[%d] decrypted mismatch: got %d bytes, want %d bytes", i, len(got), len(wants[i]))
		}
	}
}

func TestUpdateGame_V2DeltaPatch_CachedPartsVerifyAndStageProgress(t *testing.T) {
	const cdKey = "CachedProgressKey123456"

	newExe := []byte("endfield-1.7.2-exe-cached-patch")
	newStatic := bytes.Repeat([]byte("static-payload-for-staging-progress-"), 1024)
	encryptedPatchZip := buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
		"Endfield.exe":                 newExe,
		"Endfield_Data/new_static.txt": newStatic,
	})
	splitAt := len(encryptedPatchZip) / 2
	part1 := encryptedPatchZip[:splitAt]
	part2 := encryptedPatchZip[splitAt:]

	var (
		srvURL            string
		downloadRequested atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case endfield.CNBatchProxyPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxy_rsps": []map[string]any{
					{
						"kind": "get_latest_game",
						"get_latest_game_rsp": map[string]any{
							"action":  1,
							"version": "1.7.2",
							"patch": map[string]any{
								"cd_key": cdKey,
								"patches": []map[string]any{
									{
										"url":          srvURL + "/patch/v2/endfield_1_7_2_1_6_4.zip.001",
										"md5":          md5Hex(part1),
										"package_size": strconv.Itoa(len(part1)),
									},
									{
										"url":          srvURL + "/patch/v2/endfield_1_7_2_1_6_4.zip.002",
										"md5":          md5Hex(part2),
										"package_size": strconv.Itoa(len(part2)),
									},
								},
							},
						},
					},
				},
			})
		case "/patch/v2/endfield_1_7_2_1_6_4.zip.001", "/patch/v2/endfield_1_7_2_1_6_4.zip.002":
			downloadRequested.Store(true)
			http.Error(w, "cached split part should not be re-downloaded", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	gameDir := seedGameDir(t, []byte("[General]\nversion=1.6.4\n"))
	cacheDir := t.TempDir()
	downloadsDir := filepath.Join(cacheDir, "endfield-patch", "downloads")
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		t.Fatalf("mkdir downloads: %v", err)
	}
	if err := os.WriteFile(filepath.Join(downloadsDir, "endfield_1_7_2_1_6_4.zip.001"), part1, 0o644); err != nil {
		t.Fatalf("write part1: %v", err)
	}
	if err := os.WriteFile(filepath.Join(downloadsDir, "endfield_1_7_2_1_6_4.zip.002"), part2, 0o644); err != nil {
		t.Fatalf("write part2: %v", err)
	}

	var (
		mu     sync.Mutex
		events []model.TaskProgress
	)
	client := &endfield.UpdaterClient{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}
	err := client.UpdateGame(context.Background(), gameDir, cacheDir, downloader.Options{MaxConcurrency: 2}, func(p model.TaskProgress) {
		mu.Lock()
		events = append(events, p)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("UpdateGame with cached patch parts failed: %v", err)
	}
	if downloadRequested.Load() {
		t.Fatalf("cached verified patch parts must not be re-downloaded")
	}

	firstVerifyIdx := -1
	firstExtractIdx := -1
	sawVerifyPositiveBytes := false
	sawExtractPositiveBytes := false
	sawStagePositiveBytes := false
	expectedTotalPartBytes := int64(len(part1) + len(part2))
	for i, ev := range events {
		switch ev.Stage {
		case "verifying":
			if firstVerifyIdx == -1 {
				firstVerifyIdx = i
			}
			if ev.DownloadedBytes > 0 && ev.TotalBytes == expectedTotalPartBytes && ev.TotalFiles == 2 {
				sawVerifyPositiveBytes = true
			}
		case "extracting":
			if firstExtractIdx == -1 {
				firstExtractIdx = i
			}
			if ev.DownloadedBytes > 0 {
				sawExtractPositiveBytes = true
			}
		case "staging":
			if ev.DownloadedBytes > 0 && ev.TotalFiles == 2 {
				sawStagePositiveBytes = true
			}
		}
	}

	if firstVerifyIdx == -1 || !sawVerifyPositiveBytes {
		t.Fatalf("expected verifying progress events with DownloadedBytes > 0 and TotalBytes=%d, events=%+v", expectedTotalPartBytes, events)
	}
	if firstExtractIdx == -1 || firstVerifyIdx > firstExtractIdx {
		t.Fatalf("expected verifying (idx=%d) before extracting (idx=%d)", firstVerifyIdx, firstExtractIdx)
	}
	if !sawExtractPositiveBytes {
		t.Fatalf("expected extracting progress events with DownloadedBytes > 0")
	}
	if !sawStagePositiveBytes {
		t.Fatalf("expected staging progress events with DownloadedBytes > 0 and TotalFiles=2")
	}

	gotExe, err := os.ReadFile(filepath.Join(gameDir, endfield.ExeName))
	if err != nil || !bytes.Equal(gotExe, newExe) {
		t.Fatalf("Endfield.exe mismatch: err=%v got=%q", err, string(gotExe))
	}
	gotStatic, err := os.ReadFile(filepath.Join(gameDir, "Endfield_Data", "new_static.txt"))
	if err != nil || !bytes.Equal(gotStatic, newStatic) {
		t.Fatalf("new_static.txt mismatch: err=%v len=%d want=%d", err, len(gotStatic), len(newStatic))
	}
	if v := endfield.ReadLocalVersion(gameDir); v != "1.7.2" {
		t.Fatalf("ReadLocalVersion = %q, want 1.7.2", v)
	}
}

func TestExtractPasswordZipPacks_ProgressAdvances(t *testing.T) {
	const cdKey = "ExtractProgressKey9876"

	bigPayload := bytes.Repeat([]byte("chunked-extract-progress-payload-"), 12*1024) // ~396 KB (> 256 KB buffer)
	smallPayload := []byte("small-trailing-entry")
	archive := buildEncryptedZipBytes(t, cdKey, testEncWinZipAES256, map[string][]byte{
		"a_large.bin": bigPayload,
		"b_small.bin": smallPayload,
	})

	tmp := t.TempDir()
	splitAt := len(archive) / 2
	p1 := filepath.Join(tmp, "patch.zip.001")
	p2 := filepath.Join(tmp, "patch.zip.002")
	if err := os.WriteFile(p1, archive[:splitAt], 0o644); err != nil {
		t.Fatalf("write p1: %v", err)
	}
	if err := os.WriteFile(p2, archive[splitAt:], 0o644); err != nil {
		t.Fatalf("write p2: %v", err)
	}

	destDir := filepath.Join(tmp, "out")
	var events []model.TaskProgress
	err := endfield.ExtractPasswordZipPacks(context.Background(), []string{p1, p2}, destDir, cdKey, func(p model.TaskProgress) {
		events = append(events, p)
	})
	if err != nil {
		t.Fatalf("ExtractPasswordZipPacks failed: %v", err)
	}

	wantTotal := int64(len(bigPayload) + len(smallPayload))
	if len(events) < 3 {
		t.Fatalf("expected at least 3 extracting progress events, got %d", len(events))
	}
	var prevBytes int64
	for i, ev := range events {
		if ev.Stage != "extracting" {
			t.Fatalf("event[%d].Stage = %q, want extracting", i, ev.Stage)
		}
		if ev.TotalBytes != wantTotal {
			t.Fatalf("event[%d].TotalBytes = %d, want %d", i, ev.TotalBytes, wantTotal)
		}
		if ev.DownloadedBytes < prevBytes {
			t.Fatalf("event[%d].DownloadedBytes went backwards: %d < %d", i, ev.DownloadedBytes, prevBytes)
		}
		prevBytes = ev.DownloadedBytes
	}
	last := events[len(events)-1]
	if last.DownloadedBytes != wantTotal || last.CompletedFiles != 2 || last.TotalFiles != 2 {
		t.Fatalf("unexpected final extracting progress event: %+v (wantTotal=%d)", last, wantTotal)
	}

	gotBig, err := os.ReadFile(filepath.Join(destDir, "a_large.bin"))
	if err != nil || !bytes.Equal(gotBig, bigPayload) {
		t.Fatalf("a_large.bin mismatch: err=%v len=%d want=%d", err, len(gotBig), len(bigPayload))
	}
	gotSmall, err := os.ReadFile(filepath.Join(destDir, "b_small.bin"))
	if err != nil || !bytes.Equal(gotSmall, smallPayload) {
		t.Fatalf("b_small.bin mismatch: err=%v got=%q", err, string(gotSmall))
	}
}
