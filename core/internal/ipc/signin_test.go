package ipc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/browsersession"
	"github.com/Conava/dux-player/core/internal/library"
	"github.com/Conava/dux-player/core/internal/source"
)

// sessionSource is a session-based kind: built without secrets, it names the
// account behind the cookies it is given. A SID of "bad" is refused.
type sessionSource struct {
	plainSource
	cookies string
}

func (s *sessionSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com/signin?x=1", Domains: []string{"example.com"},
		Required: []string{"SID", "SAPISID"}, DefaultName: "Fake Music"}
}

func (s *sessionSource) Ping(context.Context) (source.ServerInfo, error) {
	for _, part := range strings.Split(s.cookies, "; ") {
		if v, ok := strings.CutPrefix(part, "SID="); ok {
			if v == "bad" {
				return source.ServerInfo{}, source.ErrSignInRefused
			}
			return source.ServerInfo{Account: "acct-" + v[len(v)-1:], AccountID: "@id-" + v[len(v)-1:]}, nil
		}
	}
	return source.ServerInfo{}, source.ErrSignInRefused
}

// firefoxProfile writes a profile whose cookie database holds the cookies.
func firefoxProfile(t *testing.T, root, dir string, cookies map[string]string) {
	t.Helper()
	path := filepath.Join(root, dir)
	require.NoError(t, os.MkdirAll(path, 0o755))
	db, err := sql.Open("sqlite", "file:"+filepath.Join(path, "cookies.sqlite"))
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE moz_cookies (host TEXT, name TEXT, value TEXT, path TEXT, expiry INTEGER, isSecure INTEGER, isHttpOnly INTEGER, originAttributes TEXT NOT NULL DEFAULT '')`)
	require.NoError(t, err)
	for name, value := range cookies {
		_, err = db.Exec(`INSERT INTO moz_cookies (host, name, value, path, expiry, isSecure, isHttpOnly) VALUES ('.example.com', ?, ?, '/', ?, 1, 0)`,
			name, value, time.Now().Add(time.Hour).Unix())
		require.NoError(t, err)
	}
}

type signInRig struct {
	r       *Registry
	secrets *memSecrets
	libs    *library.Manager
	tmp     string
}

func newSignInRig(t *testing.T) *signInRig {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	secrets := &memSecrets{}
	factory := func(lib source.Library, env source.Env) (source.Source, error) {
		cookies, _ := env.Secrets.Get(lib.ID, source.SecretCookies)
		return &sessionSource{plainSource: plainSource{lib: lib}, cookies: cookies}, nil
	}
	libs := library.NewManager(store, source.Registry{"fake": factory}, source.Env{Secrets: secrets})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))

	home := t.TempDir()
	root := filepath.Join(home, ".mozilla", "firefox")
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "profiles.ini"),
		[]byte("[Profile0]\nName=signed\nIsRelative=1\nPath=in.default\nDefault=1\n\n[Profile1]\nName=empty\nIsRelative=1\nPath=out.other\n"), 0o644))
	firefoxProfile(t, root, "in.default", map[string]string{"SID": "sid-secret-1", "SAPISID": "sapi-secret-1"})
	firefoxProfile(t, root, "out.other", map[string]string{"UNRELATED": "x"})
	tmp := t.TempDir()
	env := browsersession.Env{Home: home, ConfigHome: filepath.Join(home, ".config"), DataHome: filepath.Join(home, ".local", "share"), TempDir: tmp}

	deps := &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	r := NewRegistry()
	RegisterLibraries(r, deps)
	RegisterSignIn(r, deps, func() browsersession.Env { return env })
	return &signInRig{r: r, secrets: secrets, libs: libs, tmp: tmp}
}

func result[T any](t *testing.T, got reply) T {
	t.Helper()
	require.Empty(t, got.Error, got.raw)
	var out T
	require.NoError(t, json.Unmarshal(got.Result, &out), got.raw)
	return out
}

// The whole sign-in through the registry: the browser is found, its cookies
// become a ticket, a library is added and later signed in again with it. The
// cookies reach the secret store only; no reply carries one.
func TestSessionSignInKeepsCookiesInTheDaemon(t *testing.T) {
	rig := newSignInRig(t)
	var transcript []string
	do := func(method string, params map[string]any) reply {
		got := call(t, rig.r, method, params)
		transcript = append(transcript, got.raw)
		return got
	}

	kinds := result[[]map[string]any](t, do("libraries.sessionKinds", nil))
	assert.Equal(t, []map[string]any{{"kind": "fake", "signInUrl": "https://music.example.com/signin?x=1", "defaultName": "Fake Music", "single": false}}, kinds)

	profiles := result[[]map[string]any](t, do("libraries.browserSessions", map[string]any{"kind": "fake"}))
	require.Len(t, profiles, 2)
	signed := map[string]bool{}
	for _, p := range profiles {
		signed[p["id"].(string)] = p["signedIn"].(bool)
		assert.Equal(t, "firefox", p["browser"])
	}
	assert.Equal(t, map[string]bool{"firefox:in.default": true, "firefox:out.other": false}, signed)

	imp := result[map[string]string](t, do("libraries.importSession", map[string]any{"kind": "fake", "browser": "firefox:in.default"}))
	assert.Equal(t, "acct-1", imp["account"])
	require.NotEmpty(t, imp["ticket"])

	added := result[source.Library](t, do("libraries.add", map[string]any{"kind": "fake", "name": "", "session": imp["ticket"]}))
	assert.Equal(t, "Fake Music", added.Name)
	assert.Equal(t, "https://music.example.com", added.Config["url"])
	assert.Equal(t, "@id-1", added.Config["username"], "the identity, not the display name")
	stored := rig.secrets.m[added.ID][source.SecretCookies]
	assert.Contains(t, stored, "SID=sid-secret-1")
	assert.Contains(t, stored, "SAPISID=sapi-secret-1")
	assert.NotContains(t, fmt.Sprint(added.Config), "secret")

	reused := do("libraries.add", map[string]any{"kind": "fake", "name": "Again", "session": imp["ticket"]})
	assert.Equal(t, "sessionNotFound", reused.Code, "a ticket is single use")

	again := result[map[string]string](t, do("libraries.importSession", map[string]any{"kind": "fake", "browser": "firefox:in.default"}))
	twice := do("libraries.add", map[string]any{"kind": "fake", "name": "Twin", "session": again["ticket"]})
	assert.Equal(t, "serverAdded", twice.Code, "the same account is added once")

	other := result[map[string]string](t, do("libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-secret-2; SAPISID=sapi-secret-2"}))
	assert.Equal(t, "acct-2", other["account"])
	updated := result[source.Library](t, do("libraries.update", map[string]any{"library": added.ID, "session": other["ticket"]}))
	assert.Equal(t, "@id-2", updated.Config["username"], "another account is allowed")
	assert.Contains(t, rig.secrets.m[added.ID][source.SecretCookies], "SID=sid-secret-2")
	assert.Equal(t, "sessionNotFound", do("libraries.update", map[string]any{"library": added.ID, "session": other["ticket"]}).Code)

	left, err := os.ReadDir(rig.tmp)
	require.NoError(t, err)
	assert.Empty(t, left, "no cookie copy is left behind")

	for _, line := range transcript {
		assert.NotContains(t, line, "secret-1", "no reply carries a cookie")
		assert.NotContains(t, line, "secret-2", "no reply carries a cookie")
	}
}

func TestImportSessionRefusals(t *testing.T) {
	rig := newSignInRig(t)
	for name, tc := range map[string]struct {
		params map[string]any
		code   string
	}{
		"neither browser nor cookies": {map[string]any{"kind": "fake"}, ""},
		"both browser and cookies":    {map[string]any{"kind": "fake", "browser": "firefox:in.default", "cookies": "SID=a; SAPISID=b"}, ""},
		"unknown kind":                {map[string]any{"kind": "nope", "cookies": "SID=a; SAPISID=b"}, ""},
		"unknown profile":             {map[string]any{"kind": "fake", "browser": "firefox:gone"}, "sessionNotFound"},
		"profile without the cookies": {map[string]any{"kind": "fake", "browser": "firefox:out.other"}, "sessionNotFound"},
		"pasted cookies missing one":  {map[string]any{"kind": "fake", "cookies": "SID=a"}, "sessionNotFound"},
		"the service refuses them":    {map[string]any{"kind": "fake", "cookies": "SID=bad; SAPISID=b"}, "signInRefused"},
	} {
		t.Run(name, func(t *testing.T) {
			got := call(t, rig.r, "libraries.importSession", tc.params)
			assert.NotEmpty(t, got.Error, got.raw)
			assert.Equal(t, tc.code, got.Code)
			assert.NotContains(t, got.raw, "SID=")
		})
	}
}

func TestSessionConfigIdentity(t *testing.T) {
	spec := source.SessionSpec{}
	assert.Equal(t, "@handle", sessionConfig(spec, sessionTicket{account: "Name", accountID: "@handle"}, false)["username"])
	assert.Equal(t, "Name", sessionConfig(spec, sessionTicket{account: "Name"}, false)["username"], "the name stands in without an identity")
}

func TestTicketsExpireAndAreSingleUse(t *testing.T) {
	ts := newTickets(20 * time.Millisecond)
	t1 := ts.put("fake", "SID=a", "acct", "")
	got, ok := ts.peek(t1, "fake")
	require.True(t, ok)
	assert.Equal(t, "acct", got.account)
	_, ok = ts.peek(t1, "other")
	assert.False(t, ok, "a ticket belongs to its kind")
	ts.drop(t1)
	_, ok = ts.peek(t1, "fake")
	assert.False(t, ok)

	t2 := ts.put("fake", "SID=a", "acct", "")
	assert.Eventually(t, func() bool { _, ok := ts.peek(t2, "fake"); return !ok }, time.Second, 5*time.Millisecond)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	assert.Empty(t, ts.m, "an expired ticket is cleared from memory")
}
