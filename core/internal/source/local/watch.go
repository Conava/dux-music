package local

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/sandbox"
	"github.com/Conava/dux-music/core/internal/source"
)

// Changes are applied once the folder has been quiet for debounce, or at
// the latest maxDelay after the first change (a long copy). Variables so
// tests can shorten them.
var (
	debounce = 2 * time.Second
	maxDelay = 30 * time.Second
)

// pollEvery is the pause between two checks of the folders without inotify
// events against the index. A variable so tests can shorten it.
var pollEvery = 10 * time.Minute

// pollTimeout bounds one check; a share that answers that slowly is checked
// again next time.
const pollTimeout = 5 * time.Minute

// isPolled says whether a library folder must be polled: the document
// portal, which shares folders picked in a Flatpak, sends no inotify events
// for changes made outside the sandbox. A variable so tests can poll any
// folder.
var isPolled = sandbox.IsDocumentPath

// More changed paths than this in one burst turn into a full rescan.
const maxPending = 4096

// watch keeps the index current while the library is open: changed files
// are reread, deleted ones dropped, vanished folders marked missing, and a
// drive coming or going is noticed through mount changes.
func (s *Source) watch(present []string, answers <-chan rootState) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Warnf("watch %s: %v", s.lib.Name, err)
		s.watchNotice.Store(source.Notice{Code: source.NoticeWatchFailed, Message: "Changes on disk show only after a rescan"})
		close(s.watching)
		// The folders still to answer can be gone.
		for len(s.unknownRoots()) > 0 {
			select {
			case a := <-answers:
				s.lateAnswer(a)
			case <-s.ctx.Done():
				return
			}
		}
		return
	}
	defer w.Close()
	dirs := map[string]bool{}
	for _, root := range present {
		s.watchRoot(w, dirs, root)
	}
	if len(s.unknownRoots()) == 0 {
		close(s.watching)
	}
	mounts := s.mountChanges()
	// A nil channel never fires: no timer runs without a polled folder.
	var poll <-chan time.Time
	var pollTimer *time.Timer
	polled := make(chan []string, 1)
	if len(s.polled) > 0 {
		pollTimer = time.NewTimer(pollEvery)
		defer pollTimer.Stop()
		poll = pollTimer.C
	}

	pending := map[string]bool{}
	full := false
	var first time.Time
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	touch := func() {
		if first.IsZero() {
			first = time.Now()
		}
		timer.Reset(min(debounce, maxDelay-time.Since(first)))
	}
	// A folder that was gone in an earlier run and is back now: read it, as
	// files may have been removed from it meanwhile. After such a first read a
	// drive mounted below it can still be away, see stillAway.
	startRead := map[string]bool{}
	for _, root := range present {
		if s.store.AllMissing(s.ctx, s.lib.ID, root) {
			pending[root], startRead[root] = true, true
			touch()
		}
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod {
				continue
			}
			if ev.Has(fsnotify.Create) {
				if info, err := os.Lstat(ev.Name); err == nil && info.IsDir() && s.deep {
					s.addWatches(w, dirs, ev.Name)
				}
			}
			if len(pending) < maxPending {
				pending[ev.Name] = true
			} else {
				full = true
			}
			touch()
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			log.Warnf("library %s: watcher: %v", s.lib.Name, err)
			full = full || errors.Is(err, fsnotify.ErrEventOverflow)
			touch()
		case <-mounts:
			touch()
		case a := <-answers:
			if !s.lateAnswer(a) {
				s.watchRoot(w, dirs, a.root)
				// What changed while it didn't answer is read now.
				pending[a.root], startRead[a.root] = true, true
				touch()
			}
			if len(s.unknownRoots()) == 0 {
				close(s.watching)
			}
		case <-poll:
			// Off the loop, so a slow share doesn't hold up the watched folders.
			s.work.Go(func() {
				ctx, cancel := context.WithTimeout(s.ctx, pollTimeout)
				defer cancel()
				polled <- s.pollChanges(ctx)
			})
		case changes := <-polled:
			// The pause counts from the end of a check, so slow checks never run back to back.
			pollTimer.Reset(pollEvery)
			if len(changes) == 0 {
				continue
			}
			// The check read a settled folder, so it skips the debounce.
			for _, p := range changes {
				if len(pending) < maxPending {
					pending[p] = true
				} else {
					full = true
				}
			}
			timer.Stop()
			if s.flush(w, dirs, pending, startRead, full) != nil {
				return
			}
			pending, startRead, full, first = map[string]bool{}, map[string]bool{}, false, time.Time{}
		case <-timer.C:
			if s.flush(w, dirs, pending, startRead, full) != nil {
				return
			}
			pending, startRead, full, first = map[string]bool{}, map[string]bool{}, false, time.Time{}
		}
	}
}

// watchRoot watches a library folder unless it is polled.
func (s *Source) watchRoot(w *fsnotify.Watcher, dirs map[string]bool, root string) {
	if !s.polled[root] {
		s.addWatches(w, dirs, root)
	}
}

// pollChanges compares the polled folders with the index and returns the
// files added, changed or removed since, and each folder that went or came
// back, for flush to apply like watcher events. Checks never overlap, so
// s.unread needs no lock.
func (s *Source) pollChanges(ctx context.Context) []string {
	var out []string
	unread := map[string][2]int64{}
	for _, root := range Folders(s.lib) {
		if !s.polled[root] || s.isUnknown(root) {
			continue
		}
		if gone := s.looksGone(ctx, root); gone || s.isGone(root) {
			if gone != s.isGone(root) {
				out = append(out, root)
			}
			continue
		}
		stamps, err := s.store.FileStampsUnder(ctx, s.lib.ID, root)
		if err != nil {
			log.Warnf("library %s: check for changes: %v", s.lib.Name, err)
			maps.Copy(unread, unreadUnder(s.unread, root))
			continue
		}
		changes, left, _ := diffRoot(ctx, root, s.deep, stamps, s.unread)
		out = append(out, changes...)
		maps.Copy(unread, left)
	}
	s.unread = unread
	return out
}

// diffRoot returns the files below root that were added, changed or removed
// compared with stamps, the index's tracks below root. A file the index
// lacks is offered once per version: unread holds those offered last time,
// and while one stays the same and out of the index it failed to read and
// is left out. left is the next call's unread, also when the walk fails.
func diffRoot(ctx context.Context, root string, deep bool, stamps, unread map[string][2]int64) (changes []string, left map[string][2]int64, err error) {
	left = map[string][2]int64{}
	seen := map[string]bool{}
	unreadable, err := walkAudio(ctx, root, deep, func(p string, d fs.DirEntry) {
		seen[p] = true
		info, err := d.Info()
		if err != nil {
			return
		}
		stamp := [2]int64{info.Size(), info.ModTime().UnixNano()}
		old, known := stamps[p]
		if known && old == stamp {
			return
		}
		if !known {
			left[p] = stamp
			if last, ok := unread[p]; ok && last == stamp {
				return
			}
		}
		changes = append(changes, p)
	})
	if err != nil {
		return nil, unreadUnder(unread, root), err
	}
	// A negative size marks a track already known to be missing.
	for p, stamp := range stamps {
		if !seen[p] && stamp[0] >= 0 && !underAny(unreadable, p) {
			changes = append(changes, p)
		}
	}
	return changes, left, nil
}

// unreadUnder returns the entries of unread at or below root.
func unreadUnder(unread map[string][2]int64, root string) map[string][2]int64 {
	out := map[string][2]int64{}
	for p, stamp := range unread {
		if underAny([]string{root}, p) {
			out[p] = stamp
		}
	}
	return out
}

// addWatches watches dir and every folder below it that a scan would read;
// without subfolders, dir alone.
// Running out of inotify watches leaves a notice instead of failing.
func (s *Source) addWatches(w *fsnotify.Watcher, dirs map[string]bool, dir string) {
	failed := 0
	defer func() {
		if failed > 1 {
			log.Warnf("library %s: %d folders can't be watched", s.lib.Name, failed)
		}
	}()
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if p != dir && (!s.deep || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if dirs[p] {
			return nil
		}
		if err := w.Add(p); err != nil {
			if errors.Is(err, syscall.ENOSPC) {
				s.watchNotice.Store(source.Notice{Code: source.NoticeTooManyFolders,
					Message: "Too many folders to watch (fs.inotify.max_user_watches); some changes show only after a rescan"})
				return filepath.SkipAll
			}
			if failed++; failed == 1 {
				log.Warnf("library %s: can't watch %s: %v", s.lib.Name, p, err)
			}
			return nil
		}
		dirs[p] = true
		return nil
	})
}

// flush applies a burst of changes. A path that vanished while its folder
// is still there was deleted; a vanished folder is marked missing, since it
// may come back (an unmounted drive, a network share).
// It fails only when the source closes, and may then leave apply behind, so
// the caller must not use dirs afterwards.
func (s *Source) flush(w *fsnotify.Watcher, dirs, pending, startRead map[string]bool, full bool) error {
	return s.locked(s.ctx, func(ctx context.Context) { s.apply(ctx, w, dirs, pending, startRead, full) })
}

func (s *Source) apply(ctx context.Context, w *fsnotify.Watcher, dirs, pending, startRead map[string]bool, full bool) {
	changed, back := s.checkRoots(ctx)
	for _, root := range back {
		s.watchRoot(w, dirs, root)
	}
	if full || len(back) > 0 {
		if _, err := s.scan(ctx, nil, startRead); err != nil {
			log.Warnf("library %s: rescan after changes: %v", s.lib.Name, err)
		}
		s.store.Changed(s.lib.ID, nil)
		return
	}
	roots := Folders(s.lib)
	seen := map[string]bool{}
	var files, scope, unreadable []string
	missing := map[string]bool{}
	addFile := func(p string) {
		if !seen[p] {
			seen[p] = true
			files = append(files, p)
		}
	}
	for p := range pending {
		beat(ctx)
		root := rootOf(roots, p)
		if root == "" || s.isGone(root) || s.isUnknown(root) || hidden(root, p) || !s.deep && p != root && filepath.Dir(p) != root {
			continue
		}
		info, err := os.Lstat(p)
		switch {
		case err == nil && info.IsDir() && (s.deep || p == root):
			found, locked, _ := collect(ctx, p, s.deep)
			unreadable = append(unreadable, locked...)
			if startRead[p] {
				unreadable = append(unreadable, s.stillAway(ctx, p, found)...)
			}
			for _, f := range found {
				addFile(f)
			}
			scope = append(scope, p)
		case err == nil && info.Mode().IsRegular() && IsAudio(p):
			addFile(p)
			scope = append(scope, p)
		case errors.Is(err, fs.ErrNotExist):
			if g := vanishedFolder(root, p); g != "" || dirs[p] {
				if g == "" {
					g = p
				}
				missing[g] = true
			} else {
				scope = append(scope, p)
			}
		case err != nil:
			log.Warnf("library %s: can't read %s: %v", s.lib.Name, p, err)
		}
	}
	// Folders that went or came back aren't in the delta: then listeners
	// reload instead.
	var d *library.Delta
	if !changed {
		d = &library.Delta{}
	}
	if len(scope) > 0 {
		stats, err := s.index(ctx, files, unreadable, scope, nil, d)
		if err != nil {
			log.Warnf("library %s: apply changes: %v", s.lib.Name, err)
		}
		changed = changed || stats.Updated > 0 || stats.Removed > 0
	}
	for dir := range missing {
		forgetDirs(dirs, dir)
		ok, err := s.store.MarkMissing(ctx, s.lib.ID, dir)
		if err != nil {
			log.Warnf("library %s: mark %s missing: %v", s.lib.Name, dir, err)
		}
		if err == nil && ok {
			changed, d = true, nil
		}
	}
	if changed {
		s.store.Changed(s.lib.ID, d)
	}
}

// stillAway returns the folders below root whose unfound tracks must be kept,
// as a drive mounted there may not be back: a top folder with no file found in
// it, or an empty folder like a mount point.
func (s *Source) stillAway(ctx context.Context, root string, found []string) []string {
	stamps, err := s.store.FileStampsUnder(ctx, s.lib.ID, root)
	if err != nil {
		log.Warnf("library %s: check %s: %v", s.lib.Name, root, err)
		return []string{root}
	}
	top := func(p string) string {
		rel := strings.TrimPrefix(p, root+string(filepath.Separator))
		if i := strings.IndexByte(rel, filepath.Separator); i >= 0 {
			return filepath.Join(root, rel[:i])
		}
		return ""
	}
	here := map[string]bool{}
	for _, f := range found {
		here[f] = true
		here[top(f)] = true
	}
	keep := map[string]bool{}
	for p := range stamps {
		t := top(p)
		if here[p] || t == "" {
			continue
		}
		if !here[t] {
			keep[t] = true
			continue
		}
		for dir := filepath.Dir(p); len(dir) > len(t); dir = filepath.Dir(dir) {
			if emptyDir(dir) {
				keep[dir] = true
			}
		}
	}
	return slices.Collect(maps.Keys(keep))
}

func emptyDir(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return errors.Is(err, io.EOF)
}

// checkRoots updates which library folders are gone, marks the tracks of
// newly gone ones missing, and returns the folders that came back.
func (s *Source) checkRoots(ctx context.Context) (changed bool, back []string) {
	gone := map[string]bool{}
	for _, root := range Folders(s.lib) {
		if s.isUnknown(root) {
			continue
		}
		if !s.looksGone(ctx, root) {
			if s.isGone(root) {
				back = append(back, root)
			}
			continue
		}
		gone[root] = true
		ok, err := s.store.MarkMissing(ctx, s.lib.ID, root)
		if err != nil {
			log.Warnf("library %s: mark %s missing: %v", s.lib.Name, root, err)
		}
		if ok {
			changed = true
		}
	}
	old := s.goneRoots()
	s.gone.Store(&gone)
	return changed || len(old) != len(gone), back
}

// lateAnswer takes a folder's answer that Start didn't wait for, and reports
// whether the folder is gone.
func (s *Source) lateAnswer(a rootState) (gone bool) {
	s.answered(a.root)
	if a.gone && s.ctx.Err() == nil {
		s.markGone(s.ctx, a.root)
		s.store.Changed(s.lib.ID, nil)
	}
	return a.gone
}

func (s *Source) markGone(ctx context.Context, root string) {
	if _, err := s.store.MarkMissing(ctx, s.lib.ID, root); err != nil {
		log.Warnf("library %s: mark %s missing: %v", s.lib.Name, root, err)
	}
	gone := map[string]bool{root: true}
	maps.Copy(gone, s.goneRoots())
	s.gone.Store(&gone)
}

func (s *Source) answered(root string) {
	unknown := maps.Clone(s.unknownRoots())
	delete(unknown, root)
	s.unknown.Store(&unknown)
}

func (s *Source) unknownRoots() map[string]bool {
	if u := s.unknown.Load(); u != nil {
		return *u
	}
	return nil
}

func (s *Source) isUnknown(root string) bool { return s.unknownRoots()[root] }

func (s *Source) goneRoots() map[string]bool {
	if g := s.gone.Load(); g != nil {
		return *g
	}
	return nil
}

func (s *Source) isGone(root string) bool { return s.goneRoots()[root] }

// rootOf returns the library folder p lies in, or "".
func rootOf(roots []string, p string) string {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+string(filepath.Separator)) {
			return r
		}
	}
	return ""
}

func hidden(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return true
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") && part != "." {
			return true
		}
	}
	return false
}

// vanishedFolder returns the topmost folder between root and p (exclusive)
// that no longer exists, or "" when p's own folder is still there.
func vanishedFolder(root, p string) string {
	g := ""
	for dir := filepath.Dir(p); dir != root && len(dir) > len(root); dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); err == nil {
			break
		}
		g = dir
	}
	return g
}

func forgetDirs(dirs map[string]bool, dir string) {
	for d := range dirs {
		if d == dir || strings.HasPrefix(d, dir+string(filepath.Separator)) {
			delete(dirs, d)
		}
	}
}

// mountChanges signals whenever a filesystem is mounted or unmounted. The
// kernel flags /proc/self/mountinfo with POLLPRI on every change, so this
// blocks instead of polling. Without it, drives are noticed on rescans only.
func (s *Source) mountChanges() <-chan struct{} {
	ctx := s.ctx
	out := make(chan struct{}, 1)
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return out
	}
	var stop [2]int
	if err := unix.Pipe2(stop[:], unix.O_CLOEXEC); err != nil {
		f.Close()
		return out
	}
	context.AfterFunc(ctx, func() { unix.Close(stop[1]) })
	started := s.work.Go(func() {
		defer f.Close()
		defer unix.Close(stop[0])
		fds := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLPRI}, {Fd: int32(stop[0]), Events: unix.POLLIN}}
		for {
			fds[0].Revents, fds[1].Revents = 0, 0
			if _, err := unix.Poll(fds, -1); err != nil {
				if errors.Is(err, unix.EINTR) {
					continue
				}
				return
			}
			if fds[1].Revents != 0 || ctx.Err() != nil {
				return
			}
			if fds[0].Revents&(unix.POLLPRI|unix.POLLERR) != 0 {
				// Reading it again re-arms the notification.
				drain(f)
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	})
	if !started {
		unix.Close(stop[0])
		f.Close()
	}
	return out
}

func drain(f *os.File) {
	_, _ = f.Seek(0, 0)
	buf := make([]byte, 64<<10)
	for {
		if _, err := f.Read(buf); err != nil {
			return
		}
	}
}
