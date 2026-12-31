package netproxy

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func clearEnv(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
}

func TestChoice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		cfg     Config
		request string
		want    string
	}{
		{"nothing set", nil, Config{}, "https://example.com", ""},
		{"empty setting keeps the variables", map[string]string{"HTTPS_PROXY": "http://env:1"}, Config{}, "https://example.com", "http://env:1"},
		{"the setting wins", map[string]string{"HTTPS_PROXY": "http://env:1"}, Config{URL: "socks5://set:2"}, "https://example.com", "socks5://set:2"},
		{"plain http too", nil, Config{URL: "http://set:2"}, "http://example.com", "http://set:2"},
		{"user and password", nil, Config{URL: "http://ann@set:2", Password: "p@ss"}, "https://example.com", "http://ann:p%40ss@set:2"},
		{"this computer", nil, Config{URL: "http://set:2"}, "http://127.0.0.1:4533", ""},
		{"no-proxy list", map[string]string{"NO_PROXY": ".example.com"}, Config{URL: "http://set:2"}, "https://music.example.com", ""},
		{"home address left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://192.168.1.5:4533", ""},
		{"home name left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://nas.local", ""},
		{"box.fritz.box left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://box.fritz.box", ""},
		{"nas.home left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://nas.home", ""},
		{"nas.lan left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://nas.lan", ""},
		{"pi.tail1.ts.net left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://pi.tail1.ts.net", ""},
		{"100.64.0.1 left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://100.64.0.1", ""},
		{"100.127.255.254 left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://100.127.255.254", ""},
		{"beyond the shared range", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://100.128.0.1", "http://set:2"},
		{"bare name left out", nil, Config{URL: "http://set:2", BypassLocal: true}, "http://nas:4533", ""},
		{"home address through it", nil, Config{URL: "http://set:2"}, "http://192.168.1.5", "http://set:2"},
		{"public with the switch on", nil, Config{URL: "http://set:2", BypassLocal: true}, "https://8.8.8.8", "http://set:2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			p := New()
			p.Set(tc.cfg)
			req, err := http.NewRequest(http.MethodGet, tc.request, nil)
			require.NoError(t, err)
			got, err := p.Proxy(req)
			require.NoError(t, err)
			if tc.want == "" {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, tc.want, got.String())
		})
	}
}

func TestCheck(t *testing.T) {
	for raw, want := range map[string]string{
		"": "", " http://proxy:3128/ ": "http://proxy:3128", "socks5://ann@10.0.0.1:1080": "socks5://ann@10.0.0.1:1080", "https://p.example": "https://p.example",
	} {
		got, err := Check(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got)
	}
	for _, raw := range []string{"proxy:3128", "ftp://p", "http://", "http://ann:secret@p", "http://p/path", "http://p?q=1", "http://p\x00a"} {
		_, err := Check(raw)
		require.Error(t, err, raw)
		assert.NotContains(t, err.Error(), "secret")
	}
}

// log records what reached a fake upstream.
type log struct {
	mu   sync.Mutex
	seen []string
}

func (l *log) add(s string) { l.mu.Lock(); l.seen = append(l.seen, s); l.mu.Unlock() }
func (l *log) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.seen)
}

// httpUpstream answers requests itself and echoes what goes into a tunnel.
func httpUpstream(t *testing.T, l *log) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Basic "))
		l.add(r.Method + " " + r.Host + " " + string(auth))
		if r.Method != http.MethodConnect {
			_, _ = io.WriteString(w, "through")
			return
		}
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		_, _ = io.Copy(c, c)
	}))
	t.Cleanup(s.Close)
	return strings.TrimPrefix(s.URL, "http://")
}

// socksUpstream is a SOCKS5 server with user and password that echoes.
func socksUpstream(t *testing.T, l *log) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				read := func(n int) []byte {
					b := make([]byte, n)
					_, _ = io.ReadFull(r, b)
					return b
				}
				str := func() string { return string(read(int(read(1)[0]))) }
				read(int(read(2)[1]))
				_, _ = c.Write([]byte{5, 2})
				read(1)
				user, pass := str(), str()
				_, _ = c.Write([]byte{1, 0})
				read(4)
				host := str()
				port := binary.BigEndian.Uint16(read(2))
				l.add("SOCKS " + net.JoinHostPort(host, itoa(port)) + " " + user + ":" + pass)
				_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				_, _ = io.Copy(c, r)
			}()
		}
	}()
	return ln.Addr().String()
}

// tunnel opens a CONNECT through the bridge and says what comes back for
// "ping".
func tunnel(t *testing.T, bridge *url.URL, target string) (int, string) {
	c, err := net.Dial("tcp", bridge.Host)
	require.NoError(t, err)
	defer c.Close()
	pass, _ := bridge.User.Password()
	auth := base64.StdEncoding.EncodeToString([]byte(bridge.User.Username() + ":" + pass))
	_, err = io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\nProxy-Authorization: Basic "+auth+"\r\n\r\n")
	require.NoError(t, err)
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
	require.NoError(t, err)
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, ""
	}
	_, err = io.WriteString(c, "ping")
	require.NoError(t, err)
	b := make([]byte, 4)
	_, err = io.ReadFull(r, b)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func TestBridge(t *testing.T) {
	for _, kind := range []string{"http", "socks5"} {
		t.Run(kind, func(t *testing.T) {
			clearEnv(t)
			var l log
			upstream := httpUpstream
			if kind == "socks5" {
				upstream = socksUpstream
			}
			p := New()
			require.NoError(t, p.Listen())
			t.Cleanup(p.Close)
			assert.Empty(t, p.ChildURL(), "nothing is set, so children keep their environment")
			assert.Empty(t, p.ChildEnv())
			p.Set(Config{URL: kind + "://ann@" + upstream(t, &l), Password: "hunter2"})

			bridge, err := url.Parse(p.ChildURL())
			require.NoError(t, err)
			assert.NotContains(t, strings.Join(p.ChildEnv(), " "), "hunter2")
			assert.Contains(t, p.ChildEnv(), "https_proxy="+p.ChildURL())

			code, echo := tunnel(t, bridge, "music.example.com:443")
			assert.Equal(t, http.StatusOK, code)
			assert.Equal(t, "ping", echo)
			want := "CONNECT music.example.com:443 ann:hunter2"
			if kind == "socks5" {
				want = "SOCKS music.example.com:443 ann:hunter2"
			}
			assert.Equal(t, []string{want}, l.all())

			if kind == "http" {
				client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(bridge)}}
				resp, err := client.Get("http://music.example.com/song")
				require.NoError(t, err)
				defer resp.Body.Close()
				body, _ := io.ReadAll(resp.Body)
				assert.Equal(t, "through", string(body))
				assert.Equal(t, "GET music.example.com ann:hunter2", l.all()[1])
			}

			stranger := *bridge
			stranger.User = url.UserPassword("dux", "guess")
			code, _ = tunnel(t, &stranger, "music.example.com:443")
			assert.Equal(t, http.StatusProxyAuthRequired, code, "only this app's children may use the account")
		})
	}
}

// A stream that breaks off must not end like a complete one.
func TestBridgeBrokenAnswer(t *testing.T) {
	clearEnv(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("half"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(proxy.Close)
	p := New()
	require.NoError(t, p.Listen())
	t.Cleanup(p.Close)
	p.Set(Config{URL: proxy.URL})
	bridge, err := url.Parse(p.ChildURL())
	require.NoError(t, err)

	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(bridge)}}
	resp, err := client.Get("http://music.example.com/song")
	require.NoError(t, err)
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

func itoa(n uint16) string { return strconv.Itoa(int(n)) }
