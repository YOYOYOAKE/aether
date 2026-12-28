package games_test

import (
	"flag"
	"testing"

	"aether/internal/config"
	"aether/internal/games"
	"aether/internal/model"
)

type stubGame struct {
	meta model.GameMeta
}

func (s *stubGame) ID() string                                          { return s.meta.ID }
func (s *stubGame) Meta() model.GameMeta                                { return s.meta }
func (s *stubGame) Detect() model.DetectResult                          { return model.DetectResult{GameID: s.meta.ID} }
func (s *stubGame) Status(_ config.GameConfig) model.GameStatus         { return model.GameStatus{GameID: s.meta.ID} }
func (s *stubGame) Launch(_ config.GameConfig, _ model.LaunchOptions) (int, error) {
	return 0, nil
}
func (s *stubGame) OpenOfficialLauncher(_ config.GameConfig) error      { return nil }
func (s *stubGame) RegisterLaunchFlags(_ *flag.FlagSet, _ map[string]any) {}

func TestRegistryRegisterGetAndSort(t *testing.T) {
	r := games.NewRegistry(
		&stubGame{meta: model.GameMeta{ID: "zeta", Name: "Zeta", Order: 2}},
		&stubGame{meta: model.GameMeta{ID: "alpha", Name: "Alpha", Order: 2}},
		&stubGame{meta: model.GameMeta{ID: "first", Name: "First", Order: 1}},
	)

	if err := r.Register(nil); err == nil {
		t.Fatalf("expected error registering nil game")
	}
	if err := r.Register(&stubGame{meta: model.GameMeta{ID: ""}}); err == nil {
		t.Fatalf("expected error registering empty ID")
	}
	if err := r.Register(&stubGame{meta: model.GameMeta{ID: "first"}}); err == nil {
		t.Fatalf("expected error registering duplicate ID")
	}

	g, ok := r.Get("alpha")
	if !ok || g.ID() != "alpha" {
		t.Fatalf("Get(alpha) = (%v, %v), want alpha", g, ok)
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatalf("expected missing game to return false")
	}

	metas := r.Metas()
	wantOrder := []string{"first", "alpha", "zeta"}
	if len(metas) != len(wantOrder) {
		t.Fatalf("len(Metas) = %d, want %d", len(metas), len(wantOrder))
	}
	for i, id := range wantOrder {
		if metas[i].ID != id {
			t.Fatalf("Metas[%d].ID = %q, want %q", i, metas[i].ID, id)
		}
	}

	list := r.List()
	if len(list) != len(wantOrder) || list[0].ID() != "first" || list[1].ID() != "alpha" || list[2].ID() != "zeta" {
		t.Fatalf("unexpected List ordering: %#v", list)
	}
}
