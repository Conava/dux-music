// Package link is how the app talks to a server: its connections survive a
// change of network (a VPN, another Wi-Fi, resume from suspend), after which
// pooled ones stay silent until TCP gives up many minutes later.
package link

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	dialTimeout = 5 * time.Second
	// idleTimeout is short because a connection that slept through a change
	// of network is dead.
	idleTimeout = 10 * time.Second

	// A reused connection whose request is still unconfirmed after silent is
	// given up, and so is a body that stops arriving for stall. A server that
	// has the request and takes its time is waited for.
	silentAfter = 4 * time.Second
	stallAfter  = 10 * time.Second
	// tick is how often a request in flight looks for both.
	tick = time.Second

	// An HTTP/2 connection that brought nothing this long is pinged, and closed
	// when no answer comes in time.
	pingAfter   = 5 * time.Second
	pingTimeout = 5 * time.Second

	// Holds after a 429: what Retry-After may ask for, and the wait without
	// one, the first time and when the next request is refused too.
	maxHold    = 10 * time.Minute
	firstHold  = time.Second
	repeatHold = time.Minute
)

var (
	errMoved  = fmt.Errorf("%w: the network changed", source.ErrNoConnection)
	errQuiet  = fmt.Errorf("%w: the connection went silent", source.ErrNoConnection)
	errClosed = fmt.Errorf("%w: the connection was closed", source.ErrNoConnection)
)

// HeldError is a request not sent because the service asked to wait.
type HeldError struct{ After time.Duration }

func (e *HeldError) Error() string { return source.ErrRateLimited.Error() }
func (e *HeldError) Unwrap() error { return source.ErrRateLimited }

// HeldFor is read by source.HeldFor.
func (e *HeldError) HeldFor() time.Duration { return e.After }

// Address is how this machine reaches the internet: the source addresses the
// kernel picks. One that isn't valid is a protocol without a route.
type Address struct{ V4, V6 netip.Addr }

// v6Network is the part of an IPv6 address that names the network; the rest
// is made up by the machine and changes daily.
const v6Network = 64

// moved says whether now is another network than a. Where both have IPv4,
// IPv6 may come and go beside it; otherwise only the same IPv6 network on
// both sides says that nothing changed.
func (a Address) moved(now Address) bool {
	v6, _ := a.V6.Prefix(v6Network)
	same := v6.Contains(now.V6)
	if a.V4.IsValid() && now.V4.IsValid() {
		return a.V4 != now.V4 || a.V6.IsValid() && now.V6.IsValid() && !same
	}
	return !same
}

// merge is a after the same network now looks like now; a protocol that is
// missing for a moment keeps its address, to be compared with the next one.
func (a Address) merge(now Address) Address {
	if now.V4.IsValid() {
		a.V4 = now.V4
	}
	if now.V6.IsValid() {
		a.V6 = now.V6
	}
	return a
}

func (a Address) none() bool { return !a.V4.IsValid() && !a.V6.IsValid() }

// Link is an http.RoundTripper. It is safe for concurrent use.
type Link struct {
	address      func() Address
	now          func() time.Time
	silent, tick time.Duration
	stall        time.Duration
	// trust replaces the system's certificates in tests.
	trust *tls.Config
	// tune sets what a pool needs beyond the defaults.
	tune func(*http.Transport)
	// holding says requests are held back after a 429; posts are the paths
	// of POSTs that change nothing.
	holding bool
	posts   []string

	// checking is held while the address is read and compared, so that an
	// older reading can't follow a newer one.
	checking sync.Mutex

	mu      sync.Mutex
	seen    Address
	gen     *generation
	moves   atomic.Uint64
	closed  atomic.Bool
	holds   map[string]hold
	changed []func()
}

// generation is a connection pool. ctx ends when the network it was made on
// does; the pools of one network share it.
type generation struct {
	tr     *http.Transport
	ctx    context.Context
	cancel context.CancelFunc
}

type hold struct {
	until   time.Time
	strikes int
	// asked is a wait the service named itself.
	asked bool
}

// New returns a Link on the network as it is now.
func New(opts ...Option) *Link { return NewAt(localAddress, opts...) }

// NewAt is New with its own way to read the address.
func NewAt(address func() Address, opts ...Option) *Link {
	l := &Link{address: address, now: time.Now, silent: silentAfter, stall: stallAfter, tick: tick, holds: map[string]hold{}}
	for _, o := range opts {
		o(l)
	}
	l.seen, l.gen = l.address(), l.newGeneration()
	return l
}

// Option sets up a new Link.
type Option func(*Link)

// Tuned has tune set up every connection pool.
func Tuned(tune func(*http.Transport)) Option { return func(l *Link) { l.tune = tune } }

// HoldOn429 holds requests back after a service said there were too many.
func (l *Link) HoldOn429() { l.holding = true }

// ResendPosts names paths whose POSTs change nothing, so that they may be sent
// again like a GET.
func (l *Link) ResendPosts(paths ...string) { l.posts = paths }

func (l *Link) newGeneration() *generation {
	ctx, cancel := context.WithCancel(context.Background())
	return &generation{tr: l.newPool(), ctx: ctx, cancel: cancel}
}

func (l *Link) newPool() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: dialTimeout}).DialContext
	tr.TLSHandshakeTimeout = dialTimeout
	tr.IdleConnTimeout = idleTimeout
	if l.trust != nil {
		tr.TLSClientConfig = l.trust
	}
	if l.tune != nil {
		l.tune(tr)
	}
	Tune(tr)
	// Go finishes a dial nobody waits for any more and pools the connection.
	dial := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err == nil && l.closed.Load() {
			_ = c.Close()
			return nil, errClosed
		}
		return c, err
	}
	return tr
}

// Close ends the Link: it sends nothing more, and no connection of it stays
// once its request is over.
func (l *Link) Close() {
	l.closed.Store(true)
	l.CloseIdleConnections()
}

// CloseIdleConnections drops the pooled connections nothing uses.
func (l *Link) CloseIdleConnections() { l.current().tr.CloseIdleConnections() }

// translated holds the made-up IPv4 addresses of a host on an IPv6-only
// network (464XLAT), the same on each of them.
var translated = netip.MustParsePrefix("192.0.0.0/29")

// localAddress reads the Address. Connecting a UDP socket sends nothing; both
// targets are documentation addresses.
func localAddress() Address {
	source := func(network, target string) netip.Addr {
		c, err := net.Dial(network, target)
		if err != nil {
			return netip.Addr{}
		}
		defer c.Close()
		a, ok := c.LocalAddr().(*net.UDPAddr)
		if !ok {
			return netip.Addr{}
		}
		return a.AddrPort().Addr().Unmap().WithZone("")
	}
	a := Address{V4: source("udp4", "192.0.2.1:9"), V6: source("udp6", "[2001:db8::1]:9")}
	if a.V4.IsValid() && translated.Contains(a.V4) {
		a.V4 = netip.Addr{}
	}
	return a
}

// OnChange registers fn to run after the network changed, on the goroutine
// that noticed; it must not call Check. Register before the first request.
func (l *Link) OnChange(fn func()) { l.changed = append(l.changed, fn) }

// Check looks whether the network changed since the last look. If so, the
// requests in flight are cut off, the pool starts empty and holds end.
func (l *Link) Check() {
	l.checking.Lock()
	defer l.checking.Unlock()
	now := l.address()
	if now.none() {
		return // offline; what comes back may be the same network
	}
	l.mu.Lock()
	if l.seen.none() || !l.seen.moved(now) {
		l.seen = l.seen.merge(now)
		l.mu.Unlock()
		return
	}
	old := l.gen
	l.seen, l.gen = now, l.newGeneration()
	clear(l.holds)
	l.mu.Unlock()
	l.moves.Add(1)
	old.cancel()
	old.tr.CloseIdleConnections()
	for _, fn := range l.changed {
		fn()
	}
}

// Moves counts the changes of network noticed so far.
func (l *Link) Moves() uint64 { return l.moves.Load() }

type onceKey struct{}

// Once marks a request that must not be sent a second time, as the service
// would count it twice.
func Once(ctx context.Context) context.Context { return context.WithValue(ctx, onceKey{}, true) }

// Watch checks the network until stop is called, for work in flight that
// sends no request itself.
func (l *Link) Watch() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		t := time.NewTicker(l.tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				l.Check()
			}
		}
	}()
	return cancel
}

func (l *Link) current() *generation {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gen
}

// retire starts an empty pool, unless that happened since g. Requests in
// flight on g go on: only one of its connections is known to be dead.
func (l *Link) retire(g *generation) {
	l.mu.Lock()
	if l.gen == g {
		l.gen = &generation{tr: l.newPool(), ctx: g.ctx, cancel: g.cancel}
	}
	l.mu.Unlock()
	g.tr.CloseIdleConnections()
}

// holdKey groups the hosts that limit requests together.
func holdKey(host string) string {
	host = strings.ToLower(host)
	if host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") {
		return "youtube.com"
	}
	return host
}

func (l *Link) held(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.holds[key].until.Sub(l.now())
}

// note reads what a reply says about the rate limit.
func (l *Link) note(key string, resp *http.Response) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.holds[key]
	if resp.StatusCode != http.StatusTooManyRequests {
		// One route that answers doesn't take back what another was told.
		if resp.StatusCode < http.StatusBadRequest && (!h.asked || !l.now().Before(h.until)) {
			delete(l.holds, key)
		}
		return
	}
	h.strikes++
	wait, ok := RetryAfter(resp.Header)
	if h.asked && l.now().Before(h.until) && (!ok || l.now().Add(wait).Before(h.until)) {
		l.holds[key] = h
		return // the longer wait stands
	}
	h.asked = ok
	switch {
	case ok:
		wait = min(wait, maxHold)
	case h.strikes == 1:
		wait = firstHold
	default:
		wait = repeatHold
	}
	h.until = l.now().Add(wait)
	l.holds[key] = h
}

// RetryAfter is the wait in seconds a reply asks for, if it names one.
func RetryAfter(h http.Header) (time.Duration, bool) {
	secs, err := strconv.ParseInt(strings.TrimSpace(h.Get("Retry-After")), 10, 32)
	if err != nil || secs < 1 {
		return 0, false
	}
	return time.Duration(secs) * time.Second, true
}

func (l *Link) repeatable(req *http.Request) bool {
	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		return true
	}
	return req.GetBody != nil && slices.Contains(l.posts, req.URL.Path)
}

// RoundTrip implements http.RoundTripper. A request cut off before its reply,
// and a repeatable one that never arrived, is sent once more on a new
// connection. One the player needs now passes a
// hold; its caller limits how often that happens.
func (l *Link) RoundTrip(req *http.Request) (*http.Response, error) {
	if l.closed.Load() {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, errClosed
	}
	l.Check()
	key := holdKey(req.URL.Hostname())
	if wait := l.held(key); l.holding && wait > 0 && source.UrgencyOf(req.Context()) < source.Due {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, &HeldError{After: wait}
	}
	for again := l.repeatable(req) && req.Context().Value(onceKey{}) == nil; ; again = false {
		resp, err := l.send(req, again)
		if err == nil {
			if l.holding {
				l.note(key, resp)
			}
			return resp, nil
		}
		if !again || !errors.Is(err, errMoved) && !errors.Is(err, errQuiet) && !errors.Is(err, errGone) {
			return nil, err
		}
		if req.GetBody != nil {
			body, berr := req.GetBody()
			if berr != nil {
				return nil, err
			}
			req = req.Clone(req.Context())
			req.Body = body
		}
	}
}

// send makes one attempt. With impatient it gives up on a reused connection
// that stays silent.
func (l *Link) send(req *http.Request, impatient bool) (*http.Response, error) {
	g := l.current()
	ctx, cancel := context.WithCancelCause(req.Context())
	unhook := context.AfterFunc(g.ctx, func() { cancel(errMoved) })
	x := &exchange{link: l, ctx: ctx, end: func() { unhook(); cancel(nil) }}
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) {
		x.arrived()
		if i.Reused && impatient {
			x.asking.Store(&i.Conn)
			x.await(l.silent)
		}
	}})
	go x.watch(cancel)
	resp, err := g.tr.RoundTrip(req.WithContext(traced))
	x.arrived()
	if err != nil {
		if cause := context.Cause(ctx); errors.Is(cause, errMoved) || errors.Is(cause, errQuiet) {
			err = cause
		}
		x.end()
		// Unless the caller just left, the connection can't be trusted.
		if !errors.Is(req.Context().Err(), context.Canceled) {
			l.retire(g)
		}
		return nil, err
	}
	x.body, x.pool = resp.Body, g.tr
	resp.Body = x
	return resp, nil
}

// exchange is one request in flight and then the body of its reply.
type exchange struct {
	link *Link
	ctx  context.Context
	end  func()
	body io.ReadCloser
	pool *http.Transport
	// deadline is when the wait for bytes turns into silence; nil while
	// nothing is awaited, as when a reader is slow.
	deadline atomic.Pointer[time.Time]
	// asking is the reused connection a reply is awaited on.
	asking atomic.Pointer[net.Conn]
}

func (x *exchange) await(d time.Duration) {
	t := time.Now().Add(d)
	x.deadline.Store(&t)
}

func (x *exchange) arrived() {
	x.deadline.Store(nil)
	x.asking.Store(nil)
}

func (x *exchange) watch(cancel context.CancelCauseFunc) {
	t := time.NewTicker(x.link.tick)
	defer t.Stop()
	for {
		select {
		case <-x.ctx.Done():
			return
		case <-t.C:
		}
		x.link.Check()
		if d := x.deadline.Load(); d != nil && time.Now().After(*d) {
			// The server has the request: it works on it, and isn't asked twice.
			// A connection that dies from here on is the ping's or Drop's.
			if c := x.asking.Load(); c != nil && !Unsent(*c) {
				x.deadline.CompareAndSwap(d, nil)
				continue
			}
			cancel(errQuiet)
			return
		}
	}
}

func (x *exchange) Read(p []byte) (int, error) {
	x.await(x.link.stall)
	n, err := x.body.Read(p)
	x.arrived()
	if err != nil && err != io.EOF {
		if cause := context.Cause(x.ctx); errors.Is(cause, errMoved) || errors.Is(cause, errQuiet) {
			err = cause
		}
	}
	return n, err
}

func (x *exchange) Close() error {
	err := x.body.Close()
	x.end()
	// A request under way at Close has just handed its connection back.
	if x.link.closed.Load() {
		x.pool.CloseIdleConnections()
	}
	return err
}
