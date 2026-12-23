package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestAnOptionSetDuringAnUpdateIsKept(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(s, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "Lib", Enabled: true}))
	var hold, down atomic.Bool
	ping := make(chan struct{})
	close(ping)
	probing, release := make(chan struct{}), make(chan struct{})
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		if hold.CompareAndSwap(true, false) {
			close(probing)
			<-release
		}
		return &fakeServer{lib: l, down: &down, ping: ping}, nil
	}}, source.Env{Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(s, m.Load(ctx))
	m.awaitAll(ctx)

	s.Step("an option changes while the update waits for its probe")
	hold.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := m.Update(ctx, "lib", "Renamed", map[string]any{"edited": true}, nil)
		done <- err
	}()
	<-probing
	require.NoError(s, m.SetConfig(ctx, "lib", "writeMarks", true))
	require.NoError(s, store.SetEnabled(ctx, "lib", false))
	close(release)
	require.NoError(s, <-done)

	s.Step("both changes are stored")
	lib, err := m.Library(ctx, "lib")
	require.NoError(s, err)
	assert.Equal(s, map[string]any{"edited": true, "writeMarks": true}, lib.Config)
	assert.Equal(s, "Renamed", lib.Name)
	assert.False(s, lib.Enabled)
}

func TestOptionsSetAtOnceAreAllKept(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "Lib", Enabled: true}))
	m := NewManager(store, source.Registry{}, source.Env{})
	t.Cleanup(m.Close)
	want := map[string]any{}
	var wg sync.WaitGroup
	for _, key := range strings.Fields("a b c d e f g h") {
		want[key] = true
		wg.Go(func() { assert.NoError(t, m.SetConfig(ctx, "lib", key, true)) })
	}
	wg.Wait()
	lib, err := m.Library(ctx, "lib")
	require.NoError(t, err)
	assert.Equal(t, want, lib.Config)
}

// usedIndex is a cache that tells a look from a use.
type usedIndex struct {
	Offline
	used *atomic.Int32
}

func (o usedIndex) Cached(context.Context, source.Ref) (player.Stream, bool) {
	o.used.Add(1)
	return player.Stream{}, true
}
func (o usedIndex) Has(_ context.Context, ref source.Ref) (bool, bool) { return ref.ID == "kept", true }
func (o usedIndex) Buffered(context.Context, source.Ref) (player.Stream, bool) {
	return player.Stream{}, false
}
func (o usedIndex) Changes() uint64 { return 0 }

func TestAskingWhatCanPlayUsesNoCopy(t *testing.T) {
	var wait atomic.Int64
	var asked atomic.Int32
	m := gatedManager(t, &wait, &asked)
	off := usedIndex{used: new(atomic.Int32)}
	m.SetOffline(off)
	m.mu.Lock()
	m.down["srv"] = true
	m.mu.Unlock()

	ctx := context.Background()
	assert.Empty(t, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "kept"}).Code)
	assert.Equal(t, CodeServerUnreachable, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "gone"}).Code)
	assert.False(t, m.Skip(source.Ref{Library: "srv", ID: "kept"}))
	assert.Zero(t, off.used.Load())
}

// listingServer is a catalogServer that also has playlists.
type listingServer struct {
	*catalogServer
	lists   *[]source.Playlist
	listErr *error
}

func (s listingServer) Playlists(context.Context) ([]source.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.lists, *s.listErr
}

func (s listingServer) Playlist(context.Context, string) (source.Playlist, error) {
	return source.Playlist{}, source.ErrNotFound
}

func TestAWalkSaysWhatChanged(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(3)
	m, store := catalogManager(t, server)
	scan := func(m *Manager) (string, *source.Items) {
		stats, err := m.Scan(ctx, "srv", nil)
		require.NoError(s, err)
		if stats.Changed == nil {
			return "unknown", stats.Items
		}
		return strconv.FormatBool(*stats.Changed), stats.Items
	}
	says := func(m *Manager, changed string, items *source.Items) {
		t.Helper()
		got, named := scan(m)
		assert.Equal(s, changed, got)
		assert.Equal(s, items, named)
	}
	none := &source.Items{Tracks: []string{}, Albums: []string{}, Artists: []string{}}

	s.Step("the first walk changes, and names nothing: the lists came live from the server before")
	says(m, "true", nil)

	s.Step("a walk that reads the same does not")
	says(m, "false", none)

	s.Step("a track's edit names it, and its album where that shows it")
	for _, tc := range []struct {
		edit           func()
		tracks, albums []string
	}{
		{func() { server.tracks[0].Title = "New" }, []string{"t0"}, []string{}},
		{func() { server.tracks[1].Rating = 4 }, []string{"t1"}, []string{}},
		{func() { server.tracks[1].PlayCount = 7 }, []string{"t1"}, []string{}},
		{func() { server.tracks = server.tracks[:2] }, []string{"t2"}, []string{"al"}},
	} {
		server.set(tc.edit)
		says(m, "true", &source.Items{Tracks: tc.tracks, Albums: tc.albums, Artists: []string{}})
		says(m, "false", none)
	}

	s.Step("a new album names its artist too, whose album count it moves")
	server.set(func() {
		refs := []source.ArtistRef{{ID: "ar", Name: "Artist"}}
		server.moreAlbums = []source.Album{{Library: "srv", ID: "al2", Name: "Second", Artist: "Artist", ArtistID: "ar", Artists: refs}}
		server.tracks = append(server.tracks, source.Track{ID: "n", Title: "N", AlbumID: "al2", Album: "Second", ArtistID: "ar", Artist: "Artist", AlbumArtist: "Artist", Artists: refs})
	})
	says(m, "true", &source.Items{Tracks: []string{"n"}, Albums: []string{"al2"}, Artists: []string{"ar"}})

	s.Step("what was stored between two walks is named by the second")
	require.NoError(s, store.AddPlay(ctx, "srv", "t0", 5))
	server.set(func() { server.tracks[0].PlayCount, server.tracks[0].LastPlayed = 1, 5 })
	_, named := scan(m)
	assert.Equal(s, []string{"t0"}, named.Tracks)

	s.Step("a walk after a failed one names what both stored")
	server.set(func() { server.tracks[0].Title, server.pageErr = "Newer", errors.New("boom") })
	_, err := m.Scan(ctx, "srv", nil)
	require.Error(s, err)
	server.set(func() { server.pageErr = nil })
	says(m, "true", &source.Items{Tracks: []string{"t0"}, Albums: []string{}, Artists: []string{}})

	s.Step("too much to name")
	big := newCatalogServer(maxNamed + 1)
	m, _ = catalogManager(t, big)
	says(m, "true", nil)
	big.set(func() {
		for i := range big.tracks {
			big.tracks[i].Year = 1999
		}
	})
	says(m, "true", nil)

	s.Step("playlists count, once they were read before")
	lists, listErr := []source.Playlist{{ID: "p", Name: "Mix", TrackCount: 1}}, error(nil)
	listing := newCatalogServer(3)
	m, _ = catalogManagerOf(t, listing, listingServer{listing, &lists, &listErr})
	says(m, "true", nil)
	says(m, "false", none)
	listing.set(func() { lists[0].TrackCount = 2 })
	says(m, "true", none)
	says(m, "false", none)
	listing.set(func() { listErr = errors.New("boom") })
	says(m, "unknown", none)
}

// The folder watcher names tracks only; the event says what else the lists
// show differently. Older clients read its added, changed and removed.
func TestAWatchedChangeNamesWhatTheListsShow(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(2)
	m, store := catalogManager(t, server)
	events := make(chan map[string]any, 8)
	m.SetPublish(func(topic string, data any) {
		if ev, ok := data.(map[string]any); ok && topic == TopicLibraries && ev["type"] == "indexChanged" {
			events <- ev
		}
	})
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(s, err)

	s.Step("a new track in a new album")
	require.NoError(s, store.AddServerAlbum(ctx, "srv", source.Album{ID: "new", Name: "New", Tracks: []source.Track{{ID: "x", Title: "X"}}}, true))
	store.Changed("srv", &Delta{Added: []string{"x"}})
	want := map[string]any{"type": "indexChanged", "library": "srv", "added": []string{"x"}, "changed": []string(nil), "removed": []string(nil),
		"items": &source.Items{Tracks: []string{"x"}, Albums: []string{"new"}, Artists: []string{}}}
	assert.Equal(s, want, <-events)

	s.Step("tracks the watcher couldn't name")
	require.NoError(s, store.ApplyPlays(ctx, "srv", []source.Track{{ID: "t1", PlayCount: 3}}))
	store.Changed("srv", nil)
	assert.Equal(s, map[string]any{"type": "indexChanged", "library": "srv",
		"items": &source.Items{Tracks: []string{"t1"}, Albums: []string{}, Artists: []string{}}}, <-events)

	s.Step("a removed library is forgotten")
	require.NoError(s, m.Remove(ctx, "srv"))
	store.Changed("srv", nil)
	assert.NotContains(s, <-events, "items")
}

func TestReadingNamedItems(t *testing.T) {
	ctx := context.Background()
	m, store := catalogManager(t, newCatalogServer(3))
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	require.NoError(t, store.AddServerAlbum(ctx, "srv", source.Album{ID: "off", Name: "Unlisted", Tracks: []source.Track{{ID: "x", Title: "X"}}}, false))

	got, err := store.Items(ctx, "srv", source.Items{Tracks: []string{"t2", "gone"}, Albums: []string{"al", "off", "gone"}, Artists: []string{"ar", "gone"}})
	require.NoError(t, err)
	require.Len(t, got.Tracks, 1)
	assert.Equal(t, "Track 2", got.Tracks[0].Title)
	require.Len(t, got.Albums, 1, "an album off the album list is in no list")
	assert.Equal(t, 3, got.Albums[0].TrackCount)
	require.Len(t, got.Artists, 1)
	assert.Equal(t, 1, got.Artists[0].AlbumCount)
}

func TestAListFromASyncedServerComesFromTheIndex(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(3)
	m, _ := catalogManager(t, server)
	ref := func(id string) source.Ref { return source.Ref{Library: "srv", ID: id} }
	titles := func(tracks []source.Track) (out []string) {
		for _, t := range tracks {
			out = append(out, t.Library+"/"+t.Title)
		}
		return out
	}

	s.Step("before the first sync the server is asked")
	server.live.Store(0)
	got, err := m.Tracks(ctx, []source.Ref{ref("t0"), ref("t1")})
	require.NoError(s, err)
	assert.Equal(s, []string{"srv/live", "srv/live"}, titles(got))
	assert.EqualValues(s, 2, server.live.Load())

	s.Step("a list of synced tracks asks nothing")
	_, err = m.Scan(ctx, "srv", nil)
	require.NoError(s, err)
	server.live.Store(0)
	got, err = m.Tracks(ctx, []source.Ref{ref("t2"), ref("t0"), ref("t2")})
	require.NoError(s, err)
	assert.Equal(s, []string{"srv/Track 2", "srv/Track 0", "srv/Track 2"}, titles(got))
	assert.Zero(s, server.live.Load())

	s.Step("only what the index lacks is asked for")
	got, err = m.Tracks(ctx, []source.Ref{ref("t0"), ref("new")})
	require.NoError(s, err)
	assert.Equal(s, []string{"srv/Track 0", "srv/live"}, titles(got))
	assert.EqualValues(s, 1, server.live.Load())

	s.Step("one track alone is read fresh from the server")
	got, err = m.Tracks(ctx, []source.Ref{ref("t0")})
	require.NoError(s, err)
	assert.Equal(s, []string{"srv/live"}, titles(got))

	s.Step("a failing ref has its own error and the others resolve, each asked once")
	server.set(func() { server.pingErr = source.ErrNotFound })
	server.live.Store(0)
	got, errs := m.Resolve(ctx, []source.Ref{ref("t1"), ref("deleted"), {Library: "none", ID: "x"}})
	require.Len(s, errs, 3)
	require.NoError(s, errs[0])
	assert.Equal(s, "Track 1", got[0].Title)
	assert.ErrorIs(s, errs[1], source.ErrNotFound)
	assert.ErrorIs(s, errs[2], source.ErrNotFound)
	assert.EqualValues(s, 1, server.live.Load())
}

// counting is a source that counts how often it is asked about availability.
type counting struct {
	fakeServer
	library, track *atomic.Int32
}

func (c counting) Unavailable() Reason {
	c.library.Add(1)
	return Reason{Code: CodeFolderMissing, Message: "gone"}
}

func (c counting) TrackUnavailable(context.Context, string) Reason {
	c.track.Add(1)
	return Reason{}
}

func TestRefreshAsksALibraryOnce(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "Lib", Enabled: true}))
	src := counting{library: new(atomic.Int32), track: new(atomic.Int32)}
	m := NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	// Publishing the finished start asks the library too.
	require.Eventually(t, func() bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return m.reported["lib"] != ""
	}, testenv.Wait, time.Millisecond)
	require.NoError(t, store.AddServerTrack(ctx, "lib", source.Track{ID: "a", Title: "Fresh"}))
	src.library.Store(0)

	tracks := []source.Track{
		{Library: "lib", ID: "a", Title: "Old"},
		{Library: "lib", ID: "b", Title: "Kept"},
		{Library: "lib", ID: "a", Title: "Old"},
		{Library: "none", ID: "c", Title: "Lost"},
	}
	m.Refresh(ctx, tracks)

	var got []string
	for _, t := range tracks {
		got = append(got, t.Title+": "+t.UnavailableCode)
	}
	assert.Equal(t, []string{"Fresh: " + CodeFolderMissing, "Kept: " + CodeFolderMissing, "Fresh: " + CodeFolderMissing, "Lost: " + libraryOff.Code}, got)
	assert.EqualValues(t, 1, src.library.Load())
	assert.Zero(t, src.track.Load(), "the reason comes before any track's")
}

func TestRemovingALibraryDeletesOnlyItsCovers(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	cache := t.TempDir()
	m := NewManager(store, source.Registry{}, source.Env{CacheDir: cache, Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	file := func(parts ...string) string {
		p := filepath.Join(append([]string{cache}, parts...)...)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		return p
	}
	mine, other, outside := file("covers", "lib", "a.jpg"), file("covers", "other", "a.jpg"), file("audio", "a")
	// A damaged database must not turn an id into a path.
	for _, id := range []string{"lib", "..", "../audio", "."} {
		require.NoError(t, store.AddLibrary(ctx, source.Library{ID: id, Kind: "fake", Name: id}))
		require.NoError(t, m.Remove(ctx, id))
	}
	assert.NoDirExists(t, filepath.Dir(mine))
	assert.FileExists(t, other)
	assert.FileExists(t, outside)
}

// A scan of one path cleans up after what it touched, and only that.
func TestAPartialScanLeavesNoOrphans(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
	track := func(path, album, artist, albumArtist string, feat ...string) IndexedTrack {
		tr := IndexedTrack{Path: path, MTime: 1}
		tr.ID, tr.Title, tr.Album, tr.AlbumID, tr.AlbumArtist, tr.ArtistID, tr.Artist = path, path, album, album, albumArtist, albumArtist, artist
		tr.Artists = []source.ArtistRef{{ID: artist, Name: artist}}
		for _, f := range feat {
			tr.Artists = append(tr.Artists, source.ArtistRef{ID: f, Name: f})
		}
		tr.AlbumArtists = []source.ArtistRef{{ID: albumArtist, Name: albumArtist}}
		return tr
	}
	rows := func(q string) (out []string) {
		r, err := s.db.QueryContext(ctx, q)
		require.NoError(t, err)
		defer r.Close()
		for r.Next() {
			var v string
			require.NoError(t, r.Scan(&v))
			out = append(out, v)
		}
		require.NoError(t, r.Err())
		return out
	}
	b, err := s.Begin(ctx, "l", 1)
	require.NoError(t, err)
	for _, tr := range []IndexedTrack{
		track("/m/a", "First", "Ann", "Ann", "Guest"),
		track("/m/b", "Second", "Bo", "Various"),
		track("/m/c", "Third", "Cid", "Cid"),
	} {
		require.NoError(t, b.PutTrack(ctx, tr, ""))
	}
	_, err = b.Finish(ctx)
	require.NoError(t, err)

	// a is retagged and b is deleted; c is out of scope.
	b, err = s.Begin(ctx, "l", 2)
	require.NoError(t, err)
	require.NoError(t, b.PutTrack(ctx, track("/m/a", "New", "Dee", "Dee"), ""))
	removed, err := b.Finish(ctx, "/m/a", "/m/b")
	require.NoError(t, err)
	assert.Equal(t, 1, removed)

	assert.Equal(t, []string{"New", "Third"}, rows("SELECT id FROM albums ORDER BY id"))
	assert.Equal(t, []string{"Cid", "Dee"}, rows("SELECT id FROM artists ORDER BY id"))
	assert.Equal(t, []string{"album New", "album Third", "track /m/a", "track /m/c"},
		rows("SELECT kind || ' ' || item_id FROM item_artists ORDER BY 1"))
}

// Path lookups seek in the (library_id, path) index instead of reading every
// track of the library.
func TestPathLookupsUseTheIndex(t *testing.T) {
	s, err := Open(context.Background(), dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	rows, err := s.db.Query("EXPLAIN QUERY PLAN SELECT path FROM tracks WHERE "+under+" AND library_id = ?2", "/m/a", "l")
	require.NoError(t, err)
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var a, b, c int
		var detail string
		require.NoError(t, rows.Scan(&a, &b, &c, &detail))
		plan = append(plan, detail)
	}
	require.NoError(t, rows.Err())
	assert.Contains(t, strings.Join(plan, "\n"), "path>? AND path<?")
}
