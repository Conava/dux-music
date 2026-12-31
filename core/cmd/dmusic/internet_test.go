package main

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/lyrics"
	"github.com/duxlabs-dev/dux-music/core/internal/netproxy"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// The journeys' internet is a proxy in the test process: every name a test
// serves is answered by its handler, any other one is unreachable. Loopback
// is dialled as usual.
var web = &fakeWeb{hosts: map[string]*fakeHost{}}

type fakeWeb struct {
	mu    sync.Mutex
	hosts map[string]*fakeHost
	safe  *httptest.Server
	conns []net.Conn
}

type fakeHost struct {
	handler http.Handler
	down    bool
	asked   []string
}

// installWeb makes the fake internet the proxy of the process. Call it once,
// before the tests.
func installWeb() {
	// The fake internet is up whatever the machine's interfaces say.
	lyrics.Online = func() bool { return true }
	proxy := httptest.NewServer(web)
	web.safe = httptest.NewTLSServer(web)
	for _, name := range []string{"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy", "http_proxy", "https_proxy"} {
		_ = os.Unsetenv(name)
	}
	_ = os.Setenv("HTTP_PROXY", proxy.URL)
	_ = os.Setenv("HTTPS_PROXY", proxy.URL)
	// Go reads the proxy variables once. Read them now, or the first daemon's
	// forwarder stays the proxy of every later one.
	_, _ = http.ProxyFromEnvironment(httptest.NewRequest(http.MethodGet, "https://example.invalid", nil))
	// The daemon's proxy setting read them before this, at package start.
	netproxy.Default = netproxy.New()
	// The certificate is the test server's own, for names it wasn't made for.
	// A client with a transport of its own refuses it and stays off the net.
	http.DefaultTransport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
}

func (w *fakeWeb) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	name, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		name = r.Host
	}
	w.mu.Lock()
	h := w.hosts[name]
	var handler http.Handler
	if h != nil && !h.down {
		handler = h.handler
		if r.Method != http.MethodConnect {
			h.asked = append(h.asked, r.URL.RequestURI())
		}
	}
	w.mu.Unlock()
	switch {
	case handler == nil:
		http.Error(rw, "unreachable", http.StatusBadGateway)
	case r.Method == http.MethodConnect:
		w.tunnel(rw)
	default:
		handler.ServeHTTP(rw, r)
	}
}

// tunnel passes an https connection on to the TLS end of the fakes.
func (w *fakeWeb) tunnel(rw http.ResponseWriter) {
	to, err := net.Dial("tcp", w.safe.Listener.Addr().String())
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadGateway)
		return
	}
	from, _, err := rw.(http.Hijacker).Hijack()
	if err != nil {
		_ = to.Close()
		return
	}
	w.mu.Lock()
	w.conns = append(w.conns, from, to)
	w.mu.Unlock()
	_, _ = io.WriteString(from, "HTTP/1.1 200 OK\r\n\r\n")
	go func() {
		_, _ = io.Copy(to, from)
		_ = to.Close()
	}()
	go func() {
		_, _ = io.Copy(from, to)
		_ = from.Close()
	}()
}

// serve makes handler the server called name until the test ends.
func (w *fakeWeb) serve(t *testing.T, name string, handler http.Handler) {
	t.Helper()
	w.mu.Lock()
	w.hosts[name] = &fakeHost{handler: handler}
	w.mu.Unlock()
	t.Cleanup(func() {
		w.mu.Lock()
		delete(w.hosts, name)
		w.mu.Unlock()
		w.drop()
	})
}

// drop closes every https connection made so far.
func (w *fakeWeb) drop() {
	w.mu.Lock()
	for _, c := range w.conns {
		_ = c.Close()
	}
	w.conns = nil
	w.mu.Unlock()
	w.safe.CloseClientConnections()
}

// setDown takes a server off the network or brings it back.
func (w *fakeWeb) setDown(name string, down bool) {
	w.mu.Lock()
	w.hosts[name].down = down
	w.mu.Unlock()
	w.drop()
}

// asked counts the requests to name whose path and query hold part.
func (w *fakeWeb) asked(name, part string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.hosts[name]
	if h == nil {
		return 0
	}
	return len(slices.DeleteFunc(slices.Clone(h.asked), func(uri string) bool { return !strings.Contains(uri, part) }))
}

// server is a fake of a server the user names: a loopback address of its own,
// which the app reaches with whatever transport it builds.
type server struct {
	URL string
	srv *httptest.Server
	// conns can be left as their interface going away leaves them.
	conns *testenv.MuteListener
	mu    sync.Mutex
	down  bool
	uris  []string
	// answers holds the paths answered by the test instead of the fake.
	answers map[string]string
	// hung is a path left without a reply until release closes.
	hung    string
	release chan struct{}
}

func newServer(t testing.TB, handler http.Handler) *server {
	s := &server{}
	s.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		down := s.down
		if !down {
			s.uris = append(s.uris, r.URL.RequestURI())
		}
		s.mu.Unlock()
		if down {
			// Reset, as a network that is gone: a plain hang-up reads as a broken server.
			if conn, _, err := rw.(http.Hijacker).Hijack(); err == nil {
				_ = conn.(interface{ NetConn() net.Conn }).NetConn().(*net.TCPConn).SetLinger(0)
				_ = conn.Close()
			}
			return
		}
		s.mu.Lock()
		body, set := s.answers[r.URL.Path]
		hung, release := s.hung, s.release
		s.mu.Unlock()
		if hung != "" && r.URL.Path == hung {
			<-release
			return
		}
		if set {
			_, _ = io.WriteString(rw, body)
			return
		}
		handler.ServeHTTP(rw, r)
	}))
	s.conns = &testenv.MuteListener{Listener: s.srv.Listener}
	s.srv.Listener = s.conns
	s.srv.Start()
	t.Cleanup(s.srv.Close)
	s.URL = s.srv.URL
	return s
}

// setDown takes the server off the network or brings it back.
func (s *server) setDown(down bool) {
	s.mu.Lock()
	s.down = down
	s.mu.Unlock()
	s.srv.CloseClientConnections()
}

// asked counts the requests whose path and query hold part.
func (s *server) asked(part string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, uri := range s.uris {
		if strings.Contains(uri, part) {
			n++
		}
	}
	return n
}

// answer makes the server reply with body to every request for path.
func (s *server) answer(path, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answers == nil {
		s.answers = map[string]string{}
	}
	s.answers[path] = body
}

// hang stops the server answering path, until the test ends.
func (s *server) hang(t testing.TB, path string) {
	release := make(chan struct{})
	s.mu.Lock()
	s.hung, s.release = path, release
	s.mu.Unlock()
	t.Cleanup(func() { close(release) })
}
