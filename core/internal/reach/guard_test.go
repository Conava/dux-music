package reach

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// abroad is a plain server's URL under a name that isn't recognized as
// loopback, so it counts as an address on the network.
func abroad(s *httptest.Server) string {
	return strings.Replace(s.URL, "127.0.0.1", "0.0.0.0", 1)
}

func onNetwork(t *testing.T, name *string) {
	old := CurrentNetwork
	CurrentNetwork = func() string { return *name }
	t.Cleanup(func() { CurrentNetwork = old })
}

func TestHeadersNeverGoOverPlainHTTPToAnotherMachine(t *testing.T) {
	var leaked atomic.Bool
	stranger := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "" {
			leaked.Store(true)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer stranger.Close()
	away := plain(t, "a")
	network := "home"
	onNetwork(t, &network)
	for name, second := range map[string]string{"one address": "", "two addresses": away.URL} {
		t.Run(name, func(t *testing.T) {
			c := connect(t, Options{Primary: abroad(stranger), Second: second, Headers: http.Header{"X-Key": {"s3cret"}}})
			_, _ = get(c, abroad(stranger), "/data")
			c.CheckAddresses(t.Context())
			assert.False(t, leaked.Load(), "a plain http address got the header")
		})
	}
}

func TestThePlainAddressIsUsedOnlyOnTheNetworkWhereItWasConfirmed(t *testing.T) {
	home := plain(t, "a")
	cert, print := selfSigned(t)
	away := secure(t, "a", cert, tls.NoClientCert)
	o := Options{Primary: abroad(home.Server), Second: away.URL, Trust: map[string]string{away.Listener.Addr().String(): print}}
	network := "home"
	onNetwork(t, &network)

	c := connect(t, o)
	// Confirmed where the network can't be told apart: the server is known,
	// no network is.
	network = ""
	c.ConfirmNetwork(t.Context(), false)
	network = "home"
	got, err := get(c, o.Primary, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+away.URL, got, "not confirmed anywhere yet")
	assert.Empty(t, home.requests("/data"))

	c.ConfirmNetwork(t.Context(), false)
	got, err = get(c, o.Primary, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+home.URL, got)

	// The network changes without a signal reaching the connection.
	for _, elsewhere := range []string{"cafe", ""} {
		network = elsewhere
		asked := len(home.requests("/data")) + len(home.requests("/id"))
		got, err = get(c, o.Primary, "/data?password=pw")
		require.NoError(t, err)
		assert.Equal(t, "from "+away.URL, got, "network %q", elsewhere)
		c.CheckAddresses(t.Context())
		assert.Equal(t, asked, len(home.requests("/data"))+len(home.requests("/id")), "nothing went to the plain address")
	}

	network = "home"
	c.NetworkChanged()
	got, err = get(c, o.Primary, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+home.URL, got)
}

// held is an Identify whose first call waits for release and then fails.
func held(release <-chan struct{}) (Identify, *atomic.Int32) {
	var calls atomic.Int32
	return func(ctx context.Context, hc *http.Client, base *url.URL) (string, error) {
		if calls.Add(1) > 1 {
			return identify(ctx, hc, base)
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "", io.ErrUnexpectedEOF
	}, &calls
}

func holding(t *testing.T, release <-chan struct{}) (*Conn, string, *atomic.Int32) {
	home, away := plain(t, "a"), plain(t, "a")
	id, calls := held(release)
	c, err := New(Options{Primary: home.URL, Second: away.URL, Identify: id, StatePath: t.TempDir() + "/s", Key: "held"})
	require.NoError(t, err)
	t.Cleanup(c.Close)
	return c, home.URL, calls
}

func TestACheckTheNetworkChangedUnderLeavesNoFailure(t *testing.T) {
	release := make(chan struct{})
	c, home, calls := holding(t, release)
	done := make(chan error, 1)
	go func() {
		_, err := get(c, home, "/data")
		done <- err
	}()
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 2*time.Second, time.Millisecond)
	c.NetworkChanged()
	close(release)
	require.NoError(t, <-done, "the waiting request is checked again")
	got, err := get(c, home, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+home, got, "the old check's failure was dropped")
}

func TestACheckHoldsNobodyWhoGivesUp(t *testing.T) {
	release := make(chan struct{})
	c, home, calls := holding(t, release)
	t.Cleanup(func() { close(release) })
	go func() { _, _ = get(c, home, "/data") }()
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 2*time.Second, time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, home+"/data", nil)
	require.NoError(t, err)
	start := time.Now()
	_, err = c.Client().Do(req)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.EqualValues(t, 1, calls.Load(), "one check is shared")
}

func TestTheSecondAddressStaysAgainForAWhile(t *testing.T) {
	old := tryFirst
	tryFirst = 500 * time.Millisecond
	t.Cleanup(func() { tryFirst = old })
	home, away := plain(t, "a"), plain(t, "a")
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	_, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	home.down.Store(true)
	_, err = get(c, home.URL, "/data")
	require.NoError(t, err)
	time.Sleep(600 * time.Millisecond)
	_, err = get(c, home.URL, "/data")
	require.NoError(t, err)
	// Only tryFirst can ask a working address again this soon.
	asked := len(away.requests("/id"))
	for range 5 {
		_, err = get(c, home.URL, "/data")
		require.NoError(t, err)
	}
	assert.Equal(t, asked, len(away.requests("/id")))
}

func TestAMarkedGetIsNotSentTwice(t *testing.T) {
	home, away := plain(t, "a"), plain(t, "a")
	c := connect(t, Options{Primary: home.URL, Second: away.URL})
	_, err := get(c, home.URL, "/data")
	require.NoError(t, err)
	home.down.Store(true)
	req, err := http.NewRequestWithContext(source.ForChange(t.Context()), http.MethodGet, home.URL+"/star", nil)
	require.NoError(t, err)
	_, err = c.Client().Do(req)
	require.Error(t, err)
	assert.Empty(t, away.requests("/star"), "the first server may have taken it")
}

func TestAStreamAddressDoesNotTakeOverTheRelay(t *testing.T) {
	a, b := newFiles(t), newFiles(t)
	inUse := connect(t, Options{Primary: a.URL, Headers: http.Header{"X-Key": {"v"}}})
	u, err := inUse.Stream(t.Context(), a.URL+"/rest/stream", nil)
	require.NoError(t, err)
	// Built to check a config: never started.
	trial, err := New(Options{Primary: b.URL, Headers: http.Header{"X-Key": {"w"}}, Key: "lib"})
	require.NoError(t, err)
	_, err = trial.Stream(t.Context(), b.URL+"/rest/stream", nil)
	require.NoError(t, err)
	b.Close()
	resp, got := fetch(t, u, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Len(t, got, len(song))
}

func TestARefusalAndAWantedClientCertificateAreTold(t *testing.T) {
	answering := func(status int, body string) error {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		defer s.Close()
		resp, err := http.Get(s.URL)
		require.NoError(t, err)
		defer resp.Body.Close()
		return Answered(resp)
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		assert.ErrorIs(t, answering(status, ""), ErrRefused)
	}
	nginx := "<html><head><title>400 No required SSL certificate was sent</title></head></html>"
	assert.ErrorIs(t, answering(http.StatusBadRequest, nginx), ErrNeedsClientCert)
	assert.ErrorIs(t, answering(http.StatusBadRequest, "no"), source.ErrNotRecognized)
	assert.NoError(t, answering(http.StatusOK, ""))

	cert, print := selfSigned(t)
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		s := httptest.NewUnstartedServer(http.NotFoundHandler())
		s.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAnyClientCert, MaxVersion: version}
		s.StartTLS()
		c := connect(t, Options{Primary: s.URL, Trust: map[string]string{s.Listener.Addr().String(): print}})
		_, err := get(c, s.URL, "/data")
		assert.ErrorIs(t, err, ErrNeedsClientCert, tls.VersionName(version))
		s.Close()
	}
	_, err := get(connect(t, Options{Primary: "http://127.0.0.1:1"}), "http://127.0.0.1:1", "/data")
	assert.NotErrorIs(t, err, ErrNeedsClientCert)
}

// Adding the second address away from home is the likeliest moment: nothing
// has said who the server is yet, and the certificate does.
func TestAnHTTPSAddressSaysWhoTheServerIsWhileThePlainOneIsHeldBack(t *testing.T) {
	cert, print := selfSigned(t)
	away := secure(t, "a", cert, tls.NoClientCert)
	network := "cafe"
	onNetwork(t, &network)
	other := plain(t, "b")
	o := Options{Primary: abroad(other.Server), Second: away.URL, Trust: map[string]string{away.Listener.Addr().String(): print}}
	c := connect(t, o)

	got, err := get(c, o.Primary, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+away.URL, got)
	assert.Empty(t, other.requests("/data"), "nothing goes to the plain address unasked")

	// The address the user signed in at outranks what the second one said,
	// once the user says so.
	assert.ErrorIs(t, c.ConfirmNetwork(t.Context(), false), ErrOtherServer, "saving is not that word")
	require.NoError(t, c.ConfirmNetwork(t.Context(), true))
	got, err = get(c, o.Primary, "/data")
	require.NoError(t, err)
	assert.Equal(t, "from "+other.URL, got)
}

func TestANetworkThatCantBeToldIsNotAskedForEveryRequest(t *testing.T) {
	cert, print := selfSigned(t)
	away := secure(t, "a", cert, tls.NoClientCert)
	var asked atomic.Int32
	old := CurrentNetwork
	CurrentNetwork = func() string { asked.Add(1); return "" }
	t.Cleanup(func() { CurrentNetwork = old })
	c := connect(t, Options{Primary: "http://0.0.0.0:1", Second: away.URL, Trust: map[string]string{away.Listener.Addr().String(): print}})
	for range 5 {
		_, err := get(c, "http://0.0.0.0:1", "/data")
		require.NoError(t, err)
	}
	assert.EqualValues(t, 1, asked.Load())
	c.NetworkChanged()
	_, err := get(c, "http://0.0.0.0:1", "/data")
	require.NoError(t, err)
	assert.EqualValues(t, 2, asked.Load())
}

// Home and work both stay, without the list growing for every place visited.
func TestTheLastFewConfirmedNetworksKeepThePlainAddress(t *testing.T) {
	home := plain(t, "a")
	cert, print := selfSigned(t)
	away := secure(t, "a", cert, tls.NoClientCert)
	network := ""
	onNetwork(t, &network)
	c := connect(t, Options{Primary: abroad(home.Server), Second: away.URL, Trust: map[string]string{away.Listener.Addr().String(): print}})
	confirm := func(names ...string) {
		for _, network = range names {
			c.NetworkChanged()
			require.NoError(t, c.ConfirmNetwork(t.Context(), false))
		}
	}
	used := func(name string) bool {
		network = name
		c.NetworkChanged()
		return !c.OtherNetwork()
	}
	confirm("home", "work", "b", "c", "d")
	assert.True(t, used("home"))
	confirm("home", "e")
	assert.True(t, used("home"), "confirming again keeps it")
	assert.False(t, used("work"), "the one confirmed longest ago went")
	for _, name := range []string{"b", "c", "d", "e"} {
		assert.True(t, used(name), name)
	}
}
