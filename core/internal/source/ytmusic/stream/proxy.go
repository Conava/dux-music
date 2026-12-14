package stream

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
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
	wg     sync.WaitGroup
	cancel context.CancelFunc
}

// NewProxy returns a proxy over r. It listens once the first URL is asked for.
func NewProxy(r *Resolver) *Proxy {
	up := *r.http
	return &Proxy{r: r, sem: make(chan struct{}, maxUpstream), up: &up}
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
	return "http://" + addr + "/" + token + "/" + videoID + "." + f.Container + "?p=" + prefer.String(), nil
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
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	srv := p.srv
	p.wg.Go(func() { _ = srv.Serve(ln) })
	return p.addr, p.token, nil
}

// Close stops the listener and the requests in flight.
func (p *Proxy) Close() error {
	p.mu.Lock()
	p.closed = true
	srv, cancel := p.srv, p.cancel
	p.mu.Unlock()
	if srv == nil {
		return nil
	}
	cancel()
	err := srv.Close()
	p.wg.Wait()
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
	f, err := p.r.Resolve(req.Context(), id, prefer)
	if err != nil {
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
	p.stream(w, req.Context(), id, prefer, f, lo, hi, status)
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

// stream copies bytes lo to hi from upstream in chunks. An expired URL is
// resolved again once. After the headers are out a failure aborts the
// connection, so the client sees a short body instead of a wrong one.
func (p *Proxy) stream(w http.ResponseWriter, ctx context.Context, id string, prefer Prefer, f Format, lo, hi int64, status int) {
	rc := http.NewResponseController(w)
	wrote, refreshed := false, false
	fail := func() {
		if !wrote {
			http.Error(w, "upstream refused the stream", http.StatusBadGateway)
			return
		}
		panic(http.ErrAbortHandler)
	}
	for pos := lo; pos <= hi; {
		end := min(pos+chunkSize-1, hi)
		resp, done, err := p.fetch(ctx, f, pos, end)
		if err != nil {
			fail()
			return
		}
		if resp.StatusCode == http.StatusForbidden && !refreshed {
			done()
			refreshed = true
			nf, rerr := p.r.refresh(ctx, id, prefer)
			if rerr != nil || nf.Length != f.Length {
				fail()
				return
			}
			f = nf
			continue
		}
		want := end - pos + 1
		if (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent) ||
			(resp.ContentLength >= 0 && resp.ContentLength != want) {
			done()
			fail()
			return
		}
		if !wrote {
			w.WriteHeader(status)
			wrote = true
		}
		_ = rc.SetWriteDeadline(time.Now().Add(clientWriteTimeout))
		n, cerr := io.CopyN(w, resp.Body, want)
		done()
		if cerr != nil || n != want {
			panic(http.ErrAbortHandler)
		}
		pos = end + 1
	}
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
		return nil, nil, errors.New("couldn't reach the media server")
	}
	return resp, func() {
		resp.Body.Close()
		release()
	}, nil
}
