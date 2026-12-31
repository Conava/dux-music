package ipc

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/browsersession"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A sign-in window is a browser with a profile of the app's own. The session
// made there is nobody else's, so logging out in the main browser leaves it.
// The profile holds a live login and is deleted as soon as its browser is
// gone, but never under a running one.
//
// In Flatpak the user runs a command that stays in the terminal's history, so
// a deleted profile leaves an empty file in its place: no browser can make a
// profile there again that nothing would watch.

const (
	windowPoll = time.Second
	// windowLifetime is how long a window waits for the login.
	windowLifetime = 10 * time.Minute
	// windowGrace is how long a browser gets to quit before it is killed.
	windowGrace = 3 * time.Second
	// closedPolls is how many looks in a row find no browser before its window
	// counts as closed; one can fall into a restart of the browser.
	closedPolls = 2
	// maxReadFailures in a row end a sign-in: the cookies won't become readable.
	maxReadFailures = 5
	// The delay after a session wasn't accepted starts at askFirst polls and
	// doubles up to askMost.
	askFirst = 2
	askMost  = 60

	windowWaiting  = "waiting"
	windowSignedIn = "signedIn"
	windowTimedOut = "timedOut"
	windowClosed   = "closed"
	windowFailed   = "failed"

	codeNoBrowser     = "noBrowser"
	codeBrowserFailed = "browserFailed"
)

// SignInWindows runs the sign-in window, one at a time.
type SignInWindows struct {
	deps *Deps
	env  func() browsersession.Env
	// dir is the app's folder for sign-in profiles.
	dir func() string

	every, lifetime, grace time.Duration
	// kill is syscall.Kill.
	kill func(int, syscall.Signal) error

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu  sync.Mutex
	cur *signInWindow
	// active are the profiles an attempt still looks after; a sweep skips them.
	active map[string]bool
	// leftover are profiles still to delete, each with the browser the app
	// started on it, nil when the user did.
	leftover   map[string]*browserProcess
	collecting bool
}

type signInWindow struct {
	id, kind, lib, dir, browser string
	proc                        *browserProcess // nil when the user starts the browser
	cancel                      context.CancelFunc
	// What follows up to state belongs to the goroutine that watches.
	// login digests the cookies last seen; they are asked about once it stays.
	login string
	// wait and next delay asking the service again about the same login.
	wait     time.Duration
	next     time.Time
	failures int // reads of the cookies that failed in a row
	// The rest is guarded by SignInWindows.mu.
	state, ticket, account, errorCode string
	open                              bool
}

// browserProcess is the process group of a browser the app started.
type browserProcess struct {
	group int
	kill  func(int, syscall.Signal) error
	mu    sync.Mutex
	empty bool
}

// alive says whether anything of the group runs. Once it is empty its id is
// free for others, so that answer stands.
func (p *browserProcess) alive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.empty {
		p.empty = errors.Is(p.kill(-p.group, 0), syscall.ESRCH)
	}
	return !p.empty
}

func (p *browserProcess) signal(sig syscall.Signal) {
	if p.alive() {
		_ = p.kill(-p.group, sig)
	}
}

func (s *SignInWindows) startBrowser(argv []string) (*browserProcess, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &browserProcess{group: cmd.Process.Pid, kill: s.kill}
	go func() {
		_ = cmd.Wait()
		// Looked at once the leader is reaped, before its id can be reused.
		p.alive()
	}()
	return p, nil
}

// inUse reports whether a browser may still run with the profile in dir. For
// one the app started, an empty process group proves it is gone, whatever lock
// it left; only a lock the kernel still holds says otherwise.
func inUse(env browsersession.Env, dir string, proc *browserProcess) bool {
	if proc == nil {
		return browsersession.ProfileInUse(env, dir)
	}
	return proc.alive() || browsersession.ProfileLocked(dir)
}

// RegisterSignInWindow adds the methods of the sign-in window. env is read per
// request and dir, the app's folder for its profiles, only once running.
func RegisterSignInWindow(r *Registry, d *Deps, env func() browsersession.Env, dir func() string) *SignInWindows {
	s := &SignInWindows{deps: d, env: env, dir: dir, every: windowPoll, lifetime: windowLifetime, grace: windowGrace,
		kill: syscall.Kill, active: map[string]bool{}, leftover: map[string]*browserProcess{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	r.Group("libraries", s.handle,
		MethodSpec{Name: "libraries.windowSignInBrowser", Desc: "The browser libraries.windowSignIn would open (\"\" when no supported one is installed), and whether the app runs in Flatpak, where the user starts the browser", Read: true},
		MethodSpec{Name: "libraries.windowSignIn", Desc: "Open a browser window with a temporary profile to sign in in; answers its session, browser and source. In Flatpak nothing is opened: commands lists what to run per browser and source (browser, source, command, default). Replaces an earlier window", Params: []ParamSpec{Req("kind", "from libraries.sessionKinds"), Opt("library", "the source signing in again, whose account the ticket keeps while the session holds it")}},
		MethodSpec{Name: "libraries.windowSignInState", Desc: "Where a sign-in window stands: state is waiting, signedIn (with account, and with ticket while it is valid, as libraries.importSession), closed (without signing in), timedOut or failed (with errorCode browserUnreadable or browserKeyUnavailable); windowOpen says whether its browser still runs", Params: []ParamSpec{Req("session", "from libraries.windowSignIn")}, Read: true},
		MethodSpec{Name: "libraries.windowSignInCancel", Desc: "Close a sign-in window, delete its profile and forget its ticket", Params: []ParamSpec{Req("session", "from libraries.windowSignIn")}},
	)
	return s
}

// Start deletes the profiles an earlier daemon left behind.
func (s *SignInWindows) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wg.Go(s.sweep)
}

// Stop closes the window and deletes its profile.
func (s *SignInWindows) Stop() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *SignInWindows) handle(_ context.Context, w *ConnWriter, req Request) {
	p := req.Params
	switch req.Method {
	case "libraries.windowSignInBrowser":
		env := s.env()
		browser := ""
		if !env.Flatpak {
			b, _ := browsersession.SignInBuild(env)
			browser = b.Browser
		}
		w.Respond(req.ID, map[string]any{"browser": browser, "flatpak": env.Flatpak})
	case "libraries.windowSignIn":
		out, err := s.open(Str(p, "kind"), Str(p, "library"))
		replyServer(w, req.ID)(out, err)
	case "libraries.windowSignInState", "libraries.windowSignInCancel":
		out, ok := s.look(Str(p, "session"), req.Method == "libraries.windowSignInCancel")
		if !ok {
			respondErr(w, req.ID, library.Reason{Code: codeSessionNotFound, Message: "That sign-in has ended"})
			return
		}
		w.Respond(req.ID, out)
	}
}

// look reports a window's state, and with cancel ends it.
func (s *SignInWindows) look(session string, cancel bool) (map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.cur
	if a == nil || a.id != session {
		return nil, false
	}
	if cancel {
		a.cancel()
		sessions.drop(a.ticket)
		s.cur = nil
		return map[string]any{"ok": true}, true
	}
	out := map[string]any{"state": a.state, "windowOpen": a.open, "browser": a.browser}
	switch a.state {
	case windowSignedIn:
		out["account"] = a.account
		// A library may have taken the ticket, or it expired.
		if _, ok := sessions.peek(a.ticket, a.kind); ok {
			out["ticket"] = a.ticket
		}
	case windowFailed:
		out["errorCode"] = a.errorCode
	}
	return out, true
}

type windowCommand struct {
	Browser string `json:"browser"`
	Source  string `json:"source"`
	Command string `json:"command"`
	Default bool   `json:"default"`
}

func (s *SignInWindows) open(kind, lib string) (map[string]any, error) {
	spec, ok := s.deps.Libraries.SessionSpec(kind)
	if !ok {
		return nil, fmt.Errorf("kind %q has no browser sign-in", kind)
	}
	env := s.env()
	a := &signInWindow{id: rand.Text(), kind: kind, lib: lib, state: windowWaiting}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	var build browsersession.Build
	if !env.Flatpak {
		if build, ok = browsersession.SignInBuild(env); !ok {
			return nil, library.Reason{Code: codeNoBrowser, Message: "No supported browser is installed"}
		}
		a.browser = build.Browser
	}
	if s.cur != nil {
		s.cur.cancel()
		sessions.drop(s.cur.ticket)
		s.cur = nil
	}
	root := s.dir()
	if !env.Flatpak {
		root = browsersession.ProfileRoot(env, build, root)
	}
	url := cmp.Or(spec.LoginURL, spec.SignInURL)
	dir, err := browsersession.NewProfile(env, root, build.Source, url)
	if err != nil {
		log.Warnf("sign-in window: make a profile: %v", err)
		return nil, library.Reason{Code: codeBrowserFailed, Message: "Couldn't make a browser profile"}
	}
	a.dir = dir

	out := map[string]any{"session": a.id, "browser": build.Browser, "source": build.Source}
	if env.Flatpak {
		commands := []windowCommand{}
		for _, b := range browsersession.ManualBuilds(env) {
			line, err := browsersession.ShellLine(b.Command(dir, url))
			if err != nil {
				_ = os.RemoveAll(dir)
				return nil, err
			}
			commands = append(commands, windowCommand{b.Browser, b.Source, line, b.Default})
		}
		out["commands"] = commands
	} else {
		if a.proc, err = s.startBrowser(build.Command(dir, url)); err != nil {
			_ = os.RemoveAll(dir)
			log.Warnf("sign-in window: start %s: %s", build.Browser, logtext.Clean(err.Error()))
			return nil, library.Reason{Code: codeBrowserFailed, Message: "Couldn't start the browser"}
		}
		a.open = true
	}

	var ctx context.Context
	ctx, a.cancel = context.WithCancel(s.ctx)
	s.cur = a
	s.active[dir] = true
	s.wg.Go(s.sweep)
	s.wg.Go(func() { s.watch(ctx, a, spec) })
	return out, nil
}

// watch follows one window until its profile is gone.
func (s *SignInWindows) watch(ctx context.Context, a *signInWindow, spec source.SessionSpec) {
	defer func() {
		a.cancel()
		s.mu.Lock()
		delete(s.active, a.dir)
		s.mu.Unlock()
	}()
	deadline := time.NewTimer(s.lifetime)
	defer deadline.Stop()
	tick := time.NewTicker(s.every)
	defer tick.Stop()
	seen, gone, signed, wasClosed := a.proc != nil, 0, false, false
	for {
		select {
		case <-ctx.Done():
			s.close(a)
			return
		case <-deadline.C:
			// Signed in, the window stays for the user to close.
			if !signed {
				s.close(a)
				s.set(a, func() { a.state, a.open = windowTimedOut, false })
				return
			}
			continue
		case <-tick.C:
		}
		env := s.env()
		switch {
		case inUse(env, a.dir, a.proc):
			seen, gone = true, 0
			s.set(a, func() { a.open = true })
		case seen:
			gone++
		}
		closed := gone >= closedPolls
		if closed {
			s.set(a, func() { a.open = false })
			if !wasClosed {
				// A closed browser has written all it will; ask right away.
				a.next = time.Time{}
			}
		}
		wasClosed = closed
		retry := false
		if !signed {
			var failed string
			signed, retry, failed = s.check(ctx, a, env, spec, closed)
			if failed != "" {
				s.close(a)
				s.set(a, func() { a.state, a.errorCode, a.open = windowFailed, failed, false })
				return
			}
		}
		if !closed || retry {
			continue
		}
		if signed || a.proc != nil {
			s.remove(a.dir, a.proc)
			if !signed {
				s.set(a, func() { a.state = windowClosed })
			}
			return
		}
		// The user can run the command again.
		seen, gone = false, 0
	}
}

func (s *SignInWindows) set(a *signInWindow, change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

// check makes a ticket from the window's profile once it holds a session the
// service accepts. retry says there is a login that couldn't be settled yet,
// and failed is the code to give up with. final is set once the browser is
// gone.
func (s *SignInWindows) check(ctx context.Context, a *signInWindow, env browsersession.Env, spec source.SessionSpec, final bool) (signed, retry bool, failed string) {
	// Of several browsers' profiles the latest written one that holds a session
	// not refused yet counts.
	var key, header string
	var readErr error
	for _, prof := range browsersession.WindowProfiles(a.dir) {
		cookies, present, err := windowCookies(ctx, env, prof, spec)
		if err != nil {
			readErr = err
			continue
		}
		if !present || !hasAll(cookies, spec.Required) {
			continue
		}
		k, h := a.kind+"\x00"+prof.ID, browsersession.Header(cookies)
		if !refused.has(k, h) {
			key, header = k, h
			break
		}
	}
	if header == "" && readErr != nil {
		if ctx.Err() != nil {
			return false, false, ""
		}
		if a.failures++; a.failures < maxReadFailures {
			return false, true, ""
		}
		log.Warnf("sign-in window: read its cookies: %s", logtext.Clean(readErr.Error()))
		var reason library.Reason
		if errors.As(readErr, &reason) {
			return false, false, reason.Code
		}
		return false, false, codeBrowserUnreadable
	}
	a.failures = 0
	if header == "" {
		return false, false, ""
	}
	if login := loginDigest(header, spec.Login, spec.Required); login != a.login {
		a.login, a.wait, a.next = login, 0, time.Time{}
		// The browser writes a login's cookies one by one.
		if !final {
			return false, false, ""
		}
	}
	if time.Now().Before(a.next) {
		return false, true, ""
	}
	// No profile is kept with the library: this one is about to be deleted.
	ticket, account, err := checkSession(ctx, *s.deps, a.kind, header, "", a.lib)
	if err != nil {
		if ctx.Err() != nil {
			return false, false, ""
		}
		a.wait = min(max(2*a.wait, askFirst*s.every), askMost*s.every)
		a.next = time.Now().Add(a.wait)
		var reason library.Reason
		if errors.As(err, &reason) && reason.Code == library.CodeSignInRefused {
			refused.set(key, header)
			return false, false, ""
		}
		log.Infof("sign-in window: check the session, again in %s: %s", a.wait, logtext.Clean(err.Error()))
		return false, true, ""
	}
	refused.clear(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		sessions.drop(ticket)
		return false, false, ""
	}
	a.state, a.ticket, a.account = windowSignedIn, ticket, account
	return true, false, ""
}

// windowCookies reads the cookies once the profile holds the required ones.
func windowCookies(ctx context.Context, env browsersession.Env, prof browsersession.Profile, spec source.SessionSpec) (cookies []browsersession.Cookie, present bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, cookieReadTimeout)
	defer cancel()
	present, err = browsersession.SessionPresent(cctx, prof, spec.Domains, spec.Required, env)
	if err != nil || !present {
		return nil, false, err
	}
	cookies, err = readProfile(ctx, env, prof, spec)
	return cookies, true, err
}

// close ends a window's browser, when the app started it, and deletes the
// profile.
func (s *SignInWindows) close(a *signInWindow) {
	env := s.env()
	if p := a.proc; p != nil && p.alive() {
		wait := func(running func() bool) {
			for deadline := time.Now().Add(s.grace); running() && time.Now().Before(deadline); {
				time.Sleep(20 * time.Millisecond)
			}
		}
		p.signal(syscall.SIGTERM)
		wait(func() bool { return inUse(env, a.dir, p) })
		if p.alive() {
			p.signal(syscall.SIGKILL)
			wait(p.alive)
		}
	}
	s.remove(a.dir, a.proc)
}

// remove deletes a profile, or leaves it to be collected.
func (s *SignInWindows) remove(dir string, proc *browserProcess) {
	err := s.delete(s.env(), dir, proc)
	if err == nil {
		return
	}
	if !errors.Is(err, errProfileInUse) {
		log.Warnf("sign-in window: delete its profile, trying again: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leftover[dir] = proc
	if !s.collecting && s.ctx.Err() == nil {
		s.collecting = true
		s.wg.Go(s.collect)
	}
}

var errProfileInUse = errors.New("its browser still runs")

// delete removes a profile nothing runs with.
func (s *SignInWindows) delete(env browsersession.Env, dir string, proc *browserProcess) error {
	if inUse(env, dir, proc) {
		return errProfileInUse
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	browsersession.Forget(dir)
	refused.forget("signin:" + filepath.Base(dir))
	if env.Flatpak {
		if err := os.WriteFile(dir, nil, 0o600); err != nil {
			log.Warnf("sign-in window: block the deleted profile's folder: %v", err)
		}
	}
	return nil
}

// collect tries the left over profiles until each is deleted.
func (s *SignInWindows) collect() {
	tick := time.NewTicker(s.every)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		env := s.env()
		s.mu.Lock()
		left := maps.Clone(s.leftover)
		s.mu.Unlock()
		// Deleting a profile takes a while, so without the lock.
		for dir, proc := range left {
			if s.delete(env, dir, proc) != nil {
				delete(left, dir)
			}
		}
		s.mu.Lock()
		for dir := range left {
			delete(s.leftover, dir)
		}
		done := len(s.leftover) == 0
		s.collecting = !done
		s.mu.Unlock()
		if done {
			return
		}
	}
}

// sweep removes every profile nothing else looks after.
func (s *SignInWindows) sweep() {
	for _, root := range browsersession.ProfileRoots(s.env(), s.dir()) {
		for _, dir := range browsersession.ProfileDirs(root) {
			s.mu.Lock()
			_, queued := s.leftover[dir]
			skip := queued || s.active[dir]
			s.mu.Unlock()
			if !skip {
				s.remove(dir, nil)
			}
		}
	}
}
