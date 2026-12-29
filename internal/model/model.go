package model

import (
	"bufio"
	"os"
	"strings"
)

// Capabilities declares which optional features a game supports.
type Capabilities struct {
	Launch              bool   `json:"launch"`
	Gacha               bool   `json:"gacha"`
	GachaCredentialMode string `json:"gachaCredentialMode,omitempty"` // "webcache" | "memory_input"
	Updater             bool   `json:"updater"`
	FPSUnlock           bool     `json:"fpsUnlock"`
	RenderModes         []string `json:"renderModes,omitempty"`
}

// GameMeta describes static metadata and capabilities for a registered game.
type GameMeta struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	ExeName      string       `json:"exeName"`
	Order        int          `json:"order"`
	Capabilities Capabilities `json:"capabilities"`
}

// GameStatus describes the current local installation and runtime state of a game.
type GameStatus struct {
	GameID       string `json:"gameId"`
	Installed    bool   `json:"installed"`
	Running      bool   `json:"running"`
	GameDir      string `json:"gameDir"`
	ExePath      string `json:"exePath"`
	LauncherPath string `json:"launcherPath"`
	Version      string `json:"version"`
	Error        string `json:"error,omitempty"`
}

// DetectResult contains the outcome of probing the local machine for a game installation.
type DetectResult struct {
	GameID       string `json:"gameId"`
	Found        bool   `json:"found"`
	GameDir      string `json:"gameDir"`
	LauncherPath string `json:"launcherPath"`
	Source       string `json:"source,omitempty"`
}

// LaunchOptions controls how a game executable is started.
type LaunchOptions struct {
	GameID     string         `json:"gameId"`
	RunAsAdmin bool           `json:"runAsAdmin"`
	Borderless bool           `json:"borderless"`
	Width      int            `json:"width"`
	Height     int            `json:"height"`
	ExtraArgs  string         `json:"extraArgs"`
	Extra      map[string]any `json:"extra,omitempty"`
}

// HighlightItem represents a notable pull (e.g. 5-star or 6-star) in a gacha summary.
type HighlightItem struct {
	Name     string `json:"name"`
	Rank     int    `json:"rank"`
	Pity     int    `json:"pity"`
	Time     string `json:"time"`
	Pool     string `json:"pool,omitempty"`
	ItemType string `json:"itemType,omitempty"`
}

// PoolSummary summarizes pull statistics for a single gacha pool.
type PoolSummary struct {
	PoolKey       string          `json:"poolKey"`
	PoolName      string          `json:"poolName"`
	Total         int             `json:"total"`
	CurrentPity   int             `json:"currentPity"`
	MaxPity       int             `json:"maxPity"`
	FiveStarCount int             `json:"fiveStarCount"`
	AvgFiveStar   float64         `json:"avgFiveStar"`
	Items         []HighlightItem `json:"items"`
}

// GachaSummary summarizes gacha records across all pools for a game.
type GachaSummary struct {
	Game      string        `json:"game"`
	UID       string        `json:"uid"`
	UIDs      []string      `json:"uids"`
	Total     int           `json:"total"`
	UpdatedAt string        `json:"updatedAt"`
	Pools     []PoolSummary `json:"pools"`
}

// SyncProgress reports incremental progress during a gacha sync operation.
type SyncProgress struct {
	Game    string `json:"game"`
	Stage   string `json:"stage"`
	Pool    string `json:"pool"`
	Page    int    `json:"page"`
	Fetched int    `json:"fetched"`
	Message string `json:"message"`
	Done    bool   `json:"done"`
	Error   string `json:"error,omitempty"`
}

// VersionInfo reports local vs. remote game version state.
type VersionInfo struct {
	Game          string `json:"game"`
	LocalVersion  string `json:"localVersion"`
	RemoteVersion string `json:"remoteVersion"`
	Status        string `json:"status"` // "up_to_date" | "update_available" | "not_installed" | "error"
	FallbackHint  string `json:"fallbackHint,omitempty"`
	Error         string `json:"error,omitempty"`
}

// TaskProgress reports incremental progress during an update or verify/repair task.
type TaskProgress struct {
	Game             string  `json:"game"`
	Stage            string  `json:"stage"`
	CurrentFile      string  `json:"currentFile"`
	CompletedFiles   int     `json:"completedFiles"`
	TotalFiles       int     `json:"totalFiles"`
	DownloadedBytes  int64   `json:"downloadedBytes"`
	TotalBytes       int64   `json:"totalBytes"`
	SpeedBytesPerSec float64 `json:"speedBytesPerSec"`
	Done             bool    `json:"done"`
	Error            string  `json:"error,omitempty"`
}

// UninstallInfo reports installation metadata and uninstaller availability for a game.
type UninstallInfo struct {
	Game                   string `json:"game"`
	GameDir                string `json:"gameDir"`
	SizeBytes              int64  `json:"sizeBytes"`
	Running                bool   `json:"running"`
	HasOfficialUninstaller bool   `json:"hasOfficialUninstaller"`
	UninstallerPath        string `json:"uninstallerPath,omitempty"`
}

// SplitExtraArgs splits a command-line argument string into individual arguments,
// respecting single and double quotes.
func SplitExtraArgs(raw string) []string {
	var args []string
	var cur strings.Builder
	var quote rune
	inToken := false

	for _, r := range raw {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inToken = true
		case r == ' ' || r == '\t' || r == '\r' || r == '\n':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
}

// ParseINI parses simple INI content into section -> key -> value maps.
// Keys before any [section] header are stored under the empty section "".
// Keys and section names are lower-cased and trimmed.
func ParseINI(content string) map[string]map[string]string {
	sections := make(map[string]map[string]string)
	current := ""
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Strip UTF-8 BOM if present on the first line.
		line = strings.TrimPrefix(line, "\uFEFF")
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if _, ok := sections[current]; !ok {
				sections[current] = make(map[string]string)
			}
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		if _, ok := sections[current]; !ok {
			sections[current] = make(map[string]string)
		}
		sections[current][key] = val
	}
	return sections
}

// ParseINIFile reads and parses an INI file from disk.
func ParseINIFile(path string) (map[string]map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseINI(string(data)), nil
}

// IsRegularFile reports whether path exists and is not a directory.
func IsRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
