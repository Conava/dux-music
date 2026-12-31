package history

import (
	"context"
	"errors"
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

// statsServer lists its played tracks, or fails while down.
type statsServer struct {
	source.Source
	down atomic.Bool
}

func (f *statsServer) Library() source.Library { return source.Library{ID: "jf"} }
func (f *statsServer) PlayStats(context.Context) ([]source.Track, error) {
	if f.down.Load() {
		return nil, errors.New("down")
	}
	return []source.Track{{ID: "far", PlayCount: 2}}, nil
}

// pagedServer only estimates its total, too low, and fails past the first
// page while broken.
type pagedServer struct {
	source.Source
	broken atomic.Bool
}

func (f *pagedServer) Library() source.Library                             { return source.Library{ID: "nd"} }
func (f *pagedServer) RecentPlays(context.Context) ([]source.Track, error) { return nil, nil }
func (f *pagedServer) TrackPage(_ context.Context, q source.TrackQuery) (source.TrackPage, error) {
	all := []source.Track{{ID: "p1", PlayCount: 1}, {ID: "p2", PlayCount: 1}}
	if q.Offset > 0 && f.broken.Load() {
		return source.TrackPage{}, errors.New("broken")
	}
	page := source.Window(all, q.Offset, 1)
	return source.TrackPage{Tracks: page, Total: q.Offset + len(page), Estimated: true}, nil
}

type plainLib struct{ source.Source }

func (plainLib) Library() source.Library { return source.Library{ID: "plain"} }

// read asks for the top list, which starts what is due, and waits for it.
func read(t require.TestingT, s *Store) []string {
	_, err := s.Top(context.Background(), source.ItemTrack, 10, false)
	require.NoError(t, err)
	s.work.Wait()
	top, err := s.Top(context.Background(), source.ItemTrack, 10, false)
	require.NoError(t, err)
	var ids []string
	for _, c := range top {
		ids = append(ids, c.Track.ID)
	}
	return ids
}

func TestAServerIsCountedOnceAWholeReadOfItsCountsIsStored(t *testing.T) {
	ctx := context.Background()
	steps := testenv.NewSteps(t)
	pagePause = 0
	path := filepath.Join(t.TempDir(), "history.db")
	now := time.Unix(1_800_000_000, 0)
	jf, nd := &statsServer{}, &pagedServer{}
	var said []string
	var saidMu sync.Mutex
	open := func() *Store {
		s, err := Open(ctx, path)
		require.NoError(steps, err)
		s.now = func() time.Time { return now }
		s.Sources = func(context.Context) ([]source.Source, error) { return []source.Source{jf, nd, plainLib{}}, nil }
		// Each server's read announces from its own goroutine.
		s.Announce(func(_ string, data any) {
			saidMu.Lock()
			defer saidMu.Unlock()
			said = append(said, data.(map[string]any)["library"].(string))
		})
		return s
	}
	s := open()
	defer func() { s.Close() }()
	counted := func() map[string]bool {
		out := map[string]bool{}
		for _, lib := range []string{"jf", "nd", "plain", "gone"} {
			out[lib] = s.Counted(ctx, lib)
		}
		return out
	}

	steps.Step("only a source without counts is counted before any read")
	assert.Equal(steps, map[string]bool{"jf": false, "nd": false, "plain": true, "gone": false}, counted())

	steps.Step("a failed or half read does not count, though it has its time")
	jf.down.Store(true)
	nd.broken.Store(true)
	read(steps, s)
	assert.Equal(steps, map[string]bool{"jf": false, "nd": false, "plain": true, "gone": false}, counted())

	steps.Step("a whole read counts, past a total estimated too low")
	jf.down.Store(false)
	nd.broken.Store(false)
	now = now.Add(fullRetry)
	said = nil
	assert.ElementsMatch(steps, []string{"far", "p1", "p2"}, read(steps, s))
	assert.Equal(steps, map[string]bool{"jf": true, "nd": true, "plain": true, "gone": false}, counted())
	assert.Contains(steps, said, "jf")
	assert.Contains(steps, said, "nd")

	steps.Step("it is kept over a restart")
	require.NoError(steps, s.Close())
	s = open()
	assert.True(steps, s.Counted(ctx, "jf"))
	assert.True(steps, s.Counted(ctx, "nd"))

	steps.Step("another account starts uncounted")
	require.NoError(steps, s.ForgetServer(ctx, "jf"))
	assert.False(steps, s.Counted(ctx, "jf"))
	read(steps, s)
	assert.True(steps, s.Counted(ctx, "jf"))

	steps.Step("without the sources nothing is counted, and the top list says it is partial")
	s.Sources = func(context.Context) ([]source.Source, error) { return nil, errors.New("database is locked") }
	require.NoError(steps, s.Add(ctx, source.Track{Library: "l", ID: "near"}, now))
	assert.False(steps, s.Counted(ctx, "jf"))
	got, err := s.Top(ctx, source.ItemTrack, 10, false)
	assert.ErrorIs(steps, err, errNoServers)
	assert.Len(steps, got, 1)
	shown, err := s.shown(ctx, source.ItemTrack, 10, false)
	require.NoError(steps, err, "the window shows what there is")
	assert.Equal(steps, got, shown)
}

// A database from before the mark has its counts, and reads them whole again
// at once instead of after a day.
func TestAnOlderHistoryBecomesCounted(t *testing.T) {
	ctx := context.Background()
	pagePause = 0
	path := filepath.Join(t.TempDir(), "history.db")
	now := time.Unix(1_800_000_000, 0)
	old, err := library.OpenDB(ctx, path, migrations[:3])
	require.NoError(t, err)
	_, err = old.ExecContext(ctx, "INSERT INTO server_refresh VALUES ('nd', ?, ?)", now.Unix(), now.Unix())
	require.NoError(t, err)
	require.NoError(t, old.Close())

	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	s.now = func() time.Time { return now }
	s.Sources = func(context.Context) ([]source.Source, error) { return []source.Source{&pagedServer{}}, nil }
	assert.False(t, s.Counted(ctx, "nd"))
	read(t, s)
	assert.True(t, s.Counted(ctx, "nd"))
}

// Counts beyond what a read takes are kept, not taken for gone.
func TestAReadCutShortKeepsTheCountsBeyondIt(t *testing.T) {
	pagePause = 0
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	require.NoError(t, err)
	defer func() { require.NoError(t, s.Close()) }()
	src := &pagedServer{}
	require.NoError(t, s.readAll(t.Context(), "nd", src))

	old := maxServerTracks
	maxServerTracks = 1
	defer func() { maxServerTracks = old }()
	require.NoError(t, s.readAll(t.Context(), "nd", src))

	var n int
	require.NoError(t, s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM server_counts WHERE library = 'nd'").Scan(&n))
	assert.Equal(t, 2, n)
}
