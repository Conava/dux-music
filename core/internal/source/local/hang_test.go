package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A check of a network folder can hang for good. Removing the folder has to
// give a library that works.
func TestAHungFolderCanBeRemoved(t *testing.T) {
	for name, trigger := range map[string]func(t *testing.T, old *Source, a string) <-chan error{
		"a scan hangs": func(_ *testing.T, old *Source, _ string) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, err := old.Scan(context.Background(), nil)
				done <- err
			}()
			return done
		},
		"the watcher hangs": func(t *testing.T, _ *Source, a string) <-chan error {
			writeWAV(t, filepath.Join(a, "new.wav"), tags("New", "Ann", "Ex", "2"))
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			a, share := t.TempDir(), t.TempDir()
			writeWAV(t, filepath.Join(a, "a.wav"), tags("A1", "Ann", "Ex", "1"))
			writeWAV(t, filepath.Join(share, "n.wav"), tags("N1", "Net", "Far", "1"))
			store := newStore(t)
			lib := source.Library{ID: "lib1", Kind: Kind, Name: "Music", Enabled: true,
				Config: map[string]any{"folders": []any{share, a}}}
			require.NoError(t, store.AddLibrary(ctx, lib))
			factory := Factory(store)
			build := func() *Source {
				src, err := factory(lib, source.Env{CacheDir: t.TempDir()})
				require.NoError(t, err)
				t.Cleanup(func() { src.Close() })
				return src.(*Source)
			}

			var hang atomic.Bool
			hung, release := make(chan struct{}, 8), make(chan struct{})
			t.Cleanup(func() { close(release) })
			old := build()
			old.open = func(dir string) (*os.File, error) {
				if dir == share && hang.Load() {
					hung <- struct{}{}
					<-release
				}
				return os.Open(dir)
			}
			old.Start()
			<-old.watching
			_, err := old.Scan(ctx, nil)
			require.NoError(s, err)

			s.Step("the folder stops answering")
			hang.Store(true)
			done := trigger(t, old, a)
			select {
			case <-hung:
			case <-time.After(testenv.Wait):
				s.Fatal("the folder was never checked")
			}

			s.Step("the library is rebuilt without it")
			lib.Config = map[string]any{"folders": []any{a}}
			rebuilt := build()
			rebuilt.Start()
			began := time.Now()
			require.NoError(s, old.Close())
			assert.Less(s, time.Since(began), closeWait, "closing waited for the hung folder")

			s.Step("the rebuilt library scans")
			bounded, cancel := context.WithTimeout(ctx, testenv.Wait)
			defer cancel()
			_, err = rebuilt.Scan(bounded, nil)
			require.NoError(s, err)
			if done != nil {
				s.Step("the old scan ends")
				select {
				case err := <-done:
					assert.Error(s, err)
				case <-time.After(testenv.Wait):
					s.Fatal("still scanning")
				}
			}
		})
	}
}

// Renaming a library rebuilds it too: a scan that gets on finishes.
func TestAScanOutlivesItsClosedSource(t *testing.T) {
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "a.wav"), tags("A1", "Ann", "Ex", "1"))
	s, _ := newLibrary(t, root, nil)
	stats, err := s.Scan(context.Background(), func(int, int) { assert.NoError(t, s.Close()) })
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Updated)
	assert.Equal(t, map[string]string{"A1": ""}, state(t, s))
}

type noSecrets struct{}

func (noSecrets) Get(string, string) (string, error) { return "", nil }
func (noSecrets) Set(string, string, string) error   { return nil }
func (noSecrets) Delete(string) error                { return nil }

// A share that already hangs when the daemon starts.
func TestAHungFolderDoesNotHoldUpTheDaemon(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx, cancel := context.WithTimeout(context.Background(), testenv.Wait)
	t.Cleanup(cancel)
	a, b, share, other := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	writeWAV(t, filepath.Join(a, "a.wav"), tags("A1", "Ann", "Ex", "1"))
	writeWAV(t, filepath.Join(b, "b.wav"), tags("B1", "Bea", "Bee", "1"))
	writeWAV(t, filepath.Join(share, "n.wav"), tags("N1", "Net", "Far", "1"))
	store := newStore(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var hang atomic.Bool
	factory := Factory(store)
	registry := source.Registry{Kind: func(lib source.Library, env source.Env) (source.Source, error) {
		src, err := factory(lib, env)
		if err == nil {
			src.(*Source).open = func(dir string) (*os.File, error) {
				if hang.Load() && (dir == share || dir == other) {
					<-release
				}
				return os.Open(dir)
			}
		}
		return src, err
	}}
	for id, folders := range map[string][]any{"mixed": {share, a}, "good": {b}, "only": {other}} {
		require.NoError(t, store.AddLibrary(ctx, source.Library{ID: id, Kind: Kind, Name: id, Enabled: true,
			Config: map[string]any{"folders": folders}}))
	}
	start := func() *library.Manager {
		m := library.NewManager(store, registry, source.Env{CacheDir: t.TempDir(), Secrets: noSecrets{}})
		t.Cleanup(m.Close)
		require.NoError(t, m.Load(ctx))
		return m
	}
	titles := func(m *library.Manager, id string) map[string]string {
		src, err := m.Get(id)
		require.NoError(s, err)
		return state(t, src.(*Source))
	}

	s.Step("the libraries are indexed while every folder answers")
	before := start()
	for _, id := range []string{"mixed", "good"} {
		_, err := before.Scan(ctx, id, nil)
		require.NoError(s, err)
	}
	before.Close()

	s.Step("the daemon starts while a share hangs")
	hang.Store(true)
	began := time.Now()
	m := start()
	assert.Equal(s, map[string]string{"B1": ""}, titles(m, "good"))
	assert.Equal(s, map[string]string{"A1": "", "N1": ""}, titles(m, "mixed"), "an unanswered folder's tracks were touched")
	assert.Less(s, time.Since(began), 5*time.Second, "the build waited for the share")

	s.Step("the other libraries and folders work")
	_, err := m.Scan(ctx, "good", nil)
	require.NoError(s, err)
	writeWAV(t, filepath.Join(a, "new.wav"), tags("A2", "Ann", "Ex", "2"))
	require.Eventually(s, func() bool { _, ok := titles(m, "mixed")["A2"]; return ok }, testenv.Wait, 20*time.Millisecond,
		"the folder beside the share isn't watched")
	assert.Equal(s, "", titles(m, "mixed")["N1"])

	s.Step("a library is removed while its share hangs")
	require.NoError(s, m.Remove(ctx, "only"))

	s.Step("the library is updated without the share")
	_, err = m.Update(ctx, "mixed", "", map[string]any{"folders": []any{a}}, nil)
	require.NoError(s, err)
	// The update starts a scan of its own.
	require.Eventually(s, func() bool {
		_, err := m.Scan(ctx, "mixed", nil)
		return !errors.Is(err, library.ErrScanning)
	}, testenv.Wait, 20*time.Millisecond, "still scanning")
	assert.Equal(s, map[string]string{"A1": "", "A2": ""}, titles(m, "mixed"))

	s.Step("then removed")
	require.NoError(s, m.Remove(ctx, "mixed"))
	require.NoError(s, ctx.Err())
}

func TestAFolderThatAnswersLateIsPickedUp(t *testing.T) {
	for name, tt := range map[string]struct {
		answer error
		want   map[string]string
	}{
		"it is gone":     {os.ErrNotExist, map[string]string{"N1": library.TrackMissing.Message}},
		"with its files": {nil, map[string]string{"N1": "", "N2": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			share := t.TempDir()
			writeWAV(t, filepath.Join(share, "n.wav"), tags("N1", "Net", "Far", "1"))
			first, store := newLibrary(t, share, nil)
			_, err := first.Scan(ctx, nil)
			require.NoError(t, err)
			require.NoError(t, first.Close())
			src, err := Factory(store)(first.lib, source.Env{CacheDir: t.TempDir()})
			require.NoError(t, err)
			t.Cleanup(func() { src.Close() })
			late := src.(*Source)
			release := make(chan struct{})
			var answered atomic.Bool
			late.open = func(dir string) (*os.File, error) {
				if !answered.Load() {
					<-release
					answered.Store(true)
					if tt.answer != nil {
						return nil, tt.answer
					}
				}
				return os.Open(dir)
			}

			s.Step("the library starts without the answer")
			late.Start()
			assert.Equal(s, map[string]string{"N1": ""}, state(t, late))
			assert.Empty(s, late.Unavailable())

			s.Step("the folder answers")
			writeWAV(t, filepath.Join(share, "m.wav"), tags("N2", "Net", "Far", "2"))
			close(release)
			require.Eventually(s, func() bool {
				return assert.ObjectsAreEqual(tt.want, state(t, late)) && (tt.answer != nil) == (late.Unavailable() != library.Reason{})
			}, testenv.Wait, 20*time.Millisecond)
		})
	}
}

// Every library writes to one database, so a file on a hung share must not be
// read inside a write transaction.
func TestAHungFileDoesNotHoldUpOtherLibraries(t *testing.T) {
	for name, byWatcher := range map[string]bool{"a scan hangs": false, "the watcher hangs": true} {
		t.Run(name, func(t *testing.T) {
			s := testenv.NewSteps(t)
			ctx := context.Background()
			share, other, staged := t.TempDir(), t.TempDir(), t.TempDir()
			// Read in this order: the first is written before the second hangs.
			writeWAV(t, filepath.Join(staged, "New/1.wav"), tags("N1", "Net", "Far", "1"))
			writeWAV(t, filepath.Join(staged, "New/2.wav"), tags("N2", "Net", "Far", "2"))
			writeWAV(t, filepath.Join(other, "o.wav"), tags("O1", "Ann", "Ex", "1"))
			store := newStore(t)
			factory := Factory(store)
			build := func(id, root string) *Source {
				lib := source.Library{ID: id, Kind: Kind, Name: id, Enabled: true, Config: map[string]any{"folders": []any{root}}}
				require.NoError(t, store.AddLibrary(ctx, lib))
				src, err := factory(lib, source.Env{CacheDir: t.TempDir()})
				require.NoError(t, err)
				t.Cleanup(func() { src.Close() })
				return src.(*Source)
			}
			hung, release := make(chan struct{}, 1), make(chan struct{})
			t.Cleanup(func() { close(release) })
			net := build("net", share)
			net.read = func(path string) (library.IndexedTrack, error) {
				switch filepath.Base(path) {
				case "1.wav": // long enough for the scan to write it before the next file
					time.Sleep(2 * writeEvery)
				case "2.wav":
					hung <- struct{}{}
					<-release
				}
				return readTrack(path)
			}
			writeWAV(t, filepath.Join(share, "old.wav"), tags("N0", "Net", "Far", "3"))
			net.Start()
			<-net.watching
			_, err := net.Scan(ctx, nil)
			require.NoError(t, err)

			s.Step("a file stops answering")
			require.NoError(s, os.Rename(filepath.Join(staged, "New"), filepath.Join(share, "New")))
			if !byWatcher {
				go func() { _, _ = net.Scan(ctx, nil) }()
			}
			select {
			case <-hung:
			case <-time.After(testenv.Wait):
				s.Fatal("the file was never read")
			}

			s.Step("another library is written")
			local := build("local", other)
			local.Start()
			bounded, cancel := context.WithTimeout(ctx, testenv.Wait)
			defer cancel()
			_, err = local.Scan(bounded, nil)
			require.NoError(s, err)
			assert.Equal(s, map[string]string{"O1": ""}, state(t, local))

			s.Step("the next scan repairs what the stopped one left")
			require.NoError(s, net.Close())
			again, err := factory(net.lib, source.Env{CacheDir: t.TempDir()})
			require.NoError(s, err)
			t.Cleanup(func() { again.Close() })
			assert.Equal(s, map[string]string{"N0": "", "N1": ""}, state(t, again.(*Source)), "the stopped scan removed or lost a track")
			_, err = again.(*Source).Scan(bounded, nil)
			require.NoError(s, err)
			assert.Equal(s, map[string]string{"N0": "", "N1": "", "N2": ""}, state(t, again.(*Source)))
		})
	}
}
