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

func TestAWalkSaysWhetherAnythingChanged(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(3)
	m, _ := catalogManager(t, server)
	scan := func(m *Manager) string {
		stats, err := m.Scan(ctx, "srv", nil)
		require.NoError(s, err)
		if stats.Changed == nil {
			return "unknown"
		}
		return strconv.FormatBool(*stats.Changed)
	}

	s.Step("the first walk changes")
	assert.Equal(s, "true", scan(m))

	s.Step("a walk that reads the same does not")
	assert.Equal(s, "false", scan(m))

	s.Step("a new title, rating, play count and a removed track each change")
	for _, edit := range []func(){
		func() { server.tracks[0].Title = "New" },
		func() { server.tracks[1].Rating = 4 },
		func() { server.tracks[1].PlayCount = 7 },
		func() { server.tracks = server.tracks[:2] },
	} {
		server.set(edit)
		assert.Equal(s, "true", scan(m))
		assert.Equal(s, "false", scan(m))
	}

	s.Step("after a failed walk, which may have stored a part, it can't tell")
	server.set(func() { server.pageErr = errors.New("boom") })
	_, err := m.Scan(ctx, "srv", nil)
	require.Error(s, err)
	server.set(func() { server.pageErr = nil })
	assert.Equal(s, "unknown", scan(m))
	assert.Equal(s, "false", scan(m))

	s.Step("playlists count, once they were read before")
	lists, listErr := []source.Playlist{{ID: "p", Name: "Mix", TrackCount: 1}}, error(nil)
	listing := newCatalogServer(3)
	m, _ = catalogManagerOf(t, listing, listingServer{listing, &lists, &listErr})
	assert.Equal(s, "true", scan(m))
	assert.Equal(s, "false", scan(m))
	listing.set(func() { lists[0].TrackCount = 2 })
	assert.Equal(s, "true", scan(m))
	assert.Equal(s, "false", scan(m))
	listing.set(func() { listErr = errors.New("boom") })
	assert.Equal(s, "unknown", scan(m))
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
	m.awaitAll(ctx)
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
