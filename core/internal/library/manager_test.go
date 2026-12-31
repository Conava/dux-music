package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/keyring"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

type sessionKindSource struct{ fakeServer }

func (sessionKindSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", Required: []string{"SID"}, DefaultName: "Music"}
}

type anonymousKindSource struct{ fakeServer }

func (anonymousKindSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", DefaultName: "Music", Anonymous: true}
}

type singleKindSource struct{ fakeServer }

// gatedSecrets holds each add at its secrets until all of them got there.
type gatedSecrets struct {
	*memSecrets
	sync.WaitGroup
}

func (g *gatedSecrets) Set(lib, key, v string) error {
	g.Done()
	g.Wait()
	return g.memSecrets.Set(lib, key, v)
}

func (singleKindSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", DefaultName: "Music", SingleLibrary: true}
}

type dueServer struct {
	fakeServer
	due *[]string
}

func (s dueServer) StreamsDue(ids []string) { *s.due = ids }

type sinkSecrets struct{}

func (sinkSecrets) Get(string, string) (string, error) { return "", source.ErrNoSecret }
func (sinkSecrets) Set(string, string, string) error   { return nil }
func (sinkSecrets) Delete(string) error                { return nil }

type gatedServer struct {
	fakeServer
	wait  *atomic.Int64
	asked *atomic.Int32
}

func (s gatedServer) StreamsWait() time.Duration {
	s.asked.Add(1)
	return time.Duration(s.wait.Load())
}

// gatedManager has one library "srv" whose service has a gate.
func gatedManager(t *testing.T, wait *atomic.Int64, asked *atomic.Int32) *Manager {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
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

type slowToClose struct {
	fakeServer
	closing, closed chan struct{}
}

func (s slowToClose) Close() error {
	close(s.closing)
	<-s.closed
	return nil
}

// slowServer answers a ping with what was so when it was asked, once let go.
type slowServer struct {
	fakeServer
	pings chan chan struct{}
}

func (s slowServer) Ping(context.Context) (source.ServerInfo, error) {
	down := s.down.Load()
	answer := make(chan struct{})
	s.pings <- answer
	<-answer
	if down {
		return source.ServerInfo{}, errors.New("connection refused")
	}
	return source.ServerInfo{}, nil
}

// The server comes back while a check that found it gone still runs: Retry
// has to ask again, not leave that check's answer standing.
func TestARetryDuringACheckAsksAgain(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
	var down atomic.Bool
	down.Store(true)
	pings := make(chan chan struct{}, 2)
	m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &slowServer{fakeServer{lib: l, down: &down}, pings}, nil
	}}, source.Env{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	m.awaitAll(ctx)
	retry := func() <-chan Info {
		out := make(chan Info, 1)
		go func() {
			info, err := m.Retry(ctx, "srv")
			assert.NoError(t, err)
			out <- info
		}()
		return out
	}

	first := retry()
	stale := <-pings
	down.Store(false)
	second := retry()
	// Time for the second one to find the first still running.
	time.Sleep(50 * time.Millisecond)
	close(stale)
	<-first
	select {
	case answer := <-pings:
		close(answer)
	case <-time.After(testenv.Wait):
		t.Fatal("the server wasn't asked again")
	}
	assert.True(t, (<-second).Available)
}

// What a failure says about a server, and holds on a rate-limited one.
func TestServerHealthAndHolds(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// A failed track makes the queue skip its server's tracks, quietly until the
		// ping confirms the server is down, then with one notice; a server that
		// answers only loses that one track.
		{"a failed track checks its server", func(t *testing.T) {
			for _, down := range []bool{true, false} {
				ctx := context.Background()
				store, err := Open(ctx, dbPath(t))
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
		}},
		// A sync that can't reach the server marks the library down, which shows
		// "Server unreachable" with Try again instead of a generic scan error. A failed
		// page on a server that still answers is no reason to call it down.
		{"only an unreachable server is down", func(t *testing.T) {
			gone := &url.Error{Op: "Get", URL: "http://a", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
			for _, tt := range []struct {
				name        string
				ping, page  error
				unreachable bool
			}{
				{"unreachable", gone, gone, true},
				{"reachable", nil, &net.OpError{Op: "read", Err: errors.New("reset")}, false},
			} {
				t.Run(tt.name, func(t *testing.T) {
					ctx := t.Context()
					server := newCatalogServer(3)
					m, _ := catalogManager(t, server)
					_, err := m.Scan(ctx, "srv", nil)
					require.NoError(t, err)
					server.set(func() { server.changed, server.pingErr, server.pageErr = true, tt.ping, tt.page })
					_, err = m.Sync(ctx, "srv", nil)
					require.Error(t, err)
					assert.Equal(t, tt.unreachable, refusal(err).Code == CodeServerUnreachable)
					infos, err := m.List(ctx)
					require.NoError(t, err)
					assert.Equal(t, !tt.unreachable, infos[0].Available)
					if tt.unreachable {
						assert.Equal(t, CodeServerUnreachable, infos[0].ErrorCode)
					}
				})
			}
		}},
		// A server that limits requests is there: its tracks stay playable, and an
		// expired sign-in keeps asking for a new login.
		{"a rate limit says nothing", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
			require.NoError(s, err)
			t.Cleanup(func() { store.Close() })
			require.NoError(s, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "Server", Enabled: true}))
			var down atomic.Bool
			down.Store(true)
			ping := make(chan struct{})
			close(ping)
			srv := &fakeServer{down: &down, ping: ping, failure: source.ErrRateLimited}
			m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
				srv.lib = l
				return srv, nil
			}}, source.Env{})
			t.Cleanup(m.Close)
			require.NoError(s, m.Load(ctx))
			code := func() string {
				infos, err := m.List(ctx)
				require.NoError(s, err)
				return infos[0].ErrorCode
			}

			s.Step("a rate limited server is not down")
			m.Recheck(ctx)
			assert.Empty(s, m.Unavailable(ctx, source.Ref{Library: "srv", ID: "x"}).Code)

			s.Step("a check cut short by a rate limit keeps the expired sign-in")
			srv.failure = source.ErrSignInNeeded
			m.Recheck(ctx)
			require.Equal(s, CodeSignInExpired, code())
			srv.failure = source.ErrRateLimited
			m.Recheck(ctx)
			assert.Equal(s, CodeSignInExpired, code())
		}},
		// A refused stream holds the whole library back until the service's gate, asked
		// now and then, lets streams through again.
		{"held until streams are given again", func(t *testing.T) {
			s := testenv.NewSteps(t)
			var wait atomic.Int64
			var asked atomic.Int32
			m := gatedManager(s.T, &wait, &asked)
			ref, other := source.Ref{Library: "srv", ID: "a"}, source.Ref{Library: "srv", ID: "b"}
			age := func(d time.Duration) {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.held["srv"].looked = m.held["srv"].looked.Add(-d)
				m.held["srv"].until = m.held["srv"].until.Add(-d)
			}

			s.Step("a track's own fault holds nothing")
			assert.False(s, m.StreamFailed(ref, source.ErrTrackUnavailable))
			assert.False(s, m.Held(ref))

			s.Step("a refusal holds every track, without asking the gate for each")
			wait.Store(int64(time.Hour))
			require.True(s, m.StreamFailed(ref, fmt.Errorf("x: %w", source.ErrBotCheck)))
			asked.Store(0)
			for range 1000 {
				require.True(s, m.Held(other))
			}
			assert.LessOrEqual(s, asked.Load(), int32(2))

			s.Step("it holds as long as the refusal lasts")
			age(2 * holdFor)
			assert.True(s, m.Held(other))
			assert.True(s, m.CanAsk(other), "a gate can be asked early")
			wait.Store(0)
			age(time.Minute)
			assert.False(s, m.Held(other))

			s.Step("a track of its own holds no library")
			assert.False(s, m.StreamFailed(ref, source.ErrAgeRestricted))
			require.True(s, m.StreamFailed(ref, source.ErrNoConnection))
			assert.True(s, m.Held(other))
			assert.False(s, m.CanAsk(other), "a lookup doesn't reach an unreachable server")
			age(holdFor)
			assert.False(s, m.Held(other))
			require.True(s, m.StreamFailed(ref, source.ErrRateLimited))
			assert.True(s, m.StreamWorked(other))
			assert.False(s, m.Held(ref))

			s.Step("it ends while asked all the time, and the queue hears of it")
			m.gateEvery = 50 * time.Millisecond
			wait.Store(int64(time.Hour))
			require.True(s, m.StreamFailed(ref, source.ErrBotCheck))
			wait.Store(0)
			start := time.Now()
			for m.Held(ref) {
				require.Less(s, time.Since(start), testenv.Wait)
				time.Sleep(5 * time.Millisecond)
			}
			before := m.changes.Load()
			require.True(s, m.StreamFailed(ref, source.ErrNoConnection))
			assert.Greater(s, m.changes.Load(), before)
			before = m.changes.Load()
			m.endHold(ref.Library, nil)
			assert.Greater(s, m.changes.Load(), before)
		}},
		{"copies of a held library are looked up once", func(t *testing.T) {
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
		}},
		// Each library hears of its own tracks, and when they are over.
		{"libraries hear which tracks are due", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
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
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

func closedChan() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// Sources are built in the background and count as soon as they are rebuilt.
func TestBuildingLibraries(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// Startup doesn't wait for a library whose build blocks (a keyring
		// prompt); using that library waits for it.
		{"load doesn't wait", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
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
		}},
		// The queue hears of a rebuilt library before its old source has closed.
		{"a rebuilt library counts at once", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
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
		}},
		{"no cache means unknown", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			m := NewManager(store, source.Registry{}, source.Env{})
			t.Cleanup(m.Close)
			has, known := m.HasCopy(ctx, source.Ref{Library: "srv", ID: "a"})
			assert.False(t, has)
			assert.False(t, known)
		}},
		// A locked keyring is no verdict: a retry builds the library again.
		{"a failed build is tried again", func(t *testing.T) {
			ctx := t.Context()
			store, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "srv", Kind: "fake", Name: "S", Enabled: true}))
			var locked atomic.Bool
			locked.Store(true)
			m := NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
				if locked.Load() {
					return nil, keyring.ErrLocked
				}
				return &fakeServer{lib: l, down: &atomic.Bool{}, ping: closedChan()}, nil
			}}, source.Env{})
			t.Cleanup(m.Close)
			require.NoError(t, m.Load(ctx))
			info, err := m.Retry(ctx, "srv")
			require.NoError(t, err)
			assert.Equal(t, CodeKeyringLocked, info.ErrorCode)
			locked.Store(false)
			info, err = m.Retry(ctx, "srv")
			require.NoError(t, err)
			assert.True(t, info.Available)
			_, err = m.Retry(ctx, "nope")
			assert.Error(t, err)
			m.Failed(source.Ref{Library: "nope"}, func() { t.Error("nothing to check") })
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// Which libraries a kind allows and which accounts are the same.
func TestSigningIn(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// Only kinds whose source asks for a browser session are listed, in kind order.
		{"session kinds", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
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
		}},
		// Only a kind that says so can be added without an account, and its hearts
		// then stay in the app.
		{"without an account", func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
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
		}},
		{"one library per kind", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			newManager := func(secrets source.Secrets) (*Manager, *Store) {
				store, err := Open(ctx, dbPath(t))
				require.NoError(s, err)
				t.Cleanup(func() { store.Close() })
				m := NewManager(store, source.Registry{
					"solo": func(l source.Library, _ source.Env) (source.Source, error) {
						return &singleKindSource{fakeServer{lib: l}}, nil
					},
					"many": func(l source.Library, _ source.Env) (source.Source, error) {
						return &sessionKindSource{fakeServer{lib: l}}, nil
					},
				}, source.Env{Secrets: secrets})
				t.Cleanup(m.Close)
				return m, store
			}
			m, store := newManager(&memSecrets{})

			s.Step("a second one is refused and names the first")
			_, err := m.Add(ctx, "solo", "Music", map[string]any{}, nil)
			require.NoError(s, err)
			_, err = m.Add(ctx, "solo", "Again", map[string]any{}, nil)
			assert.Equal(s, CodeKindAdded, refusal(err).Code)
			assert.Equal(s, "Music", refusal(err).Detail)
			assert.Equal(s, 1, libraryCount(s, store))

			s.Step("other kinds take as many as wanted")
			_, err = m.Add(ctx, "many", "One", map[string]any{}, nil)
			require.NoError(s, err)
			_, err = m.Add(ctx, "many", "Two", map[string]any{}, nil)
			require.NoError(s, err)
			assert.Equal(s, 3, libraryCount(s, store))

			s.Step("adds that race past the first check still leave one")
			gate := &gatedSecrets{memSecrets: &memSecrets{}}
			gate.Add(8)
			m, store = newManager(gate)
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() { _, _ = m.Add(ctx, "solo", "Music", map[string]any{}, map[string]string{"password": "p"}) })
			}
			wg.Wait()
			assert.Equal(s, 1, libraryCount(s, store))
		}},
		{"which address is another server", func(t *testing.T) {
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
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// Editing and failing never leaves a secret behind or in the wrong place.
func TestSecretsAreKeptSafe(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// An edit keeps the stored password from a server the user just typed in, a
		// refused one changes nothing, and removing takes the secrets along.
		{"editing a server", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			store, err := Open(ctx, dbPath(t))
			require.NoError(s, err)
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
			var mu sync.Mutex
			var notices []string
			m.SetPublish(func(topic string, data any) {
				if topic == player.TopicError {
					mu.Lock()
					notices = append(notices, data.(map[string]string)["code"])
					mu.Unlock()
				}
			})

			s.Step("a failed add leaves no library and no secrets")
			_, err = m.Add(ctx, "fake", "Bad", map[string]any{"url": "https://a.example"}, map[string]string{"password": "wrong"})
			require.Error(s, err)
			assert.Zero(s, libraryCount(s, store))
			secrets.Range(func(k, _ any) bool {
				assert.Fail(s, "the failed add's secrets stayed", "%v", k)
				return true
			})

			s.Step("a refused edit changes nothing")
			lib, err := m.Add(ctx, "fake", "Good", map[string]any{"url": "https://a.example:4533"}, map[string]string{"password": "pw"})
			require.NoError(s, err)
			_, err = m.Update(ctx, lib.ID, "Renamed", map[string]any{"url": "https://a.example:4533/x"}, map[string]string{"password": "wrong"})
			require.Error(s, err)
			got, err := m.Library(ctx, lib.ID)
			require.NoError(s, err)
			assert.Equal(s, "Good", got.Name)
			assert.Equal(s, "https://a.example:4533", got.Config["url"])
			stored, err := secrets.Get(lib.ID, "password")
			require.NoError(s, err)
			assert.Equal(s, "pw", stored, "a refused edit keeps the stored password")

			s.Step("another server needs the password, another path doesn't")
			_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://a.example:4533/navidrome"}, nil)
			require.NoError(s, err, "same server, other path")
			_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://b.example"}, nil)
			require.Error(s, err)
			_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://c.example"}, map[string]string{"password": ""})
			require.NoError(s, err, "an account without a password can move too")
			_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://b.example"}, map[string]string{"password": "pw2"})
			require.NoError(s, err)
			stored, err = secrets.Get(lib.ID, "password")
			require.NoError(s, err)
			assert.Equal(s, "pw2", stored, "the new password replaced the stored one")

			s.Step("removing takes the secrets, and the queue passes over its tracks quietly")
			ref := source.Ref{Library: lib.ID, ID: "a"}
			require.False(s, m.Skip(ref))
			require.NoError(s, m.Remove(ctx, lib.ID))
			assert.False(s, secrets.has(lib.ID))
			_, err = m.Get(lib.ID)
			require.ErrorIs(s, err, source.ErrNotFound)
			assert.True(s, m.Skip(ref))
			mu.Lock()
			defer mu.Unlock()
			assert.Empty(s, notices)
		}},
		// Storing the session can fail on the keyring side only: that reads as the
		// keyring, whatever the error says, and leaves nothing behind.
		{"a failing keyring leaves nothing", func(t *testing.T) {
			tests := []struct {
				name string
				err  error
				want string
			}{
				{"keyring locked", fmt.Errorf("prompt dismissed: %w", keyring.ErrLocked), CodeKeyringLocked},
				{"no keyring", keyring.ErrUnavailable, CodeNoKeyring},
				{"any other failure", errors.New("collection missing"), CodeOpenFailed},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					secrets := failSecrets{&memSecrets{}, "sessionFor", tt.err}
					m, _, ev := newQCManagerWith(t, secrets)
					_, _, err := m.QuickConnectStart(context.Background(), "", "qc", "Home", map[string]any{"url": "https://a.example"}, nil)
					require.NoError(t, err)
					got := ev.next(t)
					assert.Equal(t, QuickConnectFailed, got["state"])
					assert.Equal(t, tt.want, got["errorCode"])
					assert.False(t, secrets.has(got["library"].(string)), "no token is left under a library that was never added")
				})
			}
			// A second or third key failing to store leaves no first one behind.
			t.Run("adding by hand", func(t *testing.T) {
				secrets := failSecrets{&memSecrets{}, "userId", errors.New("no space")}
				m, _, _ := newQCManagerWith(t, secrets)
				_, err := m.Add(context.Background(), "qc", "Home", map[string]any{"url": "https://a.example", "username": "d"},
					map[string]string{"token": "t", "userId": "u"})
				require.Error(t, err)
				secrets.memSecrets.Range(func(k, _ any) bool {
					t.Errorf("left behind: %v", k)
					return true
				})
			})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
