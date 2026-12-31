// Package reach connects a server library to its server: a second address for
// when the first doesn't answer, certificates accepted by fingerprint, a
// client certificate and extra request headers. Sources keep building their
// requests for the first address; a Conn sends them where the server is.
package reach

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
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
	// ErrRefused is a check answered with 401 or 403, as a proxy that wants
	// the extra headers does.
	ErrRefused = errors.New("the address refused the check")
	// ErrNeedsClientCert is a server or proxy that asked for a client
	// certificate over plain words.
	ErrNeedsClientCert = errors.New("the server wants a client certificate")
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

// Answered is the error of an Identify request by its response.
func Answered(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrRefused
	case http.StatusBadRequest:
		// nginx says it in the page, after a handshake that succeeded.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		if bytes.Contains(body, []byte("No required SSL certificate was sent")) {
			return ErrNeedsClientCert
		}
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
	tr  *link.Link
	// until and wait say when an address that didn't answer is asked again.
	until time.Time
	wait  time.Duration
	err   error
	// running is the check under way, which every caller waits for.
	running *running
	// certWanted is set once a handshake asked for a client certificate that
	// there is none of.
	certWanted atomic.Bool
}

type running struct {
	done chan struct{}
	gen  uint64
	err  error
	// stale says the connection changed under the check.
	stale bool
}

// Conn is one library's connection. It is safe for concurrent use.
type Conn struct {
	opts  Options
	addrs []*address

	mu sync.Mutex
	// gen counts network changes; what a check or request started before the
	// last one found is dropped, and ctx ends its checks.
	gen    uint64
	ctx    context.Context
	cancel context.CancelFunc
	// relearn takes whatever answers at the first address for the server.
	relearn bool
	// confirming lets the first address replace who a second one said the
	// server is, for Use here.
	confirming bool
	// until when the network counts as unknown, in Unix nanoseconds
	unknownUntil atomic.Int64
	active       int // -1 before a check
	checked      time.Time
	since        time.Time
	pending      map[int]source.Certificate
}

// New checks the options; it does no network I/O.
func New(o Options) (*Conn, error) {
	c := &Conn{opts: o, active: -1, pending: map[int]source.Certificate{}}
	c.ctx, c.cancel = context.WithCancel(context.Background())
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
		a.tr = c.transport(a)
	}
	return c, nil
}

// loopback says whether a host is this machine, where plain http leaves no
// network.
func loopback(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// Private says whether what goes to u stays unread on the way, as the extra
// headers have to.
func Private(u *url.URL) bool { return u.Scheme == "https" || loopback(u.Hostname()) }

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

func (c *Conn) transport(a *address) *link.Link {
	u := a.url
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.opts.Cert != nil {
		cfg.Certificates = []tls.Certificate{*c.opts.Cert}
	} else {
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			a.certWanted.Store(true)
			return &tls.Certificate{}, nil
		}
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
	return link.New(link.Tuned(func(tr *http.Transport) {
		tr.DialContext = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
		tr.TLSHandshakeTimeout, tr.IdleConnTimeout = checkTimeout, 90*time.Second
		tr.TLSClientConfig = cfg.Clone()
	}))
}

// explain names what a failed request lacked: a certificate to accept, or one
// to show.
func explain(a *address, err error) error {
	u := a.url
	// The alert differs between TLS versions and servers.
	var op *net.OpError
	if a.certWanted.Load() && errors.As(err, &op) && op.Op == "remote error" {
		return fmt.Errorf("%w: %w", ErrNeedsClientCert, err)
	}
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
	c.gen++
	c.unknownUntil.Store(0)
	c.cancel()
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.active = -1
	for _, a := range c.addrs {
		a.until, a.wait, a.err, a.running = time.Time{}, 0, nil, nil
	}
	c.mu.Unlock()
	c.closeIdle()
}

func (c *Conn) closeIdle() {
	for _, a := range c.addrs {
		a.tr.CloseIdleConnections()
	}
}

// Close ends running checks, drops idle connections and the relayed streams'
// way in.
func (c *Conn) Close() {
	if c == nil {
		return
	}
	c.unrelay()
	c.NetworkChanged()
	for _, a := range c.addrs {
		a.tr.Close()
	}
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

// note keeps or drops the certificate to accept at address i. It runs with mu
// held.
func (c *Conn) note(i int, err error) {
	var cert *source.CertificateError
	switch {
	case errors.As(err, &cert):
		c.pending[i] = cert.Certificate
	case err == nil:
		delete(c.pending, i)
	}
}

// guarded says address i is a plain one with an https one beside it. Any
// network can have something at its name, so it is used only on the network
// where it was confirmed.
func (c *Conn) guarded(i int) bool {
	return i == 0 && len(c.addrs) > 1 && c.addrs[1].url.Scheme == "https" && !Private(c.addrs[0].url)
}

func (c *Conn) usable(i int) bool {
	if !c.guarded(i) {
		return true
	}
	network := c.network()
	return network != "" && slices.Contains(c.known().Networks, network)
}

// unknownFor is how long a network that couldn't be told isn't asked again,
// since asking sends a packet and waits.
const unknownFor = 5 * time.Second

func (c *Conn) network() string {
	if time.Now().UnixNano() < c.unknownUntil.Load() {
		return ""
	}
	network := CurrentNetwork()
	if network == "" {
		c.unknownUntil.Store(time.Now().Add(unknownFor).UnixNano())
	}
	return network
}

// OtherNetwork says the plain first address is held back because this network
// isn't the one it was confirmed on, and could be.
func (c *Conn) OtherNetwork() bool {
	if c == nil || !c.guarded(0) {
		return false
	}
	network := c.network()
	return network != "" && !slices.Contains(c.known().Networks, network)
}

// ConfirmNetwork trusts the plain first address on the current network, if the
// server answers there now. Only a choice the user just made calls for it.
// replace is for Use here alone: the first address then also says who the server
// is where a second address had.
func (c *Conn) ConfirmNetwork(ctx context.Context, replace bool) error {
	if c == nil || !c.guarded(0) {
		return nil
	}
	network := CurrentNetwork()
	c.mu.Lock()
	c.confirming = replace
	c.mu.Unlock()
	gen, err := c.check(ctx, 0, true)
	c.mu.Lock()
	c.confirming = false
	c.mu.Unlock()
	if err != nil || network == "" {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen == c.gen {
		k := c.known()
		k.Networks = append([]string{network}, slices.DeleteFunc(k.Networks, func(n string) bool { return n == network })...)
		k.Networks = k.Networks[:min(len(k.Networks), maxNetworks)]
		c.remember(k)
		c.active = -1
		c.unknownUntil.Store(0)
	}
	return nil
}

// Relearn asks the first address who the server is and takes its answer, as
// after it was set up anew. A guarded address is left alone away from the
// network it was confirmed on.
func (c *Conn) Relearn(ctx context.Context) {
	if c == nil || len(c.addrs) < 2 || !c.usable(0) {
		return
	}
	c.mu.Lock()
	c.relearn = true
	c.mu.Unlock()
	_, _ = c.check(ctx, 0, true)
	c.mu.Lock()
	c.relearn = false
	c.mu.Unlock()
}

// SecondError is why the second address failed when it was last asked, nil if
// it didn't.
func (c *Conn) SecondError() error {
	if c == nil || len(c.addrs) < 2 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.addrs[1].err
}

// CheckAddresses asks every address now, so a certificate to accept is known
// before its address is needed.
func (c *Conn) CheckAddresses(ctx context.Context) {
	if c == nil || len(c.addrs) < 2 {
		return
	}
	for i := range c.addrs {
		if !c.usable(i) {
			continue
		}
		if _, err := c.check(ctx, i, true); err != nil {
			log.Infof("check %s: %s", HostPort(c.addrs[i].url), logtext.Clean(err.Error()))
		}
	}
}

// pick is the address to use: the first that answers as the server.
func (c *Conn) pick(ctx context.Context) (int, error) {
	if len(c.addrs) < 2 {
		return 0, nil
	}
	c.mu.Lock()
	i, checked, since := c.active, c.checked, c.since
	c.mu.Unlock()
	if i > 0 && time.Since(since) > tryFirst {
		i = -1
	}
	if i >= 0 && (c.addrs[i].url.Scheme == "https" || time.Since(checked) < recheckPlain) && c.usable(i) {
		return i, nil
	}
	var failed error
	for i := range c.addrs {
		if !c.usable(i) {
			continue
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		gen, err := c.check(ctx, i, false)
		if err == nil {
			c.use(i, gen)
			return i, nil
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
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

func (c *Conn) use(i int, gen uint64) {
	c.mu.Lock()
	if gen != c.gen {
		c.mu.Unlock()
		return
	}
	moved := c.active != i
	// An address past tryFirst that won again stays for as long once more.
	if moved || time.Since(c.since) > tryFirst {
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

// known is what the state file holds.
type known struct {
	Primary  string `json:"primary"`
	Identity string `json:"identity"`
	// From is the second address that gave the identity, "" for the first.
	From string `json:"from,omitempty"`
	// Networks are where the plain first address was confirmed, the latest
	// first.
	Networks []string `json:"networks,omitempty"`
}

// maxNetworks bounds the confirmed networks: home, work and a few more.
const maxNetworks = 5

// known is what was remembered about the first address. What a second address
// said counts only while that address is still the second one.
func (c *Conn) known() known {
	data, err := os.ReadFile(c.opts.StatePath)
	var k known
	if err != nil || json.Unmarshal(data, &k) != nil || k.Primary != c.addrs[0].url.String() {
		return known{Primary: c.addrs[0].url.String()}
	}
	if k.From != "" && (len(c.addrs) < 2 || k.From != c.addrs[1].url.String()) {
		k.Identity, k.From = "", ""
	}
	return k
}

func (c *Conn) remember(k known) {
	data, err := json.Marshal(k)
	if err == nil {
		err = atomicfile.WriteFile(c.opts.StatePath, data, 0o600)
	}
	if err != nil {
		log.Warnf("can't save who the server is: %s", logtext.Clean(err.Error()))
	}
}

// check waits for address i to be asked whether it is the server. Callers
// share one check, and one who gives up leaves it running. An address that
// didn't answer lately isn't asked again unless force is set. It returns the
// gen the answer belongs to.
func (c *Conn) check(ctx context.Context, i int, force bool) (uint64, error) {
	a := c.addrs[i]
	for {
		c.mu.Lock()
		r := a.running
		if r == nil {
			if !force && time.Now().Before(a.until) {
				defer c.mu.Unlock()
				return c.gen, a.err
			}
			r = &running{done: make(chan struct{}), gen: c.gen}
			a.running = r
			go c.ask(c.ctx, i, r)
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-r.done:
		}
		if !r.stale {
			return r.gen, r.err
		}
	}
}

// ask asks address i who it is, with no credentials, and records the outcome.
func (c *Conn) ask(conn context.Context, i int, r *running) {
	defer close(r.done)
	a := c.addrs[i]
	ctx, cancel := context.WithTimeout(conn, checkTimeout)
	defer cancel()
	hc := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if Private(a.url) {
			req = req.Clone(req.Context())
			c.addHeaders(req)
		}
		return a.tr.RoundTrip(req)
	}), CheckRedirect: source.SameOrigin}
	id, err := c.opts.Identify(ctx, hc, a.url)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		err = explain(a, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.gen != c.gen {
		r.stale = true
		return
	}
	a.running = nil
	if err == nil {
		err = c.recognize(i, id)
	}
	r.err = err
	c.note(i, err)
	if err == nil {
		a.until, a.wait, a.err = time.Time{}, 0, nil
		return
	}
	a.wait = min(max(a.wait*2, firstWait), lastWait)
	a.until, a.err = time.Now().Add(a.wait), err
	if c.active == i {
		c.active = -1
	}
}

// recognize holds what address i says the server is against what is known,
// and learns it where the address may say. It runs with mu held.
//
// The first address is the one the user signed in at. A second one may only say
// who the server is while nothing is known, over https, where the certificate
// proves the host that was typed; what it said gives way to Use here.
func (c *Conn) recognize(i int, id string) error {
	u := c.addrs[i].url
	k := c.known()
	from := ""
	if i > 0 {
		from = u.String()
	}
	switch {
	case k.Identity == id && id != "":
		if i > 0 || k.From == "" {
			return nil
		}
	case k.Identity == "":
		if i > 0 && u.Scheme != "https" {
			return ErrUnknownServer
		}
	// A verified certificate proves the first address, so a reinstalled server
	// is learned anew there.
	case i == 0 && (c.relearn || u.Scheme == "https"):
	case i == 0 && k.From != "" && (c.confirming || Private(u)):
	default:
		return ErrOtherServer
	}
	k.Identity, k.From = id, from
	c.remember(k)
	return nil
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
	changes := req.Method != http.MethodGet && req.Method != http.MethodHead || source.IsChange(req.Context())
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
	// The headers are secrets; plain http to another machine gets none.
	if Private(a.url) {
		c.addHeaders(out)
	}
	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()
	// A change may have arrived even if no reply did, so it isn't sent again.
	changes := req.Method != http.MethodGet && req.Method != http.MethodHead || source.IsChange(req.Context())
	if changes {
		out = out.WithContext(link.Once(out.Context()))
	}
	resp, err := a.tr.RoundTrip(out)
	if err != nil {
		err = explain(a, err)
	}
	c.mu.Lock()
	if gen == c.gen {
		c.note(i, err)
	}
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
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
