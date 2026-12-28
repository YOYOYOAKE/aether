package gachastore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// CurrentMetaSchemaVersion is the current meta.json schema version.
	CurrentMetaSchemaVersion = 1

	jsonlInitialBufSize = 64 * 1024
	jsonlMaxBufSize     = 4 * 1024 * 1024
)

// UIDMeta stores lightweight per-UID metadata for a game's local gacha history.
type UIDMeta struct {
	UID       string `json:"uid"`
	Timezone  int    `json:"timezone,omitempty"`
	Lang      string `json:"lang,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// MetaFile represents <dataDir>/gacha/meta.json.
type MetaFile struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Games         map[string][]UIDMeta `json:"games"`
}

// FilePath returns the JSONL file path for a specific game and UID.
func FilePath(dataDir, gameID, uid string) string {
	return filepath.Join(dataDir, "gacha", fmt.Sprintf("%s_%s.jsonl", gameID, uid))
}

// MetaPath returns the path to gacha metadata file meta.json.
func MetaPath(dataDir string) string {
	return filepath.Join(dataDir, "gacha", "meta.json")
}

// ReadJSONL reads all valid JSONL records from path.
// A missing file returns (nil, nil).
// Empty lines and corrupt/truncated lines are skipped gracefully without failing the whole file.
func ReadJSONL[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("open jsonl %s: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, jsonlInitialBufSize), jsonlMaxBufSize)

	var out []T
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var item T
		if err := json.Unmarshal(line, &item); err != nil {
			// Gracefully skip corrupt or truncated lines (e.g. interrupted trailing append).
			continue
		}
		out = append(out, item)
	}
	if err := scanner.Err(); err != nil {
		return out, fmt.Errorf("scan jsonl %s: %w", path, err)
	}
	return out, nil
}

// AppendJSONL appends items as compact single-line JSON records to path.
// If len(items) == 0, it is a no-op and returns nil.
func AppendJSONL[T any](path string, items []T) error {
	if len(items) == 0 {
		return nil
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create jsonl dir %s: %w", dir, err)
	}

	var buf bytes.Buffer
	for i, item := range items {
		raw, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("marshal jsonl item %d: %w", i, err)
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open jsonl %s for append: %w", path, err)
	}

	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		return fmt.Errorf("append jsonl %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync jsonl %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close jsonl %s: %w", path, err)
	}
	return nil
}

// WriteJSONLAtomic atomically rewrites path with items formatted as compact single-line JSONL.
func WriteJSONLAtomic[T any](path string, items []T) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create jsonl dir %s: %w", dir, err)
	}

	var buf bytes.Buffer
	for i, item := range items {
		raw, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("marshal jsonl item %d: %w", i, err)
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}

	return writeFileAtomic(path, buf.Bytes())
}

// LoadMeta reads <dataDir>/gacha/meta.json.
// If the file does not exist, an initialized empty MetaFile is returned.
func LoadMeta(dataDir string) (MetaFile, error) {
	path := MetaPath(dataDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MetaFile{
				SchemaVersion: CurrentMetaSchemaVersion,
				Games:         make(map[string][]UIDMeta),
			}, nil
		}
		return MetaFile{}, fmt.Errorf("read meta %s: %w", path, err)
	}

	var meta MetaFile
	if err := json.Unmarshal(data, &meta); err != nil {
		return MetaFile{}, fmt.Errorf("parse meta %s: %w", path, err)
	}
	if meta.SchemaVersion <= 0 {
		meta.SchemaVersion = CurrentMetaSchemaVersion
	}
	if meta.Games == nil {
		meta.Games = make(map[string][]UIDMeta)
	}
	return meta, nil
}

// SaveMeta atomically persists meta to <dataDir>/gacha/meta.json.
func SaveMeta(dataDir string, meta MetaFile) error {
	if meta.SchemaVersion <= 0 {
		meta.SchemaVersion = CurrentMetaSchemaVersion
	}
	if meta.Games == nil {
		meta.Games = make(map[string][]UIDMeta)
	}

	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal meta: %w", err)
	}
	data = append(data, '\n')

	return writeFileAtomic(MetaPath(dataDir), data)
}

// UpsertUIDMeta inserts or updates entry under gameID in meta.json, keeping UIDs sorted deterministically.
func UpsertUIDMeta(dataDir, gameID string, entry UIDMeta) error {
	entry.UID = strings.TrimSpace(entry.UID)
	if entry.UID == "" {
		return fmt.Errorf("uid is empty")
	}

	meta, err := LoadMeta(dataDir)
	if err != nil {
		return err
	}

	list := meta.Games[gameID]
	updated := false
	for i := range list {
		if list[i].UID == entry.UID {
			list[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		list = append(list, entry)
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].UID < list[j].UID
	})
	meta.Games[gameID] = list

	return SaveMeta(dataDir, meta)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}

	tmpPath := path + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open temp %s: %w", tmpPath, err)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temp %s: %w", tmpPath, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sync temp %s: %w", tmpPath, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp %s: %w", tmpPath, err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename temp %s -> %s: %w", tmpPath, path, err)
	}
	return nil
}
