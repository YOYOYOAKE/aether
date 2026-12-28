package games

import (
	"fmt"
	"sort"
	"sync"

	"aether/internal/model"
)

// Registry holds all registered Game adapters keyed by ID.
type Registry struct {
	mu    sync.RWMutex
	games map[string]Game
}

// NewRegistry creates a Registry pre-populated with the provided games.
// Duplicate or invalid games passed to NewRegistry cause a panic.
func NewRegistry(games ...Game) *Registry {
	r := &Registry{
		games: make(map[string]Game, len(games)),
	}
	for _, g := range games {
		if err := r.Register(g); err != nil {
			panic(err)
		}
	}
	return r
}

// Register adds a Game adapter to the registry.
func (r *Registry) Register(g Game) error {
	if g == nil {
		return fmt.Errorf("cannot register nil game")
	}
	id := g.ID()
	if id == "" {
		return fmt.Errorf("cannot register game with empty ID")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.games[id]; exists {
		return fmt.Errorf("game %q is already registered", id)
	}
	r.games[id] = g
	return nil
}

// Get returns the registered Game adapter with the given ID, if present.
func (r *Registry) Get(id string) (Game, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.games[id]
	return g, ok
}

// List returns all registered Game adapters sorted by Meta().Order, then Meta().ID.
func (r *Registry) List() []Game {
	r.mu.RLock()
	list := make([]Game, 0, len(r.games))
	for _, g := range r.games {
		list = append(list, g)
	}
	r.mu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		mi, mj := list[i].Meta(), list[j].Meta()
		if mi.Order != mj.Order {
			return mi.Order < mj.Order
		}
		return mi.ID < mj.ID
	})
	return list
}

// Metas returns metadata for all registered games sorted by Order, then ID.
func (r *Registry) Metas() []model.GameMeta {
	list := r.List()
	metas := make([]model.GameMeta, len(list))
	for i, g := range list {
		metas[i] = g.Meta()
	}
	return metas
}
