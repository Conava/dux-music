package ipc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/browsersession"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

// sessionSource is a session-based kind: built without secrets, it names the
// account behind the cookies it is given. A SID of "bad" is refused.
type sessionSource struct {
	plainSource
	cookies string
	pings   *atomic.Int32 // counts Ping calls when set
}

func (s *sessionSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com/signin?x=1", Domains: []string{"example.com"},
		Required: []string{"SID", "SAPISID"}, DefaultName: "Fake Music", Anonymous: true}
}

func (s *sessionSource) Ping(context.Context) (source.ServerInfo, error) {
	if s.pings != nil {
		s.pings.Add(1)
	}
	for _, part := range strings.Split(s.cookies, "; ") {
		if v, ok := strings.CutPrefix(part, "SID="); ok {
			if v == "down" {
				return source.ServerInfo{}, &net.OpError{Op: "dial", Err: errors.New("network unreachable")}
			}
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
	// read by every request
	env *browsersession.Env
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

	libs.SetSessionReader(ReadSession(func() browsersession.Env { return env }))
	deps := &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	r := NewRegistry()
	RegisterLibraries(r, deps)
	RegisterSignIn(r, deps, func() browsersession.Env { return env })
	return &signInRig{r: r, secrets: secrets, libs: libs, tmp: tmp, env: &env}
}

// The sign-in step offers the browser rows only where a profile can be read,
// which a Flatpak without access to the browser's folder can't. Outside
// Flatpak the profiles aren't scanned.
func TestSessionKindsTellWhetherABrowserProfileIsReadable(t *testing.T) {
	rig := newSignInRig(t)
	withProfiles := *rig.env
	home := t.TempDir()
	noProfiles := browsersession.Env{Home: home, ConfigHome: filepath.Join(home, ".config"), DataHome: filepath.Join(home, ".local", "share"), TempDir: rig.tmp}
	tests := []struct {
		name    string
		env     browsersession.Env
		flatpak bool
		want    bool
	}{
		{"flatpak with a readable profile", withProfiles, true, true},
		{"flatpak without one", noProfiles, true, false},
		{"outside flatpak", noProfiles, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			*rig.env = tt.env
			rig.env.Flatpak = tt.flatpak
			kinds := result[[]map[string]any](t, call(t, rig.r, "libraries.sessionKinds", nil))
			require.Len(t, kinds, 1)
			assert.Equal(t, tt.want, kinds[0]["browsers"])
		})
	}
}

// The Flatpak sign-in guide names the folders to grant from the same list the
// profiles are read from.
func TestBrowserFoldersListEveryInstall(t *testing.T) {
	rig := newSignInRig(t)
	got := result[[]map[string]any](t, call(t, rig.r, "libraries.browserFolders", nil))
	installs := browsersession.Installs()
	require.Len(t, got, len(installs))
	for i, in := range installs {
		folders := make([]any, len(in.Folders))
		for j, f := range in.Folders {
			folders[j] = f
		}
		assert.Equal(t, map[string]any{"browser": in.Browser, "source": in.Source, "folders": folders}, got[i])
	}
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
	assert.Equal(t, []map[string]any{{"kind": "fake", "signInUrl": "https://music.example.com/signin?x=1", "defaultName": "Fake Music", "single": false, "anonymous": true, "browsers": true}}, kinds)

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

// A refused browser session is taken again from its profile; pasted cookies have none.
func TestARefusedSessionIsTakenAgainFromItsBrowser(t *testing.T) {
	rig := newSignInRig(t)
	status := func(id string) library.Info {
		t.Helper()
		for _, info := range result[[]library.Info](t, call(t, rig.r, "libraries.list", nil)) {
			if info.ID == id {
				return info
			}
		}
		t.Fatalf("library %s not listed", id)
		return library.Info{}
	}
	refuse := func(id string) {
		t.Helper()
		require.NoError(t, rig.secrets.Set(id, source.SecretCookies, "SID=bad; SAPISID=stale"))
		result[map[string]any](t, call(t, rig.r, "libraries.setEnabled", map[string]any{"library": id, "enabled": true}))
	}

	imp := result[map[string]string](t, call(t, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "browser": "firefox:in.default"}))
	added := result[source.Library](t, call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "", "session": imp["ticket"]}))
	assert.Equal(t, "firefox:in.default", added.Config[source.ConfigBrowserProfile])

	refuse(added.ID)
	info := status(added.ID)
	assert.True(t, info.Available, info.Error)
	assert.Contains(t, rig.secrets.m[added.ID][source.SecretCookies], "SID=sid-secret-1", "the browser's session is stored")

	pasted := result[map[string]string](t, call(t, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-secret-1; SAPISID=sapi-secret-1"}))
	updated := result[source.Library](t, call(t, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": pasted["ticket"]}))
	assert.NotContains(t, updated.Config, source.ConfigBrowserProfile, "pasted cookies forget the browser")

	refuse(added.ID)
	assert.Equal(t, library.CodeSignInExpired, status(added.ID).ErrorCode)
	assert.Equal(t, "SID=bad; SAPISID=stale", rig.secrets.m[added.ID][source.SecretCookies])
}

// A library added without an account holds no session, keeps its hearts in the
// app, and is signed in later with a ticket: the same library, no anonymous.
func TestAddWithoutAnAccountThenSignIn(t *testing.T) {
	rig := newSignInRig(t)

	added := result[source.Library](t, call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "", "anonymous": true}))
	assert.Equal(t, "Fake Music", added.Name)
	assert.Equal(t, true, added.Config["anonymous"])
	assert.Equal(t, "https://music.example.com", added.Config["url"])
	assert.Equal(t, false, added.Config["syncFavorites"])
	assert.NotContains(t, added.Config, "username")
	assert.Empty(t, rig.secrets.m[added.ID], "no session is stored")

	imp := result[map[string]string](t, call(t, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-3; SAPISID=sapi-3"}))
	updated := result[source.Library](t, call(t, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": imp["ticket"]}))
	assert.Equal(t, added.ID, updated.ID)
	assert.NotContains(t, updated.Config, "anonymous")
	assert.Equal(t, "@id-3", updated.Config["username"])
	assert.Equal(t, false, updated.Config["syncFavorites"], "the hearts stay in the app")
	assert.Contains(t, rig.secrets.m[added.ID][source.SecretCookies], "SID=sid-3")
}

func TestAddWithoutAnAccountRefusals(t *testing.T) {
	rig := newSignInRig(t)
	imp := result[map[string]string](t, call(t, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-3; SAPISID=sapi-3"}))

	both := call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "x", "anonymous": true, "session": imp["ticket"]})
	assert.NotEmpty(t, both.Error, "a session and no account at once")
	withPassword := call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "x", "anonymous": true, "password": "pw"})
	assert.NotEmpty(t, withPassword.Error, "no keyring entry for a library without an account")
	signedOut := call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "x", "anonymous": "yes"})
	assert.NotEmpty(t, signedOut.Error, "anonymous is true or false")
	assert.Empty(t, result[[]library.Info](t, call(t, rig.r, "libraries.list", nil)), "nothing was added")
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
	t1 := ts.put("fake", "SID=a", "acct", "", "")
	got, ok := ts.peek(t1, "fake")
	require.True(t, ok)
	assert.Equal(t, "acct", got.account)
	_, ok = ts.peek(t1, "other")
	assert.False(t, ok, "a ticket belongs to its kind")
	ts.drop(t1)
	_, ok = ts.peek(t1, "fake")
	assert.False(t, ok)

	t2 := ts.put("fake", "SID=a", "acct", "", "")
	assert.Eventually(t, func() bool { _, ok := ts.peek(t2, "fake"); return !ok }, time.Second, 5*time.Millisecond)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	assert.Empty(t, ts.m, "an expired ticket is cleared from memory")
}

// addCookies writes cookies into an existing profile, as a browser does when
// it signs in, and moves the file's time on so a cached look sees the change.
func addCookies(t *testing.T, root, dir string, cookies map[string]string) {
	t.Helper()
	file := filepath.Join(root, dir, "cookies.sqlite")
	db, err := sql.Open("sqlite", "file:"+file)
	require.NoError(t, err)
	for name, value := range cookies {
		_, err = db.Exec(`INSERT INTO moz_cookies (host, name, value, path, expiry, isSecure, isHttpOnly) VALUES ('.example.com', ?, ?, '/', ?, 1, 0)`,
			name, value, time.Now().Add(time.Hour).Unix())
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(file, later, later))
}

// The sign-in through the browser that opens links: a session already there
// signs in on the first ask, one that appears later on the next ask, and none
// keeps it waiting. Only the default browser's profiles count, and a session
// the service refused is asked about again only once its cookies change.
func TestBrowserSignIn(t *testing.T) {
	signed := map[string]string{"SID": "sid-secret-1", "SAPISID": "sapi-secret-1"}
	type ask struct {
		before map[string]string // cookies the "main" profile gains before this ask
		want   map[string]any
	}
	for name, tc := range map[string]struct {
		defaultApp string            // the https handler in mimeapps.list, "" for none
		main       map[string]string // the main Firefox profile's cookies at the start
		other      map[string]string // a second Firefox profile's
		chrome     bool              // a Chrome profile exists, without a session
		asks       []ask
		pings      int
	}{
		"already signed in": {defaultApp: "firefox.desktop", main: signed,
			asks:  []ask{{want: map[string]any{"account": "acct-1"}}},
			pings: 1},
		"signed in later": {defaultApp: "firefox.desktop", main: map[string]string{"UNRELATED": "x"},
			asks: []ask{
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{before: signed, want: map[string]any{"account": "acct-1"}},
			},
			pings: 1},
		"never": {defaultApp: "firefox.desktop", main: map[string]string{"UNRELATED": "x"},
			asks: []ask{
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
			}},
		"another browser's session doesn't count": {defaultApp: "google-chrome.desktop", main: signed, chrome: true,
			asks: []ask{{want: map[string]any{"waiting": true, "browser": "chrome"}}}},
		"a refused session is asked about once": {defaultApp: "firefox.desktop", main: map[string]string{"SID": "bad", "SAPISID": "sapi-secret-1"},
			asks: []ask{
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{before: map[string]string{"SID": "sid-secret-2"}, want: map[string]any{"account": "acct-2"}},
			},
			pings: 2},
		"an unreachable service keeps waiting and is asked again": {defaultApp: "firefox.desktop", main: map[string]string{"SID": "down", "SAPISID": "sapi-secret-1"},
			asks: []ask{
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{want: map[string]any{"waiting": true, "browser": "firefox"}},
				{before: map[string]string{"SID": "sid-secret-2"}, want: map[string]any{"account": "acct-2"}},
			},
			pings: 3},
		"unknown default browser with one session": {main: map[string]string{"UNRELATED": "x"}, other: signed,
			asks:  []ask{{want: map[string]any{"account": "acct-1"}}},
			pings: 1},
		"unknown default browser with two sessions": {main: signed, other: signed,
			asks: []ask{{want: map[string]any{"several": true}}}},
	} {
		t.Run(name, func(t *testing.T) {
			var pings atomic.Int32
			rig := newBrowserRig(t, &pings)
			root := filepath.Join(rig.home, ".mozilla", "firefox")
			ini := "[Profile0]\nName=main\nIsRelative=1\nPath=main.default\nDefault=1\n"
			firefoxProfile(t, root, "main.default", tc.main)
			if tc.other != nil {
				ini += "\n[Profile1]\nName=other\nIsRelative=1\nPath=other.second\n"
				firefoxProfile(t, root, "other.second", tc.other)
			}
			require.NoError(t, os.WriteFile(filepath.Join(root, "profiles.ini"), []byte(ini), 0o644))
			if tc.chrome {
				dir := filepath.Join(rig.home, ".config", "google-chrome", "Default")
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "Cookies"), nil, 0o644))
			}
			if tc.defaultApp != "" {
				require.NoError(t, os.WriteFile(filepath.Join(rig.home, ".config", "mimeapps.list"),
					[]byte("[Default Applications]\nx-scheme-handler/https="+tc.defaultApp+"\n"), 0o644))
			}
			for i, a := range tc.asks {
				if a.before != nil {
					// the browser replaces its cookies on sign-in
					_, err := sqlExec(filepath.Join(root, "main.default", "cookies.sqlite"), `DELETE FROM moz_cookies`)
					require.NoError(t, err)
					merged := map[string]string{"SAPISID": "sapi-secret-1"}
					for k, v := range a.before {
						merged[k] = v
					}
					addCookies(t, root, "main.default", merged)
				}
				got := call(t, rig.r, "libraries.browserSignIn", map[string]any{"kind": "fake"})
				assert.NotContains(t, got.raw, "secret", "no reply carries a cookie")
				out := result[map[string]any](t, got)
				if ticket, ok := out["ticket"]; ok {
					assert.NotEmpty(t, ticket)
					delete(out, "ticket")
				}
				assert.Equal(t, a.want, out, "ask %d", i+1)
			}
			assert.Equal(t, tc.pings, int(pings.Load()), "times the service was asked")
		})
	}
}

func sqlExec(file, query string) (sql.Result, error) {
	db, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return db.Exec(query)
}

type browserRig struct {
	r    *Registry
	home string
}

// newBrowserRig is a sign-in registry over an empty home; pings counts the
// sessions the service was asked about.
func newBrowserRig(t *testing.T, pings *atomic.Int32) browserRig {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	factory := func(lib source.Library, env source.Env) (source.Source, error) {
		cookies, _ := env.Secrets.Get(lib.ID, source.SecretCookies)
		return &sessionSource{plainSource: plainSource{lib: lib}, cookies: cookies, pings: pings}, nil
	}
	libs := library.NewManager(store, source.Registry{"fake": factory}, source.Env{Secrets: &memSecrets{}})
	t.Cleanup(libs.Close)
	require.NoError(t, libs.Load(ctx))
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".config"), 0o755))
	env := browsersession.Env{Home: home, ConfigHome: filepath.Join(home, ".config"), DataHome: filepath.Join(home, ".local", "share"), TempDir: t.TempDir()}
	deps := &Deps{Bus: NewBus(), Libraries: libs, Ctx: ctx}
	r := NewRegistry()
	RegisterSignIn(r, deps, func() browsersession.Env { return env })
	return browserRig{r: r, home: home}
}
