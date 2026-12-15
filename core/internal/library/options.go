package library

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/Conava/dux-player/core/internal/source"
)

// Options are a library's settings that change what the app does with it
// without rebuilding its source. A nil field is left as it is.
type Options struct {
	// SyncFavorites lets the service's likes into Favorites and sends hearts
	// to it; off, hearts stay in the app.
	SyncFavorites *bool
}

var (
	errNoOptions    = errors.New("no option given")
	errOwnFavorites = errors.New("this library keeps its favorites itself")
	errUnavailable  = errors.New("library isn't available")
)

// configSyncFavorites reads the key; anything but false is on, so libraries
// stored before it existed keep syncing.
func configSyncFavorites(config map[string]any) bool {
	v, ok := config[source.ConfigSyncFavorites].(bool)
	return !ok || v
}

// noteOptions keeps a library's options in memory for the hot paths.
func (m *Manager) noteOptions(lib source.Library) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.noteOptionsLocked(lib)
}

func (m *Manager) noteOptionsLocked(lib source.Library) {
	if configSyncFavorites(lib.Config) {
		delete(m.syncOff, lib.ID)
		return
	}
	m.syncOff[lib.ID] = true
}

// SyncFavorites says whether a library takes the service's likes and sends
// hearts to it. It never waits on a build or the database.
func (m *Manager) SyncFavorites(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return !m.syncOff[id]
}

// hasServerFavorites says whether a library's built source is a server that
// keeps favorites, the only kind Sync favorites applies to.
func hasServerFavorites(src source.Source) bool {
	_, server := src.(source.Pinger)
	_, favorites := src.(source.Favorites)
	return server && favorites && slices.Contains(source.Capabilities(src), source.CapFavorites)
}

// SetOptions stores a library's options without rebuilding it. Switching
// Sync favorites off clears the library's favorites, and asking for off again
// finishes a clear that failed; switching it on returns the hearts set here
// while it was off, for the caller to send. The service's likes come with
// RefreshFavorites.
func (m *Manager) SetOptions(ctx context.Context, id string, o Options) (send []MarkRef, err error) {
	if o.SyncFavorites == nil {
		return nil, errNoOptions
	}
	m.await(ctx, id)
	if _, err := m.library(ctx, id); err != nil {
		return nil, err
	}
	src, err := m.get(id)
	if err != nil {
		return nil, errUnavailable
	}
	if !hasServerFavorites(src) {
		return nil, errOwnFavorites
	}
	m.optMu.Lock()
	defer m.optMu.Unlock()
	lib, err := m.library(ctx, id)
	if err != nil {
		return nil, err
	}
	was := configSyncFavorites(lib.Config)
	if !*o.SyncFavorites {
		return nil, m.syncOffFavorites(ctx, lib, was)
	}
	if was {
		return nil, nil
	}
	lib.Config = withSyncFavorites(lib.Config, true)
	defer m.PublishChanges(ctx)
	if err := m.store.UpdateLibrary(ctx, lib); err != nil {
		return nil, err
	}
	m.noteOptions(lib)
	return m.store.LocalFavorites(ctx, id)
}

func withSyncFavorites(config map[string]any, on bool) map[string]any {
	config = maps.Clone(config)
	if config == nil {
		config = map[string]any{}
	}
	config[source.ConfigSyncFavorites] = on
	return config
}

// syncOffFavorites turns Sync favorites off. The value is in memory before
// the walk stops, so a walk starting meanwhile already leaves favorites
// alone, and the clear comes after the stopped walk's last write. With sync
// already off it only retries the clear.
func (m *Manager) syncOffFavorites(ctx context.Context, lib source.Library, was bool) error {
	if was {
		lib.Config = withSyncFavorites(lib.Config, false)
		m.mu.Lock()
		_, walking := m.walks[lib.ID]
		m.noteOptionsLocked(lib)
		m.mu.Unlock()
		if run := m.catalog.Load(); walking && run != nil && run.hooks.Sync != nil {
			defer m.spawn(func() { run.hooks.Sync(lib.ID) })
		}
		m.stopWalk(ctx, lib.ID)
		err := ctx.Err()
		if err == nil {
			err = m.store.UpdateLibrary(ctx, lib)
		}
		if err != nil {
			m.mu.Lock()
			delete(m.syncOff, lib.ID)
			m.mu.Unlock()
			return err
		}
		defer m.PublishChanges(ctx)
	}
	cleared, err := m.store.ClearFavorites(ctx, lib.ID)
	if err != nil {
		return err
	}
	var hooks CatalogHooks
	if run := m.catalog.Load(); run != nil {
		hooks = run.hooks
	}
	m.marked(ctx, lib.ID, cleared, hooks)
	if was || len(cleared) > 0 {
		m.emit(TopicMarks, map[string]any{"library": lib.ID, "reset": true})
	}
	return nil
}

// RefreshFavorites reads a synced library's likes and plays now, as the
// periodic check does. It does nothing while catalogs aren't kept or the
// library has no source.
func (m *Manager) RefreshFavorites(ctx context.Context, id string) error {
	run := m.catalog.Load()
	if run == nil {
		return nil
	}
	src, err := m.get(id)
	if err != nil || !m.store.Synced(ctx, id) {
		return nil
	}
	return m.refreshMarks(ctx, id, src, run.hooks)
}
