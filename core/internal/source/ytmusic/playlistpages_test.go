package ytmusic

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
)

// coreEditorialID is a playlist that ends, so a test can page through it.
const coreEditorialID = "RDCLAK5uy_k8d0XHQgAWWSZe7l7tUp0xLmEV_ncPxck"

// coreEditorialPages serves the editorial playlist as the first page of 5
// tracks and two more of 60.
func coreEditorialPages(t *testing.T, srv *coreServer) {
	t.Helper()
	coreMixPages(t, srv, coreEditorialID, 2)
	srv.cont["CONT-mix-1"] = coreWithLoggedIn(`{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[]}}]}`)
}

type restResult struct {
	pl   source.Playlist
	err  error
	kept source.Playlist // what the next request got inside the callback
}

// sentRequest is a request the client made: its priority and whether it was
// a continuation.
type sentRequest struct {
	continuation bool
	prio         source.Priority
}

// priorityRecorder is a transport that notes the priority of every request.
type priorityRecorder struct {
	mu   sync.Mutex
	sent []sentRequest
}

func (r *priorityRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	req.Body = io.NopCloser(bytes.NewReader(body))
	r.mu.Lock()
	r.sent = append(r.sent, sentRequest{strings.Contains(string(body), `"continuation"`), source.PriorityOf(req.Context())})
	r.mu.Unlock()
	return http.DefaultTransport.RoundTrip(req)
}

func (r *priorityRecorder) continuations() (out []source.Priority) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.sent {
		if q.continuation {
			out = append(out, q.prio)
		}
	}
	return out
}

// recordPriorities makes src talk to srv through a recorder.
func recordPriorities(t *testing.T, src *Source, srv *coreServer) *priorityRecorder {
	t.Helper()
	rec := &priorityRecorder{}
	c, err := innertube.New(innertube.Options{Base: srv.URL, Cookies: "SID=s; SAPISID=abc", Transport: rec, Rate: testRate})
	require.NoError(t, err)
	src.client = c
	return rec
}

func TestAPlaylistAnswersWithItsFirstPageAndFinishesInTheBackground(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.gate = make(chan struct{})
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)

	rest := make(chan restResult, 1)
	ctx, cancel := context.WithCancel(coreCtx(t))
	first, err := src.PlaylistFirst(ctx, coreEditorialID, true, func(pl source.Playlist, err error) {
		// by the time the caller hears of the rest, the next request has it whole
		kept, _ := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, nil)
		rest <- restResult{pl, err, kept}
	})
	require.NoError(t, err)
	cancel() // the request that asked is over; the rest goes on
	assert.True(t, first.Partial, "more is coming")
	assert.Equal(t, "Discover Mix", first.Name)
	assert.Len(t, first.Tracks, 5)
	assert.Empty(t, rest, "the rest is still held back")

	close(srv.gate)
	select {
	case got := <-rest:
		require.NoError(t, got.err)
		assert.False(t, got.pl.Partial)
		assert.Len(t, got.pl.Tracks, 125)
		assert.False(t, got.kept.Partial)
		assert.Len(t, got.kept.Tracks, 125, "the kept copy is there before done is called")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the rest of the playlist never arrived")
	}

	again, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(source.Playlist, error) { require.FailNow(t, "a full list has no rest") })
	require.NoError(t, err)
	assert.False(t, again.Partial)
	assert.Len(t, again.Tracks, 125, "the next request has the whole list")
	assert.Equal(t, 1, srv.count("browse:"), "from the cache")
	assert.Equal(t, 3, srv.count("continue:"))
}

func TestAPlaylistOfOnePageIsCompleteAtOnce(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.browse["VL"+coreSavedPlaylistID] = coreFixture(t, "playlist-public.json")
	src := coreSource(t, srv)

	pl, err := src.PlaylistFirst(coreCtx(t), coreSavedPlaylistID, true, func(source.Playlist, error) { require.FailNow(t, "nothing follows") })
	require.NoError(t, err)
	assert.False(t, pl.Partial)
	assert.Len(t, pl.Tracks, 5)
}

func TestAPlaylistWhoseRestFailsReportsItAndIsNotKept(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	coreMixPages(t, srv, coreEditorialID, 0)
	src := coreSource(t, srv)

	rest := make(chan restResult, 1)
	first, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
	require.NoError(t, err)
	assert.True(t, first.Partial)
	require.Len(t, first.Tracks, 5, "the first page stays valid")
	got := <-rest
	assert.Error(t, got.err)

	_, err = src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(source.Playlist, error) {})
	require.NoError(t, err)
	assert.Equal(t, 2, srv.count("browse:"), "a cut list is read again")
}

func TestAPlaylistThatFailsOnItsFirstPageIsAnError(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	src := coreSource(t, srv)
	_, err := src.PlaylistFirst(coreCtx(t), coreMixID, true, func(source.Playlist, error) { require.FailNow(t, "no rest") })
	assert.ErrorIs(t, err, source.ErrNotFound)
}

func TestACompletedAlbumOrPlaylistIsKeptForAWhile(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.browse[coreSavedAlbumID] = coreFixture(t, "album.json")
	srv.browse["VL"+coreSavedPlaylistID] = coreFixture(t, "playlist-public.json")
	src := coreSource(t, srv)
	now := time.Now()
	src.discovery.now = func() time.Time { return now }

	for range 2 {
		a, err := src.CatalogAlbum(coreCtx(t), coreSavedAlbumID)
		require.NoError(t, err)
		assert.NotEmpty(t, a.Tracks)
		p, err := src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, true)
		require.NoError(t, err)
		assert.Len(t, p.Tracks, 5)
	}
	assert.Equal(t, 1, srv.count("browse:"+coreSavedAlbumID))
	assert.Equal(t, 1, srv.count("browse:VL"+coreSavedPlaylistID))

	now = now.Add(discoveryTTL + time.Second)
	_, err := src.CatalogAlbum(coreCtx(t), coreSavedAlbumID)
	require.NoError(t, err)
	assert.Equal(t, 2, srv.count("browse:"+coreSavedAlbumID), "read again once it is old")

	other := coreSource(t, srv)
	_, err = other.CatalogAlbum(coreCtx(t), coreSavedAlbumID)
	require.NoError(t, err)
	assert.Equal(t, 3, srv.count("browse:"+coreSavedAlbumID), "a source built for another account starts empty")
}

func TestEditingAPlaylistDropsItsKeptCopy(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.browse["VL"+coreSavedPlaylistID] = coreFixture(t, "playlist-public.json")
	src := coreSource(t, srv)

	_, err := src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, true)
	require.NoError(t, err)
	name := "New name"
	require.NoError(t, src.UpdatePlaylist(coreCtx(t), coreSavedPlaylistID, source.PlaylistEdit{Name: &name}))
	_, err = src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, true)
	require.NoError(t, err)
	assert.Equal(t, 2, srv.count("browse:VL"+coreSavedPlaylistID))
}

func TestTheRestOfAPlaylistIsReadAtBackgroundPriority(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)
	rec := recordPriorities(t, src, srv)

	rest := make(chan restResult, 1)
	ctx := source.WithPriority(coreCtx(t), source.PriorityForeground)
	_, err := src.PlaylistFirst(ctx, coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
	require.NoError(t, err)
	<-rest

	assert.Equal(t, []source.Priority{source.PriorityBackground, source.PriorityBackground, source.PriorityBackground}, rec.continuations())
	rec.mu.Lock()
	defer rec.mu.Unlock()
	assert.Equal(t, source.PriorityForeground, rec.sent[0].prio, "the first page is what the user waits for")
}

func TestAPrefetchedPlaylistReadsItsFirstPageAndNothingMore(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)
	rec := recordPriorities(t, src, srv)

	ctx := source.WithPriority(coreCtx(t), source.PriorityPrefetch)
	first, err := src.PlaylistFirst(ctx, coreEditorialID, true, func(source.Playlist, error) { require.FailNow(t, "a prefetch is told of no rest") })
	require.NoError(t, err)
	assert.Len(t, first.Tracks, 5)
	assert.True(t, first.Partial)
	time.Sleep(100 * time.Millisecond)
	assert.Empty(t, rec.continuations())
	assert.Equal(t, 1, srv.count("browse:"))
}

func TestConcurrentRequestsForAPlaylistShareOneRead(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.gate = make(chan struct{})
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)

	const callers = 6
	rest := make(chan restResult, callers)
	firsts := make(chan source.Playlist, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
			assert.NoError(t, err)
			firsts <- p
		}()
	}
	wg.Wait()
	close(firsts)
	var all []source.Playlist
	for p := range firsts {
		assert.True(t, p.Partial)
		assert.Len(t, p.Tracks, 5)
		all = append(all, p)
	}
	all[0].Tracks[0].Title = "changed"
	assert.NotEqual(t, "changed", all[1].Tracks[0].Title, "every caller has a list of its own")

	close(srv.gate)
	for range callers {
		select {
		case got := <-rest:
			require.NoError(t, got.err)
			assert.Len(t, got.pl.Tracks, 125)
		case <-time.After(5 * time.Second):
			require.FailNow(t, "a caller was never told of the rest")
		}
	}
	assert.Equal(t, 1, srv.count("browse:"), "one first page")
	assert.Equal(t, 3, srv.count("continue:"), "one walk of the rest")
}

func TestARestWaitsWhileTwoOthersAreBeingRead(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)
	rec := recordPriorities(t, src, srv)
	src.restSlots = make(chan struct{}, maxRestWalks)
	for range maxRestWalks {
		src.restSlots <- struct{}{} // two rests under way
	}

	rest := make(chan restResult, 1)
	first, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
	require.NoError(t, err)
	assert.Len(t, first.Tracks, 5, "the first page doesn't wait for a slot")
	time.Sleep(100 * time.Millisecond)
	assert.Empty(t, rec.continuations(), "the rest waits")

	<-src.restSlots
	select {
	case got := <-rest:
		require.NoError(t, got.err)
		assert.Len(t, got.pl.Tracks, 125)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the rest never started")
	}
}

func TestPlaylistReadsKeepWholeCopiesFromTheCache(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.browse["VL"+coreSavedPlaylistID] = coreFixture(t, "playlist-public.json")
	srv.browse[coreSavedAlbumID] = coreFixture(t, "album.json")
	src := coreSource(t, srv)

	first, err := src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, false)
	require.NoError(t, err)
	require.Len(t, first.Tracks, 5)
	first.Tracks[0].Title = "changed"
	again, err := src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, false)
	require.NoError(t, err)
	assert.NotEqual(t, "changed", again.Tracks[0].Title, "a caller's edit stays with the caller")
	again.Tracks[0].Title = "changed too"
	third, err := src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, true)
	require.NoError(t, err)
	assert.NotEqual(t, "changed too", third.Tracks[0].Title)
	assert.Equal(t, 1, srv.count("browse:VL"), "the whole list is read once")

	a, err := src.CatalogAlbum(coreCtx(t), coreSavedAlbumID)
	require.NoError(t, err)
	a.Tracks[0].Title = "changed"
	b, err := src.CatalogAlbum(coreCtx(t), coreSavedAlbumID)
	require.NoError(t, err)
	assert.NotEqual(t, "changed", b.Tracks[0].Title)
}

func TestKeptPagesAreBoundedApartFromTheRestOfTheCache(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	src := coreSource(t, srv)
	d := src.discovery
	d.store("other", 1)
	gen := d.pagesGeneration()
	for i := range 3 * maxKeptPlaylists {
		d.storePage(playlistKeyPrefix+string(rune('a'+i%26))+string(rune('a'+i/26)), source.Playlist{Tracks: make([]source.Track, 3)}, gen)
	}
	for i := range 3 * maxKeptAlbums {
		d.storePage(albumKeyPrefix+string(rune('a'+i%26))+string(rune('a'+i/26)), source.Album{Tracks: make([]source.Track, 3)}, gen)
	}
	count := func(prefix string) int {
		d.mu.Lock()
		defer d.mu.Unlock()
		n := 0
		for k := range d.cache {
			if strings.HasPrefix(k, prefix) {
				n++
			}
		}
		return n
	}
	assert.Equal(t, maxKeptPlaylists, count(playlistKeyPrefix))
	assert.Equal(t, maxKeptAlbums, count(albumKeyPrefix))
	_, ok := d.fresh("other")
	assert.True(t, ok, "other entries stay")

	d.storePage(playlistKeyPrefix+"big", source.Playlist{Tracks: make([]source.Track, maxKeptPlaylistTracks)}, gen)
	_, ok = d.fresh(playlistKeyPrefix + "big")
	assert.True(t, ok)
	assert.Equal(t, 1, count(playlistKeyPrefix), "it makes room by dropping the older lists")

	// a list over the limit is kept, so the read that just ended answers the
	// next request, but it goes first when another list needs the room
	d.storePage(playlistKeyPrefix+"long", source.Playlist{Tracks: make([]source.Track, maxKeptPlaylistTracks+1)}, gen)
	_, ok = d.fresh(playlistKeyPrefix + "long")
	assert.True(t, ok, "the oversize list is kept")
	d.storePage(playlistKeyPrefix+"small", source.Playlist{Tracks: make([]source.Track, 3)}, gen)
	_, ok = d.fresh(playlistKeyPrefix + "long")
	assert.False(t, ok, "and leaves first")
	_, ok = d.fresh(playlistKeyPrefix + "small")
	assert.True(t, ok)
}

// Syncs, rules and indexes call Playlist and CatalogPlaylist and want what
// the service has now, not what a reply kept a few minutes ago.
func TestInternalPlaylistReadsAreNeverServedFromTheKeptCopy(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.browse["VL"+coreSavedPlaylistID] = coreFixture(t, "playlist-public.json")
	src := coreSource(t, srv)

	_, err := src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, true)
	require.NoError(t, err)
	_, err = src.Playlist(coreCtx(t), coreSavedPlaylistID)
	require.NoError(t, err)
	_, err = src.CatalogPlaylist(coreCtx(t), coreSavedPlaylistID)
	require.NoError(t, err)
	assert.Equal(t, 3, srv.count("browse:VL"+coreSavedPlaylistID))
	_, err = src.Playlist(coreCtx(t), coreSavedPlaylistID)
	require.NoError(t, err)
	_, err = src.ReadPlaylist(coreCtx(t), coreSavedPlaylistID, false)
	require.NoError(t, err)
	assert.Equal(t, 4, srv.count("browse:VL"+coreSavedPlaylistID), "the reply's kept copy still answers a reply")
}

// A read for a client that arrives while the playlist is being read waits for
// that read and takes its result, instead of reading every page again.
func TestAWholeReadJoinsAFirstPageReadInProgress(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.gate = make(chan struct{})
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)

	rest := make(chan restResult, 1)
	_, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
	require.NoError(t, err)

	whole := make(chan restResult, 1)
	go func() {
		pl, err := src.ReadPlaylist(coreCtx(t), coreEditorialID, true)
		whole <- restResult{pl: pl, err: err}
	}()
	select {
	case got := <-whole:
		require.FailNow(t, "the whole read didn't wait", "%d tracks", len(got.pl.Tracks))
	case <-time.After(100 * time.Millisecond):
	}

	close(srv.gate)
	select {
	case got := <-whole:
		require.NoError(t, got.err)
		assert.Len(t, got.pl.Tracks, 125)
		assert.False(t, got.pl.Partial)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the whole read never finished")
	}
	<-rest
	assert.Equal(t, 1, srv.count("browse:"), "one walk")
	assert.Equal(t, 3, srv.count("continue:"))
}

func TestAWholeReadReadsFreshWhenTheReadItJoinedFails(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.gate = make(chan struct{})
	coreMixPages(t, srv, coreEditorialID, 0) // the continuation is missing
	src := coreSource(t, srv)

	rest := make(chan restResult, 1)
	_, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
	require.NoError(t, err)
	whole := make(chan restResult, 1)
	go func() {
		pl, err := src.ReadPlaylist(coreCtx(t), coreEditorialID, false)
		whole <- restResult{pl: pl, err: err}
	}()
	time.Sleep(50 * time.Millisecond)
	close(srv.gate)
	<-rest
	got := <-whole
	assert.Error(t, got.err, "the fresh read meets the same missing page")
	assert.GreaterOrEqual(t, srv.count("browse:"), 2, "it read again")
}

// A playlist a hover prefetched answers the click at once from the page the
// prefetch read, and its rest is read then, not before.
func TestAPrefetchedFirstPageAnswersTheNextRequestAndTheRestFollows(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)
	rec := recordPriorities(t, src, srv)
	now := time.Now()
	src.discovery.now = func() time.Time { return now }

	pre := source.WithPriority(coreCtx(t), source.PriorityPrefetch)
	_, err := src.PlaylistFirst(pre, coreEditorialID, true, nil)
	require.NoError(t, err)
	assert.Empty(t, rec.continuations(), "a prefetch reads no rest")

	rest := make(chan restResult, 1)
	first, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
	require.NoError(t, err)
	assert.True(t, first.Partial)
	assert.Len(t, first.Tracks, 5)
	first.Tracks[0].Title = "changed"
	select {
	case got := <-rest:
		require.NoError(t, got.err)
		assert.Len(t, got.pl.Tracks, 125)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the rest never came")
	}
	assert.Len(t, rec.continuations(), 3)
}

func TestAPrefetchedFirstPageIsAnsweredFromWithoutAFirstRead(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)
	now := time.Now()
	src.discovery.now = func() time.Time { return now }

	pre := source.WithPriority(coreCtx(t), source.PriorityPrefetch)
	_, err := src.PlaylistFirst(pre, coreEditorialID, true, nil)
	require.NoError(t, err)
	srv.mu.Lock()
	delete(srv.browse, "VL"+coreEditorialID) // a fresh first page would now fail
	srv.mu.Unlock()

	rest := make(chan restResult, 1)
	first, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(pl source.Playlist, err error) { rest <- restResult{pl: pl, err: err} })
	require.NoError(t, err, "answered from the prefetched page")
	assert.Len(t, first.Tracks, 5)
	assert.Error(t, (<-rest).err, "a caller told of a rest hears when it can't be read")

	now = now.Add(prefetchedTTL + time.Second)
	_, err = src.PlaylistFirst(coreCtx(t), coreEditorialID, true, nil)
	assert.Error(t, err, "a minute later the prefetched page is gone")
}

// Someone waiting for the whole list (Play) takes the rest read ahead of
// background loads: no queue for a slot, and its pages at foreground priority.
func TestAWholeReadRaisesTheRestItWaitsFor(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	coreEditorialPages(t, srv)
	src := coreSource(t, srv)
	rec := recordPriorities(t, src, srv)
	src.restSlots = make(chan struct{}, maxRestWalks)
	for range maxRestWalks {
		src.restSlots <- struct{}{} // two other rests under way
	}

	_, err := src.PlaylistFirst(coreCtx(t), coreEditorialID, true, func(source.Playlist, error) {})
	require.NoError(t, err)
	time.Sleep(100 * time.Millisecond)
	require.Empty(t, rec.continuations(), "the rest waits for a slot")

	ctx, cancel := context.WithTimeout(coreCtx(t), 3*time.Second)
	defer cancel()
	whole, err := src.ReadPlaylist(ctx, coreEditorialID, true)
	require.NoError(t, err, "the whole read waited for a slot instead of taking the rest ahead")
	assert.Len(t, whole.Tracks, 125)
	assert.Equal(t, []source.Priority{source.PriorityForeground, source.PriorityForeground, source.PriorityForeground}, rec.continuations())
}
