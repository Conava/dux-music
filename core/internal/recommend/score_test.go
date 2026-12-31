package recommend

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestOneArtistHoweverALibrarySpellsThem(t *testing.T) {
	for name, c := range map[string]struct {
		a, b string
		same bool
	}{
		"a Unicode hyphen":          {"D-Block & S-te-Fan", "D\u2010Block & S\u2010te\u2010Fan", true},
		"other dashes":              {"Re-Style", "Re\u2013Style", true},
		"a minus sign":              {"N-Vitral", "N\u2212Vitral", true},
		"a typographic apostrophe":  {"D'Ort", "D\u2019Ort", true},
		"an accent for one":         {"D'Ort", "D\u00b4Ort", true},
		"a left-out apostrophe":     {"Uberjak'd", "Uberjakd", true},
		"a left-out dot":            {"Dr. Peacock", "Dr Peacock", true},
		"a dot at the end":          {"Dimitri K.", "Dimitri K", true},
		"an invisible character":    {"Sefa", "Se\u200bfa", true},
		"case, accents and spacing": {"  BEYONC\u00c9\u00a0Knowles ", "beyonce knowles", true},
		"a hyphen for a space":      {"D-Sturb", "D Sturb", false},
		"a leading article":         {"The Band", "Band", false},
		"only punctuation":          {"...", "''", false},
		"a number with a dot":       {".38 Special", "38 Special", false},
		"initials and a word":       {"M.I.A.", "Mia", false},
		"a dot inside a name":       {"will.i.am", "William", false},
		"two initials":              {"T.I.", "Ti", false},
		"initials without the last": {"N.E.R.D", "Nerd", false},
		"initials with or without":  {"M.I.A.", "M.I.A", true},
		"a dot that is the name":    {"fun.", "Fun", false},
		"a Japanese voiced mark":    {"\u30d0\u30ab", "\u30cf\u30ab", false},
		"a Cyrillic short i":        {"\u0419\u043e\u0434", "\u0418\u043e\u0434", false},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := ArtistKey("l", "1", c.a), ArtistKey("m", "2", c.b)
			assert.NotEmpty(t, a)
			assert.Equal(t, c.same, a == b, "%q and %q", a, b)
		})
	}
}

// inLibrary adds songs of an artist to what the libraries hold.
func (l *diary) inLibrary(library, artist string, songs int) {
	for i := range songs {
		t := song(artist, i)
		t.Library = library
		l.Songs = append(l.Songs, t)
	}
}

func (l *diary) follow(library, artist string) {
	l.Favorites.Artists = append(l.Favorites.Artists, source.Artist{Library: library, ID: "id-" + artist, Name: artist})
}

func tasteIn(fill func(l *diary)) float64 {
	l := newDiary()
	fill(l)
	return NewModel(l.Records, noon).ArtistTaste("l", "", "a")
}

// What lifts an artist: owning a little, a follow clearly, and what is played
// most above what is only liked.
func TestBeingInALibraryCountsALittle(t *testing.T) {
	holding := func(songs int) float64 { return tasteIn(func(l *diary) { l.inLibrary("l", "a", songs) }) }
	assert.Greater(t, holding(1), 0.0)
	assert.Greater(t, holding(20), holding(2))
	assert.Less(t, holding(2000), 0.15, "size alone")
	assert.Equal(t, holding(20), tasteIn(func(l *diary) { l.inLibrary("l", "a", 20); l.inLibrary("m", "a", 20) }), "the same songs elsewhere")

	l := newDiary()
	l.inLibrary("l", "a", 20)
	m := NewModel(l.Records, noon)
	assert.Equal(t, 1.0, m.Weigh(song("b", 1)), "nothing known")
	assert.True(t, m.unheard([]string{"a"}), "owning isn't hearing")

	heard := func(l *diary) {
		each(5, func(i int) { l.hear(song("a", i), ago(float64(i)), 200, history.Heard{}) })
	}
	plain := tasteIn(heard)
	followed := tasteIn(func(l *diary) { heard(l); l.follow("l", "a") })
	assert.Greater(t, followed-plain, 0.15)
	assert.Greater(t, tasteIn(func(l *diary) { l.follow("l", "a") }), 0.25, "a follow alone")
	assert.InDelta(t, followed, tasteIn(func(l *diary) { heard(l); l.follow("l", "a"); l.follow("m", "a") }), 1e-9, "followed in two libraries")

	often := func(songs, times int) float64 {
		return tasteIn(func(l *diary) {
			for i := range songs {
				l.Server = append(l.Server, history.ServerPlays{Track: song("a", i), Count: times, Last: ago(10).Unix(), Read: noon.Unix()})
			}
		})
	}
	likes := func(songs int) float64 {
		return tasteIn(func(l *diary) {
			for i := range songs {
				l.Favorites.Tracks = append(l.Favorites.Tracks, source.Track{Library: "l", ID: fmt.Sprint(i), Title: fmt.Sprint(i), Artist: "a"})
			}
		})
	}
	assert.Greater(t, often(10, 30), often(10, 6)+0.1, "five times as often")
	assert.Greater(t, often(5, 30), likes(8), "150 plays against 8 likes")
	assert.Greater(t, often(10, 10), often(1, 100), "many songs against one on repeat")

	// the libraries' artists reach the model a build makes
	shop := newListener(t, 2, Online{})
	require.NoError(t, shop.svc.Prepare(t.Context()))
	assert.Greater(t, shop.svc.model.Load().ArtistTaste("l", "", "artist 0"), 0.0)
}

// A liked song, a favorite album and a rating count once however many
// libraries hold them; songs that differ in a voiced mark stay two.
func TestALikedSongCountsOnce(t *testing.T) {
	like := func(l *diary, library, title string) {
		tr := source.Track{Library: library, ID: library + title, Title: title, Artist: "a"}
		l.Favorites.Tracks = append(l.Favorites.Tracks, tr)
	}
	one := tasteIn(func(l *diary) { like(l, "l", "Don't Stop") })
	assert.Greater(t, one, 0.0)
	assert.InDelta(t, one, tasteIn(func(l *diary) { like(l, "l", "Don't Stop"); like(l, "m", "Don\u2019t stop") }), 1e-9, "in two libraries")
	assert.Greater(t, tasteIn(func(l *diary) { like(l, "l", "Don't Stop"); like(l, "m", "Go") }), one, "two songs")

	liked := func(titles ...string) float64 {
		return tasteIn(func(l *diary) {
			for _, title := range titles {
				l.Favorites.Tracks = append(l.Favorites.Tracks, source.Track{Library: "l", ID: title, Title: title, Artist: "a"})
			}
		})
	}
	assert.Greater(t, liked("\u30d0\u30ab", "\u30cf\u30ab"), liked("\u30d0\u30ab"))

	album := func(libraries ...string) float64 {
		return tasteIn(func(l *diary) {
			for _, lib := range libraries {
				l.Favorites.Albums = append(l.Favorites.Albums, source.Album{Library: lib, ID: lib, Name: "First", Artist: "a"})
			}
		})
	}
	assert.Greater(t, album("l"), 0.0)
	assert.InDelta(t, album("l"), album("l", "m"), 1e-9, "a favorite album")

	copies := func(what string, libraries ...string) float64 {
		return tasteIn(func(l *diary) {
			for _, lib := range []string{"l", "m"} {
				c := song("a", 1)
				c.Library = lib
				l.hear(c, noon, 200, history.Heard{})
				if slices.Contains(libraries, lib) {
					l.react(c, noon, what, 5)
				}
			}
		})
	}
	for _, what := range []string{"rating", "playlist"} {
		assert.Greater(t, copies(what, "l"), copies(what), what)
		assert.InDelta(t, copies(what, "l"), copies(what, "l", "m"), 1e-9, what)
	}

	rated := func(libraries ...string) float64 {
		return tasteIn(func(l *diary) {
			for _, lib := range libraries {
				l.Songs = append(l.Songs, source.Track{Library: lib, ID: "s", Title: "s", Artist: "a", ArtistID: "id-a"})
				l.Reactions = append(l.Reactions, history.Reaction{At: noon.Unix(), Library: lib, Kind: source.ItemArtist, ID: "id-a", What: "rating", Value: 4})
			}
		})
	}
	assert.InDelta(t, rated("l"), rated("l", "m"), 1e-9, "a rated artist")
}

// A hidden artist is stored under the name's key as it was made then.
func TestAHiddenArtistStaysHiddenWhenTheKeyOfTheNameChanges(t *testing.T) {
	t.Run("one old key", func(t *testing.T) {
		l := newListener(t, 2, Online{})
		ctx := t.Context()
		old := history.ArtistChoice{Key: "d\u2010block", Artist: "D\u2010Block", HiddenAt: noon.Unix()}
		require.NoError(t, l.store.ChooseArtist(ctx, old))

		hidden, err := l.svc.BlockedArtists(ctx)
		require.NoError(t, err)
		require.Len(t, hidden, 1)
		assert.True(t, l.svc.Autoplay(ctx).Hidden(source.Track{Library: "l", ID: "x", Artist: "D-Block"}))

		require.NoError(t, l.svc.UnblockArtist(ctx, Artist{Artist: "D-Block"}))
		require.NoError(t, l.svc.Undo(ctx, Artist{Artist: "D-Block"}))
		l.restart(Online{})
		hidden, err = l.svc.BlockedArtists(ctx)
		require.NoError(t, err)
		assert.Len(t, hidden, 1, "one row, not one under each key")
	})
	t.Run("two old keys become one choice", func(t *testing.T) {
		l := newListener(t, 2, Online{})
		ctx := t.Context()
		at := noon.Unix()
		require.NoError(t, l.store.ChooseArtist(ctx, history.ArtistChoice{Key: "d\u2010block", Artist: "D\u2010Block", LessAt: at}))
		require.NoError(t, l.store.ChooseArtist(ctx, history.ArtistChoice{Key: "d\u2013block", Artist: "D\u2013Block", HiddenAt: at}))
		stored := func() history.ArtistChoice {
			all, err := l.store.ArtistChoices(ctx)
			require.NoError(t, err)
			require.Len(t, all, 1)
			assert.Equal(t, "d-block", all[0].Key)
			return all[0]
		}

		hidden, err := l.svc.BlockedArtists(ctx)
		require.NoError(t, err)
		require.Len(t, hidden, 1)
		assert.Equal(t, []int64{at, at}, []int64{stored().LessAt, stored().HiddenAt})

		require.NoError(t, l.svc.UnblockArtist(ctx, Artist{Artist: "D-Block"}))
		assert.Equal(t, []int64{at, 0}, []int64{stored().LessAt, stored().HiddenAt})
		require.NoError(t, l.svc.Undo(ctx, Artist{Artist: "D-Block"}))
		l.restart(Online{})
		hidden, err = l.svc.BlockedArtists(ctx)
		require.NoError(t, err)
		assert.Len(t, hidden, 1)
		assert.Equal(t, []int64{at, at}, []int64{stored().LessAt, stored().HiddenAt})
	})
	t.Run("the new key can't be saved", func(t *testing.T) {
		l := newListener(t, 2, Online{})
		ctx := t.Context()
		require.NoError(t, l.store.ChooseArtist(ctx, history.ArtistChoice{Key: "d\u2010block", Artist: "D\u2010Block", HiddenAt: noon.Unix()}))
		db, err := sql.Open("sqlite", l.path+"?_pragma=busy_timeout(5000)")
		require.NoError(t, err)
		defer db.Close()
		_, err = db.ExecContext(ctx, "CREATE TRIGGER full BEFORE INSERT ON artist_choices BEGIN SELECT RAISE(ABORT, 'disk full'); END")
		require.NoError(t, err)

		assert.True(t, l.svc.Autoplay(ctx).Hidden(source.Track{Library: "l", ID: "x", Artist: "D-Block"}))
		hidden, err := l.svc.BlockedArtists(ctx)
		require.NoError(t, err)
		assert.Len(t, hidden, 1)

		// The row under the old key must not bring the artist back.
		_, err = db.ExecContext(ctx, "DROP TRIGGER full")
		require.NoError(t, err)
		require.NoError(t, l.svc.UnblockArtist(ctx, Artist{Artist: "D-Block"}))
		l.restart(Online{})
		hidden, err = l.svc.BlockedArtists(ctx)
		require.NoError(t, err)
		assert.Empty(t, hidden)
	})
}
