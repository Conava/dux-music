package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/similar"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// shop is a library: artists with albums of tracks, each artist of one genre.
type shop struct {
	tracks    map[source.Ref]source.Track
	order     []source.Track
	albums    []source.Album
	favorites source.SearchResult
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
func (c *shop) PlaylistGone(context.Context, string, string) bool { return false }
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
	case it.Artist != nil:
		return it.Artist.Name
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

func places(home map[string]Shelf) map[string]int {
	out := map[string]int{}
	for _, s := range home {
		for _, a := range artistsOn(s) {
			out[a]++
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
		}, []string{ShelfBecause, ShelfDiscover, ShelfForgotten, ShelfWeekly}},
		"an evening with one album": {func(l *listener) {
			for _, t := range l.shop.order[:3] {
				l.play(t, 200)
				l.pass(4 * time.Minute)
			}
		}, []string{ShelfDiscover}},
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
	first := l.home()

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
		Find: func(_ context.Context, name string, spend Spend) (*source.Artist, bool, error) {
			if name == "nowhere" {
				return nil, true, request(spend, 1)
			}
			return &source.Artist{Library: "l", ID: "id " + name, Name: name}, true, request(spend, 1)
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

func TestAtMostTwentyFiveRequestsLeaveOnADay(t *testing.T) {
	for name, c := range map[string]struct {
		failed error
		record bool
		most   int32
	}{
		"however often the app starts": {nil, true, 25},
		"with recording off":           {nil, false, 25},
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
	last := map[string]int{}
	for d := range 30 {
		shelf, ok := l.home()[ShelfBecause]
		require.True(t, ok, "day %d", d)
		if before, again := last[shelf.Seed.ID]; again {
			assert.GreaterOrEqual(t, d-before, 14)
		}
		last[shelf.Seed.ID] = d
		for _, it := range shelf.Items {
			assert.NotEqual(t, shelf.Seed.Artist, artistOf(it))
			assert.NotContains(t, l.shop.order[:200], *it.Track, "heard lately")
		}
		l.pass(day)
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

func TestALibraryThatIsGoneLeavesHomeAtOnce(t *testing.T) {
	l := newListener(t, 80, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	require.NotEmpty(t, l.home())
	told := l.told.Load()
	l.shop.off.Store(true)
	l.svc.LibrariesChanged(t.Context())
	assert.Greater(t, l.told.Load(), told)
	h, err := l.svc.Home(t.Context())
	require.NoError(t, err)
	assert.Empty(t, h.Shelves)
}

func TestAWindowToldToWaitHearsOfABuildThatChangesNothing(t *testing.T) {
	l := newListener(t, 60, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	require.NotEmpty(t, l.home())
	l.svc.Changed(false)
	h, err := l.svc.Home(t.Context())
	require.NoError(t, err)
	require.True(t, h.Preparing)
	told := l.told.Load()
	require.NoError(t, l.svc.Prepare(t.Context()))
	assert.Equal(t, told+1, l.told.Load())
	require.NoError(t, l.svc.Prepare(t.Context()))
	assert.Equal(t, told+1, l.told.Load(), "nobody waits any more")
}

func TestABuildBeforeTheDeletionIsReportedKeepsNoOldShelves(t *testing.T) {
	l := newListener(t, 60, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	require.Contains(t, l.home(), ShelfForgotten)
	require.NoError(t, l.store.Clear(t.Context()))
	require.NoError(t, l.svc.Prepare(t.Context()))
	rows, err := l.store.Recommended(t.Context(), 0)
	require.NoError(t, err)
	assert.NotContains(t, readKept(rows), ShelfForgotten)
}

func TestAChoiceDoesntWaitForABuild(t *testing.T) {
	l := newListener(t, 60, Online{})
	l.imports(l.shop.order[:150], 6, 100)
	gone := artistsOn(l.home()[ShelfForgotten])[0]
	l.svc.building.Lock()
	defer l.svc.building.Unlock()
	done := make(chan error, 1)
	go func() { done <- l.svc.BlockArtist(t.Context(), Artist{Artist: gone}) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(testenv.Wait):
		t.Fatal("hiding waits for the build")
	}
	h, err := l.svc.Home(t.Context())
	require.NoError(t, err)
	for _, shelf := range h.Shelves {
		assert.NotContains(t, artistsOn(shelf), gone)
	}
}

func TestAFailedBuildIsMadeUpFor(t *testing.T) {
	l := newListener(t, 60, Online{})
	l.home()
	l.svc.Changed(true)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, l.svc.Prepare(ctx))
	assert.True(t, l.svc.dirty)
	assert.True(t, l.svc.urgent)
	h, err := l.svc.Home(t.Context())
	require.NoError(t, err)
	assert.True(t, h.Preparing)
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
	require.Len(t, items, 8)
	assert.False(t, l.svc.fillable(plan, items, l.svc.now()))
	assert.True(t, l.svc.fillable(plan, items[:7], l.svc.now()), "one was taken away")
	l.pass(day)
	assert.True(t, l.svc.fillable(plan, items, l.svc.now()))
}

func TestAnItemReadsLikeAServicesOwn(t *testing.T) {
	it := albumItem(source.Album{Library: "l", ID: "a", Name: "The album", Artist: "Someone", ArtistID: "s", CoverID: "c"})
	it.Reason, it.Policy = Reason{Code: ReasonNew, SeedKind: source.ItemArtist, SeedID: "s", SeedName: "Someone"}, policyRanked
	for name, it := range map[string]Item{
		"album":    it,
		"artist":   artistItem(source.Artist{Library: "l", ID: "s", Name: "Someone"}),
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
