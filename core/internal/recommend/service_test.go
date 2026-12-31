package recommend

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/similar"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// shop is a library: artists with albums of tracks, each artist of one genre.
type shop struct {
	tracks    map[source.Ref]source.Track
	order     []source.Track
	albums    []source.Album
	favorites source.SearchResult
	lists     []source.Playlist
	// also are libraries that are on besides l.
	also []string
	// off takes l away; reads counts the times someone asked.
	off   atomic.Bool
	reads atomic.Int32
}

const (
	shopAlbums = 2
	shopTracks = 5
	shopGenres = 6
)

func newShop(artists int) *shop {
	c := &shop{tracks: map[source.Ref]source.Track{}}
	for a := range artists {
		name, genre := fmt.Sprintf("artist %d", a), fmt.Sprintf("genre %d", a%shopGenres)
		for n := range shopAlbums {
			al := source.Album{Library: "l", ID: fmt.Sprintf("al%d-%d", a, n), Name: fmt.Sprintf("album %d of %d", n, a), Artist: name, ArtistID: fmt.Sprintf("ar%d", a), Genre: genre, TrackCount: shopTracks}
			c.albums = append(c.albums, al)
			for i := range shopTracks {
				t := source.Track{Library: "l", ID: fmt.Sprintf("t%d-%d-%d", a, n, i), Title: fmt.Sprintf("song %d-%d-%d", a, n, i), Artist: name, ArtistID: al.ArtistID,
					Artists: []source.ArtistRef{{ID: al.ArtistID, Name: name}}, Album: al.Name, AlbumID: al.ID, Genre: genre, Duration: 200}
				c.tracks[t.Ref()] = t
				c.order = append(c.order, t)
			}
		}
	}
	return c
}

func (c *shop) pick(limit int, test func(source.Track) bool) (out []source.Track, err error) {
	for _, i := range rand.New(rand.NewPCG(1, 2)).Perm(len(c.order)) {
		if len(out) < limit && test(c.order[i]) {
			out = append(out, c.order[i])
		}
	}
	return out, nil
}

func (c *shop) TracksByArtists(_ context.Context, _ string, ids []string, limit int) ([]source.Track, error) {
	return c.pick(limit, func(t source.Track) bool { return slices.Contains(ids, t.ArtistID) })
}
func (c *shop) Collaborators(context.Context, string, []string, int) ([]similar.Collaborator, error) {
	return nil, nil
}
func (c *shop) TracksByGenre(_ context.Context, _, genre string, limit int) ([]source.Track, error) {
	return c.pick(limit, func(t source.Track) bool { return t.Genre == genre })
}
func (c *shop) Libraries(context.Context) ([]string, error) {
	c.reads.Add(1)
	if c.off.Load() {
		return c.also, nil
	}
	return append([]string{"l"}, c.also...), nil
}
func (c *shop) Albums(_ context.Context, lib string) ([]source.Album, error) {
	if lib != "l" {
		return nil, nil
	}
	return c.albums, nil
}
func (c *shop) ArtistName(_ context.Context, _, id string) string {
	for _, a := range c.albums {
		if a.ArtistID == id {
			return a.Artist
		}
	}
	return ""
}
func (c *shop) PlaylistGone(context.Context, string, string) bool    { return false }
func (c *shop) Playlists(context.Context) ([]source.Playlist, error) { return c.lists, nil }
func (c *shop) Songs(_ context.Context, lib string) (out []source.Track, err error) {
	for _, t := range c.order {
		if t.Library == lib {
			out = append(out, t)
		}
	}
	return out, nil
}
func (c *shop) Favorites(_ context.Context, lib string) (source.SearchResult, error) {
	if lib != "l" {
		return source.SearchResult{}, nil
	}
	return c.favorites, nil
}
func (c *shop) Present(_ context.Context, tracks []source.Track) (out []source.Track) {
	for _, t := range tracks {
		if t.Library != "l" {
			out = append(out, t)
		} else if now, ok := c.tracks[t.Ref()]; ok {
			out = append(out, now)
		}
	}
	return out
}

// listener is somebody with a library, a history and a clock.
type listener struct {
	t     testing.TB
	shop  *shop
	store *history.Store
	path  string
	svc   *Service
	now   atomic.Int64
	seq   uint64
	told  atomic.Int32
}

func newListener(t testing.TB, artists int, online Online) *listener {
	l := &listener{t: t, shop: newShop(artists)}
	l.now.Store(noon.Unix())
	l.path = filepath.Join(t.TempDir(), "history.db")
	store, err := history.OpenAt(t.Context(), l.path, l.clock)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	l.store = store
	l.restart(online)
	return l
}

// restart is a new daemon over the same history.
func (l *listener) restart(online Online) {
	l.svc = New(Config{History: func() *history.Store { return l.store }, Catalog: l.shop, Online: online,
		Rand: rand.New(rand.NewPCG(7, l.seq)), Publish: func(string, any) { l.told.Add(1) }})
}

func (l *listener) clock() time.Time     { return time.Unix(l.now.Load(), 0).UTC() }
func (l *listener) pass(d time.Duration) { l.now.Add(int64(d / time.Second)) }

// play records a listen that ends now.
func (l *listener) play(t source.Track, seconds float64) {
	l.seq++
	v := player.Listen{Seq: l.seq, Track: t, Start: l.clock().Add(-time.Duration(seconds) * time.Second).Unix(), Heard: seconds, To: seconds, Duration: t.Duration,
		Began: player.BeganPicked, End: player.EndPlayed, Counted: seconds >= t.Duration/2}
	if !v.Counted {
		v.End = player.EndNext
	}
	_, err := l.store.Record(l.t.Context(), v)
	require.NoError(l.t, err)
}

// imports adds n listens of each track, a day apart and ending days ago.
func (l *listener) imports(tracks []source.Track, n, daysAgo int) {
	var in []history.Imported
	for i, t := range tracks {
		for k := range n {
			in = append(in, history.Imported{Track: t, StartedAt: l.clock().AddDate(0, 0, -daysAgo-k).Unix() + int64(i), Heard: 200})
		}
	}
	_, err := l.store.Import(l.t.Context(), in, nil)
	require.NoError(l.t, err)
}

func (l *listener) home() map[string]Shelf {
	_, err := l.svc.Home(l.t.Context())
	require.NoError(l.t, err)
	require.NoError(l.t, l.svc.Prepare(l.t.Context()))
	h, err := l.svc.Home(l.t.Context())
	require.NoError(l.t, err)
	out := map[string]Shelf{}
	for _, s := range h.Shelves {
		out[s.ID] = s
	}
	return out
}

// look counts everything on home as seen, and what take says as played.
func (l *listener) look(home map[string]Shelf, take func(shelf string, it Item) bool) {
	var batch []history.Suggestion
	for id, s := range home {
		taken := slices.ContainsFunc(s.Items, func(it Item) bool { return take(id, it) })
		for i, it := range s.Items {
			k := it.key()
			v := history.Suggestion{Shelf: id, Library: k.library, Kind: k.kind, ID: k.id, Artist: artistOf(it), Shown: true, Position: i, Policy: it.Policy, Reason: it.Reason.Code}
			v.Played = take(id, it)
			v.Passed = taken && !v.Played
			batch = append(batch, v)
		}
	}
	require.NoError(l.t, l.store.Suggested(l.t.Context(), batch))
}

func artistOf(it Item) string {
	switch {
	case it.Track != nil:
		return it.Track.Artist
	case it.Album != nil:
		return it.Album.Artist
	}
	return ""
}

func nothing(string, Item) bool { return false }

func artistsOn(s Shelf) (out []string) {
	for _, it := range s.Items {
		out = append(out, artistOf(it))
	}
	return out
}

// places are how often each artist stands on home, without the songs on the
// shelf that is named after one of theirs.
func places(home map[string]Shelf) map[string]int {
	out := map[string]int{}
	for _, s := range home {
		for _, a := range artistsOn(s) {
			if s.Seed == nil || s.Seed.Artist != a {
				out[a]++
			}
		}
	}
	return out
}

func TestAListenerOverThirtyDaysMeetsManyArtists(t *testing.T) {
	testenv.NotUnderRace(t, "starts no goroutine")
	l := newListener(t, 150, Online{})
	r := rand.New(rand.NewPCG(3, 4))
	// Knows 60 artists, some much better than others, from long ago till now.
	for i, t := range l.shop.order[:60*shopAlbums*shopTracks] {
		if i%3 == 0 {
			l.imports([]source.Track{t}, 1+20/(1+i/(shopAlbums*shopTracks)), 20+i%200)
		}
	}
	shown, recent := map[string]int{}, map[string]bool{}
	stood := map[string]map[string][]int{}
	taken := map[string]int{}
	fresh, total := 0, 0
	const days = 30
	for d := range days {
		home := l.home()
		require.GreaterOrEqual(t, len(home), 3, "shelves on day %d", d)
		for a, n := range places(home) {
			assert.LessOrEqual(t, n, 2, "%s on day %d", a, d)
			shown[a] += n
			total += n
			if d >= days-14 {
				recent[a] = true
			}
		}
		for id, s := range home {
			if stood[id] == nil {
				stood[id] = map[string][]int{}
			}
			for _, a := range artistsOn(s) {
				stood[id][a] = append(stood[id][a], d)
			}
			for _, it := range s.Items {
				if it.Policy == policyTryOut {
					fresh++
				}
			}
		}
		l.look(home, func(_ string, it Item) bool {
			var n int
			_, err := fmt.Sscanf(artistOf(it), "artist %d", &n)
			took := err == nil && n%10 == 0
			if took {
				taken[artistOf(it)] = d
			}
			return took
		})
		for range 15 {
			l.play(l.shop.order[int(float64(len(l.shop.order))*r.Float64()*r.Float64())], 200)
			l.pass(4 * time.Minute)
		}
		l.pass(day - 15*4*time.Minute)
	}

	assert.GreaterOrEqual(t, len(recent), 60, "different artists in the last 14 days")
	counts := slices.Sorted(func(yield func(int) bool) {
		for _, n := range shown {
			if !yield(-n) {
				return
			}
		}
	})
	top := 0
	for _, n := range counts[:10] {
		top -= n
	}
	assert.Less(t, float64(top)/float64(total), 0.30, "share of the 10 most shown artists")
	assert.Positive(t, fresh, "places for artists hardly known")
	for id, artists := range stood {
		if id == ShelfWeekly {
			continue
		}
		for a, on := range artists {
			if _, ok := taken[a]; ok {
				continue
			}
			for i := range on[min(len(on), 3):] {
				assert.Greater(t, on[i+3]-on[i], 3, "%s stood on %s on days %v", a, id, on)
			}
		}
	}
	t.Logf("%d artists in 14 days, %d in all, top ten %.0f %%, %d of %d places tried out", len(recent), len(shown), 100*float64(top)/float64(total), fresh, total)
}

func TestHomeWithLittleToGoBy(t *testing.T) {
	for name, c := range map[string]struct {
		fill func(l *listener)
		want []string
	}{
		"nothing heard, nothing owned": {func(l *listener) { l.shop = newShop(0); l.restart(Online{}) }, nil},
		"nothing heard":                {func(*listener) {}, []string{ShelfDiscover}},
		"only a server's counts": {func(l *listener) {
			for i := range l.shop.order[:200] {
				t := &l.shop.order[i]
				t.PlayCount, t.LastPlayed, t.Added = 9, noon.AddDate(0, 0, -100-i%50).Unix(), noon.AddDate(-2, 0, 0).Unix()
				l.shop.tracks[t.Ref()] = *t
			}
			l.store.Sources = func(context.Context) ([]source.Source, error) {
				return []source.Source{counting{tracks: l.shop.order[:200]}}, nil
			}
			_, err := l.store.Top(l.t.Context(), source.ItemTrack, 1, false)
			require.NoError(l.t, err)
			require.Eventually(l.t, func() bool { return l.store.Counted(l.t.Context(), "l") }, testenv.Wait, time.Millisecond)
		}, []string{ShelfDiscover, ShelfForgotten, ShelfWeekly}},
		"only an account's likes": {func(l *listener) { l.shop.favorites.Tracks = l.shop.order[:40] }, []string{ShelfBecause, ShelfDiscover}},
		"an evening with one album": {func(l *listener) {
			for _, t := range l.shop.order[:3] {
				l.play(t, 200)
				l.pass(4 * time.Minute)
			}
		}, []string{ShelfDiscover, ShelfKeepListening}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newListener(t, 60, Online{})
			c.fill(l)
			var got []string
			for id, s := range l.home() {
				got = append(got, id)
				assert.GreaterOrEqual(t, len(s.Items), planOf(id).least)
			}
			assert.ElementsMatch(t, c.want, got)
		})
	}
}

// counting is a server that lists what it played.
type counting struct {
	source.Source
	tracks []source.Track
}

func (c counting) Library() source.Library                           { return source.Library{ID: "l"} }
func (c counting) PlayStats(context.Context) ([]source.Track, error) { return c.tracks, nil }

func TestHomeStaysForTheDayAndChangesOvernight(t *testing.T) {
	s := testenv.NewSteps(t)
	l := newListener(t, 80, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	l.shop.favorites.Tracks = l.shop.order[:40]
	first := l.home()
	require.Contains(s, first, ShelfBecause)
	for _, it := range first[ShelfDiscover].Items {
		assert.NotNil(s, it.Track, "songs, not albums")
	}

	s.Step("the same later that day, also after a restart and more listening")
	l.look(first, nothing)
	l.play(l.shop.order[400], 200)
	l.pass(time.Hour)
	l.restart(Online{})
	assert.Equal(s, first, l.home())

	s.Step("other things the next day, and the week's list stays")
	l.pass(day)
	next := l.home()
	assert.Equal(s, first[ShelfWeekly], next[ShelfWeekly])
	require.NotEmpty(s, first[ShelfDiscover].Items)
	same := 0
	for _, it := range next[ShelfDiscover].Items {
		if slices.ContainsFunc(first[ShelfDiscover].Items, func(o Item) bool { return o.key() == it.key() }) {
			same++
		}
	}
	assert.LessOrEqual(s, same, len(next[ShelfDiscover].Items)*2/3)
	assert.NotEqual(s, first[ShelfBecause].Seed, next[ShelfBecause].Seed)
}

func TestArtistsTheUserDoesntWant(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	l := newListener(t, 100, Online{})
	l.imports(l.shop.order[:600], 6, 100)
	before := l.home()
	unwanted := Artist{Library: "l", Artist: artistsOn(before[ShelfForgotten])[0]}
	other := Artist{Library: "l", Artist: artistsOn(before[ShelfForgotten])[1]}

	s.Step("hiding takes the artist off Home at once and fills the places")
	require.NoError(s, l.svc.BlockArtist(ctx, unwanted))
	h, err := l.svc.Home(ctx)
	require.NoError(s, err)
	for _, shelf := range h.Shelves {
		assert.NotContains(s, artistsOn(shelf), unwanted.Artist)
	}
	after := l.home()
	assert.Zero(s, places(after)[unwanted.Artist])
	assert.Len(s, after[ShelfForgotten].Items, len(before[ShelfForgotten].Items))

	s.Step("undone, Home is as it was")
	require.NoError(s, l.svc.Undo(ctx, unwanted))
	assert.Equal(s, before, l.home())

	s.Step("a hidden artist stays away for good, in every library and as a guest")
	require.NoError(s, l.svc.BlockArtist(ctx, Artist{Library: "elsewhere", ArtistID: "x", Artist: "  ARTIST   3 "}))
	l.restart(Online{})
	for range 20 {
		l.home()
		for _, shelf := range l.svc.home.Shelves {
			assert.NotContains(s, artistsOn(shelf), "artist 3", "takes no place")
		}
		l.pass(day)
	}
	play := l.svc.Autoplay(ctx)
	guest := source.Track{Library: "l", ID: "g", Artists: []source.ArtistRef{{Name: "artist 4"}, {Name: "Artist 3"}}}
	assert.True(s, play.Hidden(guest))
	assert.False(s, play.Hidden(l.shop.order[0]))
	hidden, err := l.svc.BlockedArtists(ctx)
	require.NoError(s, err)
	require.Len(s, hidden, 1)
	assert.Equal(s, "ARTIST   3", hidden[0].Artist.Artist)

	s.Step("less is less, and undo makes it average again")
	require.NoError(s, l.svc.Less(ctx, other))
	assert.Zero(s, places(l.home())[other.Artist], "gone for today")
	assert.Equal(s, 0.4, l.svc.model.Load().Visibility("l", "", other.Artist))
	require.NoError(s, l.svc.Undo(ctx, other))
	l.home()
	assert.Equal(s, 1.0, l.svc.model.Load().Visibility("l", "", other.Artist))

	s.Step("undo takes back one choice")
	require.NoError(s, l.svc.Less(ctx, other))
	l.pass(40 * day)
	require.NoError(s, l.svc.Less(ctx, other))
	require.NoError(s, l.svc.Undo(ctx, other))
	l.home()
	assert.Equal(s, 0.4, l.svc.model.Load().Visibility("l", "", other.Artist), "the first one holds")
	require.NoError(s, l.svc.BlockArtist(ctx, Artist{Artist: "artist 3"}))
	require.NoError(s, l.svc.Undo(ctx, Artist{Artist: "artist 3"}))
	hidden, err = l.svc.BlockedArtists(ctx)
	require.NoError(s, err)
	assert.Len(s, hidden, 1, "it was hidden before that")

	s.Step("an artist never heard is found by library and id, also before the first build")
	l.restart(Online{})
	require.NoError(s, l.svc.BlockArtist(ctx, Artist{Library: "l", ArtistID: "ar90"}))
	assert.True(s, l.svc.Autoplay(ctx).Hidden(source.Track{Library: "l", ID: "z", Artist: "Artist 90"}))

	s.Step("nobody named, and one nobody knows")
	assert.Error(s, l.svc.BlockArtist(ctx, Artist{}))
	assert.ErrorContains(s, l.svc.BlockArtist(ctx, Artist{Library: "l", ArtistID: "?"}), "doesn't know")
}

func TestAnArtistWhoseEveryCardIsIgnoredGoesDownAndComesBack(t *testing.T) {
	s := testenv.NewSteps(t)
	l := newListener(t, 60, Online{})
	const ignored = "artist 5"
	for range 10 {
		var batch []history.Suggestion
		for n := range shopAlbums {
			batch = append(batch, history.Suggestion{Shelf: ShelfDiscover, Library: "l", Kind: source.ItemAlbum, ID: fmt.Sprintf("al5-%d", n), Artist: ignored, Shown: true, Passed: true, Position: n})
		}
		require.NoError(s, l.store.Suggested(t.Context(), batch))
		l.pass(day)
	}
	visible := func() float64 {
		require.NoError(s, l.svc.Prepare(t.Context()))
		return l.svc.model.Load().Visibility("l", "ar5", ignored)
	}
	s.Step("down, but not out")
	down := visible()
	assert.InDelta(s, 0.89, down, 0.02)
	s.Step("back near average after three months without being shown")
	l.pass(90 * day)
	assert.Greater(s, visible(), 0.97)
}

// services answer about everything and count what they are asked.
type services struct {
	asked  atomic.Int32
	failed error
	before func()
}

func (v *services) online() Online {
	request := func(spend Spend, n int) error {
		if err := spend(n); err != nil {
			return err
		}
		v.asked.Add(int32(n))
		if v.before != nil {
			v.before()
		}
		return v.failed
	}
	return Online{
		Similar: func(_ context.Context, seed source.Track, spend Spend) ([]source.Track, bool, error) {
			var out []source.Track
			for i := range 12 {
				out = append(out, source.Track{Library: "l2", ID: fmt.Sprintf("%s-like-%d", seed.ID, i), Title: "like it", Artist: fmt.Sprintf("stranger %d", i), Duration: 100})
			}
			return out, true, request(spend, 1)
		},
		Artists: func(_ context.Context, name, _ string, spend Spend) ([]Similar, bool, error) {
			return []Similar{{Name: "far from " + name, Score: 1}, {Name: "nowhere", Score: 0.5}}, true, request(spend, 2)
		},
		Find: func(_ context.Context, name string, spend Spend) (*Found, bool, error) {
			if name == "nowhere" {
				return nil, true, request(spend, 1)
			}
			f := &Found{Artist: source.Artist{Library: "l2", ID: "id " + name, Name: name}}
			for i := range 3 {
				f.Songs = append(f.Songs, source.Track{Library: "l2", ID: fmt.Sprintf("%s-top-%d", name, i), Title: fmt.Sprintf("hit %d", i), Artist: name, Duration: 100})
			}
			return f, true, request(spend, 1)
		},
	}
}

func TestServicesFillWhatTheLibraryLacks(t *testing.T) {
	s := testenv.NewSteps(t)
	v := &services{}
	l := newListener(t, 4, v.online())
	l.imports(l.shop.order, 6, 3)
	l.shop.also = []string{"l2"}

	s.Step("nothing is asked before anyone looked at Home")
	require.NoError(s, l.svc.Prepare(t.Context()))
	l.svc.fetch(t.Context())
	assert.Zero(s, v.asked.Load())
	assert.NotContains(s, l.home(), ShelfDiscover)

	s.Step("the answers fill Home the same day")
	l.svc.fetch(t.Context())
	assert.Positive(s, v.asked.Load())
	home := l.home()
	assert.Contains(s, fmt.Sprint(artistsOn(home[ShelfDiscover])), "far from artist")
	require.Contains(s, home, ShelfBecause)
	assert.Equal(s, ReasonBecause, home[ShelfBecause].Items[0].Reason.Code)
	assert.Equal(s, home[ShelfBecause].Seed.ID, home[ShelfBecause].Items[0].Reason.SeedID)

	s.Step("what was liked by a hidden artist brings nothing any more")
	seed := home[ShelfBecause].Seed.Artist
	require.NoError(s, l.svc.BlockArtist(t.Context(), Artist{Artist: seed}))
	names := func(h Home) {
		for _, shelf := range h.Shelves {
			if shelf.Seed != nil {
				assert.NotEqual(s, seed, shelf.Seed.Artist)
			}
			for _, it := range shelf.Items {
				assert.NotContains(s, it.SeedArtists, ArtistKey("", "", seed), "%s", shelf.ID)
			}
		}
	}
	at, err := l.svc.Home(t.Context())
	require.NoError(s, err)
	names(at)
	for range 5 {
		l.home()
		names(*l.svc.home)
		l.pass(day)
	}
}

// Right after an account was connected there are only its likes and the
// artists it follows, and what they lead to shows without waiting a day.
func TestANewAccountIsStartedFromItsLikesAndFollows(t *testing.T) {
	s := testenv.NewSteps(t)
	v := &services{}
	online := v.online()
	var looked []string
	find := online.Find
	online.Find = func(ctx context.Context, name string, spend Spend) (*Found, bool, error) {
		looked = append(looked, name)
		return find(ctx, name, spend)
	}
	l := newListener(t, 0, online)
	l.shop.also = []string{"l2"}
	assert.Empty(s, l.home())
	l.svc.fetch(t.Context())
	assert.Zero(s, v.asked.Load(), "nothing to start from")

	s.Step("the first sync is done, on a day something else was asked about")
	l.svc.fetchedOn = today(l.clock())
	l.shop.favorites = source.SearchResult{
		Tracks:  []source.Track{{Library: "l", ID: "liked", Title: "A liked song", Artist: "liked artist", ArtistID: "la", Duration: 200}},
		Artists: []source.Artist{{Library: "l", ID: "fa", Name: "followed artist"}},
	}
	liked := l.shop.favorites.Tracks[0]
	l.shop.tracks[liked.Ref()] = liked
	l.svc.LibrariesChanged(t.Context(), true)
	assert.True(s, l.svc.urgent, "an open window follows at once")
	l.home()
	l.svc.fetch(t.Context())
	home := l.home()
	assert.Contains(s, looked, "followed artist")
	require.Contains(s, home, ShelfDiscover)
	require.Contains(s, home, ShelfBecause)
	assert.Equal(s, "A liked song", home[ShelfBecause].Seed.Name)
	reasons := map[string]bool{}
	for _, it := range home[ShelfDiscover].Items {
		reasons[it.Reason.SeedKind+" "+it.Reason.SeedName] = true
	}
	assert.Contains(s, reasons, "track A liked song")
}

// Improved discovery, which MaySearch stands for, only decides about searching an
// online catalog. Whether artists are asked about is each service's own switch.
func TestOnlyWhatMayBeLookedUpIs(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		v := &services{}
		online := v.online()
		online.MaySearch = func(library string) bool { return allowed || library != "l" }
		var artists, genres, searched []string
		find := online.Find
		online.Find = func(ctx context.Context, name string, spend Spend) (*Found, bool, error) {
			searched = append(searched, name)
			return find(ctx, name, spend)
		}
		online.Artists = func(_ context.Context, name, _ string, _ Spend) ([]Similar, bool, error) {
			artists = append(artists, name)
			return nil, true, nil
		}
		online.Genres = func(_ context.Context, names []string, _ Spend) (map[string][]string, bool, error) {
			genres = append(genres, names...)
			return map[string][]string{"stranger 1": {"Gabber"}}, true, nil
		}
		l := newListener(t, 30, online)
		for i := range l.shop.order {
			l.shop.order[i].Genre = ""
			l.shop.tracks[l.shop.order[i].Ref()] = l.shop.order[i]
		}
		for i := range l.shop.albums {
			l.shop.albums[i].Genre = ""
		}
		l.shop.also = []string{"l2"}
		l.shop.favorites.Artists = []source.Artist{{Library: "l", ID: "fa", Name: "followed artist"}}
		l.imports(l.shop.order[:20], 6, 3)
		l.home()
		l.svc.fetch(t.Context())
		own := func(name string) bool { return strings.HasPrefix(name, "artist ") }
		assert.True(t, slices.ContainsFunc(artists, own))
		assert.True(t, slices.ContainsFunc(genres, own))
		assert.Contains(t, artists, "followed artist")
		assert.Equal(t, allowed, slices.Contains(searched, "followed artist"))
		assert.Contains(t, genres, "stranger 1", "what came from a service isn't the listener's")
		asked := len(genres)
		l.pass(day)
		l.home()
		l.svc.fetch(t.Context())
		assert.NotContains(t, genres[asked:], "stranger 1", "told once")
		assert.NotContains(t, genres[asked:], "stranger 2", "nobody knows them")
	}
}

func TestServerPlaylistsAreReadOnceAWeek(t *testing.T) {
	var asked []string
	online := Online{Playlists: func(_ context.Context, lib string, known func(string) bool, spend Spend) ([]source.Playlist, bool, error) {
		if lib != "l" {
			return nil, false, nil
		}
		if known("p") {
			return nil, true, nil
		}
		asked = append(asked, lib)
		long := make([]source.Track, 250)
		for i := range long {
			long[i] = source.Track{Library: lib, ID: fmt.Sprint("p", i), Title: fmt.Sprint("p", i), Artist: "someone"}
		}
		return []source.Playlist{{Library: lib, ID: "p", Name: "P", Tracks: long}}, true, spend(1)
	}}
	l := newListener(t, 5, online)
	l.shop.also = []string{"l2"}
	for range 9 {
		l.home()
		l.svc.fetch(t.Context())
		l.pass(day)
	}
	assert.Len(t, asked, 2)
	rows, err := l.store.SimilarLists(t.Context(), time.Unix(0, 0))
	require.NoError(t, err)
	lists := readLists(rows).playlists
	require.Len(t, lists, 1)
	assert.Len(t, lists[0].Tracks, 200)
	assert.Equal(t, 250, lists[0].TrackCount)
}

func TestAtMostFortyRequestsLeaveOnADay(t *testing.T) {
	testenv.NotUnderRace(t, "counts requests, one refresh after another; TestDeletingTheHistoryWhileServicesAreAskedStopsThem runs the same goroutines")
	for name, c := range map[string]struct {
		failed error
		record bool
		most   int32
	}{
		"however often the app starts": {nil, true, maxRequests},
		"with recording off":           {nil, false, maxRequests},
		"failed services once each":    {errors.New("down, asked about artist 7"), true, 4},
	} {
		t.Run(name, func(t *testing.T) {
			v := &services{failed: c.failed}
			l := newListener(t, 200, v.online())
			l.imports(l.shop.order[:1500], 6, 3)
			l.store.Recording = func() (bool, bool) { return c.record, c.record }
			for range 5 {
				l.restart(v.online())
				l.home()
				l.svc.fetch(t.Context())
			}
			assert.LessOrEqual(t, v.asked.Load(), c.most)
			assert.Greater(t, v.asked.Load(), c.most-3)
			before := v.asked.Load()
			l.pass(day)
			l.home()
			l.svc.fetch(t.Context())
			assert.Greater(t, v.asked.Load(), before, "the next day is a new one")
		})
	}
}

func TestDeletingTheHistoryWhileServicesAreAskedStopsThem(t *testing.T) {
	s := testenv.NewSteps(t)
	v := &services{}
	l := newListener(t, 60, v.online())
	l.imports(l.shop.order[:300], 6, 3)
	l.home()

	s.Step("between the build and the first question")
	require.NoError(s, l.store.Clear(t.Context()))
	l.svc.fetch(t.Context())
	assert.Zero(s, v.asked.Load(), "the service isn't told yet")
	l.svc.Cleared()
	l.svc.fetch(t.Context())
	assert.Zero(s, v.asked.Load())

	s.Step("after the first question the others aren't asked")
	l.imports(l.shop.order[:300], 6, 3)
	l.home()
	v.before = func() { require.NoError(s, l.store.Clear(t.Context())) }
	l.svc.fetch(t.Context())
	assert.Equal(s, int32(1), v.asked.Load())
}

func TestNewReleasesComeByWeekAndTaste(t *testing.T) {
	l := newListener(t, 40, Online{})
	l.imports(l.shop.order[20*shopAlbums*shopTracks:21*shopAlbums*shopTracks], 3, 5)
	ctx := t.Context()
	see := func(artist int, albums ...string) {
		list := []source.Album{{ID: "old", Name: "old", Artist: fmt.Sprintf("artist %d", artist)}}
		for _, id := range albums {
			list = append(list, source.Album{ID: id, Name: id, Artist: list[0].Artist, Year: 2026})
		}
		require.NoError(t, l.store.SeenReleases(ctx, "l", fmt.Sprintf("ar%d", artist), list))
	}
	for _, a := range []int{1, 2, 3, 4, 30} {
		see(a)
	}
	see(1, "al1-0")
	l.pass(20 * day)
	see(2, "not saved anywhere")
	see(30, "al30-0", "al30-1")
	see(3, "al3-1")
	see(4, "al4-0")
	unfollowed := false
	require.NoError(t, l.store.React(ctx, ipc.Reaction{Library: "l", Kind: source.ItemArtist, ID: "ar4", Favorite: &unfollowed}))
	l.shop.favorites.Artists = []source.Artist{{Library: "l", ID: "ar3", Name: "artist 3"}}

	shelf := l.home()[ShelfNewReleases]
	got := artistsOn(shelf)
	require.Len(t, got, 4, "one release each, none of the artist no longer followed")
	assert.Equal(t, "artist 3", got[0], "the one liked most first")
	assert.ElementsMatch(t, []string{"artist 2", "artist 30"}, got[1:3])
	assert.Equal(t, "artist 1", got[3], "older ones last")
	assert.Equal(t, "ar3", shelf.Items[0].Reason.SeedID)
}

func TestKeepListeningHoldsWhatWasBegun(t *testing.T) {
	l := newListener(t, 40, Online{})
	album := func(a, n int) []source.Track { return l.shop.order[(a*shopAlbums+n)*shopTracks:][:shopTracks] }
	for a := range 5 {
		tracks := album(a, 0)
		if a != 2 {
			tracks = tracks[:2]
		}
		for _, t := range tracks {
			l.play(t, 200)
			l.pass(4 * time.Minute)
		}
	}
	assert.Equal(t, []string{"artist 4", "artist 3", "artist 1", "artist 0"}, artistsOn(l.home()[ShelfKeepListening]), "newest first, without the one heard to the end")
}

func TestNothingSuggestedIsStoredWhileThatIsOffOrDeleted(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	online := (&services{}).online()
	l := newListener(t, 80, online)
	l.imports(l.shop.order[:150], 6, 100)
	stored := func() int {
		shelves, err := l.store.Recommended(ctx, 0)
		require.NoError(s, err)
		lists, err := l.store.SimilarLists(ctx, time.Unix(0, 0))
		require.NoError(s, err)
		return len(shelves) + len(lists)
	}

	for name, on := range map[string][2]bool{"suggestions": {true, false}, "the history": {false, false}} {
		s.Step("with " + name + " off nothing is stored, and Home still stays for the day")
		l.store.Recording = func() (bool, bool) { return on[0], on[1] }
		l.restart(online)
		first := l.home()
		require.NotEmpty(s, first)
		l.svc.fetch(ctx)
		assert.Zero(s, stored())
		assert.Equal(s, first[ShelfForgotten], l.home()[ShelfForgotten])
	}

	s.Step("hiding an artist is a setting, so it is kept even then")
	require.NoError(s, l.svc.BlockArtist(ctx, Artist{Artist: "artist 7"}))
	assert.Zero(s, stored())

	s.Step("back on it is stored, and deleting the history deletes it and what is remembered of it")
	l.store.Recording = nil
	require.Contains(s, l.home(), ShelfForgotten)
	assert.Positive(s, stored())
	require.NoError(s, l.store.Clear(ctx))
	l.svc.Cleared()
	assert.Zero(s, stored())
	h, err := l.svc.Home(ctx)
	require.NoError(s, err)
	assert.Empty(s, h.Shelves)
	assert.NotContains(s, l.home(), ShelfForgotten)
	hidden, err := l.svc.BlockedArtists(ctx)
	require.NoError(s, err)
	assert.Len(s, hidden, 1)
}

func TestThisTimeOfDayHasWhatIsHeardThen(t *testing.T) {
	l := newListener(t, 100, Online{})
	song := func(a int) source.Track { return l.shop.order[a*shopAlbums*shopTracks] }
	hour := func(h int) { l.now.Store(noon.Truncate(day).Add(time.Duration(h) * time.Hour).Unix()) }
	// Forty workdays, the first artists each morning and the others each night.
	for back := range 40 {
		var in []history.Imported
		for a := range 60 {
			at := noon.Truncate(day).AddDate(0, 0, -1-back).Add(7 * time.Hour)
			if a >= 30 {
				at = at.Add(12 * time.Hour)
			}
			in = append(in, history.Imported{Track: song(a), StartedAt: at.Unix() + int64(a), Heard: 200})
		}
		_, err := l.store.Import(t.Context(), in, nil)
		require.NoError(t, err)
	}
	early := func(s Shelf) (n int) {
		for _, a := range artistsOn(s) {
			var i int
			_, err := fmt.Sscanf(a, "artist %d", &i)
			require.NoError(t, err)
			if i < 30 {
				n++
			}
		}
		return n
	}
	hour(8)
	morning := l.home()[ShelfTimeOfDay]
	require.GreaterOrEqual(t, len(morning.Items), 6)
	assert.Equal(t, len(morning.Items), early(morning))
	assert.Equal(t, ReasonTime, morning.Items[0].Reason.Code)
	hour(20)
	evening := l.home()[ShelfTimeOfDay]
	require.GreaterOrEqual(t, len(evening.Items), 6)
	assert.Zero(t, early(evening))
	hour(3)
	assert.NotContains(t, l.home(), ShelfTimeOfDay, "never heard at night")
}

// Every artist is as good as the next. A third is taken up, a third ignored,
// and of a third nothing is known.
func TestTakenArtistsComeUpALittleMoreAndIgnoredOnesLess(t *testing.T) {
	testenv.NotUnderRace(t, "starts no goroutine")
	l := newListener(t, 120, Online{})
	l.imports(l.shop.order, 6, 100)
	for i := 0; i < len(l.shop.order); i += shopAlbums * shopTracks {
		l.shop.favorites.Tracks = append(l.shop.favorites.Tracks, l.shop.order[i])
	}
	const groups = 3
	kind := func(a string) int {
		var n int
		_, err := fmt.Sscanf(a, "artist %d", &n)
		require.NoError(t, err)
		return n % groups
	}
	const taken, ignored, untouched = 0, 1, 2
	shown := [3]float64{}
	met := map[string]bool{}
	for d := range 60 {
		home := l.home()
		if d >= 30 {
			for a, n := range places(home) {
				shown[kind(a)] += float64(n)
				met[a] = true
			}
		}
		for id, s := range home {
			s.Items = slices.DeleteFunc(slices.Clone(s.Items), func(it Item) bool { return kind(artistOf(it)) == untouched })
			home[id] = s
		}
		l.look(home, func(_ string, it Item) bool { return kind(artistOf(it)) == taken })
		l.pass(day)
	}
	overIgnored, overUnknown := shown[taken]/shown[ignored], shown[taken]/shown[untouched]
	t.Logf("taken %.2f times as often as ignored, %.2f as unknown, %d artists met", overIgnored, overUnknown, len(met))
	assert.InDelta(t, 1.4, overIgnored, 0.15)
	assert.Greater(t, overUnknown, 1.05)
	assert.Less(t, overUnknown, overIgnored-0.1, "what nothing is known of stands between")
	assert.Greater(t, len(met), 115, "nobody is gone for good")
}

func TestASeedRestsForTwoWeeks(t *testing.T) {
	l := newListener(t, 80, Online{})
	l.imports(l.shop.order[:200], 4, 10)
	liked := map[string]bool{}
	for i := 0; i < 200; i += 5 {
		l.shop.favorites.Tracks = append(l.shop.favorites.Tracks, l.shop.order[i])
		liked[l.shop.order[i].ID] = true
	}
	last := map[string]int{}
	for d := range 30 {
		shelf, ok := l.home()[ShelfBecause]
		require.True(t, ok, "day %d", d)
		if before, again := last[shelf.Seed.ID]; again {
			assert.GreaterOrEqual(t, d-before, 14)
		}
		last[shelf.Seed.ID] = d
		// Nothing is heard any more, so later only the favorites are left.
		if d > 25 {
			assert.True(t, liked[shelf.Seed.ID])
		}
		own := 0
		for _, it := range shelf.Items {
			if artistOf(it) == shelf.Seed.Artist {
				own++
			}
			if d < 4 {
				assert.NotContains(t, l.shop.order[:200], *it.Track, "heard lately")
			}
		}
		assert.LessOrEqual(t, own, 2)
		l.pass(day)
	}
}

func TestMoreLikeFollowsTheWindow(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	l := newListener(t, 80, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	l.shop.favorites.Tracks = l.shop.order[:30]
	home := l.home()
	model := l.svc.model.Load()
	open := func() map[string]Shelf {
		l.svc.WindowOpened()
		h, err := l.svc.Home(ctx)
		require.NoError(s, err)
		require.True(s, h.Preparing)
		require.NotEmpty(s, h.Shelves)
		for _, shelf := range h.Shelves {
			assert.NotEqual(s, ShelfBecause, shelf.ID, "the song of last time doesn't show first")
		}
		require.NoError(s, l.svc.remake(ctx))
		h, err = l.svc.Home(ctx)
		require.NoError(s, err)
		assert.False(s, h.Preparing)
		out := map[string]Shelf{}
		for _, shelf := range h.Shelves {
			out[shelf.ID] = shelf
		}
		return out
	}

	s.Step("each window has another song, and the rest of Home stays")
	seen := map[string]bool{home[ShelfBecause].Seed.ID: true}
	for range 12 {
		next := open()
		require.Contains(s, next, ShelfBecause)
		seed := next[ShelfBecause].Seed.ID
		assert.False(s, seen[seed], "one not used yet")
		seen[seed] = true
		delete(next, ShelfBecause)
		for id, shelf := range next {
			assert.Equal(s, home[id], shelf)
		}
		assert.Len(s, next, len(home)-1)
	}
	assert.Same(s, model, l.svc.model.Load(), "the history isn't read again")

	s.Step("it stays while the window is open and after a restart")
	at := open()[ShelfBecause]
	l.svc.Changed(false)
	assert.Equal(s, at, l.home()[ShelfBecause])
	l.restart(Online{})
	assert.Equal(s, at, l.home()[ShelfBecause])

	s.Step("with few songs to choose from it is never the one of last time")
	l.shop.favorites.Tracks = l.shop.order[:2]
	l.svc.Changed(true)
	last := l.home()[ShelfBecause].Seed.ID
	for range 6 {
		now := open()[ShelfBecause].Seed.ID
		assert.NotEqual(s, last, now)
		last = now
	}
}

func TestAReleaseThatWasFoundShowsWithoutTheOtherShelves(t *testing.T) {
	l := newListener(t, 60, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	before := l.home()
	require.NotContains(t, before, ShelfNewReleases)
	ctx := t.Context()
	year := noon.Year()
	require.NoError(t, l.store.SeenReleases(ctx, "l", "ar1", []source.Album{
		{ID: "now", Name: "now", Artist: "artist 1", Year: year}, {ID: "old", Name: "old", Artist: "artist 1", Year: year - 2}}))
	require.NoError(t, l.store.SeenReleases(ctx, "l", "ar2", []source.Album{{ID: "last", Name: "last", Artist: "artist 2", Year: year - 1}}))
	l.svc.ReleasesChanged()
	require.NoError(t, l.svc.remake(ctx))
	h, err := l.svc.Home(ctx)
	require.NoError(t, err)
	require.Len(t, h.Shelves, len(before)+1)
	for _, shelf := range h.Shelves {
		if shelf.ID == ShelfNewReleases {
			assert.Equal(t, []string{"artist 1", "artist 2"}, artistsOn(shelf), "this year's, then last year's until April")
			assert.Equal(t, "now", shelf.Items[0].Album.Name)
			continue
		}
		assert.Equal(t, before[shelf.ID], shelf)
	}
}

func TestTheDaemonPreparesInTheBackgroundAndSaysSo(t *testing.T) {
	s := testenv.NewSteps(t)
	l := newListener(t, 60, Online{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); l.svc.Run(ctx) }()
	defer func() { cancel(); <-done }()

	s.Step("the first answer comes at once and says that more follows")
	h, err := l.svc.Home(ctx)
	require.NoError(s, err)
	assert.True(s, h.Preparing)
	assert.Empty(s, h.Shelves)
	require.Eventually(s, func() bool { return l.told.Load() > 0 }, testenv.Wait, time.Millisecond)
	h, err = l.svc.Home(ctx)
	require.NoError(s, err)
	assert.False(s, h.Preparing)
	require.NotEmpty(s, h.Shelves)

	s.Step("a new day is made on being asked for")
	l.pass(day)
	h, err = l.svc.Home(ctx)
	require.NoError(s, err)
	assert.True(s, h.Preparing)
	require.Eventually(s, func() bool {
		h, err := l.svc.Home(ctx)
		return err == nil && !h.Preparing && h.Day == "2026-03-13"
	}, testenv.Wait, time.Millisecond)

	s.Step("a choice shows in the next answer")
	gone := artistsOn(h.Shelves[0])[0]
	require.NoError(s, l.svc.BlockArtist(ctx, Artist{Artist: gone}))
	h, err = l.svc.Home(ctx)
	require.NoError(s, err)
	for _, shelf := range h.Shelves {
		assert.NotContains(s, artistsOn(shelf), gone)
	}
}

// What happens to a Home that is built: a window told to wait hears of the
// next build, a choice and a lost library show at once, a failed build and a
// deleted history are made up for.
func TestAWindowToldToWaitHearsOfABuildThatChangesNothing(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	l := newListener(s.T, 80, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	require.Contains(s, l.home(), ShelfForgotten)
	shelves := func() []Shelf {
		h, err := l.svc.Home(ctx)
		require.NoError(s, err)
		return h.Shelves
	}

	s.Step("told to wait, it hears of a build that changes nothing, once")
	l.svc.Changed(false)
	h, err := l.svc.Home(ctx)
	require.NoError(s, err)
	require.True(s, h.Preparing)
	told := l.told.Load()
	require.NoError(s, l.svc.Prepare(ctx))
	assert.Equal(s, told+1, l.told.Load())
	require.NoError(s, l.svc.Prepare(ctx))
	assert.Equal(s, told+1, l.told.Load(), "nobody waits any more")

	s.Step("a failed build stays owed")
	l.svc.Changed(true)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(s, l.svc.Prepare(cancelled))
	assert.True(s, l.svc.dirty)
	assert.True(s, l.svc.urgent)
	h, err = l.svc.Home(ctx)
	require.NoError(s, err)
	assert.True(s, h.Preparing)
	require.NoError(s, l.svc.Prepare(ctx))

	s.Step("a choice doesn't wait for a build")
	gone := artistsOn(l.home()[ShelfForgotten])[0]
	l.svc.building.Lock()
	done := make(chan error, 1)
	go func() { done <- l.svc.BlockArtist(ctx, Artist{Artist: gone}) }()
	select {
	case err := <-done:
		require.NoError(s, err)
	case <-time.After(testenv.Wait):
		s.Fatal("hiding waits for the build")
	}
	for _, shelf := range shelves() {
		assert.NotContains(s, artistsOn(shelf), gone)
	}
	l.svc.building.Unlock()

	s.Step("a build before the deletion is reported keeps no old shelves")
	require.NoError(s, l.store.Clear(ctx))
	require.NoError(s, l.svc.Prepare(ctx))
	rows, err := l.store.Recommended(ctx, 0)
	require.NoError(s, err)
	assert.NotContains(s, readKept(rows), ShelfForgotten)

	s.Step("a library that is gone leaves Home at once")
	require.NotEmpty(s, l.home())
	told = l.told.Load()
	l.shop.off.Store(true)
	l.svc.LibrariesChanged(ctx, false)
	assert.Greater(s, l.told.Load(), told)
	assert.Empty(s, shelves())
}

func TestNothingIsWorkedOutWhileNobodyLooks(t *testing.T) {
	s := testenv.NewSteps(t)
	l := newListener(t, 60, Online{})
	l.svc.cfg.Watched = func() bool { return false }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); l.svc.Run(ctx) }()
	defer func() { cancel(); <-done }()
	ready := func() bool {
		h, err := l.svc.Home(ctx)
		return err == nil && !h.Preparing
	}
	require.Eventually(s, ready, testenv.Wait, time.Millisecond)

	s.Step("plays and even choices only wait")
	model := l.svc.model.Load()
	for range 5 {
		l.play(l.shop.order[0], 200)
		l.svc.Changed(false)
		l.svc.Changed(true)
	}
	assert.Never(s, func() bool { return l.svc.model.Load() != model }, 100*time.Millisecond, 5*time.Millisecond)

	s.Step("until Home is asked for")
	require.Eventually(s, ready, testenv.Wait, time.Millisecond)
	assert.NotSame(s, model, l.svc.model.Load())
}

func TestAShelfThatCantBeFilledIsTriedOnceADay(t *testing.T) {
	l := newListener(t, 8, Online{})
	l.home()
	plan := planOf(ShelfDiscover)
	items := l.home()[ShelfDiscover].Items
	require.Len(t, items, 16, "two songs of each artist, still short of discoverSize")
	assert.False(t, l.svc.fillable(plan, items, l.svc.now()))
	assert.True(t, l.svc.fillable(plan, items[:15], l.svc.now()), "one was taken away")
	l.pass(day)
	assert.True(t, l.svc.fillable(plan, items, l.svc.now()))
}

func TestAnItemReadsLikeAServicesOwn(t *testing.T) {
	it := albumItem(source.Album{Library: "l", ID: "a", Name: "The album", Artist: "Someone", ArtistID: "s", CoverID: "c"})
	it.Reason, it.Policy = Reason{Code: ReasonNew, SeedKind: source.ItemArtist, SeedID: "s", SeedName: "Someone"}, policyRanked
	for name, it := range map[string]Item{
		"album":    it,
		"track":    trackItem(source.Track{Library: "l", ID: "t", Title: "A song", Artist: "Someone", ArtistID: "s"}),
		"playlist": playlistItem(source.Playlist{Library: "l", ID: "p", Name: "Mine"}),
	} {
		data, err := json.Marshal(it)
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, json.Unmarshal(data, &got))
		assert.Equal(t, name, got["kind"])
		for _, key := range []string{"library", "id", "title", "reason", "policy"} {
			assert.Contains(t, got, key, name)
		}
		if name != "playlist" {
			assert.Equal(t, "Someone", got["artist"], name)
			assert.Equal(t, "s", got["artistId"], name)
		}
		data, err = json.Marshal(keptItem(it))
		require.NoError(t, err)
		var back keptItem
		require.NoError(t, json.Unmarshal(data, &back))
		assert.Equal(t, it, Item(back))
	}
}

// A busy service's question is asked again later the same day, a few times; one
// that failed otherwise is left alone until the next.
func TestABusyServiceIsAskedAgainLater(t *testing.T) {
	for name, c := range map[string]struct {
		failed error
		asked  []int32 // genre questions after each pause
	}{
		"busy": {fmt.Errorf("refused: %w", source.ErrBusy), []int32{1, 1, 2, 3, 4, 5, 5}},
		// A dropped connection is as good as a busy service.
		"dropped": {fmt.Errorf("reset: %w", source.ErrNoConnection), []int32{1, 1, 2, 3, 4, 5, 5}},
		"broken":  {errors.New("down"), []int32{1, 1, 1, 1, 1, 1, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			var genres atomic.Int32
			online := (&services{}).online()
			online.Genres = func(_ context.Context, _ []string, spend Spend) (map[string][]string, bool, error) {
				if err := spend(1); err != nil {
					return nil, false, err
				}
				genres.Add(1)
				return nil, false, c.failed
			}
			l := newListener(t, 60, online)
			l.imports(l.shop.order[:300], 6, 3)
			l.home()
			for i, after := range []time.Duration{0, askAgainAfter - time.Second, time.Second, askAgainAfter, askAgainAfter, askAgainAfter, askAgainAfter} {
				l.pass(after)
				l.svc.fetch(t.Context())
				assert.Equal(t, c.asked[i], genres.Load(), "step %d", i)
			}
		})
	}
}

func TestARefusalBeforeAnythingWasSentUsesNoRetry(t *testing.T) {
	var local atomic.Bool
	local.Store(true)
	var sent atomic.Int32
	l := newListener(t, 60, Online{Artists: func(_ context.Context, _, _ string, spend Spend) ([]Similar, bool, error) {
		if local.Load() {
			return nil, false, source.ErrBusy
		}
		if err := spend(1); err != nil {
			return nil, false, err
		}
		sent.Add(1)
		return nil, false, source.ErrBusy
	}})
	l.imports(l.shop.order[:300], 6, 3)
	l.home()
	pass := func() {
		l.pass(askAgainAfter)
		l.svc.fetch(t.Context())
	}
	for range 3 {
		pass()
	}
	local.Store(false)
	for range askAgain + 3 {
		pass()
	}
	assert.EqualValues(t, 1+askAgain, sent.Load(), "the request and all its retries")
}

func TestTheDaemonAsksABusyServiceAgain(t *testing.T) {
	// The only service, and it answers nothing, so nothing else gets Home made
	// again.
	var asked atomic.Int32
	l := newListener(t, 60, Online{Artists: func(_ context.Context, _, _ string, spend Spend) ([]Similar, bool, error) {
		asked.Add(1)
		return nil, false, cmp.Or(spend(1), source.ErrBusy)
	}})
	l.imports(l.shop.order[:300], 6, 3)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); l.svc.Run(ctx) }()
	defer func() { cancel(); <-done }()

	_, err := l.svc.Home(ctx)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		l.svc.mu.Lock()
		defer l.svc.mu.Unlock()
		return len(l.svc.busy) > 0
	}, testenv.Wait, time.Millisecond)
	l.pass(askAgainAfter)
	require.Eventually(t, func() bool { l.svc.poke(); return asked.Load() == 2 }, testenv.Wait, 10*time.Millisecond)
}

// Songs of files and servers take two requests each and a server has many
// playlists; similar artists and new ones still get their turn, and what those
// leave over goes to the songs.
func TestEveryKindOfQuestionGetsItsShareOfTheDay(t *testing.T) {
	for name, others := range map[string]bool{"all kinds": true, "songs alone": false} {
		t.Run(name, func(t *testing.T) {
			asked := map[string]int{}
			count := func(kind string, n int, spend Spend) error {
				for range n {
					if err := spend(1); err != nil {
						return err
					}
					asked[kind]++
				}
				return nil
			}
			v := &services{}
			online := Online{Similar: func(ctx context.Context, seed source.Track, spend Spend) ([]source.Track, bool, error) {
				if err := count("songs", 2, spend); err != nil {
					return nil, false, err
				}
				ts, ok, err := v.online().Similar(ctx, seed, func(int) error { return nil })
				return ts, ok, err
			}}
			if others {
				online.Artists = func(ctx context.Context, artist, _ string, spend Spend) ([]Similar, bool, error) {
					if err := count("artists", 2, spend); err != nil {
						return nil, false, err
					}
					return v.online().Artists(ctx, artist, "", func(int) error { return nil })
				}
				online.Find = func(_ context.Context, _ string, spend Spend) (*Found, bool, error) {
					return nil, true, count("found", 1, spend)
				}
				online.Playlists = func(_ context.Context, _ string, _ func(string) bool, spend Spend) ([]source.Playlist, bool, error) {
					err := count("playlists", 60, spend)
					return nil, true, err
				}
			}
			l := newListener(t, 200, online)
			l.imports(l.shop.order[:1500], 6, 3)
			l.home()
			l.svc.fetch(t.Context())
			total := 0
			for _, n := range asked {
				total += n
			}
			assert.LessOrEqual(t, total, maxRequests)
			if !others {
				assert.Equal(t, 2*askTracks, asked["songs"])
				return
			}
			assert.Equal(t, shareArtists, asked["artists"])
			assert.Positive(t, asked["found"])
			assert.Positive(t, asked["playlists"])
		})
	}
}

func TestABlockedArtistIsNotAskedAboutByName(t *testing.T) {
	var genres []string
	online := (&services{}).online()
	online.Genres = func(_ context.Context, names []string, _ Spend) (map[string][]string, bool, error) {
		genres = append(genres, names...)
		return map[string][]string{}, true, nil
	}
	l := newListener(t, 30, online)
	l.shop.also = []string{"l2"}
	l.imports(l.shop.order[:100], 6, 3)
	l.home()
	require.NoError(t, l.svc.BlockArtist(t.Context(), Artist{Artist: "stranger 1"}))
	l.svc.fetch(t.Context())
	assert.Contains(t, genres, "stranger 2")
	assert.NotContains(t, genres, "stranger 1")
}

// A release reported while some shelves are made again isn't forgotten.
func TestAShelfAskedForDuringARemakeWaitsForTheNext(t *testing.T) {
	l := newListener(t, 60, Online{})
	l.imports(l.shop.order[:300], 6, 3)
	l.home()
	h, m := l.store, l.svc.model.Load()
	l.svc.again[ShelfNewReleases] = true
	l.svc.building.Lock()
	defer l.svc.building.Unlock()
	require.NoError(t, l.svc.build(t.Context(), h, m.generation, m, h.Now(), map[string]bool{ShelfBecause: true}, false))
	assert.True(t, l.svc.again[ShelfNewReleases])
}
