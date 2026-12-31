package sponsorblock

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// sha256("LUjGtyYEi90") starts 5ea5.
const video = "LUjGtyYEi90"

type service struct {
	*httptest.Server
	mu     sync.Mutex
	asked  []string
	status int
	body   string
}

func newService(t *testing.T, body string) *service {
	s := &service{status: 200, body: body}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.asked = append(s.asked, r.URL.Path+"?"+r.URL.RawQuery+" "+r.Header.Get("User-Agent"))
		w.WriteHeader(s.status)
		fmt.Fprint(w, s.body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *service) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asked)
}

func reply(id, segments string) string {
	return fmt.Sprintf(`[{"videoID":"other000000","segments":[{"segment":[1,2],"category":"music_offtopic","actionType":"skip"}]},{"videoID":%q,"segments":[%s]}]`, id, segments)
}

const intro = `{"segment":[0,12.5],"category":"music_offtopic","actionType":"skip","videoDuration":240,"UUID":"x","votes":3}`

func TestSegmentsAreAskedByHashPrefixOnly(t *testing.T) {
	s := newService(t, reply(video, intro))
	got, err := New(s.URL, t.TempDir(), "dmusic/test").Segments(t.Context(), video)
	require.NoError(t, err)
	assert.Equal(t, []Segment{{Start: 0, End: 12.5, VideoDuration: 240}}, got)
	require.Len(t, s.asked, 1)
	assert.Equal(t, "/api/skipSegments/"+prefix(video)+"?actionType=skip&category=music_offtopic&service=YouTube dmusic/test", s.asked[0])
	assert.Len(t, prefix(video), 4)
	assert.NotContains(t, s.asked[0], video)
}

func TestAnswersAreCachedAcrossRestarts(t *testing.T) {
	for name, tt := range map[string]struct {
		status int
		body   string
		want   int
	}{
		"segments":      {200, reply(video, intro), 1},
		"nothing known": {404, "Not Found", 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newService(t, tt.body)
			s.status = tt.status
			dir := t.TempDir()
			c := New(s.URL, dir, "ua")
			for range 2 {
				got, err := c.Segments(t.Context(), video)
				require.NoError(t, err)
				assert.Len(t, got, tt.want)
			}
			got, err := New(s.URL, dir, "ua").Segments(t.Context(), video)
			require.NoError(t, err)
			assert.Len(t, got, tt.want)
			assert.Equal(t, 1, s.requests())

			later := New(s.URL, dir, "ua")
			later.now = func() time.Time { return time.Now().Add(keep + time.Minute) }
			_, err = later.Segments(t.Context(), video)
			require.NoError(t, err)
			assert.Equal(t, 2, s.requests(), "an old answer is asked again")
		})
	}
}

func TestAFailingServiceIsLeftAloneForAWhile(t *testing.T) {
	s := newService(t, "boom")
	s.status = 500
	c := New(s.URL, t.TempDir(), "ua")
	now := time.Now()
	c.now = func() time.Time { return now }
	for range 3 {
		_, err := c.Segments(t.Context(), video)
		require.Error(t, err)
	}
	assert.Equal(t, 1, s.requests())
	now = now.Add(retryAfter)
	s.status, s.body = 200, reply(video, intro)
	got, err := c.Segments(t.Context(), video)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

func TestHostileReplies(t *testing.T) {
	for name, tt := range map[string]struct {
		body    string
		wantErr bool
	}{
		"not JSON":            {"<html>", true},
		"too large":           {"[" + strings.Repeat(" ", maxReply) + "]", true},
		"another category":    {reply(video, `{"segment":[0,9],"category":"sponsor","actionType":"skip"}`), false},
		"another action":      {reply(video, `{"segment":[0,9],"category":"music_offtopic","actionType":"mute"}`), false},
		"backwards":           {reply(video, `{"segment":[9,0],"category":"music_offtopic","actionType":"skip"}`), false},
		"negative":            {reply(video, `{"segment":[-3,9],"category":"music_offtopic","actionType":"skip"}`), false},
		"one number":          {reply(video, `{"segment":[9],"category":"music_offtopic","actionType":"skip"}`), false},
		"beyond any duration": {reply(video, `{"segment":[0,1e300],"category":"music_offtopic","actionType":"skip"}`), false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newService(t, tt.body)
			got, err := New(s.URL, t.TempDir(), "ua").Segments(t.Context(), video)
			assert.Equal(t, tt.wantErr, err != nil, "%v", err)
			assert.Empty(t, got)
		})
	}
}

func TestAnIdThatIsNoVideoIdIsNotAskedAbout(t *testing.T) {
	s := newService(t, "[]")
	_, err := New(s.URL, t.TempDir(), "ua").Segments(context.Background(), "../etc")
	require.Error(t, err)
	assert.Zero(t, s.requests())
}

func TestARedirectElsewhereIsNotFollowed(t *testing.T) {
	other := newService(t, reply(video, intro))
	s := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	t.Cleanup(s.Close)
	_, err := New(s.URL, t.TempDir(), "ua").Segments(t.Context(), video)
	require.Error(t, err)
	assert.Zero(t, other.requests())
}

// A slow answer for one video must not hold up what is already known.
func TestASlowRequestHoldsUpNothingElse(t *testing.T) {
	release := make(chan struct{})
	var asked atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if strings.HasSuffix(r.URL.Path, prefix(video)) {
			<-release
		}
		fmt.Fprint(w, "[]")
	}))
	t.Cleanup(s.Close)
	c := New(s.URL, t.TempDir(), "ua")
	const known = "AAAAAAAAAAA"
	_, err := c.Segments(t.Context(), known)
	require.NoError(t, err)

	var slow sync.WaitGroup
	for range 3 {
		slow.Go(func() {
			_, err := c.Segments(context.Background(), video)
			assert.NoError(t, err)
		})
	}
	require.Eventually(t, func() bool { return asked.Load() == 2 }, testenv.Wait, time.Millisecond)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { _, err := c.Segments(ctx, known); done <- err }()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-ctx.Done():
		t.Error("a cached answer waited for another request")
	}
	short, stop := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer stop()
	go func() { _, err := c.Segments(short, video); done <- err }()
	select {
	case err := <-done:
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	case <-ctx.Done():
		t.Error("a caller that gave up still waited")
	}

	close(release)
	slow.Wait()
	assert.EqualValues(t, 2, asked.Load(), "one request for a prefix")
}
