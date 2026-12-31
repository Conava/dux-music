package ipc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/browsersession"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// sessionSource is a session-based kind: built without secrets, it names the
// account behind the cookies it is given. A SID of "bad" is refused.
type sessionSource struct {
	plainSource
	cookies string
}

func (s *sessionSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com/signin?x=1", LoginURL: fakeLoginURL, Domains: []string{"example.com"},
		Required: []string{"SID", "SAPISID"}, Login: []string{"SID", "SAPISID"}, DefaultName: "Fake Music", Anonymous: true, AccountKeys: []string{"accountIndex", "accountKey"}}
}

func (s *sessionSource) Ping(context.Context) (source.ServerInfo, error) {
	for _, part := range strings.Split(s.cookies, "; ") {
		if v, ok := strings.CutPrefix(part, "SID="); ok {
			service.asks.Add(1)
			if err := service.failure.Load(); err != nil {
				return source.ServerInfo{}, *err
			}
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

// Accounts lists the account the cookies name, and more when the cookies hold
// "multi": a second one, in the other order with "swap", or another second one
// with "gone". "nolist" makes the listing fail. Each has a key of its own.
func (s *sessionSource) Accounts(context.Context) ([]source.AccountChoice, error) {
	if strings.Contains(s.cookies, "SID=down") || strings.Contains(s.cookies, "nolist") {
		return nil, source.ErrSignInRefused
	}
	info, _ := s.Ping(context.Background())
	first := strings.TrimPrefix(info.Account, "acct-")
	person := first
	if _, v, ok := strings.Cut(s.cookies, "PERSON="); ok {
		person, _, _ = strings.Cut(v, ";")
	}
	type who struct{ name, handle, email, key string }
	one := who{"acct-" + first, "@id-" + first, "one@example.com", "k-" + person}
	other := who{"Other", "", "two@example.com", "k-other"}
	third := who{"Third", "", "three@example.com", "k-third"}
	var people []who
	switch {
	case !strings.Contains(s.cookies, "multi"):
		people = []who{one}
	case strings.Contains(s.cookies, "swap"):
		people = []who{other, one}
	case strings.Contains(s.cookies, "gone"):
		people = []who{one, third}
	default:
		people = []who{one, other}
	}
	key, _ := s.lib.Config["accountKey"].(string)
	var current int
	switch v := s.lib.Config["accountIndex"].(type) {
	case int:
		current = v
	case float64:
		current = int(v)
	}
	out := make([]source.AccountChoice, len(people))
	for i, p := range people {
		out[i] = source.AccountChoice{ID: fmt.Sprint(i), Name: p.name, Handle: p.handle, Email: p.email, Key: p.key,
			Selected: p.key == key || key == "" && current == i,
			Config:   map[string]any{"accountIndex": i, "accountKey": p.key, "username": cmp.Or(p.handle, p.name), "account": p.name}}
	}
	return out, nil
}

// soloSource is a session kind whose session is one account: no AccountPicker.
type soloSource struct{ sessionSource }

func (soloSource) Accounts()    {}
func (soloSource) SameAccount() {}

func (s *sessionSource) SameAccount(a, b map[string]any) bool {
	if ka, kb := a["accountKey"], b["accountKey"]; ka != nil && kb != nil {
		return ka == kb
	}
	return fmt.Sprint(a["accountIndex"]) == fmt.Sprint(b["accountIndex"])
}

// firefoxProfile writes a profile whose cookie database holds the cookies.
func firefoxProfile(t testing.TB, root, dir string, cookies map[string]string) {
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
	likes   *likedOnServer
	r       *Registry
	secrets *memSecrets
	libs    *library.Manager
	tmp     string
	// read by every request
	env  *browsersession.Env
	deps *Deps
}

func newSignInRig(t testing.TB) *signInRig {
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
	solo := func(lib source.Library, env source.Env) (source.Source, error) {
		cookies, _ := env.Secrets.Get(lib.ID, source.SecretCookies)
		return &soloSource{sessionSource{plainSource: plainSource{lib: lib}, cookies: cookies}}, nil
	}
	// fan keeps favorites on its server once signed in, and only in the app without an account
	likes := &likedOnServer{}
	fan := func(lib source.Library, env source.Env) (source.Source, error) {
		cookies, _ := env.Secrets.Get(lib.ID, source.SecretCookies)
		session := sessionSource{plainSource: plainSource{lib: lib}, cookies: cookies}
		if anonymous, _ := lib.Config[source.ConfigAnonymous].(bool); anonymous {
			return &appHearts{session}, nil
		}
		return &fanSource{session, likes}, nil
	}
	libs := library.NewManager(store, source.Registry{"fake": factory, "solo": solo, "fan": fan}, source.Env{Secrets: secrets})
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
	return &signInRig{r: r, secrets: secrets, libs: libs, tmp: tmp, env: &env, deps: deps, likes: likes}
}

// The sign-in step offers the browser rows only where a profile can be read,
// which a Flatpak without access to the browser's folder can't; its guide names
// the folders to grant.
func TestWhatTheSignInStepOffers(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newSignInRig(t)
	withProfiles := *rig.env
	home := t.TempDir()
	noProfiles := browsersession.Env{Home: home, ConfigHome: filepath.Join(home, ".config"), DataHome: filepath.Join(home, ".local", "share"), TempDir: rig.tmp}

	s.Step("browser rows show where a profile can be read; outside Flatpak none are scanned")
	for _, tt := range []struct {
		name    string
		env     browsersession.Env
		flatpak bool
		want    bool
	}{
		{"flatpak with a readable profile", withProfiles, true, true},
		{"flatpak without one", noProfiles, true, false},
		{"outside flatpak", noProfiles, false, true},
	} {
		*rig.env = tt.env
		rig.env.Flatpak = tt.flatpak
		kinds := result[[]map[string]any](s, call(s, rig.r, "libraries.sessionKinds", nil))
		require.NotEmpty(s, kinds)
		for _, k := range kinds {
			assert.Equal(s, tt.want, k["browsers"], "%s: %s", tt.name, k["kind"])
		}
	}

	s.Step("the folders to grant are the ones profiles are read from")
	got := result[[]map[string]any](s, call(s, rig.r, "libraries.browserFolders", nil))
	installs := browsersession.Installs()
	require.Len(s, got, len(installs))
	for i, in := range installs {
		folders := make([]any, len(in.Folders))
		for j, f := range in.Folders {
			folders[j] = f
		}
		assert.Equal(s, map[string]any{"browser": in.Browser, "source": in.Source, "folders": folders}, got[i])
	}
}

func result[T any](t testing.TB, got reply) T {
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
	assert.Equal(t, []map[string]any{{"kind": "fake", "signInUrl": "https://music.example.com/signin?x=1", "defaultName": "Fake Music", "shortName": "Fake Music", "single": false, "anonymous": true, "browsers": true},
		{"kind": "fan", "signInUrl": "https://music.example.com/signin?x=1", "defaultName": "Fake Music", "shortName": "Fake Music", "single": false, "anonymous": true, "browsers": true},
		{"kind": "solo", "signInUrl": "https://music.example.com/signin?x=1", "defaultName": "Fake Music", "shortName": "Fake Music", "single": false, "anonymous": true, "browsers": true}}, kinds)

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
	s := testenv.NewSteps(t)
	rig := newSignInRig(t)
	imp := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-3; SAPISID=sapi-3"}))

	s.Step("an account and no account at once is refused and nothing is added")
	both := call(s, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "x", "anonymous": true, "session": imp["ticket"]})
	assert.NotEmpty(s, both.Error, "a session and no account at once")
	withPassword := call(s, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "x", "anonymous": true, "password": "pw"})
	assert.NotEmpty(s, withPassword.Error, "no keyring entry for a library without an account")
	signedOut := call(s, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "x", "anonymous": "yes"})
	assert.NotEmpty(s, signedOut.Error, "anonymous is true or false")
	require.Empty(s, result[[]library.Info](s, call(s, rig.r, "libraries.list", nil)))

	s.Step("the library is added with no session and its hearts stay in the app")
	added := result[source.Library](s, call(s, rig.r, "libraries.add", map[string]any{"kind": "fake", "name": "", "anonymous": true}))
	assert.Equal(s, "Fake Music", added.Name)
	assert.Equal(s, true, added.Config["anonymous"])
	assert.Equal(s, "https://music.example.com", added.Config["url"])
	assert.Equal(s, false, added.Config["syncFavorites"])
	assert.NotContains(s, added.Config, "username")
	assert.Empty(s, rig.secrets.m[added.ID], "no session is stored")

	s.Step("signing in later keeps the library; a source without server favorites keeps its hearts in the app")
	updated := result[source.Library](s, call(s, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": imp["ticket"]}))
	assert.Equal(s, added.ID, updated.ID)
	assert.NotContains(s, updated.Config, "anonymous")
	assert.Equal(s, "@id-3", updated.Config["username"])
	assert.Equal(s, false, updated.Config["syncFavorites"])
	assert.Contains(s, rig.secrets.m[added.ID][source.SecretCookies], "SID=sid-3")
}

type likedOnServer struct {
	mu  sync.Mutex
	got []string
}

func (l *likedOnServer) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.got)
}

type appHearts struct{ sessionSource }

func (*appHearts) FilterCapabilities(caps []string) []string {
	return append(caps, source.CapFavorites)
}

type fanSource struct {
	sessionSource
	likes *likedOnServer
}

func (s *fanSource) SetFavorite(_ context.Context, kind, id string, fav bool) error {
	s.likes.mu.Lock()
	defer s.likes.mu.Unlock()
	s.likes.got = append(s.likes.got, fmt.Sprintf("%s:%s:%t", kind, id, fav))
	return nil
}

func (s *fanSource) Favorites(context.Context) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}

// Signing in a library used without an account gives it what an add with the
// account has: Sync favorites on, and the hearts set in the app sent.
func TestSignInAfterUseWithoutAccountSyncsFavorites(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newSignInRig(t)
	rig.deps.Marks = pendingmarks.Open(filepath.Join(t.TempDir(), "marks.json"))
	added := result[source.Library](s, call(s, rig.r, "libraries.add", map[string]any{"kind": "fan", "name": "", "anonymous": true}))
	marks := func(w *ConnWriter, req Request) { handleMarks(rig.deps.Ctx, w, req, *rig.deps) }
	ask(s, marks, "marks.setFavorite", map[string]any{"library": added.ID, "kind": "album", "id": "a1", "favorite": true})

	imp := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fan", "cookies": "SID=sid-3; SAPISID=sapi-3"}))
	updated := result[source.Library](s, call(s, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": imp["ticket"]}))
	assert.Equal(s, true, updated.Config["syncFavorites"])
	require.Eventually(s, func() bool { return len(rig.likes.all()) > 0 }, testenv.Wait, 10*time.Millisecond)
	assert.Equal(s, []string{"album:a1:true"}, rig.likes.all())
}

// Each refusal carries the code the window words it by, and no reply echoes a
// cookie.
func TestSignInRefusals(t *testing.T) {
	rig := newSignInRig(t)
	imp := result[map[string]string](t, call(t, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-secret-1; SAPISID=sapi-secret-1"}))
	added := result[source.Library](t, call(t, rig.r, "libraries.add", map[string]any{"kind": "fake", "session": imp["ticket"]}))
	again := result[map[string]string](t, call(t, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-secret-2; SAPISID=sapi-secret-2"}))

	const imports, accounts, set = "libraries.importSession", "libraries.accounts", "libraries.setAccount"
	for name, tc := range map[string]struct {
		method string
		params map[string]any
		code   string
	}{
		"neither browser nor cookies":        {imports, map[string]any{"kind": "fake"}, ""},
		"both browser and cookies":           {imports, map[string]any{"kind": "fake", "browser": "firefox:in.default", "cookies": "SID=a; SAPISID=b"}, ""},
		"unknown kind":                       {imports, map[string]any{"kind": "nope", "cookies": "SID=a; SAPISID=b"}, ""},
		"unknown profile":                    {imports, map[string]any{"kind": "fake", "browser": "firefox:gone"}, "sessionNotFound"},
		"profile without the cookies":        {imports, map[string]any{"kind": "fake", "browser": "firefox:out.other"}, "sessionNotFound"},
		"pasted cookies missing one":         {imports, map[string]any{"kind": "fake", "cookies": "SID=a"}, "sessionNotFound"},
		"the service refuses them":           {imports, map[string]any{"kind": "fake", "cookies": "SID=bad; SAPISID=b"}, "signInRefused"},
		"accounts of nothing":                {accounts, map[string]any{}, ""},
		"accounts of both":                   {accounts, map[string]any{"library": added.ID, "session": again["ticket"], "kind": "fake"}, ""},
		"accounts of an expired ticket":      {accounts, map[string]any{"session": "nope", "kind": "fake"}, "sessionNotFound"},
		"accounts of an unknown library":     {accounts, map[string]any{"library": "nope"}, "notFound"},
		"set an unknown account":             {set, map[string]any{"library": added.ID, "account": "7"}, ""},
		"set an unknown account on a ticket": {set, map[string]any{"session": again["ticket"], "kind": "fake", "account": "7"}, ""},
		"set without an account":             {set, map[string]any{"library": added.ID}, ""},
		"set on an expired ticket":           {set, map[string]any{"session": "nope", "kind": "fake", "account": "1"}, "sessionNotFound"},
	} {
		t.Run(name, func(t *testing.T) {
			got := call(t, rig.r, tc.method, tc.params)
			assert.NotEmpty(t, got.Error, got.raw)
			assert.Equal(t, tc.code, got.Code)
			assert.NotContains(t, got.raw, "SID=")
		})
	}
}

// A ticket is single use, belongs to its kind and expires; what it signs in names
// the library after the account.
func TestTicketsExpireAndAreSingleUse(t *testing.T) {
	s := testenv.NewSteps(t)
	ts := newTickets(20 * time.Millisecond)
	t1 := ts.put("fake", "SID=a", "acct", "", "")
	got, ok := ts.peek(t1, "fake")
	require.True(s, ok)
	assert.Equal(s, "acct", got.account)
	_, ok = ts.peek(t1, "other")
	assert.False(s, ok, "a ticket belongs to its kind")
	ts.drop(t1)
	_, ok = ts.peek(t1, "fake")
	assert.False(s, ok)

	t2 := ts.put("fake", "SID=a", "acct", "", "")
	assert.Eventually(s, func() bool { _, ok := ts.peek(t2, "fake"); return !ok }, testenv.Wait, 5*time.Millisecond)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	assert.Empty(s, ts.m, "an expired ticket is cleared from memory")

	s.Step("the config a ticket writes")
	{

		s.Step("the library is named after the account's identity, or else its name")
		spec := source.SessionSpec{}
		assert.Equal(s, "@handle", sessionConfig(spec, sessionTicket{account: "Name", accountID: "@handle"}, false)["username"])
		assert.Equal(s, "Name", sessionConfig(spec, sessionTicket{account: "Name"}, false)["username"])

		s.Step("a sign-in that listed no accounts leaves no key of an earlier choice beside that name")
		spec = source.SessionSpec{AccountKeys: []string{"accountIndex", "accountPage"}}
		config := sessionConfig(spec, sessionTicket{account: "Name", accountID: "@handle"}, false)
		assert.Equal(s, "@handle", config["username"])
		assert.Contains(s, config, "accountIndex")
		assert.Nil(s, config["accountIndex"])
		assert.Contains(s, config, "accountPage")
		assert.Nil(s, config["accountPage"])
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

// An add goes through once it is known which account it is for.
func TestAddingWaitsForAnAccountChoice(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newSignInRig(t)
	ticket := func(kind, cookies string) string {
		return result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": kind, "cookies": cookies}))["ticket"]
	}
	accounts := func(kind, ticket string) reply {
		return call(s, rig.r, "libraries.accounts", map[string]any{"session": ticket, "kind": kind})
	}
	add := func(kind, ticket string) reply {
		return call(s, rig.r, "libraries.add", map[string]any{"kind": kind, "session": ticket})
	}

	s.Step("an add with several accounts waits for one to be picked")
	multi := ticket("fake", "SID=sid-multi-1; SAPISID=sapi-multi-1")
	list := result[[]source.AccountChoice](s, accounts("fake", multi))
	require.Len(s, list, 2)
	assert.Equal(s, "one@example.com", list[0].Email)
	assert.False(s, list[0].Selected, "a session of several accounts defaults to none")
	assert.False(s, list[1].Selected)
	refused := add("fake", multi)
	assert.Equal(s, "accountNeeded", refused.Code, refused.raw)

	s.Step("the picked account is remembered and becomes the library's identity")
	chosen := call(s, rig.r, "libraries.setAccount", map[string]any{"session": multi, "kind": "fake", "account": "1"})
	require.Empty(s, chosen.Error, chosen.raw)
	list = result[[]source.AccountChoice](s, accounts("fake", multi))
	assert.True(s, list[1].Selected)
	added := result[source.Library](s, add("fake", multi))
	assert.EqualValues(s, 1, added.Config["accountIndex"])
	assert.Equal(s, "Other", added.Config["username"])
	assert.Equal(s, "Other", added.Config["account"])
	assert.NotContains(s, fmt.Sprint(added.Config), "secret")

	s.Step("accounts that can't be listed leave the choice open, as an error to retry")
	nolist := ticket("fake", "SID=sid-nolist-1; SAPISID=x")
	assert.Equal(s, "accountNeeded", add("fake", nolist).Code)
	listed := accounts("fake", nolist)
	assert.NotEmpty(s, listed.Error)
	assert.NotEqual(s, "noAccounts", listed.Code, "not a kind without accounts")

	s.Step("a kind without accounts to choose from goes ahead")
	solo := ticket("solo", "SID=sid-nolist-1; SAPISID=x")
	assert.Equal(s, "noAccounts", accounts("solo", solo).Code)
	none := add("solo", solo)
	assert.Empty(s, none.Error, none.raw)

	s.Step("a session of one account asks nothing")
	one := ticket("fake", "SID=sid-secret-2; SAPISID=sapi-secret-2")
	list = result[[]source.AccountChoice](s, accounts("fake", one))
	require.Len(s, list, 1)
	assert.True(s, list[0].Selected)
	single := add("fake", one)
	assert.Empty(s, single.Error, single.raw)
}

// Signing a library in again keeps the account it acts as, follows that person when
// the browser's sign-in order moves, and asks when they are gone.
func TestSigningInAgainKeepsTheLibrarysAccount(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newSignInRig(t)
	const cookies = "SID=sid-multi-1; SAPISID=sapi-multi-1"
	imp := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": cookies}))
	call(s, rig.r, "libraries.setAccount", map[string]any{"session": imp["ticket"], "kind": "fake", "account": "0"})
	added := result[source.Library](s, call(s, rig.r, "libraries.add", map[string]any{"kind": "fake", "session": imp["ticket"]}))
	require.Equal(s, "@id-1", added.Config["username"])
	switched := result[source.Library](s, call(s, rig.r, "libraries.setAccount", map[string]any{"library": added.ID, "account": "1"}))
	assert.Equal(s, "Other", switched.Config["username"], "a new identity, so the old account's catalog goes")

	again := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": cookies, "library": added.ID}))
	assert.Equal(s, "Other", again["account"], "Signed in as names the kept account")
	listed := result[[]source.AccountChoice](s, call(s, rig.r, "libraries.accounts", map[string]any{"kind": "fake", "session": again["ticket"]}))
	require.Len(s, listed, 2)
	assert.True(s, listed[1].Selected, "the picker marks the kept account")
	kept := result[source.Library](s, call(s, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": again["ticket"]}))
	assert.EqualValues(s, 1, kept.Config["accountIndex"])
	assert.Equal(s, "Other", kept.Config["username"], "with that account's name, not the session's first")

	picked := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": cookies, "library": added.ID}))
	call(s, rig.r, "libraries.setAccount", map[string]any{"session": picked["ticket"], "kind": "fake", "account": "0"})
	back := result[source.Library](s, call(s, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": picked["ticket"]}))
	assert.EqualValues(s, 0, back.Config["accountIndex"], "the account picked at the sign-in")
	assert.Equal(s, "@id-1", back.Config["username"])

	fresh := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": cookies}))
	assert.Equal(s, "acct-1", fresh["account"], "a sign-in for no library names the session's first")
	assert.Equal(s, "accountNeeded", call(s, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": fresh["ticket"]}).Code,
		"and an update with it waits for a choice too, as the library's account isn's in it to keep")

	s.Step("the person is followed, not the index")
	{
		imp := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-multi-1; SAPISID=x"}))
		call(s, rig.r, "libraries.setAccount", map[string]any{"session": imp["ticket"], "kind": "fake", "account": "1"})
		added := result[source.Library](s, call(s, rig.r, "libraries.add", map[string]any{"kind": "fake", "session": imp["ticket"]}))
		require.Equal(s, "Other", added.Config["username"])

		moved := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-multi-swap-1; SAPISID=x", "library": added.ID}))
		assert.Equal(s, "Other", moved["account"])
		kept := result[source.Library](s, call(s, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": moved["ticket"]}))
		assert.Equal(s, "Other", kept.Config["username"], "still the same person")
		assert.EqualValues(s, 0, kept.Config["accountIndex"], "at the index it has now")

		gone := result[map[string]string](s, call(s, rig.r, "libraries.importSession", map[string]any{"kind": "fake", "cookies": "SID=sid-multi-gone-1; SAPISID=x", "library": added.ID}))
		list := result[[]source.AccountChoice](s, call(s, rig.r, "libraries.accounts", map[string]any{"session": gone["ticket"], "kind": "fake"}))
		for _, a := range list {
			assert.False(s, a.Selected, "nobody in the session is the library's account")
		}
		refused := call(s, rig.r, "libraries.update", map[string]any{"library": added.ID, "session": gone["ticket"]})
		assert.Equal(s, "accountNeeded", refused.Code, refused.raw)
	}
}
