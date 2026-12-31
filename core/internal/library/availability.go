package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Availability is implemented by sources that know on their own when they,
// or single tracks, can't play (a local library whose folders are gone).
// Both are called often and must not block.
type Availability interface {
	Unavailable() Reason
	TrackUnavailable(ctx context.Context, id string) Reason
}

// Offline holds copies of remote tracks on disk, so they play while their
// server is unreachable.
type Offline interface {
	// Cached returns the file of a cached track with its measured gain and
	// silence.
	Cached(ctx context.Context, ref source.Ref) (player.Stream, bool)
	// Has says whether a track has a cached copy, without noting a use. known
	// is false when the cache can't tell.
	Has(ctx context.Context, ref source.Ref) (has, known bool)
	// Buffered returns the prefetched copy of an upcoming track.
	Buffered(ctx context.Context, ref source.Ref) (player.Stream, bool)
	// ProbedGain is the gain Probe measured for a track that isn't cached.
	ProbedGain(ctx context.Context, ref source.Ref) (float64, bool)
	// TypicalGain is what an unmeasured track of a library is likely to need.
	TypicalGain(ctx context.Context, libID string) float64
	// Probe measures a track's gain from the start of its stream.
	Probe(ctx context.Context, ref source.Ref) (float64, error)
	// Changes counts the copies, prefetched ones included, that came or went.
	Changes() uint64
	// Snapshot is the track as it was when it was cached.
	Snapshot(ctx context.Context, ref source.Ref) (source.Track, bool)
	// Clear removes a library's copies.
	Clear(ctx context.Context, libID string) error
}

// Unavailable says why a track can't play right now, or "" when it can.
func (m *Manager) Unavailable(ctx context.Context, ref source.Ref) Reason {
	if _, ok := m.builtin[ref.Library]; ok {
		return Reason{}
	}
	src, reason := m.libraryReason(ref.Library)
	if a, ok := src.(Availability); ok && reason.Code == "" {
		reason = a.TrackUnavailable(ctx, ref.ID)
	}
	if reason.Code == "" || m.hasCopy(ref) {
		return Reason{}
	}
	return reason
}

// Refresh brings stored copies of tracks up to date: those the index holds
// are replaced by its rows, and each one without a reason yet says whether it
// can play. Each library is read once.
func (m *Manager) Refresh(ctx context.Context, tracks []source.Track) {
	ids := map[string][]string{}
	for _, t := range tracks {
		ids[t.Library] = append(ids[t.Library], t.ID)
	}
	type state struct {
		rows   map[string]source.Track
		src    source.Source
		reason Reason
	}
	libs := make(map[string]state, len(ids))
	for lib, list := range ids {
		rows, err := m.store.TracksByID(ctx, lib, list)
		if err != nil {
			log.Warnf("library %s: read tracks: %v", lib, err)
		}
		st := state{rows: rows}
		if _, builtin := m.builtin[lib]; !builtin {
			st.src, st.reason = m.libraryReason(lib)
		}
		libs[lib] = st
	}
	for i := range tracks {
		t := &tracks[i]
		st := libs[t.Library]
		row, indexed := st.rows[t.ID]
		if indexed {
			at := t.PlaylistAddedAt
			*t = row
			t.PlaylistAddedAt = at
		}
		if t.Unavailable != "" {
			continue
		}
		reason := st.reason
		// A row already says what its track's file does.
		if a, ok := st.src.(Availability); ok && reason.Code == "" && !indexed {
			reason = a.TrackUnavailable(ctx, t.ID)
		}
		if reason.Code != "" && !m.hasCopy(t.Ref()) {
			t.Unavailable, t.UnavailableCode = reason.Message, reason.Code
		}
	}
}

// SignedOut says a library's server refused the stored sign-in.
func (m *Manager) SignedOut(id string) bool {
	_, reason := m.libraryReason(id)
	return reason.Code == CodeSignInExpired
}

// Skip implements player.Availability: the queue passes over tracks that
// can't play, and the first one of each library says why.
func (m *Manager) Skip(ref source.Ref) bool {
	ctx := context.Background()
	reason := m.Unavailable(ctx, ref)
	if reason.Code == "" {
		m.mu.RLock()
		suspect := m.suspect[ref.Library]
		m.mu.RUnlock()
		// Quietly: the notice waits for the ping to confirm the server is down.
		return suspect && !m.hasCopy(ref)
	}
	m.mu.Lock()
	first := !m.noticed[ref.Library]
	m.noticed[ref.Library] = true
	m.mu.Unlock()
	if first {
		name := ref.Library
		if lib, err := m.library(context.Background(), ref.Library); err == nil {
			name = lib.Name
		}
		log.Warnf("skipping tracks from %s: %s", name, reason.Message)
		m.emit(player.TopicError, map[string]string{"message": fmt.Sprintf("skipping tracks from %s: %s", name, reason.Message),
			"library": ref.Library, "code": reason.Code})
	}
	return true
}

// copies remembers which tracks have a copy on this device, until one comes or
// goes.
type copies struct {
	mu    sync.Mutex
	stamp uint64
	has   map[source.Ref]bool
}

// maxCopies bounds it; a longer queue asks the index again.
const maxCopies = 50000

// hasCopy says whether a track has a copy on this device, without noting a
// use, for the many tracks of a queue or a playlist.
func (m *Manager) hasCopy(ref source.Ref) bool {
	p := m.offline.Load()
	if p == nil {
		return false
	}
	off := *p
	stamp := off.Changes()
	m.copies.mu.Lock()
	if m.copies.has == nil || m.copies.stamp != stamp || len(m.copies.has) >= maxCopies {
		m.copies.stamp, m.copies.has = stamp, map[source.Ref]bool{}
	}
	has, known := m.copies.has[ref]
	m.copies.mu.Unlock()
	if known {
		return has
	}
	ctx := context.Background()
	if has, _ = off.Has(ctx, ref); !has {
		_, has = off.Buffered(ctx, ref)
	}
	m.copies.mu.Lock()
	if m.copies.stamp == stamp {
		m.copies.has[ref] = has
	}
	m.copies.mu.Unlock()
	return has
}

// Failed implements player.Availability. A server whose track didn't load
// is pinged at once instead of at the next network change, so a server that
// went down has its tracks skipped instead of failing one by one.
func (m *Manager) Failed(ref source.Ref, recheck func()) bool {
	src, err := m.get(ref.Library)
	if _, server := src.(source.Pinger); err != nil || !server {
		return false
	}
	m.mu.Lock()
	pending := m.suspect[ref.Library]
	m.suspect[ref.Library] = true
	m.mu.Unlock()
	m.changes.Add(1)
	if pending {
		return true
	}
	m.work.Go(func() {
		m.retry(m.ctx, ref.Library)
		m.mu.Lock()
		delete(m.suspect, ref.Library)
		m.mu.Unlock()
		m.changes.Add(1)
		recheck()
	})
	return true
}

// SetOffline makes cached copies of remote tracks playable.
func (m *Manager) SetOffline(o Offline) { m.offline.Store(&o) }

// AudioFile is a track's audio on this device, if it has any: a local
// library's file, or a server track's cached or prefetched copy.
func (m *Manager) AudioFile(ctx context.Context, ref source.Ref) (string, bool) {
	src, err := m.Get(ref.Library)
	if err != nil {
		return "", false
	}
	if _, remote := src.(source.Pinger); !remote {
		path, err := src.StreamURL(ctx, ref.ID)
		return path, err == nil && filepath.IsAbs(path)
	}
	off := m.offline.Load()
	if off == nil {
		return "", false
	}
	st, ok := (*off).Cached(ctx, ref)
	if !ok {
		st, ok = (*off).Buffered(ctx, ref)
	}
	return st.URL, ok && filepath.IsAbs(st.URL)
}

// HasCopy says whether a server track has a cached copy. known is false when
// the cache is not open or can't answer, and the library is never asked.
func (m *Manager) HasCopy(ctx context.Context, ref source.Ref) (has, known bool) {
	off := m.offline.Load()
	if off == nil {
		return false, false
	}
	return (*off).Has(ctx, ref)
}

// Recheck retries every enabled library that failed to build and pings
// every server, then publishes what changed. It runs at startup and when
// the network changes.
func (m *Manager) Recheck(ctx context.Context) { m.recheck(ctx, false) }

// NetworkChanged makes every library find out again where its server is. It
// asks no server, so what has to reconnect at once can go ahead after it.
func (m *Manager) NetworkChanged() {
	m.mu.Lock()
	clear(m.copyHolds) // another network may reach the server
	ids := slices.Collect(maps.Keys(m.sources))
	m.mu.Unlock()
	for _, id := range ids {
		m.forgetAddresses(id)
	}
}

// RecheckNetwork is the Recheck that follows NetworkChanged: a library whose
// server refused its password stays as it is, since asking again would be one
// more failed sign-in per change. Startup and Retry ask again.
func (m *Manager) RecheckNetwork(ctx context.Context) { m.recheck(ctx, true) }

func (m *Manager) recheck(ctx context.Context, network bool) {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		log.Warnf("libraries: can't read them to recheck: %v", err)
		return
	}
	var wg sync.WaitGroup
	for _, lib := range libs {
		m.mu.RLock()
		skip := network && m.refused[lib.ID] && lib.Config["auth"] != authQuickConnect
		m.mu.RUnlock()
		if lib.Enabled && !skip {
			wg.Add(1)
			go func() {
				defer wg.Done()
				m.check(ctx, lib)
			}()
		}
	}
	wg.Wait()
	m.PublishChanges(ctx)
}

// Retry checks one library again now, as when the user opens it.
func (m *Manager) Retry(ctx context.Context, id string) (Info, error) {
	m.forgetAddresses(id)
	m.retry(ctx, id)
	infos, err := m.List(ctx)
	if err != nil {
		return Info{}, err
	}
	for _, info := range infos {
		if info.ID == id {
			return info, nil
		}
	}
	return Info{}, fmt.Errorf("source %s: %w", id, source.ErrNotFound)
}

// forgetAddresses makes a server library find out again where its server is.
func (m *Manager) forgetAddresses(id string) {
	m.mu.RLock()
	src := m.sources[id]
	m.mu.RUnlock()
	if c, ok := src.(source.Connected); ok {
		c.NetworkChanged()
	}
}

func (m *Manager) retry(ctx context.Context, id string) {
	lib, err := m.library(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			log.Warnf("library %s: can't retry: %v", id, err)
		}
		return
	}
	if !lib.Enabled {
		return
	}
	m.check(ctx, lib)
	m.PublishChanges(ctx)
}

// check rebuilds a library that failed to build and pings its server. It
// returns once a check that began after the call has ended, or ctx has.
func (m *Manager) check(ctx context.Context, lib source.Library) {
	m.await(ctx, lib.ID)
	upTo, ok := m.takeCheck(ctx, lib.ID)
	if !ok {
		return
	}
	defer m.endCheck(ctx, lib.ID, upTo)
	// The wait may have outlasted an edit.
	lib, err := m.library(ctx, lib.ID)
	if err != nil {
		if ctx.Err() == nil {
			log.Warnf("library %s: can't check: %v", lib.ID, err)
		}
		return
	}
	m.mu.RLock()
	_, failed := m.errs[lib.ID]
	src, built := m.sources[lib.ID]
	m.mu.RUnlock()
	if failed || !built {
		m.build(lib)
		m.mu.RLock()
		src, built = m.sources[lib.ID]
		m.mu.RUnlock()
	}
	p, ok := src.(source.Pinger)
	if !built || !ok {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	srv, err := p.Ping(pctx)
	if errors.Is(err, source.ErrSignInRefused) {
		if renewed, ok := m.renewSession(ctx, lib, src); ok {
			src, srv, err = renewed.src, renewed.srv, renewed.err
		}
	}
	defer m.changes.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tried[lib.ID] = time.Now()
	if m.sources[lib.ID] != src {
		return
	}
	back := m.down[lib.ID]
	delete(m.down, lib.ID)
	delete(m.why, lib.ID)
	if errors.Is(err, source.ErrRateLimited) {
		// It is there, but whether the sign-in holds is as open as before.
		log.Infof("library %s: %v", lib.Name, err)
		return
	}
	delete(m.refused, lib.ID)
	if err != nil {
		log.Infof("library %s is unavailable: %v", lib.Name, err)
		if errors.Is(err, source.ErrSignInRefused) {
			m.refused[lib.ID] = true
			return
		}
		m.down[lib.ID] = true
		if r, ok := connectionReason(err); ok {
			m.why[lib.ID] = r
		}
		return
	}
	m.servers[lib.ID] = srv
	m.work.Go(func() { m.catalogCheck(lib.ID, src, back) })
}

// takeCheck waits for the turn to check a library. Checks run one at a time,
// so an older answer never replaces a newer one. False means there is nothing
// left to do: a check that began after this call has ended, or ctx did. upTo
// is for endCheck: the calls this check answers.
func (m *Manager) takeCheck(ctx context.Context, id string) (upTo uint64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked[id]++
	mine := m.asked[id]
	for running := m.checking[id]; running != nil; running = m.checking[id] {
		m.mu.Unlock()
		select {
		case <-running:
		case <-ctx.Done():
		}
		m.mu.Lock()
		if ctx.Err() != nil {
			return 0, false
		}
	}
	if m.answered[id] >= mine {
		return 0, false
	}
	m.checking[id] = make(chan struct{})
	return m.asked[id], true
}

// endCheck gives the turn back. A check cut off by its ctx answers nobody.
func (m *Manager) endCheck(ctx context.Context, id string, upTo uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() == nil {
		m.answered[id] = upTo
	}
	close(m.checking[id])
	delete(m.checking, id)
}
