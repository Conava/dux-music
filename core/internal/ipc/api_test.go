package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/window"
)

// apiRig serves every group of requests over a folder library, a server with
// playlists ("p") and a player that plays into nothing.
type apiRig struct {
	r        *Registry
	deps     *Deps
	server   *editedSource
	dir      string
	home     string
	songs    []string
	loginErr error
	logins   []bool
}

func newAPIRig(t testing.TB) *apiRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rig := &apiRig{dir: t.TempDir(), server: &editedSource{}}
	rig.server.lib = source.Library{ID: "p", Name: "P"}
	rig.home = filepath.Join(rig.dir, "music")
	require.NoError(t, os.MkdirAll(rig.home, 0o755))
	for _, name := range []string{"a.wav", "b.wav", "c.wav"} {
		rig.songs = append(rig.songs, filepath.Join(rig.home, name))
		writeWAV(t, filepath.Join(rig.home, name))
	}
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "p", Kind: "fake", Name: "P", Enabled: true}))
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "r", Kind: "radio", Name: "R", Enabled: true, Config: map[string]any{source.ConfigSyncFavorites: false}}))
	libs := library.NewManager(store, source.Registry{
		local.Kind: local.Factory(store),
		"fake":     func(source.Library, source.Env) (source.Source, error) { return rig.server, nil },
		"radio": func(lib source.Library, _ source.Env) (source.Source, error) {
			return &radioSource{plainSource{lib}}, nil
		},
	}, source.Env{Meter: loudness.Find(false), CacheDir: t.TempDir(), Secrets: &memSecrets{}}, local.Files{})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	pl := player.New(player.Config{Binary: filepath.Join(rig.dir, "no-mpv"), Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), Resolver: libs})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	require.NoError(t, pl.SetRemote(ctx, silent{}, false))
	prefs, err := settings.Open(t.TempDir())
	require.NoError(t, err)
	rig.deps = &Deps{
		Ctx: ctx, Bus: NewBus(), Libraries: libs, Player: pl, Settings: prefs, Window: window.New(window.Config{}),
		Marks: pendingmarks.Open(filepath.Join(t.TempDir(), "marks.json")), Version: "1.2", Commit: "abc",
		KindOptions: map[string][]string{local.Kind: {source.ConfigSubfolders}},
		SetStartAtLogin: func(_ context.Context, on bool) error {
			rig.logins = append(rig.logins, on)
			return rig.loginErr
		},
	}
	rig.r = NewRegistry()
	RegisterCore(rig.r, rig.deps)
	RegisterSettings(rig.r, rig.deps)
	RegisterUI(rig.r, rig.deps)
	RegisterPlayer(rig.r, rig.deps)
	RegisterLibraries(rig.r, rig.deps)
	RegisterMarks(rig.r, rig.deps)
	RegisterCopies(rig.r, rig.deps)
	return rig
}

// row is one request: what its reply holds, or what the error says.
type row struct {
	method string
	p      obj
	// want are parts of the reply, or of the error reply when fails is set.
	want  []string
	fails bool
}

func ok(method string, p map[string]any, want ...string) row {
	return row{method: method, p: p, want: want}
}

func bad(method string, p map[string]any, want ...string) row {
	return row{method: method, p: p, want: want, fails: true}
}

func (rig *apiRig) run(t testing.TB, rows ...row) {
	t.Helper()
	for _, tt := range rows {
		got := call(t, rig.r, tt.method, tt.p)
		if tt.fails {
			assert.NotEmpty(t, got.Error, "%s %v", tt.method, tt.p)
		} else {
			assert.Empty(t, got.Error, "%s %v", tt.method, tt.p)
		}
		for _, want := range tt.want {
			assert.Contains(t, got.raw, want, "%s %v", tt.method, tt.p)
		}
	}
}

func decode[T any](t testing.TB, got reply) T {
	t.Helper()
	var v T
	require.Empty(t, got.Error)
	require.NoError(t, json.Unmarshal(got.Result, &v))
	return v
}

// cast hands playback to the silent receiver, which stopping or clearing the
// queue leaves.
func (rig *apiRig) cast(t testing.TB) {
	t.Helper()
	require.NoError(t, rig.deps.Player.SetRemote(rig.deps.Ctx, silent{}, false))
}

func (rig *apiRig) queue(t testing.TB) player.QueueSnapshot {
	t.Helper()
	q, err := rig.deps.Player.Queue(rig.deps.Ctx)
	require.NoError(t, err)
	return q
}

type obj = map[string]any

func TestPlayerAndQueueRequests(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newAPIRig(t)
	broken := filepath.Join(rig.dir, "broken")
	empty := filepath.Join(rig.dir, "empty")
	require.NoError(s, os.MkdirAll(broken, 0o755))
	require.NoError(s, os.MkdirAll(empty, 0o755))
	require.NoError(s, os.WriteFile(filepath.Join(rig.home, "bad.flac"), []byte("not audio"), 0o644))
	require.NoError(s, os.WriteFile(filepath.Join(broken, "x.flac"), []byte("not audio"), 0o644))
	song := []any{rig.songs[0]}
	origin := func(o obj) obj { return obj{"paths": song, "origin": o} }

	s.Step("a folder plays without its unreadable file, which is counted")
	rig.run(s,
		ok("player.play", obj{"paths": []any{rig.home}}, `"length":3`, `"skipped":1`),
		bad("player.play", obj{"paths": []any{broken}}, "none of these files could be read"),
		bad("player.play", obj{"paths": []any{empty}}, "no audio files in these folders"),
		bad("player.play", obj{"tracks": "nocolon"}),
		bad("player.play", obj{"playlist": "no-colon"}, "is not library:id"),
		bad("player.play", obj{"index": "x"}),
		bad("player.play", obj{"tracks": []any{"p:1", "p:2"}, "origin": obj{"kind": "nonsense"}}),
		ok("player.status", nil, `"state":"playing"`),
	)

	s.Step("the transport")
	rig.run(s,
		ok("player.pause", nil, `"state":"paused"`),
		ok("player.toggle", nil, `"state":"playing"`),
		ok("player.next", nil), ok("player.previous", nil),
		ok("player.seek", obj{"position": 0.5}),
		ok("player.seek", obj{"position": "0.1", "relative": true}),
		bad("player.seek", nil, "position"),
		bad("player.seek", obj{"position": "x"}),
		bad("player.seek", obj{"position": "nan"}, "not a number"),
		bad("player.volume", obj{"level": "NaN"}, "not a number"),
		bad("player.volume", obj{"level": "inf"}, "not a number"),
		ok("player.volume", obj{"level": 40.0}, `"volume":40`),
		ok("player.volume", obj{"level": 10.0, "relative": true}, `"volume":50`),
		bad("player.volume", nil, "level"),
		ok("player.mute", nil, `"muted":true`),
		ok("player.mute", obj{"muted": false}, `"muted":false`),
		ok("player.shuffle", obj{"on": true}, `"shuffle":true`),
		ok("player.shuffle", obj{"on": false}, `"shuffle":false`),
		bad("player.shuffle", nil, "on must be true or false"),
		ok("player.repeat", obj{"mode": "all"}, `"repeat":"all"`),
		bad("player.repeat", obj{"mode": "twice"}),
		ok("player.sleep", obj{"minutes": 10.0}, `"sleep"`),
		ok("player.sleep", obj{"mode": "afterEntry", "index": 0.0}),
		bad("player.sleep", obj{"minutes": 5000.0}),
		bad("player.sleep", nil, "give minutes"),
		ok("player.sleep", obj{"off": true}),
		ok("player.resume", nil, `"state":"playing"`),
		ok("player.play", nil, `"state":"playing"`),
		ok("player.stop", nil, `"state":"stopped"`),
	)
	// Stopping leaves the receiver.
	rig.cast(s)

	s.Step("the queue's entries")
	rig.run(s,
		ok("queue.clear", nil),
	)
	rig.cast(s)
	rig.run(s,
		ok("queue.add", obj{"paths": song}),
		ok("queue.add", origin(obj{"kind": "album", "library": "l", "id": "A", "name": "Alpha", "shelf": "discover"})),
		ok("queue.add", obj{"paths": []any{rig.songs[1]}, "next": true}),
		ok("queue.add", obj{"paths": []any{rig.songs[2]}, "at": 0.0}),
		bad("queue.add", obj{"paths": song, "at": 0.0, "next": true}, "give at or next, not both"),
		bad("queue.add", obj{"paths": song, "at": "x"}),
		bad("queue.add", nil, "nothing to add"),
		bad("queue.add", origin(obj{"kind": "album", "shelf": "no shelf"}), "origin shelf is not a shelf id"),
		bad("queue.add", origin(obj{"kind": "album", "library": strings.Repeat("l", 513)}), "origin library"),
		bad("queue.add", origin(obj{"kind": "album", "id": strings.Repeat("i", 513)}), "origin id"),
		bad("queue.add", origin(obj{"kind": "album", "library": "l\n"}), "origin library"),
		bad("queue.add", origin(obj{"kind": "album", "id": "a\x00"}), "origin id"),
	)
	items := rig.queue(s).Items
	require.Len(s, items, 4)
	assert.Nil(s, items[1].Origin, "added without an origin")
	assert.Contains(s, []*player.Origin{items[2].Origin, items[3].Origin},
		&player.Origin{Kind: "album", Library: "l", ID: "A", Name: "Alpha", Shelf: "discover"})
	rig.run(s,
		ok("queue.move", obj{"from": 0.0, "to": 1.0}),
		ok("queue.jump", obj{"index": 2.0}),
		ok("queue.remove", obj{"index": 3.0}),
		bad("queue.remove", obj{"index": "x"}),
		bad("queue.remove", nil),
		bad("queue.move", nil),
		bad("queue.jump", obj{"index": 99.0}),
		ok("queue.continue", obj{"mode": "off"}),
		bad("queue.continue", nil, "not available"),
		bad("queue.continue", obj{"mode": "sideways"}),
		ok("queue.keepPlaying", obj{"on": false}),
		bad("queue.keepPlaying", obj{"on": "perhaps"}),
		ok("queue.clear", obj{"keepCurrent": true}),
		ok("queue.list", nil, `"items"`),
	)
	assert.Len(s, rig.queue(s).Items, 1)

	s.Step("an origin's shelf is a short id")
	for shelf, refused := range map[string]bool{
		"": false, "new-from-artists": false, strings.Repeat("a", 64): false,
		strings.Repeat("a", 65): true, "Recently added": true, "../x": true, "a\nb": true,
	} {
		p := obj{"origin": obj{"kind": "tracks", "shelf": shelf}}
		o, _, err := originParam(p)
		got, serr := OriginShelf(p)
		if refused {
			assert.Error(s, err, shelf)
			assert.Error(s, serr, shelf)
			continue
		}
		require.NoError(s, errors.Join(err, serr), shelf)
		assert.Equal(s, player.Origin{Kind: "tracks", Shelf: shelf}, o)
		assert.Equal(s, shelf, got)
	}
	o, given, err := originParam(obj{"origin": obj{"kind": "radio", "library": "yt", "id": "seed", "name": "Song"}})
	require.NoError(s, err)
	assert.True(s, given)
	assert.Equal(s, player.Origin{Kind: "radio", Library: "yt", ID: "seed", Name: "Song"}, o)

	s.Step("a playlist and an album play under their own origin")
	rig.run(s, ok("player.play", obj{"playlist": "p:PL1"}, `"length":3`))
	assert.Equal(s, "playlist", rig.queue(s).Origin.Kind)
	rig.run(s,
		ok("queue.add", obj{"playlist": "p:PL1"}),
		bad("player.play", obj{"album": "nope:1"}),
		bad("queue.add", obj{"playlist": "nope:1"}),
		bad("player.play", obj{"library": "nope"}),
		ok("player.play", obj{"favorites": false}),
	)

	s.Step("a shuffle keeps its own origin, takes the shelf and can wait paused")
	sh := library.Shuffle{Tracks: []source.Track{{Library: "p", ID: "a"}, {Library: "p", ID: "b"}}, Origin: player.Origin{Kind: "favorites", Name: "Favorites"}}
	for _, tc := range []struct {
		p    obj
		want player.State
	}{
		{obj{"play": false}, player.StatePaused},
		{obj{"play": "false"}, player.StatePaused},
		{obj{}, player.StatePlaying},
		{obj{"play": true, "origin": obj{"kind": "tracks", "shelf": "speedDial"}}, player.StatePlaying},
	} {
		require.NoError(s, startShuffle(rig.deps.Ctx, rig.deps.Player, sh, tc.p))
		st, err := rig.deps.Player.Status(rig.deps.Ctx)
		require.NoError(s, err)
		assert.Equal(s, tc.want, st.State, "%v", tc.p)
	}
	q := rig.queue(s)
	assert.Len(s, q.Items, 2)
	assert.Equal(s, player.Origin{Kind: "favorites", Name: "Favorites", Shelf: "speedDial"}, q.Origin)
	assert.Error(s, startShuffle(rig.deps.Ctx, rig.deps.Player, sh, obj{"origin": obj{"kind": "tracks", "shelf": "no good"}}))
	rig.run(s,
		bad("player.shuffleFrom", obj{"from": "nowhere"}),
		bad("player.shuffleFrom", obj{"from": "playlist", "name": "nope"}, `no playlist named`),
		bad("player.shuffleFrom", obj{"from": "favorites"}, "nothing to play"),
	)
}

// radioSource plays any track and has a radio for each.
type radioSource struct{ plainSource }

func (s *radioSource) Track(_ context.Context, id string) (source.Track, error) {
	return source.Track{Library: "r", ID: id, Title: "Song " + id}, nil
}

func (s *radioSource) Radio(_ context.Context, id string, n int) ([]source.Track, error) {
	return []source.Track{{Library: "r", ID: id}, {Library: "r", ID: fmt.Sprint("like ", id, " of ", n), Favorite: true}}, nil
}

func TestARadioRequestPlaysTheTrackAndWhatIsLikeIt(t *testing.T) {
	rig := newAPIRig(t)
	rig.run(t,
		bad("player.radio", obj{"library": "r"}, "library and id are required"),
		bad("player.radio", obj{"library": "p", "id": "x"}, "does not support radio"),
		bad("player.radio", obj{"library": "r", "id": "x", "shelf": "no shelf"}, "shelf is not a shelf id"),
		ok("player.radio", obj{"library": "r", "id": "x", "shelf": "quick-picks"}, `"title":"Song x"`, `"state":"playing"`),
	)
	require.Eventually(t, func() bool { return len(rig.queue(t).Items) == 2 }, testenv.Wait, 5*time.Millisecond)
	q := rig.queue(t)
	assert.Equal(t, "x", q.Items[0].Track.ID)
	assert.Equal(t, "like x of 50", q.Items[1].Track.ID, "the seed is in only once")
	assert.False(t, q.Items[1].Track.Favorite, "with Sync favorites off the account's like shows no heart")
	assert.Equal(t, player.Origin{Kind: "radio", Library: "r", ID: "x", Name: "Song x", Shelf: "quick-picks"}, q.Origin)
}

func TestLibraryAndBrowseRequests(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newAPIRig(t)

	s.Step("a folder library is added, listed and browsed")
	added := decode[library.Info](s, call(s, rig.r, "libraries.add", obj{"kind": "local", "name": "Home", "folders": []any{rig.home}, "subfolders": false}))
	id := added.ID
	stored, err := rig.deps.Libraries.Store().Library(rig.deps.Ctx, id)
	require.NoError(s, err)
	assert.Equal(s, false, stored.Config[source.ConfigSubfolders], "the kind's own option reaches its config")
	// Renaming or retrying a library ends the scan it has running.
	require.Eventually(s, func() bool {
		return strings.Contains(call(s, rig.r, "browse.tracks", obj{"library": id}).raw, `"total":3`)
	}, testenv.Wait, 10*time.Millisecond)
	rig.run(s,
		bad("libraries.add", obj{"kind": "nope", "name": "X"}),
		bad("libraries.add", obj{"kind": "fake", "name": "X", "subfolders": false}),
		bad("libraries.add", obj{"kind": "local", "name": "Again", "folders": []any{rig.home}}, `"code":"folderInLibrary"`),
		bad("libraries.add", obj{"kind": "local", "name": "Gone", "folders": []any{filepath.Join(rig.dir, "gone")}}, `"code":"folderNotFound"`),
		ok("libraries.list", nil, `"name":"Home"`),
		ok("libraries.kinds", nil, `"local"`),
		ok("libraries.quickConnectKinds", nil),
		ok("libraries.scan", obj{"library": id}),
		bad("libraries.scan", obj{"library": "nope"}),
		bad("libraries.ping", obj{"library": "p"}, "does not support ping"),
		bad("libraries.ping", obj{"library": "nope"}),
		ok("libraries.update", obj{"library": id, "name": "Attic"}, "Attic"),
		bad("libraries.update", obj{"library": "nope", "name": "x"}),
		ok("libraries.retry", obj{"library": id}),
		bad("libraries.setOptions", obj{"library": id}, "is required"),
		bad("libraries.setOptions", obj{"library": "p", "syncFavorites": "maybe"}, "syncFavorites must be true or false"),
		bad("libraries.quickConnect", obj{"kind": "local"}),
		ok("libraries.quickConnectCancel", obj{"session": "nope"}),
		bad("libraries.probe", obj{"kind": "local", "url": "x"}),
		bad("libraries.test", obj{"kind": "nope"}),
		bad("libraries.setConnection", obj{"library": "nope"}),
		bad("libraries.setEnabled", obj{"library": "nope", "enabled": false}),
	)

	s.Step("its contents")
	tracks := decode[source.TrackPage](s, call(s, rig.r, "browse.tracks", obj{"library": id, "limit": 2.0})).Tracks
	require.Len(s, tracks, 2)
	track := tracks[0]
	rig.run(s,
		ok("browse.artists", obj{"library": id}, `"id"`),
		ok("browse.albums", obj{"library": id}, track.AlbumID),
		ok("browse.album", obj{"library": id, "id": track.AlbumID}, `"tracks"`),
		ok("browse.items", obj{"library": id, "tracks": []any{track.ID, "gone"}, "albums": []any{track.AlbumID}, "artists": []any{track.ArtistID}}, track.ID),
		ok("browse.search", obj{"library": id, "query": "a"}),
		ok("browse.details", obj{"library": id, "kind": "track", "id": track.ID}),
		ok("browse.details", obj{"library": id, "kind": "album", "id": track.AlbumID}),
		bad("browse.details", obj{"library": id, "kind": "artist", "id": "x"}),
		bad("browse.details", obj{"library": id, "kind": "track", "id": "gone"}),
		ok("browse.folders", obj{"library": id}),
		bad("browse.cover", obj{"library": id, "id": track.CoverID}, "not found"),
		ok("browse.albumMoves", obj{"library": id}, `{}`),
		bad("browse.artists", obj{"library": "nope"}),
		bad("browse.album", obj{"library": id, "id": "gone"}),
		bad("browse.tracks", obj{"library": "nope"}),
		ok("tracks.copies", obj{"library": id, "id": track.ID}),
		bad("tracks.copies", obj{"library": "nope", "id": "x"}),
		bad("tracks.pickCopy", obj{"library": id, "id": track.ID, "from": "nope"}),
		ok("player.play", obj{"album": id + ":" + track.AlbumID}, `"state":"playing"`),
		ok("player.play", obj{"tracks": []any{id + ":" + track.ID, id + ":gone", id + ":" + tracks[1].ID}}),
		ok("player.play", obj{"library": id}, `"state":"playing"`),
		ok("player.shuffleFrom", obj{"from": "library", "name": "attic"}),
		ok("player.shuffleFrom", obj{"from": "tracks"}),
	)

	s.Step("hearts and ratings")
	rig.run(s,
		ok("marks.setFavorite", obj{"library": id, "kind": "track", "id": track.ID, "favorite": true}, `"favorite":true`),
		ok("marks.favorites", nil, track.ID),
		ok("marks.setRating", obj{"library": id, "kind": "track", "id": track.ID, "rating": 4.0}, `"rating":4`),
		bad("marks.setRating", obj{"library": id, "kind": "track", "id": track.ID, "rating": 9.0}),
		bad("marks.setRating", obj{"library": id, "kind": "track", "id": track.ID}),
		bad("marks.setFavorite", obj{"library": id, "kind": "genre", "id": "x"}, "kind must be track, album or artist"),
		bad("marks.setFavorite", obj{"library": "nope", "kind": "track", "id": "x"}),
		ok("player.play", obj{"favorites": true}),
	)

	s.Step("a server's playlists")
	rig.server.lists = []source.Playlist{{Library: "p", ID: "PL1", Name: "One"}}
	rig.run(s,
		ok("playlists.list", obj{"library": "p"}, "PL1"),
		ok("playlists.get", obj{"library": "p", "id": "PL1"}, `"tracks"`),
		bad("playlists.list", obj{"library": id}),
		bad("playlists.sharing", obj{"library": "p", "id": "PL1"}),
		ok("player.shuffleFrom", obj{"from": "playlist", "name": "one"}),
		ok("playlists.create", obj{"library": "p", "name": "New", "tracks": []any{"x"}}),
		ok("playlists.update", obj{"library": "p", "id": "PL1", "name": "Two"}),
		ok("playlists.move", obj{"library": "p", "id": "PL1", "from": 0.0, "to": 1.0}),
		bad("playlists.move", obj{"library": "p", "id": "PL1", "from": "x"}),
		bad("playlists.delete", obj{"library": id, "id": "PL1"}),
		// a track the window names is taken as given
		ok("tracks.copies", obj{"library": id, "id": track.ID, "title": track.Title, "artist": "A", "album": "B", "duration": 1.0, "artists": []any{"A"}}),
		bad("tracks.copies", obj{"library": id}, "library and id are required"),
		ok("libraries.scan", obj{"library": id, "confirm": true, "tracks": 1.0, "favorites": 1.0}),
	)

	s.Step("switched off and removed")
	rig.run(s,
		ok("libraries.setEnabled", obj{"library": id, "enabled": false}),
		ok("libraries.list", nil, `"enabled":false`),
		ok("libraries.setEnabled", obj{"library": id, "enabled": true}),
		ok("libraries.remove", obj{"library": id}),
		bad("libraries.remove", obj{"library": id}),
	)
}

func TestSettingsAndWindowRequests(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newAPIRig(t)
	prefs := rig.deps.Settings
	var published []any
	stop := rig.deps.Bus.Keep(func(_ string, data any) { published = append(published, data) }, TopicSettings)

	s.Step("the services notice is confirmed once and told")
	rig.run(s,
		ok("services.seen", nil, `"seen":false`),
		ok("services.confirm", nil, `"seen":true`),
		ok("services.seen", nil, `"seen":true`),
	)
	stop()
	require.Len(s, published, 1, "the window and other listeners hear of it")
	assert.True(s, published[0].(map[string]any)["settings"].(settings.Settings).ServicesSeen)

	s.Step("the login entry is only kept when it took effect")
	rig.run(s,
		ok("settings.get", nil, `"settings"`),
		ok("settings.set", obj{"replayGainMode": "album"}, `"replayGainMode":"album"`),
		bad("settings.set", obj{"replayGainMode": "loud"}),
	)
	assert.Empty(s, rig.logins, "another setting leaves the entry alone")
	rig.run(s, ok("settings.set", obj{"startAtLogin": "true"}, `"startAtLogin":true`))
	rig.loginErr = errors.New("not allowed")
	rig.run(s,
		bad("settings.set", obj{"startAtLogin": false}, "not allowed"),
		bad("settings.set", obj{"startAtLogin": "maybe"}),
	)
	assert.Equal(s, []bool{true, false}, rig.logins)
	assert.True(s, prefs.Get().StartAtLogin)

	s.Step("playback settings reach the player")
	rig.run(s, ok("settings.set", obj{"allowVolumeBoost": true, "gaplessMode": "no", "speed": 1.5, "autoContinue": "off",
		"mpvIdleExit": 5.0, "volumeTarget": "system", "skipSilence": true, "keepPlayingOnClose": false}, `"gaplessMode":"no"`))

	s.Step("a correction is imported for the output in use, or refused whole")
	prefs.SetOutput(func() string { return "speakers" })
	rig.run(s, ok("settings.set", obj{"equalizer": obj{"perOutput": true}}))
	write := func(name, text string) string {
		path := filepath.Join(rig.dir, name)
		require.NoError(s, os.WriteFile(path, []byte(text), 0o600))
		return path
	}
	good := write("Phones ParametricEQ.txt", "Preamp: -3 dB\nFilter 1: ON PK Fc 100 Hz Gain 3 dB Q 1\n")
	rig.run(s,
		// the codes the window words
		bad("equalizer.import", obj{"file": write("graphic.txt", "GraphicEQ: 20 1\n")}, `"code":"eqGraphicEQ"`),
		bad("equalizer.import", obj{"file": write("empty.txt", "Preamp: -3 dB\n")}, `"code":"eqNoFilters"`),
		bad("equalizer.import", obj{"file": "relative.txt"}),
		bad("equalizer.import", obj{"file": filepath.Join(rig.dir, "gone.txt")}),
		bad("equalizer.import", obj{"file": good, "output": `bad"name`}),
	)
	assert.Empty(s, prefs.Get().Equalizer.Outputs, "a refused import changes nothing")
	rig.run(s, ok("equalizer.import", obj{"file": good}))
	got := prefs.Get().Equalizer
	require.NotNil(s, got.For("speakers").Correction)
	assert.Equal(s, "Phones", got.For("speakers").Correction.Name)
	assert.Nil(s, got.For("headset").Correction)

	s.Step("the daemon and its window")
	rig.run(s,
		ok("version", nil, `"1.2"`, `"abc"`),
		ok("ui.status", nil),
		ok("ui.window", obj{"window": "mini"}),
	)
	assert.True(s, rig.deps.Window.Mini())
	rig.run(s,
		ok("ui.window", obj{"window": "main"}),
		bad("ui.window", obj{"window": "settings"}),
		bad("ui.show", obj{"window": "settings"}),
		ok("ui.closing", nil),
	)
	assert.False(s, rig.deps.Window.Mini())
}
