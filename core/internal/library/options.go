package library

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Options are a library's settings that change what the app does with it
// without rebuilding its source. A nil field is left as it is.
type Options struct {
	// SyncFavorites lets the service's likes into Favorites and sends hearts
	// to it; off, hearts stay in the app.
	SyncFavorites *bool
	// HideAI keeps what a service labels as AI-generated, and the artists
	// on a public list of them, out of what it suggests or finds.
	HideAI *bool
	// SyncQueue keeps the play queue on the server for other devices.
	SyncQueue *bool
	// PreferSongs plays the song in place of a music video in radios.
	PreferSongs *bool
	// Owe takes the hearts to send as SyncFavorites is switched on, before the
	// switch is stored. It must have them on disk; its error leaves it off.
	Owe func([]MarkRef) error
}

var (
	errNoOptions    = errors.New("no option given")
	errOwnFavorites = errors.New("this source keeps its favorites itself")
	errUnavailable  = errors.New("source isn't available")
	errNoAIFilter   = errors.New("this source can't hide AI-generated music")
	errNoQueue      = errors.New("this source's server keeps no play queue")
	errNoSongs      = errors.New("this source can't prefer songs over videos")
)

// configOn reads a switch that is on by default: anything but false is on, so
// no library needs a migration.
func configOn(config map[string]any, key string) bool {
	v, ok := config[key].(bool)
	return !ok || v
}

// configSyncFavorites reads the key; anything but false is on, so libraries
// stored before it existed keep syncing.
func configSyncFavorites(config map[string]any) bool {
	v, ok := config[source.ConfigSyncFavorites].(bool)
	return !ok || v
}

func configSyncQueue(config map[string]any) bool {
	v, ok := config[source.ConfigSyncQueue].(bool)
	return !ok || v
}

// noteOptions keeps a library's options in memory for the hot paths.
func (m *Manager) noteOptions(lib source.Library) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.noteOptionsLocked(lib)
}

func (m *Manager) noteOptionsLocked(lib source.Library) {
	if _, moved := lib.Config[source.ConfigUncompared]; moved {
		m.uncompared[lib.ID] = true
	} else {
		delete(m.uncompared, lib.ID)
	}
	if configSyncQueue(lib.Config) {
		delete(m.queueOff, lib.ID)
	} else {
		m.queueOff[lib.ID] = true
	}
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
// Sync favorites off clears the library's favorites, all but the follows of a
// source with subscriptions, and asking for off again
// finishes a clear that failed; switching it on returns the hearts set here
// while it was off, for the caller to send. The service's likes come with
// RefreshFavorites. Every option asked for is checked before one is applied.
func (m *Manager) SetOptions(ctx context.Context, id string, o Options) (send []MarkRef, err error) {
	if o.SyncFavorites == nil && o.HideAI == nil && o.SyncQueue == nil && o.PreferSongs == nil {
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
	if o.SyncFavorites != nil && !hasServerFavorites(src) {
		return nil, errOwnFavorites
	}
	filter, canFilter := src.(source.AIFilter)
	if o.HideAI != nil && !canFilter {
		return nil, errNoAIFilter
	}
	songs, canPrefer := src.(source.SongRadio)
	if o.PreferSongs != nil && !canPrefer {
		return nil, errNoSongs
	}
	if o.SyncQueue != nil && !slices.Contains(source.Capabilities(src), source.CapPlayQueue) {
		return nil, errNoQueue
	}
	if o.SyncQueue != nil {
		if err := m.setSyncQueue(ctx, id, *o.SyncQueue); err != nil {
			return nil, err
		}
	}
	if o.HideAI != nil {
		if err := m.setSwitch(ctx, id, source.ConfigHideAI, *o.HideAI, filter.SetHideAI); err != nil {
			return nil, err
		}
	}
	if o.PreferSongs != nil {
		if err := m.setSwitch(ctx, id, source.ConfigPreferSongs, *o.PreferSongs, songs.SetPreferSongs); err != nil {
			return nil, err
		}
	}
	if o.SyncFavorites == nil {
		return nil, nil
	}
	return m.setSyncFavorites(ctx, id, *o.SyncFavorites, o.Owe)
}

func (m *Manager) setSyncQueue(ctx context.Context, id string, on bool) error {
	m.optMu.Lock()
	defer m.optMu.Unlock()
	if err := m.SetConfig(ctx, id, source.ConfigSyncQueue, on); err != nil {
		return err
	}
	lib, err := m.library(ctx, id)
	if err != nil {
		return err
	}
	m.noteOptions(lib)
	m.PublishChanges(ctx)
	return nil
}

// setSwitch stores a switch of the library's config and tells the built source.
func (m *Manager) setSwitch(ctx context.Context, id, key string, on bool, tell func(bool)) error {
	m.optMu.Lock()
	defer m.optMu.Unlock()
	lib, err := m.library(ctx, id)
	if err != nil {
		return err
	}
	if configOn(lib.Config, key) != on || lib.Config[key] == nil {
		if err := m.SetConfig(ctx, id, key, on); err != nil {
			return err
		}
	}
	tell(on)
	m.PublishChanges(ctx)
	return nil
}

func (m *Manager) setSyncFavorites(ctx context.Context, id string, on bool, owe func([]MarkRef) error) (send []MarkRef, err error) {
	if on != m.SyncFavorites(id) {
		defer m.endWrites(id)()
	}
	m.optMu.Lock()
	defer m.optMu.Unlock()
	lib, err := m.library(ctx, id)
	if err != nil {
		return nil, err
	}
	was := configSyncFavorites(lib.Config)
	if !on {
		src, err := m.get(id)
		if err != nil {
			return nil, errUnavailable
		}
		_, follows := keepsFollows(src)
		return nil, m.syncOffFavorites(ctx, lib, was, follows)
	}
	if was {
		return nil, nil
	}
	defer m.PublishChanges(ctx)
	// In memory first: a heart set from here on goes to the server itself, one
	// set before is in the list, and what is queued doesn't come back into the
	// app.
	before := lib.Config
	lib.Config = withSyncFavorites(before, true)
	m.noteOptions(lib)
	send, err = m.store.LocalFavorites(ctx, id)
	// Queued before the switch is stored: a restart between the two must not
	// leave the sync on with hearts the account never hears of.
	if err == nil && owe != nil {
		err = owe(send)
	}
	var stored source.Library
	if err == nil {
		stored, err = m.editConfig(ctx, id, map[string]any{source.ConfigSyncFavorites: true})
	}
	if err != nil {
		lib.Config = before
		m.noteOptions(lib)
		return nil, err
	}
	m.noteOptions(stored)
	return send, nil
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
func (m *Manager) syncOffFavorites(ctx context.Context, lib source.Library, was, follows bool) error {
	if was {
		lib.Config = withSyncFavorites(lib.Config, false)
		m.mu.Lock()
		_, walking := m.walks[lib.ID]
		m.noteOptionsLocked(lib)
		m.mu.Unlock()
		if run := m.catalog.Load(); walking && run != nil && run.hooks.Sync != nil {
			defer m.work.Go(func() { run.hooks.Sync(lib.ID) })
		}
		m.stopWalk(ctx, lib.ID)
		err := ctx.Err()
		if err == nil {
			err = m.SetConfig(ctx, lib.ID, source.ConfigSyncFavorites, false)
		}
		if err != nil {
			m.mu.Lock()
			delete(m.syncOff, lib.ID)
			m.mu.Unlock()
			return err
		}
		defer m.PublishChanges(ctx)
	}
	cleared, err := m.store.ClearFavorites(ctx, lib.ID, follows)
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
