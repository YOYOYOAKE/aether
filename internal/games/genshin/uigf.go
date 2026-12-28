package genshin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// UIGFVersion is the UIGF standard version emitted on export.
	UIGFVersion = "v4.2"
	// UIGFExportApp is the application name recorded in UIGF info.
	UIGFExportApp = "Aether"
	// UIGFExportAppVersion is the application version recorded in UIGF info.
	UIGFExportAppVersion = "0.1.0"
)

// Record represents a single Genshin Impact wish record aligned with UIGF v4.2 hk4e[].list[].
type Record struct {
	UIGFGachaType string `json:"uigf_gacha_type"`
	GachaType     string `json:"gacha_type"`
	ItemID        string `json:"item_id"`
	Count         string `json:"count"`
	Time          string `json:"time"`
	Name          string `json:"name"`
	ItemType      string `json:"item_type"`
	RankType      string `json:"rank_type"`
	ID            string `json:"id"`
}

// UIGFInfo stores UIGF v4.2 document metadata.
type UIGFInfo struct {
	ExportTimestamp  int64  `json:"export_timestamp"`
	ExportApp        string `json:"export_app"`
	ExportAppVersion string `json:"export_app_version"`
	Version          string `json:"version"`
}

// UnmarshalJSON accepts both integer and string representations for export_timestamp
// per UIGF v4.2 JSON Schema (oneOf: [string, integer]).
func (info *UIGFInfo) UnmarshalJSON(data []byte) error {
	type wireInfo struct {
		ExportTimestamp  json.RawMessage `json:"export_timestamp"`
		ExportApp        string          `json:"export_app"`
		ExportAppVersion string          `json:"export_app_version"`
		Version          string          `json:"version"`
	}
	var w wireInfo
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	ts, err := parseFlexibleInt64(w.ExportTimestamp)
	if err != nil {
		return fmt.Errorf("invalid uigf export_timestamp: %w", err)
	}
	info.ExportTimestamp = ts
	info.ExportApp = strings.TrimSpace(w.ExportApp)
	info.ExportAppVersion = strings.TrimSpace(w.ExportAppVersion)
	info.Version = strings.TrimSpace(w.Version)
	return nil
}

// UIGFHK4EAccount represents a single Genshin Impact account entry in UIGF v4.2.
type UIGFHK4EAccount struct {
	UID      string   `json:"uid"`
	Timezone int      `json:"timezone"`
	Lang     string   `json:"lang,omitempty"`
	List     []Record `json:"list"`
}

// UnmarshalJSON accepts both string and integer representations for uid
// per UIGF v4.2 JSON Schema (oneOf: [string, integer]).
func (acc *UIGFHK4EAccount) UnmarshalJSON(data []byte) error {
	type wireAccount struct {
		UID      json.RawMessage `json:"uid"`
		Timezone int             `json:"timezone"`
		Lang     string          `json:"lang,omitempty"`
		List     []Record        `json:"list"`
	}
	var w wireAccount
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	uid, err := parseFlexibleString(w.UID)
	if err != nil {
		return fmt.Errorf("invalid uigf hk4e uid: %w", err)
	}
	acc.UID = strings.TrimSpace(uid)
	acc.Timezone = w.Timezone
	acc.Lang = strings.TrimSpace(w.Lang)
	acc.List = w.List
	return nil
}

// UIGFDocument represents a UIGF v4.2 root document for Genshin Impact (hk4e).
type UIGFDocument struct {
	Info UIGFInfo          `json:"info"`
	HK4E []UIGFHK4EAccount `json:"hk4e"`
}

// NormalizeUIGFGachaType maps raw miHoYo gacha_type to its UIGF shared-pity pool key.
// Character Event Wish-2 ("400") shares pity with Character Event Wish ("301").
func NormalizeUIGFGachaType(gachaType string) string {
	gt := strings.TrimSpace(gachaType)
	if gt == "400" {
		return "301"
	}
	return gt
}

// normalizeRecord ensures required UIGF fields are normalized in-place.
func normalizeRecord(r Record) Record {
	r.ID = strings.TrimSpace(r.ID)
	r.GachaType = strings.TrimSpace(r.GachaType)
	r.UIGFGachaType = strings.TrimSpace(r.UIGFGachaType)
	if r.UIGFGachaType == "" {
		r.UIGFGachaType = NormalizeUIGFGachaType(r.GachaType)
	} else {
		r.UIGFGachaType = NormalizeUIGFGachaType(r.UIGFGachaType)
	}
	if r.GachaType == "" {
		r.GachaType = r.UIGFGachaType
	}
	r.Count = strings.TrimSpace(r.Count)
	if r.Count == "" {
		r.Count = "1"
	}
	r.Time = strings.TrimSpace(r.Time)
	r.Name = strings.TrimSpace(r.Name)
	r.ItemType = strings.TrimSpace(r.ItemType)
	r.RankType = strings.TrimSpace(r.RankType)
	r.ItemID = strings.TrimSpace(r.ItemID)
	return r
}

// compareRecordID compares two wish record IDs numerically when both are pure ASCII digits,
// falling back to lexicographical comparison otherwise.
func compareRecordID(a, b string) int {
	if isASCIIUint(a) && isASCIIUint(b) {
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

// MergeRecords merges incoming wish records into existing records.
// It deduplicates by ID and sorts ascending by numeric ID (with lexicographical fallback).
//
// When existing is already sorted & deduplicated and every newly added record has ID > maxExistingID,
// needsRewrite is false and appended contains the exact newly added records in ascending ID order
// so callers can perform an O(new) append via gachastore.AppendJSONL.
//
// When historical/out-of-order records are inserted (or existing itself needed deduplication/sorting),
// needsRewrite is true and appended is nil, signaling callers to rewrite merged via gachastore.WriteJSONLAtomic.
func MergeRecords(existing, incoming []Record) (merged []Record, appended []Record, needsRewrite bool) {
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	cleanExisting := make([]Record, 0, len(existing))
	existingUnordered := false
	maxExistingID := ""

	for _, raw := range existing {
		r := normalizeRecord(raw)
		if r.ID == "" {
			existingUnordered = true
			continue
		}
		if _, dup := seen[r.ID]; dup {
			existingUnordered = true
			continue
		}
		seen[r.ID] = struct{}{}
		if len(cleanExisting) > 0 && compareRecordID(cleanExisting[len(cleanExisting)-1].ID, r.ID) >= 0 {
			existingUnordered = true
		}
		if maxExistingID == "" || compareRecordID(r.ID, maxExistingID) > 0 {
			maxExistingID = r.ID
		}
		cleanExisting = append(cleanExisting, r)
	}

	var newRecords []Record
	for _, raw := range incoming {
		r := normalizeRecord(raw)
		if r.ID == "" {
			continue
		}
		if _, dup := seen[r.ID]; dup {
			continue
		}
		seen[r.ID] = struct{}{}
		newRecords = append(newRecords, r)
	}

	sort.Slice(newRecords, func(i, j int) bool {
		return compareRecordID(newRecords[i].ID, newRecords[j].ID) < 0
	})

	if len(newRecords) == 0 {
		if !existingUnordered {
			return cleanExisting, nil, false
		}
		sort.Slice(cleanExisting, func(i, j int) bool {
			return compareRecordID(cleanExisting[i].ID, cleanExisting[j].ID) < 0
		})
		return cleanExisting, nil, true
	}

	if !existingUnordered && (maxExistingID == "" || compareRecordID(newRecords[0].ID, maxExistingID) > 0) {
		merged = make([]Record, 0, len(cleanExisting)+len(newRecords))
		merged = append(merged, cleanExisting...)
		merged = append(merged, newRecords...)
		return merged, newRecords, false
	}

	merged = make([]Record, 0, len(cleanExisting)+len(newRecords))
	merged = append(merged, cleanExisting...)
	merged = append(merged, newRecords...)
	sort.Slice(merged, func(i, j int) bool {
		return compareRecordID(merged[i].ID, merged[j].ID) < 0
	})
	return merged, nil, true
}

// ParseUIGF parses and validates a UIGF v4.x JSON document containing Genshin Impact (hk4e) accounts.
func ParseUIGF(data []byte) (UIGFDocument, error) {
	trimmed := bytes.TrimPrefix(bytes.TrimSpace(data), []byte("\xEF\xBB\xBF"))
	if len(trimmed) == 0 {
		return UIGFDocument{}, fmt.Errorf("UIGF 文件内容为空")
	}

	var doc UIGFDocument
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return UIGFDocument{}, fmt.Errorf("解析 UIGF JSON 失败: %w", err)
	}

	ver := strings.ToLower(strings.TrimSpace(doc.Info.Version))
	if !strings.HasPrefix(ver, "v4.") {
		return UIGFDocument{}, fmt.Errorf("不支持的 UIGF 版本 %q（仅支持 UIGF v4.x 格式）", doc.Info.Version)
	}
	if len(doc.HK4E) == 0 {
		return UIGFDocument{}, fmt.Errorf("UIGF 文件中未包含原神 (hk4e) 抽卡记录")
	}

	for i := range doc.HK4E {
		acc := &doc.HK4E[i]
		acc.UID = strings.TrimSpace(acc.UID)
		if acc.UID == "" {
			return UIGFDocument{}, fmt.Errorf("UIGF hk4e[%d] 缺少有效的 uid", i)
		}
		if acc.List == nil {
			acc.List = []Record{}
		}
		for j := range acc.List {
			rec := normalizeRecord(acc.List[j])
			if rec.ID == "" {
				return UIGFDocument{}, fmt.Errorf("UIGF hk4e[%d].list[%d] 缺少记录 id", i, j)
			}
			acc.List[j] = rec
		}
	}

	return doc, nil
}

// BuildUIGF builds a formatted UIGF v4.2 JSON document for the given Genshin Impact accounts.
func BuildUIGF(accounts []UIGFHK4EAccount) ([]byte, error) {
	outAccounts := make([]UIGFHK4EAccount, len(accounts))
	for i, acc := range accounts {
		list := make([]Record, len(acc.List))
		for j, rec := range acc.List {
			list[j] = normalizeRecord(rec)
		}
		lang := strings.TrimSpace(acc.Lang)
		if lang == "" {
			lang = "zh-cn"
		}
		outAccounts[i] = UIGFHK4EAccount{
			UID:      strings.TrimSpace(acc.UID),
			Timezone: acc.Timezone,
			Lang:     lang,
			List:     list,
		}
	}

	doc := UIGFDocument{
		Info: UIGFInfo{
			ExportTimestamp:  time.Now().Unix(),
			ExportApp:        UIGFExportApp,
			ExportAppVersion: UIGFExportAppVersion,
			Version:          UIGFVersion,
		},
		HK4E: outAccounts,
	}

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化 UIGF v4.2 文档失败: %w", err)
	}
	return append(raw, '\n'), nil
}

func parseFlexibleInt64(raw json.RawMessage) (int64, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return 0, err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, nil
		}
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return v, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(f), nil
		}
		return 0, fmt.Errorf("cannot parse %q as int64", s)
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err == nil {
		return v, nil
	}
	var f float64
	if err := json.Unmarshal(trimmed, &f); err == nil {
		return int64(f), nil
	}
	return 0, fmt.Errorf("unexpected value %s", string(trimmed))
}

func parseFlexibleString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", err
		}
		return s, nil
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&n); err == nil {
		return n.String(), nil
	}
	return "", fmt.Errorf("unexpected value %s", string(trimmed))
}
