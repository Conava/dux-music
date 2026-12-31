package link

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func network(def string, local ...string) Network {
	n := Network{Local: map[netip.Addr]bool{}}
	if def != "" {
		n.Default = Address{V4: ip(def)}
	}
	for _, a := range local {
		n.Local[ip(a)] = true
	}
	return n
}

func TestWhatTheWatchReactsTo(t *testing.T) {
	home := network("192.168.1.2", "192.168.1.2")
	vpn := network("192.168.1.2", "192.168.1.2", "10.8.0.2")
	tests := []struct {
		name  string
		steps []Network
		want  []bool // Moved of each change
	}{
		{"a docker bridge comes", []Network{home, network("192.168.1.2", "192.168.1.2", "172.17.0.1")}, nil},
		{"a full VPN on", []Network{home, network("10.8.0.2", "192.168.1.2", "10.8.0.2")}, []bool{true}},
		{"a split VPN off", []Network{vpn, home}, []bool{false}},
		{"offline, then back as before", []Network{home, network(""), home}, []bool{true}},
		{"offline only", []Network{home, network("")}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				events := make(chan struct{})
				next := 0
				var got []bool
				go Watch(t.Context(), events, func() (Network, error) {
					next++
					return tt.steps[next-1], nil
				}, func(c Change) { got = append(got, c.Moved) })
				for range tt.steps[1:] {
					events <- struct{}{}
					time.Sleep(2 * settle)
				}
				synctest.Wait()
				assert.Equal(t, tt.want, got)
				close(events)
			})
		})
	}
}

// A connection whose address went is closed, also while a reply is awaited on
// it; one whose address is still there goes on.
func TestOnlyConnectionsOfAGoneAddressAreClosed(t *testing.T) {
	// An address of its own: other tests may still hold connections of 127.0.0.1.
	ln, err := net.Listen("tcp", "127.0.0.77:0")
	require.NoError(t, err)
	defer ln.Close()
	c, err := (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 77)}}).Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	peer, err := ln.Accept()
	require.NoError(t, err)
	defer peer.Close()
	c = Tracked(c)
	defer c.Close()

	assert.Zero(t, Drop(func(a netip.Addr) bool { return a == ip("10.8.0.2") }))
	read := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		read <- err
	}()
	assert.Equal(t, 1, Drop(func(a netip.Addr) bool { return a == ip("127.0.0.77") }))
	select {
	case err := <-read:
		assert.ErrorIs(t, err, source.ErrNoConnection)
	case <-time.After(time.Second):
		t.Fatal("the read still waits")
	}
}

// A request on a pooled HTTP/2 connection that went silent fails and the pool
// lets the connection go, with no look at the addresses.
func TestASilentHTTP2ConnectionIsPinged(t *testing.T) {
	srv, conns := muteServer(t, true, func(http.ResponseWriter, *http.Request) {})
	tr := srv.Client().Transport.(*http.Transport).Clone()
	Tune(tr)
	require.Equal(t, pingAfter, tr.HTTP2.SendPingTimeout)
	tr.HTTP2.SendPingTimeout, tr.HTTP2.PingTimeout = 50*time.Millisecond, 50*time.Millisecond
	get := func() error {
		resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get(srv.URL)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
		return err
	}
	require.NoError(t, get())
	conns.Mute()
	time.Sleep(500 * time.Millisecond)
	assert.NoError(t, get(), "a new connection")
}

func TestTheKernelTellsWhoHoldsAGoneAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer c.Close()

	assert.True(t, Holds(os.Getpid(), func(a netip.Addr) bool { return a == ip("127.0.0.1") }))
	assert.False(t, Holds(os.Getpid(), func(a netip.Addr) bool { return a == ip("10.8.0.2") }))
}

// A request waiting on a connection that Drop closes is sent again, also when
// the way out is the same as before, as with a split VPN.
func TestARequestOnADroppedConnectionIsSentAgain(t *testing.T) {
	for name, h2 := range map[string]bool{"http/1.1": false, "http/2": true} {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			release := make(chan struct{})
			srv, _ := muteServer(t, h2, func(w http.ResponseWriter, _ *http.Request) {
				if hits.Add(1) == 1 {
					<-release
				}
				_, _ = io.WriteString(w, "ok")
			})
			defer close(release)
			l := quick(srv)
			l.silent, l.stall = time.Minute, time.Minute
			go func() {
				for hits.Load() == 0 {
					time.Sleep(time.Millisecond)
				}
				Drop(func(netip.Addr) bool { return true })
			}()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			require.NoError(t, err)
			resp, err := l.RoundTrip(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Equal(t, "ok", string(body))
		})
	}
}

// Without a default route, as at home without internet, a connection whose
// address went is closed all the same.
func TestAGoneAddressIsClosedWithoutAWayOut(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	c = Tracked(c)
	defer c.Close()
	steps := []Network{network("", "127.0.0.1", "192.168.1.2"), network("", "192.168.1.2")}
	events, got := make(chan struct{}, 1), make(chan Change, 1)
	read := 0
	go Watch(t.Context(), events, func() (Network, error) {
		read++
		return steps[min(read, len(steps))-1], nil
	}, func(c Change) { got <- c })
	events <- struct{}{}
	select {
	case ch := <-got:
		assert.True(t, ch.Offline)
		assert.Equal(t, 1, ch.Dropped)
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was closed")
	}
}

// A server that has the request and takes its time isn't asked a second time.
func TestASlowServerIsNotAskedTwice(t *testing.T) {
	var hits atomic.Int32
	srv, _ := muteServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 2 {
			time.Sleep(500 * time.Millisecond)
		}
		_, _ = io.WriteString(w, "ok")
	})
	l := quick(srv)
	for range 2 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		require.NoError(t, err)
		resp, err := l.RoundTrip(req)
		require.NoError(t, err)
		_, err = io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	assert.EqualValues(t, 2, hits.Load())
}
