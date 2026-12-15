package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/keyring"
	"github.com/Conava/dux-player/core/internal/player"
	"github.com/Conava/dux-player/core/internal/source"
)

type fakeServer struct {
	lib  source.Library
	down *atomic.Bool
	ping chan struct{}
	// failure is what a ping fails with while down; nil is a refused connection.
	failure error
}

func (s fakeServer) Library() source.Library                             { return s.lib }
func (s fakeServer) Track(context.Context, string) (source.Track, error) { return source.Track{}, nil }
func (s fakeServer) StreamURL(context.Context, string) (string, error)   { return "http://srv/x", nil }
func (s fakeServer) Close() error                                        { return nil }
func (s fakeServer) Ping(context.Context) (source.ServerInfo, error) {
	<-s.ping
	if s.down.Load() {
		return source.ServerInfo{}, cmp.Or(s.failure, errors.New("connection refused"))
	}
	return source.ServerInfo{}, nil
}

// A failed track makes the queue skip its server's tracks, quietly until the
// ping confirms the server is down, then with one notice; a server that
// answers only loses that one track.
func TestFailedTrackChecksItsServer(t *testing.T) {
	for _, down := range []bool{true, false} {
		ctx := context.Background()
		store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
		require.NoError(t, err)
		t.Cleanup(func() { store.Close() })
		lib := source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}
		require.NoError(t, store.AddLibrary(ctx, lib))
		var isDown atomic.Bool
		ping := make(chan struct{})
		m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
			return &fakeServer{lib: l, down: &isDown, ping: ping}, nil
		}}, source.Env{})
		t.Cleanup(m.Close)
		require.NoError(t, m.Load(ctx))
		m.awaitAll(ctx)
		var mu sync.Mutex
		var notices []string
		m.SetPublish(func(topic string, data any) {
			if topic == player.TopicError {
				mu.Lock()
				notices = append(notices, data.(map[string]string)["code"])
				mu.Unlock()
			}
		})
		ref := source.Ref{Library: "srv", ID: "a"}
		require.False(t, m.Skip(ref))

		isDown.Store(down)
		rechecked := make(chan struct{})
		m.Failed(ref, func() { close(rechecked) })
		assert.True(t, m.Skip(ref), "skipped while the ping runs")
		mu.Lock()
		assert.Empty(t, notices, "no notice before the ping answers")
		mu.Unlock()
		close(ping)
		select {
		case <-rechecked:
		case <-time.After(5 * time.Second):
			t.Fatal("no recheck")
		}
		assert.Equal(t, down, m.Skip(ref), "down=%v", down)
		m.Skip(ref)
		mu.Lock()
		assert.Len(t, notices, map[bool]int{true: 1, false: 0}[down], "down=%v", down)
		mu.Unlock()
	}
}

// Removing a library is the user's own act: the queue passes over its tracks
// until the player drops them, without a notice.
func TestRemovedLibrarySkipsQuietly(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	ping := make(chan struct{})
	close(ping)
	var down atomic.Bool
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &fakeServer{lib: l, down: &down, ping: ping}, nil
	}}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(m.Close)
	lib, err := m.Add(ctx, "fake", "S", map[string]any{"url": "https://a.example"}, nil)
	require.NoError(t, err)
	var mu sync.Mutex
	var notices []string
	m.SetPublish(func(topic string, data any) {
		if topic == player.TopicError {
			mu.Lock()
			notices = append(notices, data.(map[string]string)["code"])
			mu.Unlock()
		}
	})
	ref := source.Ref{Library: lib.ID, ID: "a"}
	require.False(t, m.Skip(ref))

	require.NoError(t, m.Remove(ctx, lib.ID))
	assert.True(t, m.Skip(ref))
	mu.Lock()
	assert.Empty(t, notices)
	mu.Unlock()
}

type memSecrets struct{ sync.Map }

func (m *memSecrets) Get(lib, key string) (string, error) {
	v, ok := m.Load(lib + "/" + key)
	if !ok {
		return "", fmt.Errorf("no %s: %w", key, source.ErrNoSecret)
	}
	return v.(string), nil
}
func (m *memSecrets) DeleteKey(lib, key string) error { m.Map.Delete(lib + "/" + key); return nil }
func (m *memSecrets) Set(lib, key, v string) error    { m.Store(lib+"/"+key, v); return nil }
func (m *memSecrets) Delete(lib string) error {
	m.Range(func(k, _ any) bool {
		if strings.HasPrefix(k.(string), lib+"/") {
			m.Map.Delete(k)
		}
		return true
	})
	return nil
}

func (m *memSecrets) has(lib string) bool {
	found := false
	m.Range(func(k, _ any) bool {
		found = found || strings.HasPrefix(k.(string), lib+"/")
		return true
	})
	return found
}

// The stored password must not be sent to a server the user just typed in.
func TestMovingAServerNeedsThePassword(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	ping := make(chan struct{})
	close(ping)
	var down atomic.Bool
	secrets := &memSecrets{}
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &fakeServer{lib: l, down: &down, ping: ping}, nil
	}}, source.Env{Secrets: secrets})
	t.Cleanup(m.Close)
	lib, err := m.Add(ctx, "fake", "S", map[string]any{"url": "https://a.example:4533"}, map[string]string{"password": "pw"})
	require.NoError(t, err)

	_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://a.example:4533/navidrome"}, nil)
	require.NoError(t, err, "same server, other path")
	_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://b.example"}, nil)
	require.Error(t, err)
	_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://c.example"}, map[string]string{"password": ""})
	require.NoError(t, err, "an account without a password can move too")
	_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://b.example"}, map[string]string{"password": "pw2"})
	require.NoError(t, err)
	stored, err := secrets.Get(lib.ID, "password")
	require.NoError(t, err)
	assert.Equal(t, "pw2", stored, "the new password replaced the stored one")
}

// A library that can't be built leaves nothing behind (no stored config, no
// secrets); a bad edit changes nothing; removing takes its secrets along.
func TestManagerEditsAndSecrets(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	ping := make(chan struct{})
	close(ping)
	var down atomic.Bool
	secrets := &memSecrets{}
	m := NewManager(store, source.Registry{"fake": func(l source.Library, env source.Env) (source.Source, error) {
		if pw, _ := env.Secrets.Get(l.ID, "password"); pw == "wrong" {
			return nil, errors.New("refused")
		}
		return &fakeServer{lib: l, down: &down, ping: ping}, nil
	}}, source.Env{Secrets: secrets})
	t.Cleanup(m.Close)

	_, err = m.Add(ctx, "fake", "Bad", map[string]any{"url": "https://a.example"}, map[string]string{"password": "wrong"})
	require.Error(t, err)
	libs, err := store.Libraries(ctx)
	require.NoError(t, err)
	assert.Empty(t, libs)
	empty := true
	secrets.Range(func(any, any) bool { empty = false; return false })
	assert.True(t, empty, "the failed add's secrets are gone")

	lib, err := m.Add(ctx, "fake", "Good", map[string]any{"url": "https://a.example"}, map[string]string{"password": "pw"})
	require.NoError(t, err)
	_, err = m.Update(ctx, lib.ID, "Renamed", map[string]any{"url": "https://a.example/x"}, map[string]string{"password": "wrong"})
	require.Error(t, err)
	got, err := m.Library(ctx, lib.ID)
	require.NoError(t, err)
	assert.Equal(t, "Good", got.Name)
	assert.Equal(t, "https://a.example", got.Config["url"])
	pw, err := secrets.Get(lib.ID, "password")
	require.NoError(t, err)
	assert.Equal(t, "pw", pw, "a refused edit keeps the stored password")

	require.NoError(t, m.Remove(ctx, lib.ID))
	assert.False(t, secrets.has(lib.ID))
	_, err = m.Get(lib.ID)
	require.ErrorIs(t, err, source.ErrNotFound)
}

// Startup doesn't wait for a library whose build blocks (a keyring
// prompt); using that library waits for it.
func TestLoadBuildsInTheBackground(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "S", Enabled: true}))
	release := make(chan struct{})
	ping := make(chan struct{})
	close(ping)
	var down atomic.Bool
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		<-release
		return &fakeServer{lib: l, down: &down, ping: ping}, nil
	}}, source.Env{})
	t.Cleanup(m.Close)

	loaded := make(chan error)
	go func() { loaded <- m.Load(ctx) }()
	select {
	case err := <-loaded:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Load waited for the build")
	}
	assert.Empty(t, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "a"}), "a starting library isn't skipped")
	got := make(chan error)
	go func() {
		_, err := m.Tracks(ctx, []source.Ref{{Library: "srv", ID: "a"}, {Library: "srv", ID: "b"}})
		got <- err
	}()
	close(release)
	select {
	case err := <-got:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("lookup never finished")
	}
}

// A library that fails to build shows a fixed reason, never the raw error.
func TestBuildReason(t *testing.T) {
	tests := []struct {
		err  error
		code string
	}{
		{fmt.Errorf("password for x: keyring: %w", keyring.ErrLocked), CodeKeyringLocked},
		{fmt.Errorf("password for x: %w", keyring.ErrUnavailable), CodeNoKeyring},
		{errors.New("dial tcp 10.0.0.1:443: secret detail"), CodeOpenFailed},
	}
	for _, tt := range tests {
		r := buildReason(tt.err)
		assert.Equal(t, tt.code, r.Code)
		assert.NotContains(t, r.Message, "secret detail")
	}
}

func TestHasCopyIsUnknownWithoutACache(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := NewManager(store, source.Registry{}, source.Env{})
	t.Cleanup(m.Close)
	has, known := m.HasCopy(ctx, source.Ref{Library: "srv", ID: "a"})
	assert.False(t, has)
	assert.False(t, known)
}

func TestOtherServer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"http://h", "http://h:80", false},
		{"https://h", "https://h:443", false},
		{"http://h", "https://h", false},
		{"http://h:80", "https://h:443", false},
		{"http://H/", "http://h", false},
		{"http://h", "http://h:8096", true},
		{"http://h:443", "https://h", true},
		{"http://h", "http://other", true},
		{"http://h/a", "http://h/b", true},
	} {
		assert.Equal(t, c.want, otherServer(c.a, c.b), "%s to %s", c.a, c.b)
	}
}

type sessionKindSource struct{ fakeServer }

func (sessionKindSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", Required: []string{"SID"}, DefaultName: "Music"}
}

// Only kinds whose source asks for a browser session are listed, in kind order.
func TestSessionKindsListOnlySessionSources(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	built := 0
	m := NewManager(store, source.Registry{
		"zeta": func(l source.Library, _ source.Env) (source.Source, error) {
			built++
			return &sessionKindSource{fakeServer{lib: l}}, nil
		},
		"plain": func(l source.Library, _ source.Env) (source.Source, error) { return &fakeServer{lib: l}, nil },
		"alpha": func(l source.Library, _ source.Env) (source.Source, error) {
			built++
			return &sessionKindSource{fakeServer{lib: l}}, nil
		},
	}, source.Env{})
	t.Cleanup(m.Close)

	assert.Equal(t, []string{"alpha", "zeta"}, m.SessionKinds())
	assert.Equal(t, []string{"alpha", "zeta"}, m.SessionKinds())
	assert.Equal(t, 2, built, "the answer is cached")
	_, ok := m.SessionSpec("alpha")
	assert.True(t, ok)
	_, ok = m.SessionSpec("plain")
	assert.False(t, ok)
	_, ok = m.SessionSpec("plain")
	assert.False(t, ok)
	assert.Equal(t, 2, built, "specs are built once per kind")

	spec, ok := m.SessionSpec("zeta")
	assert.True(t, ok)
	assert.Equal(t, "Music", spec.DefaultName)
	_, ok = m.SessionSpec("nope")
	assert.False(t, ok)
}

type anonymousKindSource struct{ fakeServer }

func (anonymousKindSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", DefaultName: "Music", Anonymous: true}
}

// Only a kind that says so can be added without an account, and its hearts
// then stay in the app.
func TestWithoutAnAccountNeedsAKindThatAllowsIt(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := NewManager(store, source.Registry{
		"open": func(l source.Library, _ source.Env) (source.Source, error) {
			return &anonymousKindSource{fakeServer{lib: l}}, nil
		},
		"strict": func(l source.Library, _ source.Env) (source.Source, error) {
			return &sessionKindSource{fakeServer{lib: l}}, nil
		},
		"plain": func(l source.Library, _ source.Env) (source.Source, error) { return &fakeServer{lib: l}, nil },
	}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(m.Close)
	config := func() map[string]any { return map[string]any{source.ConfigAnonymous: true} }

	for _, kind := range []string{"strict", "plain"} {
		_, err = m.Add(ctx, kind, "Music", config(), nil)
		assert.Error(t, err, kind)
	}
	assert.Zero(t, libraryCount(t, store))

	lib, err := m.Add(ctx, "open", "Music", config(), nil)
	require.NoError(t, err)
	assert.Equal(t, false, lib.Config[source.ConfigSyncFavorites])
	assert.False(t, m.SyncFavorites(lib.ID))
}

type singleKindSource struct{ fakeServer }

func (singleKindSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", DefaultName: "Music", SingleLibrary: true}
}

func TestAKindWithOneLibraryRefusesASecond(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := NewManager(store, source.Registry{
		"solo": func(l source.Library, _ source.Env) (source.Source, error) {
			return &singleKindSource{fakeServer{lib: l}}, nil
		},
		"many": func(l source.Library, _ source.Env) (source.Source, error) {
			return &sessionKindSource{fakeServer{lib: l}}, nil
		},
	}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(m.Close)

	_, err = m.Add(ctx, "solo", "Music", map[string]any{}, nil)
	require.NoError(t, err)
	_, err = m.Add(ctx, "solo", "Again", map[string]any{}, nil)
	assert.Equal(t, CodeKindAdded, refusal(err).Code)
	assert.Equal(t, "Music", refusal(err).Detail)
	assert.Equal(t, 1, libraryCount(t, store))

	_, err = m.Add(ctx, "many", "One", map[string]any{}, nil)
	require.NoError(t, err)
	_, err = m.Add(ctx, "many", "Two", map[string]any{}, nil)
	require.NoError(t, err)
	assert.Equal(t, 3, libraryCount(t, store))
}

// Adds that race past the first check still leave one library of a single kind.
func TestConcurrentAddsOfASingleKindLeaveOne(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := NewManager(store, source.Registry{
		"solo": func(l source.Library, _ source.Env) (source.Source, error) {
			return &singleKindSource{fakeServer{lib: l}}, nil
		},
	}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(m.Close)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = m.Add(ctx, "solo", "Music", map[string]any{}, nil) })
	}
	wg.Wait()
	assert.Equal(t, 1, libraryCount(t, store))
}

// A server that limits requests is there: its tracks stay playable.
func TestARateLimitedServerIsNotDown(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	lib := source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}
	require.NoError(t, store.AddLibrary(ctx, lib))
	var down atomic.Bool
	down.Store(true)
	ping := make(chan struct{})
	close(ping)
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &fakeServer{lib: l, down: &down, ping: ping, failure: source.ErrRateLimited}, nil
	}}, source.Env{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.Recheck(ctx)
	assert.Empty(t, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "x"}).Code)
}

// A check cut short by a rate limit says nothing about the sign-in: an expired
// one keeps asking for a new login.
func TestARateLimitKeepsTheExpiredSignIn(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	lib := source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}
	require.NoError(t, store.AddLibrary(ctx, lib))
	var down atomic.Bool
	down.Store(true)
	ping := make(chan struct{})
	close(ping)
	srv := &fakeServer{down: &down, ping: ping, failure: source.ErrSignInNeeded}
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		srv.lib = l
		return srv, nil
	}}, source.Env{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.Recheck(ctx)
	code := func() string {
		infos, err := m.List(ctx)
		require.NoError(t, err)
		return infos[0].ErrorCode
	}
	require.Equal(t, CodeSignInExpired, code())
	srv.failure = source.ErrRateLimited
	m.Recheck(ctx)
	assert.Equal(t, CodeSignInExpired, code())
}

type dueServer struct {
	fakeServer
	due *[]string
}

func (s dueServer) StreamsDue(ids []string) { *s.due = ids }

// Each library hears of its own tracks, and when they are over.
func TestLibrariesHearWhichOfTheirTracksAreDue(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	heard := map[string]*[]string{"one": {}, "two": {}}
	for id := range heard {
		require.NoError(t, store.AddLibrary(ctx, source.Library{ID: id, Kind: "fake", Name: id, Enabled: true}))
	}
	ping := make(chan struct{})
	close(ping)
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &dueServer{fakeServer{lib: l, down: &atomic.Bool{}, ping: ping}, heard[l.ID]}, nil
	}}, source.Env{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.awaitAll(ctx)
	m.StreamsDue([]source.Ref{{Library: "one", ID: "a"}, {Library: "two", ID: "b"}})
	assert.Equal(t, []string{"a"}, *heard["one"])
	assert.Equal(t, []string{"b"}, *heard["two"])
	m.StreamsDue([]source.Ref{{Library: "two", ID: "c"}})
	assert.Empty(t, *heard["one"])
}

func TestWhyASignInFailed(t *testing.T) {
	for _, tt := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("account: %w", source.ErrRateLimited), CodeRateLimited},
		{fmt.Errorf("couldn't reach it: %w", source.ErrNoConnection), CodeServerUnreachable},
		{errors.New("something else"), CodeTestFailed},
	} {
		assert.Equal(t, tt.code, testFailure(tt.err).Code, tt.err.Error())
	}
}

type sessionServer struct {
	fakeServer
	accepted *atomic.Int32
}

func (s sessionServer) SessionAccepted() { s.accepted.Add(1) }

// Only a sign-in tells the library about a new session: not a new name, and
// not a session the service refused.
func TestALibraryHearsOfAnAcceptedSignIn(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	lib := source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}
	require.NoError(t, store.AddLibrary(ctx, lib))
	var down atomic.Bool
	var accepted atomic.Int32
	ping := make(chan struct{})
	close(ping)
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &sessionServer{fakeServer{lib: l, down: &down, ping: ping, failure: source.ErrSignInNeeded}, &accepted}, nil
	}}, source.Env{Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.awaitAll(ctx)
	_, err = m.Update(ctx, "srv", "Renamed", nil, nil)
	require.NoError(t, err)
	assert.Zero(t, accepted.Load())
	cookies := map[string]string{source.SecretCookies: "SAPISID=x"}
	_, err = m.Update(ctx, "srv", "", nil, cookies)
	require.NoError(t, err)
	assert.EqualValues(t, 1, accepted.Load())
	down.Store(true)
	_, err = m.Update(ctx, "srv", "", nil, cookies)
	require.NoError(t, err)
	assert.EqualValues(t, 1, accepted.Load())
}

type sinkSecrets struct{}

func (sinkSecrets) Get(string, string) (string, error) { return "", source.ErrNoSecret }
func (sinkSecrets) Set(string, string, string) error   { return nil }
func (sinkSecrets) Delete(string) error                { return nil }

type gatedServer struct {
	fakeServer
	wait  *atomic.Int64
	asked *atomic.Int32
}

func (s gatedServer) StreamsWait(bool) time.Duration {
	s.asked.Add(1)
	return time.Duration(s.wait.Load())
}

// gatedManager has one library "srv" whose service has a gate.
func gatedManager(t *testing.T, wait *atomic.Int64, asked *atomic.Int32) *Manager {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	var down atomic.Bool
	ping := make(chan struct{})
	close(ping)
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &gatedServer{fakeServer{lib: l, down: &down, ping: ping}, wait, asked}, nil
	}}, source.Env{Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.awaitAll(ctx)
	return m
}

func TestALibraryIsHeldUntilItsServiceGivesStreamsAgain(t *testing.T) {
	var wait atomic.Int64
	var asked atomic.Int32
	m := gatedManager(t, &wait, &asked)
	ref, other := source.Ref{Library: "srv", ID: "a"}, source.Ref{Library: "srv", ID: "b"}

	assert.False(t, m.StreamFailed(ref, source.ErrTrackUnavailable), "that is the track's own fault")
	assert.False(t, m.Held(ref))

	wait.Store(int64(time.Hour))
	require.True(t, m.StreamFailed(ref, fmt.Errorf("x: %w", source.ErrBotCheck)))
	asked.Store(0)
	for range 1000 {
		require.True(t, m.Held(other))
	}
	assert.LessOrEqual(t, asked.Load(), int32(2), "a long queue doesn't ask the gate for each track")
	age := func(d time.Duration) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.held["srv"].looked = m.held["srv"].looked.Add(-d)
		m.held["srv"].until = m.held["srv"].until.Add(-d)
	}
	age(2 * holdFor)
	assert.True(t, m.Held(other), "as long as the refusal lasts")
	wait.Store(0)
	age(time.Minute)
	assert.False(t, m.Held(other))

	assert.False(t, m.StreamFailed(ref, fmt.Errorf("%w (%w)", source.ErrBotCheck, source.ErrAgeRestricted)),
		"only its own way to the stream was refused")

	require.True(t, m.StreamFailed(ref, source.ErrNoConnection))
	assert.True(t, m.Held(other))
	age(holdFor)
	assert.False(t, m.Held(other))

	require.True(t, m.StreamFailed(ref, source.ErrRateLimited))
	assert.True(t, m.StreamWorked(other))
	assert.False(t, m.Held(ref))
}

// The queue asks several times a second while another library plays.
func TestAHoldEndsWhileItIsAskedForAllTheTime(t *testing.T) {
	var wait atomic.Int64
	var asked atomic.Int32
	m := gatedManager(t, &wait, &asked)
	ref := source.Ref{Library: "srv", ID: "a"}
	wait.Store(int64(time.Hour))
	require.True(t, m.StreamFailed(ref, source.ErrBotCheck))
	wait.Store(0)
	start := time.Now()
	for m.Held(ref) {
		require.Less(t, time.Since(start), 3*gateEvery)
		time.Sleep(20 * time.Millisecond)
	}
	before := m.changes.Load()
	require.True(t, m.StreamFailed(ref, source.ErrNoConnection))
	assert.Greater(t, m.changes.Load(), before)
	before = m.changes.Load()
	m.endHold(ref.Library, nil)
	assert.Greater(t, m.changes.Load(), before, "the queue hears of it")
}

// copiesIndex counts the questions to the index of the copies.
type copiesIndex struct {
	Offline
	asked, changes *atomic.Uint64
	copy           *atomic.Value
}

func (c copiesIndex) Has(_ context.Context, ref source.Ref) (bool, bool) {
	c.asked.Add(1)
	return ref.ID == c.copy.Load(), true
}
func (c copiesIndex) Buffered(context.Context, source.Ref) (player.Stream, bool) {
	return player.Stream{}, false
}
func (c copiesIndex) Changes() uint64 { return c.changes.Load() }

func TestTheCopiesOfAHeldLibraryAreLookedUpOnce(t *testing.T) {
	var wait atomic.Int64
	var asked atomic.Int32
	m := gatedManager(t, &wait, &asked)
	c := copiesIndex{asked: new(atomic.Uint64), changes: new(atomic.Uint64), copy: new(atomic.Value)}
	c.copy.Store("")
	m.SetOffline(c)
	wait.Store(int64(time.Hour))
	require.True(t, m.StreamFailed(source.Ref{Library: "srv", ID: "0"}, source.ErrBotCheck))
	c.asked.Store(0)
	held := func() (n int) {
		for i := range 5000 {
			if m.Held(source.Ref{Library: "srv", ID: fmt.Sprint(i)}) {
				n++
			}
		}
		return n
	}
	for range 10 {
		require.Equal(t, 5000, held())
	}
	assert.EqualValues(t, 5000, c.asked.Load())
	stamp := m.Stamp()
	c.copy.Store("77")
	c.changes.Add(1)
	assert.NotEqual(t, stamp, m.Stamp())
	assert.Equal(t, 4999, held(), "a track that is on the device now plays")
}

type slowToClose struct {
	fakeServer
	closing, closed chan struct{}
}

func (s slowToClose) Close() error {
	close(s.closing)
	<-s.closed
	return nil
}

// The queue hears of a rebuilt library before its old source has closed.
func TestARebuiltLibraryCountsAtOnce(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return fakeServer{lib: l}, nil
	}}, source.Env{Secrets: sinkSecrets{}})
	t.Cleanup(m.Close)
	lib := source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}
	old := slowToClose{fakeServer{lib: lib}, make(chan struct{}), make(chan struct{})}
	m.sources["srv"] = old
	before := m.changes.Load()
	done := make(chan struct{})
	go func() { m.build(lib); close(done) }()
	<-old.closing
	assert.Greater(t, m.changes.Load(), before)
	close(old.closed)
	<-done
}
