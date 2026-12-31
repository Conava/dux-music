package link

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func muteServer(t *testing.T, h2 bool, h http.HandlerFunc) (*httptest.Server, *testenv.MuteListener) {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	l := &testenv.MuteListener{Listener: srv.Listener}
	srv.Listener = l
	srv.EnableHTTP2 = h2
	if h2 {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return srv, l
}

// quick is a Link whose waits fit a test, trusting srv.
func quick(srv *httptest.Server) *Link {
	l := New()
	l.HoldOn429()
	l.ResendPosts("/youtubei/v1/browse", "/youtubei/v1/player")
	l.silent, l.stall, l.tick = 100*time.Millisecond, 200*time.Millisecond, 10*time.Millisecond
	if srv.TLS != nil {
		l.trust = srv.Client().Transport.(*http.Transport).TLSClientConfig
		l.gen = l.newGeneration()
	}
	return l
}

func post(t *testing.T, l *Link, u string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader([]byte("{}")))
	require.NoError(t, err)
	resp, err := (&http.Client{Transport: l}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestASilentPooledConnectionIsReplaced(t *testing.T) {
	for proto, h2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2.0": true} {
		t.Run(proto, func(t *testing.T) {
			srv, conns := muteServer(t, h2, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Proto) })
			l := quick(srv)
			_, err := post(t, l, srv.URL+"/youtubei/v1/browse")
			require.NoError(t, err)
			require.Equal(t, 1, conns.Mute())
			start := time.Now()
			got, err := post(t, l, srv.URL+"/youtubei/v1/browse")
			require.NoError(t, err)
			assert.Equal(t, proto, got)
			assert.Less(t, time.Since(start), 2*time.Second)
		})
	}
}

func TestASilentWriteIsNotSentTwice(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 2 {
			time.Sleep(300 * time.Millisecond)
		}
	}))
	defer srv.Close()
	l := quick(srv)
	for range 2 {
		_, err := post(t, l, srv.URL+"/youtubei/v1/browse/edit_playlist")
		require.NoError(t, err)
	}
	assert.EqualValues(t, 2, hits.Load())
}

func TestAChangeOfNetworkMovesTheRequestInFlight(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			<-release
		}
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	defer close(release)
	var addr atomic.Value
	addr.Store(Address{V4: ip("10.2.0.2")})
	l := NewAt(func() Address { return addr.Load().(Address) })
	l.ResendPosts("/youtubei/v1/player")
	l.tick = 10 * time.Millisecond
	var told atomic.Int32
	l.OnChange(func() { told.Add(1) })
	go func() {
		for hits.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		addr.Store(Address{}) // the interface is gone, nothing has replaced it yet
		time.Sleep(50 * time.Millisecond)
		addr.Store(Address{V4: ip("192.168.1.5")})
	}()
	got, err := post(t, l, srv.URL+"/youtubei/v1/player")
	require.NoError(t, err)
	assert.Equal(t, "ok", got)
	// The cut-off request is sent again before the listeners are called.
	assert.Eventually(t, func() bool { return told.Load() == 1 }, testenv.Wait, time.Millisecond)
}

func ip(s string) netip.Addr {
	if s == "" {
		return netip.Addr{}
	}
	return netip.MustParseAddr(s)
}

func TestWhatCountsAsAnotherNetwork(t *testing.T) {
	const homeV6, homeV6Later, otherV6 = "2001:db8:1:1::aaaa", "2001:db8:1:1:5555::1", "2001:db8:2:2::aaaa"
	type step struct {
		v4, v6 string
		moved  bool
	}
	tests := []struct {
		name  string
		start [2]string
		steps []step
	}{
		{"privacy address rotated", [2]string{"192.168.1.5", homeV6}, []step{{"192.168.1.5", homeV6Later, false}}},
		{"privacy address rotated, IPv6 only", [2]string{"", homeV6}, []step{{"", homeV6Later, false}}},
		{"IPv6 arrives late and leaves", [2]string{"192.168.1.5", ""}, []step{{"192.168.1.5", homeV6, false}, {"192.168.1.5", "", false}, {"192.168.1.5", homeV6Later, false}}},
		{"IPv4 gone for a moment", [2]string{"192.168.1.5", homeV6}, []step{{"", homeV6, false}, {"192.168.1.5", homeV6, false}}},
		{"IPv4 back with another address", [2]string{"192.168.1.5", homeV6}, []step{{"", homeV6, false}, {"10.2.0.2", homeV6, true}}},
		{"offline in between", [2]string{"192.168.1.5", homeV6}, []step{{"", "", false}, {"192.168.1.5", homeV6, false}}},
		{"VPN on and off", [2]string{"192.168.1.5", homeV6}, []step{{"10.2.0.2", "", true}, {"192.168.1.5", homeV6, true}}},
		{"VPN for IPv4 only", [2]string{"192.168.1.5", homeV6}, []step{{"10.2.0.2", homeV6, true}}},
		{"another Wi-Fi", [2]string{"192.168.1.5", homeV6}, []step{{"192.168.1.5", otherV6, true}}},
		{"another network, IPv6 only", [2]string{"", homeV6}, []step{{"", otherV6, true}}},
		{"to a network with IPv6 only", [2]string{"192.168.1.5", ""}, []step{{"", otherV6, true}}},
		{"VPN on an IPv6-only network", [2]string{"", homeV6}, []step{{"10.2.0.2", "", true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := Address{ip(tt.start[0]), ip(tt.start[1])}
			l := NewAt(func() Address { return now })
			moves := 0
			l.OnChange(func() { moves++ })
			for i, s := range tt.steps {
				before := moves
				now = Address{ip(s.v4), ip(s.v6)}
				l.Check()
				l.Check()
				want := before
				if s.moved {
					want++
				}
				assert.Equal(t, want, moves, "step %d", i+1)
			}
		})
	}
}

// Readings are compared in the order they were taken: one that was slow must
// not bring the old network back.
func TestAnOldReadingDoesNotUndoANewerOne(t *testing.T) {
	old, now := Address{V4: ip("10.2.0.2")}, Address{V4: ip("192.168.1.5")}
	reads := 0
	slow, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	l := NewAt(func() Address {
		mu.Lock()
		reads++
		n := reads
		mu.Unlock()
		if n == 2 {
			close(slow)
			<-release
			return old
		}
		if n == 1 {
			return old
		}
		return now
	})
	var moves atomic.Int32
	l.OnChange(func() { moves.Add(1) })
	var wg sync.WaitGroup
	wg.Go(l.Check)
	<-slow
	wg.Go(l.Check)
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	l.Check()
	assert.EqualValues(t, 1, moves.Load())
}

func TestALostConnectionIsNamed(t *testing.T) {
	for _, err := range []error{errMoved, errQuiet} {
		assert.ErrorIs(t, err, source.ErrNoConnection)
	}
}

func TestABodyThatStopsArrivingFails(t *testing.T) {
	srv, conns := muteServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		io.WriteString(w, "half.")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	l := quick(srv)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := l.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	conns.Mute()
	_, err = io.ReadAll(resp.Body)
	assert.ErrorIs(t, err, errQuiet)
}

func TestARateLimitHoldsTheNextRequests(t *testing.T) {
	tests := []struct {
		name, header string
		replies      int // refused in a row
		hold         time.Duration
	}{
		{"as long as asked", "120", 1, 2 * time.Minute},
		{"clamped", "86400", 1, maxHold},
		{"no header", "", 1, firstHold},
		{"no header again", "", 2, repeatHold},
		{"nonsense", "soon", 1, firstHold},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			var ok atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				if ok.Load() {
					return
				}
				w.Header().Set("Retry-After", tt.header)
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer srv.Close()
			l := quick(srv)
			now := time.Unix(1_800_000_000, 0)
			l.now = func() time.Time { return now }
			for i := range tt.replies {
				if i > 0 {
					now = now.Add(firstHold)
				}
				_, err := post(t, l, srv.URL)
				require.NoError(t, err)
			}
			sent := hits.Load()
			now = now.Add(tt.hold - time.Millisecond)
			_, err := post(t, l, srv.URL)
			assert.ErrorIs(t, err, source.ErrRateLimited)
			assert.Equal(t, sent, hits.Load(), "nothing is sent during the hold")

			ok.Store(true)
			due := source.WithUrgency(t.Context(), source.Due)
			req, err := http.NewRequestWithContext(due, http.MethodGet, srv.URL, nil)
			require.NoError(t, err)
			resp, err := l.RoundTrip(req)
			require.NoError(t, err, "what plays now may ask")
			resp.Body.Close()
			_, err = post(t, l, srv.URL)
			if strings.TrimLeft(tt.header, "0123456789") == "" && tt.header != "" {
				assert.ErrorIs(t, err, source.ErrRateLimited, "a wait the service named stands")
				now = now.Add(time.Millisecond)
				_, err = post(t, l, srv.URL)
			}
			assert.NoError(t, err)
		})
	}
}
