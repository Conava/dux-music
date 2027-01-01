package lyrics

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// No provider is on in these tests, so nothing reaches the network; offline
// they'd skip the fake servers too.
func init() { Online = func() bool { return true } }

func TestMain(m *testing.M) { testenv.Main(m) }

type localLib struct{ dir string }

func (l localLib) Library() source.Library                             { return source.Library{ID: "loc", Name: "Music"} }
func (l localLib) Track(context.Context, string) (source.Track, error) { return source.Track{}, nil }
func (l localLib) StreamURL(_ context.Context, id string) (string, error) {
	return filepath.Join(l.dir, id), nil
}
func (l localLib) Close() error { return nil }

type serverLib struct{ localLib }

func (serverLib) Library() source.Library                         { return source.Library{ID: "srv", Name: "Navidrome"} }
func (serverLib) Ping(context.Context) (source.ServerInfo, error) { return source.ServerInfo{}, nil }
func (serverLib) StreamURL(context.Context, string) (string, error) {
	return "https://server/stream?t=secret", nil
}
func (serverLib) Lyrics(_ context.Context, id string) (*duxlyrics.Lyrics, error) {
	if id != "song" {
		return &duxlyrics.Lyrics{}, nil
	}
	return &duxlyrics.Lyrics{Synced: []duxlyrics.Line{{Start: 1, Text: "from the server"}}}, nil
}

type libs map[string]source.Source

func (l libs) Get(id string) (source.Source, error) { return l[id], nil }
func (l libs) Tracks(_ context.Context, refs []source.Ref) ([]source.Track, error) {
	return []source.Track{{Library: refs[0].Library, ID: refs[0].ID, Title: "t", Artist: "a"}}, nil
}

// Local tracks find their sidecar file, server tracks their server's lyrics,
// until the server row is turned off; no provider is on, so nothing touches the
// network.
func TestLookupUsesSidecarsAndTheServer(t *testing.T) {
	s := testenv.NewSteps(t)
	dir := t.TempDir()
	require.NoError(s, os.WriteFile(filepath.Join(dir, "song.flac"), nil, 0o644))
	require.NoError(s, os.WriteFile(filepath.Join(dir, "song.lrc"), []byte("[00:01.00]from the sidecar\n"), 0o644))
	svc := newService(t, Config{ConfigDir: dir, Libraries: libs{"loc": localLib{dir}, "srv": serverLib{}},
		Publish: func(string, any) {}, HasSubscriber: func(string) bool { return false }})
	turn := func(on string) {
		var list []Provider
		for _, p := range defaultProviders() {
			list = append(list, Provider{ID: p.ID, Enabled: p.ID == on})
		}
		_, err := svc.providers.set(list)
		require.NoError(s, err)
	}
	turn(ServerSource)
	finds := func(ref source.Ref, from duxlyrics.Provider, text string) {
		res, err := svc.Get(context.Background(), ref)
		require.NoError(s, err)
		assert.Equal(s, from, res.Source, ref.ID)
		require.NotEmpty(s, res.Synced)
		assert.Equal(s, text, res.Synced[0].Text)
		choices, err := svc.Choices(context.Background(), ref)
		require.NoError(s, err)
		require.Len(s, choices.Choices, 1, ref.ID)
		assert.Equal(s, string(from), choices.Choices[0].Source)
	}
	nothing := func(ref source.Ref) {
		res, err := svc.Get(context.Background(), ref)
		require.NoError(s, err)
		assert.Empty(s, res.Source, ref.ID)
		assert.False(s, res.Found, ref.ID)
	}

	s.Step("a local track shows its sidecar file, in the source menu too")
	finds(source.Ref{Library: "loc", ID: "song.flac"}, duxlyrics.Sidecar, "from the sidecar")

	s.Step("a server track shows its server's lyrics")
	finds(source.Ref{Library: "srv", ID: "song"}, ServerSource, "from the server")

	s.Step("a track the server has nothing for finds nothing")
	nothing(source.Ref{Library: "srv", ID: "other"})

	s.Step("with the server row off the server isn't used")
	turn("")
	// an empty cache, so the earlier answer doesn't stand in; the cleanup at start still uses the old one
	svc.work.Wait()
	svc.client = svc.newClient(t.TempDir())
	nothing(source.Ref{Library: "srv", ID: "song"})

	s.Step("offline, on a machine with only a loopback interface, the track's server is still asked")
	was := Online
	Online = func() bool { return false }
	s.Cleanup(func() { Online = was })
	var asked atomic.Int32
	quiet := quietService(s.T, s.TempDir(), func(string, any) {}, nil)
	quiet.cfg.Libraries = libs{"srv": countingLib{asked: &asked}}
	offlineTrack := source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}

	res, err := quiet.Lookup(context.Background(), offlineTrack)
	require.NoError(s, err)
	assert.True(s, res.Found)
	assert.Positive(s, asked.Load())

	asked.Store(0)
	quiet.client = quiet.newClient(s.TempDir())
	require.NotNil(s, quiet.Best(context.Background(), offlineTrack))
	assert.Positive(s, asked.Load())
}

func TestProviderSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), providersFile)
	s := openProviders(path)
	assert.Equal(t, defaultProviders(), s.get())

	_, err := s.set([]Provider{{ID: "nope"}})
	assert.Error(t, err)

	cli, err := providerParam([]any{"lrclib", "kugou"})
	require.NoError(t, err)
	_, err = s.set(cli)
	require.NoError(t, err)
	assert.Equal(t, []duxlyrics.Provider{duxlyrics.LRCLIB, duxlyrics.KuGou}, openProviders(path).enabled())

	// A saved file with an unknown id and a provider missing keeps working.
	require.NoError(t, os.WriteFile(path, []byte(`{"providers":[{"id":"gone","enabled":true},{"id":"kugou","enabled":true}]}`), 0o644))
	got := openProviders(path).get()
	assert.Equal(t, ServerSource, got[0].ID, "a file from before the server row gets it first")
	assert.True(t, got[0].Enabled)
	assert.Equal(t, "kugou", got[1].ID)
	assert.Len(t, got, len(defaultProviders()))
}

// Lyrics are looked up while someone watches or for a downloaded track, once
// per track, and with lyrics off nothing is asked.
func TestLyricsAreLookedUpOnlyWhenWanted(t *testing.T) {
	s := testenv.NewSteps(t)
	on, watching := true, false
	var got published
	var asked atomic.Int32
	svc := quietService(t, t.TempDir(), got.add, &on)
	svc.cfg.Libraries = libs{"srv": countingLib{asked: &asked}}
	svc.cfg.HasSubscriber = func(string) bool { return watching }
	track := source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}

	s.Step("nobody watches, nobody is asked")
	svc.TrackChanged(&track)
	svc.work.Wait()
	assert.Empty(s, got.all())
	assert.Zero(s, asked.Load())

	s.Step("a window opening gets the playing track's lyrics")
	watching = true
	svc.Subscribed()
	svc.work.Wait()
	require.Equal(s, []string{"loading", "ready"}, got.all())
	svc.Subscribed()
	svc.work.Wait()
	assert.Equal(s, []string{"loading", "ready", "ready"}, got.all(), "a second window gets the result without a new lookup")
	assert.EqualValues(s, 1, asked.Load())

	s.Step("with lyrics off nothing is asked, also for a download")
	on, watching = false, false
	svc.SettingsChanged()
	other := source.Track{Library: "srv", ID: "other", Title: "o", Artist: "a"}
	before := len(got.all())
	watching = true
	svc.TrackChanged(&other)
	assert.Equal(s, []string{"idle"}, got.all()[before:])
	_, err := svc.Get(context.Background(), track.Ref())
	require.ErrorIs(s, err, errOff)
	asked.Store(0)
	svc.client = svc.newClient(t.TempDir())
	svc.Stored(context.Background(), track)
	assert.Zero(s, asked.Load())

	s.Step("lyrics turned on show the playing track's at once")
	on = true
	before = len(got.all())
	svc.SettingsChanged()
	require.Greater(s, len(got.all()), before)
	assert.Equal(s, "loading", got.all()[before])
	svc.work.Wait()

	s.Step("turned on while nothing watches, they show when the view opens again")
	on = false
	svc.SettingsChanged()
	watching = false
	on = true
	svc.SettingsChanged()
	before = len(got.all())
	watching = true
	svc.Subscribed()
	require.Greater(s, len(got.all()), before)
	assert.Equal(s, "loading", got.all()[before])
	svc.work.Wait()

	s.Step("a downloaded track's lyrics are looked up while nobody watches")
	watching = false
	asked.Store(0)
	svc.client = svc.newClient(t.TempDir())
	svc.Stored(context.Background(), track)
	assert.NotZero(s, asked.Load())
}

// Synced beats plain whoever sends it; between equals the order decides.
func TestPickPrefersSyncOverOrder(t *testing.T) {
	plain := func(src duxlyrics.Provider) answer {
		return answer{res: &duxlyrics.Result{Found: true, Source: src, Lyrics: duxlyrics.Lyrics{Plain: "p"}}}
	}
	synced := func(src duxlyrics.Provider) answer {
		a := plain(src)
		a.res.Synced = []duxlyrics.Line{{Start: 1, Text: "s"}}
		return a
	}
	none := answer{res: &duxlyrics.Result{}}
	failed := answer{err: errors.New("down")}
	serverFirst := []duxlyrics.Provider{ServerSource, duxlyrics.LRCLIB}
	serverLast := []duxlyrics.Provider{duxlyrics.LRCLIB, ServerSource}
	tests := []struct {
		name      string
		order     []duxlyrics.Provider
		srv, prov answer
		want      duxlyrics.Provider
		synced    bool
	}{
		{"server plain loses to provider synced", serverFirst, plain(ServerSource), synced(duxlyrics.LRCLIB), duxlyrics.LRCLIB, true},
		{"server synced beats provider plain", serverLast, synced(ServerSource), plain(duxlyrics.LRCLIB), ServerSource, true},
		{"equal: server first", serverFirst, plain(ServerSource), plain(duxlyrics.LRCLIB), ServerSource, false},
		{"equal: server last", serverLast, synced(ServerSource), synced(duxlyrics.LRCLIB), duxlyrics.LRCLIB, true},
		{"sidecar beats an equal server", serverFirst, synced(ServerSource), synced(duxlyrics.Sidecar), duxlyrics.Sidecar, true},
		{"server plain when providers have nothing", serverFirst, plain(ServerSource), none, ServerSource, false},
		{"server plain when providers fail", serverFirst, plain(ServerSource), failed, ServerSource, false},
		{"provider when the server fails", serverFirst, failed, plain(duxlyrics.LRCLIB), duxlyrics.LRCLIB, false},
	}
	for _, tt := range tests {
		res, err := pick(tt.order, tt.srv, tt.prov)
		require.NoError(t, err, tt.name)
		assert.Equal(t, tt.want, res.Source, tt.name)
		assert.Equal(t, tt.synced, len(res.Synced) > 0, tt.name)
	}
}

// Where the audio doesn't decide, nothing moves, and a source that reports the
// track's length is trusted over a better timed one that says otherwise.
func TestTrustedGoesByTheReportedLength(t *testing.T) {
	random := rand.New(rand.NewPCG(4, 4))
	starts := wordRhythm(random, 5, 165)
	lasting := func(r *duxlyrics.Result, seconds int64) *duxlyrics.Result {
		r.DurationMS = seconds * 1000
		return r
	}
	kugou, lrclib, better := duxlyrics.KuGou, duxlyrics.LRCLIB, duxlyrics.BetterLyrics
	tests := []struct {
		name    string
		results []*duxlyrics.Result
		want    duxlyrics.Provider
	}{
		{"word timing of another length that says otherwise", []*duxlyrics.Result{lasting(byWords(kugou, later(starts, 4.5)), 175), lasting(byLines(lrclib, starts), 170)}, lrclib},
		{"of an unknown length", []*duxlyrics.Result{byWords(kugou, later(starts, -3)), lasting(byLines(lrclib, starts), 171)}, lrclib},
		{"another length but the same timing", []*duxlyrics.Result{lasting(byWords(kugou, later(starts, 0.6)), 175), lasting(byLines(lrclib, starts), 170)}, kugou},
		{"both of the track's length", []*duxlyrics.Result{lasting(byWords(kugou, later(starts, 4.5)), 170), lasting(byLines(better, starts), 170)}, kugou},
		{"none of it", []*duxlyrics.Result{lasting(byWords(kugou, later(starts, 4.5)), 175), lasting(byLines(better, starts), 180)}, kugou},
		{"a lyrics file", []*duxlyrics.Result{lasting(byLines(duxlyrics.Sidecar, later(starts, 9)), 0), lasting(byLines(lrclib, starts), 170)}, duxlyrics.Sidecar},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, rec := range []recording{nil, fakeRecording{}} {
				o := decide(allProviders(), tt.results, nil, 170*time.Second, rec)
				assert.Equal(t, tt.want, o.from.Source)
				assert.Same(t, o.from, o.res, "shown as its source times it")
			}
		})
	}
}

func newService(t *testing.T, cfg Config) *Service {
	t.Helper()
	cfg.CacheDir = t.TempDir()
	s := New(context.Background(), cfg)
	finishWork(t, s)
	return s
}

// finishWork lets the service's lookups end before the test's temp folders
// go, or one would write into them during their removal. They finish rather
// than being cancelled, and without Close's time limit: dux-go goes on with a
// cancelled lookup and writes its cache entry later.
func finishWork(t *testing.T, s *Service) {
	t.Cleanup(func() {
		s.work.Wait()
		s.Close()
	})
}

// published keeps the states a service sent, from whichever goroutine.
type published struct {
	mu     sync.Mutex
	states []string
}

func (p *published) add(_ string, data any) {
	if ev, ok := data.(Event); ok {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.states = append(p.states, ev.State)
	}
}

func (p *published) all() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.states)
}

func quietService(t *testing.T, dir string, publish func(string, any), on *bool) *Service {
	t.Helper()
	work := lifecycle.New()
	s := &Service{baseCtx: work.Context(), work: work, providers: openProviders(filepath.Join(dir, providersFile)), cfg: Config{
		CacheDir: t.TempDir(), DataDir: dir, Libraries: libs{"srv": serverLib{}}, Publish: publish,
		HasSubscriber: func(string) bool { return true },
		Enabled:       func() bool { return on == nil || *on }}}
	finishWork(t, s)
	s.client = s.newClient(s.cacheDir())
	s.wasOn = s.enabled()
	var off []Provider
	for _, p := range defaultProviders() {
		off = append(off, Provider{ID: p.ID, Enabled: p.ID == ServerSource})
	}
	_, err := s.providers.set(off)
	require.NoError(t, err)
	return s
}

// A prefetched result shows at once, and its entries reach the cache only
// when the track plays; one that never plays leaves nothing.
func TestPrefetchedLyrics(t *testing.T) {
	dir := t.TempDir()
	var states []string
	s := quietService(t, dir, func(_ string, data any) {
		if ev, ok := data.(Event); ok {
			states = append(states, ev.State)
		}
	}, nil)
	stage := func(name string) string {
		d := filepath.Join(s.aheadDir(), name)
		require.NoError(t, os.MkdirAll(filepath.Join(d, "ab"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(d, "ab", name+".json"), []byte("{}"), 0o644))
		return d
	}
	next := &source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}
	played := stage("played")
	s.remember(warmed{key: key(next), res: &duxlyrics.Result{Found: true, Source: ServerSource}, dir: played})
	s.TrackChanged(next)
	assert.Equal(t, []string{"ready"}, states)
	assert.FileExists(t, filepath.Join(s.cacheDir(), "ab", "played.json"))
	assert.NoDirExists(t, played)

	skipped := stage("skipped")
	s.remember(warmed{key: "skipped", res: &duxlyrics.Result{}, dir: skipped})
	for i := range maxWarmed {
		s.remember(warmed{key: string(rune('a' + i)), res: &duxlyrics.Result{}})
	}
	assert.NoDirExists(t, skipped)
	assert.NoFileExists(t, filepath.Join(s.cacheDir(), "ab", "skipped.json"))
}

// A picked source stays with its track across restarts, without asking
// anyone, until the user goes back to automatic.
func TestChosenLyricsStayWithTheTrack(t *testing.T) {
	dir := t.TempDir()
	var last Event
	s := quietService(t, dir, func(_ string, data any) {
		if ev, ok := data.(Event); ok {
			last = ev
		}
	}, nil)
	ref := source.Ref{Library: "srv", ID: "song"}
	choices, err := s.Choices(context.Background(), ref)
	require.NoError(t, err)
	require.Len(t, choices.Choices, 1)
	assert.Equal(t, "line", choices.Choices[0].Timing)
	data, err := json.Marshal(choices)
	require.NoError(t, err)
	assert.JSONEq(t, `{"choices":[{"source":"server","name":"Navidrome","timing":"line"}],
		"auto":{"source":"server","name":"Navidrome","timing":"line","match":"not-measured","seconds":0,"stretched":false,"with":[]}}`, string(data))
	require.Error(t, s.Choose(context.Background(), ref, "kugou"), "a source without lyrics can't be picked")
	require.NoError(t, s.Choose(context.Background(), ref, choices.Choices[0].Source))

	again := quietService(t, dir, func(_ string, data any) {
		if ev, ok := data.(Event); ok {
			last = ev
		}
	}, nil)
	again.TrackChanged(&source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"})
	require.True(t, last.Chosen)
	assert.Equal(t, "from the server", last.Result.Synced[0].Text)

	require.NoError(t, again.Choose(context.Background(), ref, ""))
	assert.False(t, again.isChosen(key(&source.Track{Library: "srv", ID: "song"})))
}

// flakyLib's server fails once fail is set.
type flakyLib struct {
	countingLib
	fail *atomic.Bool
}

func (f flakyLib) Lyrics(ctx context.Context, id string) (*duxlyrics.Lyrics, error) {
	if f.fail.Load() {
		f.asked.Add(1)
		return nil, errors.New("rate limited")
	}
	return f.countingLib.Lyrics(ctx, id)
}

// The menu lists what the last automatic pick weighed, without asking
// anyone; a track without one, as a hand-picked one, asks the sources.
func TestChoicesListTheLastDecision(t *testing.T) {
	track := source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}
	ref := track.Ref()
	tests := []struct {
		name   string
		decide bool
		chosen bool
		asks   bool
	}{
		{"after a decision, a failing source changes nothing", true, false, false},
		{"no decision yet: asks and decides", false, false, true},
		{"hand-picked, never decided", false, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked atomic.Int32
			var fail atomic.Bool
			s := quietService(t, t.TempDir(), func(string, any) {}, nil)
			s.cfg.Libraries = libs{"srv": flakyLib{countingLib{asked: &asked}, &fail}}
			if tt.decide {
				require.NotNil(t, s.Best(context.Background(), track))
				fail.Store(true)
			}
			if tt.chosen {
				require.NoError(t, s.Choose(context.Background(), ref, ServerSource))
				s.decided = nil
			}
			// an empty cache, so a lookup would reach the server
			s.client = s.newClient(t.TempDir())
			asked.Store(0)
			choices, err := s.Choices(context.Background(), ref)
			require.NoError(t, err)
			require.Len(t, choices.Choices, 1)
			assert.Equal(t, Choice{Source: ServerSource, Name: "Navidrome", Timing: "line"}, choices.Choices[0])
			require.NotNil(t, choices.Auto, "what Automatic would do, also with a source chosen")
			assert.Equal(t, MatchNotMeasured, choices.Auto.Match)
			assert.Equal(t, tt.asks, asked.Load() > 0, "asked the server")
			asked.Store(0)
			_, err = s.Choices(context.Background(), ref)
			require.NoError(t, err)
			assert.Zero(t, asked.Load(), "a second open asks nobody")
		})
	}
}

// stereo is a song in raw floats: centre bursts where the vocals sing, and a
// hard-panned guitar playing a pattern of its own.
func stereo(sung, guitar []float64, seconds float64) []byte {
	out := make([]byte, 0, int(seconds*FitRate)*8)
	burst := func(at []float64, t float64) float64 {
		for _, start := range at {
			if t >= start && t < start+0.15 {
				return 0.4 * math.Sin(2*math.Pi*800*t)
			}
		}
		return 0
	}
	for i := range int(seconds * FitRate) {
		t := float64(i) / FitRate
		centre := burst(sung, t)
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(centre+8*burst(guitar, t))))
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(centre)))
	}
	return out
}

// A track is decoded once and its fits are remembered; a lyrics file of the
// user's own is left alone, and with the setting off nothing is measured.
func TestAudioFitIsRemembered(t *testing.T) {
	s := quietService(t, t.TempDir(), func(string, any) {}, nil)
	random := rand.New(rand.NewPCG(3, 4))
	words := wordRhythm(random, 1, 40)
	decodes := 0
	on := true
	s.cfg.AudioTiming = func() bool { return on }
	s.cfg.AudioFile = func(context.Context, source.Ref) (string, bool) { return "/x", true }
	s.cfg.Decode = func(_ context.Context, _ string, read func(io.Reader) error) error {
		decodes++
		return read(bytes.NewReader(stereo(later(words, 0.9), nil, 44)))
	}
	track := source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}
	res := byWords(duxlyrics.KuGou, words)
	fitted := func(r *duxlyrics.Result) float64 {
		got := decide(allProviders(), []*duxlyrics.Result{r}, nil, 0, s.recording(context.Background(), track)).res
		return float64(got.Synced[0].Start - r.Synced[0].Start)
	}
	assert.InDelta(t, 0.9, fitted(res), 0.035)
	assert.InDelta(t, 0.9, fitted(res), 0.035)
	assert.Equal(t, 1, decodes, "a track is decoded once")

	assert.InDelta(t, 0.4, fitted(byWords(duxlyrics.KuGou, later(words, 0.5))), 0.035, "other timing of the same source")
	assert.Equal(t, 2, decodes, "is measured anew")

	assert.Zero(t, fitted(byWords(duxlyrics.Sidecar, words)))
	on = false
	assert.Nil(t, s.recording(context.Background(), track), "off in settings")
}

func allProviders() []duxlyrics.Provider {
	var out []duxlyrics.Provider
	for _, p := range defaultProviders() {
		out = append(out, duxlyrics.Provider(p.ID))
	}
	return out
}

// fakeRecording fits each source by its shift, as clearly as its margin says.
type fakeRecording struct {
	fits map[duxlyrics.Provider]fake
}

// fake is a fit, one that holds for the whole song from a margin of 2 on.
type fake struct{ shift, margin float64 }

func (f fakeRecording) fit(answers []*duxlyrics.Result) []fitResult {
	out := make([]fitResult, len(answers))
	for i, r := range answers {
		if known, ok := f.fits[r.Source]; ok && tier(answer{res: r}) >= 1 {
			out[i] = fitResult{timing: timing{Shift: known.shift}, Measured: true, Margin: known.margin, Against: 2 - known.margin}
		}
	}
	return out
}

// Other providers are never asked with the album, and a song only found without its length or
// in the cache entries stored with the album is still found.
func TestFindRetriesWithoutLengthAndAlbum(t *testing.T) {
	synced := func(text string) *duxlyrics.Lyrics {
		return &duxlyrics.Lyrics{Synced: []duxlyrics.Line{{Start: 1, Text: text}}}
	}
	none := &duxlyrics.Lyrics{}
	byLength := func(with, without *duxlyrics.Lyrics, err error) func(duxlyrics.Request) (*duxlyrics.Lyrics, error) {
		return func(r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
			if r.Duration > 0 {
				return with, err
			}
			return without, nil
		}
	}
	tests := []struct {
		name   string
		answer func(duxlyrics.Request) (*duxlyrics.Lyrics, error)
		cached bool   // the provider answered a lookup with the album once
		want   string // the synced line shown, "" for none, then "+" and a loose answer's
		first  bool   // the first show, which takes the first synced answer
	}{
		{"found with the length", byLength(synced("with"), none, nil), false, "with", false},
		{"found only without the length: loose", byLength(none, synced("without"), nil), false, "+without", false},
		{"the first show asks without the length too, and keeps it loose", byLength(none, synced("without"), nil), false, "+without", true},
		{"synced without the length beats plain with it: loose", byLength(&duxlyrics.Lyrics{Plain: "plain"}, synced("without"), nil), false, "+without", false},
		{"synced with the length beats other lyrics without it", byLength(synced("with"), synced("without"), nil), false, "with", false},
		{"word timing without the length comes beside line timing with it", byLength(synced("with"), &duxlyrics.Lyrics{Synced: []duxlyrics.Line{{Start: 1, Text: "words", Words: []duxlyrics.Word{{Start: 1, Text: "words"}}}}}, nil), false, "with+words", false},
		{"the first show takes line timing with the length", byLength(synced("with"), &duxlyrics.Lyrics{Synced: []duxlyrics.Line{{Start: 1, Text: "words", Words: []duxlyrics.Word{{Start: 1, Text: "words"}}}}}, nil), false, "with", true},
		{"a failed lookup isn't asked again without the length", byLength(nil, synced("without"), errors.New("offline")), false, "", false},
		{"cached with the album", func(r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
			if r.Album != "" {
				return synced("album"), nil
			}
			return none, nil
		}, true, "album", false},
		{"nowhere", byLength(none, none, nil), false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var albums atomic.Int32
			client := duxlyrics.New(duxlyrics.Options{CacheDir: t.TempDir(), Resolve: func(duxlyrics.Provider) (duxlyrics.Source, bool) {
				return duxlyrics.Source{Fetch: func(_ context.Context, r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
					if r.Album != "" {
						albums.Add(1)
					}
					return tt.answer(r)
				}}, true
			}})
			s := quietService(t, t.TempDir(), func(string, any) {}, nil)
			track := source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a", Album: "Single", Duration: 236}
			req, _ := s.request(context.Background(), track, nil)
			req.Providers = []duxlyrics.Provider{"fake"}
			if tt.cached {
				old := req
				old.Album = track.Album
				_, err := client.Lookup(context.Background(), old)
				require.NoError(t, err)
				albums.Store(0)
			}
			got := ""
			res, loose, err := find(context.Background(), client, req, track.Album, !tt.first)
			if err == nil && res.Found && len(res.Synced) > 0 {
				got = res.Synced[0].Text
			}
			if loose != nil {
				got += "+" + loose.Synced[0].Text
			}
			assert.Equal(t, tt.want, got)
			assert.Zero(t, albums.Load(), "no other provider is asked with the album")
		})
	}
}

// A provider that only finds some songs by their album is asked again with it,
// and only then.
func TestFindAsksAgainWithTheAlbum(t *testing.T) {
	was := albumProvider
	albumProvider = "picky"
	t.Cleanup(func() { albumProvider = was })

	line := func(text string, length int64) *duxlyrics.Lyrics {
		return &duxlyrics.Lyrics{DurationMS: length, Synced: []duxlyrics.Line{{Start: 1, Text: text}}}
	}
	none := &duxlyrics.Lyrics{}
	// by tells the answers with the album, without it, and without the length
	by := func(album, plain, short *duxlyrics.Lyrics) func(duxlyrics.Request) (*duxlyrics.Lyrics, error) {
		return func(r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
			switch {
			case r.Album != "":
				return album, nil
			case r.Duration > 0:
				return plain, nil
			}
			return short, nil
		}
	}
	picky, other := duxlyrics.Provider("picky"), duxlyrics.Provider("other")
	tests := []struct {
		name      string
		providers []duxlyrics.Provider
		album     string
		picky     func(duxlyrics.Request) (*duxlyrics.Lyrics, error)
		other     *duxlyrics.Lyrics
		words     bool
		want      string // the synced line shown, then "+" and a loose answer's
		asked     int32  // lookups with the album
	}{
		{"nothing without it", []duxlyrics.Provider{picky}, "Record", by(line("album", 0), none, none), none, true, "album", 1},
		{"found without it", []duxlyrics.Provider{picky}, "Record", by(line("album", 0), line("plain", 0), none), none, true, "plain", 0},
		{"with it beats a loose answer without the length", []duxlyrics.Provider{picky}, "Record", by(line("album", 0), none, line("short", 0)), none, true, "album", 1},
		{"another version without it", []duxlyrics.Provider{picky}, "Record", by(line("album", 0), line("live", 300000), none), none, true, "album", 1},
		{"another version with it stays rejected", []duxlyrics.Provider{picky}, "Record", by(line("live", 300000), none, none), none, true, "+live", 1},
		{"nothing with it either, so without the length", []duxlyrics.Provider{picky}, "Record", by(none, none, line("short", 0)), none, true, "+short", 1},
		{"a track without an album", []duxlyrics.Provider{picky}, "", by(line("album", 0), none, none), none, true, "", 0},
		{"the provider is off", []duxlyrics.Provider{other}, "Record", by(line("album", 0), none, none), none, true, "", 0},
		{"the first show has another provider's lyrics", []duxlyrics.Provider{picky, other}, "Record", by(line("album", 0), none, none), line("other", 0), false, "other", 0},
		{"the first show has none from anyone", []duxlyrics.Provider{picky, other}, "Record", by(line("album", 0), none, none), none, false, "album", 1},
		{"a failed lookup", []duxlyrics.Provider{picky}, "Record", func(r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
			if r.Album != "" {
				return line("album", 0), nil
			}
			return nil, errors.New("offline")
		}, none, true, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked, others atomic.Int32
			client := duxlyrics.New(duxlyrics.Options{CacheDir: t.TempDir(), Resolve: func(id duxlyrics.Provider) (duxlyrics.Source, bool) {
				return duxlyrics.Source{Fetch: func(_ context.Context, r duxlyrics.Request) (*duxlyrics.Lyrics, error) {
					if id == other {
						if r.Album != "" {
							others.Add(1)
						}
						return tt.other, nil
					}
					if r.Album != "" {
						asked.Add(1)
					}
					return tt.picky(r)
				}}, true
			}})
			req := duxlyrics.Request{Title: "t", Artist: "a", Duration: 194 * time.Second, Providers: tt.providers}
			res, loose, err := find(context.Background(), client, req, tt.album, tt.words)
			got := ""
			if err == nil && res.Found && len(res.Synced) > 0 {
				got = res.Synced[0].Text
			}
			if loose != nil {
				got += "+" + loose.Synced[0].Text
			}
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.asked, asked.Load(), "lookups with the album")
			assert.Zero(t, others.Load(), "no other provider is asked with the album")
		})
	}
}

type countingLib struct {
	serverLib
	asked *atomic.Int32
}

func (c countingLib) Lyrics(ctx context.Context, id string) (*duxlyrics.Lyrics, error) {
	c.asked.Add(1)
	return c.serverLib.Lyrics(ctx, id)
}

// What is left on disk goes by age, except what a track on this device needs.
func TestAgedAndUnusedFilesGoButKeptLyricsStay(t *testing.T) {
	s := testenv.NewSteps(t)
	on := true
	svc := quietService(t, t.TempDir(), func(string, any) {}, &on)
	track := source.Track{Library: "srv", ID: "1", Title: "t", Artist: "a"}
	longAgo := time.Now().Add(-fitMaxAge - time.Hour)

	s.Step("old measured shifts are pruned, fresh ones stay")
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "old"), filepath.Join(dir, "fresh")
	require.NoError(s, os.WriteFile(old, []byte("{}"), 0o600))
	require.NoError(s, os.WriteFile(fresh, []byte("{}"), 0o600))
	require.NoError(s, os.Chtimes(old, longAgo, longAgo))
	pruneFits(dir)
	assert.NoFileExists(s, old)
	assert.FileExists(s, fresh)

	s.Step("a kept track's cached lyrics are touched, so the age prune spares them")
	entry := writeEntry(t, svc, track)
	svc.keep(context.Background(), track)
	// The prune left the old link behind and a refetch wrote a new, old-looking file.
	require.NoError(s, os.Remove(entry))
	require.NoError(s, os.WriteFile(entry, []byte("{}"), 0o600))
	require.NoError(s, os.Chtimes(entry, longAgo, longAgo))
	svc.refreshKept()
	info, err := os.Stat(entry)
	require.NoError(s, err)
	assert.WithinDuration(s, time.Now(), info.ModTime(), time.Minute)
	folders := func() int { e, _ := os.ReadDir(svc.keptDir()); return len(e) }
	assert.Equal(s, 1, folders())

	s.Step("turning lyrics off leaves no kept folder")
	on = false
	svc.refreshKept()
	assert.Equal(s, 0, folders())

	s.Step("a copy that can't be looked up keeps its folder")
	on = true
	writeEntry(t, svc, track)
	svc.keep(context.Background(), track)
	known := false
	svc.cfg.HasCopy = func(context.Context, source.Ref) (bool, bool) { return false, known }
	svc.refreshKept()
	assert.Equal(s, 1, folders())

	s.Step("a track no longer on this device leaves none")
	known = true
	svc.refreshKept()
	assert.Equal(s, 0, folders())
}

// writeEntry puts an entry in the cache where the track's server answer goes.
func writeEntry(t *testing.T, s *Service, track source.Track) string {
	t.Helper()
	req, serverID := s.request(context.Background(), track, s.providers.enabled())
	req.Providers = []duxlyrics.Provider{serverID}
	path := filepath.Join(s.cacheDir(), cacheEntry(serverID, req))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	return path
}

// A timing offset set or moved per track stays across restarts and moves whatever
// is shown: a picked source as well as a fitted result.
func TestTimingOffset(t *testing.T) {
	type step struct {
		v        float64
		relative bool
	}
	by := func(v float64) step { return step{v, true} }
	to := func(v float64) step { return step{v, false} }
	tests := []struct {
		name   string
		fitted bool   // the shown result is a fitted one at 1.9 s, else the server's pick at 1 s
		file   string // what the offset file holds before
		steps  []step
		want   float64
	}{
		{name: "later twice adds up", steps: []step{by(0.5), by(0.5)}, want: 1},
		{name: "earlier", steps: []step{by(-0.5)}, want: -0.5},
		{name: "earlier than the song starts stops at 0", steps: []step{by(-1.5)}, want: -1.5},
		{name: "back from below 0 keeps the timing", steps: []step{by(-1.5), by(1)}, want: -0.5},
		{name: "after a fit", fitted: true, steps: []step{by(0.5)}, want: 0.5},
		{name: "rounds to the step", steps: []step{by(0.3)}, want: 0.5},
		{name: "clamped", steps: []step{by(100), by(1)}, want: 20},
		{name: "set", steps: []step{by(1), to(-2)}, want: -2},
		{name: "set rounds to the step", steps: []step{to(3.3)}, want: 3.5},
		{name: "set clamped", steps: []step{to(-45)}, want: -20},
		{name: "set to zero resets", steps: []step{by(1.5), to(0)}, want: 0},
		{name: "moving by zero keeps it", steps: []step{by(1.5), by(0)}, want: 1.5},
		{name: "a file out of range is clamped", file: "1000", want: 20},
		{name: "a corrupt file is replaced", file: "{nope", steps: []step{by(-1)}, want: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			track := &source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}
			var last Event
			start := func(s *Service) {
				t.Helper()
				if tt.fitted {
					s.remember(warmed{key: key(track), res: &duxlyrics.Result{Found: true, Source: duxlyrics.KuGou,
						Lyrics: duxlyrics.Lyrics{Synced: []duxlyrics.Line{{Start: 1.9, Text: "x"}}}}})
				}
				s.TrackChanged(track)
				require.Equal(t, "ready", last.State)
			}
			s := quietService(t, dir, func(_ string, d any) { last = d.(Event) }, nil)
			if !tt.fitted {
				require.NoError(t, s.Choose(context.Background(), track.Ref(), ServerSource))
			}
			if tt.file != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(s.offsetPath(key(track))), 0o700))
				require.NoError(t, os.WriteFile(s.offsetPath(key(track)), []byte(tt.file), 0o600))
			}
			start(s)
			base := 1.0
			if tt.fitted {
				base = 1.9
			}
			for _, st := range tt.steps {
				_, err := s.SetOffset(st.v, st.relative)
				require.NoError(t, err)
			}
			assert.InDelta(t, tt.want, last.Offset, 1e-9, "the playing song follows at once")
			assert.InDelta(t, max(0, base+tt.want), float64(last.Result.Synced[0].Start), 1e-9)

			last = Event{}
			s.Subscribed()
			require.Equal(t, "ready", last.State, "a window opening mid-song")
			assert.InDelta(t, tt.want, last.Offset, 1e-9, "a window opening mid-song")
			assert.InDelta(t, max(0, base+tt.want), float64(last.Result.Synced[0].Start), 1e-9, "a window opening mid-song")

			again := quietService(t, dir, func(_ string, d any) { last = d.(Event) }, nil)
			start(again)
			assert.InDelta(t, tt.want, last.Offset, 1e-9, "kept across a restart")
			assert.InDelta(t, max(0, base+tt.want), float64(last.Result.Synced[0].Start), 1e-9)
			if tt.want == 0 && len(tt.steps) > 0 {
				assert.NoFileExists(t, s.offsetPath(key(track)))
			}
		})
	}
}

// An offset belongs to the lyrics it was tuned against: it shows 0 once the
// shown source or timing changes, and an older bare number belongs to what
// shows first.
func TestTimingOffsetFollowsSource(t *testing.T) {
	const server, kugou, words = "server", "kugou", "server words"
	tests := []struct {
		name  string
		file  string  // what the offset file holds before
		first string  // what shows when the offset is set
		set   float64 // moved by this much, when not 0
		live  bool    // the source is picked by hand while playing, else after a restart
		then  string  // what shows afterwards
		want  float64
	}{
		{name: "kept for its own source", first: kugou, set: 1, then: kugou, want: 1},
		{name: "dropped when the pick changes", first: kugou, set: 1, then: server, want: 0},
		{name: "dropped when a source is picked by hand", first: kugou, set: 1, live: true, then: server, want: 0},
		{name: "dropped when the timing changes", first: server, set: 1, then: words, want: 0},
		{name: "a bare number belongs to what shows", file: "1.5", first: server, then: server, want: 1.5},
		{name: "a bare number stays with that source", file: "1.5", first: server, then: kugou, want: 0},
		{name: "a bare number moves on the next set", file: "1.5", first: server, set: 0.5, then: server, want: 2},
		{name: "a corrupt file is ignored", file: "{nope", first: server, then: server, want: 0},
		{name: "a half-read file is ignored", file: `{"offset":1.5,"source":"server","tier":1,"tier":"x"}`, first: server, then: server, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			track := &source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"}
			var last Event
			show := func(s *Service, what string) {
				t.Helper()
				switch what {
				case server:
					require.NoError(t, s.Choose(context.Background(), track.Ref(), ServerSource))
				case kugou, words:
					require.NoError(t, os.RemoveAll(s.chosenPath(key(track))))
					line := duxlyrics.Line{Start: 1.9, Text: "x"}
					src := duxlyrics.KuGou
					if what == words {
						line.Words, src = []duxlyrics.Word{{Start: 1.9, Text: "x"}}, ServerSource
					}
					s.remember(warmed{key: key(track), res: &duxlyrics.Result{Found: true, Source: src,
						Lyrics: duxlyrics.Lyrics{Synced: []duxlyrics.Line{line}}}})
				}
			}
			s := quietService(t, dir, func(_ string, d any) { last = d.(Event) }, nil)
			if tt.file != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(s.offsetPath(key(track))), 0o700))
				require.NoError(t, os.WriteFile(s.offsetPath(key(track)), []byte(tt.file), 0o600))
			}
			show(s, tt.first)
			s.TrackChanged(track)
			require.Equal(t, "ready", last.State)
			if tt.set != 0 {
				_, err := s.SetOffset(tt.set, true)
				require.NoError(t, err)
			}
			if tt.live {
				show(s, tt.then)
			} else {
				s = quietService(t, dir, func(_ string, d any) { last = d.(Event) }, nil)
				show(s, tt.then)
				s.TrackChanged(track)
			}
			require.Equal(t, "ready", last.State)
			assert.InDelta(t, tt.want, last.Offset, 1e-9)
		})
	}
}

// Word timing that drifts against a line source is laid onto that source's
// lines one by one, keeping the rhythm within each line.
// A better pick replaces what is shown, also when only its timing tier differs.
func TestRetimedSeesABetterPick(t *testing.T) {
	result := func(src duxlyrics.Provider, start duxlyrics.Seconds, words bool) *duxlyrics.Result {
		line := duxlyrics.Line{Start: start, Text: "line"}
		if words {
			line.Words = []duxlyrics.Word{{Start: start, Text: "line"}}
		}
		return &duxlyrics.Result{Found: true, Source: src, Lyrics: duxlyrics.Lyrics{Synced: []duxlyrics.Line{line}}}
	}
	ending := func(last duxlyrics.Seconds) *duxlyrics.Result {
		r := result(duxlyrics.LRCLIB, 1, false)
		r.Synced = append(r.Synced, duxlyrics.Line{Start: last, Text: "last"})
		return r
	}
	tests := []struct {
		name string
		a, b *duxlyrics.Result
		want bool
	}{
		{"the same", result(duxlyrics.LRCLIB, 1, false), result(duxlyrics.LRCLIB, 1, false), false},
		{"another source", result(duxlyrics.LRCLIB, 1, false), result(duxlyrics.KuGou, 1, false), true},
		{"moved", result(duxlyrics.LRCLIB, 1, false), result(duxlyrics.LRCLIB, 2, false), true},
		{"stretched", ending(9), ending(9.5), true},
		{"word timing on the same lines", result(duxlyrics.LRCLIB, 1, false), result(duxlyrics.LRCLIB, 1, true), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, retimed(tt.a, tt.b))
		})
	}
}
