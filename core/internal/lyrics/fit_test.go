package lyrics

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// sung renders one voice in the centre: every start opens a harmonic tone with
// the given attack time, over a little noise.
func sung(random *rand.Rand, starts []float64, seconds, attack float64) []byte {
	const length = 0.25
	n := int(seconds * FitRate)
	voice := make([]float64, n)
	for _, start := range starts {
		f0 := 200 + 200*random.Float64()
		for i := int(start * FitRate); i < n && i < int((start+length)*FitRate); i++ {
			t := float64(i)/FitRate - start
			tone := 0.0
			for h := 1; h <= 8; h++ {
				tone += math.Sin(2*math.Pi*f0*float64(h)*t) / float64(h)
			}
			voice[i] += 0.3 * math.Min(1, t/attack) * math.Exp(-t/length*1.5) * tone
		}
	}
	out := make([]byte, 0, n*8)
	for _, v := range voice {
		v += 0.02 * random.NormFloat64()
		bits := math.Float32bits(float32(v))
		out = binary.LittleEndian.AppendUint32(out, bits)
		out = binary.LittleEndian.AppendUint32(out, bits)
	}
	return out
}

func wordRhythm(random *rand.Rand, from, to float64) []float64 {
	var out []float64
	for at := from; at < to; at += 0.15 + 0.6*random.Float64() {
		out = append(out, at)
	}
	return out
}

// later is the starts moved by seconds.
func later(starts []float64, by float64) []float64 {
	out := slices.Clone(starts)
	for i := range out {
		out[i] += by
	}
	return out
}

// spoken names the i-th word of a song, never the same twice.
func spoken(i int) string { return fmt.Sprintf("word%d", i) }

// byWords is a word-timed answer whose words start at starts, five to a line.
func byWords(src duxlyrics.Provider, starts []float64) *duxlyrics.Result {
	var lines []duxlyrics.Line
	for i, at := range starts {
		word := duxlyrics.Word{Start: duxlyrics.Seconds(at), Text: spoken(i) + " "}
		if i%5 == 0 {
			lines = append(lines, duxlyrics.Line{Start: word.Start})
		}
		line := &lines[len(lines)-1]
		line.Text += word.Text
		line.Words = append(line.Words, word)
	}
	return &duxlyrics.Result{Found: true, Source: src, Lyrics: duxlyrics.Lyrics{Synced: lines}}
}

// byLines is the same answer timed by its lines only.
func byLines(src duxlyrics.Provider, starts []float64) *duxlyrics.Result {
	r := byWords(src, starts)
	for i := range r.Synced {
		r.Synced[i].Words = nil
	}
	return r
}

func listened(t *testing.T, audio []byte) heard {
	t.Helper()
	found, err := listen(bytes.NewReader(audio))
	require.NoError(t, err)
	return found
}

// Words that start exactly where the vocals do are fitted to within two
// frames, whether the voice attacks in 5 ms or in 120 ms.
// pureFit: fit.go and together.go start no goroutine and share nothing; the
// tests in matched_test.go run them under -race, beside everything around them.
const pureFit = "arithmetic on one goroutine, run under -race by TestLyricsAreMatchedWheneverTheAudioArrives"

func TestFitLandsOnTheWordStarts(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	for _, attack := range []float64{0.005, 0.02, 0.05, 0.08, 0.12} {
		random := rand.New(rand.NewPCG(11, uint64(attack*1000)))
		starts := wordRhythm(random, 5, 175)
		found := listened(t, sung(random, starts, 180, attack))
		f := fitTogether(context.Background(), []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts)}, found, 0)[0]
		assert.True(t, f.sure(), "attack %.0f ms", attack*1000)
		assert.InDelta(t, 5, f.at(5), 0.035, "attack %.0f ms", attack*1000)
		assert.InDelta(t, 175, f.at(175), 0.035, "attack %.0f ms", attack*1000)
	}
}

// Every answer of a song lands on the recording, each by its own way there.
func TestFitTogetherLandsEveryAnswer(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	random := rand.New(rand.NewPCG(1, 2))
	starts := wordRhythm(random, 12, 170)
	faster := make([]float64, len(starts)) // timed against a slower recording
	for i, at := range starts {
		faster[i] = at * 1.012
	}
	otherCut := byWords(duxlyrics.LyricsPlus, later(starts, 40))
	otherCut.DurationMS = 240000
	tests := []struct {
		name    string
		answers []*duxlyrics.Result
	}{
		{"one of a cut that starts 40 s later beside one near", []*duxlyrics.Result{otherCut, byWords(duxlyrics.KuGou, later(starts, 0.4))}},
		{"one, early", []*duxlyrics.Result{byWords(duxlyrics.KuGou, later(starts, -0.9))}},
		{"one, timed against another speed", []*duxlyrics.Result{byWords(duxlyrics.KuGou, faster)}},
		{"two apart, one of them by its lines", []*duxlyrics.Result{byWords(duxlyrics.KuGou, later(starts, 1.3)), byLines(duxlyrics.LRCLIB, later(starts, -0.2))}},
		{"one far off beside two near", []*duxlyrics.Result{byWords(duxlyrics.LyricsPlus, later(starts, 7)), byWords(duxlyrics.KuGou, later(starts, 0.4)), byLines(duxlyrics.LRCLIB, starts)}},
		{"all off alike, as after a longer intro", []*duxlyrics.Result{byWords(duxlyrics.LyricsPlus, later(starts, -11)), byWords(duxlyrics.KuGou, later(starts, -11.3)), byLines(duxlyrics.LRCLIB, later(starts, -10.9))}},
		{"one drifting beside one steady", []*duxlyrics.Result{byWords(duxlyrics.LyricsPlus, faster), byWords(duxlyrics.KuGou, later(starts, 0.4))}},
	}
	// the guitar plays the same rhythm elsewhere: only the centre tells them apart
	found := listened(t, stereo(starts, later(starts, -1.4), 176))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, f := range fitTogether(context.Background(), tt.answers, found, 0) {
				assert.True(t, f.sure(), "answer %d: margin %.2f", i, f.Margin)
				own := startsOf(tt.answers[i])
				assert.InDelta(t, starts[0], f.at(own[0]), 0.1, "answer %d, start", i)
				last, every := len(own)-1, 1
				if len(own) < len(starts) {
					every = 5 // by lines of five words
				}
				assert.InDelta(t, starts[every*last], f.at(own[last]), 0.1, "answer %d, end", i)
			}
		})
	}
}

// Lyrics the recording doesn't hold are never sure to fit.
func TestFitIsNotSureOfTheWrongPlace(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	random := rand.New(rand.NewPCG(5, 6))
	starts := wordRhythm(random, 5, 170)
	noise := make([]float64, 9000)
	for i := range noise {
		noise[i] = random.Float64() - 0.5
	}
	hum := heard{noise, make([]float64, len(noise)/fitCoarse)}
	assert.False(t, fitTogether(context.Background(), []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts)}, hum, 0)[0].sure(), "noise")
	other := listened(t, stereo(wordRhythm(random, 5, 170), nil, 176))
	assert.False(t, fitTogether(context.Background(), []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts)}, other, 0)[0].sure(), "another song")
	few := []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts[:minRelated-1])}
	assert.Equal(t, []fitResult{{}}, fitTogether(context.Background(), few, other, 0), "too few words aren't measured")

	// Lines on a steady bar grid look alike at every whole bar. With a short
	// intro the lyrics don't know, any bar but the right one stays unsure.
	for seed := uint64(1); seed <= 6; seed++ {
		random := rand.New(rand.NewPCG(31, seed))
		var lines, voiced []float64
		for at := 20.0; at < 200; at += 2 {
			lines = append(lines, at+0.1*random.Float64()-0.05)
		}
		for at := 4.0; at < 20; at += 2 {
			voiced = append(voiced, at)
		}
		for _, at := range lines {
			voiced = append(voiced, at+0.3*random.Float64()-0.15)
		}
		f := fitTogether(context.Background(), []*duxlyrics.Result{byWords(duxlyrics.KuGou, lines)}, listened(t, stereo(voiced, nil, 210)), 0)[0]
		assert.True(t, !f.sure() || math.Abs(f.offAt(100)) < 0.15, "seed %d is sure of %.2f s", seed, f.offAt(100))
	}
}

// Two sources 4 s apart under a steady beat, where the attacks fit both: the
// one whose lines are where the vocals are loud is right.
func TestFitFollowsTheLoudParts(t *testing.T) {
	const seconds = 200
	rec := heard{make([]float64, seconds*FitRate/fitHop), make([]float64, seconds*10)}
	for i := 0; i < len(rec.attacks); i += 50 {
		rec.attacks[i] = 1
	}
	var starts []float64
	for _, verse := range []float64{20, 65, 130} {
		for at := verse; at < verse+25; at++ {
			starts = append(starts, at)
		}
		for i := int(verse+4) * 10; i < int(verse+29)*10; i++ {
			rec.level[i] = 1
		}
	}
	fits := fitTogether(context.Background(), []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts), byWords(duxlyrics.LRCLIB, later(starts, 4))}, rec, 0)
	assert.InDelta(t, 4, fits[0].offAt(100), 0.6)
	assert.InDelta(t, 0, fits[1].offAt(100), 0.6)
}

// A recording that lacks a verse in the middle fits the whole song's lyrics up
// to there, which is told apart from one that fits them all or fades early.
func TestFitSeesAMissingVerse(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	starts := wordRhythm(rand.New(rand.NewPCG(15, 16)), 5, 170)
	answers := []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts), byLines(duxlyrics.LRCLIB, later(starts, 0.4))}
	var cut []float64
	for _, at := range starts {
		switch {
		case at < 95:
			cut = append(cut, at)
		case at > 120:
			cut = append(cut, at-25)
		}
	}
	tests := []struct {
		name    string
		sung    []float64
		seconds float64
		whole   bool
	}{
		{"all of it", starts, 176, true},
		{"fades early", starts, 110, true},
		{"25 s missing", cut, 151, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fitTogether(context.Background(), answers, listened(t, stereo(tt.sung, nil, tt.seconds)), 0)[0]
			assert.InDelta(t, 40, f.at(40), 0.1, "it fits up to there")
			assert.Equal(t, tt.whole, f.whole())
			assert.Equal(t, tt.whole, f.sure())
		})
	}
}

// A source close to the recording only moves when all of the song asks for it.
func TestSmallMovesNeedTheWholeSong(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	starts := wordRhythm(rand.New(rand.NewPCG(17, 18)), 5, 170)
	half := slices.Clone(starts) // sung as timed up to the middle, 0.4 s later from there
	for i := range half {
		if half[i] > 60 {
			half[i] += 0.4
		}
	}
	answers := []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts)}
	all := fitTogether(context.Background(), answers, listened(t, stereo(later(starts, 0.4), nil, 176)), 0)[0]
	assert.True(t, all.Near)
	assert.Greater(t, all.Backed, nearSure)
	assert.InDelta(t, 0.4, all.move().offAt(80), 0.05)

	part := fitTogether(context.Background(), answers, listened(t, stereo(half, nil, 176)), 0)[0]
	assert.InDelta(t, 0.4, part.offAt(80), 0.05, "most of it is later")
	assert.Less(t, part.Backed, nearStay, "but not all")
	part.Gain = nearGain - 0.1
	assert.Equal(t, timing{}, part.move(), "for little it stays")
	part.Gain = nearGain
	assert.Equal(t, part.timing, part.move())
}

// How two answers sit against each other comes from the words they share,
// however they split them.
func TestRelationComesFromTheSharedWords(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 8))
	starts := wordRhythm(random, 12, 170)
	base := byWords(duxlyrics.BetterLyrics, starts)
	syllables := byWords(duxlyrics.KuGou, later(starts, 2))
	for i := range syllables.Synced {
		var split []duxlyrics.Word
		for _, w := range syllables.Synced[i].Words {
			split = append(split, duxlyrics.Word{Start: w.Start, Text: w.Text[:2]}, duxlyrics.Word{Start: w.Start + 0.05, Text: w.Text[2:]})
		}
		syllables.Synced[i].Words = split
	}
	chorus := func(r *duxlyrics.Result, every int) *duxlyrics.Result {
		for i := range r.Synced {
			if i%every == 0 {
				r.Synced[i].Text = "sing it again now"
				r.Synced[i].Words = nil
			}
		}
		return r
	}
	other := byWords(duxlyrics.KuGou, starts)
	for i := range other.Synced {
		for j := range other.Synced[i].Words {
			other.Synced[i].Words[j].Text = fmt.Sprintf("else%d ", 10*i+j)
		}
	}
	tests := []struct {
		name  string
		r     *duxlyrics.Result
		ok    bool
		shift float64
	}{
		{"syllables of the same words", syllables, true, 2},
		{"timed by its lines", byLines(duxlyrics.LRCLIB, later(starts, -3)), true, -3},
		{"a chorus in place of some lines", chorus(byLines(duxlyrics.LRCLIB, later(starts, 1)), 4), true, 1},
		{"another song", other, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, ok := relation(sungWords(base), sungWords(tt.r))
			require.Equal(t, tt.ok, ok)
			if ok {
				assert.InDelta(t, 20+tt.shift, got.at(20), 0.01)
				assert.InDelta(t, 160+tt.shift, got.at(160), 0.01)
				back := got.inverse()
				assert.InDelta(t, 160, back.at(got.at(160)), 1e-9)
			}
		})
	}
}

// Fits stored by an older way of measuring are measured again.
func TestFitsOfAnOlderVersionAreMeasuredAgain(t *testing.T) {
	s := quietService(t, t.TempDir(), func(string, any) {}, nil)
	starts := wordRhythm(rand.New(rand.NewPCG(3, 4)), 1, 40)
	audio := stereo(later(starts, 0.9), nil, 44)
	s.cfg.AudioTiming = func() bool { return true }
	s.cfg.AudioFile = func(context.Context, source.Ref) (string, bool) { return "/x", true }
	s.cfg.Decode = func(_ context.Context, _ string, read func(io.Reader) error) error {
		return read(bytes.NewReader(audio))
	}
	track := source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}
	answers := []*duxlyrics.Result{byWords(duxlyrics.KuGou, starts)}
	old := strings.Replace(fitName(track, answers, 0), fmt.Sprintf("v%d", fitVersion), fmt.Sprintf("v%d", fitVersion-1), 1)
	s.writeFit(old, []fitResult{{timing: timing{Shift: -7}, Measured: true, Margin: 9}})

	got := s.recording(context.Background(), track).fit(answers)
	require.Len(t, got, 1)
	assert.InDelta(t, 0.9, got[0].offAt(20), 0.035)
}

// timedFor says answers were timed for a version of the given length.
func timedFor(seconds int64, answers ...*duxlyrics.Result) []*duxlyrics.Result {
	for _, r := range answers {
		r.DurationMS = seconds * 1000
	}
	return answers
}

// A recording with a longer intro than the version every source timed is
// searched as far as the difference in length, as strictly as ever.
func TestFitSearchesAsFarAsTheRecordingIsLonger(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	random := rand.New(rand.NewPCG(41, 1))
	starts := wordRhythm(random, 1, 115)
	found := listened(t, stereo(later(starts, 31), nil, 152))
	f := fitTogether(context.Background(), timedFor(121, byWords(duxlyrics.KuGou, starts)), found, 0)[0]
	assert.True(t, f.sure() && f.whole(), "margin %.2f", f.Margin)
	assert.InDelta(t, 31, f.offAt(60), 0.05)

	others := timedFor(121, byWords(duxlyrics.KuGou, wordRhythm(random, 1, 115)))
	assert.False(t, fitTogether(context.Background(), others, found, 0)[0].sure(), "another song")
}

// Where the vocals don't single out a place, the part without music the player
// skips does, when it makes up what the recording is longer.
func TestFitTakesTheSkippedIntroAsTheShift(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	random := rand.New(rand.NewPCG(43, 1))
	starts := wordRhythm(random, 1, 115)
	// drums play their own rhythm over the voice
	drums := listened(t, stereo(wordRhythm(random, 1, 145), nil, 147))
	vocals := func(by float64) heard { return listened(t, stereo(later(starts, by), nil, 147)) }
	two := func(seconds int64) []*duxlyrics.Result {
		return timedFor(seconds, byWords(duxlyrics.KuGou, starts), byLines(duxlyrics.LRCLIB, starts))
	}
	tests := []struct {
		name       string
		answers    []*duxlyrics.Result
		rec        heard
		intro      float64
		sure       bool
		at, within float64
	}{
		{"the part makes up the difference", two(121), drums, 24, true, 24, 0.55},
		{"the vocals place it beside the part's end", two(121), vocals(24), 23.7, true, 24, 0.05},
		{"no part known", two(121), drums, 0, false, 0, 0},
		{"the part is too short to make it up", two(121), drums, 12, false, 0, 0},
		{"one source alone", two(121)[:1], drums, 24, false, 0, 0},
		{"sources of the recording's length", two(146), drums, 2, false, 0, 0},
		{"sources that report no length", two(0), drums, 24, false, 0, 0},
		{"a sure place within the usual reach stays", two(121), vocals(18), 24, true, 18, 0.05},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fitTogether(context.Background(), tt.answers, tt.rec, tt.intro)[0]
			require.Equal(t, tt.sure, f.sure(), "margin %.2f, shift %.2f", f.Margin, f.Shift)
			if tt.sure {
				assert.True(t, f.whole())
				assert.InDelta(t, tt.at, f.move().offAt(60), tt.within)
			}
		})
	}
}

// A fit measured before the skipped part was known is measured again with it.
func TestAKnownIntroMeasuresTheFitAgain(t *testing.T) {
	testenv.NotUnderRace(t, pureFit)
	s := quietService(t, t.TempDir(), func(string, any) {}, nil)
	random := rand.New(rand.NewPCG(47, 1))
	starts := wordRhythm(random, 1, 115)
	audio := stereo(wordRhythm(random, 1, 145), nil, 147)
	s.cfg.AudioTiming = func() bool { return true }
	s.cfg.AudioFile = func(context.Context, source.Ref) (string, bool) { return "/x", true }
	s.cfg.Decode = func(_ context.Context, _ string, read func(io.Reader) error) error {
		return read(bytes.NewReader(audio))
	}
	track := source.Track{Library: "yt", ID: "video", Title: "t", Artist: "a"}
	answers := timedFor(121, byWords(duxlyrics.KuGou, starts), byLines(duxlyrics.LRCLIB, starts))

	assert.False(t, s.recording(context.Background(), track).fit(answers)[0].sure())
	s.cfg.Intro = func(context.Context, source.Track) float64 { return 24 }
	assert.True(t, s.recording(context.Background(), track).fit(answers)[0].sure())
}
