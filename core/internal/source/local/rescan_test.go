package local

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

// countedSource counts the scans that reach the source. Its hook may hold a
// scan or fail it, by the number of the call (the first is the library's own).
type countedSource struct {
	*Source
	c *scanCount
}

type scanCount struct {
	mu    sync.Mutex
	n     int
	hooks map[int]func() error
	// builds counts the sources built; a hook runs before its build.
	builds     int
	buildHooks map[int]func()
}

func (c *scanCount) get() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func (s countedSource) Scan(ctx context.Context, progress func(done, total int)) (source.ScanStats, error) {
	s.c.mu.Lock()
	s.c.n++
	hook := s.c.hooks[s.c.n]
	s.c.mu.Unlock()
	if hook != nil {
		if err := hook(); err != nil {
			return source.ScanStats{}, err
		}
	}
	return s.Source.Scan(ctx, progress)
}

type rescanEnv struct {
	m     *library.Manager
	store *library.Store
	lib   source.Library
	root  string
	other string
	scans *scanCount
	runs  chan struct{}
}

// newRescanEnv indexes a library of two files, one in a subfolder, plus a
// second folder with one file. The scans the manager asks for itself go
// through a hook that signals runs.
func newRescanEnv(t *testing.T, deep bool, hooks map[int]func() error) *rescanEnv {
	t.Helper()
	ctx := context.Background()
	e := &rescanEnv{root: t.TempDir(), other: t.TempDir(), scans: &scanCount{hooks: hooks}, runs: make(chan struct{}, 16)}
	writeWAV(t, filepath.Join(e.root, "top.wav"), tags("Top", "Ann", "Ex", "1"))
	writeWAV(t, filepath.Join(e.root, "Deep/low.wav"), tags("Low", "Ann", "Deep", "1"))
	writeWAV(t, filepath.Join(e.other, "more.wav"), tags("More", "Bob", "Other", "1"))
	var err error
	e.store, err = library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { e.store.Close() })
	factory := Factory(e.store)
	counted := func(lib source.Library, env source.Env) (source.Source, error) {
		e.scans.mu.Lock()
		e.scans.builds++
		hook := e.scans.buildHooks[e.scans.builds]
		e.scans.mu.Unlock()
		if hook != nil {
			hook()
		}
		s, err := factory(lib, env)
		if err != nil {
			return nil, err
		}
		return countedSource{s.(*Source), e.scans}, nil
	}
	e.m = library.NewManager(e.store, source.Registry{Kind: counted}, source.Env{CacheDir: t.TempDir()})
	t.Cleanup(e.m.Close)
	e.m.SetRescan(func(id string) {
		_, _ = e.m.Scan(ctx, id, nil)
		e.runs <- struct{}{}
	})
	e.lib, err = e.m.Add(ctx, Kind, "M", map[string]any{"folders": []any{e.root}, "subfolders": deep}, nil)
	require.NoError(t, err)
	// Held calls count from the first scan after this one.
	_, err = e.m.Scan(ctx, e.lib.ID, nil)
	require.NoError(t, err)
	return e
}

func (e *rescanEnv) tracks(t *testing.T) int {
	t.Helper()
	p, err := e.store.TrackPage(context.Background(), e.lib.ID, source.TrackQuery{Limit: 10})
	require.NoError(t, err)
	return p.Total
}

// settle waits for the scans the manager started, then for the work that
// could still start another: Close returns once every spawned scan ran.
func (e *rescanEnv) settle(t *testing.T, runs int) {
	t.Helper()
	for range runs {
		select {
		case <-e.runs:
		case <-time.After(30 * time.Second):
			t.Fatal("the manager didn't rescan")
		}
	}
	e.m.Close()
}

// A changed folder list or subfolders switch ends up in the index without a
// rescan request: a scan that was running read the old config, and a library
// that was off has no scan to ask for.
func TestIndexFollowsConfigChange(t *testing.T) {
	ctx := context.Background()
	subOff := map[string]any{"subfolders": false}
	subOn := map[string]any{"subfolders": true}
	addFolder := func(e *rescanEnv) map[string]any {
		return map[string]any{"folders": []any{e.root, e.other}}
	}
	tests := []struct {
		name   string
		deep   bool
		during bool // the change arrives while a scan runs; else while the library is off
		change func(*rescanEnv) map[string]any
		want   int
	}{
		{"subfolders off during a scan", true, true, func(*rescanEnv) map[string]any { return subOff }, 1},
		{"subfolders on during a scan", false, true, func(*rescanEnv) map[string]any { return subOn }, 2},
		{"folder added during a scan", true, true, addFolder, 3},
		{"subfolders off while the library is off", true, false, func(*rescanEnv) map[string]any { return subOff }, 1},
		{"subfolders on while the library is off", false, false, func(*rescanEnv) map[string]any { return subOn }, 2},
		{"folder added while the library is off", true, false, addFolder, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			hooks := map[int]func() error{}
			if tc.during {
				hooks[2] = func() error { close(entered); <-release; return nil }
			}
			e := newRescanEnv(t, tc.deep, hooks)
			if tc.during {
				done := make(chan error, 1)
				go func() { _, err := e.m.Scan(ctx, e.lib.ID, nil); done <- err }()
				<-entered
				_, err := e.m.Update(ctx, e.lib.ID, "", tc.change(e), nil)
				require.NoError(t, err)
				close(release)
				require.NoError(t, <-done)
				e.settle(t, 1)
				require.Equal(t, 3, e.scans.get(), "the setup scan, the held one and exactly one more")
			} else {
				require.NoError(t, e.m.SetEnabled(ctx, e.lib.ID, false))
				_, err := e.m.Update(ctx, e.lib.ID, "", tc.change(e), nil)
				require.NoError(t, err)
				require.Equal(t, 1, e.scans.get(), "a library that is off isn't scanned")
				require.NoError(t, e.m.SetEnabled(ctx, e.lib.ID, true))
				e.settle(t, 1)
				require.Equal(t, 2, e.scans.get(), "the setup scan and exactly one more")
			}
			require.Equal(t, tc.want, e.tracks(t))
			_, last, err := e.store.CatalogState(ctx, e.lib.ID)
			require.NoError(t, err)
			require.NotZero(t, last, "the library counts as scanned again")
		})
	}
}

// A second change that comes in while the rescan of the first runs, and that
// rescan fails, is still followed by one scan; a failure alone isn't.
func TestChangeDuringFailedRescanStillScans(t *testing.T) {
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	e := newRescanEnv(t, true, map[int]func() error{
		2: func() error { close(entered); <-release; return errors.New("disk error") },
	})
	_, err := e.m.Update(ctx, e.lib.ID, "", map[string]any{"subfolders": false}, nil)
	require.NoError(t, err)
	<-entered
	_, err = e.m.Update(ctx, e.lib.ID, "", map[string]any{"subfolders": true}, nil)
	require.NoError(t, err)
	_, err = e.m.Update(ctx, e.lib.ID, "", map[string]any{"subfolders": false}, nil)
	require.NoError(t, err)
	close(release)
	e.settle(t, 2)
	require.Equal(t, 3, e.scans.get(), "the setup scan, the failed one and exactly one more")
	require.Equal(t, 1, e.tracks(t))
}

func TestFailedRescanDoesNotLoop(t *testing.T) {
	ctx := context.Background()
	e := newRescanEnv(t, true, map[int]func() error{2: func() error { return errors.New("disk error") }})
	_, err := e.m.Update(ctx, e.lib.ID, "", map[string]any{"subfolders": false}, nil)
	require.NoError(t, err)
	e.settle(t, 1)
	require.Equal(t, 2, e.scans.get())
	_, last, err := e.store.CatalogState(ctx, e.lib.ID)
	require.NoError(t, err)
	require.Zero(t, last, "the next start scans it again")
}

// A change on an idle library is scanned once; a rename scans nothing.
func TestConfigChangeScansOnce(t *testing.T) {
	ctx := context.Background()
	e := newRescanEnv(t, true, nil)
	_, err := e.m.Update(ctx, e.lib.ID, "", map[string]any{"subfolders": false}, nil)
	require.NoError(t, err)
	e.settle(t, 1)
	require.Equal(t, 2, e.scans.get())
	require.Equal(t, 1, e.tracks(t))
}

func TestRenameScansNothing(t *testing.T) {
	ctx := context.Background()
	e := newRescanEnv(t, true, nil)
	_, err := e.m.Update(ctx, e.lib.ID, "Renamed", nil, nil)
	require.NoError(t, err)
	e.settle(t, 0)
	require.Equal(t, 1, e.scans.get())
}

// A change the index doesn't follow yet is stored: after a restart the startup
// scan finds the library, and a finished scan clears the mark.
func TestConfigChangeSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	e := newRescanEnv(t, true, nil)
	require.NoError(t, e.m.SetEnabled(ctx, e.lib.ID, false))
	_, err := e.m.Update(ctx, e.lib.ID, "", map[string]any{"subfolders": false}, nil)
	require.NoError(t, err)
	e.m.Close()

	require.NoError(t, e.store.SetEnabled(ctx, e.lib.ID, true))
	m := library.NewManager(e.store, source.Registry{Kind: Factory(e.store)}, source.Env{CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	unscanned, err := e.store.Unscanned(ctx)
	require.NoError(t, err)
	require.Contains(t, unscanned, e.lib.ID)
	require.True(t, m.IndexOutdated(ctx, e.lib.ID))

	_, err = m.Scan(ctx, e.lib.ID, nil)
	require.NoError(t, err)
	require.Equal(t, 1, e.tracks(t))
	require.False(t, m.IndexOutdated(ctx, e.lib.ID))
}

// A scan that ends while Update sits between resetting the last scan and
// building the new source must not mark the library scanned: a failed or
// interrupted follow-up would then not be repeated at the next start.
func TestScanEndingInsideUpdateKeepsTheReset(t *testing.T) {
	ctx := context.Background()
	scanIn, scanRelease := make(chan struct{}), make(chan struct{})
	buildIn, buildRelease := make(chan struct{}), make(chan struct{})
	e := newRescanEnv(t, true, map[int]func() error{2: func() error { close(scanIn); <-scanRelease; return nil }})
	// Add built three times; Update probes (4th), then rebuilds (5th).
	e.scans.mu.Lock()
	e.scans.buildHooks = map[int]func(){5: func() { close(buildIn); <-buildRelease }}
	e.scans.mu.Unlock()

	// The scans the manager asks for would run on the old source here and
	// mark the library scanned themselves.
	e.m.SetRescan(func(string) {})
	scanDone := make(chan error, 1)
	go func() { _, err := e.m.Scan(ctx, e.lib.ID, nil); scanDone <- err }()
	<-scanIn
	updated := make(chan error, 1)
	go func() {
		_, err := e.m.Update(ctx, e.lib.ID, "", map[string]any{"subfolders": false}, nil)
		updated <- err
	}()
	<-buildIn
	close(scanRelease)
	require.NoError(t, <-scanDone)
	_, last, err := e.store.CatalogState(ctx, e.lib.ID)
	require.NoError(t, err)
	require.Zero(t, last, "the scan that ended in the middle of the update left the reset alone")
	close(buildRelease)
	require.NoError(t, <-updated)
	e.m.Close()
}
