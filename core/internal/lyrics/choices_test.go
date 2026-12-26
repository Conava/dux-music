package lyrics

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// spelled is a word-timed answer of 40 words, of which every split-th comes in
// two parts; 0 splits none.
func spelled(split int) *duxlyrics.Result {
	r := &duxlyrics.Result{Found: true, Source: duxlyrics.LyricsPlus}
	for i := range 40 {
		at := duxlyrics.Seconds(10 + i)
		words := []duxlyrics.Word{{Start: at, Text: "ah-"}, {Start: at + 0.1, Text: "word "}}
		if split > 0 && i%split == 0 {
			words = append(words, duxlyrics.Word{Start: at + 0.2, Text: "end"}, duxlyrics.Word{Start: at + 0.4, Text: "less"})
		}
		r.Synced = append(r.Synced, duxlyrics.Line{Start: at, Text: "x", Words: words})
	}
	return r
}

// The menu says what each source's timing is, what the automatic pick shows and
// what it did.
func TestAutoSaysWhatWasDone(t *testing.T) {
	plain := &duxlyrics.Result{Found: true, Lyrics: duxlyrics.Lyrics{Plain: "text"}}
	for want, res := range map[string][]*duxlyrics.Result{
		"plain":    {plain},
		"line":     {song(duxlyrics.LRCLIB, 0)},
		"word":     {spelled(0), spelled(30)}, // hyphens apart, or a stray split
		"syllable": {spelled(4)},              // many words in parts
	} {
		for _, r := range res {
			assert.Equal(t, want, timingOf(r))
		}
	}
	kugou, lrclib, better := duxlyrics.KuGou, duxlyrics.LRCLIB, duxlyrics.BetterLyrics
	kugouWords := func() *duxlyrics.Result {
		r := song(kugou, 0)
		for i := range r.Synced {
			r.Synced[i].Words = []duxlyrics.Word{{Start: r.Synced[i].Start, Text: "word "}}
		}
		return r
	}
	type fits = map[duxlyrics.Provider]fake
	auto := func(src duxlyrics.Provider, timing string, m Match, seconds float64, with ...string) Auto {
		if with == nil {
			with = []string{}
		}
		return Auto{Choice: Choice{Source: string(src), Name: providerNames[src], Timing: timing}, Match: m, Seconds: seconds, With: with}
	}
	tests := []struct {
		name           string
		results, loose []*duxlyrics.Result
		fits           fits // nil: no recording
		want           Auto
	}{
		{"matched with others", []*duxlyrics.Result{kugouWords(), song(lrclib, 0), song(better, 0)}, nil, fits{kugou: {5.7, 3}, lrclib: {0.1, 3}, better: {0.2, 3}},
			auto(kugou, "word", MatchSure, 5.7, "LRCLIB", "BetterLyrics")},
		{"unsure", []*duxlyrics.Result{kugouWords(), song(lrclib, 0)}, nil, fits{kugou: {5.7, 0.4}, lrclib: {0.1, 0.4}}, auto(kugou, "word", MatchUnsure, 0)},
		{"no audio", []*duxlyrics.Result{kugouWords()}, nil, nil, auto(kugou, "word", MatchNotMeasured, 0)},
		{"another version", nil, []*duxlyrics.Result{song(lrclib, 0)}, fits{lrclib: {0.1, 1.3}}, auto(lrclib, "plain", MatchOther, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var rec recording
			if tt.fits != nil {
				rec = fakeRecording{fits: tt.fits}
			}
			got := *autoOf(decide(allProviders(), tt.results, tt.loose, 170*time.Second, rec))
			assert.InDelta(t, tt.want.Seconds, got.Seconds, 1e-9)
			got.Seconds, got.measured = tt.want.Seconds, false
			assert.Equal(t, tt.want, got)
		})
	}
	file := song(duxlyrics.Sidecar, 0)
	assert.Equal(t, MatchFile, autoOf(decide(allProviders(), []*duxlyrics.Result{file}, nil, 0, fakeRecording{})).Match)
	assert.Nil(t, autoOf(decide(allProviders(), []*duxlyrics.Result{{}}, nil, 0, nil)))

	drifting := outcome{res: file, from: file, moved: timing{Shift: 1, Stretch: 0.01}}
	assert.True(t, autoOf(drifting).Stretched)
}

// A source chosen by hand shows as it sent its lyrics, whatever Automatic does
// with them, and only the user's own offset moves it.
func TestChosenLyricsAreRaw(t *testing.T) {
	t.Run("as sent", func(t *testing.T) {
		p := newPlayer(t, t.TempDir(), t.TempDir())
		p.track.Duration = 25 // the server's lyrics go on past its end
		p.here = true
		ref := p.track.Ref()
		p.play()
		require.NoError(t, p.Choose(context.Background(), ref, ServerSource))
		p.work.Wait()
		raw := byWords("", p.starts)
		res := p.last.Result
		require.Len(t, res.Synced, len(raw.Synced))
		assert.Equal(t, raw.Synced[len(raw.Synced)-1].Words, res.Synced[len(raw.Synced)-1].Words)

		list, err := p.Choices(context.Background(), ref)
		require.NoError(t, err)
		assert.Equal(t, "word", list.Choices[0].Timing)
		require.NotNil(t, list.Auto)

		_, err = p.SetOffset(-18, false)
		require.NoError(t, err)
		assert.InDelta(t, -18, p.offset(key(&p.track), p.last), 1e-9)
		auto := p.last
		auto.Chosen = false
		assert.Zero(t, p.offset(key(&p.track), auto), "Automatic may time the same lyrics otherwise")
	})
	// saved without its timing, it is completed when the track plays again
	t.Run("an older choice", func(t *testing.T) {
		p := newPlayer(t, t.TempDir(), t.TempDir())
		path := p.chosenPath(key(&p.track))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, `{"found":true,"source":%q,"plain":"text"}`, ServerSource), 0o600))
		p.play()
		assert.Equal(t, []string{"wrong", "early"}, p.timings(t), "the text, then the lyrics as sent")
		assert.True(t, p.last.Chosen)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var kept storedChoice
		require.NoError(t, json.Unmarshal(data, &kept))
		assert.True(t, kept.Raw)
		assert.NotEmpty(t, kept.Synced)
	})
}
