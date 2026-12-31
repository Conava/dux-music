package similarartists

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	radiohead = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	nirvana   = "5b11f4ce-a62d-471e-81fc-a69a8278c7da"
	other     = "cc197bad-dc9c-440d-a5b5-d52ba2e14234"
)

// fake answers for ListenBrainz and notes what was asked and when.
type fake struct {
	status int
	header http.Header
	body   string
	asked  []string
	at     []time.Time
	agents []string
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.asked, f.at, f.agents = append(f.asked, r.URL.String()), append(f.at, time.Now()), append(f.agents, r.Header.Get("User-Agent"))
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Header: f.header.Clone(), Body: io.NopCloser(strings.NewReader(f.body)), Request: r}, nil
}

// recorded is a ListenBrainz reply for Radiohead, cut to four artists.
func recorded(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/similar.json")
	require.NoError(t, err)
	return string(data)
}

type rig struct {
	*Client
	lb      *fake
	off     atomic.Bool
	lookups []string
	ids     map[string]string
}

func newRig(t *testing.T, dir string) *rig {
	t.Helper()
	r := &rig{lb: &fake{body: recorded(t)}, ids: map[string]string{"Radiohead": radiohead}}
	r.Client = New(Config{Dir: dir, Version: "1.2", Transport: r.lb, Enabled: func() bool { return !r.off.Load() },
		MBID: func(_ context.Context, name string) (string, error) {
			r.lookups = append(r.lookups, name)
			return r.ids[name], nil
		}})
	return r
}

func (r *rig) ask(t *testing.T, name, mbid string) []Similar {
	t.Helper()
	got, err := r.SimilarArtists(context.Background(), name, mbid)
	require.NoError(t, err)
	return got
}

func TestTheReplyOfListenBrainzIsRead(t *testing.T) {
	r := newRig(t, t.TempDir())
	got := r.ask(t, "Radiohead", radiohead)

	assert.Equal(t, []Similar{
		{Name: "Nirvana", MBID: nirvana, Score: 1},
		{Name: "Red Hot Chili Peppers", MBID: "8bfac288-ccc5-448d-9573-c33ea2aa5c30", Score: 10587.0 / 11156},
		{Name: "Muse", MBID: "9c9f1380-2516-4fc9-a3e6-f9f61941d090", Score: 10286.0 / 11156},
		{Name: "Coldplay", MBID: other, Score: 9919.0 / 11156},
	}, got)
	assert.Equal(t, []string{"https://labs.api.listenbrainz.org/similar-artists/json?algorithm=" + algorithm + "&artist_mbids=" + radiohead}, r.lb.asked,
		"only the id goes out")
	assert.Equal(t, []string{"dmusic/1.2"}, r.lb.agents)
	assert.Empty(t, r.lookups, "a known id needs no lookup")
}

func TestANameIsLookedUpFirst(t *testing.T) {
	r := newRig(t, t.TempDir())
	assert.Len(t, r.ask(t, " Radiohead ", "not an id"), 4)
	assert.Len(t, r.ask(t, "radiohead", ""), 4)
	assert.Equal(t, []string{"Radiohead"}, r.lookups, "names differing in case share an answer")
	assert.Len(t, r.lb.asked, 1)
}

func TestAnswersAreKeptThirtyDays(t *testing.T) {
	for _, tc := range []struct {
		name, artist, mbid, body string
		requests, lookups        int
	}{
		{name: "found", mbid: radiohead, requests: 1},
		{name: "nothing similar", mbid: radiohead, body: "[]", requests: 1},
		{name: "a name nobody knows", artist: "Nobody", lookups: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				r := newRig(t, dir)
				if tc.body != "" {
					r.lb.body = tc.body
				}
				first := r.ask(t, tc.artist, tc.mbid)

				time.Sleep(30*24*time.Hour - time.Minute)
				again := newRig(t, dir) // the daemon restarted
				assert.Equal(t, first, again.ask(t, tc.artist, tc.mbid))
				assert.Empty(t, again.lb.asked)
				assert.Empty(t, again.lookups)

				time.Sleep(2 * time.Minute)
				again.lb.body = r.lb.body
				again.ask(t, tc.artist, tc.mbid)
				assert.Len(t, again.lb.asked, tc.requests)
				assert.Len(t, again.lookups, tc.lookups)
			})
		})
	}
}

func TestNothingIsAskedWhileSwitchedOff(t *testing.T) {
	r := newRig(t, t.TempDir())
	r.off.Store(true)
	assert.Empty(t, r.ask(t, "Radiohead", ""))
	assert.Empty(t, r.ask(t, "", radiohead))
	assert.Empty(t, r.lb.asked)
	assert.Empty(t, r.lookups, "MusicBrainz isn't asked either")

	r.off.Store(false)
	require.NotEmpty(t, r.ask(t, "", radiohead))
	r.off.Store(true)
	assert.Empty(t, r.ask(t, "", radiohead), "nor is a kept answer used")

	// a lookup refused because the switch went off isn't kept as "no such artist"
	r.off.Store(false)
	r.cfg.MBID = func(context.Context, string) (string, error) { r.off.Store(true); return "", nil }
	assert.Empty(t, r.ask(t, "Muse", ""))
	r.off.Store(false)
	r.cfg.MBID = func(context.Context, string) (string, error) { return radiohead, nil }
	assert.NotEmpty(t, r.ask(t, "Muse", ""))
}

func TestOneRequestASecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, t.TempDir())
		done := make(chan struct{})
		for _, id := range []string{radiohead, nirvana, other} {
			go func() {
				_, err := r.SimilarArtists(context.Background(), "", id)
				assert.NoError(t, err)
				done <- struct{}{}
			}()
		}
		for range 3 {
			<-done
		}
		require.Len(t, r.lb.at, 3)
		assert.Equal(t, time.Second, r.lb.at[1].Sub(r.lb.at[0]))
		assert.Equal(t, time.Second, r.lb.at[2].Sub(r.lb.at[1]))
	})
}

// Turned off while a request or a lookup waits for its turn, it isn't sent.
func TestSwitchingOffStopsWaitingRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, t.TempDir())
		r.ask(t, "", radiohead)
		done := make(chan struct{})
		go func() {
			assert.Empty(t, r.ask(t, "", nirvana))
			close(done)
		}()
		synctest.Wait()
		r.off.Store(true)
		<-done
		assert.Len(t, r.lb.asked, 1)

		// nor does a lookup that waited for its turn
		r.off.Store(false)
		var lookups []string
		release := make(chan struct{})
		r.cfg.MBID = func(_ context.Context, name string) (string, error) {
			lookups = append(lookups, name)
			<-release
			return "", nil
		}
		var wg sync.WaitGroup
		for _, name := range []string{"A", "B"} {
			wg.Go(func() { assert.Empty(t, r.ask(t, name, "")) })
			synctest.Wait()
		}
		r.off.Store(true)
		close(release)
		wg.Wait()
		assert.Equal(t, []string{"A"}, lookups)
	})
}

func TestFailuresBackOff(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		header http.Header
		body   string
		wait   time.Duration
	}{
		{name: "server error", status: 500, wait: firstBackoff},
		{name: "unknown address", status: 404, wait: firstBackoff},
		{name: "not JSON", body: "<html>", wait: firstBackoff},
		{name: "too large", body: "[" + strings.Repeat(" ", maxReply) + "]", wait: firstBackoff},
		{name: "asked to wait", status: 429, header: http.Header{"Retry-After": {"90"}}, wait: 90 * time.Second},
		{name: "asked through the rate headers", status: 429, header: http.Header{"X-Ratelimit-Reset-In": {"120"}}, wait: 2 * time.Minute},
		{name: "asked to wait for years", status: 429, header: http.Header{"Retry-After": {"999999999999"}}, wait: maxBackoff},
		{name: "nonsense", status: 429, header: http.Header{"Retry-After": {"-5"}}, wait: firstBackoff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, t.TempDir())
				r.lb.status, r.lb.header, r.lb.body = tc.status, tc.header, tc.body
				_, err := r.SimilarArtists(context.Background(), "", radiohead)
				require.Error(t, err)

				time.Sleep(tc.wait - time.Second)
				_, err = r.SimilarArtists(context.Background(), "", nirvana)
				require.ErrorIs(t, err, ErrBackingOff)
				assert.Len(t, r.lb.asked, 1, "nothing is sent meanwhile")

				time.Sleep(time.Second)
				r.lb.status, r.lb.header, r.lb.body = 0, nil, recorded(t)
				assert.NotEmpty(t, r.ask(t, "", radiohead), "a failure isn't kept")
			})
		})
	}
}

func TestBackoffGrowsAndEndsWithAnAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, t.TempDir())
		// The rate window says nothing about a failing server.
		r.lb.header = http.Header{"X-Ratelimit-Reset-In": {"1"}}
		fails := func(want time.Duration) {
			t.Helper()
			r.lb.status = 503
			_, err := r.SimilarArtists(context.Background(), "", radiohead)
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrBackingOff)
			time.Sleep(want - time.Second)
			_, err = r.SimilarArtists(context.Background(), "", radiohead)
			require.ErrorIs(t, err, ErrBackingOff)
			time.Sleep(time.Second)
		}
		fails(firstBackoff)
		fails(2 * firstBackoff)
		fails(4 * firstBackoff)
		r.lb.status = 0
		r.ask(t, "", nirvana)
		fails(firstBackoff)
	})
}

// What backs off after a lookup went wrong.
func TestAFailedLookupBacksOffTheLookupsOnly(t *testing.T) {
	r := newRig(t, t.TempDir())

	// a caller that gave up says nothing about the service
	ctx, cancel := context.WithCancel(context.Background())
	r.cfg.MBID = func(context.Context, string) (string, error) { cancel(); return "", ctx.Err() }
	_, err := r.SimilarArtists(ctx, "Muse", "")
	require.ErrorIs(t, err, context.Canceled)
	r.cfg.MBID = func(context.Context, string) (string, error) { return radiohead, nil }
	assert.NotEmpty(t, r.ask(t, "Muse", ""))

	// a failed lookup holds back lookups, not requests by id
	calls := 0
	r.cfg.MBID = func(context.Context, string) (string, error) { calls++; return "", errors.New("MusicBrainz is busy") }
	_, err = r.SimilarArtists(context.Background(), "A", "")
	require.Error(t, err)
	_, err = r.SimilarArtists(context.Background(), "B", "")
	require.ErrorIs(t, err, ErrBackingOff)
	assert.Equal(t, 1, calls)
	assert.NotEmpty(t, r.ask(t, "", radiohead))
}

func TestWhatTheServerSendsIsChecked(t *testing.T) {
	r := newRig(t, t.TempDir())
	entry := func(mbid, name, score string) string {
		return fmt.Sprintf(`{"artist_mbid":%q,"name":%q,"score":%s}`, mbid, name, score)
	}
	r.lb.body = "[" + strings.Join([]string{
		`7`, `null`, `{"artist_mbid":1,"name":"a","score":1}`,
		entry(radiohead, "The artist asked about", "90"),
		entry("../../etc", "Bad id", "80"),
		entry(nirvana, "", "70"),
		entry(nirvana, strings.Repeat("x", maxName+1), "70"),
		entry(nirvana, "Text score", `"70"`),
		entry(nirvana, "Negative", "-1"),
		entry(nirvana, "Huge", "1e308"),
		entry(other, "Cold\nplay", "25"),
		entry(nirvana, "Nirvana", "50"),
		entry(nirvana, "Nirvana again", "40"),
	}, ",") + "]"

	assert.Equal(t, []Similar{{Name: "Nirvana", MBID: nirvana, Score: 1}, {Name: "Coldplay", MBID: other, Score: 0.5}}, r.ask(t, "", radiohead))

	var many []string
	for i := range maxArtists + 20 {
		many = append(many, entry(fmt.Sprintf("00000000-0000-0000-0000-%012d", i), "n", fmt.Sprint(1000-i)))
	}
	r.lb.body = "[" + strings.Join(many, ",") + "]"
	assert.Len(t, r.ask(t, "", nirvana), maxArtists)
}

func TestTheCacheIsBounded(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, dir)
	r.maxEntries = 3
	old := time.Now().Add(-time.Hour)
	for i := range 3 {
		path := filepath.Join(dir, fmt.Sprintf("old%d.json", i))
		require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
		require.NoError(t, os.Chtimes(path, old.Add(time.Duration(i)*time.Minute), old.Add(time.Duration(i)*time.Minute)))
	}
	r.ask(t, "", radiohead)

	left, err := filepath.Glob(filepath.Join(dir, "*"))
	require.NoError(t, err)
	assert.Len(t, left, 3)
	assert.NoFileExists(t, filepath.Join(dir, "old0.json"), "the oldest goes")
	assert.FileExists(t, filepath.Join(dir, "id-"+radiohead+".json"))
}

// A busy answer is one to ask again after: it says so, and a busy MusicBrainz
// doesn't hold back the lookups here.
func TestABusyAnswerSaysSo(t *testing.T) {
	r := newRig(t, t.TempDir())
	calls := 0
	r.cfg.MBID = func(context.Context, string) (string, error) { calls++; return "", source.ErrBusy }
	for _, name := range []string{"A", "B"} {
		_, err := r.SimilarArtists(context.Background(), name, "")
		require.ErrorIs(t, err, source.ErrBusy)
	}
	assert.Equal(t, 2, calls)

	r.lb.status = 503
	_, err := r.SimilarArtists(context.Background(), "", radiohead)
	require.ErrorIs(t, err, source.ErrBusy)
	_, err = r.SimilarArtists(context.Background(), "", nirvana)
	require.ErrorIs(t, err, ErrBackingOff)
	require.ErrorIs(t, err, source.ErrBusy)
}
