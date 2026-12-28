package downloader

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxConcurrency = 4
	defaultMaxRetries     = 3
	copyChunkSize         = 32 * 1024
)

// Options configures concurrent download behavior, retries, and rate limiting.
type Options struct {
	MaxConcurrency int          // default 4
	SpeedLimitKBps int          // 0 = unlimited (shared token bucket across goroutines)
	MaxRetries     int          // default 3
	HTTPClient     *http.Client // optional
	StagingDir     string       // optional directory for .part files; if empty uses DestPath + ".aether.part"
}

// FileTask describes a single file download and its integrity expectations.
type FileTask struct {
	URL            string
	DestPath       string
	ExpectedSize   int64  // optional (> 0 verified)
	ExpectedMD5    string // optional lowercase hex
	ExpectedSHA256 string // optional lowercase hex
	RelName        string // human-readable file name for progress
}

// Progress reports aggregate progress for a batch download.
type Progress struct {
	CurrentFile      string
	CompletedFiles   int
	TotalFiles       int
	DownloadedBytes  int64
	TotalBytes       int64
	SpeedBytesPerSec int64
}

// HashFileMD5 computes the lowercase hex MD5 digest and byte size of path.
func HashFileMD5(path string) (string, int64, error) {
	return hashFile(path, md5.New())
}

// HashFileSHA256 computes the lowercase hex SHA-256 digest and byte size of path.
func HashFileSHA256(path string) (string, int64, error) {
	return hashFile(path, sha256.New())
}

func hashFile(path string, h hash.Hash) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	n, err := io.Copy(h, f)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// VerifyFile checks whether path exists and matches the optional size, MD5, and SHA-256 expectations.
// Missing file returns (false, nil).
func VerifyFile(path string, expectedSize int64, expectedMD5, expectedSHA256 string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if info.IsDir() {
		return false, fmt.Errorf("%s is a directory", path)
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return false, nil
	}
	if expectedMD5 != "" {
		got, _, err := HashFileMD5(path)
		if err != nil {
			return false, err
		}
		if !strings.EqualFold(got, strings.TrimSpace(expectedMD5)) {
			return false, nil
		}
	}
	if expectedSHA256 != "" {
		got, _, err := HashFileSHA256(path)
		if err != nil {
			return false, err
		}
		if !strings.EqualFold(got, strings.TrimSpace(expectedSHA256)) {
			return false, nil
		}
	}
	return true, nil
}

// DownloadFile downloads a single FileTask with HTTP Range resume, retries, optional rate limiting,
// and atomic rename only after integrity verification succeeds.
func DownloadFile(ctx context.Context, task FileTask, opts Options, onBytes func(delta int64)) error {
	var limiter *rateLimiter
	if opts.SpeedLimitKBps > 0 {
		limiter = newRateLimiter(int64(opts.SpeedLimitKBps) * 1024)
	}
	return downloadFileWithLimiter(ctx, task, opts, limiter, onBytes)
}

// DownloadBatch executes tasks concurrently using a shared token-bucket rate limiter.
func DownloadBatch(ctx context.Context, tasks []FileTask, opts Options, onProgress func(Progress)) error {
	if len(tasks) == 0 {
		return nil
	}

	maxConc := opts.MaxConcurrency
	if maxConc <= 0 {
		maxConc = defaultMaxConcurrency
	}
	if maxConc > len(tasks) {
		maxConc = len(tasks)
	}

	var totalBytes int64
	for _, t := range tasks {
		if t.ExpectedSize > 0 {
			totalBytes += t.ExpectedSize
		}
	}

	var limiter *rateLimiter
	if opts.SpeedLimitKBps > 0 {
		limiter = newRateLimiter(int64(opts.SpeedLimitKBps) * 1024)
	}

	opts.HTTPClient = streamingHTTPClient(opts.HTTPClient)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		downloaded atomic.Int64
		completed  atomic.Int64
		currentMu  sync.Mutex
		current    string
		progMu     sync.Mutex
		lastReport time.Time
		lastBytes  int64
		lastSpeed  int64
	)

	emit := func(force bool, file string) {
		if onProgress == nil {
			return
		}
		progMu.Lock()
		defer progMu.Unlock()

		now := time.Now()
		if !force && !lastReport.IsZero() && now.Sub(lastReport) < 100*time.Millisecond {
			return
		}
		dl := downloaded.Load()
		if !lastReport.IsZero() {
			dt := now.Sub(lastReport).Seconds()
			if dt > 0 {
				delta := dl - lastBytes
				if delta >= 0 {
					lastSpeed = int64(float64(delta) / dt)
				}
			}
		}
		lastReport = now
		lastBytes = dl

		if file == "" {
			currentMu.Lock()
			file = current
			currentMu.Unlock()
		}

		onProgress(Progress{
			CurrentFile:      file,
			CompletedFiles:   int(completed.Load()),
			TotalFiles:       len(tasks),
			DownloadedBytes:  dl,
			TotalBytes:       totalBytes,
			SpeedBytesPerSec: lastSpeed,
		})
	}

	taskCh := make(chan FileTask, len(tasks))
	for _, t := range tasks {
		taskCh <- t
	}
	close(taskCh)

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)

	for i := 0; i < maxConc; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range taskCh {
				if ctx.Err() != nil {
					errOnce.Do(func() { firstErr = ctx.Err() })
					return
				}
				name := task.RelName
				if name == "" {
					name = filepath.Base(task.DestPath)
				}
				currentMu.Lock()
				current = name
				currentMu.Unlock()

				err := downloadFileWithLimiter(ctx, task, opts, limiter, func(delta int64) {
					downloaded.Add(delta)
					emit(false, name)
				})
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				completed.Add(1)
				emit(true, name)
			}
		}()
	}

	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	emit(true, "")
	return nil
}

func partFilePath(task FileTask, stagingDir string) string {
	if stagingDir == "" {
		return task.DestPath + ".aether.part"
	}
	sum := sha256.Sum256([]byte(task.DestPath))
	prefix := hex.EncodeToString(sum[:8])
	return filepath.Join(stagingDir, prefix+"_"+filepath.Base(task.DestPath)+".aether.part")
}

func defaultDownloadTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
	}
}

func streamingHTTPClient(base *http.Client) *http.Client {
	if base == nil {
		return &http.Client{
			Timeout:   0,
			Transport: defaultDownloadTransport(),
		}
	}
	copied := *base
	copied.Timeout = 0
	if copied.Transport == nil {
		copied.Transport = defaultDownloadTransport()
	}
	return &copied
}

func downloadFileWithLimiter(ctx context.Context, task FileTask, opts Options, limiter *rateLimiter, onBytes func(delta int64)) error {
	if task.URL == "" {
		return fmt.Errorf("download url is empty")
	}
	if task.DestPath == "" {
		return fmt.Errorf("download destination path is empty")
	}

	client := streamingHTTPClient(opts.HTTPClient)
	maxRetries := opts.MaxRetries
	if maxRetries <= 0 {
		maxRetries = defaultMaxRetries
	}

	partPath := partFilePath(task, opts.StagingDir)
	if err := os.MkdirAll(filepath.Dir(partPath), 0o755); err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(task.DestPath), 0o755); err != nil {
		return fmt.Errorf("create destination dir: %w", err)
	}

	// If existing .part file already matches expected size and hashes, finalize immediately.
	if info, err := os.Stat(partPath); err == nil && !info.IsDir() {
		if task.ExpectedSize > 0 && info.Size() == task.ExpectedSize {
			if ok, verr := VerifyFile(partPath, task.ExpectedSize, task.ExpectedMD5, task.ExpectedSHA256); verr == nil && ok {
				return finalizePartFile(partPath, task.DestPath)
			}
			_ = os.Remove(partPath)
		}
	}

	retried416 := false
	var lastErr error

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		var offset int64
		if info, err := os.Stat(partPath); err == nil && !info.IsDir() {
			offset = info.Size()
			if task.ExpectedSize > 0 && offset > task.ExpectedSize {
				_ = os.Remove(partPath)
				offset = 0
			}
		}

		err, retryable, handled416 := doSingleDownloadAttempt(ctx, client, task, partPath, offset, limiter, onBytes)
		if err == nil {
			ok, verr := VerifyFile(partPath, task.ExpectedSize, task.ExpectedMD5, task.ExpectedSHA256)
			if verr != nil {
				_ = os.Remove(partPath)
				return fmt.Errorf("verify %s: %w", partPath, verr)
			}
			if !ok {
				_ = os.Remove(partPath)
				return fmt.Errorf("integrity check failed for %s", task.DestPath)
			}
			return finalizePartFile(partPath, task.DestPath)
		}

		if handled416 && !retried416 {
			retried416 = true
			attempt-- // Do not consume a normal retry for one-time 416 reset.
			continue
		}

		lastErr = err
		if !retryable || ctx.Err() != nil {
			return err
		}
		if attempt == maxRetries {
			break
		}

		backoff := time.Duration(100*(1<<attempt)) * time.Millisecond
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}

	return lastErr
}

func doSingleDownloadAttempt(
	ctx context.Context,
	client *http.Client,
	task FileTask,
	partPath string,
	offset int64,
	limiter *rateLimiter,
	onBytes func(delta int64),
) (err error, retryable bool, handled416 bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, task.URL, nil)
	if err != nil {
		return err, false, false
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	resp, err := client.Do(req)
	if err != nil {
		return err, ctx.Err() == nil, false
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusPartialContent:
		if offset <= 0 {
			return fmt.Errorf("unexpected 206 Partial Content without range request"), false, false
		}
	case http.StatusOK:
		// Server ignored Range header; restart cleanly from 0.
		offset = 0
	case http.StatusRequestedRangeNotSatisfiable:
		if ok, verr := VerifyFile(partPath, task.ExpectedSize, task.ExpectedMD5, task.ExpectedSHA256); verr == nil && ok {
			return nil, false, true
		}
		_ = os.Remove(partPath)
		return fmt.Errorf("HTTP 416 range not satisfiable for %s", task.URL), true, true
	case http.StatusTooManyRequests:
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status), true, false
	default:
		if resp.StatusCode >= 500 {
			return fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status), true, false
		}
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status), false, false
	}

	flags := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}

	f, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		return fmt.Errorf("open part file %s: %w", partPath, err), false, false
	}

	buf := make([]byte, copyChunkSize)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if limiter != nil {
				if lerr := limiter.wait(ctx, int64(n)); lerr != nil {
					_ = f.Close()
					return lerr, false, false
				}
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return fmt.Errorf("write part file %s: %w", partPath, werr), false, false
			}
			if onBytes != nil {
				onBytes(int64(n))
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			_ = f.Close()
			return rerr, ctx.Err() == nil, false
		}
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync part file %s: %w", partPath, err), false, false
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close part file %s: %w", partPath, err), false, false
	}
	return nil, false, false
}

func finalizePartFile(partPath, destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	if err := os.Rename(partPath, destPath); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", partPath, destPath, err)
	}
	return nil
}

// rateLimiter implements a thread-safe token bucket shared across concurrent workers.
type rateLimiter struct {
	mu          sync.Mutex
	bytesPerSec float64
	tokens      float64
	burst       float64
	last        time.Time
}

func newRateLimiter(bytesPerSec int64) *rateLimiter {
	bps := float64(bytesPerSec)
	burst := bps
	if burst < copyChunkSize {
		burst = copyChunkSize
	}
	return &rateLimiter{
		bytesPerSec: bps,
		tokens:      burst,
		burst:       burst,
		last:        time.Now(),
	}
}

func (r *rateLimiter) wait(ctx context.Context, n int64) error {
	if n <= 0 || r.bytesPerSec <= 0 {
		return nil
	}
	need := float64(n)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		r.mu.Lock()
		now := time.Now()
		elapsed := now.Sub(r.last).Seconds()
		if elapsed > 0 {
			r.tokens += elapsed * r.bytesPerSec
			if r.tokens > r.burst {
				r.tokens = r.burst
			}
			r.last = now
		}

		if r.tokens >= need {
			r.tokens -= need
			r.mu.Unlock()
			return nil
		}

		waitSec := (need - r.tokens) / r.bytesPerSec
		r.mu.Unlock()

		waitDur := time.Duration(waitSec * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		timer := time.NewTimer(waitDur)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}
