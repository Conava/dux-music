package engine

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func shortStall(t *testing.T, d time.Duration) {
	old := readStall
	readStall = d
	t.Cleanup(func() { readStall = old })
}

func TestAStreamOutlivesAPauseAndADroppedConnection(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<18)
	serve := func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "a.flac", time.Time{}, bytes.NewReader(data))
	}
	tests := []struct {
		name    string
		pause   time.Duration
		handler http.HandlerFunc
	}{
		{name: "paused for longer than a read may stall", pause: 400 * time.Millisecond, handler: serve},
		{name: "the server drops the connection", handler: func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Range") != "bytes=0-" {
				serve(w, r)
				return
			}
			w.Header().Set("Content-Range", "bytes 0-4194303/4194304")
			w.Header().Set("Content-Length", "4194304")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(data[:1<<20])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shortStall(t, 100*time.Millisecond)
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			f, err := openHTTP(context.Background(), srv.URL)
			require.NoError(t, err)
			defer f.Close()
			head := make([]byte, 16)
			_, err = io.ReadFull(f, head)
			require.NoError(t, err)
			time.Sleep(tt.pause)
			rest, err := io.ReadAll(f)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(data, append(head, rest...)), "%d of %d bytes", len(head)+len(rest), len(data))
		})
	}
}

// trickle sends a little, then nothing until the client goes away.
func trickle(ranges bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ranges {
			w.Header().Set("Content-Range", "bytes 0-999999/1000000")
			w.WriteHeader(http.StatusPartialContent)
		}
		if r.Header.Get("Range") == "bytes=0-" {
			_, _ = w.Write(make([]byte, 100))
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
}

func TestAServerThatStopsSendingEndsTheRead(t *testing.T) {
	for _, ranges := range []bool{true, false} {
		shortStall(t, 100*time.Millisecond)
		srv := httptest.NewServer(trickle(ranges))
		f, err := openHTTP(context.Background(), srv.URL)
		require.NoError(t, err)
		n, err := io.Copy(io.Discard, f)
		assert.ErrorContains(t, err, "the server stopped sending", "ranges %t", ranges)
		assert.Equal(t, int64(100), n, "ranges %t", ranges)
		require.NoError(t, f.Close())
		srv.Close()
	}
}

// Replace and stop close an entry while the pump reads it; run under -race.
func TestAStreamIsClosedWhileItIsRead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for chunk := make([]byte, 512); r.Context().Err() == nil; {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	f, err := openHTTP(ctx, srv.URL)
	require.NoError(t, err)
	done := make(chan error, 1)
	reading := make(chan struct{})
	go func() {
		buf := make([]byte, 16)
		_, err := io.ReadFull(f, buf)
		close(reading)
		for err == nil {
			_, err = f.Read(buf)
		}
		done <- err
	}()
	<-reading
	time.Sleep(10 * time.Millisecond)
	cancel()
	require.NoError(t, f.Close())
	assert.Error(t, <-done)
}
