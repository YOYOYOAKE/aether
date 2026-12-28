package gachastore

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type testRecord struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Rank string `json:"rank"`
}

func TestReadJSONLMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gacha", "missing.jsonl")
	items, err := ReadJSONL[testRecord](path)
	if err != nil {
		t.Fatalf("ReadJSONL missing file error: %v", err)
	}
	if items != nil {
		t.Fatalf("expected nil slice for missing file, got %+v", items)
	}
}

func TestAppendAndReadJSONL(t *testing.T) {
	dataDir := t.TempDir()
	path := FilePath(dataDir, "genshin", "100000001")

	if err := AppendJSONL[testRecord](path, nil); err != nil {
		t.Fatalf("AppendJSONL empty slice error: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected empty append not to create file, stat err = %v", err)
	}

	batch1 := []testRecord{
		{ID: "1", Name: "A", Rank: "3"},
		{ID: "2", Name: "B", Rank: "4"},
	}
	batch2 := []testRecord{
		{ID: "3", Name: "C", Rank: "5"},
	}

	if err := AppendJSONL(path, batch1); err != nil {
		t.Fatalf("AppendJSONL batch1: %v", err)
	}
	if err := AppendJSONL(path, batch2); err != nil {
		t.Fatalf("AppendJSONL batch2: %v", err)
	}

	got, err := ReadJSONL[testRecord](path)
	if err != nil {
		t.Fatalf("ReadJSONL: %v", err)
	}
	want := append(batch1, batch2...)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadJSONL = %+v, want %+v", got, want)
	}
}

func TestReadJSONLSkipsEmptyAndCorruptLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupt.jsonl")
	content := "{\"id\":\"1\",\"name\":\"A\",\"rank\":\"3\"}\n\n   \n{\"id\":\"2\",\"name\":\"B\",\"rank\":\"5\"}\n{\"id\":\"3\",\"name\":\"trunc"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := ReadJSONL[testRecord](path)
	if err != nil {
		t.Fatalf("ReadJSONL: %v", err)
	}
	want := []testRecord{
		{ID: "1", Name: "A", Rank: "3"},
		{ID: "2", Name: "B", Rank: "5"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadJSONL = %+v, want %+v", got, want)
	}
}

func TestWriteJSONLAtomic(t *testing.T) {
	dataDir := t.TempDir()
	path := FilePath(dataDir, "endfield", "200001")

	initial := []testRecord{{ID: "10", Name: "Old", Rank: "4"}}
	if err := WriteJSONLAtomic(path, initial); err != nil {
		t.Fatalf("WriteJSONLAtomic initial: %v", err)
	}

	replacement := []testRecord{
		{ID: "1", Name: "New1", Rank: "5"},
		{ID: "2", Name: "New2", Rank: "6"},
	}
	if err := WriteJSONLAtomic(path, replacement); err != nil {
		t.Fatalf("WriteJSONLAtomic replacement: %v", err)
	}

	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no leftover .tmp file, stat err = %v", err)
	}

	got, err := ReadJSONL[testRecord](path)
	if err != nil {
		t.Fatalf("ReadJSONL: %v", err)
	}
	if !reflect.DeepEqual(got, replacement) {
		t.Fatalf("ReadJSONL = %+v, want %+v", got, replacement)
	}
}

func TestMetaLoadSaveAndUpsert(t *testing.T) {
	dataDir := t.TempDir()

	meta, err := LoadMeta(dataDir)
	if err != nil {
		t.Fatalf("LoadMeta missing: %v", err)
	}
	if meta.SchemaVersion != CurrentMetaSchemaVersion || meta.Games == nil {
		t.Fatalf("unexpected default meta: %+v", meta)
	}

	if err := UpsertUIDMeta(dataDir, "genshin", UIDMeta{UID: "100000002", Timezone: 8, Lang: "zh-cn", UpdatedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatalf("UpsertUIDMeta 1: %v", err)
	}
	if err := UpsertUIDMeta(dataDir, "genshin", UIDMeta{UID: "100000001", Timezone: 8, Lang: "zh-cn", UpdatedAt: "2026-01-01T00:01:00Z"}); err != nil {
		t.Fatalf("UpsertUIDMeta 2: %v", err)
	}
	if err := UpsertUIDMeta(dataDir, "genshin", UIDMeta{UID: "100000002", Timezone: 8, Lang: "zh-cn", UpdatedAt: "2026-01-02T00:00:00Z"}); err != nil {
		t.Fatalf("UpsertUIDMeta update: %v", err)
	}

	if _, err := os.Stat(MetaPath(dataDir) + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected no leftover meta.json.tmp, stat err = %v", err)
	}

	loaded, err := LoadMeta(dataDir)
	if err != nil {
		t.Fatalf("LoadMeta after upsert: %v", err)
	}
	list := loaded.Games["genshin"]
	if len(list) != 2 {
		t.Fatalf("len(genshin UIDs) = %d, want 2", len(list))
	}
	if list[0].UID != "100000001" || list[1].UID != "100000002" {
		t.Fatalf("expected sorted UIDs, got %+v", list)
	}
	if list[1].UpdatedAt != "2026-01-02T00:00:00Z" {
		t.Fatalf("expected updated timestamp, got %q", list[1].UpdatedAt)
	}
}
