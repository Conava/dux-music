package stream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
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

// maxCookieFile caps what is read back of a cookies file yt-dlp rewrote.
const maxCookieFile = 64 << 10

// rotatedCookies returns a Cookie header of the cookies in sent that the file at path
// holds with another value, in sent's order; "" when none changed or it can't be read.
func rotatedCookies(sent, path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCookieFile+1))
	if err != nil || len(data) > maxCookieFile || !bytes.HasSuffix(data, []byte("\n")) {
		return ""
	}
	now := sessionPairs(string(data))
	var out []string
	for _, p := range sessionPairs(sent) {
		if v, ok := lookupPair(now, p[0]); ok && v != "" && v != p[1] {
			out = append(out, p[0]+"="+v)
		}
	}
	return strings.Join(out, "; ")
}

// sessionPairs reads the name and value of each .youtube.com cookie in cookies.txt text,
// skipping values that can't go in a Cookie header.
func sessionPairs(text string) [][2]string {
	var out [][2]string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimPrefix(strings.TrimRight(line, "\r"), "#HttpOnly_")
		f := strings.Split(line, "\t")
		if len(f) != 7 || f[0] != ".youtube.com" {
			continue
		}
		name, value := f[5], f[6]
		if name == "" || strings.ContainsAny(name, "=; ") || strings.Contains(value, ";") || strings.IndexFunc(name+value, unicode.IsControl) >= 0 {
			continue
		}
		out = append(out, [2]string{name, value})
	}
	return out
}

func lookupPair(pairs [][2]string, name string) (string, bool) {
	for _, p := range pairs {
		if p[0] == name {
			return p[1], true
		}
	}
	return "", false
}

// A cookie directory is named after the process that made it: its id and, as
// ids are used again, the time it started.
const cookieDirPrefix = "dmusic-cookies-"

func cookieDirPattern() string {
	return fmt.Sprintf("%s%d-%d-*", cookieDirPrefix, os.Getpid(), startTime(os.Getpid()))
}

// ownerRuns says whether the process that made a cookie directory still runs.
func ownerRuns(name string) bool {
	parts := strings.Split(strings.TrimPrefix(name, cookieDirPrefix), "-")
	if len(parts) != 3 {
		return false
	}
	pid, err := strconv.Atoi(parts[0])
	started, serr := strconv.ParseUint(parts[1], 10, 64)
	return err == nil && serr == nil && started != 0 && startTime(pid) == started
}

// startTime is when a process started, in clock ticks since boot, or 0 when
// there is no such process.
func startTime(pid int) uint64 {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	// The second field is the program's name in parentheses and may hold
	// anything; the start time is the 20th after it.
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) < 20 {
		return 0
	}
	t, _ := strconv.ParseUint(fields[19], 10, 64)
	return t
}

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

// removeStaleCookieDirs deletes cookie directories of this user that a killed
// process left behind. It runs once per process.
func removeStaleCookieDirs() {
	staleOnce.Do(func() {
		for _, root := range []string{privateTempDir(), os.TempDir()} {
			removeStaleIn(root)
		}
	})
}

func removeStaleIn(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), cookieDirPrefix) || ownerRuns(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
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
	dir, err := os.MkdirTemp(privateTempDir(), cookieDirPattern())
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
