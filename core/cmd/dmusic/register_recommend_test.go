package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"

	"github.com/duxlabs-dev/dux-music/core/internal/artists"
	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/recommend"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/similarartists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// shelfSource is a library whose tracks are in the index; it can shuffle.
type shelfSource struct {
	markedSource
	tracks []source.Track
}

func (s *shelfSource) TrackCount(context.Context) (int, error) { return len(s.tracks), nil }
func (s *shelfSource) Track(_ context.Context, id string) (source.Track, error) {
	for _, t := range s.tracks {
		if t.ID == id {
			return t, nil
		}
	}
	return source.Track{}, source.ErrNotFound
}
func (s *shelfSource) RandomTracks(_ context.Context, n int) ([]source.Track, error) {
	return source.Window(s.tracks, 0, n), nil
}

// recsRig is the feature over a real library index and history, with artists
// of ten tracks each.
type recsRig struct {
	libs   *library.Manager
	store  *history.Store
	svc    *recommend.Service
	tracks []source.Track
}

// newRecsRig serves the library through what wrap makes of its source.
func newRecsRig(t *testing.T, artists int, wrap ...func(*shelfSource) source.Source) *recsRig {
	ctx := t.Context()
	index := openLibrary(t)
	t.Cleanup(func() { index.Close() })
	src := &shelfSource{}
	rig := &recsRig{libs: library.NewManager(index, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		src.lib = l
		for _, w := range wrap {
			return w(src), nil
		}
		return src, nil
	}}, source.Env{})}
	t.Cleanup(rig.libs.Close)
	require.NoError(t, rig.libs.Load(ctx))
	lib, err := rig.libs.Add(ctx, "fake", "Music", map[string]any{}, nil)
	require.NoError(t, err)
	for a := range artists {
		name := fmt.Sprintf("artist %d", a)
		album := source.Album{ID: "al" + name, Name: "of " + name, Artist: name, ArtistID: "ar" + name}
		require.NoError(t, index.AddServerAlbum(ctx, lib.ID, album, true))
		for i := range 10 {
			track := source.Track{Library: lib.ID, ID: fmt.Sprintf("t%d-%d", a, i), Title: fmt.Sprintf("song %d-%d", a, i), Artist: name, ArtistID: album.ArtistID,
				Artists: []source.ArtistRef{{ID: album.ArtistID, Name: name}}, Album: album.Name, AlbumID: album.ID, AlbumArtist: name, Genre: "Rock", Duration: 200}
			require.NoError(t, index.AddServerTrack(ctx, lib.ID, track))
			rig.tracks = append(rig.tracks, track)
		}
	}
	src.tracks = rig.tracks
	rig.store, err = history.Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	require.NoError(t, err)
	t.Cleanup(func() { rig.store.Close() })
	rig.svc = recommend.New(recommend.Config{History: func() *history.Store { return rig.store }, Catalog: suggestible{catalog{rig.libs}}})
	historyStore.Store(rig.store)
	recommender.Store(rig.svc)
	t.Cleanup(func() { historyStore.Store(nil); recommender.Store(nil) })
	return rig
}

func TestAutoplayLeavesOutBlockedArtistsAndWhatWasSkippedLately(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	rig := newRecsRig(t, 4)
	next := continueQueue(rig.libs)
	seeds := rig.tracks[:1]
	count := func(mode string, of func(source.Track) bool) (n, all int) {
		for range 40 {
			ts, why, err := next(ctx, mode, seeds, map[source.Ref]bool{})
			require.NoError(s, err)
			require.Len(s, ts, continueTracks)
			for _, t := range ts {
				all++
				if of(t) {
					n++
				}
				if mode == player.ContinueSimilar {
					assert.Positive(s, why[t.Ref()].Policy)
					assert.NotEmpty(s, why[t.Ref()].Signal)
				}
			}
		}
		return n, all
	}
	blocked := func(t source.Track) bool { return t.Artist == "artist 2" }

	s.Step("without any history every artist comes up")
	n, _ := count(player.ContinueSimilar, blocked)
	assert.Positive(s, n)

	s.Step("skipped lately comes up far less")
	skipped := func(t source.Track) bool { return t.Artist == "artist 1" }
	before, _ := count(player.ContinueSimilar, skipped)
	for i, t := range rig.tracks[10:20] {
		_, err := rig.store.Record(ctx, player.Listen{Seq: uint64(i + 1), Track: t, Start: time.Now().Add(-time.Hour).Unix(), Heard: 4, Duration: 200, Began: player.BeganAuto, End: player.EndNext, Auto: true})
		require.NoError(s, err)
	}
	require.NoError(s, rig.svc.Prepare(ctx))
	after, _ := count(player.ContinueSimilar, skipped)
	assert.Less(s, after, before/2)

	s.Step("blocked never does, also when the queue goes on at random")
	require.NoError(s, rig.svc.BlockArtist(ctx, recommend.Artist{Artist: "Artist 2"}))
	for _, mode := range []string{player.ContinueSimilar, player.ContinueRandom} {
		n, all := count(mode, blocked)
		assert.Zero(s, n, mode)
		assert.Positive(s, all)
	}
}

func TestRecsAnswerOverIPC(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newRecsRig(t, 30)
	told := 0
	handle := recommend.Handler(recommender.Load, func(_ context.Context, h *recommend.Home) {
		finishHome(ipc.Deps{Libraries: rig.libs, Stats: rig.store, Ctx: t.Context()}, h)
	}, func(context.Context) { told++ })
	ask := func(method string, params map[string]any, out any) string {
		server, client := net.Pipe()
		defer server.Close()
		defer client.Close()
		go handle(t.Context(), duxipc.NewConnWriter(server), ipc.Request{ID: 1, Method: method, Params: params})
		require.NoError(s, client.SetReadDeadline(time.Now().Add(testenv.Wait)))
		var resp struct {
			Error  string          `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		require.NoError(s, json.NewDecoder(bufio.NewReader(client)).Decode(&resp))
		if out != nil && resp.Error == "" {
			require.NoError(s, json.Unmarshal(resp.Result, out))
		}
		return resp.Error
	}
	type home struct {
		Day       string
		Preparing bool
		Shelves   []struct {
			ID    string
			Items []map[string]any
		}
	}
	var h home
	require.Empty(s, ask("recs.home", nil, &h))
	assert.True(s, h.Preparing)

	s.Step("shelves of the library's own, with what each item is and why it is there")
	require.NoError(s, rig.svc.Prepare(t.Context()))
	require.Empty(s, ask("recs.home", nil, &h))
	require.NotEmpty(s, h.Shelves)
	first := h.Shelves[0].Items[0]
	assert.Equal(s, "track", first["kind"])
	assert.NotEmpty(s, first["title"])
	assert.Equal(s, map[string]any{"code": "fresh"}, first["reason"])

	s.Step("an undo may lift a block, so playback is told")
	require.NoError(s, rig.svc.BlockArtist(t.Context(), recommend.Artist{Artist: "artist 1"}))
	require.Empty(s, ask("recs.undo", map[string]any{"artist": "artist 1"}, nil))
	assert.Equal(s, 1, told)
}

// likeSource is a server with similar tracks, online one with a catalog as well.
type likeSource struct {
	markedSource
	asked int
}

func (s *likeSource) SimilarTracks(context.Context, source.Track, int) ([]source.Track, error) {
	s.asked++
	return []source.Track{{ID: "x"}}, nil
}

type onlineSource struct {
	likeSource
	source.OnlineCatalog
}

func (s *onlineSource) CatalogSearch(context.Context, string, int) (source.CatalogResult, error) {
	s.asked++
	return source.CatalogResult{Artists: []source.Artist{{ID: "a", Name: "Someone"}}}, nil
}

type countingTransport struct{ requests int }

func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.requests++
	return nil, errors.New("offline")
}

func TestServicesAreAskedOnlyWhenAllowedAndCounted(t *testing.T) {
	all := settings.Settings{ServicesSeen: true, OnlineSearch: true, SimilarArtistsOnline: true}
	but := func(f func(*settings.Settings)) settings.Settings { s := all; f(&s); return s }
	for name, c := range map[string]struct {
		prefs   settings.Settings
		metered bool
		// requests to the user's own server, to online catalogs and to ListenBrainz
		own, catalogs, listens int
		// whether MusicBrainz is asked for the genres of artists, and whether what
		// only the own server holds may be searched in online catalogs
		genres, search bool
	}{
		"everything on":          {all, false, 1, 2, 1, true, false},
		"improved discovery on":  {but(func(s *settings.Settings) { s.DiscoverAllSources = true }), false, 1, 2, 1, true, true},
		"metered":                {all, true, 0, 0, 0, false, false},
		"the notice wasn't seen": {but(func(s *settings.Settings) { s.ServicesSeen = false }), false, 1, 0, 0, false, false},
		"online search off":      {but(func(s *settings.Settings) { s.OnlineSearch = false }), false, 1, 0, 1, true, false},
		"similar artists off":    {but(func(s *settings.Settings) { s.SimilarArtistsOnline = false }), false, 1, 2, 0, false, false},
		"similar artists off, improved discovery on": {but(func(s *settings.Settings) { s.SimilarArtistsOnline, s.DiscoverAllSources = false, true }),
			false, 1, 2, 0, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			store := openLibrary(t)
			t.Cleanup(func() { store.Close() })
			own, online := &likeSource{}, &onlineSource{}
			libs := library.NewManager(store, source.Registry{
				"own":    func(l source.Library, _ source.Env) (source.Source, error) { own.lib = l; return own, nil },
				"online": func(l source.Library, _ source.Env) (source.Source, error) { online.lib = l; return online, nil },
			}, source.Env{})
			t.Cleanup(libs.Close)
			require.NoError(t, libs.Load(ctx))
			ownLib, err := libs.Add(ctx, "own", "Own", map[string]any{}, nil)
			require.NoError(t, err)
			onlineLib, err := libs.Add(ctx, "online", "Online", map[string]any{}, nil)
			require.NoError(t, err)
			may := asking{func() settings.Settings { return c.prefs }, func() bool { return c.metered }}
			wire := &countingTransport{}
			client := similarartists.New(similarartists.Config{Dir: t.TempDir(), Enabled: func() bool { return true }, Transport: wire})
			counted := 0
			spend := func(n int) error { counted += n; return nil }

			similar := servedSimilar(libs, may)
			for _, lib := range []string{ownLib.ID, onlineLib.ID} {
				_, _, err := similar(ctx, source.Track{Library: lib, ID: "t"}, spend)
				require.NoError(t, err)
			}
			_, _, err = findOnline(libs, may)(ctx, "someone", spend)
			require.NoError(t, err)
			_, _, err = listenedWith(may, func() *similarartists.Client { return client })(ctx, "Someone", "0383dadf-2a4e-4d10-a46a-e9e041da8eb3", spend)
			if c.listens > 0 {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "0383dadf", "an error may be logged")
			}

			assert.Equal(t, c.own, own.asked)
			assert.Equal(t, c.catalogs, online.asked)
			assert.Equal(t, c.listens, wire.requests)
			assert.Equal(t, c.own+c.catalogs+c.listens, counted)

			// A spend that refuses shows a question was about to go, without sending it.
			genres := artists.New(artists.Config{CacheDir: t.TempDir()})
			_, _, err = knownGenres(may, func() *artists.Service { return genres })(ctx, []string{"Band"}, func(int) error { return recommend.ErrSpent })
			assert.Equal(t, c.genres, errors.Is(err, recommend.ErrSpent))

			search := maySearch(libs, may)
			assert.Equal(t, c.search, search(ownLib.ID))
			assert.True(t, search(onlineLib.ID))
		})
	}
}

// catalogSource is an online catalog with one song and its radio, and the
// account's playlists.
type catalogSource struct {
	onlineSource
	song  source.Track
	seeds []string
	read  []string
}

func (s *catalogSource) CatalogSearch(context.Context, string, int) (source.CatalogResult, error) {
	s.asked++
	cover := s.song
	cover.ID, cover.Artist, cover.Artists = "cover", "Somebody else", nil
	return source.CatalogResult{Tracks: []source.Track{cover, s.song}}, nil
}
func (s *catalogSource) SimilarTracks(_ context.Context, seed source.Track, _ int) ([]source.Track, error) {
	s.asked++
	s.seeds = append(s.seeds, seed.ID)
	return []source.Track{{ID: "like it"}}, nil
}
func (s *catalogSource) Playlists(context.Context) ([]source.Playlist, error) {
	s.asked++
	return []source.Playlist{{ID: "known", TrackCount: 10}, {ID: "all I like", TrackCount: 900}, {ID: "mine", TrackCount: 150}}, nil
}
func (s *catalogSource) Playlist(_ context.Context, id string) (source.Playlist, error) {
	s.asked++
	s.read = append(s.read, id)
	return source.Playlist{ID: id, Tracks: []source.Track{{ID: "t"}}}, nil
}

func TestASongOfAnotherLibraryIsLookedUpInAnOnlineCatalog(t *testing.T) {
	all := settings.Settings{ServicesSeen: true, OnlineSearch: true, DiscoverAllSources: true}
	but := func(f func(*settings.Settings)) settings.Settings { s := all; f(&s); return s }
	for name, c := range map[string]struct {
		prefs     settings.Settings
		metered   bool
		title     string
		own       int
		seeds     []string
		playlists []string
	}{
		"found":                   {all, false, "The Song", 0, []string{"there"}, []string{"mine"}},
		"another song":            {all, false, "Not It", 1, nil, []string{"mine"}},
		"only the services' own":  {but(func(s *settings.Settings) { s.DiscoverAllSources = false }), false, "The Song", 1, nil, []string{"mine"}},
		"no online search":        {but(func(s *settings.Settings) { s.OnlineSearch = false }), false, "The Song", 1, nil, nil},
		"the notice wasn't seen":  {but(func(s *settings.Settings) { s.ServicesSeen = false }), false, "The Song", 1, nil, nil},
		"on a metered connection": {all, true, "The Song", 0, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			store := openLibrary(t)
			t.Cleanup(func() { store.Close() })
			own, online := &likeSource{}, &catalogSource{song: source.Track{ID: "there", Title: "The Song", Artist: "Someone", Duration: 201}}
			libs := library.NewManager(store, source.Registry{
				"own":    func(l source.Library, _ source.Env) (source.Source, error) { own.lib = l; return own, nil },
				"online": func(l source.Library, _ source.Env) (source.Source, error) { online.lib = l; return online, nil },
			}, source.Env{})
			t.Cleanup(libs.Close)
			require.NoError(t, libs.Load(ctx))
			ownLib, err := libs.Add(ctx, "own", "Own", map[string]any{}, nil)
			require.NoError(t, err)
			onlineLib, err := libs.Add(ctx, "online", "Online", map[string]any{}, nil)
			require.NoError(t, err)
			may := asking{func() settings.Settings { return c.prefs }, func() bool { return c.metered }}
			counted := 0
			spend := func(n int) error { counted += n; return nil }

			ts, _, err := likeOnline(libs, may, servedSimilar(libs, may))(ctx, source.Track{Library: ownLib.ID, ID: "here", Title: c.title, Artist: "Someone", Duration: 200}, spend)
			require.NoError(t, err)
			assert.Equal(t, c.own, own.asked)
			assert.Equal(t, c.seeds, online.seeds)
			if c.seeds != nil {
				require.Len(t, ts, 1)
				assert.Equal(t, onlineLib.ID, ts[0].Library)
			}
			assert.Equal(t, own.asked+online.asked, counted)

			before := counted
			lists, _, err := serverPlaylists(libs, may)(ctx, onlineLib.ID, func(id string) bool { return id == "known" }, spend)
			require.NoError(t, err)
			assert.Equal(t, c.playlists, online.read, "none that is known or holds a bit of everything")
			if c.playlists != nil {
				require.Len(t, lists, 1)
				assert.Equal(t, onlineLib.ID, lists[0].Tracks[0].Library)
				assert.Equal(t, before+3, counted, "the list, and two pages")
			}
		})
	}
}

func TestSpendingStopsARequest(t *testing.T) {
	may := asking{func() settings.Settings { return settings.Settings{ServicesSeen: true, SimilarArtistsOnline: true} }, func() bool { return false }}
	wire := &countingTransport{}
	client := similarartists.New(similarartists.Config{Dir: t.TempDir(), Enabled: func() bool { return true }, Transport: wire})
	_, _, err := listenedWith(may, func() *similarartists.Client { return client })(t.Context(), "Someone", "", func(int) error { return recommend.ErrSpent })
	require.ErrorIs(t, err, recommend.ErrSpent)
	assert.Zero(t, wire.requests)
}

func TestARemovedLibraryLeavesHomeAndAScanInProgressChangesNothing(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	rig := newRecsRig(t, 30)
	_, err := rig.svc.Home(ctx)
	require.NoError(s, err)
	require.NoError(s, rig.svc.Prepare(ctx))
	preparing := func() bool {
		h, err := rig.svc.Home(ctx)
		require.NoError(s, err)
		return h.Preparing
	}
	require.False(s, preparing())

	s.Step("progress and a scan that found nothing are ignored")
	followSuggestions(ctx, rig.svc, library.TopicLibraries, map[string]any{"type": "scanProgress"})
	followSuggestions(ctx, rig.svc, library.TopicLibraries, map[string]any{"type": "scanDone", "changed": false})
	assert.False(s, preparing())

	s.Step("a library that is gone is off Home before anything is made anew")
	require.NoError(s, rig.libs.Store().SetEnabled(ctx, rig.tracks[0].Library, false))
	followSuggestions(ctx, rig.svc, library.TopicLibraries, map[string]any{"type": "removed"})
	h, err := rig.svc.Home(ctx)
	require.NoError(s, err)
	assert.Empty(s, h.Shelves)
}

// A genre question that wasn't sent after all says nothing about the artists.
func TestAGenreQuestionThatWasntSentIsNoAnswer(t *testing.T) {
	var asked int
	may := asking{func() settings.Settings { return settings.Settings{ServicesSeen: true, SimilarArtistsOnline: true} },
		// Metered once the question waits its turn.
		func() bool { asked++; return asked > 1 }}
	c := artists.New(artists.Config{CacheDir: t.TempDir()})
	_, ok, err := knownGenres(may, func() *artists.Service { return c })(t.Context(), []string{"Band"}, func(int) error { return nil })
	require.NoError(t, err)
	assert.False(t, ok)
}
