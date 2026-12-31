package library

import (
	"context"
	"errors"
	"sync"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// trackLookups bounds the lookups Tracks runs at once; a server answers
// each track with a request of its own.
const trackLookups = 8

// Tracks resolves refs to tracks, in order; the first failing ref's error
// wins. See Resolve.
func (m *Manager) Tracks(ctx context.Context, refs []source.Ref) ([]source.Track, error) {
	out, errs := m.Resolve(ctx, refs)
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Resolve looks every ref up, returning its track or its error at the same
// position. A list takes the tracks of a synced server from the index, the
// rows the list was browsed from, and asks the server only for those the
// index lacks; one track alone is read from the server. A track the server
// has dropped since the last sync fails when it is streamed. A remote track
// resolves from its cached copy, else its synced row, when its library can't
// answer.
func (m *Manager) Resolve(ctx context.Context, refs []source.Ref) ([]source.Track, []error) {
	out := make([]source.Track, len(refs))
	errs := make([]error, len(refs))
	done := make([]bool, len(refs))
	if len(refs) > 1 {
		m.resolveSynced(ctx, refs, out, done)
	}
	sem := make(chan struct{}, trackLookups)
	var wg sync.WaitGroup
	for i, ref := range refs {
		if done[i] {
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			out[i], errs[i] = m.track(ctx, ref)
		}()
	}
	wg.Wait()
	for i := range out {
		if errs[i] == nil && out[i].Library == "" {
			out[i].Library = refs[i].Library
		}
	}
	m.OverlayFavorites(ctx, out)
	return out, errs
}

// resolveSynced fills in the refs that the index of a synced library holds.
func (m *Manager) resolveSynced(ctx context.Context, refs []source.Ref, out []source.Track, done []bool) {
	ids := map[string][]string{}
	for _, r := range refs {
		ids[r.Library] = append(ids[r.Library], r.ID)
	}
	found := map[string]map[string]source.Track{}
	for lib, list := range ids {
		if !m.store.Synced(ctx, lib) {
			continue
		}
		// Using a broken library is what retries it.
		_, _ = m.Get(lib)
		// A server that is down has the cached copy's own snapshot come first.
		if _, reason := m.libraryReason(lib); reason.Code == CodeServerUnreachable {
			continue
		}
		tracks, err := m.store.TracksByID(ctx, lib, list)
		if err != nil {
			log.Warnf("library %s: read tracks: %v", lib, err)
			continue
		}
		found[lib] = tracks
	}
	for i, r := range refs {
		out[i], done[i] = found[r.Library][r.ID]
	}
}

func (m *Manager) track(ctx context.Context, ref source.Ref) (source.Track, error) {
	src, err := m.Get(ref.Library)
	if err == nil {
		m.mu.RLock()
		down := m.reasonLocked(ref.Library).Code == CodeServerUnreachable
		m.mu.RUnlock()
		// A server that swallows packets costs a whole timeout per lookup.
		if down && m.store.Synced(ctx, ref.Library) {
			if t, ok := m.storedTrack(ctx, ref); ok {
				return t, nil
			}
		}
		var t source.Track
		if t, err = src.Track(ctx, ref.ID); err == nil {
			return t, nil
		}
	}
	if !errors.Is(err, source.ErrNotFound) {
		if t, ok := m.storedTrack(ctx, ref); ok {
			return t, nil
		}
	}
	return source.Track{}, err
}

// storedTrack is a track as this device knows it: its cached copy, else its
// synced row.
func (m *Manager) storedTrack(ctx context.Context, ref source.Ref) (source.Track, bool) {
	if off := m.offline.Load(); off != nil {
		if snap, ok := (*off).Snapshot(ctx, ref); ok {
			return snap, true
		}
	}
	if m.store.Synced(ctx, ref.Library) {
		if t, err := m.store.Track(ctx, ref.Library, ref.ID); err == nil {
			return t.Track, true
		}
	}
	return source.Track{}, false
}
