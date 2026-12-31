package transfer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestOpenSaysWhatKindOfFailureItWas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Stand-ins for audio: under Go's sniffed text type they would be an error.
		w.Header().Set("Content-Type", "audio/mpeg")
		switch r.URL.Path {
		case "/file":
			_, _ = w.Write([]byte("music"))
		case "/gone":
			http.Error(w, "no", http.StatusNotFound)
		case "/busy":
			http.Error(w, "no", http.StatusServiceUnavailable)
		case "/short":
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("mus"))
		case "/stall":
			_, _ = w.Write([]byte("mus"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	read := func(url string) (string, error) {
		// Only the stalled download may run into its limit, also on a slow machine.
		stall := testenv.Wait
		if strings.HasSuffix(url, "/stall") {
			stall = 200 * time.Millisecond
		}
		body, err := Open(context.Background(), srv.Client(), url, stall)
		if err != nil {
			return "", err
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		return string(data), err
	}

	data, err := read(srv.URL + "/file")
	require.NoError(t, err)
	assert.Equal(t, "music", data)

	status := func(err error) int {
		var reply interface{ HTTPStatus() int }
		require.ErrorAs(t, err, &reply)
		return reply.HTTPStatus()
	}
	_, err = read(srv.URL + "/gone")
	assert.Equal(t, http.StatusNotFound, status(err))
	assert.NotErrorIs(t, err, ErrBroken)
	_, err = read(srv.URL + "/busy")
	assert.Equal(t, http.StatusServiceUnavailable, status(err))
	assert.ErrorIs(t, err, ErrBroken)

	_, err = read(srv.URL + "/short")
	assert.ErrorIs(t, err, ErrBroken)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	_, err = read(srv.URL + "/stall")
	assert.ErrorIs(t, err, ErrBroken)
	assert.ErrorIs(t, err, ErrStalled)

	for _, url := range []string{"file:///etc/passwd", "://nothing"} {
		_, err = read(url)
		assert.Error(t, err, url)
		assert.NotErrorIs(t, err, ErrBroken, url)
	}
	_, err = read("http://127.0.0.1:1/x?token=secret")
	assert.ErrorIs(t, err, ErrBroken)
	assert.NotContains(t, err.Error(), "secret")
}
