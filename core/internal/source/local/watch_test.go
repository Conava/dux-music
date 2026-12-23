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
func init() { debounce, maxDelay, pollEvery = 50*time.Millisecond, time.Second, 30*time.Millisecond }

// state is title → unavailable reason for every indexed track. It asserts
// rather than requires, so it can run inside Eventually.
func state(t *testing.T, s *Source) map[string]string {
	t.Helper()
	out := map[string]string{}
	albums, err := s.Albums(context.Background(), "")
	assert.NoError(t, err)
	for _, a := range albums {
		full, err := s.Album(context.Background(), a.ID)
		if !assert.NoError(t, err) {
			continue
		}
		for _, tr := range full.Tracks {
			out[tr.Title] = tr.Unavailable
		}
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
	require.Eventually(t, func() bool { return assert.ObjectsAreEqual(want, state(t, s)) }, 5*time.Second, 20*time.Millisecond,
		"a file deleted from a folder that stays is dropped, a vanished folder is kept as missing")

	writeWAV(t, filepath.Join(root, "C/c.wav"), tags("C1", "Cid", "Sea", "1"))
	require.Eventually(t, func() bool { return state(t, s)["C1"] == "" }, 5*time.Second, 20*time.Millisecond, "a folder that comes back is available again")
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
	}, 5*time.Second, 20*time.Millisecond)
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
	require.Eventually(t, func() bool { return state(t, s)["B1"] == "" && len(state(t, s)) == 2 }, 5*time.Second, 20*time.Millisecond)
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

func TestPolledFolderPicksUpAnAddedFileWithoutTheWatcher(t *testing.T) {
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	s, _ := newPolledLibrary(t, root)

	writeWAV(t, filepath.Join(root, "B/b.wav"), tags("B1", "Bo", "Bee", "1"))
	require.Eventually(t, func() bool { return assert.ObjectsAreEqual(map[string]string{"A1": "", "B1": ""}, state(t, s)) },
		5*time.Second, 20*time.Millisecond)
}

func TestPolledFolderDropsARemovedFileAndRereadsAChangedOne(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "A/a.wav"), filepath.Join(root, "A/b.wav")
	writeWAV(t, a, tags("A1", "Ann", "Ex", "1"))
	writeWAV(t, b, tags("A2", "Ann", "Ex", "2"))
	s, _ := newPolledLibrary(t, root)

	require.NoError(t, os.Remove(b))
	writeWAV(t, a, tags("A1 (live)", "Ann", "Ex", "1"))
	// A rewrite within the same mtime tick and size would look unchanged.
	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(a, later, later))
	require.Eventually(t, func() bool { return assert.ObjectsAreEqual(map[string]string{"A1 (live)": ""}, state(t, s)) },
		5*time.Second, 20*time.Millisecond)
}

func TestUnchangedPolledFolderWritesNothing(t *testing.T) {
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "A/a.wav"), tags("A1", "Ann", "Ex", "1"))
	s, store := newPolledLibrary(t, root)
	var changes atomic.Int32
	store.OnChange(func(string, *library.Delta) { changes.Add(1) })

	time.Sleep(10 * pollEvery)
	assert.Zero(t, changes.Load(), "a check that finds nothing new leaves the index alone")
	assert.Equal(t, map[string]string{"A1": ""}, state(t, s))
}

func TestOnlyALibraryWithAPolledFolderReportsIt(t *testing.T) {
	polled, _ := newPolledLibrary(t, t.TempDir())
	watched, _ := newLibrary(t, t.TempDir(), nil)
	code := func(s *Source) []string {
		var out []string
		for _, n := range s.Notices() {
			if n.Code != source.NoticeNoFFmpeg {
				out = append(out, n.Code)
			}
		}
		return out
	}
	assert.Equal(t, []string{source.NoticeFolderPolled}, code(polled))
	assert.Empty(t, code(watched))
}

func TestPolledRootReportsAFileThatFailsToReadOnlyOnce(t *testing.T) {
	root := t.TempDir()
	broken, kept, gone := filepath.Join(root, "broken.wav"), filepath.Join(root, "kept.wav"), filepath.Join(root, "gone.wav")
	require.NoError(t, os.WriteFile(broken, []byte("not audio"), 0o644))
	writeWAV(t, kept, tags("K", "Ann", "Ex", "1"))
	info, err := os.Stat(kept)
	require.NoError(t, err)
	stamps := map[string][2]int64{kept: {info.Size(), info.ModTime().UnixNano()}, gone: {1, 1}}

	changes, unread, err := diffRoot(context.Background(), root, true, stamps, nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{broken, gone}, changes)

	changes, _, err = diffRoot(context.Background(), root, true, stamps, unread)
	require.NoError(t, err)
	assert.Equal(t, []string{gone}, changes, "a file that stayed out of the index unchanged isn't offered again")

	later := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(broken, later, later))
	changes, _, err = diffRoot(context.Background(), root, true, stamps, unread)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{broken, gone}, changes, "once it changes it is tried again")
}

func TestPolledRootThatFailsToReadKeepsItsUnreadFiles(t *testing.T) {
	root := t.TempDir()
	broken, other := filepath.Join(root, "broken.wav"), filepath.Join(root+"2", "x.wav")
	unread := map[string][2]int64{broken: {9, 9}, other: {9, 9}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, left, err := diffRoot(ctx, root, true, nil, unread)
	require.Error(t, err)
	assert.Equal(t, map[string][2]int64{broken: {9, 9}}, left, "a failed check doesn't offer its broken files again next time")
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
