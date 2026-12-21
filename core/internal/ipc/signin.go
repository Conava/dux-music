package ipc

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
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
)

// sessionTicket is a browser session read by the daemon. Only its ticket id
// leaves the daemon; the cookies stay here until a library takes them.
// profile is the browser profile they came from, "" for pasted ones.
type sessionTicket struct {
	kind, cookies, account, accountID, profile string
	created                                    time.Time
	expiry                                     *time.Timer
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
	r.Group("libraries", func(ctx context.Context, w *ConnWriter, req Request) { handleSignIn(ctx, w, req, *d, env()) },
		MethodSpec{Name: "libraries.sessionKinds", Desc: "Library kinds that sign in with a browser session, with the address to sign in at and whether browser profiles can be read (always outside Flatpak)", Read: true},
		MethodSpec{Name: "libraries.browserFolders", Desc: "Where each supported browser keeps its profiles, per install source (system, flathub, snap), as Flatpak --filesystem folders", Read: true},
		MethodSpec{Name: "libraries.browserSessions", Desc: "Browser profiles found on this machine, and whether each holds a session of the kind", Params: []ParamSpec{Req("kind", "from libraries.sessionKinds")}, Read: true},
		MethodSpec{Name: "libraries.browserSignIn", Desc: "Sign in from the browser that opens links, as libraries.importSession does, when it holds a session of the kind; otherwise answers waiting with that browser (\"\" when unknown), or several when more than one profile of an unknown browser holds one. Asked again while its sign-in page is open", Params: []ParamSpec{Req("kind", "from libraries.sessionKinds")}, Read: true},
		MethodSpec{Name: "libraries.importSession", Desc: "Read a session from a browser profile or pasted cookies and check it; answers a ticket for libraries.add or libraries.update, valid 10 minutes, once", Params: []ParamSpec{Req("kind", "from libraries.sessionKinds"), Opt("browser", "profile id from libraries.browserSessions"), Opt("cookies", "a pasted Cookie header or cookies.txt; give this or browser")}, Read: true},
	)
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
				out = append(out, map[string]any{"kind": kind, "signInUrl": spec.SignInURL, "defaultName": spec.DefaultName, "single": spec.SingleLibrary, "anonymous": spec.Anonymous, "browsers": browsers})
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
		ticket, account, err := importSession(ctx, deps, env, kind, spec, Str(p, "browser"), Str(p, "cookies"))
		respond(w, req.ID, map[string]string{"ticket": ticket, "account": account}, err)
	case "libraries.browserSignIn":
		out, err := browserSignIn(ctx, deps, env, kind, spec)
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
func browserSignIn(ctx context.Context, deps Deps, env browsersession.Env, kind string, spec source.SessionSpec) (map[string]any, error) {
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
	key := kind + "\x00" + prof.ID
	if refused.has(key, header) {
		return waiting, nil
	}
	ticket, account, err := checkSession(ctx, deps, kind, header, prof.ID)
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
func importSession(ctx context.Context, deps Deps, env browsersession.Env, kind string, spec source.SessionSpec, profile, text string) (ticket, account string, err error) {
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
	return checkSession(ctx, deps, kind, browsersession.Header(cookies), profile)
}

// checkSession asks the service whose session the Cookie header holds and
// keeps it under a new ticket.
func checkSession(ctx context.Context, deps Deps, kind, header, profile string) (ticket, account string, err error) {
	info, err := deps.Libraries.Test(ctx, kind, map[string]any{}, map[string]string{source.SecretCookies: header})
	if err != nil {
		return "", "", err
	}
	if info.Account == "" {
		return "", "", library.Reason{Code: library.CodeSignInRefused, Message: "The service didn't name the account"}
	}
	return sessions.put(kind, header, info.Account, info.AccountID, profile), info.Account, nil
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
