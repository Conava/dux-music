package reach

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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The relay is how the player, which knows none of a connection's settings,
// plays through it: a loopback address that asks the server over the Conn and,
// when the network changes under a stream, goes on where it broke off.

// stallAfter ends a read that brings nothing, as on a network that is gone.
var stallAfter = 10 * time.Second

const (
	resumeTries = 5
	resumeWait  = 500 * time.Millisecond
)

var relay struct {
	sync.Mutex
	addr, token string
	conns       map[string]*Conn
}

// custom says whether the connection needs what only this process does.
func (c *Conn) custom() bool {
	return len(c.addrs) > 1 || len(c.opts.Trust) > 0 || c.opts.Cert != nil || len(c.opts.Headers) > 0
}

// current is the library's connection now, nil once it is gone.
func current(key string) *Conn {
	relay.Lock()
	defer relay.Unlock()
	return relay.conns[key]
}

// follow moves a stream to the library's connection now, which a save or a
// sign-in replaces while the old one sends nothing more.
func (s *stream) follow() {
	c := current(s.conn.opts.Key)
	if c == nil || c == s.conn {
		return
	}
	u, err := url.Parse(s.url)
	if err != nil {
		return
	}
	if rest, ok := strings.CutPrefix(u.Path, s.conn.addrs[0].url.Path); ok {
		first := c.addrs[0].url
		u.Scheme, u.Host, u.Path, u.RawPath = first.Scheme, first.Host, first.Path+rest, ""
		s.conn, s.url = c, u.String()
	}
}

// Start makes this the connection that relayed streams of the library use,
// also those handed out by the one it replaces.
func (c *Conn) Start() {
	if c == nil {
		return
	}
	relay.Lock()
	defer relay.Unlock()
	if relay.conns == nil {
		relay.conns = map[string]*Conn{}
	}
	relay.conns[c.opts.Key] = c
}

// listen starts the relay once. It runs with relay locked.
func listen() error {
	if relay.addr != "" {
		return nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("relay streams: %w", err)
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		_ = ln.Close()
		return err
	}
	relay.addr, relay.token = ln.Addr().String(), hex.EncodeToString(secret)
	srv := &http.Server{Handler: http.HandlerFunc(serveRelay), ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: time.Minute, ErrorLog: stdlog.New(io.Discard, "", 0)}
	go func() {
		if err := srv.Serve(ln); err != nil {
			log.Warnf("relay streams: %v", err)
		}
	}()
	return nil
}

// Stream is what the player opens for a stream URL of the first address: the
// URL itself, or a loopback one when the connection has settings of its own.
// The loopback URL is a secret like the stream URL. A device that fetches the
// stream itself (source.ForReceiver) gets the address in use instead.
func (c *Conn) Stream(ctx context.Context, stream string, err error) (string, error) {
	if err != nil || c == nil || !c.custom() {
		return stream, err
	}
	u, err := url.Parse(stream)
	if err != nil {
		return "", errors.New("the stream address is not a URL")
	}
	rest, ok := strings.CutPrefix(u.EscapedPath(), c.addrs[0].url.EscapedPath())
	if !ok || !sameOrigin(u, c.addrs[0].url) {
		return "", errors.New("the stream is not on the source's server")
	}
	if source.IsForReceiver(ctx) {
		if len(c.opts.Trust) > 0 || c.opts.Cert != nil || len(c.opts.Headers) > 0 {
			return "", source.ErrNotForReceiver
		}
		i, err := c.pick(ctx)
		if err != nil {
			return "", err
		}
		return c.moved(i, u).String(), nil
	}
	relay.Lock()
	defer relay.Unlock()
	if err := listen(); err != nil {
		return "", err
	}
	out := "http://" + relay.addr + "/" + relay.token + "/" + url.PathEscape(c.opts.Key) + rest
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out, nil
}

func (c *Conn) unrelay() {
	relay.Lock()
	defer relay.Unlock()
	if relay.conns[c.opts.Key] == c {
		delete(relay.conns, c.opts.Key)
	}
}

func relayed(r *http.Request) (*Conn, string, bool) {
	relay.Lock()
	defer relay.Unlock()
	parts := strings.SplitN(r.URL.EscapedPath(), "/", 4)
	if len(parts) != 4 || subtle.ConstantTimeCompare([]byte(parts[1]), []byte(relay.token)) != 1 {
		return nil, "", false
	}
	c, ok := relay.conns[parts[2]]
	return c, "/" + parts[3], ok
}

var (
	passedOn = []string{"Range", "If-Range", "User-Agent", "Accept"}
	answered = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "Etag"}
)

func serveRelay(w http.ResponseWriter, r *http.Request) {
	c, rest, ok := relayed(r)
	if !ok || r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	target := *c.addrs[0].url
	suffix, err := url.PathUnescape(rest)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	target.Path, target.RawPath, target.RawQuery = target.Path+suffix, "", r.URL.RawQuery
	header := http.Header{}
	for _, h := range passedOn {
		if v := r.Header.Get(h); v != "" {
			header.Set(h, v)
		}
	}
	s := &stream{conn: c, method: r.Method, url: target.String(), header: header}
	resp, err := s.open(r.Context(), "")
	if err != nil {
		// The URL carries credentials; only the library's server is named.
		log.Warnf("stream from %s: %v", HostPort(c.addrs[0].url), err)
		http.Error(w, "the server didn't answer", http.StatusBadGateway)
		return
	}
	for _, h := range answered {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if err := s.copy(r.Context(), w, resp); err != nil {
		if r.Context().Err() == nil {
			log.Warnf("stream from %s broke off: %v", HostPort(c.addrs[0].url), err)
		}
		// A clean end would pass as the end of the track.
		panic(http.ErrAbortHandler)
	}
}

type stream struct {
	conn   *Conn
	method string
	url    string
	header http.Header
}

// reply is a response with the cancel of its request.
type reply struct {
	*http.Response
	cancel context.CancelFunc
}

func (s *stream) open(ctx context.Context, byteRange string) (reply, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, s.method, s.url, nil)
	if err != nil {
		cancel()
		return reply{}, errors.New("build request")
	}
	req.Header = s.header.Clone()
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
		req.Header.Del("If-Range")
	}
	// Only the wait for the reply is bounded; a stream runs as long as it is
	// read.
	timer := time.AfterFunc(source.CallTimeout, cancel)
	hc := &http.Client{Transport: s.conn, CheckRedirect: source.SameOrigin}
	resp, err := hc.Do(req)
	timer.Stop()
	if err != nil {
		cancel()
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return reply{}, err
	}
	return reply{resp, cancel}, nil
}

// span is the bytes a reply holds, ok when it can be asked for again in part.
func span(r reply) (first, last, total int64, ok bool) {
	if r.ContentLength < 0 || r.Header.Get("Accept-Ranges") == "none" {
		return 0, 0, 0, false
	}
	switch r.StatusCode {
	case http.StatusOK:
		return 0, r.ContentLength - 1, r.ContentLength, r.Header.Get("Accept-Ranges") == "bytes"
	case http.StatusPartialContent:
		bounds, size, found := strings.Cut(strings.TrimPrefix(r.Header.Get("Content-Range"), "bytes "), "/")
		from, to, dash := strings.Cut(bounds, "-")
		a, e1 := strconv.ParseInt(from, 10, 64)
		b, e2 := strconv.ParseInt(to, 10, 64)
		n, e3 := strconv.ParseInt(size, 10, 64)
		return a, b, n, found && dash && e1 == nil && e2 == nil && e3 == nil
	}
	return 0, 0, 0, false
}

// copy passes a reply on and, when the server stops sending part way, asks for
// the rest, at whichever address answers now.
func (s *stream) copy(ctx context.Context, w http.ResponseWriter, resp reply) error {
	first, last, total, resumable := span(resp)
	var sent int64
	buf := make([]byte, 64<<10)
	for tries := 0; ; {
		n, readErr, writeErr := pass(w, resp, buf)
		sent += n
		if n > 0 {
			tries = 0
		}
		resp.Body.Close()
		resp.cancel()
		switch {
		case writeErr != nil:
			return writeErr
		case readErr == nil:
			return nil
		case !resumable || ctx.Err() != nil || first+sent > last:
			return readErr
		}
		for {
			if tries++; tries > resumeTries {
				return readErr
			}
			s.follow()
			s.conn.broke()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(resumeWait):
			}
			next, err := s.open(ctx, fmt.Sprintf("bytes=%d-%d", first+sent, last))
			if err != nil {
				readErr = err
				continue
			}
			from, _, size, ok := span(next)
			if next.StatusCode != http.StatusPartialContent || !ok || from != first+sent || size != total {
				next.Body.Close()
				next.cancel()
				return fmt.Errorf("the server can't go on where the stream broke off: %w", readErr)
			}
			resp = next
			break
		}
	}
}

// pass copies one reply's body; a read error and a write error are told apart,
// since only the first is the server's.
func pass(w io.Writer, resp reply, buf []byte) (sent int64, readErr, writeErr error) {
	// The timer covers reads alone: a paused player stops taking bytes.
	stall := time.AfterFunc(stallAfter, resp.cancel)
	defer stall.Stop()
	for {
		stall.Reset(stallAfter)
		n, err := resp.Body.Read(buf)
		stall.Stop()
		if n > 0 {
			m, werr := w.Write(buf[:n])
			sent += int64(m)
			if werr != nil {
				return sent, nil, werr
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return sent, nil, nil
		case err != nil:
			return sent, err, nil
		}
	}
}

// broke makes the next request check the addresses again.
func (c *Conn) broke() {
	c.mu.Lock()
	i := c.active
	c.mu.Unlock()
	if i >= 0 {
		c.lose(i)
	}
}
