// Package local is the source kind for folders on disk, indexed into the
// library database.
package local

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/tagwrite"
)

const Kind = "local"

var folderCovers = []string{"cover.jpg", "cover.png", "folder.jpg", "folder.png", "front.jpg", "front.png"}

type Source struct {
	lib      source.Library
	deep     bool // scan below each folder, not only its own files
	store    *library.Store
	coverDir string
	meter    *loudness.Meter
	measure  *loudness.Loop
	// ctx is the context of work, which holds the goroutines Close waits for.
	ctx  context.Context
	work *lifecycle.Group
	// gone holds the library folders that are missing right now, unknown
	// those that haven't answered since Start. Only Start and then the watch
	// loop write them.
	gone    atomic.Pointer[map[string]bool]
	unknown atomic.Pointer[map[string]bool]
	// polled holds the library folders checked on a timer instead of watched.
	polled map[string]bool
	// indexing holds a token while a scan or the watcher writes the index.
	indexing chan struct{}
	// open reads the folders looksGone checks; tests make it hang.
	open func(string) (*os.File, error)
	// read reads a file's tags; tests make it hang.
	read func(string) (library.IndexedTrack, error)
	// unread holds the files of polled folders the last check offered that
	// weren't in the index, with their size and mtime.
	unread      map[string][2]int64
	watchNotice atomic.Value
	// watching closes once every folder has answered and is watched, or
	// watching failed.
	// Only tests wait on it, so they don't have to sleep until the watcher is ready.
	watching chan struct{}
}

var (
	_ source.Browser       = (*Source)(nil)
	_ source.Scanner       = (*Source)(nil)
	_ source.CoverArt      = (*Source)(nil)
	_ source.Loudness      = (*Source)(nil)
	_ source.Notices       = (*Source)(nil)
	_ source.FileLyrics    = (*Source)(nil)
	_ source.RandomTracks  = (*Source)(nil)
	_ source.TrackPager    = (*Source)(nil)
	_ source.FolderBrowser = (*Source)(nil)
	_ source.Ratings       = (*Source)(nil)
	_ source.Favorites     = (*Source)(nil)
	_ tagwrite.Files       = (*Source)(nil)

	_ library.Availability = (*Source)(nil)
)

// Factory builds local sources on top of the shared index.
func Factory(store *library.Store) source.Factory {
	// One lock per library, shared with the source a rebuild replaces.
	var locks sync.Map
	return func(lib source.Library, env source.Env) (source.Source, error) {
		if len(Folders(lib)) == 0 {
			return nil, errors.New("a local source needs at least one folder")
		}
		deep, err := subfolders(lib)
		if err != nil {
			return nil, err
		}
		work := lifecycle.New()
		s := &Source{lib: lib, deep: deep, store: store, coverDir: filepath.Join(env.CacheDir, "covers", lib.ID),
			meter: env.Meter, ctx: work.Context(), work: work, watching: make(chan struct{}), polled: map[string]bool{}, open: os.Open, read: readTrack}
		lock, _ := locks.LoadOrStore(lib.ID, make(chan struct{}, 1))
		s.indexing = lock.(chan struct{})
		for _, root := range Folders(lib) {
			if isPolled(root) {
				s.polled[root] = true
			}
		}
		s.measure = &loudness.Loop{Meter: env.Meter, Pending: s.pendingMeasure, Save: s.saveMeasure, Spawn: s.work.Go}
		return s, nil
	}
}

// rootState is a folder's answer to Start's check.
type rootState struct {
	root string
	gone bool
}

// Start notes the folders that are gone, watches the others and picks up
// measurements an earlier run didn't finish. It implements library.Starter.
// A folder on a hung share may never answer: Start waits startWait at most,
// and the watcher takes later answers.
func (s *Source) Start() {
	roots := Folders(s.lib)
	answers := make(chan rootState, len(roots))
	unknown := map[string]bool{}
	for _, root := range roots {
		unknown[root] = true
		// Not spawned: Close must not wait for a check that hangs.
		go func() { answers <- rootState{root, s.looksGone(s.ctx, root)} }()
	}
	s.unknown.Store(&unknown)
	var present []string
	deadline := time.After(startWait)
wait:
	for pending := len(roots); pending > 0; pending-- {
		select {
		case a := <-answers:
			s.answered(a.root)
			if a.gone {
				s.markGone(s.ctx, a.root)
			} else {
				present = append(present, a.root)
			}
		case <-deadline:
			break wait
		}
	}
	s.work.Go(func() { s.watch(present, answers) })
	s.startMeasuring()
}

// lockIndex keeps a scan and the watcher from indexing at once: a scan drops
// every row it didn't list, also one the watcher added since.
func (s *Source) lockIndex(ctx context.Context) (unlock func(), err error) {
	select {
	case s.indexing <- struct{}{}:
		return func() { <-s.indexing }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// locked runs f holding the index lock. A hung file system call can't be cancelled, so once ctx ends or the source
// closes, an f that gets nowhere for stall is left behind with a cancelled context.
func (s *Source) locked(ctx context.Context, f func(context.Context)) error {
	unlock, err := s.lockIndex(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	var beats atomic.Int64
	work, cancel := context.WithCancel(context.WithValue(ctx, beatsKey{}, &beats))
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f(work)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	case <-s.ctx.Done():
	}
	tick := time.NewTicker(stall)
	defer tick.Stop()
	for last := beats.Load(); ; {
		select {
		case <-done:
			return nil
		case <-tick.C:
		}
		now := beats.Load()
		if now == last {
			return cmp.Or(ctx.Err(), errHung)
		}
		last = now
	}
}

var errHung = errors.New("a folder of the source stopped responding")

type beatsKey struct{}

// beat tells locked that the work under ctx is getting on.
func beat(ctx context.Context) {
	if n, ok := ctx.Value(beatsKey{}).(*atomic.Int64); ok {
		n.Add(1)
	}
}

// Folders reads the library's folder list from its config.
func Folders(lib source.Library) []string {
	raw, _ := lib.Config["folders"].([]any)
	var out []string
	for _, v := range raw {
		if s, ok := v.(string); ok && filepath.IsAbs(s) {
			out = append(out, filepath.Clean(s))
		}
	}
	return out
}

// subfolders reads the library's subfolders option; absent means on.
func subfolders(lib source.Library) (bool, error) {
	v, ok := lib.Config[source.ConfigSubfolders]
	if !ok || v == nil {
		return true, nil
	}
	on, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be true or false", source.ConfigSubfolders)
	}
	return on, nil
}

// IndexChanged says whether the folders or the subfolders option differ.
func (s *Source) IndexChanged(before, after map[string]any) bool {
	b, a := source.Library{Config: before}, source.Library{Config: after}
	bDeep, _ := subfolders(b)
	aDeep, _ := subfolders(a)
	return bDeep != aDeep || !slices.Equal(Folders(b), Folders(a))
}

func (s *Source) Library() source.Library { return s.lib }

// stall is how long a scan of a closed or cancelled source may get nowhere.
var stall = time.Second

// startWait is how long Start waits for the folders to answer.
var startWait = 500 * time.Millisecond

// closeWait bounds Close: the file a rescan is reading doesn't stop when cancelled.
const closeWait = 3 * time.Second

// Close stops the watcher and the measuring and waits up to closeWait for
// them, so neither writes to the store after it.
func (s *Source) Close() error {
	if !s.work.Close(closeWait) {
		log.Infof("library %s: stopped waiting for background work after %s", s.lib.Name, closeWait)
	}
	return nil
}

func (s *Source) Track(ctx context.Context, id string) (source.Track, error) {
	t, err := s.store.Track(ctx, s.lib.ID, id)
	return t.Track, err
}

func (s *Source) StreamURL(ctx context.Context, id string) (string, error) {
	t, err := s.store.Track(ctx, s.lib.ID, id)
	if err != nil {
		return "", err
	}
	return t.Path, nil
}

func (s *Source) Artists(ctx context.Context) ([]source.Artist, error) {
	return s.store.Artists(ctx, s.lib.ID)
}

func (s *Source) Albums(ctx context.Context, artistID string) ([]source.Album, error) {
	return s.store.Albums(ctx, s.lib.ID, artistID)
}

func (s *Source) Album(ctx context.Context, id string) (source.Album, error) {
	return s.store.Album(ctx, s.lib.ID, id)
}

func (s *Source) TrackPage(ctx context.Context, q source.TrackQuery) (source.TrackPage, error) {
	return s.store.TrackPage(ctx, s.lib.ID, q)
}

func (s *Source) Folders(ctx context.Context, q source.FolderQuery) (source.FolderPage, error) {
	return s.store.Folder(ctx, s.lib.ID, Folders(s.lib), s.goneRoots(), q)
}

func (s *Source) Search(ctx context.Context, query string, limit int) (source.SearchResult, error) {
	return s.store.Search(ctx, s.lib.ID, query, limit)
}

func (s *Source) Cover(ctx context.Context, coverID string, _ int) (string, error) {
	return s.store.Cover(ctx, s.lib.ID, coverID)
}

// Scan walks every folder and brings the index up to date. Files whose size
// and mtime are unchanged are not reread. A folder that looks gone keeps its
// tracks, marked missing: an unmounted drive must not empty the library.
func (s *Source) Scan(ctx context.Context, progress func(done, total int)) (source.ScanStats, error) {
	var stats source.ScanStats
	var scanErr error
	if err := s.locked(ctx, func(ctx context.Context) { stats, scanErr = s.scan(ctx, progress, nil) }); err != nil {
		return source.ScanStats{}, err
	}
	return stats, scanErr
}

func (s *Source) scan(ctx context.Context, progress func(done, total int), startRead map[string]bool) (source.ScanStats, error) {
	var stats source.ScanStats
	var files, gone []string
	for _, root := range Folders(s.lib) {
		if s.looksGone(ctx, root) {
			gone = append(gone, root)
			continue
		}
		found, unreadable, err := collect(ctx, root, s.deep)
		if err != nil {
			return stats, err
		}
		files = append(files, found...)
		if startRead[root] {
			gone = append(gone, s.stillAway(ctx, root, found)...)
		}
		// Their tracks stay, as missing: they may only be out of reach for now.
		gone = append(gone, unreadable...)
	}
	return s.index(ctx, files, gone, nil, progress, nil)
}

// looksGone is true for a folder that doesn't exist, or that is empty while
// the index has tracks in it: an unmounted drive leaves its empty mount point.
func (s *Source) looksGone(ctx context.Context, dir string) bool {
	defer beat(ctx)
	f, err := s.open(dir)
	if err != nil {
		return true
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err == nil {
		return false
	}
	return s.store.HasTracksUnder(ctx, s.lib.ID, dir)
}

// A scan writes what it read once it has writeMax files or writeEvery passed.
const (
	writeMax   = 500
	writeEvery = 250 * time.Millisecond
)

// readFile is a file read and not yet written; track is nil for an unchanged one.
type readFile struct {
	path  string
	track *library.IndexedTrack
	cover string
}

// index stores files and drops what's gone below scope; d, when set, gets
// the ids of the tracks it added, changed and removed.
func (s *Source) index(ctx context.Context, files, gone, scope []string, progress func(done, total int), d *library.Delta) (source.ScanStats, error) {
	var stats source.ScanStats
	stamps, err := s.stamps(ctx, scope)
	if err != nil {
		return stats, err
	}
	lost, err := s.lostPictures(ctx)
	if err != nil {
		return stats, err
	}
	batch, err := s.store.Begin(ctx, s.lib.ID, time.Now().UnixNano())
	if err != nil {
		return stats, err
	}
	for _, dir := range gone {
		if err := batch.KeepMissing(ctx, dir); err != nil {
			batch.Abort()
			return stats, err
		}
	}
	// Files are read with no transaction open, as one on a hung share never returns and every library shares the
	// database. The last transaction stays open for the regrouping, so readers see the files with their final albums.
	var read []readFile
	wrote := time.Now()
	write := func() error {
		for _, f := range read {
			beat(ctx)
			if f.track == nil {
				if err := batch.Touch(ctx, f.path); err != nil {
					return err
				}
				continue
			}
			if err := batch.PutTrack(ctx, *f.track, f.cover); err != nil {
				return err
			}
			stats.Updated++
			if d != nil {
				if _, ok := stamps[f.path]; ok {
					d.Changed = append(d.Changed, f.track.ID)
				} else {
					d.Added = append(d.Added, f.track.ID)
				}
			}
		}
		read = read[:0]
		return nil
	}
	if err := batch.Commit(); err != nil {
		return stats, err
	}
	folder := map[string]folderCover{}
	kept := make(map[string]bool, len(files))
	for i, path := range files {
		beat(ctx)
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if len(read) >= writeMax || len(read) > 0 && time.Since(wrote) >= writeEvery {
			err := write()
			if err == nil {
				err = batch.Commit()
			}
			if err != nil {
				batch.Abort()
				return stats, err
			}
			wrote = time.Now()
		}
		if progress != nil && i%50 == 0 {
			progress(i, len(files))
		}
		stats.Seen++
		info, err := os.Stat(path)
		if err != nil {
			stats.Failed++
			continue
		}
		stamp := [2]int64{info.Size(), info.ModTime().UnixNano()}
		if old, ok := stamps[path]; ok && old == stamp && !lost[path] {
			read = append(read, readFile{path: path})
			kept[path] = true
			continue
		}
		t, err := s.read(path)
		if err != nil {
			stats.Failed++
			// An indexed file keeps its row and is read again at the next scan.
			if _, ok := stamps[path]; ok {
				read = append(read, readFile{path: path})
				kept[path] = true
			}
			continue
		}
		t.Library = s.lib.ID
		t.ID = hashID(path)
		t.PictureFile, t.CoverID = s.savePicture(path, t.PictureNo)
		dir := filepath.Dir(path)
		cover, ok := folder[dir]
		if !ok {
			cover = findCover(dir)
			folder[dir] = cover
		}
		t.AlbumPicture = cover.picture
		t.Size, t.MTime = stamp[0], stamp[1]
		read = append(read, readFile{path: path, track: &t, cover: cover.file})
		kept[path] = true
	}
	if err := write(); err != nil {
		batch.Abort()
		return stats, err
	}
	if err := batch.Sweep(ctx, scope...); err != nil {
		batch.Abort()
		return stats, err
	}
	regrouped, err := s.regroup(ctx, batch)
	if err == nil {
		err = batch.PickAlbumPictures(ctx, s.coverDir)
	}
	if err != nil {
		batch.Abort()
		return stats, err
	}
	stats.Removed, err = batch.Finish(ctx, scope...)
	if d != nil && err == nil {
		for path := range stamps {
			if !kept[path] && underAny(scope, path) {
				d.Removed = append(d.Removed, hashID(path))
			}
		}
		for _, id := range regrouped {
			if !slices.Contains(d.Added, id) && !slices.Contains(d.Changed, id) {
				d.Changed = append(d.Changed, id)
			}
		}
	}
	// A scan left behind fails here, and reports nothing more.
	if progress != nil && err == nil {
		progress(len(files), len(files))
	}
	if err == nil {
		s.dropCovers(ctx, batch.ReplacedCovers())
		s.startMeasuring()
	}
	return stats, err
}

// lostPictures are the files whose cached picture is gone, as after the cache
// folder was emptied: they are read again although they didn't change.
func (s *Source) lostPictures(ctx context.Context) (map[string]bool, error) {
	files, err := s.store.PictureFiles(ctx, s.lib.ID)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	entries, err := os.ReadDir(s.coverDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	have := make(map[string]bool, len(entries))
	for _, e := range entries {
		have[filepath.Join(s.coverDir, e.Name())] = true
	}
	lost := map[string]bool{}
	for path, file := range files {
		if filepath.Dir(file) == s.coverDir && !have[file] {
			lost[path] = true
		}
	}
	return lost, nil
}

// stamps are the indexed files of scope, or of the whole library without one.
func (s *Source) stamps(ctx context.Context, scope []string) (map[string][2]int64, error) {
	if len(scope) == 0 {
		return s.store.FileStamps(ctx, s.lib.ID)
	}
	out := map[string][2]int64{}
	for _, p := range scope {
		under, err := s.store.FileStampsUnder(ctx, s.lib.ID, p)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, under)
	}
	return out, nil
}

// regroup groups the albums of every folder with a file added, changed or
// removed since it was last grouped, and returns the tracks that changed
// album.
func (s *Source) regroup(ctx context.Context, batch *library.Batch) ([]string, error) {
	dirs, err := batch.PendingFolders(ctx)
	if err != nil {
		return nil, err
	}
	var changed []string
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		beat(ctx)
		tracks, err := batch.FolderTracks(ctx, dir)
		if err != nil {
			return nil, err
		}
		ids, err := batch.RegroupFolder(ctx, dir, groupFolder(dir, tracks))
		if err != nil {
			return nil, fmt.Errorf("group the albums in %s: %w", dir, err)
		}
		changed = append(changed, ids...)
	}
	return changed, nil
}

// startMeasuring measures tracks in the background, one at a time, after
// the scan has stored their tags: their loudness when they have no
// ReplayGain tags, and their silence while skipping silence is on.
func (s *Source) startMeasuring() {
	s.measure.Start(s.ctx)
}

func (s *Source) pendingMeasure(ctx context.Context, silence bool) ([]loudness.Job, error) {
	pending, err := s.store.PendingMeasure(ctx, s.lib.ID, silence, 50)
	jobs := make([]loudness.Job, 0, len(pending))
	for _, t := range pending {
		jobs = append(jobs, loudness.Job{ID: t.ID, Path: t.Path})
	}
	return jobs, err
}

func (s *Source) saveMeasure(ctx context.Context, j loudness.Job, r loudness.Result, err error) error {
	if err != nil {
		log.Debugf("loudness of %s: %v", j.Path, err)
		return s.store.SetMeasured(ctx, s.lib.ID, j.ID, nil)
	}
	return s.store.SetMeasured(ctx, s.lib.ID, j.ID, &r)
}

func (s *Source) LoudnessGain(ctx context.Context, id string) (float64, bool) {
	return s.store.LoudnessGain(ctx, s.lib.ID, id)
}

func (s *Source) Silence(ctx context.Context, id string) loudness.Silence {
	return s.store.Silence(ctx, s.lib.ID, id)
}

func (s *Source) Notices() []source.Notice {
	var out []source.Notice
	if !s.meter.Available() {
		out = append(out, source.Notice{Code: source.NoticeNoFFmpeg,
			Message: "ffmpeg is not installed, so tracks without ReplayGain tags play without loudness correction"})
	}
	if n, ok := s.watchNotice.Load().(source.Notice); ok {
		out = append(out, n)
	}
	if len(s.polled) > 0 {
		out = append(out, source.Notice{Code: source.NoticeFolderPolled, Message: "Checked for changes from time to time"})
	}
	if gone := s.goneRoots(); len(gone) > 0 && len(gone) < len(Folders(s.lib)) {
		for _, root := range Folders(s.lib) {
			if gone[root] {
				out = append(out, source.Notice{Code: source.NoticeFolderMissing, Message: folderMissing(root).Message, Detail: root})
			}
		}
	}
	return out
}

func folderMissing(root string) library.Reason {
	return library.Reason{Code: library.CodeFolderMissing, Message: "Folder not found: " + root + ". It was removed or its drive isn't mounted."}
}

// Unavailable is set while every folder of the library is gone.
func (s *Source) Unavailable() library.Reason {
	roots := Folders(s.lib)
	if gone := s.goneRoots(); len(gone) == 0 || len(gone) < len(roots) {
		return library.Reason{}
	}
	if len(roots) == 1 {
		return folderMissing(roots[0])
	}
	return library.Reason{Code: library.CodeFoldersMissing, Message: "Folders not found. They were removed or their drive isn't mounted."}
}

func (s *Source) TrackUnavailable(ctx context.Context, id string) library.Reason {
	return s.store.TrackReason(ctx, s.lib.ID, id)
}

func (s *Source) TrackCount(ctx context.Context) (int, error) {
	return s.store.TrackCount(ctx, s.lib.ID)
}

func (s *Source) RandomTracks(ctx context.Context, n int) ([]source.Track, error) {
	return s.store.RandomTracks(ctx, s.lib.ID, n)
}

// Favorites and ratings live in the index; tagwrite copies them into the
// files when the library turns that on.
func (s *Source) SetFavorite(ctx context.Context, kind, id string, favorite bool) error {
	return s.store.SetMark(ctx, s.lib.ID, kind, id, &favorite, nil)
}

func (s *Source) SetRating(ctx context.Context, kind, id string, rating int) error {
	return s.store.SetMark(ctx, s.lib.ID, kind, id, nil, &rating)
}

func (s *Source) Favorites(ctx context.Context) (source.SearchResult, error) {
	return s.store.Favorites(ctx, s.lib.ID)
}

// FilterCapabilities adds writeMarks: source can't name tagwrite.Files
// without an import cycle.
func (s *Source) FilterCapabilities(caps []string) []string {
	return append(caps, source.CapWriteMarks)
}

func (s *Source) TrackFile(ctx context.Context, id string) (tagwrite.Item, error) {
	t, err := s.store.Track(ctx, s.lib.ID, id)
	return tagwrite.Item{Path: t.Path, Mark: tagwrite.Mark{Favorite: t.Favorite, Rating: t.Rating}}, err
}

// MarkedFiles lists the files of the tracks with a favorite or a rating.
func (s *Source) MarkedFiles(ctx context.Context) ([]tagwrite.Item, error) {
	page, err := s.store.TrackPage(ctx, s.lib.ID, source.TrackQuery{Sort: source.SortAlbum})
	if err != nil {
		return nil, err
	}
	var out []tagwrite.Item
	for _, t := range page.Tracks {
		if !t.Favorite && t.Rating == 0 {
			continue
		}
		if path, ok := s.store.Path(ctx, s.lib.ID, t.ID); ok {
			// Only what is set here: a rating another player wrote stays.
			out = append(out, tagwrite.Item{Path: path, Mark: tagwrite.Mark{Favorite: t.Favorite, Rating: t.Rating},
				Fields: tagwrite.Fields{Favorite: t.Favorite, Rating: t.Rating > 0}})
		}
	}
	return out, nil
}

// savePicture copies the file's embedded picture into the cache, named after
// its content so equal pictures are stored once. Both are empty without one.
func (s *Source) savePicture(path string, no int) (file, id string) {
	if no == 0 {
		return "", ""
	}
	img, err := taglib.ReadImageOptions(path, no-1)
	if err != nil || len(img) == 0 || len(img) > source.MaxCover {
		return "", ""
	}
	ext := ".jpg"
	switch kind := http.DetectContentType(img); {
	case kind == "image/png":
		ext = ".png"
	case !strings.HasPrefix(kind, "image/"):
		return "", ""
	}
	id = pictureID(img)
	file = filepath.Join(s.coverDir, id+ext)
	if info, err := os.Stat(file); err == nil && info.Size() == int64(len(img)) {
		return file, id
	}
	// A picture that can't be written keeps its name, so the next scan finds it
	// missing and tries again.
	if err := atomicfile.WriteFile(file, img, 0o600); err != nil {
		log.Warnf("library %s: cache a picture: %v", s.lib.Name, err)
	}
	return file, id
}

func pictureID(img []byte) string {
	h := sha256.Sum256(img)
	return source.PictureID + hex.EncodeToString(h[:8])
}

// folderCover is a cover file and the id of its picture.
type folderCover struct{ file, picture string }

// findCover is the cover file of a folder, empty without one. It goes before
// the embedded pictures of an album that has no cover yet.
func findCover(dir string) folderCover {
	for _, name := range folderCovers {
		p := filepath.Join(dir, name)
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.Size() <= source.MaxCover {
			if img, err := os.ReadFile(p); err == nil {
				return folderCover{p, pictureID(img)}
			}
		}
		return folderCover{file: p}
	}
	return folderCover{}
}

// dropCovers deletes the cached copies of covers nothing uses any more.
func (s *Source) dropCovers(ctx context.Context, covers []string) {
	for _, c := range covers {
		if filepath.Dir(c) != s.coverDir {
			continue
		}
		if used, err := s.store.CoverInUse(ctx, s.lib.ID, c); err != nil || used {
			continue
		}
		if err := os.Remove(c); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Debugf("library %s: remove cover %s: %v", s.lib.Name, c, err)
		}
	}
}

// Collect returns the audio files under root, sorted. Hidden files and
// directories are skipped (tag writes stage their copies as hidden files);
// symlinked directories are not followed.
func Collect(ctx context.Context, root string) ([]string, error) {
	files, _, err := collect(ctx, root, true)
	return files, err
}

// collect also returns the folders it couldn't read. Without deep it stops
// at the files directly in root.
func collect(ctx context.Context, root string, deep bool) (files, unreadable []string, err error) {
	unreadable, err = walkAudio(ctx, root, deep, func(p string, _ fs.DirEntry) { files = append(files, p) })
	if err != nil {
		return nil, nil, err
	}
	slices.Sort(files)
	return files, unreadable, nil
}

// walkAudio calls visit for each audio file collect would return, and
// returns the folders it couldn't read.
func walkAudio(ctx context.Context, root string, deep bool, visit func(path string, d fs.DirEntry)) (unreadable []string, err error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if !IsAudio(root) {
			return nil, fmt.Errorf("%s is not an audio file", root)
		}
		visit(root, fs.FileInfoToDirEntry(info))
		return nil, nil
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			log.Warnf("library: skipping %s: %v", p, err)
			if d != nil && d.IsDir() {
				unreadable = append(unreadable, p)
			}
			return nil
		}
		beat(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !deep && p != root && d.IsDir() {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && IsAudio(p) {
			visit(p, d)
		}
		return nil
	})
	return unreadable, err
}

func underAny(dirs []string, path string) bool {
	for _, d := range dirs {
		if path == d || strings.HasPrefix(path, d+"/") {
			return true
		}
	}
	return false
}
