package netproxy

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/net/proxy"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
)

const (
	dialTimeout = 15 * time.Second
	bridgeUser  = "dux"
)

// bridge is an HTTP proxy on loopback that passes on to whatever Proxy picks.
// The token keeps other users of this computer off the account behind it.
type bridge struct {
	p      *Proxy
	url    *url.URL
	auth   string
	server *http.Server
	plain  *http.Transport
	ctx    context.Context
	cancel context.CancelFunc
}

func newBridge(p *Proxy, ln net.Listener) *bridge {
	token := rand.Text()
	b := &bridge{p: p, url: &url.URL{Scheme: "http", User: url.UserPassword(bridgeUser, token), Host: ln.Addr().String()},
		auth: "Basic " + base64.StdEncoding.EncodeToString([]byte(bridgeUser+":"+token)),
		// Bytes go through as they are.
		plain: &http.Transport{Proxy: p.Proxy, DisableCompression: true, DialContext: (&net.Dialer{Timeout: dialTimeout}).DialContext,
			TLSHandshakeTimeout: dialTimeout, IdleConnTimeout: 30 * time.Second}}
	link.Tune(b.plain)
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.server = &http.Server{Handler: b, ReadHeaderTimeout: dialTimeout}
	go func() { _ = b.server.Serve(ln) }()
	return b
}

func (b *bridge) close() {
	b.cancel()
	_ = b.server.Close()
	b.plain.CloseIdleConnections()
}

var hopHeaders = []string{"Connection", "Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func (b *bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Proxy-Authorization")), []byte(b.auth)) != 1 {
		w.Header().Set("Proxy-Authenticate", `Basic realm="dmusic"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	if r.Method == http.MethodConnect {
		b.tunnel(w, r)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	resp, err := b.plain.RoundTrip(out)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range hopHeaders {
		resp.Header.Del(h)
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	// Ending the handler normally would end the reply as if it were complete.
	if _, err := io.Copy(w, resp.Body); err != nil {
		_ = http.NewResponseController(w).Flush() // what did arrive still counts
		panic(http.ErrAbortHandler)
	}
}

func (b *bridge) tunnel(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), dialTimeout)
	defer cancel()
	upstream, err := b.p.dial(ctx, r.Host)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	upstream = link.Tracked(upstream)
	defer upstream.Close()
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	client, buf, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	// Close doesn't reach a hijacked connection.
	stop := context.AfterFunc(b.ctx, func() { client.Close(); upstream.Close() })
	defer stop()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, buf.Reader); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}

// dial opens a connection to target, a host:port reached over TLS, through the
// proxy picked for it.
func (p *Proxy) dial(ctx context.Context, target string) (net.Conn, error) {
	via, err := p.pick(&url.URL{Scheme: "https", Host: target})
	if err != nil {
		return nil, err
	}
	direct := &net.Dialer{Timeout: dialTimeout}
	if via == nil {
		return direct.DialContext(ctx, "tcp", target)
	}
	address := via.Host
	if via.Port() == "" {
		port := map[string]string{"http": "80", "https": "443"}[via.Scheme]
		if port == "" {
			port = "1080"
		}
		address = net.JoinHostPort(via.Hostname(), port)
	}
	if via.Scheme == "socks5" || via.Scheme == "socks5h" {
		var auth *proxy.Auth
		if via.User != nil {
			pass, _ := via.User.Password()
			auth = &proxy.Auth{User: via.User.Username(), Password: pass}
		}
		d, err := proxy.SOCKS5("tcp", address, auth, direct)
		if err != nil {
			return nil, err
		}
		cd, ok := d.(proxy.ContextDialer)
		if !ok {
			return nil, errors.New("the SOCKS dialer takes no deadline")
		}
		return cd.DialContext(ctx, "tcp", target)
	}
	return connect(ctx, direct, via, address, target)
}

// connect asks an HTTP or HTTPS proxy for a tunnel.
func connect(ctx context.Context, d *net.Dialer, via *url.URL, address, target string) (net.Conn, error) {
	c, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	if via.Scheme == "https" {
		c = tls.Client(c, &tls.Config{ServerName: via.Hostname(), MinVersion: tls.VersionTLS12})
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: http.Header{}}
	if via.User != nil {
		pass, _ := via.User.Password()
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(via.User.Username()+":"+pass)))
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(deadline)
	}
	r := bufio.NewReader(c)
	err = req.Write(c)
	var resp *http.Response
	if err == nil {
		resp, err = http.ReadResponse(r, req)
	}
	if err == nil && resp.StatusCode != http.StatusOK {
		err = errors.New("the proxy refused the connection: " + resp.Status)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return &buffered{Conn: c, r: r}, nil
}

// buffered reads on from what came with the proxy's answer.
type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b *buffered) Read(p []byte) (int, error) { return b.r.Read(p) }
