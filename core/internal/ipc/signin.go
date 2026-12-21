package ipc

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/browsersession"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/logtext"
	"github.com/Conava/dux-music/core/internal/source"
)

const (
	// ticketTTL is how long an imported session waits for its library.
	ticketTTL = 10 * time.Minute
	// maxTickets bounds the sessions held at once; the oldest goes first.
	maxTickets = 8
	// cookieReadTimeout bounds reading one browser's cookie database.
	cookieReadTimeout = 20 * time.Second

	// Codes of the sign-in replies, worded by the UI.
	codeSessionNotFound       = "sessionNotFound"
	codeBrowserKeyUnavailable = "browserKeyUnavailable"
	codeBrowserUnreadable     = "browserUnreadable"
	codeAccountNeeded         = "accountNeeded"
)

// sessionTicket is a browser session read by the daemon. Only its ticket id
// leaves the daemon; the cookies stay here until a library takes them.
// profile is the browser profile they came from, "" for pasted ones.
type sessionTicket struct {
	kind, cookies, account, accountID, profile string
	// identity is the library config that makes requests act as the account
	// the ticket names, when its session holds several.
	identity map[string]any
	// unchosen is set while the session holds several accounts and none was
	// picked: no library takes the ticket until one is.
	unchosen bool
	// login digests the cookies that tell this sign-in from another, and
	// keys are the accounts the session held, to see a new sign-in later.
	login   string
	keys    []string
	created time.Time
	expiry  *time.Timer
}

// tickets holds imported sessions in memory for a short time. A ticket is
// used once: the caller drops it after the library took it.
type tickets struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]*sessionTicket
}

func newTickets(ttl time.Duration) *tickets {
	return &tickets{ttl: ttl, m: map[string]*sessionTicket{}}
}

// sessions is the daemon's one ticket store, shared by the import and the
// methods that add or update a library.
var sessions = newTickets(ticketTTL)

func (t *tickets) put(kind, cookies, account, accountID, profile string) string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		// The system's random source failing is not recoverable here.
		panic(fmt.Sprintf("random ticket: %v", err))
	}
	id := hex.EncodeToString(buf)
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.m) >= maxTickets {
		var oldest string
		for k, v := range t.m {
			if oldest == "" || v.created.Before(t.m[oldest].created) {
				oldest = k
			}
		}
		t.dropLocked(oldest)
	}
	t.m[id] = &sessionTicket{kind: kind, cookies: cookies, account: account, accountID: accountID, profile: profile, created: time.Now(),
		expiry: time.AfterFunc(t.ttl, func() { t.drop(id) })}
	return id
}

// peek returns the session of a ticket made for kind.
func (t *tickets) peek(id, kind string) (sessionTicket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.m[id]
	if !ok || s.kind != kind {
		return sessionTicket{}, false
	}
	return *s, true
}

// choose sets the account a ticket's library acts as; false when the ticket is gone.
func (t *tickets) choose(id, kind string, identity map[string]any) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.m[id]
	if !ok || s.kind != kind {
		return false
	}
	s.identity = maps.Clone(identity)
	s.unchosen = false
	return true
}

// describe notes what a ticket's session looked like when it was made.
func (t *tickets) describe(id, kind, login string, keys []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.m[id]; ok && s.kind == kind {
		s.login, s.keys = login, keys
	}
}

// require makes a ticket wait for a choice of account.
func (t *tickets) require(id, kind string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.m[id]; ok && s.kind == kind {
		s.unchosen = true
	}
}

func (t *tickets) drop(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dropLocked(id)
}

func (t *tickets) dropLocked(id string) {
	if s, ok := t.m[id]; ok {
		s.expiry.Stop()
		delete(t.m, id)
	}
}

// RegisterSignIn adds the methods of the browser sign-in. env is read per
// request, since registering also runs where there is no daemon.
func RegisterSignIn(r *Registry, d *Deps, env func() browsersession.Env) {
	registerAccounts(r, d)
	r.Group("libraries", func(ctx context.Context, w *ConnWriter, req Request) { handleSignIn(ctx, w, req, *d, env()) },
		MethodSpec{Name: "libraries.sessionKinds", Desc: "Library kinds that sign in with a browser session, with the address to sign in at and whether browser profiles can be read (always outside Flatpak)", Read: true},
		MethodSpec{Name: "libraries.browserFolders", Desc: "Where each supported browser keeps its profiles, per install source (system, flathub, snap), as Flatpak --filesystem folders", Read: true},
		MethodSpec{Name: "libraries.browserSessions", Desc: "Browser profiles found on this machine, and whether each holds a session of the kind", Params: []ParamSpec{Req("kind", "from libraries.sessionKinds")}, Read: true},
		MethodSpec{Name: "libraries.browserSignIn", Desc: "Sign in from the browser that opens links, as libraries.importSession does, when it holds a session of the kind; otherwise answers waiting with that browser (\"\" when unknown), or several when more than one profile of an unknown browser holds one. Asked again while its sign-in page is open", Params: []ParamSpec{Req("kind", "from libraries.sessionKinds"), Opt("library", "the library signing in again, whose account the ticket keeps while the session holds it"), Opt("after", "a ticket this call already answered: waits until the browser's cookies differ from its")}, Read: true},
		MethodSpec{Name: "libraries.importSession", Desc: "Read a session from a browser profile or pasted cookies and check it; answers a ticket for libraries.add or libraries.update, valid 10 minutes, once", Params: []ParamSpec{Req("kind", "from libraries.sessionKinds"), Opt("browser", "profile id from libraries.browserSessions"), Opt("cookies", "a pasted Cookie header or cookies.txt; give this or browser"), Opt("library", "the library signing in again, whose account the ticket keeps while the session holds it")}, Read: true},
	)
}

// accountsTimeout bounds listing a session's accounts, which runs while the user waits.
const accountsTimeout = 15 * time.Second

// registerAccounts adds the methods that list and choose the account a
// session-based library acts as, for a stored library or a sign-in ticket.
func registerAccounts(r *Registry, d *Deps) {
	r.Group("libraries", func(ctx context.Context, w *ConnWriter, req Request) { handleAccounts(ctx, w, req, *d) },
		MethodSpec{Name: "libraries.accounts", Desc: "Accounts a signed-in library or a sign-in ticket can act as, with the current one marked", Params: []ParamSpec{Opt("library", "a stored library; give this or session"), Opt("session", "a ticket from libraries.importSession"), Opt("kind", "of the ticket, with session")}, Read: true},
		MethodSpec{Name: "libraries.setAccount", Desc: "Make a library, or a sign-in ticket for libraries.add and libraries.update, act as one of its accounts; a library's old account is forgotten", Params: []ParamSpec{Req("account", "an id from libraries.accounts"), Opt("library", "a stored library; give this or session"), Opt("session", "a ticket from libraries.importSession"), Opt("kind", "of the ticket, with session")}},
	)
}

func handleAccounts(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	p := req.Params
	lib, ticket, kind := Str(p, "library"), Str(p, "session"), Str(p, "kind")
	if (lib == "") == (ticket == "") {
		w.RespondError(req.ID, "give either library or session")
		return
	}
	// Only the listing is bounded here; a switch runs on the request's own
	// context, as a half-done one is worse than a slow one.
	lctx, cancel := context.WithTimeout(ctx, accountsTimeout)
	defer cancel()
	var list []source.AccountChoice
	var err error
	if lib != "" {
		var picker source.AccountPicker
		if picker, err = Capability[source.AccountPicker](deps.Libraries, lib, "accounts"); err == nil {
			list, err = picker.Accounts(lctx)
		}
	} else {
		var s sessionTicket
		if s, err = ticketFor(ticket, kind); err == nil {
			list, err = deps.Libraries.Accounts(lctx, kind, maps.Clone(s.identity), map[string]string{source.SecretCookies: s.cookies})
		}
	}
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	if req.Method == "libraries.accounts" {
		if list == nil {
			list = []source.AccountChoice{}
		}
		if s, ok := sessions.peek(ticket, kind); ok && s.unchosen {
			for i := range list {
				list[i].Selected = false
			}
		}
		w.Respond(req.ID, list)
		return
	}
	i := slices.IndexFunc(list, func(a source.AccountChoice) bool { return a.ID == Str(p, "account") })
	if i < 0 {
		w.RespondError(req.ID, "that account isn't in the session any more")
		return
	}
	if lib != "" {
		Reply(w, req.ID)(deps.Libraries.Update(ctx, lib, "", list[i].Config, nil))
		return
	}
	if !sessions.choose(ticket, kind, list[i].Config) {
		respondErr(w, req.ID, library.Reason{Code: codeSessionNotFound, Message: "The sign-in expired; sign in again"})
		return
	}
	w.Respond(req.ID, map[string]bool{"ok": true})
}

func handleSignIn(ctx context.Context, w *ConnWriter, req Request, deps Deps, env browsersession.Env) {
	p := req.Params
	if req.Method == "libraries.sessionKinds" {
		// A Flatpak reads browser profiles only where the user granted access.
		browsers := true
		if env.Flatpak {
			profiles, _ := browsersession.Profiles(env)
			browsers = len(profiles) > 0
		}
		out := []map[string]any{}
		for _, kind := range deps.Libraries.SessionKinds() {
			if spec, ok := deps.Libraries.SessionSpec(kind); ok {
				out = append(out, map[string]any{"kind": kind, "signInUrl": spec.SignInURL, "defaultName": spec.DefaultName, "shortName": cmp.Or(spec.ShortName, spec.DefaultName), "single": spec.SingleLibrary, "anonymous": spec.Anonymous, "browsers": browsers})
			}
		}
		w.Respond(req.ID, out)
		return
	}
	if req.Method == "libraries.browserFolders" {
		out := []map[string]any{}
		for _, in := range browsersession.Installs() {
			out = append(out, map[string]any{"browser": in.Browser, "source": in.Source, "folders": in.Folders})
		}
		w.Respond(req.ID, out)
		return
	}
	kind := Str(p, "kind")
	spec, ok := deps.Libraries.SessionSpec(kind)
	if !ok {
		w.RespondError(req.ID, fmt.Sprintf("kind %q has no browser sign-in", kind))
		return
	}
	switch req.Method {
	case "libraries.browserSessions":
		profiles, err := browsersession.Profiles(env)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		out := make([]map[string]any, len(profiles))
		var wg sync.WaitGroup
		for i, prof := range profiles {
			wg.Go(func() {
				cctx, cancel := context.WithTimeout(ctx, cookieReadTimeout)
				defer cancel()
				out[i] = map[string]any{"id": prof.ID, "browser": prof.Browser, "profile": prof.Name, "default": prof.Default,
					"signedIn": browsersession.HasSession(cctx, prof, spec.Domains, spec.Required, env)}
			})
		}
		wg.Wait()
		w.Respond(req.ID, out)
	case "libraries.importSession":
		ticket, account, err := importSession(ctx, deps, env, kind, spec, Str(p, "browser"), Str(p, "cookies"), Str(p, "library"))
		respond(w, req.ID, map[string]string{"ticket": ticket, "account": account}, err)
	case "libraries.browserSignIn":
		out, err := browserSignIn(ctx, deps, env, kind, spec, Str(p, "library"), Str(p, "after"))
		respond(w, req.ID, out, err)
	}
}

// refusals remembers per kind and profile a digest of the cookies the service
// refused last, so a poll asks the service again only once they change.
type refusals struct {
	mu sync.Mutex
	m  map[string][sha256.Size]byte
}

var refused = refusals{m: map[string][sha256.Size]byte{}}

func (r *refusals) has(key, header string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	sum, ok := r.m[key]
	return ok && sum == sha256.Sum256([]byte(header))
}

func (r *refusals) set(key, header string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[key] = sha256.Sum256([]byte(header))
}

func (r *refusals) clear(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, key)
}

// browserSignIn signs in from the profile a sign-in page opened through the
// system lands in, once that profile holds a session the service accepts.
func browserSignIn(ctx context.Context, deps Deps, env browsersession.Env, kind string, spec source.SessionSpec, lib, after string) (map[string]any, error) {
	browser, profiles := browsersession.SignInProfiles(env)
	waiting := map[string]any{"waiting": true, "browser": browser}
	var signed []browsersession.Profile
	for _, prof := range profiles {
		cctx, cancel := context.WithTimeout(ctx, cookieReadTimeout)
		ok := browsersession.HasSession(cctx, prof, spec.Domains, spec.Required, env)
		cancel()
		if ok {
			signed = append(signed, prof)
		}
	}
	switch {
	case len(signed) == 0:
		return waiting, nil
	case browser == "" && len(signed) > 1:
		return map[string]any{"several": true}, nil
	}
	prof := signed[0]
	cookies, err := readProfile(ctx, env, prof, spec)
	if err != nil {
		return nil, err
	}
	if !hasAll(cookies, spec.Required) {
		return waiting, nil
	}
	header := browsersession.Header(cookies)
	// The sign-in page was opened beyond a session found already: the same
	// sign-in means nothing was signed in there yet.
	if prev, ok := sessions.peek(after, kind); ok && sameSignIn(ctx, deps, kind, spec, prev, header) {
		return waiting, nil
	}
	key := kind + "\x00" + prof.ID
	if refused.has(key, header) {
		return waiting, nil
	}
	ticket, account, err := checkSession(ctx, deps, kind, header, prof.ID, lib)
	var reason library.Reason
	switch {
	case errors.As(err, &reason) && reason.Code == library.CodeSignInRefused:
		refused.set(key, header)
		return waiting, nil
	case errors.As(err, &reason) && reason.Code == library.CodeServerUnreachable:
		return waiting, nil
	}
	if err != nil {
		return nil, err
	}
	refused.clear(key)
	return map[string]any{"ticket": ticket, "account": account}, nil
}

// importSession reads the cookies of a profile or a pasted text, checks that
// they hold the kind's required cookies and that the service accepts them,
// and keeps them under a new ticket.
func importSession(ctx context.Context, deps Deps, env browsersession.Env, kind string, spec source.SessionSpec, profile, text, lib string) (ticket, account string, err error) {
	if (profile == "") == (text == "") {
		return "", "", errors.New("give either browser or cookies")
	}
	var cookies []browsersession.Cookie
	if text != "" {
		cookies, err = browsersession.ParseText(text, spec.Domains)
		if err != nil {
			return "", "", library.Reason{Code: codeSessionNotFound, Message: "No session found in the pasted cookies"}
		}
	} else if cookies, err = profileCookies(ctx, env, profile, spec); err != nil {
		return "", "", err
	}
	if !hasAll(cookies, spec.Required) {
		return "", "", library.Reason{Code: codeSessionNotFound, Message: "Not signed in there"}
	}
	return checkSession(ctx, deps, kind, browsersession.Header(cookies), profile, lib)
}

// checkSession asks the service whose session the Cookie header holds and
// keeps it under a new ticket. Signing a library in again (lib), the ticket
// acts as the account that library acts as while the session still holds it,
// and names that account; otherwise as the session's default.
func checkSession(ctx context.Context, deps Deps, kind, header, profile, lib string) (ticket, account string, err error) {
	info, err := deps.Libraries.Test(ctx, kind, map[string]any{}, map[string]string{source.SecretCookies: header})
	if err != nil {
		return "", "", err
	}
	if info.Account == "" {
		return "", "", library.Reason{Code: library.CodeSignInRefused, Message: "The service didn't name the account"}
	}
	var existing map[string]any
	if lib != "" {
		if e, err := deps.Libraries.Library(ctx, lib); err == nil && e.Kind == kind {
			existing = e.Config
		}
	}
	spec, _ := deps.Libraries.SessionSpec(kind)
	list, listErr := listAccounts(ctx, deps, kind, header, existing)
	login := loginDigest(header, spec.Login, spec.Required)
	keys := accountKeys(list)
	for _, a := range list {
		if a.Selected && existing != nil {
			name, _ := a.Config["account"].(string)
			name = cmp.Or(name, info.Account)
			id := sessions.put(kind, header, name, info.AccountID, profile)
			sessions.choose(id, kind, a.Config)
			sessions.describe(id, kind, login, keys)
			return id, name, nil
		}
	}
	id := sessions.put(kind, header, info.Account, info.AccountID, profile)
	identity, several := initialChoice(list, listErr)
	sessions.choose(id, kind, identity)
	if several {
		sessions.require(id, kind)
	}
	sessions.describe(id, kind, login, keys)
	return id, info.Account, nil
}

// listAccounts lists the accounts a session holds, the ones of config marked.
func listAccounts(ctx context.Context, deps Deps, kind, header string, config map[string]any) ([]source.AccountChoice, error) {
	ctx, cancel := context.WithTimeout(ctx, accountsTimeout)
	defer cancel()
	return deps.Libraries.Accounts(ctx, kind, maps.Clone(config), map[string]string{source.SecretCookies: header})
}

// accountKeys are the sorted ids of the listed accounts, which stay the same
// while the browser's cookies rotate.
func accountKeys(list []source.AccountChoice) []string {
	keys := make([]string, len(list))
	for i, a := range list {
		keys[i] = cmp.Or(a.Key, a.ID)
	}
	slices.Sort(keys)
	return keys
}

// initialChoice is the identity keys of the account a fresh sign-in acts as,
// so signing in again resets what an earlier choice stored, and whether the
// user has to pick. One account needs no pick, and a kind with one account
// per session has none to list; several accounts, or a listing that failed,
// leave it open.
func initialChoice(list []source.AccountChoice, err error) (identity map[string]any, pick bool) {
	var reason library.Reason
	switch {
	case errors.As(err, &reason) && reason.Code == library.CodeNoAccounts:
		return nil, false
	case err != nil, len(list) > 1:
		return nil, true
	case len(list) == 1:
		identity = maps.Clone(list[0].Config)
		// The name and handle come from the sign-in check itself.
		delete(identity, "username")
		delete(identity, "account")
		return identity, false
	}
	return nil, false
}

// loginDigest identifies a session by the cookies that name its sign-in; the
// others rotate while the browser is used.
func loginDigest(header string, login, required []string) string {
	names := login
	if len(names) == 0 {
		names = required
	}
	var parts []string
	for _, part := range strings.Split(header, "; ") {
		if name, _, ok := strings.Cut(part, "="); ok && slices.Contains(names, name) {
			parts = append(parts, part)
		}
	}
	slices.Sort(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "; ")))
	return hex.EncodeToString(sum[:])
}

// sameSignIn says whether header holds the sign-in that ticket prev was made from.
func sameSignIn(ctx context.Context, deps Deps, kind string, spec source.SessionSpec, prev sessionTicket, header string) bool {
	if loginDigest(header, spec.Login, spec.Required) == prev.login {
		return true
	}
	// The login cookies changed; the session is still the same when it holds the same accounts.
	list, err := listAccounts(ctx, deps, kind, header, nil)
	return err == nil && len(prev.keys) > 0 && slices.Equal(accountKeys(list), prev.keys)
}

func profileCookies(ctx context.Context, env browsersession.Env, id string, spec source.SessionSpec) ([]browsersession.Cookie, error) {
	profiles, err := browsersession.Profiles(env)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(profiles, func(p browsersession.Profile) bool { return p.ID == id })
	if i < 0 {
		return nil, library.Reason{Code: codeSessionNotFound, Message: "That browser profile wasn't found"}
	}
	return readProfile(ctx, env, profiles[i], spec)
}

// ReadSession reads a browser profile's session for a kind, as a Cookie header.
func ReadSession(env func() browsersession.Env) library.SessionReader {
	return func(ctx context.Context, profile string, spec source.SessionSpec) (string, error) {
		cookies, err := profileCookies(ctx, env(), profile, spec)
		if err != nil {
			return "", err
		}
		if !hasAll(cookies, spec.Required) {
			return "", library.Reason{Code: codeSessionNotFound, Message: "Not signed in there"}
		}
		return browsersession.Header(cookies), nil
	}
}

func readProfile(ctx context.Context, env browsersession.Env, prof browsersession.Profile, spec source.SessionSpec) ([]browsersession.Cookie, error) {
	ctx, cancel := context.WithTimeout(ctx, cookieReadTimeout)
	defer cancel()
	cookies, err := browsersession.Cookies(ctx, prof, spec.Domains, env)
	switch {
	case errors.Is(err, browsersession.ErrKeyUnavailable):
		return nil, library.Reason{Code: codeBrowserKeyUnavailable, Message: "Couldn't read the browser's key"}
	case err != nil:
		log.Infof("read cookies of %s: %s", prof.ID, logtext.Clean(err.Error()))
		return nil, library.Reason{Code: codeBrowserUnreadable, Message: "Couldn't read the browser's cookies"}
	}
	return cookies, nil
}

func hasAll(cookies []browsersession.Cookie, names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool {
		return !slices.ContainsFunc(cookies, func(c browsersession.Cookie) bool { return c.Name == name })
	})
}

// sessionConfig is what a ticket sets on a library: the service's address for a
// new one, the account and the browser profile. The username, not the name, is
// the identity, so a renamed account stays the same library.
func sessionConfig(spec source.SessionSpec, s sessionTicket, withURL bool) map[string]any {
	// username is the identity that tells accounts apart; account is the name shown.
	config := map[string]any{"username": cmp.Or(s.accountID, s.account), "account": s.account}
	switch {
	case s.profile != "":
		config[source.ConfigBrowserProfile] = s.profile
	case !withURL:
		// Pasted cookies: an update forgets the browser of an earlier sign-in.
		config[source.ConfigBrowserProfile] = nil
	}
	// Keys a choice doesn't set go, so they never pair with another account's name.
	for _, k := range spec.AccountKeys {
		config[k] = nil
	}
	maps.Copy(config, s.identity)
	if u, err := url.Parse(spec.SignInURL); withURL && err == nil && u.Host != "" {
		config["url"] = u.Scheme + "://" + u.Host
	}
	return config
}

// ticketFor is the session a request names, or the sessionNotFound error.
func ticketFor(id, kind string) (sessionTicket, error) {
	s, ok := sessions.peek(id, kind)
	if !ok {
		return s, library.Reason{Code: codeSessionNotFound, Message: "The sign-in expired; sign in again"}
	}
	return s, nil
}
