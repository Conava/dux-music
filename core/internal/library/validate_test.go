package library

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/source"
)

// plainSource is a library that only needs to build.
type plainSource struct{ lib source.Library }

func (s plainSource) Library() source.Library                             { return s.lib }
func (s plainSource) Track(context.Context, string) (source.Track, error) { return source.Track{}, nil }
func (s plainSource) StreamURL(context.Context, string) (string, error)   { return "", nil }
func (s plainSource) Close() error                                        { return nil }

func checkedManager(t *testing.T, existing ...source.Library) (*Manager, *Store, *memSecrets) {
	t.Helper()
	store, err := Open(t.Context(), dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	for _, lib := range existing {
		lib.Kind, lib.Enabled = "fake", true
		require.NoError(t, store.AddLibrary(t.Context(), lib))
	}
	keys := &memSecrets{}
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return plainSource{l}, nil
	}}, source.Env{Secrets: keys})
	t.Cleanup(m.Close)
	return m, store, keys
}

func folderConfig(folders ...string) map[string]any {
	out := []any{}
	for _, f := range folders {
		out = append(out, f)
	}
	return map[string]any{"folders": out}
}

func libraryCount(t *testing.T, s *Store) int {
	t.Helper()
	libs, err := s.Libraries(t.Context())
	require.NoError(t, err)
	return len(libs)
}

// refusal is the code and detail an error carries; zero when it has none.
func refusal(err error) Detailed {
	var d Detailed
	if errors.As(err, &d) {
		return d
	}
	var r Reason
	if errors.As(err, &r) {
		return Detailed{Reason: Reason{Code: r.Code}}
	}
	return Detailed{}
}

// A typo'd, doubled or nested folder would become a broken or duplicate
// library; a parent of a library's folder or an unrelated one is fine.
func TestAddRefusesMissingAndTakenFolders(t *testing.T) {
	dir := t.TempDir()
	music := filepath.Join(dir, "music")
	require.NoError(t, os.MkdirAll(filepath.Join(music, "rock"), 0o755))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "other"), 0o755))
	file := filepath.Join(dir, "song.flac")
	require.NoError(t, os.WriteFile(file, nil, 0o644))

	tests := []struct {
		name, folder string
		code, detail string
	}{
		{"missing folder", filepath.Join(dir, "nope"), CodeFolderNotFound, filepath.Join(dir, "nope")},
		{"a file", file, CodeFolderNotFound, file},
		{"same folder", music, CodeFolderInLibrary, "Music"},
		{"same folder spelled with a slash", music + "/", CodeFolderInLibrary, "Music"},
		{"subfolder", filepath.Join(music, "rock"), CodeFolderInLibrary, "Music"},
		{"parent folder", dir, "", ""},
		{"unrelated folder", filepath.Join(dir, "other"), "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, store, _ := checkedManager(t, source.Library{ID: "music", Name: "Music", Config: folderConfig(music)})
			_, err := m.Add(t.Context(), "fake", "New", folderConfig(tt.folder), nil)
			if tt.code == "" {
				require.NoError(t, err)
				assert.Equal(t, 2, libraryCount(t, store))
				return
			}
			assert.Equal(t, tt.code, refusal(err).Code)
			assert.Equal(t, tt.detail, refusal(err).Detail)
			assert.Equal(t, 1, libraryCount(t, store), "nothing is stored")
		})
	}
}

// The same account on the same server, however its address is spelled, is
// refused before its password reaches the keyring; another account isn't.
func TestAddRefusesTheSameServerAccount(t *testing.T) {
	tests := []struct {
		name, url, user string
		refused         bool
	}{
		{"default port and slash", "http://Host:80/", "dani", true},
		{"https", "https://host", "dani", true},
		{"bare host", "host/", "dani", true},
		{"user in other case", "http://host", "DANI", true},
		{"other user", "http://host", "kim", false},
		{"other port", "http://host:4533", "dani", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, store, keys := checkedManager(t, source.Library{ID: "srv", Name: "Server",
				Config: map[string]any{"url": "http://host", "username": "dani"}})
			lib, err := m.Add(t.Context(), "fake", "New", map[string]any{"url": tt.url, "username": tt.user},
				map[string]string{"password": "pw"})
			if !tt.refused {
				require.NoError(t, err)
				assert.Equal(t, 2, libraryCount(t, store))
				return
			}
			assert.Equal(t, CodeServerAdded, refusal(err).Code)
			assert.Equal(t, "Server", refusal(err).Detail)
			assert.Equal(t, 1, libraryCount(t, store))
			assert.False(t, keys.has(lib.ID), "the password isn't kept")
		})
	}
}

// The audit's duplicate server became "127.0.0.1:44279/".
func TestServerAddressLosesItsTrailingSlash(t *testing.T) {
	m, _, _ := checkedManager(t)
	lib, err := m.Add(t.Context(), "fake", "127.0.0.1:44279/", map[string]any{"url": "http://127.0.0.1:44279/", "username": "dani"}, nil)
	require.NoError(t, err)
	stored, err := m.Library(t.Context(), lib.ID)
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:44279", stored.Config["url"])
	assert.Equal(t, "127.0.0.1:44279", stored.Name)
}

// An edit compares against the other libraries only, so a library keeps its
// own folders.
func TestUpdateChecksFoldersAgainstOtherLibraries(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"a", "b", "c"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, d), 0o755))
	}
	a, b, c := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")
	m, _, _ := checkedManager(t,
		source.Library{ID: "a", Name: "A", Config: folderConfig(a)},
		source.Library{ID: "b", Name: "B", Config: folderConfig(b)})

	_, err := m.Update(t.Context(), "a", "", folderConfig(a, c), nil)
	require.NoError(t, err)

	_, err = m.Update(t.Context(), "a", "", folderConfig(a, b), nil)
	assert.Equal(t, CodeFolderInLibrary, refusal(err).Code)
	assert.Equal(t, "B", refusal(err).Detail)
	lib, err := m.Library(t.Context(), "a")
	require.NoError(t, err)
	assert.Equal(t, []string{a, c}, source.ConfigFolders(lib.Config), "the refused edit changed nothing")
}

// probeSource answers a probe like a server of its kind when the address
// serves 200 at /ping. It checks its address the way the real kinds do.
type probeSource struct {
	plainSource
	base   *url.URL
	client *http.Client
}

func (s probeSource) Probe(ctx context.Context) (source.ProbeResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base.JoinPath("ping").String(), nil)
	if err != nil {
		return source.ProbeResult{}, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return source.ProbeResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return source.ProbeResult{}, source.ErrNotRecognized
	}
	return source.ProbeResult{Type: "fake"}, nil
}

func probeManager(t *testing.T, roots *x509.CertPool) *Manager {
	t.Helper()
	store, err := Open(t.Context(), dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		addr, _ := l.Config["url"].(string)
		u, err := source.ServerURL(addr)
		if err != nil {
			return nil, err
		}
		return probeSource{plainSource{l}, u, client}, nil
	}}, source.Env{})
	t.Cleanup(m.Close)
	return m
}

func hostOf(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	require.NoError(t, err)
	return u.Host
}

// Servers print their address without a scheme; the probe finds the one
// that answers and says which it was.
func TestProbeOfABareAddress(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ping" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	plain := httptest.NewServer(ok)
	t.Cleanup(plain.Close)
	secure := httptest.NewTLSServer(ok)
	t.Cleanup(secure.Close)
	other := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(other.Close)
	// Port 1 is outside the ephemeral range: unlike a closed test server's
	// port, no other server on the machine can be given it.
	closedHost := "127.0.0.1:1"
	roots := x509.NewCertPool()
	roots.AddCert(secure.Certificate())

	tests := []struct {
		name, addr, url, code string
	}{
		{"plain http server", hostOf(t, plain.URL), "http://" + hostOf(t, plain.URL), ""},
		{"https server", hostOf(t, secure.URL), "https://" + hostOf(t, secure.URL), ""},
		{"with a scheme as typed", plain.URL, "", ""},
		{"something else answers over http", hostOf(t, other.URL), "", CodeNotRecognized},
		{"nothing answers", closedHost, "", CodeServerUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := probeManager(t, roots).ProbeAddress(t.Context(), "fake", tt.addr)
			if tt.code != "" {
				assert.Equal(t, tt.code, refusal(err).Code)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, AddressProbe{ProbeResult: source.ProbeResult{Type: "fake"}, URL: tt.url}, res)
		})
	}
}

// A sync that can't reach the server marks the library down, which shows
// "Server unreachable" with Try again instead of a generic scan error.
func TestSyncOfAnUnreachableServerMarksItDown(t *testing.T) {
	ctx := t.Context()
	server := newCatalogServer(3)
	m, _ := catalogManager(t, server)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	gone := &url.Error{Op: "Get", URL: "http://a", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	server.set(func() { server.pingErr, server.pageErr = gone, gone })

	_, err = m.Sync(ctx, "srv", nil)
	assert.Equal(t, CodeServerUnreachable, refusal(err).Code)
	infos, err := m.List(ctx)
	require.NoError(t, err)
	assert.False(t, infos[0].Available)
	assert.Equal(t, CodeServerUnreachable, infos[0].ErrorCode)
}

// A failed page on a server that still answers is no reason to call it down.
func TestSyncFailureOfAReachableServerKeepsItUp(t *testing.T) {
	ctx := t.Context()
	server := newCatalogServer(3)
	m, _ := catalogManager(t, server)
	_, err := m.Scan(ctx, "srv", nil)
	require.NoError(t, err)
	server.set(func() { server.changed, server.pageErr = true, &net.OpError{Op: "read", Err: errors.New("reset")} })

	_, err = m.Sync(ctx, "srv", nil)
	require.Error(t, err)
	assert.NotEqual(t, CodeServerUnreachable, refusal(err).Code)
	infos, err := m.List(ctx)
	require.NoError(t, err)
	assert.True(t, infos[0].Available)
}
