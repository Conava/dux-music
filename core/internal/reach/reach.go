// Package reach connects a server library to its server: a second address for
// when the first doesn't answer, certificates accepted by fingerprint, a
// client certificate and extra request headers. Sources keep building their
// requests for the first address; a Conn sends them where the server is.
package reach

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/atomicfile"
	"github.com/Conava/dux-music/core/internal/logtext"
	"github.com/Conava/dux-music/core/internal/source"
)

var (
	// ErrOtherServer is an address where another server answers.
	ErrOtherServer = errors.New("another server answers at this address")
	// ErrUnknownServer is a second address that can't be checked, because the
	// first one has never answered.
	ErrUnknownServer = errors.New("the second address can't be checked until the first has answered once")
	// ErrPlainSecond is a second address over plain http. Nothing proves who
	// listens there, and a move to it would send the sign-in by itself.
	ErrPlainSecond = errors.New("a second address has to use https")
	// errRefused is a check answered with 401 or 403, as a proxy that wants
	// the extra headers does.
	errRefused = errors.New("the address refused the check")
)

// Variables so tests can shorten them.
var (
	checkTimeout = 5 * time.Second
	dialTimeout  = 4 * time.Second
	// An address that didn't answer is left alone this long, doubling up to
	// the second value, until the network changes.
	firstWait = 15 * time.Second
	lastWait  = 10 * time.Minute
	// A plain http address proves nothing by itself, so it is checked again
	// before use once it has been this long.
	recheckPlain = 30 * time.Second
	// The first address is tried again this long after the second took over.
	tryFirst = 10 * time.Minute
)

// Identify asks the server at base who it is, without signing in. It returns
// Answered's error for a refused request.
type Identify func(ctx context.Context, hc *http.Client, base *url.URL) (string, error)

// Answered is the error of an Identify request by its status.
func Answered(status int) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return errRefused
	}
	return source.ErrNotRecognized
}

// Options say how a library reaches its server.
type Options struct {
	Primary, Second string
	// Trust maps host:port to an accepted certificate's fingerprint.
	Trust   map[string]string
	Cert    *tls.Certificate
	Headers http.Header
	// Identify and StatePath are needed with a second address.
	Identify  Identify
	StatePath string
	// Key names the library for its relayed streams.
	Key string
}

type address struct {
	url *url.URL
	tr  *http.Transport
	// until and wait say when an address that didn't answer is asked again.
	until time.Time
	wait  time.Duration
	err   error
}

// Conn is one library's connection. It is safe for concurrent use.
type Conn struct {
	opts  Options
	addrs []*address

	// picking runs one check at a time.
	picking sync.Mutex

	mu      sync.Mutex
	active  int // -1 before a check
	checked time.Time
	since   time.Time
	pending map[int]source.Certificate
}

// New checks the options; it does no network I/O.
func New(o Options) (*Conn, error) {
	c := &Conn{opts: o, active: -1, pending: map[int]source.Certificate{}}
	for _, raw := range []string{o.Primary, o.Second} {
		if raw == "" {
			continue
		}
		u, err := source.ServerURL(raw)
		if err != nil {
			return nil, err
		}
		if len(c.addrs) > 0 && u.Scheme != "https" && !loopback(u.Hostname()) {
			return nil, ErrPlainSecond
		}
		c.addrs = append(c.addrs, &address{url: u})
	}
	if len(c.addrs) == 0 {
		return nil, source.ErrBadAddress
	}
	for _, a := range c.addrs {
		a.tr = c.transport(a.url)
	}
	return c, nil
}

// loopback says whether a host is this machine, where plain http leaves no
// network.
func loopback(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// HostPort is the address an accepted certificate belongs to.
func HostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// Fingerprint reads a SHA-256 fingerprint as people write it, "" when it is
// none.
func Fingerprint(s string) string {
	s = strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(s))
	if b, err := hex.DecodeString(s); err != nil || len(b) != sha256.Size {
		return ""
	}
	return s
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

func (c *Conn) transport(u *url.URL) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = checkTimeout
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.opts.Cert != nil {
		cfg.Certificates = []tls.Certificate{*c.opts.Cert}
	}
	hostPort, host := HostPort(u), u.Hostname()
	if pin := c.opts.Trust[hostPort]; pin != "" {
		// Go's check is replaced by the same one plus the accepted
		// certificate; nothing else passes.
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server sent no certificate")
			}
			leaf := cs.PeerCertificates[0]
			got := fingerprint(leaf)
			if got == pin {
				return nil
			}
			between := x509.NewCertPool()
			for _, cert := range cs.PeerCertificates[1:] {
				between.AddCert(cert)
			}
			_, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: between})
			if err == nil {
				return nil
			}
			return &source.CertificateError{Certificate: source.Certificate{Address: hostPort, Fingerprint: got, Changed: true}, Err: err}
		}
	}
	tr.TLSClientConfig = cfg
	return tr
}

// certificate turns a failed verification into the error that names the
// certificate.
func certificate(u *url.URL, err error) error {
	var named *source.CertificateError
	var failed *tls.CertificateVerificationError
	if errors.As(err, &named) || !errors.As(err, &failed) || len(failed.UnverifiedCertificates) == 0 {
		return err
	}
	return &source.CertificateError{Certificate: source.Certificate{Address: HostPort(u),
		Fingerprint: fingerprint(failed.UnverifiedCertificates[0])}, Err: err}
}

// Client sends requests made for the first address. It never follows a
// redirect to another origin.
func (c *Conn) Client() *http.Client {
	return &http.Client{Transport: c, Timeout: source.CallTimeout, CheckRedirect: source.SameOrigin}
}

// NetworkChanged forgets which address works and which didn't answer.
func (c *Conn) NetworkChanged() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.active = -1
	for _, a := range c.addrs {
		a.until, a.wait, a.err = time.Time{}, 0, nil
	}
	c.mu.Unlock()
	c.closeIdle()
}

func (c *Conn) closeIdle() {
	for _, a := range c.addrs {
		a.tr.CloseIdleConnections()
	}
}

// Close drops idle connections and the relayed streams' way in.
func (c *Conn) Close() {
	if c == nil {
		return
	}
	c.unrelay()
	c.closeIdle()
}

// PendingCertificate is one an address presented and wasn't accepted.
func (c *Conn) PendingCertificate() (source.Certificate, bool) {
	if c == nil {
		return source.Certificate{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.addrs {
		if cert, ok := c.pending[i]; ok {
			return cert, true
		}
	}
	return source.Certificate{}, false
}

func (c *Conn) note(i int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var cert *source.CertificateError
	switch {
	case errors.As(err, &cert):
		c.pending[i] = cert.Certificate
	case err == nil:
		delete(c.pending, i)
	}
}

// CheckAddresses asks every address now, so a certificate to accept is known
// before its address is needed.
func (c *Conn) CheckAddresses(ctx context.Context) {
	if c == nil {
		return
	}
	c.picking.Lock()
	defer c.picking.Unlock()
	if len(c.addrs) < 2 {
		return
	}
	for i := range c.addrs {
		if err := c.check(ctx, i); err != nil {
			log.Infof("check %s: %s", HostPort(c.addrs[i].url), logtext.Clean(err.Error()))
		}
	}
}

// pick is the address to use: the first that answers as the server.
func (c *Conn) pick(ctx context.Context) (int, error) {
	if len(c.addrs) < 2 {
		return 0, nil
	}
	c.picking.Lock()
	defer c.picking.Unlock()
	c.mu.Lock()
	i, checked, since := c.active, c.checked, c.since
	c.mu.Unlock()
	if i > 0 && time.Since(since) > tryFirst {
		i = -1
	}
	if i >= 0 && (c.addrs[i].url.Scheme == "https" || time.Since(checked) < recheckPlain) {
		return i, nil
	}
	var failed error
	for i, a := range c.addrs {
		c.mu.Lock()
		until, err := a.until, a.err
		c.mu.Unlock()
		if !time.Now().Before(until) {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			err = c.check(ctx, i)
		}
		if err == nil {
			c.use(i)
			return i, nil
		}
		// A certificate to accept or a wrong server says more than a dead
		// address.
		var cert *source.CertificateError
		if failed == nil || errors.As(err, &cert) || errors.Is(err, ErrOtherServer) || errors.Is(err, ErrUnknownServer) {
			failed = err
		}
	}
	return 0, failed
}

func (c *Conn) use(i int) {
	c.mu.Lock()
	moved := c.active != i
	if moved {
		c.since = time.Now()
	}
	c.active, c.checked = i, time.Now()
	c.mu.Unlock()
	if moved {
		log.Debugf("reaching the server at %s", HostPort(c.addrs[i].url))
	}
}

// lose makes the next request check the addresses again.
func (c *Conn) lose(i int) {
	c.mu.Lock()
	if c.active == i {
		c.active = -1
	}
	c.mu.Unlock()
	c.addrs[i].tr.CloseIdleConnections()
}

type known struct {
	Primary  string `json:"primary"`
	Identity string `json:"identity"`
}

func (c *Conn) identity() (string, bool) {
	data, err := os.ReadFile(c.opts.StatePath)
	var k known
	if err != nil || json.Unmarshal(data, &k) != nil || k.Primary != c.addrs[0].url.String() {
		return "", false
	}
	return k.Identity, true
}

func (c *Conn) remember(id string) {
	data, err := json.Marshal(known{c.addrs[0].url.String(), id})
	if err == nil {
		err = atomicfile.WriteFile(c.opts.StatePath, data, 0o600)
	}
	if err != nil {
		log.Warnf("can't save who the server is: %s", logtext.Clean(err.Error()))
	}
}

// check asks address i whether it is the server, with no credentials, and
// records the outcome. It runs with picking held.
func (c *Conn) check(ctx context.Context, i int) error {
	a := c.addrs[i]
	// A caller that gives up must not count against the address.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), checkTimeout)
	defer cancel()
	ask := func(headers bool) (string, error) {
		hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if headers {
				r = r.Clone(r.Context())
				c.addHeaders(r)
			}
			return a.tr.RoundTrip(r)
		}), CheckRedirect: source.SameOrigin}
		return c.opts.Identify(ctx, hc, a.url)
	}
	// Over plain http nothing says who listens, so the headers, which are
	// secrets, only go where they are asked for.
	secure := a.url.Scheme == "https"
	id, err := ask(secure)
	if errors.Is(err, errRefused) && !secure && len(c.opts.Headers) > 0 {
		id, err = ask(true)
	}
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		err = certificate(a.url, err)
	} else {
		was, ok := c.identity()
		switch {
		case ok && was == id:
		// A verified certificate proves the first address, so a reinstalled
		// server is learned anew there.
		case i == 0 && (!ok || secure):
			c.remember(id)
		case !ok:
			err = ErrUnknownServer
		default:
			err = ErrOtherServer
		}
	}
	c.note(i, err)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		a.until, a.wait, a.err = time.Time{}, 0, nil
		return nil
	}
	a.wait = min(max(a.wait*2, firstWait), lastWait)
	a.until, a.err = time.Now().Add(a.wait), err
	if c.active == i {
		c.active = -1
	}
	return err
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// addHeaders adds the extra headers the request doesn't set itself.
func (c *Conn) addHeaders(r *http.Request) {
	for name, values := range c.opts.Headers {
		if r.Header.Get(name) == "" {
			r.Header[http.CanonicalHeaderKey(name)] = values
		}
	}
}

func sameOrigin(a, b *url.URL) bool { return a.Scheme == b.Scheme && a.Host == b.Host }

// RoundTrip implements http.RoundTripper.
func (c *Conn) RoundTrip(req *http.Request) (*http.Response, error) {
	if !sameOrigin(req.URL, c.addrs[0].url) {
		return http.DefaultTransport.RoundTrip(req)
	}
	i, err := c.pick(req.Context())
	if err != nil {
		return nil, err
	}
	resp, err := c.send(i, req)
	if err == nil || len(c.addrs) < 2 || errors.Is(err, context.Canceled) {
		return resp, err
	}
	// A request that ran out of time counts too: a network that is gone says
	// nothing.
	c.lose(i)
	if req.Context().Err() != nil {
		return nil, err
	}
	// A request that changes something may have arrived unless the dial failed.
	var op *net.OpError
	changes := req.Method != http.MethodGet && req.Method != http.MethodHead
	if changes && (!errors.As(err, &op) || op.Op != "dial") {
		return nil, err
	}
	j, perr := c.pick(req.Context())
	if perr != nil {
		return nil, perr
	}
	if j == i {
		return nil, err
	}
	if req.Body != nil {
		if req.GetBody == nil {
			return nil, err
		}
		body, berr := req.GetBody()
		if berr != nil {
			return nil, err
		}
		req = req.Clone(req.Context())
		req.Body = body
	}
	return c.send(j, req)
}

// moved is a URL of the first address at address i.
func (c *Conn) moved(i int, u *url.URL) *url.URL {
	a, first, out := c.addrs[i].url, c.addrs[0].url, *u
	out.Scheme, out.Host = a.Scheme, a.Host
	if rest, ok := strings.CutPrefix(u.Path, first.Path); ok {
		out.Path, out.RawPath = a.Path+rest, ""
	}
	return &out
}

// send asks address i for a request made for the first address.
func (c *Conn) send(i int, req *http.Request) (*http.Response, error) {
	a, first := c.addrs[i], c.addrs[0].url
	out := req.Clone(req.Context())
	out.URL, out.Host = c.moved(i, req.URL), ""
	c.addHeaders(out)
	resp, err := a.tr.RoundTrip(out)
	if err != nil {
		err = certificate(a.url, err)
		c.note(i, err)
		return nil, err
	}
	c.note(i, nil)
	// A redirect to the address in use is one within the server.
	if loc, lerr := url.Parse(resp.Header.Get("Location")); lerr == nil && loc.Host != "" && sameOrigin(loc, a.url) {
		loc.Scheme, loc.Host = first.Scheme, first.Host
		if rest, ok := strings.CutPrefix(loc.Path, a.url.Path); ok {
			loc.Path, loc.RawPath = first.Path+rest, ""
		}
		resp.Header.Set("Location", loc.String())
	}
	resp.Request = req
	return resp, nil
}
