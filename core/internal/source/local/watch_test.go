package local

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// Set once: watchers of earlier tests may still be reading them.
func init() {
	debounce, maxDelay, pollEvery = 50*time.Millisecond, time.Second, 30*time.Millisecond
	stall = 500 * time.Millisecond
}

// state is title → unavailable reason for every indexed track. It asserts
// rather than requires, so it can run inside Eventually. One query reads them
// all: a slow scan commits in between, so an album listed a moment ago can be
// regrouped away.
func state(t *testing.T, s *Source) map[string]string {
	t.Helper()
	out := map[string]string{}
	page, err := s.TrackPage(context.Background(), source.TrackQuery{Sort: source.SortTitle})
	assert.NoError(t, err)
	for _, tr := range page.Tracks {
		out[tr.Title] = tr.Unavailable
	}
	return out
}

func TestWatcherKeepsVanishedFoldersAsMissing(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	writeWAV(t, filepath.Join(root, "A/b.wav"), tags("A2", "Ann", "Ex", "2"))
	writeWAV(t, filepath.Join(root, "C/c.wav"), tags("C1", "Cid", "Sea", "1"))
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	<-s.watching

	writeWAV(t, filepath.Join(root, "B/new.wav"), tags("B1", "Bo", "Bee", "1"))
	require.NoError(t, os.Remove(filepath.Join(root, "A/b.wav")))
	require.NoError(t, os.RemoveAll(filepath.Join(root, "C")))
	want := map[string]string{"A1": "", "B1": "", "C1": library.TrackMissing.Message}
	require.Eventually(t, func() bool { return assert.ObjectsAreEqual(want, state(t, s)) }, testenv.Wait, 20*time.Millisecond,
		"a file deleted from a folder that stays is dropped, a vanished folder is kept as missing")

	writeWAV(t, filepath.Join(root, "C/c.wav"), tags("C1", "Cid", "Sea", "1"))
	require.Eventually(t, func() bool { return state(t, s)["C1"] == "" }, testenv.Wait, 20*time.Millisecond, "a folder that comes back is available again")
}

func TestScanOfAnEmptiedFolderKeepsItsTracks(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	// What an unmounted drive leaves behind: an empty mount point.
	require.NoError(t, os.RemoveAll(filepath.Join(root, "A")))
	stats, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Zero(t, stats.Removed)
	assert.Equal(t, map[string]string{"A1": library.TrackMissing.Message}, state(t, s))
	s.checkRoots(ctx)
	assert.NotEmpty(t, s.Unavailable(), "a library whose only folder is gone is unavailable")
}

func TestScanKeepsTheTracksOfAnUnreadableSubfolder(t *testing.T) {
	testenv.NeedsPermissions(t)
	ctx := context.Background()
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	writeWAV(t, filepath.Join(root, "B/b.wav"), tags("B1", "Bea", "Ex", "1"))
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	folder := filepath.Join(root, "A")
	require.NoError(t, os.Chmod(folder, 0))
	t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
	stats, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	assert.Zero(t, stats.Removed)
	assert.Equal(t, map[string]string{"A1": library.TrackMissing.Message, "B1": ""}, state(t, s))
}

// A watched change reports which tracks it added, changed and removed.
func TestWatcherReportsWhatChanged(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a, b := filepath.Join(root, "A/a.wav"), filepath.Join(root, "A/b.wav")
	writeWAV(t, a, tags("A1", "Ann", "Ex", "1"))
	writeWAV(t, b, tags("A2", "Ann", "Ex", "2"))
	s, store := newLibrary(t, root, nil)
	deltas := make(chan *library.Delta, 10)
	store.OnChange(func(_ string, d *library.Delta) { deltas <- d })
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	<-s.watching

	c := filepath.Join(root, "A/c.wav")
	writeWAV(t, c, tags("A3", "Ann", "Ex", "3"))
	writeWAV(t, a, tags("A1 (live)", "Ann", "Ex", "1"))
	require.NoError(t, os.Remove(b))
	got := library.Delta{}
	require.Eventually(t, func() bool {
		select {
		case d := <-deltas:
			if !assert.NotNil(t, d) {
				return false
			}
			got.Added = append(got.Added, d.Added...)
			got.Changed = append(got.Changed, d.Changed...)
			got.Removed = append(got.Removed, d.Removed...)
		default:
		}
		return len(got.Added) == 1 && len(got.Changed) == 1 && len(got.Removed) == 1
	}, testenv.Wait, 20*time.Millisecond)
	assert.Equal(t, library.Delta{Added: []string{hashID(c)}, Changed: []string{hashID(a)}, Removed: []string{hashID(b)}}, got)
}

func TestWatcherIgnoresSubfoldersWhenOff(t *testing.T) {
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "a.wav"), tags("A1", "Ann", "Ex", "1"))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "Sub"), 0o755))
	s, _ := newLibraryWith(t, root, nil, map[string]any{source.ConfigSubfolders: false})
	_, err := s.Scan(context.Background(), nil)
	require.NoError(t, err)
	<-s.watching

	writeWAV(t, filepath.Join(root, "Sub/deep.wav"), tags("Deep", "Ann", "Ex", "2"))
	writeWAV(t, filepath.Join(root, "b.wav"), tags("B1", "Ann", "Ex", "3"))
	require.Eventually(t, func() bool { return state(t, s)["B1"] == "" && len(state(t, s)) == 2 }, testenv.Wait, 20*time.Millisecond)
	time.Sleep(4 * debounce)
	assert.NotContains(t, state(t, s), "Deep", "a file below the library folder stays out")
}

// newPolledLibrary opens root as if it were a document portal folder, which
// gets no inotify events. It is indexed before the polled source opens, so
// a first check can't race the initial scan and reread its files.
func newPolledLibrary(t *testing.T, root string) (*Source, *library.Store) {
	t.Helper()
	scanned, store := newLibrary(t, root, nil)
	_, err := scanned.Scan(context.Background(), nil)
	require.NoError(t, err)
	require.NoError(t, scanned.Close())
	old := isPolled
	isPolled = func(string) bool { return true }
	defer func() { isPolled = old }()
	src, err := Factory(store)(scanned.lib, source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { src.Close() })
	s := src.(*Source)
	s.Start()
	<-s.watching
	return s, store
}

// The watcher indexes what is added while a scan runs; the scan listed its
// files before and must not drop them.
func TestAFileAddedDuringAScanStays(t *testing.T) {
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	s, store := newLibrary(t, root, nil)
	<-s.watching
	var once sync.Once
	_, err := s.Scan(context.Background(), func(int, int) {
		once.Do(func() {
			writeWAV(t, filepath.Join(root, "A/b.wav"), tags("A2", "Ann", "Ex", "2"))
			// Give the watcher the chance to get in between.
			for end := time.Now().Add(10 * debounce); time.Now().Before(end) && !store.HasTracksUnder(context.Background(), "lib1", filepath.Join(root, "A/b.wav")); {
				time.Sleep(5 * time.Millisecond)
			}
		})
	})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return assert.ObjectsAreEqual(map[string]string{"A1": "", "A2": ""}, state(t, s)) },
		testenv.Wait, 20*time.Millisecond)
	time.Sleep(4 * debounce)
	assert.Equal(t, map[string]string{"A1": "", "A2": ""}, state(t, s))
}

// The builds that only check a config never start the source.
func TestOnlyAStartedSourceWatchesAndMarks(t *testing.T) {
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	scanned, store := newLibrary(t, root, nil)
	_, err := scanned.Scan(context.Background(), nil)
	require.NoError(t, err)
	require.NoError(t, scanned.Close())
	require.NoError(t, os.RemoveAll(filepath.Join(root, "A")))

	src, err := Factory(store)(scanned.lib, source.Env{CacheDir: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { src.Close() })
	s := src.(*Source)
	select {
	case <-s.watching:
		t.Fatal("watching")
	case <-time.After(100 * time.Millisecond):
	}
	assert.Equal(t, map[string]string{"A1": ""}, state(t, s))

	s.Start()
	<-s.watching
	assert.Equal(t, map[string]string{"A1": library.TrackMissing.Message}, state(t, s))
}

// A folder without file events is checked now and then, and only what changed
// is written.
func TestAPolledFolderFollowsItsFiles(t *testing.T) {
	s := testenv.NewSteps(t)
	root := t.TempDir()
	a, b := filepath.Join(root, "A/a.wav"), filepath.Join(root, "B/b.wav")
	writeWAV(t, a, tags("A1", "Ann", "Ex", "1"))
	src, store := newPolledLibrary(t, root)
	var changes atomic.Int32
	store.OnChange(func(string, *library.Delta) { changes.Add(1) })
	eventually := func(want map[string]string) {
		require.Eventually(s, func() bool { return assert.ObjectsAreEqual(want, state(s.T, src)) }, testenv.Wait, 20*time.Millisecond)
	}

	s.Step("the library says its folder is polled, a watched one doesn't")
	code := func(src *Source) []string {
		var out []string
		for _, n := range src.Notices() {
			if n.Code != source.NoticeNoFFmpeg {
				out = append(out, n.Code)
			}
		}
		return out
	}
	watched, _ := newLibrary(s.T, t.TempDir(), nil)
	assert.Equal(s, []string{source.NoticeFolderPolled}, code(src))
	assert.Empty(s, code(watched))

	s.Step("a check that finds nothing new leaves the index alone")
	time.Sleep(10 * pollEvery)
	assert.Zero(s, changes.Load())
	assert.Equal(s, map[string]string{"A1": ""}, state(s.T, src))

	s.Step("an added file is picked up without the watcher")
	// The same album: one that vanishes between state's two reads fails it.
	writeWAV(s.T, b, tags("B1", "Ann", "Ex", "2"))
	eventually(map[string]string{"A1": "", "B1": ""})

	s.Step("a removed file is dropped and a changed one reread")
	require.NoError(s, os.Remove(b))
	writeWAV(s.T, a, tags("A1 (live)", "Ann", "Ex", "1"))
	// A rewrite within the same mtime tick and size would look unchanged.
	later := time.Now().Add(time.Minute)
	require.NoError(s, os.Chtimes(a, later, later))
	eventually(map[string]string{"A1 (live)": ""})
}

// A check offers a file that can't be read again only once it changed, also
// after a check that failed.
func TestPolledRootOffersAnUnreadableFileOnce(t *testing.T) {
	s := testenv.NewSteps(t)
	root := t.TempDir()
	broken, kept, gone := filepath.Join(root, "broken.wav"), filepath.Join(root, "kept.wav"), filepath.Join(root, "gone.wav")
	require.NoError(s, os.WriteFile(broken, []byte("not audio"), 0o644))
	writeWAV(t, kept, tags("K", "Ann", "Ex", "1"))
	info, err := os.Stat(kept)
	require.NoError(s, err)
	stamps := map[string][2]int64{kept: {info.Size(), info.ModTime().UnixNano()}, gone: {1, 1}}

	s.Step("a new file is offered")
	changes, unread, err := diffRoot(context.Background(), root, true, stamps, nil)
	require.NoError(s, err)
	assert.ElementsMatch(s, []string{broken, gone}, changes)

	s.Step("one that stayed out of the index unchanged isn't offered again")
	changes, _, err = diffRoot(context.Background(), root, true, stamps, unread)
	require.NoError(s, err)
	assert.Equal(s, []string{gone}, changes)

	s.Step("once it changes it is tried again")
	later := time.Now().Add(time.Minute)
	require.NoError(s, os.Chtimes(broken, later, later))
	changes, _, err = diffRoot(context.Background(), root, true, stamps, unread)
	require.NoError(s, err)
	assert.ElementsMatch(s, []string{broken, gone}, changes)

	s.Step("a failed check keeps what it couldn't read under its folder")
	other := filepath.Join(root+"2", "x.wav")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, left, err := diffRoot(ctx, root, true, nil, map[string][2]int64{broken: {9, 9}, other: {9, 9}})
	require.Error(s, err)
	assert.Equal(s, map[string][2]int64{broken: {9, 9}}, left)
}

// A file removed on a drive while it was away is dropped at the first start
// that finds the drive back.
func TestAStartWithTheDriveBackDropsWhatWasRemovedFromIt(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "drive")
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	writeWAV(t, filepath.Join(root, "A/c.wav"), tags("C1", "Cid", "Sea", "1"))
	s, store := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.Close())
	start := func() *Source {
		src, err := Factory(store)(s.lib, source.Env{CacheDir: t.TempDir()})
		require.NoError(t, err)
		t.Cleanup(func() { src.Close() })
		src.(*Source).Start()
		return src.(*Source)
	}

	away := root + ".away"
	require.NoError(t, os.Rename(root, away))
	require.NoError(t, start().Close())
	require.NoError(t, os.RemoveAll(filepath.Join(away, "A/c.wav")))
	require.NoError(t, os.Rename(away, root))

	back := start()
	// Not state: an album can go between its two reads while the folder is read.
	require.Eventually(t, func() bool {
		page, err := back.TrackPage(ctx, source.TrackQuery{Limit: 10})
		return err == nil && len(page.Tracks) == 1 && page.Tracks[0].Title == "A1" && page.Tracks[0].Unavailable == ""
	}, testenv.Wait, 20*time.Millisecond)
}
