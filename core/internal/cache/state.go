package cache

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

const (
	codeFailed = "keepFailed"
	// codeFull is the size limit holding up downloads.
	codeFull = "storageFull"
)

// itemKinds are the rules for one item, which the UI shows on its page.
var itemKinds = []string{KindAlbum, KindArtist, KindPlaylist}

// listKey names a rule in one library.
type listKey struct{ library, key string }

// listing is the last read of what a rule covers.
type listing struct {
	running bool
	at      time.Time
	// code is why it failed, "" when it didn't; gone says that there is no such
	// item.
	code string
	gone bool
	// failures counts the failed reads in a row.
	failures int
	// limited says that the service has more tracks than it listed.
	limited bool
	// empty is a playlist that came without tracks although it has copies; asked
	// says that recheck asks for it again.
	empty, asked bool
	// doubted says that the list was too short to believe yet.
	doubted bool
}

// errEmpty is a service's first empty answer for a playlist with copies. Only
// the second, some time after, counts: it can be a fault of the service.
var errEmpty = source.CodeError{Code: "noTracks", Message: "the service sent no tracks"}

// doubtEmpty is errEmpty for an answer that isn't to be trusted yet.
func (c *Cache) doubtEmpty(ctx context.Context, src source.Source, k listKey, kind string, tracks []source.Track) error {
	if _, online := src.(source.OnlineCatalog); !online || kind != KindPlaylist || len(tracks) > 0 {
		return nil
	}
	c.mu.Lock()
	l := c.lists[k]
	c.mu.Unlock()
	if l.empty && l.asked {
		return nil
	}
	ids, err := column(ctx, c.db, "SELECT id FROM covers WHERE library_id = ? AND rule = ? LIMIT 1", k.library, k.key)
	if err != nil || len(ids) == 0 {
		return err
	}
	return errEmpty
}

// miss is a track a rule wants whose download failed.
type miss struct {
	track source.Track
	count int
	// next is when it is tried again.
	next time.Time
}

// passing says whether a download that failed with err may work soon.
func passing(err error) bool {
	var network net.Error
	var reply interface{ HTTPStatus() int }
	switch {
	case errors.Is(err, errKeepsFailing), errors.Is(err, transfer.ErrBroken), errors.Is(err, transfer.ErrStalled), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, source.ErrTimedOut), errors.Is(err, source.ErrStreamRefused), errors.Is(err, source.ErrNoConnection), errors.Is(err, source.ErrSignInRefused):
		return true
	case errors.As(err, &reply):
		return reply.HTTPStatus() >= http.StatusInternalServerError || reply.HTTPStatus() == http.StatusTooManyRequests
	}
	return errors.As(err, &network)
}

// missed has recheck try a rule's track again: soon when that may help, and
// less and less often.
func (c *Cache) missed(t source.Track, err error) {
	first := holdoff.RecheckEvery
	if passing(err) {
		first = c.recheckTick
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.misses[t.Ref()]
	m.track, m.count = t, m.count+1
	m.next = time.Now().Add(holdoff.Backoff(m.count, first, holdoff.RecheckEvery))
	c.misses[t.Ref()] = m
}

// retryMissed queues the missed tracks whose time has come.
func (c *Cache) retryMissed(now time.Time) {
	var due []source.Track
	c.mu.Lock()
	for ref, m := range c.misses {
		switch {
		case !c.wanted[ref]:
			delete(c.misses, ref)
		case !now.Before(m.next):
			due = append(due, m.track)
		}
	}
	c.mu.Unlock()
	c.enqueue(due, true)
}

var errKeepsFailing = source.CodeError{Code: codeFailed, Message: "the server keeps failing with it"}

// away counts err when it is a server that can't be reached: the library and
// the track wait then. ok is false for any other err, out says that the server
// works for other tracks. A service with a gate tells itself whether it is
// there.
func (c *Cache) away(ref source.Ref, err error) (out, ok bool) {
	v, ok := c.board.Away(&c.tally, ref.Library, ref, err, c.cfg.Libraries.Gated(ref.Library),
		func() bool { return c.cfg.Libraries.Answers(c.ctx, ref.Library) })
	if ok && !v.Out {
		c.board.HoldTrack(ref, source.ErrNoConnection.Code, v.Wait)
	}
	return v.Out, ok
}

// nextList numbers a listing as it starts: one that started earlier never
// writes over what a later one wrote.
func (c *Cache) nextList() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listSeq++
	return c.listSeq
}

func (c *Cache) listStarts(k listKey) uint64 {
	n := c.nextList()
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.lists[k]
	l.running = true
	c.lists[k] = l
	return n
}

func (c *Cache) listEnded(k listKey, n uint64, limited bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.written[k] > n {
		return
	}
	l := listing{at: time.Now(), limited: limited, empty: errors.Is(err, errEmpty)}
	if err != nil {
		l.failures, l.limited = c.lists[k].failures+1, c.lists[k].limited
		l.gone = errors.Is(err, source.ErrNotFound) || errors.Is(err, source.ErrUnsupported)
		l.code = source.CodeOf(err, codeFailed)
	}
	c.lists[k] = l
}

// forgetLists drops what is known of the lists of rules that are gone.
func (c *Cache) forgetLists(gone func(listKey) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.lists, func(k listKey, _ listing) bool { return gone(k) })
	maps.DeleteFunc(c.albums, func(k listKey, _ map[string]albumRead) bool { return gone(k) })
}

// recheckLoop keeps the rules of libraries that never sync current, and tries
// again what failed: lists and downloads.
func (c *Cache) recheckLoop(ctx context.Context) {
	t := time.NewTicker(c.recheckTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.recheck(ctx, time.Now())
		}
	}
}

func (c *Cache) recheck(ctx context.Context, now time.Time) {
	c.retryMissed(now)
	due := map[string]map[string]bool{}
	c.mu.Lock()
	rules := slices.Clone(c.ruleList)
	c.mu.Unlock()
	// A rule can also have moved to another library, or gone during its sync.
	c.forgetLists(func(k listKey) bool {
		return !slices.ContainsFunc(rules, func(r Rule) bool { return r.key() == k.key && (r.Library == "" || r.Library == k.library) })
	})
	c.mu.Lock()
	lists := maps.Clone(c.lists)
	c.mu.Unlock()
	for k, l := range lists {
		if l.running || l.at.IsZero() {
			continue
		}
		age := now.Sub(l.at)
		retry := l.failures > 0 && age >= holdoff.Backoff(l.failures, c.recheckTick, holdoff.RecheckEvery)
		// Favorites bring their own news, and nothing without a sync lists all.
		_, isItem := itemOf(k.library, k.key)
		again := l.doubted && age >= holdoff.RecheckEvery
		if !retry && !again && (!isItem || age < holdoff.RecheckEvery || !c.cfg.Libraries.NeverSyncs(k.library)) {
			continue
		}
		if due[k.library] == nil {
			due[k.library] = map[string]bool{}
		}
		due[k.library][k.key] = true
		c.mu.Lock()
		l = c.lists[k]
		l.asked = true
		c.lists[k] = l
		c.mu.Unlock()
	}
	for lib, keys := range due {
		c.Sync(ctx, lib, func(k string) bool { return keys[k] })
	}
}

// skip remembers why a track has no copy, until it gets one or is asked for
// again.
func (c *Cache) skip(ctx context.Context, ref source.Ref, err error) {
	if _, err := c.db.ExecContext(ctx, "INSERT OR REPLACE INTO skipped (library_id, id, code) VALUES (?, ?, ?)",
		ref.Library, ref.ID, source.CodeOf(err, codeFailed)); err != nil {
		log.Warnf("cache: %v", err)
	}
}

func (c *Cache) unskip(ctx context.Context, ref source.Ref) {
	if _, err := c.db.ExecContext(ctx, "DELETE FROM skipped WHERE library_id = ? AND id = ?", ref.Library, ref.ID); err != nil {
		log.Warnf("cache: %v", err)
	}
}

// itemOf is the item a covers key stands for.
func itemOf(lib, key string) (transfer.Ref, bool) {
	r := refOf(key)
	if r.Local {
		lib = ""
	}
	return transfer.Ref{Library: lib, Kind: r.Kind, ID: r.ID}, !r.Global && slices.Contains(itemKinds, r.Kind)
}

// touch reports tracks that changed, with the items they belong to.
func (c *Cache) touch(refs ...source.Ref) { c.notify.Touch(nil, refs...) }

// report publishes what changed; see transfer.Notifier.
func (c *Cache) report(items []transfer.Ref, tracks []source.Ref, stale bool) {
	if c.cfg.Publish == nil || c.ctx.Err() != nil || !c.listening() {
		return
	}
	for _, ref := range tracks {
		keys, err := column(c.ctx, c.db, "SELECT rule FROM covers WHERE library_id = ? AND id = ?", ref.Library, ref.ID)
		if err != nil {
			return
		}
		for _, k := range keys {
			if it, ok := itemOf(ref.Library, k); ok && !slices.Contains(items, it) {
				items = append(items, it)
			}
		}
	}
	if stale {
		items = append(items, c.keptItems()...)
	}
	st, err := c.State(c.ctx, items, tracks)
	if err != nil {
		if c.ctx.Err() == nil {
			log.Warnf("cache: %v", err)
		}
		return
	}
	c.cfg.Publish(TopicState, transfer.Event{State: st, Stale: stale})
}

// listening says whether anyone follows the progress; working it out takes
// several queries.
func (c *Cache) listening() bool {
	return c.cfg.HasSubscriber == nil || c.cfg.HasSubscriber(TopicState)
}

// keptItems lists every item a rule keeps.
func (c *Cache) keptItems() []transfer.Ref {
	var out []transfer.Ref
	c.mu.Lock()
	for _, r := range c.ruleList {
		if slices.Contains(itemKinds, r.Kind) {
			out = append(out, transfer.Ref{Library: r.Library, Kind: r.Kind, ID: r.ID})
		}
	}
	c.mu.Unlock()
	for _, id := range c.localPlaylists() {
		out = append(out, transfer.Ref{Kind: KindPlaylist, ID: id})
	}
	return out
}

// queueState is where the queued downloads stand.
type queueState struct {
	current source.Ref
	// queued has the code of what holds each track up, "" when it can go on or
	// only waits for its turn.
	queued map[source.Ref]string
	full   bool
	// syncing are the libraries whose rules are being read, or haven't been yet;
	// away has the code of those that don't work.
	syncing map[string]bool
	away    map[string]string
}

func (c *Cache) queueState(ctx context.Context) queueState {
	q := queueState{queued: map[source.Ref]string{}, syncing: map[string]bool{}, away: map[string]string{}}
	infos, err := c.cfg.Libraries.List(ctx)
	if err != nil {
		log.Warnf("cache: %v", err)
	}
	metered := c.meteredHold(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, info := range infos {
		q.away[info.ID] = info.ErrorCode
		if !info.Enabled {
			q.away[info.ID] = library.CodeLibraryOff
		}
		q.syncing[info.ID] = c.syncs[info.ID] > 0 || !c.synced[info.ID]
	}
	q.full = c.full
	if c.current != nil {
		q.current = c.current.track.Ref()
	}
	for _, j := range c.queue {
		ref := j.track.Ref()
		q.queued[ref], _ = c.board.Waits(ref)
		if metered(j) {
			q.queued[ref] = codeMetered
		}
	}
	return q
}

// track says where a covered track without a copy stands. One that was deleted
// by hand is Idle until the next sync brings it back.
func (q queueState) track(ref source.Ref, skipped string) transfer.Track {
	code, queued := q.queued[ref]
	switch {
	case ref == q.current:
		return transfer.Track{Ref: ref, State: transfer.Active}
	case queued:
		return transfer.Track{Ref: ref, State: transfer.Pending, Code: code}
	case skipped != "":
		return transfer.Track{Ref: ref, State: transfer.Skipped, Code: skipped}
	case q.full:
		return transfer.Track{Ref: ref, State: transfer.Pending, Code: codeFull}
	case q.away[ref.Library] != "":
		return transfer.Track{Ref: ref, State: transfer.Pending, Code: q.away[ref.Library]}
	case q.syncing[ref.Library]:
		return transfer.Track{Ref: ref, State: transfer.Pending}
	}
	return transfer.Track{Ref: ref, State: transfer.Idle}
}

// State says how far items are and whether tracks are kept on this device.
func (c *Cache) State(ctx context.Context, items []transfer.Ref, tracks []source.Ref) (transfer.State, error) {
	st := transfer.State{Items: make([]transfer.Item, 0, len(items)), Tracks: make([]transfer.Track, 0, len(tracks))}
	q := c.queueState(ctx)
	for _, ref := range items {
		it, err := c.itemState(ctx, q, ref)
		if err != nil {
			return st, err
		}
		st.Items = append(st.Items, it)
	}
	for _, ref := range tracks {
		t, err := c.trackState(ctx, q, ref)
		if err != nil {
			return st, err
		}
		st.Tracks = append(st.Tracks, t)
	}
	return st, nil
}

func (c *Cache) trackState(ctx context.Context, q queueState, ref source.Ref) (transfer.Track, error) {
	t := transfer.Track{Ref: ref, State: transfer.Idle}
	keys, err := column(ctx, c.db, "SELECT rule FROM covers WHERE library_id = ? AND id = ? AND static ORDER BY rule", ref.Library, ref.ID)
	if err != nil || len(keys) == 0 {
		return t, err
	}
	var copied bool
	var skipped string
	err = c.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM entries WHERE library_id = ?1 AND id = ?2),
		coalesce((SELECT code FROM skipped WHERE library_id = ?1 AND id = ?2), '')`, ref.Library, ref.ID).Scan(&copied, &skipped)
	if err != nil {
		return t, err
	}
	if copied {
		t.State = transfer.Done
	} else {
		t = q.track(ref, skipped)
	}
	for _, k := range keys {
		if kind := refOf(k).Kind; !slices.Contains(t.By, kind) {
			t.By = append(t.By, kind)
		}
	}
	return t, nil
}

func (c *Cache) itemState(ctx context.Context, q queueState, ref transfer.Ref) (transfer.Item, error) {
	it := transfer.Item{Ref: ref, State: transfer.Idle}
	if ref.Kind == source.ItemTrack {
		t, err := c.trackState(ctx, q, source.Ref{Library: ref.Library, ID: ref.ID})
		if err != nil || t.State == transfer.Idle || !slices.Contains(t.By, keptKey) {
			return it, err
		}
		it.Total = 1
		it.Add(t)
		it.Settle()
		return it, nil
	}
	key := Rule{Kind: ref.Kind, ID: ref.ID, Library: ref.Library}.key()
	if ref.Library == "" {
		key = localPrefix + ref.ID
	}
	if !slices.Contains(c.keptItems(), ref) {
		return it, nil
	}
	if ref.Library != "" {
		it.Name = c.ruleName(ctx, Rule{Kind: ref.Kind, ID: ref.ID, Library: ref.Library})
	}
	rows, err := c.db.QueryContext(ctx, `SELECT c.library_id, c.id, e.id IS NOT NULL, coalesce(s.code, '') FROM covers c
		LEFT JOIN entries e USING (library_id, id) LEFT JOIN skipped s USING (library_id, id)
		WHERE c.rule = ?1 AND (?2 = '' OR c.library_id = ?2)`, key, ref.Library)
	if err != nil {
		return it, err
	}
	defer rows.Close()
	for rows.Next() {
		var t source.Ref
		var copied bool
		var skipped string
		if err := rows.Scan(&t.Library, &t.ID, &copied, &skipped); err != nil {
			return it, err
		}
		it.Total++
		if copied {
			it.Add(transfer.Track{State: transfer.Done})
			continue
		}
		it.Add(q.track(t, skipped))
	}
	if err := rows.Err(); err != nil {
		return it, err
	}
	k := listKey{ref.Library, key}
	c.mu.Lock()
	it.Limited = c.lists[k].limited
	c.mu.Unlock()
	if it.Total == 0 && ref.Library != "" {
		c.listState(q, &it, k)
	}
	it.Settle()
	return it, nil
}

// listState is the state of an item with no known tracks.
func (c *Cache) listState(q queueState, it *transfer.Item, k listKey) {
	c.mu.Lock()
	l := c.lists[k]
	c.mu.Unlock()
	switch {
	case q.away[k.library] != "":
		it.State, it.Code = transfer.Waiting, q.away[k.library]
	case l.gone:
		it.State, it.Code = transfer.Failed, l.code
	case l.code != "" && !l.running:
		it.State, it.Code = transfer.Waiting, l.code
	case l.running, l.at.IsZero():
		it.State = transfer.Active
	}
}
