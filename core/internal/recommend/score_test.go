package recommend

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/source"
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
}

func TestAFollowLiftsAnArtistClearly(t *testing.T) {
	heard := func(l *diary) {
		each(5, func(i int) { l.hear(song("a", i), ago(float64(i)), 200, history.Heard{}) })
	}
	plain := tasteIn(heard)
	followed := tasteIn(func(l *diary) { heard(l); l.follow("l", "a") })
	assert.Greater(t, followed-plain, 0.15)
	assert.Greater(t, tasteIn(func(l *diary) { l.follow("l", "a") }), 0.25, "a follow alone")
	assert.InDelta(t, followed, tasteIn(func(l *diary) { heard(l); l.follow("l", "a"); l.follow("m", "a") }), 1e-9, "followed in two libraries")
}

func TestALikedSongCountsOnce(t *testing.T) {
	like := func(l *diary, library, title string) {
		tr := source.Track{Library: library, ID: library + title, Title: title, Artist: "a"}
		l.Favorites.Tracks = append(l.Favorites.Tracks, tr)
	}
	one := tasteIn(func(l *diary) { like(l, "l", "Don't Stop") })
	assert.Greater(t, one, 0.0)
	assert.InDelta(t, one, tasteIn(func(l *diary) { like(l, "l", "Don't Stop"); like(l, "m", "Don\u2019t stop") }), 1e-9, "in two libraries")
	assert.Greater(t, tasteIn(func(l *diary) { like(l, "l", "Don't Stop"); like(l, "m", "Go") }), one, "two songs")
}

func TestWhatIsPlayedMostWeighsMost(t *testing.T) {
	played := func(songs, times int) float64 {
		return tasteIn(func(l *diary) {
			for i := range songs {
				l.Server = append(l.Server, history.ServerPlays{Track: song("a", i), Count: times, Last: ago(10).Unix(), Read: noon.Unix()})
			}
		})
	}
	liked := func(songs int) float64 {
		return tasteIn(func(l *diary) {
			for i := range songs {
				l.Favorites.Tracks = append(l.Favorites.Tracks, source.Track{Library: "l", ID: fmt.Sprint(i), Title: fmt.Sprint(i), Artist: "a"})
			}
		})
	}
	assert.Greater(t, played(10, 30), played(10, 6)+0.1, "five times as often")
	assert.Greater(t, played(5, 30), liked(8), "150 plays against 8 likes")
	assert.Greater(t, played(10, 10), played(1, 100), "many songs against one on repeat")
}

// A hidden artist is stored under the name's key as it was made then.
func TestAHiddenArtistStaysHiddenWhenTheKeyOfTheNameChanges(t *testing.T) {
	l := newListener(t, 2, Online{})
	ctx := t.Context()
	old := history.ArtistChoice{Key: "d\u2010block", Artist: "D\u2010Block", HiddenAt: noon.Unix()}
	require.NoError(t, l.store.ChooseArtist(ctx, old))

	hidden, err := l.svc.Hidden(ctx)
	require.NoError(t, err)
	require.Len(t, hidden, 1)
	assert.True(t, l.svc.Autoplay(ctx).Hidden(source.Track{Library: "l", ID: "x", Artist: "D-Block"}))

	require.NoError(t, l.svc.Unhide(ctx, Artist{Artist: "D-Block"}))
	require.NoError(t, l.svc.Undo(ctx, Artist{Artist: "D-Block"}))
	l.restart(Online{})
	hidden, err = l.svc.Hidden(ctx)
	require.NoError(t, err)
	assert.Len(t, hidden, 1, "one row, not one under each key")
}

func TestOwnedArtistsReachTheModel(t *testing.T) {
	l := newListener(t, 2, Online{})
	require.NoError(t, l.svc.Prepare(t.Context()))
	assert.Greater(t, l.svc.model.Load().ArtistTaste("l", "", "artist 0"), 0.0)
}
