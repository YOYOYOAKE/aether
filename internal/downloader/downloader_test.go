package downloader

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func md5Hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestDownloadFileAndVerifyHashes(t *testing.T) {
	payload := bytes.Repeat([]byte("aether-download-test-payload-"), 1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "sub", "file.bin")
	err := DownloadFile(context.Background(), FileTask{
		URL:            srv.URL,
		DestPath:       dest,
		ExpectedSize:   int64(len(payload)),
		ExpectedMD5:    md5Hex(payload),
		ExpectedSHA256: sha256Hex(payload),
	}, Options{}, nil)
	if err != nil {
		t.Fatalf("DownloadFile: %v", err)
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded bytes mismatch: got %d, want %d", len(got), len(payload))
	}
	if _, err := os.Stat(dest + ".aether.part"); !os.IsNotExist(err) {
		t.Fatalf("expected no leftover .part file")
	}
}

func TestDownloadFileResumePartialContent(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 2048)
	var sawRange atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rh := r.Header.Get("Range")
		if strings.HasPrefix(rh, "bytes=") {
			sawRange.Store(true)
			startStr := strings.TrimSuffix(strings.TrimPrefix(rh, "bytes="), "-")
			start, err := strconv.Atoi(startStr)
			if err != nil || start < 0 || start >= len(payload) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[start:])
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "resumed.bin")
	part := dest + ".aether.part"
	if err := os.WriteFile(part, payload[:1000], 0o644); err != nil {
		t.Fatalf("WriteFile part: %v", err)
	}

	err := DownloadFile(context.Background(), FileTask{
		URL:          srv.URL,
		DestPath:     dest,
		ExpectedSize: int64(len(payload)),
		ExpectedMD5:  md5Hex(payload),
	}, Options{}, nil)
	if err != nil {
		t.Fatalf("DownloadFile resume: %v", err)
	}
	if !sawRange.Load() {
		t.Fatalf("expected server to receive Range header")
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("resumed content mismatch")
	}
}

func TestDownloadFileServerIgnoresRangeRestartsCleanly(t *testing.T) {
	payload := bytes.Repeat([]byte("FULL-RESTART-"), 512)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Deliberately ignore Range header and return 200 OK with full payload.
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "full.bin")
	part := dest + ".aether.part"
	if err := os.WriteFile(part, payload[:300], 0o644); err != nil {
		t.Fatalf("WriteFile part: %v", err)
	}

	err := DownloadFile(context.Background(), FileTask{
		URL:          srv.URL,
		DestPath:     dest,
		ExpectedSize: int64(len(payload)),
		ExpectedMD5:  md5Hex(payload),
	}, Options{}, nil)
	if err != nil {
		t.Fatalf("DownloadFile full restart: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("expected exact payload without duplicate bytes, got %d want %d", len(got), len(payload))
	}
}

func TestDownloadFileHashMismatchPreservesExistingDest(t *testing.T) {
	existing := []byte("known-good-existing-file")
	badPayload := []byte("corrupted-download-bytes")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(badPayload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "important.bin")
	if err := os.WriteFile(dest, existing, 0o644); err != nil {
		t.Fatalf("WriteFile existing: %v", err)
	}

	err := DownloadFile(context.Background(), FileTask{
		URL:         srv.URL,
		DestPath:    dest,
		ExpectedMD5: md5Hex(existing), // mismatches badPayload
	}, Options{}, nil)
	if err == nil {
		t.Fatalf("expected integrity check failure error")
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile dest: %v", err)
	}
	if !bytes.Equal(got, existing) {
		t.Fatalf("existing file was overwritten! got %q, want %q", string(got), string(existing))
	}
	if _, err := os.Stat(dest + ".aether.part"); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt .part file to be removed")
	}
}

func TestDownloadFileSpeedLimitThrottles(t *testing.T) {
	// 160 KB payload with 128 KB/s limit -> burst is 128 KB, remaining 32 KB should take ~250ms.
	payload := bytes.Repeat([]byte("S"), 160*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "throttled.bin")
	start := time.Now()
	err := DownloadFile(context.Background(), FileTask{
		URL:          srv.URL,
		DestPath:     dest,
		ExpectedSize: int64(len(payload)),
	}, Options{
		SpeedLimitKBps: 128,
	}, nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DownloadFile throttled: %v", err)
	}
	if elapsed < 150*time.Millisecond {
		t.Fatalf("expected throttling delay >= 150ms, finished in %v", elapsed)
	}
}

func TestDownloadFileContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		chunk := bytes.Repeat([]byte("X"), 1024)
		for i := 0; i < 1000; i++ {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			_, _ = w.Write(chunk)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "canceled.bin")
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()

	err := DownloadFile(ctx, FileTask{
		URL:      srv.URL,
		DestPath: dest,
	}, Options{}, nil)
	if err == nil {
		t.Fatalf("expected context cancellation error")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("expected canceled download not to produce final dest file")
	}
}

func TestDownloadBatchConcurrentProgress(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"/a.bin": bytes.Repeat([]byte("A"), 16*1024),
		"/b.bin": bytes.Repeat([]byte("B"), 24*1024),
		"/c.bin": bytes.Repeat([]byte("C"), 8*1024),
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	var tasks []FileTask
	var wantTotal int64
	for path, data := range files {
		wantTotal += int64(len(data))
		tasks = append(tasks, FileTask{
			URL:          srv.URL + path,
			DestPath:     filepath.Join(dir, strings.TrimPrefix(path, "/")),
			ExpectedSize: int64(len(data)),
			ExpectedMD5:  md5Hex(data),
			RelName:      strings.TrimPrefix(path, "/"),
		})
	}

	var last Progress
	err := DownloadBatch(context.Background(), tasks, Options{
		MaxConcurrency: 3,
	}, func(p Progress) {
		last = p
	})
	if err != nil {
		t.Fatalf("DownloadBatch: %v", err)
	}
	if last.CompletedFiles != len(tasks) || last.TotalFiles != len(tasks) {
		t.Fatalf("unexpected progress counts: %+v", last)
	}
	if last.DownloadedBytes != wantTotal || last.TotalBytes != wantTotal {
		t.Fatalf("unexpected progress bytes: %+v (want %d)", last, wantTotal)
	}
}

func TestDownloadFile_IgnoresShortClientTimeout(t *testing.T) {
	const chunks = 10
	chunk := bytes.Repeat([]byte("chunk-data-"), 256)
	payload := bytes.Repeat(chunk, chunks)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		for i := 0; i < chunks; i++ {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			_, _ = w.Write(chunk)
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer srv.Close()

	callerClient := &http.Client{
		Timeout:   50 * time.Millisecond,
		Transport: srv.Client().Transport,
	}

	dest := filepath.Join(t.TempDir(), "slow-stream.bin")
	err := DownloadFile(context.Background(), FileTask{
		URL:          srv.URL,
		DestPath:     dest,
		ExpectedSize: int64(len(payload)),
		ExpectedMD5:  md5Hex(payload),
	}, Options{
		HTTPClient: callerClient,
		MaxRetries: 1,
	}, nil)
	if err != nil {
		t.Fatalf("DownloadFile failed under short Client.Timeout: %v", err)
	}
	if callerClient.Timeout != 50*time.Millisecond {
		t.Fatalf("caller HTTPClient.Timeout was mutated: got %v, want 50ms", callerClient.Timeout)
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded bytes mismatch: got %d, want %d", len(got), len(payload))
	}

	// Verify a canceled context still aborts promptly even with Timeout: 0.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	cancelDest := filepath.Join(t.TempDir(), "canceled-stream.bin")
	start := time.Now()
	err = DownloadFile(ctx, FileTask{
		URL:      srv.URL,
		DestPath: cancelDest,
	}, Options{
		HTTPClient: callerClient,
		MaxRetries: 1,
	}, nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected context cancellation error")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("canceled download did not abort promptly: %v", elapsed)
	}
	if _, err := os.Stat(cancelDest); !os.IsNotExist(err) {
		t.Fatalf("expected canceled download not to produce final dest file")
	}
}
