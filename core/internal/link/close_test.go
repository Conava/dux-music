package link

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A closed Link keeps no connection: not one dialed while it closed, and none
// for a request its owner still sends.
func TestAClosedLinkKeepsNoConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	dialing, dialed := make(chan struct{}), make(chan struct{})
	conns := make(chan net.Conn, 2)
	l := New(Tuned(func(tr *http.Transport) {
		tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			close(dialing)
			<-dialed
			c, err := (&net.Dialer{}).DialContext(context.WithoutCancel(ctx), network, address)
			conns <- c
			return c, err
		}
	}))
	get := func() error {
		resp, err := (&http.Client{Transport: l, Timeout: 5 * time.Second}).Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	failed := make(chan error, 1)
	go func() { failed <- get() }()
	<-dialing
	l.Close()
	close(dialed)
	assert.ErrorIs(t, <-failed, errClosed)
	c := <-conns
	_, err := c.Write([]byte("x"))
	assert.ErrorIs(t, err, net.ErrClosed)
	require.ErrorIs(t, get(), errClosed)
}
