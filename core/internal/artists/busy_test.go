package artists

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// shedding is a MusicBrainz that refuses as often as told and notes what was
// asked and when.
type shedding struct {
	mu         sync.Mutex
	refuse     int
	retryAfter string
	asked      []string
	at         []time.Time
}

func (f *shedding) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked, f.at = append(f.asked, r.URL.Query().Get("query")), append(f.at, time.Now())
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}
	if f.refuse != 0 {
		f.refuse--
		resp.StatusCode = http.StatusServiceUnavailable
		if f.retryAfter != "" {
			resp.Header.Set("Retry-After", f.retryAfter)
		}
	}
	return resp, nil
}

func (f *shedding) set(refuse int, retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse, f.retryAfter = refuse, retryAfter
}

func (f *shedding) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

func shed(t *testing.T, dir string) (*Service, *shedding) {
	f := &shedding{}
	s := New(Config{Secrets: noSecrets{}, CacheDir: dir, Online: func() bool { return true },
		Get: func(string) (source.Source, error) { return &fakeLib{}, nil }})
	s.online.http = &http.Client{Transport: f}
	s.online.ep = Endpoints{MusicBrainz: "http://mb.invalid", CoverArt: "http://caa.invalid"}
	return s, f
}

func background(s *Service, name string) error {
	_, err := s.MusicBrainzID(context.Background(), name, nil)
	return err
}

func waitedFor(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(source.WithPriority(context.Background(), source.PriorityForeground), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// A busy MusicBrainz is left alone for about the time it names, a little longer
// with each refusal in a row, and ever longer only when it names none.
func TestABusyMusicBrainzIsLeftAlone(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, f := shed(t, dir)
		step := func(name string, after time.Duration, wantSent bool) {
			t.Helper()
			time.Sleep(after)
			before := len(f.sent())
			err := background(s, "Band")
			assert.Equal(t, wantSent, len(f.sent()) > before, name)
			if !wantSent {
				require.ErrorIs(t, err, source.ErrBusy, name)
			}
		}

		f.set(-1, "1")
		step("the first refusal", 0, true)
		step("not at the named second", 1900*time.Millisecond, false)
		step("but soon after two", 600*time.Millisecond, true)
		step("the second is a little longer", 2900*time.Millisecond, false)
		step("and ends", 800*time.Millisecond, true)
		for range 10 {
			time.Sleep(36 * time.Second)
			step("never much over thirty seconds", 0, true)
		}
		step("but that long after many", 29*time.Second, false)

		f.set(1, "120")
		step("a long named time", 8*time.Second, true)
		step("is kept", 119*time.Second, false)
		step("to its end", 26*time.Second, true)

		f.set(2, "")
		step("after an answer", time.Second, true)
		step("no named time waits long", 9*time.Second, false)
		step("ten seconds", time.Second, true)
		step("doubled", 19*time.Second, false)
		step("to twenty", time.Second, true)

		f.set(1, "86400")
		step("an endless time", time.Second, true)
		step("is capped", mbBackoffMax-time.Second, false)
		step("at five minutes and the jitter", mbBackoffMax/5+time.Second, true)
	})
}

// A request somebody waits for sits out the hold and asks again, within its own
// time, never faster than once a second.
func TestAWaitedRequestSitsOutABusyAnswer(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, f := shed(t, dir)
		f.set(2, "1")
		require.Error(t, background(s, "Band"))

		_, err := s.CoverURL(waitedFor(t), "Band", "Record")
		require.NoError(t, err)
		require.Len(t, f.at, 3)
		assert.GreaterOrEqual(t, f.at[1].Sub(f.at[0]), mbFloor)
		assert.GreaterOrEqual(t, f.at[2].Sub(f.at[1]), mbFloor)

		f.set(-1, "1")
		start := time.Now()
		_, err = s.CoverURL(waitedFor(t), "Band", "Other")
		require.Error(t, err)
		assert.LessOrEqual(t, time.Since(start), 20*time.Second)
		for i := 4; i < len(f.at); i++ {
			assert.GreaterOrEqual(t, f.at[i].Sub(f.at[i-1]), time.Second)
		}
	})
}

func TestBackgroundRequestsGiveWayToAWaitedOne(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, f := shed(t, dir)
		require.NoError(t, background(s, "First"))
		var done sync.WaitGroup
		done.Go(func() { assert.NoError(t, background(s, "Later")) })
		synctest.Wait()
		done.Go(func() {
			_, err := s.MusicBrainzID(waitedFor(t), "Waited", nil)
			assert.NoError(t, err)
		})
		done.Wait()
		assert.Equal(t, []string{`artist:"First"`, `artist:"Waited"`, `artist:"Later"`}, f.sent())
	})
}

// The picture of the artist page that is open is waited for, a tile's is not.
func TestTheOpenArtistPageWaitsForItsPicture(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		s, f := shed(t, dir)
		f.set(1, "1")
		require.Error(t, background(s, "Band"))
		_, _, err := s.Image(context.Background(), "srv", "ar1", "Tile", "", 0)
		require.ErrorIs(t, err, source.ErrBusy)

		_, err = s.Info(context.Background(), "srv", "ar2")
		require.NoError(t, err)
		path, _, err := s.Image(context.Background(), "srv", "ar2", "Page", "", 0)
		assert.NoError(t, err)
		assert.Empty(t, path, "asked, and nobody has one")
		assert.Contains(t, f.sent(), `artist:"Page"`)
		assert.NotContains(t, f.sent(), `artist:"Tile"`)
	})
}
