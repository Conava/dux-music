package stream

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Earlier versions handed yt-dlp the signed-in session in a folder of this
// prefix, named after the process that made it: its id and, as ids are used
// again, the time it started. A killed process left its folder behind.
const cookieDirPrefix = "dmusic-cookies-"

var staleOnce sync.Once

// removeStaleCookieDirs deletes those folders of this user, once per process.
func removeStaleCookieDirs() {
	staleOnce.Do(func() {
		for _, root := range []string{os.Getenv("XDG_RUNTIME_DIR"), os.TempDir()} {
			if filepath.IsAbs(root) {
				removeStaleIn(root)
			}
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

// ownerRuns says whether the process that made a cookie folder still runs, as
// an earlier version may next to this one.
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
