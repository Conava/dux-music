package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// walkPage is what a walk asks for; a source may answer with less.
	walkPage    = 500
	walkTimeout = time.Hour
	// walkGap is the least time between walks that start by themselves, so a
	// gate that always answers changed costs one walk an hour at most.
	walkGap = time.Hour
)

// errCatalogTooLarge is a walk that reached maxCatalog: trying again soon
// can't end differently.
var errCatalogTooLarge = errors.New("the catalog is larger than a sync can hold")

// pagePause keeps a walk gentle on the server, and maxCatalog bounds it, like
// the full read of play counts.
var pagePause = 250 * time.Millisecond

const maxCatalog = 200_000

// ClearPending is a sync that would remove much of what the app holds, which
// only a sync the user confirmed may do. Nothing was removed.
type ClearPending struct {
	// Tracks and Favorites are what the sync would remove.
	Tracks, Favorites int
	// Empty is a server that lists no tracks at all, Shrunk one that lists
	// under half of them; with neither, the favorites are what shrank.
	Empty, Shrunk bool
}

func (c *ClearPending) Error() string {
	return fmt.Sprintf("the sync would remove %d tracks and %d favorites; waiting for a confirmation", c.Tracks, c.Favorites)
}

// scanMode says who asked for a sync, which decides what it may remove.
type scanMode int

const (
	// syncAuto is a sync nobody asked for: a list under half of what is
	// stored keeps every row.
	syncAuto scanMode = iota
	// syncAsked is Sync now: it takes such a list only after a confirmation.
	syncAsked
	// syncConfirmed is a Sync now the user confirmed for what they were told
	// would go: more than that asks again.
	syncConfirmed
)

type walkRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// runWalk makes a walk stoppable by stopWalk.
func (m *Manager) runWalk(ctx context.Context, id string, src source.Source, cs source.CatalogSync, mode scanMode, told ClearPending, progress func(done, total int)) (source.ScanStats, error) {
	ctx, cancel := context.WithTimeout(ctx, walkTimeout)
	defer cancel()
	run := walkRun{cancel, make(chan struct{})}
	m.mu.Lock()
	m.walks[id] = run
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.walks, id)
		m.mu.Unlock()
		close(run.done)
	}()
	stats, err := m.walk(ctx, id, src, cs, mode, told, progress)
	gap := walkGap
	if errors.Is(err, errCatalogTooLarge) {
		gap = walkEvery
	}
	m.mu.Lock()
	m.nextWalk[id] = time.Now().Add(gap)
	m.mu.Unlock()
	if err == nil {
		m.PublishChanges(ctx)
	}
	return stats, err
}

// stopWalk ends a library's walk, if one runs, and waits for it.
func (m *Manager) stopWalk(ctx context.Context, id string) {
	m.mu.RLock()
	run, ok := m.walks[id]
	m.mu.RUnlock()
	if !ok {
		return
	}
	run.cancel()
	select {
	case <-run.done:
	case <-ctx.Done():
	}
}

// walk reads a server's whole catalog into the index: there is no change
// feed, so this is the only write path. Nothing is removed unless the walk is
// known to have seen everything; an error means it doesn't count as a sync,
// and the stamp stays so a later check walks again. A walk the user asked for
// may remove over half of what is stored, or take over half of the favorites
// off, once they confirmed it: before, it returns a *ClearPending. A confirmed
// walk goes only as far as told, the counts the user saw; if the server lost
// more since, it returns the new *ClearPending.
func (m *Manager) walk(ctx context.Context, id string, src source.Source, cs source.CatalogSync, mode scanMode, told ClearPending, progress func(done, total int)) (stats source.ScanStats, err error) {
	browser, ok := src.(source.Browser)
	pager, paged := src.(source.TrackPager)
	if !ok || !paged {
		return stats, fmt.Errorf("source %s can't list its catalog", id)
	}
	since := time.Now().Unix()
	old, _, err := m.store.CatalogState(ctx, id)
	if err != nil {
		return stats, err
	}
	// Taken first, so what changes during the walk shows at the next check.
	_, stamp, err := cs.CatalogChanged(ctx, syncStamp(old))
	if mode != syncAuto && errors.Is(err, source.ErrNoMusic) {
		// The user may have emptied it on purpose, and is asked below.
		stamp, err = old, nil
	}
	if err != nil {
		return stats, err
	}
	stored, err := m.store.TrackCount(ctx, id)
	if err != nil {
		return stats, err
	}
	pending := m.keptMarks(id, m.waitingMarks(ctx, id))
	account := m.account(id)
	_, follows := keepsFollows(src)
	batch := m.store.BeginCatalog(id, time.Now().UnixNano(), since)
	defer batch.Abort()
	// Decided once: a switch during the walk ends it, and must not turn it
	// into the other kind of walk on its way out.
	leave := !m.SyncFavorites(id)
	if leave {
		batch.LeaveFavorites()
	}
	first := old == "" || old == stampForget || old == stampForgetKeep
	if !first {
		batch.DateNew(since)
	}

	artists, err := browser.Artists(ctx)
	if err != nil {
		return stats, err
	}
	var followed []source.Artist
	for _, a := range artists {
		if a.Favorite {
			followed = append(followed, a)
		}
		if err := batch.PutServerArtist(ctx, a, pending(source.ItemArtist, a.ID)); err != nil {
			return stats, err
		}
	}
	if err := batch.Commit(); err != nil {
		return stats, err
	}
	albums, err := browser.Albums(ctx, "")
	if err != nil {
		return stats, err
	}
	albumTracks := 0
	if l, ok := src.(source.CutLists); ok && l.ListsCut() {
		batch.listing = true
	} else if err := batch.UnlistAlbums(ctx); err != nil {
		return stats, err
	}
	for _, a := range albums {
		albumTracks += max(a.TrackCount, 0)
		if err := batch.PutServerAlbum(ctx, a, pending(source.ItemAlbum, a.ID)); err != nil {
			return stats, err
		}
	}
	if err := batch.Commit(); err != nil {
		return stats, err
	}

	// Pages can shift during the walk, so tracks count once however often
	// they came. Total is no end marker: a Subsonic server's is an estimate.
	seen := map[string]bool{}
	total, offset := 0, 0
	// cut is a list the source read only in part: nothing is taken off then.
	cut := false
	for offset < m.maxCatalog {
		page, err := pager.TrackPage(ctx, source.TrackQuery{Offset: offset, Limit: walkPage, Details: true})
		if err != nil {
			return stats, err
		}
		total = max(total, page.Total)
		cut = cut || page.Cut
		if page.Estimated && albumTracks > 0 {
			total = albumTracks
		}
		if len(page.Tracks) == 0 {
			break
		}
		for _, t := range page.Tracks {
			seen[t.ID] = true
			if err := batch.PutServerTrack(ctx, t, pending(source.ItemTrack, t.ID)); err != nil {
				return stats, err
			}
		}
		if err := batch.Commit(); err != nil {
			return stats, err
		}
		offset += len(page.Tracks)
		if progress != nil {
			progress(len(seen), total)
		}
		select {
		case <-time.After(pagePause):
		case <-ctx.Done():
			return stats, ctx.Err()
		}
	}
	stats.Seen, stats.Updated = len(seen), len(seen)
	if offset >= m.maxCatalog {
		return stats, fmt.Errorf("source %s: %w", id, errCatalogTooLarge)
	}
	if len(seen) < total || cs.CatalogBusy(ctx) || len(seen) == 0 && mode == syncAuto && stored > 0 {
		return stats, fmt.Errorf("source %s: the walk saw %d of %d tracks or the server is scanning; nothing removed", id, len(seen), total)
	}
	// A server whose disk is unmounted lists little, and answers as if all
	// were well.
	shrunk := len(seen)*2 < stored && !cut
	if cut {
		log.Warnf("library %s: the lists are longer than the app reads; nothing removed", id)
	}
	if mode != syncAuto {
		pending, err := m.pendingClear(ctx, id, src, batch, leave, follows && !cut, followed, shrunk, len(seen) == 0 && !cut, old == "")
		if err != nil {
			return stats, err
		}
		if pending != nil && cut {
			// A cut sync removes no tracks, so only the favorites are asked about.
			pending.Tracks = 0
		}
		if pending != nil && (mode == syncAsked || pending.Tracks > told.Tracks || pending.Favorites > told.Favorites) {
			return stats, pending
		}
	}
	// The walk leaves favorites alone with the sync off, but lists the follows.
	// Stored before the sweep, which drops artists with neither tracks nor heart.
	if follows && leave && !cut {
		if err := batch.Commit(); err != nil {
			return stats, err
		}
		m.applyFollows(ctx, id, src, account, followed, m.catalogHooks(), mode == syncConfirmed)
	}
	if cut || mode == syncAuto && shrunk {
		if !cut {
			log.Warnf("library %s: the server lists %d tracks, %d are stored; nothing removed", id, len(seen), stored)
		}
		if err := batch.Commit(); err != nil {
			return stats, err
		}
	} else if stats.Removed, err = batch.Finish(ctx); err != nil {
		return stats, err
	}
	// Dated from the walk's start, so that a heart set here meanwhile is newer.
	if !leave {
		if err := m.takeFavorites(ctx, id, src, m.catalogHooks(), mode == syncConfirmed, since); err != nil {
			return stats, err
		}
	}
	if err := m.store.SetCatalogSynced(ctx, id, stamp); err != nil {
		return stats, err
	}
	// Reading the playlists takes a while, and the songs are all there.
	if _, ok := src.(source.Undated); ok {
		m.PublishChanges(ctx)
		m.notePlaylists(ctx, id, src, false)
	}
	return stats, nil
}

// pendingClear says what a sync the user asked for would remove that needs
// their say first, or nil. A first sync has no favorites of the app's to
// take off.
func (m *Manager) pendingClear(ctx context.Context, id string, src source.Source, batch *Batch, leave, follows bool, followed []source.Artist, shrunk, empty, first bool) (*ClearPending, error) {
	p := &ClearPending{Empty: empty, Shrunk: shrunk && !empty}
	if f, ok := src.(source.Favorites); ok && !leave && !first {
		listed, err := f.Favorites(ctx)
		if errors.Is(err, source.ErrSignInRefused) {
			return nil, err
		}
		// Without the list the sync goes on: it decides nothing about favorites.
		if err != nil {
			log.Infof("library %s: favorites: %s", id, logtext.Clean(err.Error()))
		} else if dropped, short, err := m.store.FavoritesShort(ctx, id, listed); err != nil {
			return nil, err
		} else if short {
			p.Favorites = dropped
		}
	}
	if follows && leave && !first {
		if dropped, short, err := m.store.FollowsShort(ctx, id, followed); err != nil {
			return nil, err
		} else if short && !m.believesShort(id, followed) {
			p.Favorites = dropped
		}
	}
	if !shrunk && p.Favorites == 0 {
		return nil, nil
	}
	n, err := batch.Unseen(ctx)
	if err != nil {
		return nil, err
	}
	p.Tracks = n
	if p.Tracks == 0 && p.Favorites == 0 {
		return nil, nil
	}
	return p, nil
}

// pendingMarks says which items have a change queued for the server, which
// outranks what the server says now.
func (m *Manager) pendingMarks(id string) func(kind, itemID string) bool {
	if f := m.pending.Load(); f != nil {
		return func(kind, itemID string) bool { return (*f)(id, kind, itemID) }
	}
	return func(string, string) bool { return false }
}

// storeBrowser reads a synced server's catalog from the index. It is no
// wrapper around the source, which would hide the optional interfaces; ids
// are the server's, so queues and playlists work across the switch.
type storeBrowser struct {
	store *Store
	id    string
}

var (
	_ source.Browser    = storeBrowser{}
	_ source.TrackPager = storeBrowser{}
)

func (b storeBrowser) Artists(ctx context.Context) ([]source.Artist, error) {
	return b.store.Artists(ctx, b.id)
}

func (b storeBrowser) Albums(ctx context.Context, artistID string) ([]source.Album, error) {
	return b.store.Albums(ctx, b.id, artistID)
}

func (b storeBrowser) Album(ctx context.Context, id string) (source.Album, error) {
	return b.store.Album(ctx, b.id, id)
}

func (b storeBrowser) Search(ctx context.Context, query string, limit int) (source.SearchResult, error) {
	return b.store.Search(ctx, b.id, query, limit)
}

func (b storeBrowser) TrackPage(ctx context.Context, q source.TrackQuery) (source.TrackPage, error) {
	return b.store.TrackPage(ctx, b.id, q)
}

// FromIndex says whether a Browser reads the index, which asks nothing of the
// service.
func FromIndex(b source.Browser) bool {
	_, ok := b.(storeBrowser)
	return ok
}

// Browser is what lists a library: the index once its server has a complete
// sync, which needs neither the build nor the server, else the source.
func (m *Manager) Browser(ctx context.Context, id string) (source.Browser, error) {
	if m.store.Synced(ctx, id) {
		m.mu.RLock()
		_, failed := m.errs[id]
		retry := failed || m.down[id] || m.unseenRefusalLocked(id, m.sources[id])
		m.mu.RUnlock()
		// Using a broken library is what retries it.
		if retry {
			m.work.Go(func() { _, _ = m.Get(id) })
		}
		return storeBrowser{m.store, id}, nil
	}
	src, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	b, ok := src.(source.Browser)
	switch {
	case ok:
		return b, nil
	case !m.SyncFavorites(id):
		// The index holds the hearts of a library that can't list anything
		// itself, so the albums among them still open.
		return storeBrowser{m.store, id}, nil
	}
	return nil, fmt.Errorf("source %s does not support browsing", id)
}

const (
	// checkEvery is how stale favorites, recent plays and new music may get.
	checkEvery = 15 * time.Minute
	// walkEvery brings what no check sees: Subsonic ratings, older play
	// counts, a change the gate missed.
	walkEvery = 24 * time.Hour
	// CheckTimeout bounds one check of a library's likes and plays.
	CheckTimeout = 2 * time.Minute
)

// TopicMarks carries favorites and ratings that changed.
const TopicMarks = "marks"

// CatalogHooks is what keeping catalogs current needs from outside.
type CatalogHooks struct {
	// Sync runs a walk (Scan) and publishes how it went.
	Sync func(id string)
	// Flush sends the marks queued for servers that are back.
	Flush func(ctx context.Context)
	// Pending says whether an item has a mark waiting for its server.
	Pending func(lib, kind, id string) bool
	// DropPending forgets the marks waiting for a library's old account.
	DropPending func(lib string)
	// DropPlays forgets the plays waiting for a library's old server or account.
	DropPlays func(lib string)
	// TracksMarked shows favorites set on another device in the queue.
	TracksMarked func(ctx context.Context, lib string, ids []string, favorite bool)
	// WatchMetered says whether the connection is metered and reports
	// changes; nil is never metered.
	WatchMetered func(ctx context.Context, onChange func(bool)) bool
}

type catalogRun struct {
	ctx   context.Context
	hooks CatalogHooks
	// known closes when the connection's meteredness is known.
	known chan struct{}
}

// StartCatalogs keeps server catalogs current until ctx ends or the manager
// closes: a check after each library's ping, and every checkEvery. Nothing
// here waits on a server.
func (m *Manager) StartCatalogs(ctx context.Context, hooks CatalogHooks) {
	ctx, cancel := context.WithCancel(ctx)
	context.AfterFunc(m.ctx, cancel)
	run := &catalogRun{ctx, hooks, make(chan struct{})}
	if hooks.Pending != nil {
		m.pending.Store(&hooks.Pending)
	}
	m.catalog.Store(run)
	m.upOnce.Do(func() { close(m.catalogUp) })
	m.work.Go(func() {
		defer close(run.known)
		if hooks.WatchMetered != nil {
			m.metered.Store(hooks.WatchMetered(ctx, m.metered.Store))
		}
	})
	m.work.Go(func() {
		tick := time.NewTicker(checkEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				m.checkCatalogs(ctx)
			}
		}
	})
}

// checkCatalogs checks every library that is up and pings those that are
// down, whose answer starts their check. A refused one waits for the user.
func (m *Manager) checkCatalogs(ctx context.Context) {
	m.mu.RLock()
	up := map[string]source.Source{}
	for id, src := range m.sources {
		if m.reasonLocked(id).Code == "" {
			up[id] = src
		}
	}
	down := make([]string, 0, len(m.down))
	for id := range m.down {
		down = append(down, id)
	}
	m.mu.RUnlock()
	for id, src := range up {
		m.work.Go(func() { m.catalogCheck(id, src, true) })
	}
	for _, id := range down {
		m.work.Go(func() { m.retry(ctx, id) })
	}
}

// catalogCheck brings a reachable library up to date as far as that is cheap,
// and starts a walk when it has to. force skips the wait between checks: the
// tick itself, and a server that just came back.
func (m *Manager) catalogCheck(id string, src source.Source, force bool) {
	run := m.catalog.Load()
	cs, ok := src.(source.CatalogSync)
	if run == nil || !ok {
		return
	}
	m.mu.Lock()
	skip := m.checks[id] || m.scanning[id] || !force && time.Since(m.checked[id]) < checkEvery
	if !skip {
		m.checks[id] = true
		m.checked[id] = time.Now()
	}
	m.mu.Unlock()
	if skip {
		return
	}
	defer func() {
		m.mu.Lock()
		delete(m.checks, id)
		m.mu.Unlock()
	}()
	select {
	case <-run.known:
	case <-run.ctx.Done():
		return
	}
	ctx, cancel := context.WithTimeout(run.ctx, CheckTimeout)
	defer cancel()
	// An old account's rows that an account change couldn't clear go first.
	if m.forgetAccount(ctx, src.Library()) != nil || m.settle(ctx, id) != nil {
		return
	}
	if m.store.Synced(ctx, id) {
		// First, so a queued change is on the server before its marks are read.
		if run.hooks.Flush != nil {
			run.hooks.Flush(ctx)
		}
		if err := m.refreshMarks(ctx, id, src, run.hooks); errors.Is(err, source.ErrSignInRefused) {
			m.retry(run.ctx, id)
			return
		}
	}
	due, err := m.walkDue(ctx, id, cs)
	m.watchCaps() // the check may have found the music gone, or back
	if errors.Is(err, source.ErrSignInRefused) {
		m.retry(run.ctx, id)
		return
	}
	if due && run.hooks.Sync != nil {
		run.hooks.Sync(id)
		return
	}
	// A walk of the playlists that was cut off goes on.
	if _, ok := src.(source.Undated); ok && err == nil && !m.metered.Load() {
		m.notePlaylists(ctx, id, src, true)
	}
}

// refreshMarks takes other devices' favorites and plays between walks. A call
// the server refused ends it, and is what it returns: the next one would be
// one more failed sign-in.
func (m *Manager) refreshMarks(ctx context.Context, id string, src source.Source, hooks CatalogHooks) error {
	account := m.account(id)
	if err := m.takeFavorites(ctx, id, src, hooks, false, 0); errors.Is(err, source.ErrSignInRefused) {
		return err
	}
	if r, ok := src.(source.RecentPlays); ok {
		tracks, err := r.RecentPlays(ctx)
		if errors.Is(err, source.ErrSignInRefused) {
			return err
		}
		if err != nil {
			log.Infof("library %s: recent plays: %s", id, logtext.Clean(err.Error()))
			return nil
		}
		m.optMu.Lock()
		if m.current(id, src, account) {
			err = m.store.ApplyPlays(ctx, id, tracks)
		}
		m.optMu.Unlock()
		if err != nil {
			log.Warnf("library %s: store play counts: %v", id, err)
		}
	}
	return nil
}

// catalogHooks are the hooks the catalogs run with, none before they start.
func (m *Manager) catalogHooks() CatalogHooks {
	if run := m.catalog.Load(); run != nil {
		return run.hooks
	}
	return CatalogHooks{}
}

// takeFavorites stores the service's likes, or only its follows with Sync
// favorites off. Only a forced one takes a list
// too short to believe. An error other than a refusal is logged, and is what
// a forced one returns. Likes the service gives no date for get dated, or the
// time of this read when that is 0.
func (m *Manager) takeFavorites(ctx context.Context, id string, src source.Source, hooks CatalogHooks, force bool, dated int64) error {
	if !m.SyncFavorites(id) {
		return m.takeFollows(ctx, id, src, hooks, force)
	}
	f, ok := src.(source.Favorites)
	if !ok {
		return nil
	}
	since := time.Now().Unix()
	account := m.account(id)
	waiting := m.waitingMarks(ctx, id)
	listed, err := f.Favorites(ctx)
	if errors.Is(err, source.ErrSignInRefused) {
		return err
	}
	if err != nil {
		log.Infof("library %s: favorites: %s", id, logtext.Clean(err.Error()))
		if force {
			return err
		}
		return nil
	}
	m.marked(ctx, id, m.applyFavorites(ctx, id, src, account, listed, since, cmp.Or(dated, since), waiting, force), hooks)
	return nil
}

// waitingMarks lists the items with a change queued for the server now. One
// sent while the service's likes are read can be missing from them, and is no
// longer queued once they are applied.
func (m *Manager) waitingMarks(ctx context.Context, id string) map[MarkRef]bool {
	f := m.pending.Load()
	if f == nil {
		return nil
	}
	marked, err := m.store.Marked(ctx, id)
	if err != nil {
		log.Warnf("library %s: read marks: %v", id, err)
		return nil
	}
	waiting := map[MarkRef]bool{}
	for _, r := range marked {
		if (*f)(id, r.Kind, r.ID) {
			waiting[r] = true
		}
	}
	return waiting
}

// keptMarks says which items keep their marks over what the server says: those
// queued now and those that were when the server's answer was read.
func (m *Manager) keptMarks(id string, waiting map[MarkRef]bool) func(kind, itemID string) bool {
	pending := m.pendingMarks(id)
	return func(kind, itemID string) bool { return waiting[MarkRef{kind, itemID}] || pending(kind, itemID) }
}

// current says whether what src read since the account count was taken
// still belongs to the library: no account change came, and src is still
// the library's source rather than one an edit replaced.
func (m *Manager) current(id string, src source.Source, account int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.accounts[id] == account && m.sources[id] == src
}

// applyFavorites stores the service's likes unless Sync favorites went off
// or the account changed while they were read; neither can happen in between.
// An item that was waiting when the read began keeps its mark. Only a forced
// one takes a list too short to believe.
func (m *Manager) applyFavorites(ctx context.Context, id string, src source.Source, account int, listed source.SearchResult, since, dated int64, waiting map[MarkRef]bool, force bool) []MarkChange {
	if !m.optMu.LockLive(ctx) {
		return nil
	}
	defer m.optMu.Unlock()
	if !m.SyncFavorites(id) || !m.current(id, src, account) {
		return nil
	}
	changes, err := m.store.ApplyFavorites(ctx, id, listed, since, m.keptMarks(id, waiting), force)
	if err == nil {
		err = m.store.OrderFavorites(ctx, id, listed, dated)
	}
	if err != nil {
		log.Warnf("library %s: store favorites: %v", id, err)
	}
	return changes
}

// marked tells the hearts outside the lists (the queue, live results) of
// favorites that changed other than by a heart here. A sync can change
// thousands, so each kind and value goes out as one event with "ids".
func (m *Manager) marked(ctx context.Context, lib string, changes []MarkChange, hooks CatalogHooks) {
	type group struct {
		kind     string
		favorite bool
	}
	var order []group
	ids := map[group][]string{}
	for _, c := range changes {
		g := group{c.Kind, c.Favorite}
		if _, ok := ids[g]; !ok {
			order = append(order, g)
		}
		ids[g] = append(ids[g], c.ID)
	}
	for _, g := range order {
		m.emit(TopicMarks, map[string]any{"library": lib, "kind": g.kind, "ids": ids[g], "favorite": g.favorite})
		if g.kind == source.ItemTrack && hooks.TracksMarked != nil {
			hooks.TracksMarked(ctx, lib, ids[g], g.favorite)
		}
	}
}

// walkDue asks the gate and says whether a walk should start by itself. The
// error is the gate's.
func (m *Manager) walkDue(ctx context.Context, id string, cs source.CatalogSync) (bool, error) {
	stamp, last, err := m.store.CatalogState(ctx, id)
	if err != nil {
		log.Warnf("library %s: catalog state: %v", id, err)
		return false, nil
	}
	changed, next, err := cs.CatalogChanged(ctx, syncStamp(stamp))
	if err != nil {
		log.Infof("library %s: catalog check: %s", id, logtext.Clean(err.Error()))
		return false, err
	}
	if !changed && last > 0 && time.Since(time.Unix(last, 0)) < walkEvery {
		if err := m.store.SetCatalogStamp(ctx, id, next); err != nil {
			log.Warnf("library %s: catalog stamp: %v", id, err)
		}
		return false, nil
	}
	m.mu.RLock()
	wait := m.nextWalk[id]
	m.mu.RUnlock()
	return !m.metered.Load() && time.Now().After(wait), nil
}

// startCatalogCheck pings a library that was just added, which leads to its
// first sync, or to none while its server is down.
func (m *Manager) startCatalogCheck(lib source.Library) {
	if run := m.catalog.Load(); run != nil {
		m.work.Go(func() { m.check(run.ctx, lib) })
	}
}

// MarkChanged shows a favorite or rating a server took, or will take, in the
// index at once. A local library keeps its own.
func (m *Manager) MarkChanged(ctx context.Context, lib, kind, id string, favorite *bool, rating *int) {
	if !m.Server(lib) {
		return
	}
	if err := m.store.SetMark(ctx, lib, kind, id, favorite, rating); err != nil {
		log.Warnf("library %s: store a mark: %s", lib, logtext.Clean(err.Error()))
	}
	if favorite != nil && *favorite && !m.addExpected(ctx, lib, kind, id) {
		m.work.Go(func() { m.indexFavorite(m.ctx, lib, kind, id) })
	}
}

// indexFavorite gives a favorite the index doesn't hold, such as a search
// result, its row, since Favorites lists only indexed items. A server that
// keeps its favorites in its library would bring the row with its next sync,
// which may be a quarter of an hour away; one whose hearts stay in the app
// has no such sync before its first.
func (m *Manager) indexFavorite(ctx context.Context, lib, kind, id string) {
	if m.indexed(ctx, lib, kind, id) || !m.store.Synced(ctx, lib) && m.SyncFavorites(lib) {
		return
	}
	src, err := m.get(lib)
	if err != nil {
		return
	}
	switch kind {
	case source.ItemTrack:
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, source.CallTimeout)
		defer cancel()
		var t source.Track
		if t, err = src.Track(ctx, id); err == nil {
			t.Favorite = true
			err = m.store.AddServerTrack(ctx, lib, t)
		}
	case source.ItemAlbum:
		var a source.Album
		if a, err = liveAlbum(ctx, src, id); err == nil {
			a.Favorite = true
			// With sync off the service hasn't saved it, so it isn't one of its albums.
			err = m.store.AddServerAlbum(ctx, lib, a, m.SyncFavorites(lib))
		}
	case source.ItemArtist:
		c, ok := src.(source.OnlineCatalog)
		if !ok {
			return
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, source.CallTimeout)
		defer cancel()
		var page source.ArtistPage
		if page, err = c.CatalogArtist(source.WithWhole(ctx), id); err == nil {
			page.Artist.Favorite = true
			err = m.store.AddServerArtist(ctx, lib, page.Artist)
		}
	}
	if err != nil {
		log.Warnf("library %s: index a favorite %s: %s", lib, kind, logtext.Clean(err.Error()))
	}
}

// indexed says whether the index holds the item.
func (m *Manager) indexed(ctx context.Context, lib, kind, id string) bool {
	var err error
	switch kind {
	case source.ItemTrack:
		_, err = m.store.Track(ctx, lib, id)
	case source.ItemAlbum:
		_, err = m.store.Album(ctx, lib, id)
	case source.ItemArtist:
		_, err = m.store.ArtistInfo(ctx, lib, id)
	default:
		return true
	}
	return !errors.Is(err, source.ErrNotFound)
}

// liveAlbum asks the server's browser for an album, then its online catalog.
func liveAlbum(ctx context.Context, src source.Source, id string) (source.Album, error) {
	var a source.Album
	err := fmt.Errorf("source can't open album %s: %w", id, source.ErrNotFound)
	if b, ok := src.(source.Browser); ok {
		bctx, cancel := context.WithTimeout(ctx, source.CallTimeout)
		defer cancel()
		if a, err = b.Album(bctx, id); err == nil {
			return a, nil
		}
	}
	if c, ok := src.(source.OnlineCatalog); ok {
		cctx, cancel := context.WithTimeout(ctx, source.CallTimeout)
		defer cancel()
		return c.CatalogAlbum(cctx, id)
	}
	return a, err
}

// PlayCounted shows a play a server took in the index at once.
func (m *Manager) PlayCounted(ctx context.Context, lib, id string, at time.Time) {
	if err := m.store.AddPlay(ctx, lib, id, at.Unix()); err != nil {
		log.Warnf("library %s: store a play: %v", lib, err)
	}
}
