package recommend

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestTasteOfATrackFollowsHowItWasHeard(t *testing.T) {
	auto := history.Heard{Auto: true, Began: player.BeganAuto}
	yesterday := ago(1)
	for name, c := range map[string]struct {
		listens func(l *diary, s source.Track)
		want    float64
	}{
		"nothing known":             {func(*diary, source.Track) {}, 0},
		"one picked and heard":      {func(l *diary, s source.Track) { l.hear(s, noon, 200, history.Heard{}) }, 0.25},
		"finished once by autoplay": {func(l *diary, s source.Track) { l.hear(s, noon, 200, auto) }, 0.12},
		"ten heard on ten days": {func(l *diary, s source.Track) {
			each(10, func(i int) { l.hear(s, ago(float64(i)), 200, history.Heard{}) })
		}, 0.75},
		"three quick autoplay skips": {func(l *diary, s source.Track) { each(3, func(i int) { l.hear(s, ago(float64(i)), 5, auto) }) }, -0.41},
		"left halfway":               {func(l *diary, s source.Track) { l.hear(s, noon, 90, history.Heard{}) }, 0},
		"stopped early says nothing": {func(l *diary, s source.Track) { l.hear(s, noon, 10, history.Heard{End: player.EndStopped}) }, 0},
		"a hundred times in one day": {func(l *diary, s source.Track) { each(100, func(int) { l.hear(s, noon, 200, history.Heard{}) }) }, 0.4},
		"a clock years ahead":        {func(l *diary, s source.Track) { l.hear(s, noon.AddDate(9, 0, 0), 200, history.Heard{}) }, 0},
		"liked and never heard":      {func(l *diary, s source.Track) { l.react(s, noon, "favorite", 1) }, 0.5},
		"a like taken back":          {func(l *diary, s source.Track) { l.react(s, yesterday, "favorite", 1); l.react(s, noon, "favorite", 0) }, 0},
		"one star":                   {func(l *diary, s source.Track) { l.react(s, noon, "rating", 1) }, -0.5},
		"taken out of a playlist":    {func(l *diary, s source.Track) { l.react(s, noon, "playlist", 0) }, -0.25},
		"another heard, same artist": {func(l *diary, _ source.Track) { l.hear(song("a", 2), noon, 200, history.Heard{}) }, 0.6 / 21},
		"an unwatched run of forty": {func(l *diary, s source.Track) {
			each(40, func(i int) { l.hear(song("b", i), yesterday, 200, history.Heard{Began: player.BeganAuto}) })
			l.hear(s, noon, 200, auto)
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			l, s := newDiary(), song("a", 1)
			c.listens(l, s)
			assert.InDelta(t, c.want, NewModel(l.Records, noon).Taste(s), 0.02)
		})
	}
}

func each(n int, f func(i int)) {
	for i := range n {
		f(i)
	}
}

func (l *diary) react(t source.Track, at time.Time, what string, value int) {
	l.Reactions = append(l.Reactions, history.Reaction{At: at.Unix(), Library: t.Library, Kind: source.ItemTrack, ID: t.ID, What: what, Value: value})
}

// Listens fade over months, a tile tires within a week.
func TestListensFade(t *testing.T) {
	for days, want := range map[float64]float64{0: 1, 30: 0.73, 90: 0.51, 365: 0.31} {
		assert.InDelta(t, want, age(days), 0.01, "after %v days", days)
	}
	for days, want := range map[float64]float64{0: 1, 1: 0.94, 3: 0.89, 7: 0.81} {
		assert.InDelta(t, want, tiredness(days), 0.01, "after %v days", days)
	}
}

func TestTasteOfAnArtist(t *testing.T) {
	of := func(fill func(l *diary)) float64 {
		l := newDiary()
		fill(l)
		return NewModel(l.Records, noon).ArtistTaste("l", "", "a")
	}
	busyDay := of(func(l *diary) { each(40, func(i int) { l.hear(song("a", i), noon, 200, history.Heard{}) }) })
	fiveDays := of(func(l *diary) { each(5, func(i int) { l.hear(song("a", i), ago(float64(i)), 200, history.Heard{}) }) })
	oneHit := of(func(l *diary) {
		each(200, func(i int) { l.hear(song("a", 1), ago(float64(i)/8), 200, history.Heard{}) })
	})
	manySongs := of(func(l *diary) { each(25, func(i int) { l.hear(song("a", i), ago(float64(i)), 200, history.Heard{}) }) })

	assert.Less(t, busyDay, fiveDays, "one busy day against five days")
	assert.Less(t, oneHit, manySongs, "one hit against many songs")
	assert.LessOrEqual(t, busyDay, 0.14)
	assert.InDelta(t, busyDay, of(func(l *diary) {
		each(40, func(i int) { l.hear(song("a", i), noon, 200, history.Heard{}) })
		each(9, func(i int) { l.hear(song("a", i), noon, 200, history.Heard{}) })
	}), 0.001, "more of the same day")

	l := newDiary()
	duet := song("a", 1)
	duet.Artists = []source.ArtistRef{{Name: "a"}, {Name: "guest"}}
	l.hear(duet, noon, 200, history.Heard{})
	m := NewModel(l.Records, noon)
	assert.InDelta(t, 1.0/21, m.ArtistTaste("l", "", "a"), 0.001)
	assert.InDelta(t, 0.5/20.5, m.ArtistTaste("other", "", "GUEST"), 0.001, "half for the guest, in any library")
}

func TestServerCountsGiveAStart(t *testing.T) {
	added, last := ago(400).Unix(), ago(30).Unix()
	s := song("a", 1)
	s.Added = added
	m := NewModel(Records{Server: []history.ServerPlays{{Track: s, Count: 40, Last: last, Read: noon.Unix()}}}, noon)
	assert.InDelta(t, 0.7, m.Taste(s), 0.1)
	assert.InDelta(t, 0.29, m.ArtistTaste("l", "", "a"), 0.02)

	often := NewModel(Records{Server: []history.ServerPlays{{Track: s, Count: 400, Last: last, Read: noon.Unix()}}}, noon)
	assert.InDelta(t, 1.0/3, often.ArtistTaste("l", "", "a"), 0.001, "one song's plays are cut for its artist")
}

// The day the app first saw a track is not when it was added: it counts as
// undated.
func TestAFirstSightIsNoAddedDate(t *testing.T) {
	taste := func(added int64, seen bool) float64 {
		s := song("a", 1)
		s.Added, s.AddedSeen = added, seen
		return NewModel(Records{Server: []history.ServerPlays{{Track: s, Count: 40, Last: ago(30).Unix(), Read: noon.Unix()}}}, noon).Taste(s)
	}
	assert.Equal(t, taste(0, false), taste(ago(31).Unix(), true))
}

// passed and the others are what happened to a suggestion on a day.
var (
	passed = history.SuggestionDay{Shown: true, Passed: true}
	seen   = history.SuggestionDay{Shown: true}
	opened = history.SuggestionDay{Shown: true, Opened: true}
	played = history.SuggestionDay{Shown: true, Played: true}
)

func TestVisibilityOfAnArtist(t *testing.T) {
	days := func(n, from int, what history.SuggestionDay) func(l *diary) {
		return func(l *diary) { each(n, func(i int) { l.suggest(song("a", 1), from+i, what) }) }
	}
	for name, c := range map[string]struct {
		fill func(l *diary)
		want float64
	}{
		"no data":                      {func(*diary) {}, 1},
		"only others were suggested":   {func(l *diary) { l.suggest(song("b", 1), 0, passed) }, 1},
		"passed over on a day":         {days(1, 0, passed), 0.985},
		"passed over on 5 days":        {days(5, 0, passed), 0.94},
		"passed over on 10 days":       {days(10, 0, passed), 0.89},
		"the same, 90 days ago":        {days(10, 90, passed), 0.985},
		"on Home, nothing taken":       {days(10, 0, seen), 0.94},
		"opened once":                  {days(1, 0, opened), 1.04},
		"played once":                  {days(1, 0, played), 1.11},
		"played on 4 days":             {days(4, 0, played), 1.20},
		"played on 40 days":            {days(40, 0, played), 1.20},
		"played and skipped at once":   {func(l *diary) { l.suggest(song("a", 1), 0, played); l.hear(song("a", 1), noon, 4, history.Heard{}) }, 0.99},
		"a day counts once":            {func(l *diary) { each(9, func(i int) { l.suggest(song("a", i), 0, passed) }) }, 0.985},
		"opened and ignored elsewhere": {func(l *diary) { l.suggest(song("a", 1), 0, opened); l.suggest(song("a", 2), 0, passed) }, 1.04},
	} {
		t.Run(name, func(t *testing.T) {
			l := newDiary()
			c.fill(l)
			got := NewModel(l.Records, noon).Visibility("l", "id-a", "a")
			if c.want == 1 {
				assert.Equal(t, 1.0, got)
			}
			assert.InDelta(t, c.want, got, 0.006)
		})
	}

	before := 1.0
	for n := 1; n <= 40; n *= 2 {
		v := visibilityOf(0, float64(n), 0.06)
		assert.Less(t, v, before, "%d days ignored", n)
		assert.GreaterOrEqual(t, v, 0.7)
		before = math.Max(v, minVisible+1e-9)
	}
}

func TestAutoplayWeighsNothingWithoutHistory(t *testing.T) {
	m := NewModel(Records{}, noon)
	assert.Equal(t, 1.0, m.Weigh(song("a", 1)))

	l := newDiary()
	l.hear(song("a", 1), ago(3), 4, history.Heard{Auto: true, Began: player.BeganAuto})
	l.hear(song("b", 1), ago(3), 200, history.Heard{})
	m = NewModel(l.Records, noon)
	assert.Less(t, m.Weigh(song("a", 1)), 0.11, "skipped lately")
	assert.Greater(t, m.Weigh(song("b", 1)), 1.2)
	assert.Equal(t, 1.0, m.Weigh(song("c", 1)))
}
