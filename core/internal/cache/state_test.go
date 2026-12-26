package cache

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/holdoff"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/Conava/dux-music/core/internal/transfer"
)

type remote interface {
	source.Source
	source.Pinger
	source.StreamGate
	source.PlaylistReader
}

// online is the fake server as a service used without an account: a catalog
// and nothing saved, so it never syncs.
type online struct {
	remote
	s *server
	// hidden is what a filter leaves out of an artist's songs unless the
	// reader asks for the whole list.
	hidden atomic.Value
}

func (o *online) CatalogSearch(context.Context, string, int) (source.CatalogResult, error) {
	return source.CatalogResult{}, nil
}
func (o *online) CatalogAlbum(ctx context.Context, id string) (source.Album, error) {
	a, err := o.s.Album(ctx, id)
	a.Name = "Album " + id
	return a, err
}
func (o *online) CatalogArtist(_ context.Context, id string) (source.ArtistPage, error) {
	return source.ArtistPage{Artist: source.Artist{ID: id, Name: "Artist " + id}, SongsID: "songs"}, nil
}
func (o *online) CatalogArtistAlbums(context.Context, string, string) ([]source.Album, error) {
	return nil, nil
}
func (o *online) CatalogPlaylist(ctx context.Context, id string) (source.Playlist, error) {
	return o.s.Playlist(ctx, id)
}
func (o *online) CatalogArtistSongs(ctx context.Context, _, _ string, _, _ int) ([]source.Track, int, error) {
	o.s.mu.Lock()
	defer o.s.mu.Unlock()
	ids := []string{"a", "c", "x"}
	if h, _ := o.hidden.Load().(string); h != "" && !source.IsWhole(ctx) {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == h })
	}
	return o.s.tracks(ids), -1, o.s.err()
}

// ArtistSongsLimited says so of every artist.
func (o *online) ArtistSongsLimited(string) bool { return true }

type gateless interface {
	source.Source
	source.Browser
	source.PlaylistReader
}

// plain is the fake server without a gate, as a user's own.
type plain struct{ gateless }

func (p *plain) Ping(context.Context) (source.ServerInfo, error) {
	s := p.gateless.(*server)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return source.ServerInfo{}, errors.New("HTTP 502")
	}
	return source.ServerInfo{}, nil
}

func (e *env) addPlain(t *testing.T) (string, *server) {
	t.Helper()
	lib, err := e.m.Add(context.Background(), "plain", "Plain", map[string]any{}, nil)
	require.NoError(t, err)
	src, err := e.m.Get(lib.ID)
	require.NoError(t, err)
	e.c.poll = 5 * time.Millisecond
	return lib.ID, src.(*plain).gateless.(*server)
}

// syncing is the fake server with a catalog to sync.
type syncing struct{ *server }

func (syncing) CatalogChanged(context.Context, string) (bool, string, error) { return false, "x", nil }
func (syncing) CatalogBusy(context.Context) bool                             { return false }

func (c *catalog) reads(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listed[id]
}

func (e *env) addOnline(t *testing.T) string {
	t.Helper()
	lib, err := e.m.Add(context.Background(), "online", "Online", map[string]any{}, nil)
	require.NoError(t, err)
	return lib.ID
}

func (e *env) item(t *testing.T, lib, kind, id string) transfer.Item {
	t.Helper()
	st, err := e.c.State(context.Background(), []transfer.Ref{{Library: lib, Kind: kind, ID: id}}, nil)
	require.NoError(t, err)
	return st.Items[0]
}

func (e *env) track(t *testing.T, lib, id string) transfer.Track {
	t.Helper()
	st, err := e.c.State(context.Background(), nil, []source.Ref{{Library: lib, ID: id}})
	require.NoError(t, err)
	return st.Tracks[0]
}

func (e *env) eventually(t *testing.T, want transfer.Item) {
	t.Helper()
	require.EventuallyWithT(t, func(ct *assert.CollectT) { assert.Equal(ct, want, e.item(t, want.Library, want.Kind, want.ID)) },
		testenv.Wait, 5*time.Millisecond)
}

func TestALibraryWithoutAnAccountKeepsAlbumsPlaylistsAndArtists(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)

	s.Step("each kind of rule keeps its tracks and says so, and lets go of them")
	for _, tt := range []struct {
		kind, id, name string
		tracks         []string
	}{
		{KindAlbum, "A1", "Album A1", []string{"a", "b"}},
		{KindPlaylist, "P", "List P", []string{"b", "d"}},
		{KindArtist, "R", "Artist R", []string{"a", "c", "x"}},
	} {
		require.NoError(s, e.c.AddRule(ctx, lib, Rule{Kind: tt.kind, ID: tt.id}))
		e.settle(s.T)
		assert.ElementsMatch(s, tt.tracks, cached(s.T, e.c), tt.kind)
		assert.Equal(s, transfer.Item{Ref: transfer.Ref{Library: lib, Kind: tt.kind, ID: tt.id}, Name: tt.name, State: transfer.Done,
			Done: len(tt.tracks), Total: len(tt.tracks), Limited: tt.kind == KindArtist}, e.item(s.T, lib, tt.kind, tt.id))
		require.NoError(s, e.c.RemoveRule(ctx, lib, Rule{Kind: tt.kind, ID: tt.id}))
		e.settle(s.T)
		assert.Equal(s, transfer.Idle, e.item(s.T, lib, tt.kind, tt.id).State)
	}
	assert.Error(s, e.c.AddRule(ctx, lib, Rule{Kind: KindEverything}), "there is no library to keep")

	s.Step("a playlist of this device has a state too")
	e.c.cfg.LocalPlaylist = func(context.Context, string) ([]source.Track, error) {
		return []source.Track{{Library: e.lib, ID: "a"}, {Library: lib, ID: "x"}}, nil
	}
	require.NoError(s, e.c.AddRule(ctx, "", playlist("mix")))
	e.settle(s.T)
	assert.Equal(s, transfer.Item{Ref: transfer.Ref{Kind: KindPlaylist, ID: "mix"}, State: transfer.Done, Done: 2, Total: 2}, e.item(s.T, "", KindPlaylist, "mix"))
}

// No sync brings news of a library without an account, so time does. A list
// that couldn't be read is read again sooner, and nothing is lost meanwhile.
// A library that syncs is left to its sync.
func TestRulesOfALibraryThatNeverSyncsAreCheckedAgain(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.setRules(t, Rule{Kind: KindPlaylist, ID: "P", Library: lib})
	e.c.Sync(ctx, lib, all)
	e.drain(t)
	check := func(after time.Duration) []string {
		e.c.recheck(ctx, time.Now().Add(after))
		e.drain(s.T)
		return cached(s.T, e.c)
	}

	s.Step("the list is read again once its time has come")
	e.cat.set(func(c *catalog) { c.playlists["P"] = []string{"b", "d", "n"} })
	assert.ElementsMatch(s, []string{"b", "d"}, check(holdoff.RecheckEvery-time.Minute))
	assert.ElementsMatch(s, []string{"b", "d", "n"}, check(holdoff.RecheckEvery+time.Minute))

	s.Step("a list that fails loses nothing and is read again sooner")
	e.cat.set(func(c *catalog) { c.playlists["P"] = []string{"z"}; c.fail = true })
	assert.ElementsMatch(s, []string{"b", "d", "n"}, check(holdoff.RecheckEvery+time.Minute))
	e.cat.set(func(c *catalog) { c.fail = false })
	assert.ElementsMatch(s, []string{"b", "d", "n"}, check(holdoff.RecheckTick-time.Minute))
	assert.Equal(s, []string{"z"}, check(holdoff.RecheckTick+time.Minute))

	s.Step("a library that syncs is not read again")
	synced, err := e.m.Add(ctx, "syncing", "Syncing", map[string]any{}, nil)
	require.NoError(s, err)
	e.setRules(s.T, Rule{Kind: KindPlaylist, ID: "A1", Library: synced.ID})
	e.c.Sync(ctx, synced.ID, all)
	require.Equal(s, 1, e.cat.reads("A1"))
	e.c.recheck(ctx, time.Now().Add(48*time.Hour))
	assert.Equal(s, 1, e.cat.reads("A1"))
}

// Nobody gets an age-restricted track without an account: it is left out, the
// rest is kept, and it isn't asked for again until the user signs in.
func TestATrackOutOfReachIsSkippedWithItsReason(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.c.poll = 5 * time.Millisecond
	e.cat.set(func(c *catalog) {
		c.albums["A1"] = []string{"a", "b", "u"}
		c.later = map[string]error{"a": source.ErrAgeRestricted, "u": source.ErrTrackUnavailable}
	})
	e.c.Start()
	require.NoError(t, e.c.AddRule(ctx, lib, album("A1")))
	it := transfer.Item{Ref: transfer.Ref{Library: lib, Kind: KindAlbum, ID: "A1"}, Name: "Album A1", State: transfer.Done, Done: 1, Total: 3}
	require.Eventually(t, func() bool { return len(e.item(t, lib, KindAlbum, "A1").Skipped) == 2 }, testenv.Wait, 5*time.Millisecond)
	got := e.item(t, lib, KindAlbum, "A1")
	assert.ElementsMatch(t, []transfer.Skip{{Code: "ageRestricted", Count: 1}, {Code: "trackUnavailable", Count: 1}}, got.Skipped)
	got.Skipped = nil
	assert.Equal(t, it, got)
	assert.Equal(t, transfer.Track{Ref: source.Ref{Library: lib, ID: "a"}, State: transfer.Skipped, Code: "ageRestricted", By: []string{KindAlbum}}, e.track(t, lib, "a"))

	e.cat.set(func(c *catalog) { c.later = nil })
	e.c.Sync(ctx, lib, all)
	e.eventually(t, transfer.Item{Ref: it.Ref, Name: it.Name, State: transfer.Done, Done: 2, Total: 3, Skipped: []transfer.Skip{{Code: "ageRestricted", Count: 1}}})
	e.c.SignedIn(ctx, lib)
	e.c.Sync(ctx, lib, all)
	e.eventually(t, transfer.Item{Ref: it.Ref, Name: it.Name, State: transfer.Done, Done: 3, Total: 3})
}

func TestStateFollowsTheQueue(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.c.poll = 5 * time.Millisecond
	var mu sync.Mutex
	var seen []transfer.Item
	var at []time.Time
	e.c.notify.Every = 20 * time.Millisecond
	e.c.cfg.Publish = func(topic string, data any) {
		mu.Lock()
		defer mu.Unlock()
		if topic == TopicState {
			at = append(at, time.Now())
			seen = append(seen, data.(transfer.Event).Items...)
		}
	}
	hold := make(chan struct{})
	e.cat.set(func(c *catalog) { c.hold["a"] = hold })
	e.c.Start()
	require.NoError(t, e.c.AddRule(ctx, e.lib, album("A1")))
	ref := transfer.Ref{Library: e.lib, Kind: KindAlbum, ID: "A1"}
	// Once the server has the request: a is Active before its stream is looked up,
	// which the refusal below would still reach.
	require.Eventually(t, func() bool { return e.hits("a") == 1 }, testenv.Wait, time.Millisecond)
	assert.Equal(t, transfer.Active, e.track(t, e.lib, "a").State)
	assert.Equal(t, transfer.Item{Ref: ref, State: transfer.Active, Total: 2}, e.item(t, e.lib, KindAlbum, "A1"))
	assert.Equal(t, transfer.Pending, e.track(t, e.lib, "b").State)
	assert.Equal(t, transfer.Idle, e.track(t, e.lib, "c").State)

	e.cat.set(func(c *catalog) { c.refuse, c.wait = source.ErrBotCheck, time.Hour })
	close(hold)
	e.eventually(t, transfer.Item{Ref: ref, State: transfer.Waiting, Code: "botCheck", Done: 1, Total: 2})
	assert.Equal(t, "botCheck", e.track(t, e.lib, "b").Code)
	told := func(it transfer.Item) bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(seen, func(x transfer.Item) bool { return assert.ObjectsAreEqual(it, x) })
	}
	waits := transfer.Item{Ref: ref, State: transfer.Waiting, Code: "botCheck", Done: 1, Total: 2}
	require.Eventually(t, func() bool { return told(waits) }, testenv.Wait, time.Millisecond)
	e.cat.set(func(c *catalog) { c.refuse, c.wait = nil, 0 })
	done := transfer.Item{Ref: ref, State: transfer.Done, Done: 2, Total: 2}
	e.eventually(t, done)
	require.Eventually(t, func() bool { return told(done) }, testenv.Wait, time.Millisecond)
	time.Sleep(200 * time.Millisecond) // the last event
	mu.Lock()
	events := len(at)
	for i := 1; i < events; i++ {
		assert.GreaterOrEqual(t, at[i].Sub(at[i-1]), 18*time.Millisecond)
	}
	mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	assert.Len(t, at, events, "nothing is reported while nothing changes")
	mu.Unlock()
}

// A server that went away holds its downloads up and loses none.
func TestDownloadsWaitForAServerThatIsAway(t *testing.T) {
	e := setup(t, "", nil, nil)
	lib, srv := e.addPlain(t)
	up := srv.url
	e.cat.set(func(*catalog) { srv.url = "http://127.0.0.1:1" })
	e.setRules(t, Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	e.c.Start()
	e.c.Sync(context.Background(), lib, all)
	ref := transfer.Ref{Library: lib, Kind: KindAlbum, ID: "A1"}
	e.eventually(t, transfer.Item{Ref: ref, State: transfer.Waiting, Code: "noConnection", Total: 2})
	e.cat.set(func(*catalog) { srv.url = up })
	e.c.board.Drop(lib) // its wait is over
	e.eventually(t, transfer.Item{Ref: ref, State: transfer.Done, Done: 2, Total: 2})
}

// A busy server fails no track, and one file it never gives ends alone. That
// one is tried again later without the user.
func TestAnOutageFailsNoTrackAndABadFileAlone(t *testing.T) {
	e := setup(t, "", nil, nil)
	lib, _ := e.addPlain(t)
	// The wait doubles with each failure, of which the outage makes a dozen or so.
	e.c.board.Plain, e.c.tally.First = 2*time.Millisecond, 20*time.Microsecond
	e.cat.set(func(c *catalog) { c.albums["A1"] = []string{"a", "b", "c", "d"}; c.down = true })
	e.setRules(t, Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	e.c.Start()
	e.c.Sync(context.Background(), lib, all)
	hits := func() (n int) {
		e.cat.set(func(c *catalog) {
			for _, h := range c.hits {
				n += h
			}
		})
		return n
	}
	require.Eventually(t, func() bool { return hits() > 8 }, testenv.Wait, time.Millisecond)
	ref := transfer.Ref{Library: lib, Kind: KindAlbum, ID: "A1"}
	e.eventually(t, transfer.Item{Ref: ref, State: transfer.Waiting, Code: "noConnection", Total: 4})
	// One that gets through doesn't end the outage for the others.
	e.cat.set(func(c *catalog) { c.spared = "b" })
	require.Eventually(t, func() bool { return len(cached(t, e.c)) == 1 }, testenv.Wait, time.Millisecond)
	before := hits()
	require.Eventually(t, func() bool { return hits() > before+12 }, 20*testenv.Wait, time.Millisecond)
	assert.Empty(t, e.item(t, lib, KindAlbum, "A1").Skipped)
	e.cat.set(func(c *catalog) { c.down, c.bad = false, map[string]bool{"a": true} })
	e.eventually(t, transfer.Item{Ref: ref, State: transfer.Done, Done: 3, Total: 4, Skipped: []transfer.Skip{{Code: codeFailed, Count: 1}}})

	e.cat.set(func(c *catalog) { c.bad = nil })
	ctx := context.Background()
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckTick-time.Minute))
	assert.Len(t, cached(t, e.c), 3)
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckTick+time.Minute))
	e.eventually(t, transfer.Item{Ref: ref, State: transfer.Done, Done: 4, Total: 4})
}

// A service with a gate keeps its own count of refusals: a fault on the way to
// one file doesn't hold the rest.
func TestAFaultOfOneFileHoldsNoServiceWithAGate(t *testing.T) {
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.c.poll = 5 * time.Millisecond
	e.cat.set(func(c *catalog) { c.bad = map[string]bool{"a": true} })
	e.setRules(t, Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	e.c.Start()
	e.c.Sync(context.Background(), lib, all)
	require.Eventually(t, func() bool { return len(cached(t, e.c)) == 1 && e.track(t, lib, "a").State == transfer.Skipped }, testenv.Wait, time.Millisecond)
	e.cat.set(func(c *catalog) { c.bad = nil })
	e.c.recheck(context.Background(), time.Now().Add(holdoff.RecheckTick+time.Minute))
	require.Eventually(t, func() bool { return len(cached(t, e.c)) == 2 }, testenv.Wait, time.Millisecond)
}

// The first empty answer for a playlist can be a fault of the service; the
// second, at the next look, is the playlist's.
func TestAPlaylistIsEmptyOnlyTheSecondTime(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.setRules(t, Rule{Kind: KindPlaylist, ID: "P", Library: lib})
	e.c.Sync(ctx, lib, all)
	e.drain(t)
	full := []string{"b", "d"}
	e.cat.set(func(c *catalog) { c.playlists["P"] = nil })
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckEvery+time.Minute))
	assert.ElementsMatch(t, full, cached(t, e.c))
	e.c.Sync(ctx, lib, all)
	assert.ElementsMatch(t, full, cached(t, e.c), "an edit right after is no look")
	e.cat.set(func(c *catalog) { c.playlists["P"] = full })
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckEvery))
	e.cat.set(func(c *catalog) { c.playlists["P"] = nil })
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckEvery))
	assert.ElementsMatch(t, full, cached(t, e.c), "it had tracks in between")
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckEvery))
	assert.Empty(t, cached(t, e.c))
}

func TestAnIndexFromBeforeSkippedTracksKeepsTheGivenUp(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	for _, q := range []string{"DROP TABLE skipped", "INSERT INTO given_up (library_id, id) VALUES ('l', 'old')"} {
		_, err := e.c.db.Exec(q)
		require.NoError(t, err)
	}
	_, err := e.c.db.Exec(migrations[len(migrations)-2])
	require.NoError(t, err)
	codes, err := column(ctx, e.c.db, "SELECT code FROM skipped WHERE library_id = 'l' AND id = 'old'")
	require.NoError(t, err)
	assert.Equal(t, []string{codeFailed}, codes)
}

// An empty answer of the service is no reason to delete what is kept.
func TestAnEmptyAnswerDeletesNoCopies(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.setRules(t, Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	e.c.Sync(ctx, lib, all)
	e.drain(t)
	e.cat.set(func(c *catalog) { c.albums["A1"] = nil })
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckEvery+time.Minute))
	e.drain(t)
	assert.ElementsMatch(t, []string{"a", "b"}, cached(t, e.c))
}

// An item that can't be listed is asked for less and less often, alone.
func TestAFailingRuleIsReadLessAndLessOften(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.cat.set(func(c *catalog) { c.albums["gone"] = nil })
	e.setRules(t, Rule{Kind: KindPlaylist, ID: "P", Library: lib}, Rule{Kind: KindAlbum, ID: "gone", Library: lib})
	e.c.Sync(ctx, lib, all)
	good := e.cat.reads("P")
	var runs []time.Duration
	last := time.Duration(0)
	for at := holdoff.RecheckTick; at < holdoff.RecheckEvery; at += holdoff.RecheckTick {
		before := e.cat.reads("gone")
		// Every read is noted at the time of the test, so ages count from the last.
		e.c.recheck(ctx, time.Now().Add(at-last+time.Second))
		if e.cat.reads("gone") > before {
			runs, last = append(runs, at), at
		}
	}
	assert.Equal(t, []time.Duration{15 * time.Minute, 45 * time.Minute, 105 * time.Minute, 225 * time.Minute, 465 * time.Minute}, runs)
	assert.Equal(t, good, e.cat.reads("P"))
}

// Every read of a catalog takes its turn among the downloads.
func TestListingForARuleIsPaced(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.c.pause = 100 * time.Millisecond
	e.setRules(t, Rule{Kind: KindPlaylist, ID: "P", Library: lib}, Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	start := time.Now()
	require.NoError(t, e.m.Turn(ctx, lib, e.c.pause, func() error { return nil }))
	e.c.Sync(ctx, lib, all)
	e.cat.mu.Lock()
	defer e.cat.mu.Unlock()
	require.Len(t, e.cat.listedAt, 2)
	for i, at := range e.cat.listedAt {
		assert.GreaterOrEqual(t, at.Sub(start), time.Duration(i+1)*e.c.pause-5*time.Millisecond)
	}
}

// A rule that is removed while its tracks are being listed or queued
// downloads none, and removing the library drops its copies.
func TestARemovedRuleOrLibraryStopsItsDownloads(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)

	s.Step("a rule removed during its sync keeps nothing")
	e.setRules(t, album("A1"))
	listing, removed := make(chan struct{}), make(chan struct{})
	e.cat.set(func(c *catalog) { c.atList = func() { close(listing); <-removed } })
	done := make(chan struct{})
	go func() { e.c.Sync(ctx, e.lib, all); close(done) }()
	<-listing
	require.NoError(s, e.c.RemoveRule(ctx, e.lib, album("A1")))
	close(removed)
	<-done
	e.drain(s.T)
	assert.Empty(s, cached(s.T, e.c))

	s.Step("removing a rule empties its queue")
	e.cat.set(func(c *catalog) { c.atList = nil })
	e.setRules(s.T, album("A1"))
	e.c.Sync(ctx, e.lib, all)
	require.NoError(s, e.c.RemoveRule(ctx, e.lib, album("A1")))
	e.c.mu.Lock()
	assert.Empty(s, e.c.queue)
	e.c.mu.Unlock()

	s.Step("removing the library drops its copies")
	require.NoError(s, e.c.fetch(ctx, job{track: source.Track{Library: e.lib, ID: "a"}}))
	st, ok := e.c.Cached(ctx, source.Ref{Library: e.lib, ID: "a"})
	require.True(s, ok)
	require.NoError(s, e.m.Remove(ctx, e.lib))
	assert.Empty(s, cached(s.T, e.c))
	assert.NoFileExists(s, st.URL)
}

// A list of favorites that failed is read again without a change of them.
func TestFailedFavoritesAreReadAgain(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	e.setRules(t, Rule{Kind: KindFavorites})
	e.cat.set(func(c *catalog) { c.fail = true })
	e.c.Sync(ctx, e.lib, all)
	e.cat.set(func(c *catalog) { c.fail = false })
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckTick+time.Minute))
	e.drain(t)
	require.Equal(t, []string{"e"}, cached(t, e.c))
	e.cat.set(func(c *catalog) { c.favs = []string{"e", "f"} })
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckEvery+time.Minute))
	e.drain(t)
	assert.Equal(t, []string{"e"}, cached(t, e.c), "one that worked isn't")
}

// Reading a whole library or its favorites takes a turn for every read, and a
// retry goes on where the last one stopped.
func TestWholeLibrariesAndFavoritesAreReadInTurns(t *testing.T) {
	for kind, first := range map[string]string{KindEverything: "albums", KindFavorites: "favorites"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			e := setup(t, "", nil, nil)
			e.c.pause = 60 * time.Millisecond
			e.cat.set(func(c *catalog) { c.favAlbums, c.refused = []string{"A1", "A2"}, "A2" })
			e.setRules(t, Rule{Kind: kind})
			start := time.Now()
			require.NoError(t, e.m.Turn(ctx, e.lib, e.c.pause, func() error { return nil }))
			e.c.Sync(ctx, e.lib, all)
			failed := 2 // the list and A2, and A1 when it came first
			e.cat.set(func(c *catalog) { failed = len(c.listedAt); c.refused = "" })
			read := e.cat.reads("A1")
			e.c.recheck(ctx, time.Now().Add(holdoff.RecheckTick+time.Minute))
			e.cat.mu.Lock()
			at := e.cat.listedAt
			e.cat.mu.Unlock()
			assert.Len(t, at, failed+3-read)
			for i, when := range at {
				assert.GreaterOrEqual(t, when.Sub(start), time.Duration(i+1)*e.c.pause-5*time.Millisecond)
			}
			assert.Equal(t, 2, e.cat.reads(first))
			assert.Equal(t, 1, e.cat.reads("A1"), "it had answered")
			want := []string{"a", "b", "c"}
			if kind == KindFavorites {
				want = append(want, "e")
			}
			e.c.pause = 0
			e.drain(t)
			assert.ElementsMatch(t, want, cached(t, e.c))
		})
	}
}

// What failed for a rule is forgotten with it.
func TestARemovedRuleLeavesNothingBehind(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	two := e.addServer(t, "Two")
	e.cat.set(func(c *catalog) { c.fail = true })
	for _, scope := range []string{e.lib, ""} {
		rule := Rule{Kind: KindFavorites, Library: scope}
		require.NoError(t, e.c.editRules(func([]Rule) ([]Rule, error) { return []Rule{rule}, nil }))
		e.c.Sync(ctx, e.lib, all)
		e.c.Sync(ctx, two, all)
		assert.NotEmpty(t, e.c.lists)
		require.NoError(t, e.c.RemoveRule(ctx, scope, rule))
		assert.Empty(t, e.c.lists)
	}
	// One that moved away is no reason to look either.
	e.setRules(t, Rule{Kind: KindFavorites})
	e.c.Sync(ctx, e.lib, all)
	e.setRules(t, Rule{Kind: KindFavorites, Library: two})
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckTick+time.Minute))
	assert.Empty(t, e.c.lists)

	ref := source.Ref{Library: e.lib, ID: "a"}
	e.c.mu.Lock()
	e.c.queue = []job{{track: source.Track{Library: e.lib, ID: "a"}, sync: true}}
	e.c.mu.Unlock()
	up := func() bool { return true }
	e.c.tally.Failed(e.lib, ref, up)
	e.c.drop(e.lib, false)
	assert.Equal(t, 1, e.c.tally.Failed(e.lib, ref, up).Count)
}

// A filter that leaves songs out of the screen must not make the rules read a
// shorter list: the copies of the left-out songs would be pruned.
func TestAFilterOnTheScreenPrunesNoOfflineCopyOfAnArtist(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.setRules(t, Rule{Kind: KindArtist, ID: "R", Library: lib})
	e.c.Sync(ctx, lib, all)
	e.drain(t)
	require.ElementsMatch(t, []string{"a", "c", "x"}, cached(t, e.c))

	src, err := e.m.Get(lib)
	require.NoError(t, err)
	src.(*online).hidden.Store("c")
	e.c.recheck(ctx, time.Now().Add(holdoff.RecheckEvery+time.Minute))
	e.drain(t)
	assert.ElementsMatch(t, []string{"a", "c", "x"}, cached(t, e.c), "the rule read the whole list")
}
