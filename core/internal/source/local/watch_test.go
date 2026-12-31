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

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

// A change on disk reaches the index, whether the folder sends file events or
// is checked now and then.
func TestAFolderIsFollowed(t *testing.T) {
	for _, polled := range []bool{false, true} {
		name := map[bool]string{false: "watched", true: "polled"}[polled]
		t.Run(name, func(t *testing.T) {
			st := testenv.NewSteps(t)
			ctx := context.Background()
			root := t.TempDir()
			a, b, c := filepath.Join(root, "A/a.wav"), filepath.Join(root, "A/b.wav"), filepath.Join(root, "A/c.wav")
			writeWAV(t, a, tags("A1", "Ann", "Ex", "1"))
			writeWAV(t, b, tags("A2", "Ann", "Ex", "2"))
			writeWAV(t, filepath.Join(root, "C/c.wav"), tags("C1", "Cid", "Sea", "1"))
			var s *Source
			var store *library.Store
			if polled {
				s, store = newPolledLibrary(t, root)
			} else {
				s, store = newLibrary(t, root, nil)
				_, err := s.Scan(ctx, nil)
				require.NoError(t, err)
				<-s.watching
			}
			deltas := make(chan *library.Delta, 100)
			var changes atomic.Int32
			store.OnChange(func(_ string, d *library.Delta) {
				changes.Add(1)
				deltas <- d
			})
			eventually := func(want map[string]string) {
				require.Eventually(st, func() bool { return assert.ObjectsAreEqual(want, state(st.T, s)) }, testenv.Wait, 20*time.Millisecond)
			}
			codes := func() []string {
				var out []string
				for _, n := range s.Notices() {
					if n.Code != source.NoticeNoFFmpeg {
						out = append(out, n.Code)
					}
				}
				return out
			}
			if polled {
				st.Step("a check that finds nothing new leaves the index alone")
				assert.Equal(st, []string{source.NoticeFolderPolled}, codes())
				time.Sleep(10 * pollEvery)
				assert.Zero(st, changes.Load())
			} else {
				assert.Empty(st, codes())
			}

			st.Step("added, changed and removed files are reported")
			// Moved in whole: a look at a file between its write and its new time
			// would report it twice.
			fresh := t.TempDir()
			newA, newC := filepath.Join(fresh, "a.wav"), filepath.Join(fresh, "c.wav")
			writeWAV(st.T, newC, tags("A3", "Ann", "Ex", "3"))
			writeWAV(st.T, newA, tags("A1 (live)", "Ann", "Ex", "1"))
			// A rewrite within the same mtime tick and size would look unchanged.
			later := time.Now().Add(time.Minute)
			require.NoError(st, os.Chtimes(newA, later, later))
			require.NoError(st, os.Rename(newC, c))
			require.NoError(st, os.Rename(newA, a))
			require.NoError(st, os.Remove(b))
			got := library.Delta{}
			require.Eventually(st, func() bool {
				select {
				case d := <-deltas:
					if !assert.NotNil(st, d) {
						return false
					}
					got.Added = append(got.Added, d.Added...)
					got.Changed = append(got.Changed, d.Changed...)
					got.Removed = append(got.Removed, d.Removed...)
				default:
				}
				return len(got.Added) == 1 && len(got.Changed) == 1 && len(got.Removed) == 1
			}, testenv.Wait, 20*time.Millisecond)
			assert.Equal(st, library.Delta{Added: []string{hashID(c)}, Changed: []string{hashID(a)}, Removed: []string{hashID(b)}}, got)

			st.Step("a vanished folder is kept as missing")
			require.NoError(st, os.RemoveAll(filepath.Join(root, "C")))
			eventually(map[string]string{"A1 (live)": "", "A3": "", "C1": library.TrackMissing.Message})

			st.Step("a folder that comes back is available again")
			writeWAV(st.T, filepath.Join(root, "C/c.wav"), tags("C1", "Cid", "Sea", "1"))
			eventually(map[string]string{"A1 (live)": "", "A3": "", "C1": ""})

			st.Step("a library folder that goes and comes back")
			away := root + ".away"
			require.NoError(st, os.Rename(root, away))
			gone := library.TrackMissing.Message
			eventually(map[string]string{"A1 (live)": gone, "A3": gone, "C1": gone})
			require.Eventually(st, func() bool { return s.Unavailable().Code == library.CodeFolderMissing }, testenv.Wait, 20*time.Millisecond)
			require.NoError(st, os.Rename(away, root))
			if !polled {
				// Only a mount change or another event makes the watcher look.
				_, err := s.Scan(ctx, nil)
				require.NoError(st, err)
			}
			eventually(map[string]string{"A1 (live)": "", "A3": "", "C1": ""})
		})
	}
	t.Run("subfolders off", func(t *testing.T) {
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
	})
}

// Whatever a scan can't get at stays in the index.
func TestAScanKeepsWhatItCantRead(t *testing.T) {
	testenv.NeedsPermissions(t)
	st := testenv.NewSteps(t)
	ctx := context.Background()
	base := t.TempDir()
	root, drive := filepath.Join(base, "music"), filepath.Join(base, "drive")
	a, b := filepath.Join(root, "A/a.wav"), filepath.Join(root, "B/b.wav")
	writeWAV(t, a, tags("A1", "Ann", "Ex", "1"))
	writeWAV(t, b, tags("B1", "Bea", "Bee", "1"))
	writeWAV(t, filepath.Join(drive, "D/d.wav"), tags("D1", "Dee", "Dry", "1"))
	store := newStore(t)
	s := releaseLibrary(t, store, root, drive)
	gone := library.TrackMissing.Message
	scan := func() source.ScanStats {
		stats, err := s.Scan(ctx, nil)
		require.NoError(st, err)
		return stats
	}

	st.Step("a file that can't be read keeps its row and is read again")
	later := time.Now().Add(time.Hour)
	require.NoError(st, os.Chtimes(a, later, later))
	require.NoError(st, os.Chmod(a, 0))
	stats := scan()
	assert.Equal(st, 1, stats.Failed)
	assert.Zero(st, stats.Removed)
	assert.Equal(st, map[string]string{"A1": "", "B1": "", "D1": ""}, state(st.T, s))
	require.NoError(st, os.Chmod(a, 0o644))
	assert.Equal(st, 1, scan().Updated)

	st.Step("an unreadable subfolder")
	folder := filepath.Join(root, "A")
	require.NoError(st, os.Chmod(folder, 0))
	st.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
	assert.Zero(st, scan().Removed)
	assert.Equal(st, map[string]string{"A1": gone, "B1": "", "D1": ""}, state(st.T, s))
	require.NoError(st, os.Chmod(folder, 0o755))

	st.Step("one gone folder of several is a notice naming it")
	require.NoError(st, os.Rename(drive, drive+".away"))
	assert.Zero(st, scan().Removed)
	assert.Equal(st, map[string]string{"A1": "", "B1": "", "D1": gone}, state(st.T, s))
	s.checkRoots(ctx)
	assert.Contains(st, s.Notices(), source.Notice{Code: source.NoticeFolderMissing, Message: folderMissing(drive).Message, Detail: drive})
	assert.Empty(st, s.Unavailable())

	st.Step("an emptied folder, as an unmounted drive leaves it")
	require.NoError(st, os.RemoveAll(filepath.Join(root, "A")))
	require.NoError(st, os.RemoveAll(filepath.Join(root, "B")))
	assert.Zero(st, scan().Removed)
	assert.Equal(st, map[string]string{"A1": gone, "B1": gone, "D1": gone}, state(st.T, s))
	s.checkRoots(ctx)
	assert.Equal(st, library.CodeFoldersMissing, s.Unavailable().Code, "no folder of the library is left")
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
