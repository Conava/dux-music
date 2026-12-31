package ytmusic

import (
	"cmp"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/aifilter"
)

const (
	// labelBudget is how long an answer waits for the AI labels of its
	// tracks; a track still unknown then is shown, and stays shown.
	labelBudget = time.Second

	// aiListPath is where a harness base serves the blocklist.
	aiListPath = "/aislist/blocklist.txt"
)

var (
	_ source.AIFilter  = (*discovery)(nil)
	_ source.SongRadio = (*discovery)(nil)
	_ source.AIMarker  = (*discovery)(nil)

	// filters are the open blocklists and label checkers by cache directory and
	// base address; saving a library builds a new Source on the same ones.
	filters = struct {
		sync.Mutex
		byKey map[string]*sharedFilter
	}{byKey: map[string]*sharedFilter{}}
)

// sharedFilter is closed when the last Source using it is.
type sharedFilter struct {
	list   *aifilter.List
	checks *aifilter.Checker
	link   *link.Link

	key string
	// users and closed are guarded by filters; no users means it is closing,
	// and closed says when it has.
	users  int
	closed chan struct{}
}

// filterFor gives the filter of the cache directory and base address to one
// more Source, which calls release when it closes.
func filterFor(env source.Env, base string) *sharedFilter {
	key := env.CacheDir + "\n" + base
	for {
		filters.Lock()
		f := filters.byKey[key]
		switch {
		case f == nil:
			f = newFilter(env, base)
			f.key, f.closed = key, make(chan struct{})
			filters.byKey[key] = f
		case f.users == 0:
			filters.Unlock()
			// Its last verdicts are being written; the next one reads them.
			<-f.closed
			continue
		}
		f.users++
		filters.Unlock()
		return f
	}
}

func (f *sharedFilter) release() {
	filters.Lock()
	f.users--
	last := f.users == 0
	filters.Unlock()
	if !last {
		return
	}
	var wg sync.WaitGroup
	wg.Go(f.list.Close)
	wg.Go(f.checks.Close)
	wg.Wait()
	// A request cancelled while it was dialing leaves its connection behind.
	f.link.Close()
	filters.Lock()
	delete(filters.byKey, f.key)
	filters.Unlock()
	close(f.closed)
}

func newFilter(env source.Env, base string) *sharedFilter {
	dir := ""
	if env.CacheDir != "" {
		dir = filepath.Join(env.CacheDir, "aifilter")
	}
	listURL, origin := aifilter.ListURL, accountURL
	if base != "" {
		listURL, origin = strings.TrimRight(base, "/")+aiListPath, base
	}
	// The filter has a link of its own: a rate limit on its requests must not
	// hold the search, browse and Home requests, and the reverse.
	lk := link.New()
	lk.HoldOn429()
	allowed := func() bool { return env.AIChecks == nil || env.AIChecks() }
	// to the list, not being allowed is one more reason to wait
	waits := func() bool { return !allowed() || env.Metered != nil && env.Metered() }
	return &sharedFilter{
		link: lk,
		list: aifilter.NewList(aifilter.ListOptions{URL: listURL, Dir: dir, Client: &http.Client{Transport: lk, Timeout: 60 * time.Second}, Metered: waits}),
		checks: aifilter.NewChecker(aifilter.CheckerOptions{Client: &http.Client{Transport: lk}, Base: origin,
			Lang: source.SystemLanguage(), Region: systemRegion(), Dir: dir, Metered: env.Metered, Allowed: allowed}),
	}
}

// systemRegion is the upper-case country of the locale ("de_DE.UTF-8"), empty when it has none.
func systemRegion() string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		_, rest, ok := strings.Cut(os.Getenv(v), "_")
		rest, _, _ = strings.Cut(rest, ".")
		if ok && len(rest) == 2 {
			return strings.ToUpper(rest)
		}
	}
	return ""
}

// hider takes what the service suggests or finds out of an answer while
// hiding AI-generated music is on: artists on the blocklist with their tracks
// and albums, and tracks the service labels. What isn't known leaves a track
// in, saved tracks stay, and playlists and pages opened directly never pass
// through it.
type hider struct {
	enabled atomic.Bool
	*sharedFilter
	// budget is how long an answer waits for labels; zero is labelBudget.
	budget time.Duration
	// saved says a track is in favorites or a playlist; nil knows none.
	saved func(id string) bool
}

func (h *hider) active() bool { return h != nil && h.enabled.Load() }

func (h *hider) listed(id string) bool { return id != "" && h.list.Listed(id) }

// hidesArtist says whether an artist is on the blocklist or its checked tracks
// show it as AI.
func (h *hider) hidesArtist(a source.Artist) bool { return h.listed(a.ID) || h.checks.ArtistAI(a.ID) }

func (h *hider) hidesRefs(primary string, refs []source.ArtistRef) bool {
	if h.listed(primary) {
		return true
	}
	for _, r := range refs {
		if h.listed(r.ID) {
			return true
		}
	}
	return false
}

// hidesTrack is aiTrack for what may be left out: a track in favorites or a
// playlist never is.
func (h *hider) hidesTrack(t source.Track) bool {
	return h.aiTrack(t) && (h.saved == nil || !h.saved(t.ID))
}

// aiTrack is true for a track known to be labelled, or by a listed artist or
// one the checks show as AI. Only the primary artist counts for the latter.
func (h *hider) aiTrack(t source.Track) bool {
	return h.checks.Known(t.ID) == aifilter.AI || h.hidesRefs(t.ArtistID, t.Artists) || h.checks.ArtistAI(t.ArtistID)
}

// hidesAlbum is true for an album by a listed artist or one the checks show as
// AI, and for one whose checked tracks are all labelled.
func (h *hider) hidesAlbum(a source.Album) bool {
	return h.hidesRefs(a.ArtistID, a.Artists) || h.checks.ArtistAI(a.ArtistID) || h.checks.AlbumAI(a.ID)
}

// tracks, albums and artists return the list as it is when nothing leaves.
func (h *hider) tracks(in []source.Track) []source.Track {
	if !h.active() {
		return in
	}
	return dropIf(in, h.hidesTrack)
}

func (h *hider) albums(in []source.Album) []source.Album {
	if !h.active() {
		return in
	}
	return dropIf(in, h.hidesAlbum)
}

func (h *hider) artists(in []source.Artist) []source.Artist {
	if !h.active() {
		return in
	}
	return dropIf(in, h.hidesArtist)
}

func dropIf[T any](in []T, drop func(T) bool) []T {
	var out []T
	for i, v := range in {
		if drop(v) {
			if out == nil {
				out = append(make([]T, 0, len(in)), in[:i]...)
			}
			continue
		}
		if out != nil {
			out = append(out, v)
		}
	}
	if out == nil {
		return in
	}
	return out
}

func (h *hider) shelfItems(sh source.Shelf) source.Shelf {
	sh.Items = dropIf(sh.Items, func(it source.ShelfItem) bool {
		switch {
		case it.Track != nil:
			return h.hidesTrack(*it.Track)
		case it.Album != nil:
			return h.hidesAlbum(*it.Album)
		case it.Artist != nil:
			return h.hidesArtist(*it.Artist)
		}
		return false
	})
	return sh
}

// shelf checks the tracks of a shelf, then drops what is hidden.
func (h *hider) shelf(ctx context.Context, sh source.Shelf) source.Shelf {
	return h.shelves(ctx, []source.Shelf{sh})[0]
}

// shelfFirst is how many tracks of a shelf are checked before it is shown:
// about what is on screen. The rest queue behind everything else.
const shelfFirst = 12

func (h *hider) shelves(ctx context.Context, in []source.Shelf) []source.Shelf {
	return h.shelvesChecking(ctx, in, shelfFirst)
}

// page is a shelf opened as a list of its own, "See all": every track is
// checked before it is shown.
func (h *hider) page(ctx context.Context, sh source.Shelf) source.Shelf {
	return h.shelvesChecking(ctx, []source.Shelf{sh}, 0)[0]
}

// shelvesChecking checks the first n tracks of each shelf (all when n is 0)
// and queues the rest, then drops what is hidden.
func (h *hider) shelvesChecking(ctx context.Context, in []source.Shelf, n int) []source.Shelf {
	if !h.on(ctx) {
		return in
	}
	var first, rest []source.Track
	for _, sh := range in {
		count := 0
		for _, it := range sh.Items {
			if it.Track == nil {
				continue
			}
			if count++; n == 0 || count <= n {
				first = append(first, *it.Track)
			} else {
				rest = append(rest, *it.Track)
			}
		}
	}
	h.queue(rest)
	h.verify(ctx, first, aifilter.Display)
	out := make([]source.Shelf, len(in))
	for i, sh := range in {
		out[i] = h.shelfItems(sh)
		out[i].Unchecked = h.anyUnchecked(out[i])
	}
	return out
}

// anyUnchecked says whether a shelf keeps a track nobody has checked.
func (h *hider) anyUnchecked(sh source.Shelf) bool {
	return slices.ContainsFunc(sh.Items, func(it source.ShelfItem) bool {
		return it.Track != nil && h.checks.Known(it.Track.ID) == aifilter.Unknown
	})
}

// artistPage filters a page the user didn't open on a listed artist.
func (h *hider) artistPage(ctx context.Context, p source.ArtistPage) source.ArtistPage {
	if !h.onFor(ctx, p.Artist.ID) {
		return p
	}
	h.verify(ctx, p.TopTracks, aifilter.Display)
	p.TopTracks = h.tracks(p.TopTracks)
	p.Related = h.artists(p.Related)
	p.Sections = append([]source.ArtistSection(nil), p.Sections...)
	for i := range p.Sections {
		p.Sections[i].Albums = h.albums(p.Sections[i].Albums)
	}
	return p
}

// onFor is on for a read of one artist's own page, which stays whole when the
// artist is on the blocklist or shows as AI: the user went there.
func (h *hider) onFor(ctx context.Context, artist string) bool {
	return h.on(ctx) && !h.listed(artist) && !h.checks.ArtistAI(artist)
}

// on says whether a read hides anything: the option is on and the reader
// isn't a rule, download or save that needs the whole answer.
func (h *hider) on(ctx context.Context) bool {
	return h.active() && !source.IsWhole(ctx)
}

// radioPage is what a page of a radio keeps: not the listed artists' tracks
// nor the labelled ones, checked first. The seed stays. All the pages of one
// radio share one wait for labels. It returns nil when nothing is hidden.
func (h *hider) radioPage(ctx context.Context, seed string) func([]source.Track) []source.Track {
	if !h.on(ctx) {
		return nil
	}
	var end time.Time
	return func(in []source.Track) []source.Track {
		if end.IsZero() {
			end = time.Now().Add(h.wait())
		}
		in = dropIf(in, func(t source.Track) bool { return t.ID != seed && h.hidesTrack(t) })
		h.verifyWithin(ctx, dropIf(in, func(t source.Track) bool { return t.ID == seed }), aifilter.Display, time.Until(end))
		return dropIf(in, func(t source.Track) bool { return t.ID != seed && h.hidesTrack(t) })
	}
}

// cheapPage is radioPage without the check: it leaves out what is known.
func (h *hider) cheapPage(ctx context.Context, seed string) func([]source.Track) []source.Track {
	if !h.on(ctx) {
		return nil
	}
	return func(in []source.Track) []source.Track {
		return dropIf(in, func(t source.Track) bool { return t.ID != seed && h.hidesTrack(t) })
	}
}

// queue starts the checks of tracks nobody waits for, behind everything else.
func (h *hider) queue(tracks []source.Track) {
	var ids []string
	for _, t := range tracks {
		h.checks.NoteTrack(t.ID, t.ArtistID, t.AlbumID)
		if !h.skipsCheck(t) {
			ids = append(ids, t.ID)
		}
	}
	h.checks.Prefetch(ids)
}

// skipsCheck says a track is by an artist on the public list: asking about it
// changes nothing. A learned artist's songs are still asked about, so clean
// ones can clear it again.
func (h *hider) skipsCheck(t source.Track) bool {
	return h.hidesRefs(t.ArtistID, t.Artists)
}

// prefetch starts the label checks of a built shelf without waiting, so
// opening it later finds the verdicts in.
func (h *hider) prefetch(sh source.Shelf) {
	if !h.active() {
		return
	}
	var tracks []source.Track
	for _, it := range sh.Items {
		if it.Track != nil {
			tracks = append(tracks, *it.Track)
		}
	}
	h.queue(tracks)
}

// wait is how long an answer waits for labels.
func (h *hider) wait() time.Duration { return cmp.Or(h.budget, labelBudget) }

// verify asks the service about the tracks whose label isn't known, all at
// once, and waits for the answers at most the budget. A track still unknown
// then is left in; its verdict is kept for the next answer. Nothing waits for
// a service that is backing off, nor for an answer that can't come in time.
func (h *hider) verify(ctx context.Context, tracks []source.Track, prio aifilter.Priority) {
	if h.on(ctx) {
		h.verifyWithin(ctx, tracks, prio, h.wait())
	}
}

// verifyWithin is verify with a wait of its own.
func (h *hider) verifyWithin(ctx context.Context, tracks []source.Track, prio aifilter.Priority, budget time.Duration) {
	if !h.on(ctx) {
		return
	}
	var ask []string
	for _, t := range tracks {
		h.checks.NoteTrack(t.ID, t.ArtistID, t.AlbumID)
		if h.checks.Known(t.ID) == aifilter.Unknown && !h.skipsCheck(t) {
			ask = append(ask, t.ID)
		}
	}
	if len(ask) == 0 {
		return
	}
	if until, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(until)/3)
	}
	if budget <= 0 {
		return
	}
	h.checks.CheckAt(ctx, ask, budget, prio)
}

// open starts the filter's connection when a search begins.
func (h *hider) open() {
	if h.active() {
		h.checks.Open()
	}
}

// LeaveOutAI implements source.AIFilter.
func (d *discovery) LeaveOutAI(ctx context.Context, tracks []source.Track) []source.Track {
	if !d.hide.on(ctx) {
		return tracks
	}
	d.hide.verify(ctx, tracks, aifilter.Display)
	return d.hide.tracks(tracks)
}

// SetHideAI implements source.AIFilter.
func (d *discovery) SetHideAI(on bool) {
	if d.hide == nil {
		return
	}
	d.hide.enabled.Store(on)
	d.ahead.clear()
	if on {
		d.hide.list.Warm()
	}
}

// The search answers are cut as they are read, so a page or a limit counts
// what stays.
func (d *discovery) hidesTrack(t source.Track) bool {
	return d.hide.active() && d.hide.hidesTrack(t)
}

func (d *discovery) hidesAlbum(a source.Album) bool {
	return d.hide.active() && d.hide.hidesAlbum(a)
}

func (d *discovery) hidesArtist(a source.Artist) bool {
	return d.hide.active() && d.hide.hidesArtist(a)
}

// MarkedAI implements source.AIMarker. It only answers while hiding is off.
func (d *discovery) MarkedAI(ctx context.Context, q source.AIQuery) source.AIVerdicts {
	if d.hide == nil || d.hide.active() {
		return source.AIVerdicts{}
	}
	return d.hide.verdicts(q)
}

// CheckMarkedAI implements source.AIMarker.
func (d *discovery) CheckMarkedAI(ctx context.Context, q source.AIQuery) source.AIVerdicts {
	if d.hide == nil || d.hide.active() {
		return source.AIVerdicts{}
	}
	// A badge isn't worth data on a metered connection.
	if ask := d.hide.verdicts(q).Unknown; len(ask) > 0 && !d.hide.checks.Metered() {
		d.hide.checks.CheckAt(ctx, ask, 0, aifilter.Background)
	}
	return d.hide.verdicts(q)
}

// verdicts says which tracks and artists of q are known as AI-generated, and
// which tracks nobody can say about yet. Nothing here asks the service.
func (h *hider) verdicts(q source.AIQuery) source.AIVerdicts {
	h.list.Warm()
	var out source.AIVerdicts
	for _, r := range q.Tracks {
		t := source.Track{ID: r.ID, ArtistID: r.ArtistID, AlbumID: r.AlbumID}
		h.checks.NoteTrack(t.ID, t.ArtistID, t.AlbumID)
		switch {
		case h.aiTrack(t):
			out.Tracks = append(out.Tracks, t.ID)
		case h.checks.Known(t.ID) == aifilter.Unknown:
			out.Unknown = append(out.Unknown, t.ID)
		}
	}
	for _, id := range q.Artists {
		if h.hidesArtist(source.Artist{ID: id}) {
			out.Artists = append(out.Artists, id)
		}
	}
	return out
}
