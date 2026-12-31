package library

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// qcServer is a server source with Quick Connect whose answers the test
// scripts.
type qcServer struct {
	lib    source.Library
	env    source.Env
	script *qcScript
}

type qcScript struct {
	mu       sync.Mutex
	pingErr  error
	pings    int
	polls    []error // errors to answer with, in order; then approved
	pollNum  int
	startErr error
	finished []string // library ids that traded a secret
	// callRefused is what the source reports after a call met a refusal.
	callRefused bool
	// finishWait, when set, is closed as the exchange starts and holds it
	// until the request is cancelled.
	finishWait chan struct{}
}

func (s *qcServer) Library() source.Library                             { return s.lib }
func (s *qcServer) Track(context.Context, string) (source.Track, error) { return source.Track{}, nil }
func (s *qcServer) StreamURL(context.Context, string) (string, error)   { return "", nil }
func (s *qcServer) Close() error                                        { return nil }

func (s *qcServer) Ping(context.Context) (source.ServerInfo, error) {
	s.script.mu.Lock()
	defer s.script.mu.Unlock()
	s.script.pings++
	return source.ServerInfo{}, s.script.pingErr
}

func (s *qcServer) QuickConnectEnabled(context.Context) (bool, error) { return true, nil }
func (s *qcServer) QuickConnectStart(context.Context) (string, string, error) {
	s.script.mu.Lock()
	defer s.script.mu.Unlock()
	return "482917", "secret", s.script.startErr
}
func (s *qcServer) QuickConnectPoll(context.Context, string) (bool, error) {
	s.script.mu.Lock()
	defer s.script.mu.Unlock()
	i := s.script.pollNum
	s.script.pollNum++
	if i < len(s.script.polls) {
		return false, s.script.polls[i]
	}
	return true, nil
}
func (s *qcServer) SignInRefused() bool {
	s.script.mu.Lock()
	defer s.script.mu.Unlock()
	return s.script.callRefused
}

func (s *qcServer) QuickConnectFinish(ctx context.Context, _ string) (string, error) {
	if s.script.finishWait != nil {
		close(s.script.finishWait)
		<-ctx.Done()
		return "", ctx.Err()
	}
	s.script.mu.Lock()
	s.script.finished = append(s.script.finished, s.lib.ID)
	s.script.mu.Unlock()
	user := "dani"
	err := errors.Join(s.env.Secrets.Set(s.lib.ID, "token", "tok"), s.env.Secrets.Set(s.lib.ID, "userId", "uid"),
		s.env.Secrets.Set(s.lib.ID, "sessionFor", "owner"))
	return user, err
}

// plainServer has no Quick Connect.
type plainServer struct{ fakeServer }

type qcEvents struct {
	ch chan map[string]any
}

func (e *qcEvents) publish(topic string, data any) {
	ev, ok := data.(map[string]any)
	if topic != TopicLibraries || !ok || ev["type"] != "quickConnect" {
		return
	}
	e.ch <- ev
}

func (e *qcEvents) next(t *testing.T) map[string]any {
	t.Helper()
	// "approved" is the step before the end and not what the tests look at.
	for {
		select {
		case ev := <-e.ch:
			if ev["state"] != QuickConnectApproved {
				return ev
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no quickConnect event")
			return nil
		}
	}
}

func (e *qcEvents) none(t *testing.T) {
	t.Helper()
	select {
	case ev := <-e.ch:
		t.Fatalf("unexpected event %v", ev)
	case <-time.After(150 * time.Millisecond):
	}
}

func newQCManager(t *testing.T) (*Manager, *qcScript, *memSecrets, *qcEvents) {
	t.Helper()
	secrets := &memSecrets{}
	m, script, ev := newQCManagerWith(t, secrets)
	return m, script, secrets, ev
}

// failSecrets fails the write of one key.
type failSecrets struct {
	*memSecrets
	key string
	err error
}

func (f failSecrets) Set(lib, key, v string) error {
	if key == f.key {
		return f.err
	}
	return f.memSecrets.Set(lib, key, v)
}

func newQCManagerWith(t *testing.T, keys source.Secrets) (*Manager, *qcScript, *qcEvents) {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	script := &qcScript{}
	ping := make(chan struct{})
	close(ping)
	m := NewManager(store, source.Registry{
		"qc": func(l source.Library, env source.Env) (source.Source, error) {
			return &qcServer{lib: l, env: env, script: script}, nil
		},
		"plain": func(l source.Library, _ source.Env) (source.Source, error) {
			return &plainServer{fakeServer{lib: l, down: new(atomic.Bool), ping: ping}}, nil
		},
	}, source.Env{Secrets: keys})
	t.Cleanup(m.Close)
	m.qcEvery = 10 * time.Millisecond
	ev := &qcEvents{ch: make(chan map[string]any, 8)}
	m.SetPublish(ev.publish)
	return m, script, ev
}

// Quick Connect from the code to the library.
func TestQuickConnect(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context, m *Manager, script *qcScript, secrets *memSecrets, ev *qcEvents)
	}{
		{"approval adds the library", func(t *testing.T, ctx context.Context, m *Manager, script *qcScript, secrets *memSecrets, ev *qcEvents) {
			session, code, err := m.QuickConnectStart(ctx, "", "qc", "Home", map[string]any{"url": "https://a.example"}, nil)
			require.NoError(t, err)
			assert.Equal(t, "482917", code)

			done := ev.next(t)
			assert.Equal(t, QuickConnectDone, done["state"])
			assert.Equal(t, session, done["session"])
			id := done["library"].(string)

			lib, err := m.Library(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, "Home", lib.Name)
			assert.Equal(t, "dani", lib.Config["username"])
			assert.Equal(t, "quickConnect", lib.Config["auth"])
			assert.Equal(t, "https://a.example", lib.Config["url"])
			assert.Equal(t, []string{id}, script.finished, "the code was traded under the id the library got")
			tok, err := secrets.Get(id, "token")
			require.NoError(t, err)
			assert.Equal(t, "tok", tok)
			_, err = secrets.Get(id, "password")
			assert.ErrorIs(t, err, source.ErrNoSecret)
		}},
		// A request ends in one state, and only an approval leaves a library.
		{"endings", func(t *testing.T, ctx context.Context, m *Manager, script *qcScript, secrets *memSecrets, ev *qcEvents) {
			netErr := &net.OpError{Op: "dial", Err: errors.New("refused")}
			tests := []struct {
				name     string
				polls    []error
				lifetime time.Duration
				want     string
				code     string
			}{
				{"expired", []error{source.ErrQuickConnectExpired}, 0, QuickConnectExpired, ""},
				{"never approved", make([]error, 1000), 100 * time.Millisecond, QuickConnectExpired, ""},
				{"turned off", []error{nil, source.ErrQuickConnectOff}, 0, QuickConnectOff, ""},
				{"three failures in a row", []error{netErr, netErr, netErr}, 0, QuickConnectFailed, CodeServerUnreachable},
				{"failures that don't follow each other", []error{netErr, netErr, nil, netErr, netErr}, 0, QuickConnectDone, ""},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					m, script, _, ev := newQCManager(t)
					script.polls = tt.polls
					if tt.lifetime > 0 {
						m.qcLifetime = tt.lifetime
					}
					_, _, err := m.QuickConnectStart(context.Background(), "", "qc", "Home", map[string]any{"url": "https://a.example"}, nil)
					require.NoError(t, err)
					got := ev.next(t)
					assert.Equal(t, tt.want, got["state"])
					if tt.code != "" {
						assert.Equal(t, tt.code, got["errorCode"])
					}
					libs, err := m.store.Libraries(context.Background())
					require.NoError(t, err)
					assert.Len(t, libs, map[bool]int{true: 1, false: 0}[tt.want == QuickConnectDone])
				})
			}
		}},
		// A cancelled or replaced request says nothing and adds nothing.
		{"a cancel is silent", func(t *testing.T, ctx context.Context, m *Manager, script *qcScript, secrets *memSecrets, ev *qcEvents) {
			s := testenv.NewSteps(t)
			script.polls = make([]error, 100000)
			cfg := map[string]any{"url": "https://a.example"}

			s.Step("a cancel ends the wait without a word")
			first, _, err := m.QuickConnectStart(ctx, "", "qc", "One", cfg, nil)
			require.NoError(s, err)
			m.QuickConnectCancel(first)
			ev.none(s.T)

			s.Step("only the latest request finishes")
			_, _, err = m.QuickConnectStart(ctx, "", "qc", "Two", cfg, nil)
			require.NoError(s, err)
			second, _, err := m.QuickConnectStart(ctx, "", "qc", "Three", cfg, nil)
			require.NoError(s, err)
			script.mu.Lock()
			script.polls = nil
			script.mu.Unlock()
			got := ev.next(s.T)
			assert.Equal(s, second, got["session"])
			ev.none(s.T)
			libs, err := m.store.Libraries(ctx)
			require.NoError(s, err)
			require.Len(s, libs, 1)
			assert.Equal(s, "Three", libs[0].Name)

			s.Step("a cancel during the final exchange is silent too")
			script.finishWait = make(chan struct{})
			session, _, err := m.QuickConnectStart(ctx, "", "qc", "Four", map[string]any{"url": "https://b.example"}, nil)
			require.NoError(s, err)
			<-script.finishWait
			m.QuickConnectCancel(session)
			for {
				select {
				case e := <-ev.ch:
					require.Equal(s, QuickConnectApproved, e["state"])
					continue
				case <-time.After(150 * time.Millisecond):
				}
				break
			}
			libs, err = m.store.Libraries(ctx)
			require.NoError(s, err)
			assert.Len(s, libs, 1)
		}},
		// Only kinds with Quick Connect start one, and a server that has it off says so.
		{"start refusals", func(t *testing.T, ctx context.Context, m *Manager, script *qcScript, secrets *memSecrets, ev *qcEvents) {
			s := testenv.NewSteps(t)

			s.Step("only the kinds that need no password are listed")
			assert.Equal(s, []string{"qc"}, m.QuickConnectKinds())

			s.Step("a server with it turned off is told apart")
			script.startErr = source.ErrQuickConnectOff
			_, _, err := m.QuickConnectStart(ctx, "", "qc", "Home", map[string]any{"url": "https://a.example"}, nil)
			var r Reason
			require.ErrorAs(s, err, &r)
			assert.Equal(s, CodeQuickConnectOff, r.Code)

			s.Step("a kind without it is refused")
			_, _, err = m.QuickConnectStart(ctx, "", "plain", "Home", map[string]any{"url": "https://a.example"}, nil)
			assert.Error(s, err)
		}},
		// A second sign-in for an account names its library; signing that library in
		// again keeps it and drops the old password.
		{"an account already added", func(t *testing.T, ctx context.Context, m *Manager, script *qcScript, secrets *memSecrets, ev *qcEvents) {
			s := testenv.NewSteps(t)
			lib, err := m.Add(ctx, "qc", "Living room", map[string]any{"url": "https://a.example", "username": "dani"}, map[string]string{"password": "old"})
			require.NoError(s, err)

			s.Step("a new library for it is refused and names the one that has it")
			_, _, err = m.QuickConnectStart(ctx, "", "qc", "Home", map[string]any{"url": "https://a.example"}, nil)
			require.NoError(s, err)
			got := ev.next(s.T)
			assert.Equal(s, QuickConnectFailed, got["state"])
			assert.Equal(s, CodeServerAdded, got["errorCode"])
			assert.Equal(s, "Living room", got["errorDetail"])

			s.Step("signing in again keeps the library and its id")
			_, _, err = m.QuickConnectStart(ctx, lib.ID, "", "", nil, nil)
			require.NoError(s, err)
			got = ev.next(s.T)
			assert.Equal(s, QuickConnectDone, got["state"])
			assert.Equal(s, lib.ID, got["library"])
			again, err := m.Library(ctx, lib.ID)
			require.NoError(s, err)
			assert.Equal(s, "quickConnect", again.Config["auth"])
			libs, err := m.store.Libraries(ctx)
			require.NoError(s, err)
			assert.Len(s, libs, 1)

			s.Step("the session replaces the password")
			_, err = secrets.Get(lib.ID, "password")
			assert.ErrorIs(s, err, source.ErrNoSecret)
			tok, err := secrets.Get(lib.ID, "token")
			require.NoError(s, err)
			assert.Equal(s, "tok", tok)
		}},
		// Only a request or a token makes a Quick Connect library: a bare switch would
		// leave one with no session, or without its password.
		{"always has a session", func(t *testing.T, ctx context.Context, m *Manager, script *qcScript, secrets *memSecrets, ev *qcEvents) {
			s := testenv.NewSteps(t)

			s.Step("it can't be added or switched to without one")
			_, err := m.Add(ctx, "qc", "Home", map[string]any{"url": "https://a.example", "username": "dani", "auth": "quickConnect"}, nil)
			assert.Error(s, err)
			pwLib, err := m.Add(ctx, "qc", "Pw", map[string]any{"url": "https://a.example", "username": "dani"}, map[string]string{"password": "pw"})
			require.NoError(s, err)
			_, err = m.Update(ctx, pwLib.ID, "", map[string]any{"auth": "quickConnect"}, nil)
			assert.Error(s, err)
			pw, err := secrets.Get(pwLib.ID, "password")
			require.NoError(s, err)
			assert.Equal(s, "pw", pw)

			s.Step("a new address needs a new sign-in")
			lib, err := m.Add(ctx, "qc", "Other", map[string]any{"url": "https://c.example", "username": "dani", "auth": "quickConnect"}, map[string]string{"token": "t"})
			require.NoError(s, err)
			_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://b.example"}, nil)
			require.Error(s, err)
			assert.Contains(s, err.Error(), "Quick Connect")
			_, err = m.Update(ctx, lib.ID, "", map[string]any{"url": "https://b.example"}, map[string]string{"token": "t2"})
			assert.NoError(s, err)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			m, script, secrets, ev := newQCManager(t)
			tt.run(t, ctx, m, script, secrets, ev)
		})
	}
}

// A refused sign-in is its own state, is not retried and can be renewed.
func TestARefusedSignIn(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// A refused sign-in reads "sign in again", not "server unreachable", and using
		// the library does not ask the server again.
		{"its own state", func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			m, script, _, _ := newQCManager(s.T)
			lib, err := m.Add(ctx, "qc", "Home", map[string]any{"url": "https://a.example", "username": "dani", "auth": "quickConnect"}, map[string]string{"token": "t"})
			require.NoError(s, err)
			m.awaitAll(ctx)
			state := func() string {
				infos, err := m.List(ctx)
				require.NoError(s, err)
				require.Len(s, infos, 1)
				return infos[0].ErrorCode
			}
			pings := func() int {
				script.mu.Lock()
				defer script.mu.Unlock()
				return script.pings
			}
			use := func() {
				m.mu.Lock()
				m.tried[lib.ID] = time.Now().Add(-time.Hour)
				m.mu.Unlock()
				_, err := m.Get(lib.ID)
				require.NoError(s, err)
			}
			answer := func(err error, callRefused bool) {
				script.mu.Lock()
				defer script.mu.Unlock()
				script.pingErr, script.callRefused = err, callRefused
			}

			s.Step("a refusal only a call met is looked at when the library is used")
			before := pings()
			answer(source.ErrSignInNeeded, true)
			use()
			require.Eventually(s, func() bool { return state() == CodeSignInExpired }, testenv.Wait, 10*time.Millisecond)
			assert.Greater(s, pings(), before)
			assert.True(s, m.Skip(source.Ref{Library: lib.ID, ID: "x"}), "its tracks are passed over")

			s.Step("using a refused library doesn't ping it again")
			after := pings()
			use()
			time.Sleep(50 * time.Millisecond)
			assert.Equal(s, after, pings())

			s.Step("a network failure is still unreachable, and recovery clears it")
			answer(&net.OpError{Op: "dial", Err: errors.New("refused")}, false)
			m.retry(ctx, lib.ID)
			assert.Equal(s, CodeServerUnreachable, state())
			answer(nil, false)
			m.retry(ctx, lib.ID)
			assert.Empty(s, state())
		}},
		// A network change doesn't send a known-bad password again; startup does.
		{"a network change doesn't retry it", func(t *testing.T) {
			ctx := context.Background()
			m, script, _, _ := newQCManager(t)
			_, err := m.Add(ctx, "qc", "Home", map[string]any{"url": "https://a.example", "username": "dani"}, map[string]string{"password": "pw"})
			require.NoError(t, err)
			m.awaitAll(ctx)
			script.mu.Lock()
			script.pingErr = source.ErrSignInRefused
			script.mu.Unlock()
			m.Recheck(ctx)
			script.mu.Lock()
			before := script.pings
			script.mu.Unlock()

			m.NetworkChanged()
			m.RecheckNetwork(ctx)
			script.mu.Lock()
			assert.Equal(t, before, script.pings)
			script.mu.Unlock()
			m.Recheck(ctx)
			script.mu.Lock()
			assert.Equal(t, before+1, script.pings)
			script.mu.Unlock()
		}},
		// A refused session is taken again from its browser once, and only for the same account.
		{"renewed from its browser", func(t *testing.T) {
			for name, tc := range map[string]struct {
				profile string // the remembered browser profile
				browser string // what the profile holds; "" fails the read
				stored  string // the session after the check
				code    string
			}{
				"a new session of the account":  {profile: "firefox:a", browser: "SID=me2", stored: "SID=me2"},
				"the refused session":           {profile: "firefox:a", browser: "SID=stale", stored: "SID=stale", code: CodeSignInExpired},
				"another account":               {profile: "firefox:a", browser: "SID=other", stored: "SID=stale", code: CodeSignInExpired},
				"a session the service refuses": {profile: "firefox:a", browser: "SID=gone", stored: "SID=stale", code: CodeSignInExpired},
				"an unreadable browser":         {profile: "firefox:a", stored: "SID=stale", code: CodeSignInExpired},
				"pasted cookies":                {browser: "SID=me2", stored: "SID=stale", code: CodeSignInExpired},
			} {
				t.Run(name, func(t *testing.T) {
					ctx := context.Background()
					store, err := Open(ctx, dbPath(t))
					require.NoError(t, err)
					t.Cleanup(func() { store.Close() })
					config := map[string]any{"username": "@me"}
					if tc.profile != "" {
						config[source.ConfigBrowserProfile] = tc.profile
					}
					require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "yt", Kind: "fake", Name: "Music", Enabled: true, Config: config}))
					secrets := &memSecrets{}
					require.NoError(t, secrets.Set("yt", source.SecretCookies, "SID=stale"))
					ping := make(chan struct{})
					close(ping)
					m := NewManager(store, source.Registry{"fake": func(l source.Library, env source.Env) (source.Source, error) {
						cookies, _ := env.Secrets.Get(l.ID, source.SecretCookies)
						return &renewSource{fakeServer{lib: l, ping: ping}, cookies}, nil
					}}, source.Env{Secrets: secrets})
					t.Cleanup(m.Close)
					var reads atomic.Int32
					m.SetSessionReader(func(_ context.Context, profile string, _ source.SessionSpec) (string, error) {
						reads.Add(1)
						assert.Equal(t, tc.profile, profile)
						if tc.browser == "" {
							return "", errors.New("unreadable")
						}
						return tc.browser, nil
					})
					require.NoError(t, m.Load(ctx))
					m.Recheck(ctx)

					infos, err := m.List(ctx)
					require.NoError(t, err)
					assert.Equal(t, tc.code, infos[0].ErrorCode)
					stored, _ := secrets.Get("yt", source.SecretCookies)
					assert.Equal(t, tc.stored, stored)
					read := map[bool]int32{true: 1, false: 0}[tc.profile != ""]
					assert.Equal(t, read, reads.Load())

					m.NetworkChanged()
					m.RecheckNetwork(ctx)
					_, _ = m.Get("yt")
					assert.Equal(t, read, reads.Load(), "a network change or a use doesn't read the browser again")
				})
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
