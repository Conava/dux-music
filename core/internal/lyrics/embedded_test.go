package lyrics

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// taggedLib is a local library whose files carry the same lyrics.
type taggedLib struct{ localLib }

func (taggedLib) FileLyrics(context.Context, string) (*duxlyrics.Lyrics, error) {
	return &duxlyrics.Lyrics{Plain: "from the file"}, nil
}

func taggedService(t *testing.T) (*Service, source.Track, string) {
	t.Helper()
	music := t.TempDir()
	s := newService(t, Config{CacheDir: t.TempDir(), ConfigDir: t.TempDir(), DataDir: t.TempDir(),
		Libraries: libs{"loc": taggedLib{localLib{music}}}, Publish: func(string, any) {}, HasSubscriber: func(string) bool { return false }})
	return s, source.Track{Library: "loc", ID: "a.flac", Title: "Song", Artist: "Band"}, music
}

// The lyrics in a file's tags are a source of their own, after a lyrics file
// beside the track and before every provider.
func TestEmbeddedLyricsStandAfterSidecarFiles(t *testing.T) {
	ts := testenv.NewSteps(t)
	ctx := context.Background()
	s, track, music := taggedService(t)
	// no provider is asked over the network, whatever the outcome
	was := Online
	Online = func() bool { return false }
	t.Cleanup(func() { Online = was })

	ts.Step("with no provider on they are the one choice")
	var list []Provider
	for _, p := range s.providers.get() {
		list = append(list, Provider{ID: p.ID})
	}
	saved := s.providers.get()
	_, err := s.providers.set(list)
	require.NoError(ts, err)
	results, _ := s.gather(ctx, s.client, track)
	assert.Equal(ts, []Choice{{Source: "embedded", Timing: "plain"}}, choicesOf(results, nil))
	_, err = s.providers.set(saved)
	require.NoError(ts, err)

	ts.Step("they go before every provider, a lyrics file beside the track first")
	got, err := s.Lookup(ctx, track)
	require.NoError(ts, err)
	assert.Equal(ts, EmbeddedSource, got.Source, "embedded lyrics go before every provider")
	assert.Equal(ts, "from the file", got.Plain)

	require.NoError(ts, os.WriteFile(filepath.Join(music, "a.lrc"), []byte("[00:01.00]beside"), 0o644))
	got, err = s.Lookup(ctx, track)
	require.NoError(ts, err)
	assert.Equal(ts, duxlyrics.Sidecar, got.Source, "a lyrics file beside the track goes first")

	ts.Step("the automatic pick takes them over timed online lyrics")
	online := &duxlyrics.Result{Found: true, Source: duxlyrics.LRCLIB, Lyrics: duxlyrics.Lyrics{Synced: []duxlyrics.Line{{Start: 1, Text: "online"}}}}
	file := &duxlyrics.Result{Found: true, Source: EmbeddedSource, Lyrics: duxlyrics.Lyrics{Plain: "from the file"}}
	o := decide(allProviders(), []*duxlyrics.Result{online, file}, nil, 0, nil)
	assert.Same(t, file, o.res, "today's rule for lyrics files: timed online lyrics don't win over plain ones of the file")
	assert.Equal(t, MatchFile, autoOf(o).Match)

	ts.Step("an earlier match to the audio gives way and is forgotten")
	s.writeFit(s.matchedName(track), matched{Result: online, Auto: &Auto{Match: MatchSure}})
	res, _ := s.settled(track, file, decision{key: key(&track), auto: autoOf(o)})
	assert.Same(ts, file, res, "an earlier match to the audio gives way")
	var kept matched
	assert.False(ts, s.readFit(s.matchedName(track), &kept), "and is forgotten")
}

func TestAnEarlierOnlineMatchIsNotShownBeforeTheFilesLyrics(t *testing.T) {
	ctx := context.Background()
	was := Online
	Online = func() bool { return false }
	t.Cleanup(func() { Online = was })
	var mu sync.Mutex
	var shown []string
	s := newService(t, Config{CacheDir: t.TempDir(), ConfigDir: t.TempDir(), DataDir: t.TempDir(),
		Libraries: libs{"loc": taggedLib{localLib{t.TempDir()}}}, HasSubscriber: func(string) bool { return true },
		AudioTiming: func() bool { return true },
		Publish: func(_ string, data any) {
			mu.Lock()
			defer mu.Unlock()
			if ev, ok := data.(Event); ok && ev.Result != nil {
				shown = append(shown, string(ev.Result.Source))
			}
		}})
	track := source.Track{Library: "loc", ID: "a.flac", Title: "Song", Artist: "Band"}
	old := &duxlyrics.Result{Found: true, Source: duxlyrics.LRCLIB, Lyrics: duxlyrics.Lyrics{Plain: "online"}}
	s.writeFit(s.matchedName(track), matched{Result: old, Auto: &Auto{Match: MatchSure}})

	got, err := s.Get(ctx, track.Ref())
	require.NoError(t, err)
	assert.Equal(t, EmbeddedSource, got.Source)

	s.writeFit(s.matchedName(track), matched{Result: old, Auto: &Auto{Match: MatchSure}})
	s.TrackChanged(&track)
	s.work.Wait()
	finishWork(t, s)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"embedded"}, slices.Compact(shown))
}
