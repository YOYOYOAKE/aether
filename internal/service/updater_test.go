package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/games/endfield"
	"aether/internal/model"
)

type mockUpdaterGame struct {
	mockGame
	checkInfo model.VersionInfo
	checkErr  error
}

func (m *mockUpdaterGame) CheckUpdate(_ context.Context, _ string) (model.VersionInfo, error) {
	return m.checkInfo, m.checkErr
}

func TestUpdaterServiceCheckUpdateAndUnknownFallback(t *testing.T) {
	dataDir := t.TempDir()
	store := config.NewStore(filepath.Join(dataDir, "config.json"))
	cfg := config.Default()
	cfg.Games["custom"] = config.GameConfig{GameDir: `C:\Games\Custom`}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reg := games.NewRegistry(
		&mockUpdaterGame{
			mockGame:  mockGame{meta: model.GameMeta{ID: "custom", Name: "Custom"}},
			checkInfo: model.VersionInfo{Game: "custom", LocalVersion: "1.0", RemoteVersion: "1.1", Status: "update_available"},
		},
		endfield.New(),
		&mockGame{meta: model.GameMeta{ID: "unknown_no_updater", Name: "Unknown"}},
	)
	svc := NewUpdaterService(store, reg, dataDir)

	info, err := svc.CheckUpdate(context.Background(), "custom")
	if err != nil {
		t.Fatalf("CheckUpdate(custom): %v", err)
	}
	if info.Status != "update_available" || info.RemoteVersion != "1.1" {
		t.Fatalf("unexpected custom VersionInfo: %+v", info)
	}

	// Real Endfield updater returns not_installed when gameDir does not exist (no network call).
	efInfo, err := svc.CheckUpdate(context.Background(), endfield.GameID)
	if err != nil {
		t.Fatalf("CheckUpdate(endfield): %v", err)
	}
	if efInfo.Game != endfield.GameID || efInfo.Status != "not_installed" {
		t.Fatalf("unexpected endfield VersionInfo: %+v", efInfo)
	}

	unkInfo, err := svc.CheckUpdate(context.Background(), "unknown_no_updater")
	if err != nil {
		t.Fatalf("CheckUpdate(unknown_no_updater): %v", err)
	}
	if unkInfo.Status != "error" || unkInfo.FallbackHint == "" {
		t.Fatalf("unexpected unknown VersionInfo: %+v", unkInfo)
	}
}

func TestUpdaterServiceActiveTaskAndCancel(t *testing.T) {
	svc := NewUpdaterService(nil, nil, t.TempDir())
	if svc.HasActiveTask() {
		t.Fatalf("expected no active task initially")
	}
	if svc.CancelTask("genshin") {
		t.Fatalf("expected CancelTask false when no task active")
	}

	ctx, cleanup, err := svc.beginTask(context.Background(), "genshin")
	if err != nil {
		t.Fatalf("beginTask: %v", err)
	}
	if !svc.HasActiveTask() {
		t.Fatalf("expected HasActiveTask true")
	}

	// Duplicate task for same game must be rejected.
	if _, _, err := svc.beginTask(context.Background(), "genshin"); err == nil || !strings.Contains(err.Error(), "正在进行中") {
		t.Fatalf("expected duplicate task error, got %v", err)
	}

	if !svc.CancelTask("genshin") {
		t.Fatalf("expected CancelTask true")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatalf("expected task context to be canceled")
	}

	cleanup()
	if svc.HasActiveTask() {
		t.Fatalf("expected HasActiveTask false after cleanup")
	}

	// CancelAll cancels multiple active tasks.
	c1, cl1, _ := svc.beginTask(context.Background(), "genshin")
	c2, cl2, _ := svc.beginTask(context.Background(), "endfield")
	defer cl1()
	defer cl2()
	svc.CancelAll()
	if c1.Err() == nil || c2.Err() == nil {
		t.Fatalf("expected both contexts canceled by CancelAll")
	}
}
