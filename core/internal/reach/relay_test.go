package reach

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

var song = bytes.Repeat([]byte("0123456789abcdef"), 1<<16)

// files serves song with ranges; with cut set, the next answer breaks off
// after that many bytes and the server answers nothing after it.
type files struct {
	*httptest.Server
	cut   atomic.Int64
	stall atomic.Bool
	dead  atomic.Bool
}

func newFiles(t *testing.T) *files {
	f := &files{}
	release := make(chan struct{})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.dead.Load() {
			panic(http.ErrAbortHandler)
		}
		if r.URL.Path == "/id" {
			_, _ = io.WriteString(w, "a")
			return
		}
		if n := f.cut.Swap(0); n > 0 {
			f.dead.Store(true)
			w.Header().Set("Content-Length", "1048576")
			w.Header().Set("Accept-Ranges", "bytes")
			_, _ = w.Write(song[:n])
			w.(http.Flusher).Flush()
			if f.stall.Load() {
				<-release
			}
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "a.flac", time.Time{}, bytes.NewReader(song))
	}))
	t.Cleanup(func() { close(release); f.Close() })
	return f
}

func fetch(t *testing.T, u, byteRange string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, u, nil)
	require.NoError(t, err)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, b
}

func TestRelayServesTheStreamWithRanges(t *testing.T) {
	s := newFiles(t)
	c := connect(t, Options{Primary: s.URL, Headers: http.Header{"X-Key": {"s3cret"}}})
	u, err := c.Stream(t.Context(), s.URL+"/rest/stream?id=1&t=token", nil)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(u, "http://127.0.0.1:"), u)
	assert.NotContains(t, u, "s3cret")
	resp, got := fetch(t, u, "bytes=16-47")
	assert.Equal(t, http.StatusPartialContent, resp.StatusCode)
	assert.Equal(t, song[16:48], got)

	wrong := u[:strings.LastIndex(u[:strings.Index(u, "/lib/")], "/")] + "/guess/lib/rest/stream"
	resp, _ = fetch(t, wrong, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestRelayGoesOnAtTheOtherAddressWhenTheNetworkChanges(t *testing.T) {
	for name, stall := range map[string]bool{"the connection breaks": false, "the connection goes silent": true} {
		t.Run(name, func(t *testing.T) {
			old := stallAfter
			stallAfter = 300 * time.Millisecond
			t.Cleanup(func() { stallAfter = old })
			home, away := newFiles(t), newFiles(t)
			home.stall.Store(stall)
			c := connect(t, Options{Primary: home.URL, Second: away.URL})
			u, err := c.Stream(t.Context(), home.URL+"/rest/stream", nil)
			require.NoError(t, err)
			_, got := fetch(t, u, "")
			require.Equal(t, song, got)
			home.cut.Store(100_000)
			resp, got := fetch(t, u, "")
			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, len(song), len(got))
			assert.True(t, bytes.Equal(song, got), "the two parts fit")
		})
	}
}

func TestAStreamAddressHandedOutKeepsWorking(t *testing.T) {
	s := testenv.NewSteps(t)
	a, b := newFiles(t), newFiles(t)
	o := Options{Primary: a.URL, Headers: http.Header{"X-Key": {"a"}}}
	first := connect(t, o)
	u, err := first.Stream(t.Context(), a.URL+"/rest/stream", nil)
	require.NoError(s, err)
	works := func() {
		s.Helper()
		resp, got := fetch(t, u, "")
		assert.Equal(s, http.StatusOK, resp.StatusCode)
		assert.Len(s, got, len(song))
	}

	s.Step("a settings change rebuilds the connection")
	connect(t, o)
	first.Close()
	works()

	s.Step("a config that is only being checked doesn't take over the relay")
	// Built to check a config: never started.
	trial, err := New(Options{Primary: b.URL, Headers: http.Header{"X-Key": {"w"}}, Key: "lib"})
	require.NoError(s, err)
	_, err = trial.Stream(t.Context(), b.URL+"/rest/stream", nil)
	require.NoError(s, err)
	b.Close()
	works()
}

// Only a connection that needs it goes through the relay, and a cast device
// fetches the stream itself: it can't use the loopback one.
func TestAStreamForAnotherDeviceNeverPointsAtThisOne(t *testing.T) {
	direct := "http://127.0.0.1:1/rest/stream"
	got, err := connect(t, Options{Primary: "http://127.0.0.1:1"}).Stream(t.Context(), direct, nil)
	require.NoError(t, err)
	assert.Equal(t, direct, got, "a plain library streams directly")

	home, away := newFiles(t), newFiles(t)
	second := connect(t, Options{Primary: home.URL, Second: away.URL, Identify: identify, StatePath: filepath.Join(t.TempDir(), "s"), Key: "two"})
	stream := home.URL + "/rest/stream?id=1"
	got, err = second.Stream(source.ForReceiver(t.Context()), stream, nil)
	require.NoError(t, err)
	assert.Equal(t, stream, got)
	got, err = second.Stream(t.Context(), stream, nil)
	require.NoError(t, err)
	assert.NotEqual(t, stream, got)

	home.Close()
	second.NetworkChanged()
	got, err = second.Stream(source.ForReceiver(t.Context()), stream, nil)
	require.NoError(t, err)
	assert.Equal(t, away.URL+"/rest/stream?id=1", got, "the address that answers")

	headers := connect(t, Options{Primary: home.URL, Headers: http.Header{"X-Key": {"v"}}, Key: "h"})
	_, err = headers.Stream(source.ForReceiver(t.Context()), stream, nil)
	assert.ErrorIs(t, err, source.ErrNotForReceiver)
}

func TestARelayThatCannotGoOnSaysSo(t *testing.T) {
	s := testenv.NewSteps(t)
	short := stallAfter
	stallAfter = 300 * time.Millisecond
	t.Cleanup(func() { stallAfter = short })
	srv := newFiles(t)
	c := connect(t, Options{Primary: srv.URL, Headers: http.Header{"X-Key": {"v"}}})
	u, err := c.Stream(t.Context(), srv.URL+"/rest/stream?t=token", nil)
	require.NoError(s, err)

	s.Step("a stream that can't be resumed ends short, not padded")
	srv.cut.Store(100_000)
	resp, err := http.Get(u)
	require.NoError(s, err)
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	assert.Error(s, err)
	assert.Less(s, len(got), len(song))

	s.Step("a server that doesn't answer is a bad gateway, without the address")
	resp, body := fetch(t, u, "")
	assert.Equal(s, http.StatusBadGateway, resp.StatusCode)
	assert.NotContains(s, string(body), "token")
}

// A save replaces the connection while its stream runs; the stream goes on
// over the new one, since the old one sends nothing more.
func TestAStreamGoesOnAfterItsConnectionWasReplaced(t *testing.T) {
	var broke atomic.Bool
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/id" {
			_, _ = io.WriteString(w, "a")
			return
		}
		if broke.CompareAndSwap(false, true) {
			w.Header().Set("Content-Length", "1048576")
			w.Header().Set("Accept-Ranges", "bytes")
			_, _ = w.Write(song[:100_000])
			w.(http.Flusher).Flush()
			<-release
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "a.flac", time.Time{}, bytes.NewReader(song))
	}))
	t.Cleanup(srv.Close)
	o := Options{Primary: srv.URL, Headers: http.Header{"X-Key": {"a"}}}
	first := connect(t, o)
	u, err := first.Stream(t.Context(), srv.URL+"/rest/stream", nil)
	require.NoError(t, err)
	resp, err := http.Get(u)
	require.NoError(t, err)
	defer resp.Body.Close()
	connect(t, o)
	first.Close()
	close(release)
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(song, got), "the two parts fit")
}
