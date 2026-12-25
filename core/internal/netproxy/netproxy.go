// Package netproxy decides which proxy a request to the internet takes: the
// one from the settings, else the usual environment variables. It also runs a
// forwarder on this computer for the programs started here, so they follow the
// same rules and never see the proxy's password.
package netproxy

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/net/http/httpproxy"
)

// Config is the proxy setting. An empty URL keeps the environment's.
type Config struct {
	// URL is scheme://[user@]host[:port], checked by Check.
	URL, Password string
	// BypassLocal reaches addresses on the home network directly.
	BypassLocal bool
}

var errURL = errors.New("the proxy must be http://, https:// or socks5:// with a host, and no password or path")

// Check normalizes a proxy address. A password is refused: it belongs in the
// keyring, and the address is saved in the settings file. The error never
// repeats the input.
func Check(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 512 || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", errURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", errURL
	}
	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return "", errURL
	}
	if _, has := u.User.Password(); has {
		return "", errURL
	}
	u.Path = ""
	return u.String(), nil
}

// Proxy holds the current setting.
type Proxy struct {
	environment func(*url.URL) (*url.URL, error)
	noProxy     string

	mu     sync.RWMutex
	cfg    Config
	choose func(*url.URL) (*url.URL, error)
	bridge *bridge
}

// New reads the environment variables once.
func New() *Proxy {
	env := httpproxy.FromEnvironment()
	return &Proxy{environment: env.ProxyFunc(), noProxy: env.NoProxy}
}

// Default is the daemon's.
var Default = New()

// Set replaces the setting; requests from now on follow it.
func (p *Proxy) Set(cfg Config) {
	var choose func(*url.URL) (*url.URL, error)
	if u, err := url.Parse(cfg.URL); err == nil && cfg.URL != "" {
		if u.User != nil && cfg.Password != "" {
			u.User = url.UserPassword(u.User.Username(), cfg.Password)
		}
		choose = (&httpproxy.Config{HTTPProxy: u.String(), HTTPSProxy: u.String(), NoProxy: p.noProxy}).ProxyFunc()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg, p.choose = cfg, choose
}

// Proxy is an http.Transport's Proxy.
func (p *Proxy) Proxy(req *http.Request) (*url.URL, error) { return p.pick(req.URL) }

func (p *Proxy) pick(u *url.URL) (*url.URL, error) {
	p.mu.RLock()
	cfg, choose := p.cfg, p.choose
	p.mu.RUnlock()
	switch {
	case choose == nil:
		return p.environment(u)
	case cfg.BypassLocal && local(u.Hostname()):
		return nil, nil
	}
	return choose(u)
}

// sharedSpace is the carrier-grade range, which Tailscale addresses use.
var sharedSpace = netip.MustParsePrefix("100.64.0.0/10")

// local says a host is on the home network: a private or link-local address,
// or a name only the local network knows. Names aren't resolved.
func local(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLoopback() || sharedSpace.Contains(addr.Unmap())
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".local", ".lan", ".home", ".home.arpa", ".internal", ".fritz.box", ".ts.net"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// ChildURL is the proxy to hand a program started here, "" while the setting
// is empty and it keeps its environment.
func (p *Proxy) ChildURL() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.choose == nil || p.bridge == nil {
		return ""
	}
	return p.bridge.url.String()
}

// ChildEnv are the variables to add to a program's environment.
func (p *Proxy) ChildEnv() []string {
	u := p.ChildURL()
	if u == "" {
		return nil
	}
	var env []string
	for _, name := range []string{"http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		env = append(env, name+"="+u)
	}
	const here = "localhost,127.0.0.1,::1"
	return append(env, "no_proxy="+here, "NO_PROXY="+here)
}

// Install makes this the proxy of the process: of the default transport, and
// through the forwarder of libraries that only read the environment variables,
// which Go looks up once. Call it before the first request.
func (p *Proxy) Install() {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.Proxy = p.Proxy
	}
	p.mu.RLock()
	b := p.bridge
	p.mu.RUnlock()
	if b == nil {
		return
	}
	names := []string{"HTTP_PROXY", "HTTPS_PROXY"}
	old := map[string]*string{}
	for _, name := range names {
		if v, ok := os.LookupEnv(name); ok {
			old[name] = &v
		}
		_ = os.Setenv(name, b.url.String())
	}
	_, _ = http.ProxyFromEnvironment(&http.Request{URL: &url.URL{Scheme: "https", Host: "example.invalid"}})
	// Programs started from here must not inherit it.
	for _, name := range names {
		if v := old[name]; v != nil {
			_ = os.Setenv(name, *v)
		} else {
			_ = os.Unsetenv(name)
		}
	}
}

// Listen starts the forwarder on this computer.
func (p *Proxy) Listen() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	b := newBridge(p, ln)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bridge = b
	return nil
}

// Close stops the forwarder.
func (p *Proxy) Close() {
	p.mu.Lock()
	b := p.bridge
	p.bridge = nil
	p.mu.Unlock()
	if b != nil {
		b.close()
	}
}
