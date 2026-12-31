package stream

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	chunkSize          = 4 << 20
	maxUpstream        = 4
	chunkTimeout       = 60 * time.Second
	clientWriteTimeout = 2 * time.Minute
	proxyHeaderTimeout = 10 * time.Second
	proxyIdleTimeout   = 60 * time.Second
)

// Proxy serves resolved audio on 127.0.0.1 as a plain file with Range
// support. googlevideo refuses a Range header and wants &range=a-b in the
// query; mpv, the built-in engine, the offline cache and the save runner all
// send the header. The URLs it hands out carry a random token and are
// secrets like any stream URL.
type Proxy struct {
	r   *Resolver
	sem chan struct{}
	up  *http.Client

	mu     sync.Mutex
	srv    *http.Server
	addr   string
	token  string
	closed bool
	// due are the videos that play now or very soon.
	due []string
	// failed is why the last request of a video broke, until one works.
	failed map[string]error
	wg     sync.WaitGroup
	cancel context.CancelFunc
}

// NewProxy returns a proxy over r. It listens once the first URL is asked for.
func NewProxy(r *Resolver) *Proxy {
	return &Proxy{r: r, sem: make(chan struct{}, maxUpstream), up: r.http}
}

// URL resolves the video, so a refused stream fails at play time, and returns
// a loopback URL for it.
func (p *Proxy) URL(ctx context.Context, videoID string, prefer Prefer) (string, error) {
	f, err := p.r.Resolve(ctx, videoID, prefer)
	if err != nil {
		return "", err
	}
	addr, token, err := p.listen()
	if err != nil {
		return "", err
	}
	u := "http://" + addr + "/" + token + "/" + videoID + "." + f.Container + "?p=" + prefer.String()
	switch source.UrgencyOf(ctx) {
	case source.Queued, source.Due:
		u += "&for=" + forPlayer
	case source.Download:
		u += "&for=" + forDownload
	}
	return u, nil
}

// Whom a URL is for, as its requests resolve the video again.
const (
	forPlayer   = "player"
	forDownload = "download"
)

// maxFailures bounds the videos whose failure is remembered.
const maxFailures = 64

// note remembers why a video's request broke, or with nil that it worked.
func (p *Proxy) note(videoID string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		delete(p.failed, videoID)
		return
	}
	if p.failed == nil || len(p.failed) >= maxFailures {
		p.failed = map[string]error{}
	}
	p.failed[videoID] = err
}

// Failure is why the last request for a video broke, nil if it didn't.
func (p *Proxy) Failure(videoID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failed[videoID]
}

// SetDue names the videos that play now or very soon.
func (p *Proxy) SetDue(videoIDs []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.due = slices.Clone(videoIDs)
}

// resolve looks a video up for a request. The player opens the next track's
// URL long before it plays, so its requests are due only for the videos named
// to SetDue.
func (p *Proxy) resolve(ctx context.Context, videoID string, prefer Prefer, whom string) (Format, error) {
	urgency := source.Background
	switch whom {
	case forDownload:
		urgency = source.Download
	case forPlayer:
		urgency = source.Queued
		p.mu.Lock()
		if slices.Contains(p.due, videoID) {
			urgency = source.Due
		}
		p.mu.Unlock()
	}
	return p.r.Resolve(source.WithUrgency(ctx, urgency), videoID, prefer)
}

func (p *Proxy) listen() (addr, token string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return "", "", errors.New("the stream proxy is closed")
	}
	if p.srv != nil {
		return p.addr, p.token, nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", fmt.Errorf("couldn't start the stream proxy: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.token, p.addr = hex.EncodeToString(raw), ln.Addr().String()
	p.srv = &http.Server{
		Handler:           http.HandlerFunc(p.handle),
		ReadHeaderTimeout: proxyHeaderTimeout,
		IdleTimeout:       proxyIdleTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ErrorLog:          stdlog.New(io.Discard, "", 0),
	}
	srv := p.srv
	p.wg.Go(func() { _ = srv.Serve(ln) })
	return p.addr, p.token, nil
}

// Close stops the listener, the requests in flight and the Resolver.
func (p *Proxy) Close() error {
	p.mu.Lock()
	p.closed = true
	srv, cancel := p.srv, p.cancel
	p.mu.Unlock()
	var err error
	if srv != nil {
		cancel()
		err = srv.Close()
		p.wg.Wait()
	}
	p.r.Close()
	return err
}

func (p *Proxy) handle(w http.ResponseWriter, req *http.Request) {
	id, prefer, ok := p.route(req)
	if !ok {
		http.NotFound(w, req)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, whom := req.Context(), req.URL.Query().Get("for")
	f, err := p.resolve(ctx, id, prefer, whom)
	if err != nil {
		if ctx.Err() == nil {
			log.Warnf("youtube music: couldn't resolve the stream of %s: %v", id, err)
			p.note(id, err)
		}
		http.Error(w, "couldn't resolve the stream", http.StatusBadGateway)
		return
	}
	lo, hi, partial, satisfiable := parseRange(req.Header.Get("Range"), f.Length)
	if !satisfiable {
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(f.Length, 10))
		http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	h := w.Header()
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Type", contentType(f.Container))
	h.Set("Content-Length", strconv.FormatInt(hi-lo+1, 10))
	status := http.StatusOK
	if partial {
		status = http.StatusPartialContent
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi, f.Length))
	}
	if req.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	p.stream(w, ctx, id, prefer, whom, f, lo, hi, status)
}

// route checks the Host header (against DNS rebinding) and the token, and
// reads the video id and preference from /<token>/<id>.<ext>?p=.
func (p *Proxy) route(req *http.Request) (string, Prefer, bool) {
	p.mu.Lock()
	addr, token := p.addr, p.token
	p.mu.Unlock()
	if addr == "" || req.Host != addr {
		return "", 0, false
	}
	rest, ok := strings.CutPrefix(req.URL.Path, "/")
	if !ok {
		return "", 0, false
	}
	got, name, ok := strings.Cut(rest, "/")
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		return "", 0, false
	}
	id, ext, ok := strings.Cut(name, ".")
	if !ok || !videoIDPattern.MatchString(id) || (ext != "webm" && ext != "m4a") {
		return "", 0, false
	}
	prefer := PreferOpus
	if req.URL.Query().Get("p") == "aac" {
		prefer = PreferAAC
	}
	return id, prefer, true
}

func contentType(container string) string {
	if container == "m4a" {
		return "audio/mp4"
	}
	return "audio/webm"
}

// parseRange reads one byte range against a file of size bytes. Anything
// but a single well-formed range means the whole file; a range that starts
// past the end is not satisfiable.
func parseRange(h string, size int64) (lo, hi int64, partial, ok bool) {
	whole := func() (int64, int64, bool, bool) { return 0, size - 1, false, size > 0 }
	spec, found := strings.CutPrefix(strings.TrimSpace(h), "bytes=")
	if !found || strings.Contains(spec, ",") {
		return whole()
	}
	a, b, found := strings.Cut(spec, "-")
	if !found {
		return whole()
	}
	if a == "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n < 0 {
			return whole()
		}
		if n == 0 || size == 0 {
			return 0, 0, false, false
		}
		return max(0, size-n), size - 1, true, true
	}
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 {
		return whole()
	}
	end := size - 1
	if b != "" {
		v, err := strconv.ParseInt(b, 10, 64)
		if err != nil || v < start {
			return whole()
		}
		end = min(v, end)
	}
	if start >= size {
		return 0, 0, false, false
	}
	return start, end, true, true
}

// stream copies bytes lo to hi from upstream in chunks. A chunk that is
// refused, because the URL expired or the network changed, or that breaks off
// is asked for again, once without progress. A node that can't be reached is
// replaced by the next one the URL lists, for this and later requests. After
// the headers are out a failure aborts the connection, so the client sees a
// short body instead of a wrong one.
func (p *Proxy) stream(w http.ResponseWriter, ctx context.Context, id string, prefer Prefer, whom string, f Format, lo, hi int64, status int) {
	client := &clientWriter{w: w, rc: http.NewResponseController(w), status: status}
	again := false
	var dead []string
	for pos := lo; pos <= hi; {
		n, err := p.chunk(ctx, f, pos, min(pos+chunkSize-1, hi), client)
		if pos += n; n > 0 {
			again = false
		}
		if err == nil {
			continue
		}
		if client.gone {
			panic(http.ErrAbortHandler)
		}
		if errors.Is(err, errDial) && ctx.Err() == nil {
			if nf, from, ok := otherNode(f, dead); ok {
				log.Infof("youtube music: media node %s can't be reached, using another: %v", from, err)
				dead = append(dead, from)
				p.r.rehost(id, prefer, f.URL, nf.URL)
				f = nf
				continue
			}
		}
		var nf Format
		retry := !again && ctx.Err() == nil && !errors.Is(err, errUpstream)
		if retry {
			again = true
			if errors.Is(err, errExpired) {
				p.r.forget(id, prefer, f.URL)
			}
			nf, err = p.resolve(ctx, id, prefer, whom)
			retry = err == nil && nf.Length == f.Length && nf.Container == f.Container
		}
		switch {
		case retry:
			f = nf
		case client.started:
			panic(http.ErrAbortHandler)
		default:
			if ctx.Err() == nil {
				log.Warnf("youtube music: the media server refused the stream of %s: %v", id, err)
				p.note(id, err)
			}
			http.Error(w, "upstream refused the stream", http.StatusBadGateway)
			return
		}
	}
	p.note(id, nil)
}

// Failed chunks that aren't the connection's fault.
var (
	errExpired  = errors.New("the media URL no longer works")
	errUpstream = errors.New("the media server's answer doesn't fit")
)

// errDial is a request that got no answer from the media server.
var errDial = errors.New("couldn't reach the media server")

// unreachable words a failed request: the service's code, errDial, and the
// cause without the request URL, which carries tokens.
func unreachable(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var code error = source.ErrNoConnection
	var nerr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()) {
		code = source.ErrTimedOut
	}
	return fmt.Errorf("%w (%w: %w)", code, errDial, err)
}

// chunk copies bytes lo to hi to the client and returns how many it got.
func (p *Proxy) chunk(ctx context.Context, f Format, lo, hi int64, client *clientWriter) (int64, error) {
	resp, done, err := p.fetch(ctx, f, lo, hi)
	if err != nil {
		return 0, err
	}
	defer done()
	want := hi - lo + 1
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return 0, errExpired
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent:
		return 0, fmt.Errorf("%w: HTTP %d", errUpstream, resp.StatusCode)
	case resp.ContentLength >= 0 && resp.ContentLength != want:
		return 0, fmt.Errorf("%w: sent %d bytes of %d", errUpstream, resp.ContentLength, want)
	}
	return io.CopyN(client, resp.Body, want)
}

// clientWriter sends the headers with the first byte and knows when the
// client has left.
type clientWriter struct {
	w             http.ResponseWriter
	rc            *http.ResponseController
	status        int
	started, gone bool
}

func (c *clientWriter) Write(b []byte) (int, error) {
	if !c.started {
		c.started = true
		c.w.WriteHeader(c.status)
	}
	_ = c.rc.SetWriteDeadline(time.Now().Add(clientWriteTimeout))
	n, err := c.w.Write(b)
	c.gone = c.gone || err != nil
	return n, err
}

// fetch asks upstream for one chunk. done ends it: closes the body and frees
// the upstream slot.
func (p *Proxy) fetch(ctx context.Context, f Format, lo, hi int64) (*http.Response, func(), error) {
	if !p.r.allowedUpstream(f.URL) {
		return nil, nil, errors.New("the media URL points to an unexpected host")
	}
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, chunkTimeout)
	release := func() {
		cancel()
		<-p.sem
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rangeURL(f.URL, lo, hi), nil)
	if err != nil {
		release()
		return nil, nil, err
	}
	req.Header.Set("User-Agent", f.UserAgent)
	resp, err := p.up.Do(req)
	if err != nil {
		release()
		return nil, nil, unreachable(err)
	}
	return resp, func() {
		resp.Body.Close()
		release()
	}, nil
}
