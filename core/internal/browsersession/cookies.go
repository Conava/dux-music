// Package browsersession reads the cookies of a signed-in browser profile so
// a source can reuse that session. It knows browsers, not services: callers
// name the domains and cookie names they need.
package browsersession

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/keyring"
	"github.com/duxlabs-dev/dux-music/core/internal/sandbox"
	_ "modernc.org/sqlite"
)

var (
	// ErrKeyUnavailable means the key that protects a Chromium profile's
	// cookies can't be had: no Secret Service, a locked one, or KWallet.
	ErrKeyUnavailable = errors.New("couldn't read the browser's key")
	// ErrUnreadable means the cookie database couldn't be copied or opened.
	ErrUnreadable = errors.New("couldn't read the browser's cookies")
)

const copyPrefix = "dmusic-cookies-"

const (
	maxValueLen   = 4096
	maxNameLen    = 256
	maxCookies    = 512
	maxDBBytes    = 256 << 20
	maxPasteBytes = 256 << 10
)

// Cookie is one cookie of a browser profile or of pasted text.
type Cookie struct {
	Domain   string
	Name     string
	Value    string
	Path     string
	Expires  time.Time // zero for a session cookie
	Secure   bool
	HTTPOnly bool
}

// Env is what the readers need from the system.
type Env struct {
	Home       string
	ConfigHome string
	DataHome   string
	ConfigDirs []string
	DataDirs   []string
	// TempDir holds the private copies of cookie databases; empty means the
	// system's temporary directory.
	TempDir string
	// Secret looks up a Secret Service item by attributes.
	Secret func(attrs map[string]string) (string, bool, error)
	// Flatpak is set inside the sandbox, where only the browser folders
	// the user granted access to can be read.
	Flatpak bool
	// LookPath, FlatpakSystemDir and SnapDirs find the installed browsers.
	LookPath         func(string) (string, error)
	FlatpakSystemDir string
	SnapDirs         []string
	// Hostname and BootID tell whether a browser's lock can still be held.
	Hostname, BootID string
}

// SystemEnv describes the current user's session. store may be nil, which
// leaves Chromium profiles with a protected key unreadable.
func SystemEnv(store *keyring.Store) Env {
	e := systemEnv(sandbox.InFlatpak())
	staleOnce.Do(func() { removeStale(e.TempDir) })
	if store != nil {
		e.Secret = store.Lookup
	}
	return e
}

// Inside Flatpak the XDG variables point into the app's own folder while
// browsers keep their profiles in the host's: HOST_XDG_* holds the ones the
// host set, and HOME is the host's home.
func systemEnv(flatpak bool) Env {
	home, _ := os.UserHomeDir()
	host := ""
	if flatpak {
		host = "HOST_"
	}
	return Env{
		Home:       home,
		ConfigHome: xdgDir(host+"XDG_CONFIG_HOME", filepath.Join(home, ".config")),
		DataHome:   xdgDir(host+"XDG_DATA_HOME", filepath.Join(home, ".local", "share")),
		ConfigDirs: xdgList("XDG_CONFIG_DIRS", "/etc/xdg"),
		DataDirs:   xdgList("XDG_DATA_DIRS", "/usr/local/share:/usr/share"),
		TempDir:    xdgDir("XDG_RUNTIME_DIR", os.TempDir()),
		Flatpak:    flatpak,

		LookPath:         exec.LookPath,
		FlatpakSystemDir: "/var/lib/flatpak",
		SnapDirs:         []string{"/snap", "/var/lib/snapd/snap"},
		Hostname:         hostname(),
		BootID:           bootID(),
	}
}

func hostname() string {
	name, _ := os.Hostname()
	return name
}

func bootID() string {
	data, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(data))
}

var staleOnce sync.Once

// staleAge is how old a private copy must be to count as left by a killed
// daemon; a live read is bounded far below it.
const staleAge = 10 * time.Minute

// removeStale deletes copies a killed daemon left in dir.
func removeStale(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), copyPrefix) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > staleAge {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

func xdgDir(name, fallback string) string {
	if v := os.Getenv(name); filepath.IsAbs(v) {
		return v
	}
	return fallback
}

func xdgList(name, fallback string) []string {
	v := os.Getenv(name)
	if v == "" {
		v = fallback
	}
	var dirs []string
	for _, d := range strings.Split(v, ":") {
		if filepath.IsAbs(d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// Cookies returns the unexpired cookies of the profile for the domains and
// their subdomains. The original database is only read: a copy is opened.
func Cookies(ctx context.Context, p Profile, domains []string, env Env) ([]Cookie, error) {
	switch p.Family {
	case "firefox":
		return firefoxCookies(ctx, p, domains, env)
	case "chromium":
		return chromiumCookies(ctx, p, domains, env)
	}
	return nil, fmt.Errorf("%w: unknown browser family %q", ErrUnreadable, p.Family)
}

// HasSession reports whether every required cookie is present and unexpired.
// It reads names, hosts and expiry only, never values, so it needs no keyring
// access. The answer is kept until the profile's cookie files change.
func HasSession(ctx context.Context, p Profile, domains, required []string, env Env) bool {
	present, err := SessionPresent(ctx, p, domains, required, env)
	return err == nil && present
}

// SessionPresent is HasSession that tells an unreadable profile from one
// without a session.
func SessionPresent(ctx context.Context, p Profile, domains, required []string, env Env) (bool, error) {
	cookies, err := presentCookies(ctx, p, domains, env)
	if err != nil {
		return false, err
	}
	for _, name := range required {
		if !slices.ContainsFunc(cookies, func(c Cookie) bool { return c.Name == name }) {
			return false, nil
		}
	}
	return true, nil
}

// Header builds a Cookie request header; longer paths come first.
func Header(cookies []Cookie) string {
	sorted := slices.Clone(cookies)
	slices.SortStableFunc(sorted, func(a, b Cookie) int { return len(b.Path) - len(a.Path) })
	parts := make([]string, 0, len(sorted))
	for _, c := range sorted {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

// ParseText reads pasted cookies: a Cookie header, or a Netscape cookies.txt
// filtered to the domains.
func ParseText(text string, domains []string) ([]Cookie, error) {
	if len(text) > maxPasteBytes {
		return nil, errors.New("the pasted cookies are too long")
	}
	var out []Cookie
	if strings.Contains(text, "\t") {
		out = parseNetscape(text, domains)
	} else {
		out = parseHeader(text)
	}
	if len(out) == 0 {
		return nil, errors.New("no cookies found in the pasted text")
	}
	return out, nil
}

func parseHeader(text string) []Cookie {
	text = strings.TrimSpace(text)
	if len(text) >= 7 && strings.EqualFold(text[:7], "cookie:") {
		text = text[7:]
	}
	var out []Cookie
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == ';' || r == '\n' || r == '\r' }) {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || len(out) >= maxCookies {
			continue
		}
		c := Cookie{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value), Path: "/"}
		if validCookie(c) {
			out = append(out, c)
		}
	}
	return out
}

func parseNetscape(text string, domains []string) []Cookie {
	var out []Cookie
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		httpOnly := false
		if rest, ok := strings.CutPrefix(line, "#HttpOnly_"); ok {
			line, httpOnly = rest, true
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 7 || len(out) >= maxCookies || !domainMatches(f[0], domains) {
			continue
		}
		c := Cookie{Domain: f[0], Path: f[2], Secure: strings.EqualFold(f[3], "TRUE"), HTTPOnly: httpOnly, Name: f[5], Value: f[6]}
		if exp, err := strconv.ParseInt(f[4], 10, 64); err == nil && exp > 0 {
			c.Expires = time.Unix(exp, 0)
			if c.Expires.Before(time.Now()) {
				continue
			}
		}
		if validCookie(c) {
			out = append(out, c)
		}
	}
	return out
}

// domainMatches reports whether a cookie host belongs to one of the domains
// or a subdomain of it.
func domainMatches(host string, domains []string) bool {
	host = strings.ToLower(strings.TrimPrefix(host, "."))
	for _, d := range domains {
		d = strings.ToLower(strings.TrimPrefix(d, "."))
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// validCookie rejects what could break out of a Cookie header.
func validCookie(c Cookie) bool {
	return c.Name != "" && len(c.Name) <= maxNameLen && len(c.Value) <= maxValueLen &&
		!hasControl(c.Name) && !hasControl(c.Value) && !strings.ContainsAny(c.Name+c.Value, ";,")
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// copyDatabase copies a SQLite file with its journal files into a private
// directory and opens the copy read-only; the running browser's database is
// never opened. The returned func closes the copy and removes it.
func copyDatabase(src, tempDir string) (*sql.DB, func(), error) {
	dir, err := os.MkdirTemp(tempDir, copyPrefix)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	dst := filepath.Join(dir, "db")
	for i, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		err := copyFile(src+suffix, dst+suffix)
		if err != nil && (i == 0 || !errors.Is(err, os.ErrNotExist)) {
			cleanup()
			return nil, nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
	}
	db, err := sql.Open("sqlite", "file:"+dst+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return db, func() { db.Close(); cleanup() }, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, maxDBBytes+1))
	if err == nil && n > maxDBBytes {
		err = errors.New("the cookie database is too large")
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// fileSig identifies the state of a cookie database and its write-ahead log.
type fileSig struct {
	dbMod, walMod   time.Time
	dbSize, walSize int64
}

func sigOf(file string) fileSig {
	var s fileSig
	if st, err := os.Stat(file); err == nil {
		s.dbMod, s.dbSize = st.ModTime(), st.Size()
	}
	if st, err := os.Stat(file + "-wal"); err == nil {
		s.walMod, s.walSize = st.ModTime(), st.Size()
	}
	return s
}

type presence struct {
	sig     fileSig
	cookies []Cookie
}

var (
	presenceMu    sync.Mutex
	presenceCache = map[string]presence{}
)

// Forget drops what was read from the profiles in dir, once it is deleted.
func Forget(dir string) {
	presenceMu.Lock()
	defer presenceMu.Unlock()
	maps.DeleteFunc(presenceCache, func(key string, _ presence) bool {
		path, _, _ := strings.Cut(key, "\x00")
		return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
	})
}

// presentCookies lists the unexpired cookies of the domains with name, host
// and expiry set. A profile whose files haven't changed since the last call
// is answered from memory.
func presentCookies(ctx context.Context, p Profile, domains []string, env Env) ([]Cookie, error) {
	var file string
	switch p.Family {
	case "firefox":
		file = firefoxFile(p)
	case "chromium":
		file = chromiumFile(p)
	default:
		return nil, fmt.Errorf("%w: unknown browser family %q", ErrUnreadable, p.Family)
	}
	key := p.Path + "\x00" + strings.Join(domains, ",")
	sig := sigOf(file)
	presenceMu.Lock()
	hit, ok := presenceCache[key]
	presenceMu.Unlock()
	if !ok || hit.sig != sig {
		var cookies []Cookie
		var err error
		if p.Family == "firefox" {
			cookies, err = firefoxPresent(ctx, file, domains, env)
		} else {
			cookies, err = chromiumPresent(ctx, file, domains, env)
		}
		if err != nil {
			return nil, err
		}
		hit = presence{sig: sig, cookies: cookies}
		presenceMu.Lock()
		presenceCache[key] = hit
		presenceMu.Unlock()
	}
	now := time.Now()
	return slices.DeleteFunc(slices.Clone(hit.cookies), func(c Cookie) bool {
		return !c.Expires.IsZero() && c.Expires.Before(now)
	}), nil
}
