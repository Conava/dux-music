package player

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

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestStateSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "player-state.json")
	p := New(Config{StatePath: path})
	p.queue.Replace(tracks("a", "b", "c"), 1, Origin{Kind: "playlist", ID: "p", Name: "Mix"})
	require.NoError(t, p.queue.SetRepeat(RepeatAll))
	p.pos, p.volume = 42.5, 60
	p.markDirty()
	saveNow(t, p)

	r := New(Config{StatePath: path})
	r.restore()
	st := r.status()
	assert.Equal(t, StateStopped, st.State)
	assert.Equal(t, "b", st.Track.ID)
	assert.Equal(t, 42.5, st.Position, "resume starts here")
	assert.Equal(t, 60.0, st.Volume)
	assert.Equal(t, RepeatAll, st.Repeat)
	assert.Equal(t, "Mix", r.queue.Origin().Name)
}

func TestUnreadableStateIsMovedAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "player-state.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"version":99,"queue":{}}`), 0o600))
	p := New(Config{StatePath: path})
	p.restore()
	assert.Equal(t, 0, p.queue.Len())
	_, err := os.Stat(path + ".unreadable")
	assert.NoError(t, err, "a newer state file is kept, not overwritten")
}

func TestContinueOffSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "player-state.json")
	opts := DefaultOptions()
	opts.AutoContinue = ContinueSimilar
	cont := func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, error) {
		return nil, nil
	}
	p := New(Config{StatePath: path, Options: opts, Continue: cont})
	p.queue.Replace(tracks("a"), 0, Origin{})
	p.contMode = ContinueOff
	p.markDirty()
	saveNow(t, p)

	r := New(Config{StatePath: path, Options: opts, Continue: cont})
	r.restore()
	assert.False(t, r.status().Continuing)

	// A state saved before the override existed follows the setting.
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"queue":{}}`), 0o600))
	old := New(Config{StatePath: path, Options: opts, Continue: cont})
	old.restore()
	assert.Equal(t, "", old.contMode)
}

type countingResolver struct {
	pathResolver
	n atomic.Int32
}

func (r *countingResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	r.n.Add(1)
	return r.pathResolver.Stream(ctx, ref)
}

// A staged queue is shown and saved but loads nothing: no stream is looked up
// until Play.
func TestStagedQueueResolvesNoStream(t *testing.T) {
	res := &countingResolver{pathResolver: pathResolver{"a": "/x/a.wav", "b": "/x/b.wav"}}
	p := New(Config{Socket: filepath.Join(t.TempDir(), "mpv.sock"), Resolver: res})
	useStalling(p, 0)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.True(t, st.Fresh)

	require.NoError(t, p.StageShuffled(ctx, tracks("a", "b"), Origin{Kind: "tracks"}))
	st, err = p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StateStopped, st.State)
	require.NotNil(t, st.Track)
	assert.False(t, st.Fresh)
	assert.Zero(t, res.n.Load(), "nothing resolved a stream")
}

// Fresh tells a queue that never existed from one that was emptied, across a
// restart; a state file from before the flag existed counts as started.
func TestFreshSurvivesAnEmptiedQueue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "player-state.json")
	p := New(Config{StatePath: path})
	p.volume = 50
	p.markDirty()
	saveNow(t, p)
	r := New(Config{StatePath: path})
	r.restore()
	assert.True(t, r.status().Fresh, "a volume change is no queue")

	r.queue.Replace(tracks("a"), 0, Origin{})
	assert.False(t, r.status().Fresh)
	r.queue.Clear()
	assert.False(t, r.status().Fresh)
	r.markDirty()
	saveNow(t, r)
	again := New(Config{StatePath: path})
	again.restore()
	assert.False(t, again.status().Fresh, "an emptied queue stays emptied after a restart")

	legacy := filepath.Join(dir, "legacy.json")
	require.NoError(t, os.WriteFile(legacy, []byte(`{"version":1,"queue":{},"volume":50}`), 0o600))
	old := New(Config{StatePath: legacy})
	old.restore()
	assert.False(t, old.status().Fresh)
}

// saveNow writes the state of a player whose loop doesn't run.
func saveNow(t *testing.T, p *Player) {
	t.Helper()
	p.dirty = true
	p.save()
	require.NoError(t, writeState(p.cfg.StatePath, <-p.saves))
}

// Writing the state syncs to disk, which can take long: the player goes on
// meanwhile, and a clean quit still saves what came last.
func TestASlowStateWriteHoldsUpNothing(t *testing.T) {
	write := writeState
	t.Cleanup(func() { writeState = write })
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	writeState = func(path string, st savedState) error {
		once.Do(func() {
			close(entered)
			<-release
		})
		return write(path, st)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), StatePath: path})
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx)
	}()
	t.Cleanup(func() { cancel(); <-done })
	require.NoError(t, p.SetRemote(ctx, &fakeRemote{}, false))
	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
	saveSoon := func() {
		go func() {
			_ = p.do(ctx, func(context.Context) error { p.dirty = true; p.save(); return nil })
		}()
	}
	saveSoon()
	<-entered

	answered := make(chan error, 1)
	go func() { answered <- p.Enqueue(ctx, tracks("b", "c"), false) }()
	select {
	case err := <-answered:
		require.NoError(t, err)
	case <-time.After(testenv.Wait):
		close(release)
		t.Fatal("the command waited for the disk")
	}

	cancel()
	close(release)
	<-done
	saved, err := loadState(path)
	require.NoError(t, err)
	assert.Len(t, saved.Queue.Items, 3, "the queue as it was at quit")
}
