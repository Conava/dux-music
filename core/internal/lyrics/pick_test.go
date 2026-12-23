package lyrics

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// song is a synced answer of 40 lines, 4 s apart from 10 s on, so the last
// sung line starts at 166 s. Plain is what the answer also carries.
func song(src duxlyrics.Provider, late float64) *duxlyrics.Result {
	lines := make([]duxlyrics.Line, 40)
	for i := range lines {
		lines[i] = duxlyrics.Line{Start: duxlyrics.Seconds(10 + 4*float64(i) + late), Text: fmt.Sprintf("line %d", i)}
	}
	return &duxlyrics.Result{Found: true, Source: src, Lyrics: duxlyrics.Lyrics{Synced: lines, Plain: "plain text"}}
}

// Lyrics of another version of the song keep their text and lose their timing,
// whichever source sends them and whether or not the length was asked with.
func TestVettedDropsTimingOfAnotherVersion(t *testing.T) {
	const length = 170 * time.Second
	withLength := func(ms int64) *duxlyrics.Result {
		r := song(duxlyrics.LRCLIB, 0)
		r.DurationMS = ms
		return r
	}
	endsAt := func(start float64, trailing string) *duxlyrics.Result {
		r := song(duxlyrics.BetterLyrics, 0)
		r.Synced[len(r.Synced)-1].Start = duxlyrics.Seconds(start)
		if trailing != "" {
			r.Synced = append(r.Synced, duxlyrics.Line{Start: duxlyrics.Seconds(start + 60), Text: trailing})
		}
		return r
	}
	tests := []struct {
		name   string
		res    *duxlyrics.Result
		length time.Duration
		synced bool
	}{
		{"a reported length within the gap", withLength(176000), length, true},
		{"a reported length far off, longer", withLength(190000), length, false},
		{"a reported length far off, shorter", withLength(150000), length, false},
		{"no reported length", withLength(0), length, true},
		{"the last line starts within the slack after the end", endsAt(172, ""), length, true},
		{"the last line starts after the end: a longer version", endsAt(190, ""), length, false},
		{"a trailing note after the end isn't sung", endsAt(160, "♪"), length, true},
		{"an unknown track length checks nothing", endsAt(400, ""), 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := vetted(tt.res, tt.length)
			assert.Equal(t, tt.synced, len(got.Synced) > 0)
			assert.True(t, got.Found)
			assert.Equal(t, "plain text", got.Plain, "the text stays")
		})
	}
	assert.Nil(t, vetted(nil, length))
}

// A lookup that finds another version's lyrics, at the length or without it,
// keeps their text only; the first show takes found-without-length answers as
// plain text too.
func TestFindAndFirstShowKeepOnlyTheTextOfAnotherVersion(t *testing.T) {
	synced := func(last float64, reported int64) *duxlyrics.Lyrics {
		lines := []duxlyrics.Line{{Start: 1, Text: "first"}, {Start: duxlyrics.Seconds(last), Text: "last"}}
		return &duxlyrics.Lyrics{Synced: lines, Plain: "first\nlast", DurationMS: reported}
	}
	none := &duxlyrics.Lyrics{}
	tests := []struct {
		name       string
		with       *duxlyrics.Lyrics // the answer to a lookup with the length
		without    *duxlyrics.Lyrics
		measurable bool // the audio can be measured
		synced     bool
	}{
		{"the track's own lyrics", synced(160, 0), none, true, true},
		{"a live recording's lyrics, longer", synced(230, 0), none, true, false},
		{"an edit's lyrics by their reported length", synced(160, 240000), none, true, false},
		{"found only without the length, audio to measure", none, synced(160, 0), true, false},
		{"found only without the length, no audio", none, synced(160, 0), false, true},
		{"found without the length, reporting a fitting length", none, synced(160, 172000), true, true},
		{"found without the length, reporting another length", none, synced(160, 240000), false, false},
		{"a longer version found only without the length, no audio", none, synced(230, 0), false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := duxlyrics.New(duxlyrics.Options{CacheDir: t.TempDir(), Resolve: func(duxlyrics.Provider) (duxlyrics.Source, bool) {
				return duxlyrics.Source{Fetch: func(_ context.Context, r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
					if r.Duration > 0 {
						return tt.with, nil
					}
					return tt.without, nil
				}}, true
			}})
			req := duxlyrics.Request{Title: "t", Artist: "a", Duration: 170 * time.Second, Providers: []duxlyrics.Provider{"fake"}}
			res, loose, err := find(context.Background(), client, req, "", false)
			require.NoError(t, err)
			shown := firstShown(res, loose, req.Duration, tt.measurable)
			require.True(t, shown.Found)
			assert.Equal(t, tt.synced, len(shown.Synced) > 0)
			assert.NotEmpty(t, shown.Plain, "the text shows either way")
		})
	}
}

// Another version's lyrics come back whole as loose, beside line timing of the
// track's own.
func TestFindKeepsAnotherVersion(t *testing.T) {
	album := song("fake", 0)
	album.DurationMS = 240000
	album.Synced[0].Words = []duxlyrics.Word{{Start: 10, Text: "line 0"}}
	own := song("fake", 0)
	tests := []struct {
		name string
		with *duxlyrics.Lyrics // the answer to a lookup with the length
		own  int               // synced lines
	}{
		{"only another version", &album.Lyrics, 0},
		{"line timing of the track's own beside it", &own.Lyrics, 40},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := duxlyrics.New(duxlyrics.Options{CacheDir: t.TempDir(), Resolve: func(duxlyrics.Provider) (duxlyrics.Source, bool) {
				return duxlyrics.Source{Fetch: func(_ context.Context, r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
					if r.Duration > 0 {
						return tt.with, nil
					}
					return &album.Lyrics, nil
				}}, true
			}})
			req := duxlyrics.Request{Title: "t", Artist: "a", Duration: 170 * time.Second, Providers: []duxlyrics.Provider{"fake"}}
			res, loose, err := find(context.Background(), client, req, "", true)
			require.NoError(t, err)
			assert.Len(t, res.Synced, tt.own)
			require.NotNil(t, loose)
			assert.Len(t, loose.Synced, 40)
		})
	}
}

// A sure fit decides between the answers and moves the one shown; without one
// the best timed shows as it is.
func TestDecidePicksTheSourceOnTheRecording(t *testing.T) {
	result := func(src duxlyrics.Provider, words bool) *duxlyrics.Result {
		r := song(src, 0)
		for i := range r.Synced {
			if at := r.Synced[i].Start; words {
				r.Synced[i].Words = []duxlyrics.Word{{Start: at, Text: "line "}, {Start: at + 1, Text: fmt.Sprint(i)}}
			}
		}
		return r
	}
	kugou, lrclib, better := duxlyrics.KuGou, duxlyrics.LRCLIB, duxlyrics.BetterLyrics
	type fits = map[duxlyrics.Provider]fake
	tests := []struct {
		name  string
		words duxlyrics.Provider // the word-timed one; the others are line-timed
		loose duxlyrics.Provider // the one that may be another cut's
		fits  fits               // nil: no recording
		want  duxlyrics.Provider
		shift float64
	}{
		{"words far off beat lines on time", kugou, "", fits{kugou: {-6, 2}, better: {0, 2}}, kugou, -6},
		{"between equals the order decides", "", "", fits{lrclib: {0.1, 2}, better: {-0.3, 2}}, better, -0.3},
		{"sure lines beat unsure words", kugou, "", fits{kugou: {0.1, 0.5}, lrclib: {0.4, 2}}, lrclib, 0.4},
		{"an unsure fit never moves", kugou, "", fits{kugou: {0.8, 0.5}, lrclib: {0.4, 0.5}}, kugou, 0},
		{"no recording", kugou, "", nil, kugou, 0},
		{"a lyrics file is never overridden", "", "", fits{duxlyrics.Sidecar: {-3, 2}, ServerSource: {0, 2}}, duxlyrics.Sidecar, 0},
		{"loose words need a fit of the whole song", kugou, kugou, fits{kugou: {0.4, 1.2}, lrclib: {0.3, 1.2}}, lrclib, 0.3},
		{"loose words with one are shown", kugou, kugou, fits{kugou: {0.4, 2}, lrclib: {0.3, 2}}, kugou, 0.4},
		{"loose words aren't shown without a recording", kugou, kugou, nil, lrclib, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var results, loose []*duxlyrics.Result
			sources := []duxlyrics.Provider{kugou, lrclib}
			var rec recording
			if tt.fits != nil {
				sources = slices.Collect(maps.Keys(tt.fits))
				rec = fakeRecording{fits: tt.fits}
			}
			for _, src := range sources {
				if r := result(src, src == tt.words); src == tt.loose {
					loose = append(loose, r)
				} else {
					results = append(results, r)
				}
			}
			got := decide(allProviders(), results, loose, 170*time.Second, rec).res
			assert.Equal(t, tt.want, got.Source)
			assert.InDelta(t, 10+tt.shift, float64(got.Synced[0].Start), 0.001)
			assert.InDelta(t, 166+tt.shift, float64(got.Synced[39].Start), 0.001)
		})
	}
}

// Answers that may be another cut's show synced only when a fit of the
// whole song backs their timing, else as plain text.
func TestDecideShowsLooseAnswersSyncedOnlyWithASureFit(t *testing.T) {
	lrclib, better := duxlyrics.LRCLIB, duxlyrics.BetterLyrics
	type fits = map[duxlyrics.Provider]fake
	tests := []struct {
		name   string
		rec    recording // nil: no recording
		synced bool
		shift  float64
	}{
		{"no recording to measure: shown as found", nil, true, 0},
		{"an unsure fit", fakeRecording{fits: fits{lrclib: {0.1, 0.5}}}, false, 0},
		{"a fit that would do for the track's own", fakeRecording{fits: fits{lrclib: {0.1, 1.2}}}, false, 0},
		{"a fit of the whole song", fakeRecording{fits: fits{lrclib: {-3, 2}}}, true, -3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// another source answered with the length, with plain text only
			plain := &duxlyrics.Result{Found: true, Source: better, Lyrics: duxlyrics.Lyrics{Plain: "plain"}}
			loose := song(lrclib, 0)
			got := decide(allProviders(), []*duxlyrics.Result{plain}, []*duxlyrics.Result{loose}, 170*time.Second, tt.rec).res
			require.NotNil(t, got)
			assert.Equal(t, tt.synced, len(got.Synced) > 0)
			if tt.synced {
				assert.InDelta(t, 10+tt.shift, float64(got.Synced[0].Start), 0.001)
			} else {
				assert.Equal(t, better, got.Source, "the answer found with the length stays")
			}
		})
	}

	t.Run("only loose answers, unsure: their text shows and the menu still lists them", func(t *testing.T) {
		loose := []*duxlyrics.Result{song(lrclib, 0)}
		o := decide(allProviders(), nil, loose, 170*time.Second, fakeRecording{})
		assert.Equal(t, lrclib, o.res.Source)
		assert.Empty(t, o.res.Synced)
		assert.Equal(t, "plain text", o.res.Plain)
		assert.Equal(t, MatchOther, autoOf(o).Match)
		assert.Equal(t, "line", choicesOf(nil, loose)[0].Timing, "the menu lists what the source has")
	})
}

// A recording that ends early still gets the whole song's lyrics, up to where
// it ends.
func TestDecideEndsTheLyricsWithTheRecording(t *testing.T) {
	rec := fakeRecording{fits: map[duxlyrics.Provider]fake{duxlyrics.LRCLIB: {3, 2}}}
	got := decide(allProviders(), nil, []*duxlyrics.Result{song(duxlyrics.LRCLIB, 0)}, 100*time.Second, rec).res
	require.Len(t, got.Synced, 22)
	assert.InDelta(t, 97, float64(got.Synced[21].Start), 0.001)
}

// A track without a local copy can't be measured, so lyrics found only
// without its length stay as found; with a copy that confirms nothing they
// show as plain text.
func TestStreamedTracksKeepLooseLyricsSynced(t *testing.T) {
	lines := make([]duxlyrics.Line, 30)
	for i := range lines {
		lines[i] = duxlyrics.Line{Start: duxlyrics.Seconds(10 + 4*i), Text: fmt.Sprintf("line %d", i)}
	}
	tests := []struct {
		name   string
		local  bool
		synced bool
	}{
		{"no local copy", false, true},
		{"a local copy that confirms nothing", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := quietService(t, t.TempDir(), func(string, any) {}, nil)
			s.cfg.Libraries = libs{"loc": localLib{dir: t.TempDir()}}
			s.providers.list = []Provider{{ID: "fake", Enabled: true}}
			client := duxlyrics.New(duxlyrics.Options{CacheDir: t.TempDir(), Resolve: func(duxlyrics.Provider) (duxlyrics.Source, bool) {
				return duxlyrics.Source{Fetch: func(_ context.Context, r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
					if r.Duration > 0 {
						return &duxlyrics.Lyrics{}, nil
					}
					return &duxlyrics.Lyrics{Synced: lines, Plain: "plain"}, nil
				}}, true
			}})
			s.cfg.AudioTiming = func() bool { return true }
			s.cfg.AudioFile = func(context.Context, source.Ref) (string, bool) { return "/x", tt.local }
			s.cfg.Decode = func(_ context.Context, _ string, read func(io.Reader) error) error {
				return read(bytes.NewReader(stereo(nil, nil, 200)))
			}
			track := source.Track{Library: "loc", ID: "song", Title: "t", Artist: "a", Duration: 170}

			got, _ := s.weigh(context.Background(), client, track)
			require.NotNil(t, got)
			assert.Equal(t, tt.synced, len(got.Synced) > 0)
		})
	}
}
