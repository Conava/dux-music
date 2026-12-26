package library

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/loudness"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// What the scan, the player and the UI look up in the index, and what a
// polled folder's partial scan keeps.
func TestLookingUpTheIndex(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store := folderStore(s.T, "/m/a/1.flac", "/m/a/2.flac", "/m/b/3.flac", "/m/ab/4.flac")
	_, err := store.db.ExecContext(ctx, `UPDATE tracks SET album_id = 'al', artist_id = 'ar', track_no = length(path);
		INSERT OR REPLACE INTO albums (library_id, id, name, artist, artist_id, year, cover, added, listed)
		VALUES ('l', 'al', 'Album', 'Artist', 'ar', 0, 'c.jpg', 0, 1), ('l', 'bare', 'Bare', 'Artist', 'ar', 0, '', 0, 0);
		INSERT OR REPLACE INTO artists (library_id, id, name) VALUES ('l', 'ar', 'Artist')`)
	require.NoError(s, err)

	s.Step("paths and tracks")
	stamps, err := store.FileStamps(ctx, "l")
	require.NoError(s, err)
	assert.Len(s, stamps, 4)
	assert.True(s, store.HasTracksUnder(ctx, "l", "/m/a"))
	assert.False(s, store.HasTracksUnder(ctx, "l", "/m/c"))
	ref, ok := store.TrackByPath(ctx, "/m/b/3.flac")
	require.True(s, ok)
	assert.Equal(s, source.Ref{Library: "l", ID: "/m/b/3.flac"}, ref)
	_, ok = store.TrackByPath(ctx, "")
	assert.False(s, ok)
	path, ok := store.Path(ctx, "l", "/m/b/3.flac")
	assert.True(s, ok)
	assert.Equal(s, "/m/b/3.flac", path)
	_, ok = store.Path(ctx, "l", "gone")
	assert.False(s, ok)
	var each []string
	require.NoError(s, store.EachTrack(ctx, "l", func(t source.Track) { each = append(each, t.ID) }))
	assert.Equal(s, []string{"/m/a/1.flac", "/m/a/2.flac", "/m/ab/4.flac", "/m/b/3.flac"}, each)

	s.Step("a folder that is all gone, and not its namesake")
	assert.False(s, store.AllMissing(ctx, "l", "/m/a"))
	changed, err := store.MarkMissing(ctx, "l", "/m/a")
	require.NoError(s, err)
	assert.True(s, changed)
	assert.True(s, store.AllMissing(ctx, "l", "/m/a"))
	assert.False(s, store.AllMissing(ctx, "l", "/m"))
	assert.False(s, store.AllMissing(ctx, "l", "/nothing"))
	assert.Equal(s, TrackMissing, store.TrackReason(ctx, "l", "/m/a/1.flac"))
	changed, err = store.MarkMissing(ctx, "l", "/m/a")
	require.NoError(s, err)
	assert.False(s, changed)

	s.Step("named items, covers and saved tracks")
	items, err := store.Items(ctx, "l", source.Items{Tracks: []string{"/m/b/3.flac"}, Albums: []string{"al", "bare"}, Artists: []string{"ar"}})
	require.NoError(s, err)
	assert.Len(s, items.Tracks, 1)
	assert.Len(s, items.Albums, 1, "bare is off the album list")
	assert.Len(s, items.Artists, 1)
	assert.Equal(s, "Album", store.ItemName(ctx, "l", source.ItemAlbum, "al"))
	assert.Equal(s, "Artist", store.ItemName(ctx, "l", source.ItemArtist, "ar"))
	assert.Empty(s, store.ItemName(ctx, "l", source.ItemArtist, "nope"))
	cover, err := store.Cover(ctx, "l", "al")
	require.NoError(s, err)
	assert.Equal(s, "c.jpg", cover)
	for _, album := range []string{"bare", "nope"} {
		_, err = store.Cover(ctx, "l", album)
		assert.ErrorIs(s, err, source.ErrNotFound, album)
	}
	used, err := store.CoverInUse(ctx, "l", "c.jpg")
	require.NoError(s, err)
	assert.True(s, used)
	used, err = store.CoverInUse(ctx, "l", "other.jpg")
	require.NoError(s, err)
	assert.False(s, used)
	on := true
	require.NoError(s, store.SetMark(ctx, "l", source.ItemTrack, "online", &on, nil))
	assert.True(s, store.Saved(ctx, "l", "online"))
	assert.True(s, store.Saved(ctx, "l", "/m/b/3.flac"))
	assert.False(s, store.Saved(ctx, "l", "nope"))
	six := 6
	assert.Error(s, store.SetMark(ctx, "l", source.ItemTrack, "x", nil, &six))
	assert.Error(s, store.SetMark(ctx, "l", "playlist", "x", &on, nil))

	s.Step("an artist's files, without the missing ones")
	paths, err := store.ArtistPaths(ctx, "l", "ar", 10)
	require.NoError(s, err)
	assert.Equal(s, []string{"/m/b/3.flac", "/m/ab/4.flac"}, paths)

	s.Step("silence and loudness, measured or failed")
	require.NoError(s, store.SetMeasured(ctx, "l", "/m/b/3.flac", &loudness.Result{Gain: -7, Silence: loudness.Silence{Start: 1, End: 2}}))
	require.NoError(s, store.SetMeasured(ctx, "l", "/m/ab/4.flac", nil))
	assert.Equal(s, loudness.Silence{Start: 1, End: 2}, store.Silence(ctx, "l", "/m/b/3.flac"))
	gain, ok := store.LoudnessGain(ctx, "l", "/m/b/3.flac")
	assert.True(s, ok)
	assert.Equal(s, -7.0, gain)
	_, ok = store.LoudnessGain(ctx, "l", "/m/ab/4.flac")
	assert.False(s, ok)
	pending, err := store.PendingMeasure(ctx, "l", true, 10)
	require.NoError(s, err)
	assert.Empty(s, pending, "a failed one is not measured again")

	s.Step("a partial scan keeps what it touches and what may only be unmounted")
	batch, err := store.Begin(ctx, "l", 2)
	require.NoError(s, err)
	folders, err := batch.PendingFolders(ctx)
	require.NoError(s, err)
	assert.ElementsMatch(s, []string{"/m/a", "/m/ab", "/m/b"}, folders)
	require.NoError(s, batch.Touch(ctx, "/m/b/3.flac"))
	require.NoError(s, batch.KeepMissing(ctx, "/m/ab"))
	removed, err := batch.Finish(ctx)
	require.NoError(s, err)
	assert.Equal(s, 2, removed)
	stamps, err = store.FileStamps(ctx, "l")
	require.NoError(s, err)
	assert.ElementsMatch(s, []string{"/m/b/3.flac", "/m/ab/4.flac"}, slices.Collect(func(yield func(string) bool) {
		for p := range stamps {
			if !yield(p) {
				return
			}
		}
	}))
	assert.True(s, store.AllMissing(ctx, "l", "/m/ab"))

	s.Step("which libraries still wait for a scan")
	unscanned, err := store.Unscanned(ctx)
	require.NoError(s, err)
	assert.Equal(s, []string{"l"}, unscanned)
	require.NoError(s, store.UpdateLibraryIndexed(ctx, source.Library{ID: "l", Name: "Renamed", Enabled: true}))
	require.NoError(s, store.SetScanned(ctx, "l"))
	unscanned, err = store.Unscanned(ctx)
	require.NoError(s, err)
	assert.Empty(s, unscanned)
	scans, err := store.LastScans(ctx)
	require.NoError(s, err)
	assert.NotZero(s, scans["l"])
	require.NoError(s, store.ClearScanned(ctx, "l"))
	unscanned, err = store.Unscanned(ctx)
	require.NoError(s, err)
	assert.Equal(s, []string{"l"}, unscanned)
}

// playlistServer is a synced server with one server playlist.
type playlistServer struct {
	*catalogServer
	broken *atomic.Bool
}

func (s playlistServer) Playlists(context.Context) ([]source.Playlist, error) {
	if s.broken.Load() {
		return nil, errList
	}
	return []source.Playlist{{Library: "srv", ID: "p1", Name: "Road"}}, nil
}
func (playlistServer) Playlist(context.Context, string) (source.Playlist, error) {
	return source.Playlist{Tracks: []source.Track{{ID: "t1"}}}, nil
}

// `dmusic shuffle` draws from everything, the favorites, one library or a
// playlist, track by track or album by album, without what is blocked.
func TestShuffleSources(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(4)
	server.tracks[1].Favorite = true
	var broken atomic.Bool
	m, _ := catalogManagerOf(s.T, server, playlistServer{server, &broken})
	draw := func(sh Shuffle) []string {
		tracks, err := sh.Feed.Next(ctx, 10)
		require.NoError(s, err)
		ids := trackIDsOf(tracks)
		slices.Sort(ids)
		return ids
	}

	s.Step("a library that isn't synced can't be shuffled as a whole")
	_, err := m.ShuffleSource(ctx, "library", "srv")
	assert.ErrorContains(s, err, "can't be shuffled")
	_, err = m.Scan(ctx, "srv", nil)
	require.NoError(s, err)

	s.Step("each way of naming what to shuffle")
	sh, err := m.ShuffleSource(ctx, "tracks", "")
	require.NoError(s, err)
	assert.Equal(s, player.Origin{Kind: "tracks", Name: "All tracks"}, sh.Origin)
	assert.Equal(s, []string{"t0", "t1", "t2", "t3"}, draw(sh))
	sh, err = m.ShuffleSource(ctx, "library", "server")
	require.NoError(s, err)
	assert.Equal(s, player.Origin{Kind: "library", Library: "srv", ID: "srv", Name: "Server"}, sh.Origin)
	sh, err = m.ShuffleSource(ctx, "favorites", "")
	require.NoError(s, err)
	assert.Equal(s, []string{"t1"}, trackIDsOf(sh.Tracks))
	sh, err = m.ShuffleSource(ctx, "playlist", "road")
	require.NoError(s, err)
	assert.Equal(s, []string{"t1"}, trackIDsOf(sh.Tracks))
	assert.Equal(s, "p1", sh.Origin.ID)
	for _, from := range [][2]string{{"playlist", "nope"}, {"library", "nope"}, {"bogus", ""}} {
		_, err = m.ShuffleSource(ctx, from[0], from[1])
		assert.Error(s, err, from)
	}

	s.Step("a server that can't list its playlists is passed over, one that can't count its tracks too")
	broken.Store(true)
	_, err = m.ShuffleSource(ctx, "playlist", "road")
	assert.ErrorContains(s, err, "no playlist named")
	assert.Empty(s, m.pools(ctx, []source.Source{uncounted{fakeServer{lib: source.Library{ID: "x"}}}}))

	s.Step("album by album marks the origin")
	sh, err = m.PickSource(ctx, "tracks", "", true)
	require.NoError(s, err)
	assert.True(s, sh.Origin.Albums)
	tracks, err := sh.Feed.Next(ctx, 1)
	require.NoError(s, err)
	assert.NotEmpty(s, tracks)
	sh, err = m.PickSource(ctx, "favorites", "", true)
	require.NoError(s, err)
	assert.True(s, sh.Origin.Albums)
	assert.Nil(s, sh.Feed)

	s.Step("blocked tracks stay out of every feed, and a feed of only blocked ones ends")
	var all atomic.Bool
	m.SetBlocked(func(t source.Track) bool { return all.Load() || t.ID == "t2" })
	sh, err = m.PickSource(ctx, "tracks", "", false)
	require.NoError(s, err)
	assert.Equal(s, []string{"t0", "t1", "t3"}, draw(sh))
	sh.Feed.(interface{ DropLibrary(string) }).DropLibrary("srv")
	assert.Empty(s, draw(sh), "a removed library is drawn from no more")
	all.Store(true)
	sh, err = m.ShuffleSource(ctx, "tracks", "")
	require.NoError(s, err)
	assert.Empty(s, draw(sh))
}

type uncounted struct{ fakeServer }

func (uncounted) TrackCount(context.Context) (int, error)                   { return 0, errList }
func (uncounted) RandomTracks(context.Context, int) ([]source.Track, error) { return nil, errList }

// failingGate is a gated server that says why a stream broke.
type failingGate struct{ gatedServer }

var errBroke = errors.New("broke")

func (failingGate) StreamFailure(string) error { return errBroke }

// What the player and the downloads ask the manager about one library.
func TestDownloadsTakeTurnsAtAGatedService(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	var wait atomic.Int64
	var asked atomic.Int32
	m := gatedManager(s.T, &wait, &asked)
	src, err := m.Get("srv")
	require.NoError(s, err)
	gated := src.(*gatedServer)

	s.Step("only a gated library makes downloads take turns")
	assert.True(s, m.Gated("srv"))
	assert.False(s, m.Gated("nope"))
	assert.Same(s, m.Pacer("srv"), m.Pacer("srv"))
	ran := 0
	require.NoError(s, m.Turn(ctx, "nope", time.Hour, func() error { ran++; return nil }))
	require.NoError(s, m.Turn(ctx, "srv", time.Hour, func() error { ran++; return nil }))
	assert.Equal(s, 2, ran)
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	err = m.Turn(short, "srv", time.Hour, func() error { ran++; return nil })
	assert.ErrorIs(s, err, context.DeadlineExceeded, "the pause after the last one")
	assert.Equal(s, 2, ran)

	s.Step("how long the service makes downloads wait")
	wait.Store(int64(time.Minute))
	assert.Equal(s, time.Minute, m.StreamsWait("srv"))
	assert.Zero(s, m.StreamsWait("nope"))

	s.Step("why a stream broke")
	assert.NoError(s, m.StreamFailure(source.Ref{Library: "srv", ID: "a"}))
	m.mu.Lock()
	m.sources["srv"] = &failingGate{*gated}
	m.mu.Unlock()
	assert.ErrorIs(s, m.StreamFailure(source.Ref{Library: "srv", ID: "a"}), errBroke)
	assert.NoError(s, m.StreamFailure(source.Ref{Library: "nope", ID: "a"}))

	s.Step("libraries are found by id or name")
	for _, key := range []string{"srv", "server"} {
		found, err := m.Find(ctx, key)
		require.NoError(s, err, key)
		assert.Equal(s, "srv", found.Library().ID)
	}
	_, err = m.Find(ctx, "nope")
	assert.Error(s, err)

	s.Step("a server track's audio is its copy here")
	ref := source.Ref{Library: "srv", ID: "a"}
	_, ok := m.AudioFile(ctx, ref)
	assert.False(s, ok, "no cache yet")
	cached, _ := m.Cached(ctx, ref)
	assert.False(s, cached)
	m.SetOffline(fakeOffline{cached: "a"})
	path, ok := m.AudioFile(ctx, ref)
	assert.True(s, ok)
	assert.Equal(s, "/cache/x", path)
	cached, _ = m.Cached(ctx, ref)
	assert.True(s, cached)
	_, ok = m.AudioFile(ctx, source.Ref{Library: "srv", ID: "b"})
	assert.False(s, ok)
	_, ok = m.AudioFile(ctx, source.Ref{Library: "nope", ID: "a"})
	assert.False(s, ok)
	assert.False(s, m.SignedOut("srv"))
	assert.NotNil(s, m.Store())
	assert.Nil(s, m.Meter())
}

// A heart on items a job already knows is indexed from those facts, without
// asking the server about each.
func TestExpectedHeartsNeedNoRequest(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(1)
	m, store := catalogManager(s.T, server)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(s, err)
	forget := m.Expect("srv", source.SearchResult{
		Tracks:  []source.Track{{ID: "new", Title: "New"}},
		Albums:  []source.Album{{ID: "x", Name: "Fresh", Tracks: []source.Track{{ID: "x1", Title: "One"}}}},
		Artists: []source.Artist{{ID: "nu", Name: "Newcomer"}},
	})
	asked := server.live.Load()
	on := true

	s.Step("each kind is stored from what was expected")
	m.MarkChanged(ctx, "srv", source.ItemTrack, "new", &on, nil)
	m.MarkChanged(ctx, "srv", source.ItemAlbum, "x", &on, nil)
	m.MarkChanged(ctx, "srv", source.ItemArtist, "nu", &on, nil)
	require.Eventually(s, func() bool {
		albums, artists := favoriteItemIDs(s.T, m)
		return slices.Contains(favoriteIDs(s.T, m), "new") && slices.Contains(albums, "x") && slices.Contains(artists, "nu")
	}, testenv.Wait, time.Millisecond)
	album, err := store.Album(ctx, "srv", "x")
	require.NoError(s, err)
	assert.Equal(s, []string{"x1"}, trackIDsOf(album.Tracks))
	assert.Equal(s, asked, server.live.Load())

	s.Step("what the job forgot is not known any more")
	assert.True(s, m.addExpected(ctx, "srv", source.ItemTrack, "new"))
	forget()
	assert.False(s, m.addExpected(ctx, "srv", source.ItemTrack, "new"))
}

// linkServer knows links starting with its prefix.
type linkServer struct{ fakeServer }

func (s linkServer) LinkedTrack(link string) (source.Track, bool) {
	id, ok := strings.CutPrefix(link, "svc:")
	return source.Track{ID: id}, ok
}
func (linkServer) LinkedCover(string) (string, bool) { return "", false }
func (linkServer) ParseLink(link string) (source.LinkTarget, bool) {
	return source.LinkTarget{}, strings.HasPrefix(link, "svc:")
}
func (linkServer) ShareLink(string, string) (string, bool) { return "", false }

type accountServer struct{ fakeServer }

func (accountServer) Accounts(context.Context) ([]source.AccountChoice, error) {
	return []source.AccountChoice{{Name: "Kim"}}, nil
}
func (accountServer) SameAccount(_, _ map[string]any) bool { return false }

type unavailableServer struct{ fakeServer }

func (unavailableServer) Unavailable() Reason                             { return Reason{} }
func (unavailableServer) TrackUnavailable(context.Context, string) Reason { return Reason{} }

// indexedFolder is a source whose index follows its config.
type indexedFolder struct{ fakeServer }

func (indexedFolder) IndexChanged(_, _ map[string]any) bool { return true }

// A link finds the library that knows it, and a kind without libraries still
// says whether it could open one.
func TestLinksAndSetupQuestions(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store, err := Open(ctx, dbPath(s.T))
	require.NoError(s, err)
	t.Cleanup(func() { store.Close() })
	for i, kind := range []string{"link", "plain", "folder", "link"} {
		require.NoError(s, store.AddLibrary(ctx, source.Library{ID: fmt.Sprint(kind, i), Kind: kind, Name: kind, Enabled: i < 3}))
	}
	m := NewManager(store, source.Registry{
		"link": func(l source.Library, _ source.Env) (source.Source, error) {
			return linkServer{fakeServer{lib: l}}, nil
		},
		"plain": func(l source.Library, _ source.Env) (source.Source, error) { return fakeServer{lib: l}, nil },
		"folder": func(l source.Library, _ source.Env) (source.Source, error) {
			return indexedFolder{fakeServer{lib: l}}, nil
		},
		"broken": func(source.Library, source.Env) (source.Source, error) { return nil, errors.New("no") },
	}, source.Env{Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(s, m.Load(ctx))
	m.awaitAll(ctx)

	s.Step("only enabled libraries that know links")
	assert.True(s, m.KnowsLink("svc:abc"))
	assert.False(s, m.KnowsLink("http://else"))
	srcs, err := m.LinkSources(ctx)
	require.NoError(s, err)
	require.Len(s, srcs, 1)
	track, ok := ResolveLink(srcs, "svc:abc")
	require.True(s, ok)
	assert.Equal(s, source.Ref{Library: "link0", ID: "abc"}, track.Ref())
	_, ok = ResolveLink(srcs, "http://else")
	assert.False(s, ok)

	s.Step("accounts of a kind that has none")
	_, err = m.Accounts(ctx, "plain", map[string]any{}, nil)
	assert.Equal(s, CodeNoAccounts, refusal(err).Code)
	_, err = m.Accounts(ctx, "nope", nil, nil)
	assert.Error(s, err)
	_, err = m.Accounts(ctx, "broken", nil, nil)
	assert.Error(s, err)

	s.Step("a kind with accounts lists them")
	m.registry["many"] = func(l source.Library, _ source.Env) (source.Source, error) {
		return accountServer{fakeServer{lib: l}}, nil
	}
	accounts, err := m.Accounts(ctx, "many", map[string]any{}, nil)
	require.NoError(s, err)
	assert.Equal(s, []source.AccountChoice{{Name: "Kim"}}, accounts)

	s.Step("another player changes which lists can play")
	var told []any
	m.SetPublish(func(topic string, data any) { told = append(told, data) })
	m.sources["plain1"] = unavailableServer{fakeServer{lib: source.Library{ID: "plain1"}}}
	m.SetPlayable([]string{"flac"})
	assert.Equal(s, []any{map[string]any{"type": "indexChanged", "library": "plain1"}}, told)
	assert.Equal(s, []string{"flac"}, m.playableList())

	s.Step("only an index that follows its config can be outdated")
	assert.True(s, m.IndexOutdated(ctx, "folder2"))
	require.NoError(s, store.SetScanned(ctx, "folder2"))
	assert.False(s, m.IndexOutdated(ctx, "folder2"))
	assert.False(s, m.IndexOutdated(ctx, "plain1"))
	assert.False(s, m.IndexOutdated(ctx, "nope"))
}

// The system bus tells of network changes and of a metered connection; a
// private bus stands in for it.
func TestWatchingTheSystemBus(t *testing.T) {
	s := testenv.NewSteps(t)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	s.Step("without a system bus nothing is watched")
	assert.False(s, WatchMetered(ctx, func(bool) {}))
	WatchNetwork(ctx, func() { s.Error("a change without a bus") })

	address := testenv.PrivateBus(s.T)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", address)
	nm, err := dbus.Connect(address)
	require.NoError(s, err)
	s.Cleanup(func() { nm.Close() })
	_, err = nm.RequestName(nmName, dbus.NameFlagDoNotQueue)
	require.NoError(s, err)
	require.NoError(s, nm.Export(metered{}, nmPath, nmProps))

	s.Step("the connection's state is read, then followed")
	changes := make(chan bool, 8)
	assert.True(s, WatchMetered(ctx, func(m bool) { changes <- m }))
	require.NoError(s, nm.Emit(nmPath, nmProps+".PropertiesChanged", nmName, map[string]dbus.Variant{"Other": dbus.MakeVariant(1)}, []string{}))
	require.NoError(s, nm.Emit(nmPath, nmProps+".PropertiesChanged", nmName, map[string]dbus.Variant{"Metered": dbus.MakeVariant(uint32(2))}, []string{}))
	select {
	case m := <-changes:
		assert.False(s, m)
	case <-time.After(testenv.Wait):
		s.Fatal("no change heard")
	}

	s.Step("the network watch ends with its context")
	short, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	WatchNetwork(short, func() {})
	assert.Error(s, short.Err())
}

// metered is NetworkManager's property interface with the connection metered.
type metered struct{}

func (metered) Get(string, string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(uint32(1)), nil
}

// folderSource scans like a local library: its index follows its folders.
type folderSource struct {
	fakeServer
	scans *atomic.Int32
	// during runs inside the next scan.
	during *atomic.Pointer[func()]
	// fail makes the running scan end with an error.
	fail *atomic.Bool
}

func (s folderSource) Scan(context.Context, func(done, total int)) (source.ScanStats, error) {
	s.scans.Add(1)
	if f := s.during.Swap(nil); f != nil {
		(*f)()
	}
	if s.fail.Swap(false) {
		return source.ScanStats{}, errors.New("cut off")
	}
	return source.ScanStats{Seen: 1}, nil
}
func (folderSource) IndexChanged(before, after map[string]any) bool {
	return before["folder"] != after["folder"]
}

// A change of the folders scans again, also one made while a scan runs.
func TestAChangedIndexConfigScansAgain(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	store, err := Open(ctx, dbPath(s.T))
	require.NoError(s, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "dir", Kind: "folder", Name: "Dir", Enabled: true, Config: map[string]any{"folder": "a"}}))
	var scans atomic.Int32
	var during atomic.Pointer[func()]
	var fail atomic.Bool
	ping := make(chan struct{})
	close(ping)
	m := NewManager(store, source.Registry{"folder": func(l source.Library, _ source.Env) (source.Source, error) {
		return &folderSource{fakeServer{lib: l, down: &atomic.Bool{}, ping: ping}, &scans, &during, &fail}, nil
	}}, source.Env{Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(s, m.Load(ctx))
	m.awaitAll(ctx)
	scanned := func() bool { return !m.IndexOutdated(ctx, "dir") }
	change := func(folder string) {
		_, err := m.Update(ctx, "dir", "", map[string]any{"folder": folder}, nil)
		require.NoError(s, err)
	}

	s.Step("a scan marks the library scanned")
	assert.False(s, scanned())
	stats, err := m.Scan(ctx, "dir", nil)
	require.NoError(s, err)
	assert.Equal(s, 1, stats.Seen)
	assert.True(s, scanned())

	s.Step("another folder scans in the background")
	var rescans atomic.Int32
	m.SetRescan(func(id string) {
		_, _ = m.Scan(ctx, id, nil)
		rescans.Add(1)
	})
	change("b")
	require.Eventually(s, func() bool { return rescans.Load() == 1 && scanned() }, testenv.Wait, time.Millisecond)

	s.Step("a change during a scan scans once more")
	f := func() {
		change("c")
		_, err := m.Scan(ctx, "dir", nil)
		assert.ErrorIs(s, err, ErrScanning)
	}
	during.Store(&f)
	before := scans.Load()
	_, err = m.Scan(ctx, "dir", nil)
	require.NoError(s, err)
	require.Eventually(s, func() bool { return rescans.Load() == 2 && scans.Load() == before+2 && scanned() }, testenv.Wait, time.Millisecond)

	s.Step("a rename that cuts a scan off scans again, a plain failure doesn't")
	rename := func() {
		_, err := m.Update(ctx, "dir", "Renamed", nil, nil)
		require.NoError(s, err)
		fail.Store(true)
	}
	during.Store(&rename)
	before = scans.Load()
	_, err = m.Scan(ctx, "dir", nil)
	require.Error(s, err)
	require.Eventually(s, func() bool { return rescans.Load() == 3 && scans.Load() == before+2 }, testenv.Wait, time.Millisecond)
	fail.Store(true)
	_, err = m.Scan(ctx, "dir", nil)
	require.Error(s, err)
	assert.Never(s, func() bool { return scans.Load() != before+3 }, 50*time.Millisecond, time.Millisecond)

	s.Step("what the daemon asks of a library without a gate")
	assert.True(s, m.Answers(ctx, "dir"))
	assert.False(s, m.Answers(ctx, "nope"))
	assert.Zero(s, m.TurnIn("dir"))
	assert.False(s, m.NeverSyncs("dir"), "it can be scanned")
	assert.False(s, m.NeverSyncs("nope"))
	w := m.Writes("dir")
	assert.NoError(s, w.Context().Err())
	change("d")
	assert.NoError(s, w.Context().Err(), "another folder is the same library")

	s.Step("a closing manager scans nothing")
	m.Close()
	_, err = m.Scan(ctx, "dir", nil)
	assert.Error(s, err)
}

// A failed read or write is an error: an empty answer would pass for an empty
// library, and a backup written from it would lose what is stored.
func TestAFailingDatabaseIsAnError(t *testing.T) {
	ctx := context.Background()
	store := folderStore(t, "/m/a.flac")
	m := NewManager(store, source.Registry{}, source.Env{Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(t, store.Close())
	for name, read := range map[string]func() error{
		"libraries":         func() error { _, err := store.Libraries(ctx); return err },
		"marks":             func() error { _, err := store.Marks(ctx); return err },
		"picks":             func() error { _, err := store.Picks(ctx); return err },
		"restore marks":     func() error { return store.RestoreMarks(ctx, nil, true) },
		"restore picks":     func() error { return store.RestorePicks(ctx, nil, true) },
		"restore libraries": func() error { return store.RestoreLibraries(ctx, nil, true) },
		"folder": func() error {
			_, err := store.Folder(ctx, "l", []string{"/m"}, nil, source.FolderQuery{})
			return err
		},
		"folder search": func() error {
			_, err := store.Folder(ctx, "l", []string{"/m"}, nil, source.FolderQuery{Search: "a"})
			return err
		},
		"one folder": func() error {
			_, err := store.Folder(ctx, "l", []string{"/m"}, nil, source.FolderQuery{Path: "m"})
			return err
		},
		"file stamps":  func() error { _, err := store.FileStamps(ctx, "l"); return err },
		"items":        func() error { _, err := store.Items(ctx, "l", source.Items{}); return err },
		"each track":   func() error { return store.EachTrack(ctx, "l", func(source.Track) {}) },
		"favorites":    func() error { _, err := store.Favorites(ctx, "l"); return err },
		"songs":        func() error { _, err := store.Songs(ctx, "l"); return err },
		"artists":      func() error { _, err := store.Artists(ctx, "l"); return err },
		"albums":       func() error { _, err := store.Albums(ctx, "l", ""); return err },
		"artist":       func() error { _, err := store.ArtistInfo(ctx, "l", "a"); return err },
		"artist files": func() error { _, err := store.ArtistPaths(ctx, "l", "a", 1); return err },
		"search":       func() error { _, err := store.Search(ctx, "l", "a", 1); return err },
		"pending":      func() error { _, err := store.PendingMeasure(ctx, "l", true, 1); return err },
		"unscanned":    func() error { _, err := store.Unscanned(ctx); return err },
		"last scans":   func() error { _, err := store.LastScans(ctx); return err },
		"synced":       func() error { _, err := store.SyncedLibraries(ctx); return err },
		"marks of ids": func() error {
			_, err := store.FavoriteMarks(ctx, "l", source.ItemTrack, []string{"a"})
			return err
		},
		"missing":       func() error { _, err := store.MarkMissing(ctx, "l", "/m"); return err },
		"library":       func() error { _, err := store.Library(ctx, "l"); return err },
		"add library":   func() error { return store.AddLibrary(ctx, source.Library{ID: "n"}) },
		"set scanned":   func() error { return store.SetScanned(ctx, "l") },
		"clear scanned": func() error { return store.ClearScanned(ctx, "l") },
		"rename":        func() error { return store.UpdateLibrary(ctx, source.Library{ID: "l"}) },
		"reindex":       func() error { return store.UpdateLibraryIndexed(ctx, source.Library{ID: "l"}) },
		"account":       func() error { return store.UpdateLibraryAccount(ctx, source.Library{ID: "l"}, nil) },
		"enable":        func() error { return store.SetEnabled(ctx, "l", false) },
		"remove":        func() error { return store.RemoveLibrary(ctx, "l") },
		"add track":     func() error { return store.AddServerTrack(ctx, "l", source.Track{ID: "n"}) },
		"add album":     func() error { return store.AddServerAlbum(ctx, "l", source.Album{ID: "n"}, true) },
		"add artist":    func() error { return store.AddServerArtist(ctx, "l", source.Artist{ID: "n"}) },
		"stale":         func() error { _, err := store.Stale(ctx); return err },
		"state":         func() error { _, _, err := store.CatalogState(ctx, "l"); return err },
		"forgets":       func() error { _, err := store.PendingForgets(ctx); return err },
		"stamp":         func() error { return store.SetCatalogStamp(ctx, "l", "s") },
		"synced stamp":  func() error { return store.SetCatalogSynced(ctx, "l", "s") },
		"clear catalog": func() error { return store.ClearCatalog(ctx, "l", true) },
		"short favorites": func() error {
			_, _, err := store.FavoritesShort(ctx, "l", source.SearchResult{})
			return err
		},
		"apply favorites": func() error {
			_, err := store.ApplyFavorites(ctx, "l", source.SearchResult{}, 0, nil, true)
			return err
		},
		"clear favorites": func() error { _, err := store.ClearFavorites(ctx, "l"); return err },
		"local favorites": func() error { _, err := store.LocalFavorites(ctx, "l"); return err },
		"marked":          func() error { _, err := store.Marked(ctx, "l"); return err },
		"unfavorited": func() error {
			_, err := store.Unfavorited(ctx, "l", map[string]string{"a": "b"})
			return err
		},
		"plays": func() error { return store.ApplyPlays(ctx, "l", []source.Track{{ID: "a", PlayCount: 1}}) },
		"play":  func() error { return store.AddPlay(ctx, "l", "a", 1) },
		"set picks": func() error {
			return store.SetPicks(ctx, []source.Ref{{Library: "l", ID: "a"}}, source.Ref{Library: "l", ID: "b"})
		},
		"mark":        func() error { on := true; return store.SetMark(ctx, "l", source.ItemTrack, "a", &on, nil) },
		"unmark":      func() error { off := false; return store.SetMark(ctx, "l", source.ItemTrack, "a", &off, nil) },
		"measured":    func() error { return store.SetMeasured(ctx, "l", "a", nil) },
		"album moves": func() error { _, err := store.AlbumMoves(ctx, "l"); return err },
		"page":        func() error { _, err := store.TrackPage(ctx, "l", source.TrackQuery{Limit: 1}); return err },
		"by id":       func() error { _, err := store.TracksByID(ctx, "l", []string{"a"}); return err },
		"album":       func() error { _, err := store.Album(ctx, "l", "a"); return err },
		"random":      func() error { _, err := store.RandomTracks(ctx, "l", 1); return err },
		"count":       func() error { _, err := store.TrackCount(ctx, "l"); return err },
		"by artists": func() error {
			_, err := store.TracksByArtists(ctx, "l", []string{"a"}, 1)
			return err
		},
		"collaborators": func() error { _, err := store.Collaborators(ctx, "l", []string{"a"}, 1); return err },
		"by genre":      func() error { _, err := store.TracksByGenre(ctx, "l", "Rock", 1); return err },
		"scan": func() error {
			b, err := store.Begin(ctx, "l", 9)
			require.NoError(t, err)
			defer b.Abort()
			return b.PutTrack(ctx, IndexedTrack{Path: "/m/b.flac"}, "")
		},
		"finish": func() error {
			b, err := store.Begin(ctx, "l", 9)
			require.NoError(t, err)
			_, err = b.Finish(ctx)
			return err
		},
		"load":          func() error { return m.Load(ctx) },
		"list":          func() error { _, err := m.List(ctx); return err },
		"working":       func() error { _, err := m.Working(ctx); return err },
		"find":          func() error { _, err := m.Find(ctx, "l"); return err },
		"all favorites": func() error { _, err := m.Favorites(ctx); return err },
		"links":         func() error { _, err := m.LinkSources(ctx); return err },
		"tracks of refs": func() error {
			_, err := m.Tracks(ctx, []source.Ref{{Library: "l", ID: "a"}})
			return err
		},
		"shuffle all":       func() error { _, err := m.ShuffleSource(ctx, "tracks", ""); return err },
		"shuffle playlists": func() error { _, err := m.ShuffleSource(ctx, "playlist", "a"); return err },
		"remove library":    func() error { return m.Remove(ctx, "l") },
		"turn off":          func() error { return m.SetEnabled(ctx, "l", false) },
		"edit": func() error {
			_, err := m.Update(ctx, "l", "n", nil, nil)
			return err
		},
		"add":        func() error { _, err := m.Add(ctx, "x", "n", nil, nil); return err },
		"connection": func() error { return m.SetConnection(ctx, "l", ConnectionChange{}) },
		"options":    func() error { _, err := m.SetOptions(ctx, "l", Options{}); return err },
	} {
		assert.Error(t, read(), name)
	}
}

// brokenList is a server one of whose lists fails.
type brokenList struct {
	*catalogServer
	broken *string
}

var errList = errors.New("HTTP 500")

func (b brokenList) Artists(ctx context.Context) ([]source.Artist, error) {
	if *b.broken == "artists" {
		return nil, errList
	}
	return b.catalogServer.Artists(ctx)
}
func (b brokenList) Albums(ctx context.Context, artist string) ([]source.Album, error) {
	if *b.broken == "albums" {
		return nil, errList
	}
	return b.catalogServer.Albums(ctx, artist)
}
func (b brokenList) CatalogChanged(ctx context.Context, stamp string) (bool, string, error) {
	if *b.broken == "stamp" {
		return false, "", errList
	}
	return b.catalogServer.CatalogChanged(ctx, stamp)
}

// A list that fails ends the walk or the favorites with what was stored still
// there, and one library's failure doesn't empty another's favorites.
func TestAFailingListChangesNothing(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	server := newCatalogServer(3)
	server.tracks[1].Favorite = true
	server.favorite = source.SearchResult{Tracks: []source.Track{{ID: "t1"}}}
	broken := ""
	m, store := catalogManagerOf(s.T, server, brokenList{server, &broken})
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(s, err)

	for _, list := range []string{"artists", "albums", "stamp"} {
		s.Step(list + " fail")
		broken = list
		server.set(func() { server.tracks = server.tracks[:1] })
		_, err = m.Scan(ctx, "srv", nil)
		assert.ErrorIs(s, err, errList)
		assert.Equal(s, 3, stored(s, store))
		assert.Equal(s, []string{"t1"}, favoriteIDs(s, m))
	}

	s.Step("a stopped walk removes nothing")
	broken = ""
	stopped, cancel := context.WithCancel(ctx)
	_, err = m.Scan(stopped, "srv", func(int, int) { cancel() })
	assert.ErrorIs(s, err, context.Canceled)
	assert.Equal(s, 3, stored(s, store))

	s.Step("an option that can't be stored stays as it was")
	_, err = m.SetOptions(stopped, "srv", Options{SyncFavorites: boolPtr(false)})
	assert.Error(s, err)
	assert.True(s, m.SyncFavorites("srv"))

	s.Step("a closed manager starts no quick connect")
	qc, _, _ := newQCManagerWith(s.T, &memSecrets{})
	qc.Close()
	_, _, err = qc.QuickConnectStart(ctx, "", "qc", "Home", map[string]any{"url": "https://a.example"}, nil)
	assert.Error(s, err)
}
