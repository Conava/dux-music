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

	"github.com/Conava/dux-music/core/internal/source"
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

func TestPlainLibrariesStreamDirectly(t *testing.T) {
	c := connect(t, Options{Primary: "http://127.0.0.1:1"})
	u, err := c.Stream(t.Context(), "http://127.0.0.1:1/rest/stream", nil)
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:1/rest/stream", u)
}

func TestAStreamHandedOutSurvivesASettingsChange(t *testing.T) {
	s := newFiles(t)
	o := Options{Primary: s.URL, Headers: http.Header{"X-Key": {"a"}}}
	old := connect(t, o)
	u, err := old.Stream(t.Context(), s.URL+"/rest/stream", nil)
	require.NoError(t, err)
	rebuilt := connect(t, o)
	rebuilt.Start()
	old.Close()
	resp, _ := fetch(t, u, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// A cast device fetches the stream itself: it can't use the loopback relay.
func TestAStreamForAnotherDeviceNeverPointsAtThisOne(t *testing.T) {
	home, away := newFiles(t), newFiles(t)
	second := connect(t, Options{Primary: home.URL, Second: away.URL, Identify: identify, StatePath: filepath.Join(t.TempDir(), "s"), Key: "two"})
	stream := home.URL + "/rest/stream?id=1"
	got, err := second.Stream(source.ForReceiver(t.Context()), stream, nil)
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
