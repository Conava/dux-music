package stream

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

// sessionLifetime is the expiry written for each cookie; the Netscape format
// reads 0 as already expired, and a session cookie has no date to give.
const sessionLifetime = 365 * 24 * time.Hour

// netscapeCookies turns a Cookie header into cookies.txt text for yt-dlp.
// It reports false for an empty header or one that doesn't read as name=value
// pairs, so a damaged session behaves like none.
func netscapeCookies(header string, now time.Time) (string, bool) {
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n")
	expiry := strconv.FormatInt(now.Add(sessionLifetime).Unix(), 10)
	n := 0
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || strings.IndexFunc(name+value, unicode.IsControl) >= 0 {
			return "", false
		}
		b.WriteString(".youtube.com\tTRUE\t/\tTRUE\t" + expiry + "\t" + name + "\t" + value + "\n")
		n++
	}
	return b.String(), n > 0
}

const cookieDirPrefix = "dplayer-cookies-"

// privateTempDir is the user's runtime directory (a private tmpfs) when there
// is one, so a session never reaches disk; else the system's temp directory.
func privateTempDir() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(d) {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	return os.TempDir()
}

var staleOnce sync.Once

// staleAfter is how old a cookie directory must be to count as left by a
// killed process; a run lasts well under it.
const staleAfter = 2 * time.Minute

// removeStaleCookieDirs deletes cookie directories of this user that a killed
// process left behind. It runs once per process.
func removeStaleCookieDirs() {
	staleOnce.Do(func() {
		for _, root := range []string{privateTempDir(), os.TempDir()} {
			removeStaleIn(root, time.Now())
		}
	})
}

func removeStaleIn(root string, now time.Time) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), cookieDirPrefix) {
			continue
		}
		fi, err := e.Info()
		if err != nil || now.Sub(fi.ModTime()) < staleAfter {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, e.Name()))
	}
}

// writeCookieFile puts text in a new file (0600) inside a new directory
// (0700) and returns its path with a function that removes both.
func writeCookieFile(text string) (path string, remove func(), err error) {
	dir, err := os.MkdirTemp(privateTempDir(), cookieDirPrefix)
	if err != nil {
		return "", nil, errors.New("couldn't make a private folder for the session")
	}
	remove = func() { _ = os.RemoveAll(dir) }
	path = filepath.Join(dir, "cookies.txt")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = f.WriteString(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		remove()
		return "", nil, errors.New("couldn't write the session for yt-dlp")
	}
	return path, remove, nil
}
