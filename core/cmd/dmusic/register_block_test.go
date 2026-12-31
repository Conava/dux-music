package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/recommend"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// account is a server with hearts and dislikes that can be out of reach.
type account struct {
	*shelfSource
	mu      sync.Mutex
	offline bool
	refuse  bool
	// noUnlike refuses only the removal of a like.
	noUnlike bool
	// failNext refuses the next request only.
	failNext bool
	// limited answers every request with a 429.
	limited bool
	// loseNext takes the next request and loses the answer; lateNext delays it.
	loseNext, lateNext bool
	// held, when set, keeps the next request on its way until it is closed.
	held, holding chan struct{}
	told          []string
	// What the account holds, and the dislikes the app ever set in it.
	liked, disliked, ever map[string]bool
	// before are dislikes made on the service, which the app has read.
	before map[string]bool
	// foreign are takebacks of dislikes the app never set.
	foreign []string
}

func (a *account) Ping(context.Context) (source.ServerInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.offline {
		return source.ServerInfo{}, source.ErrNoConnection
	}
	return source.ServerInfo{}, nil
}

// tell records a request the account takes. Like YouTube Music, it holds a
// like or a dislike, and removing either leaves neither.
func (a *account) tell(what string, id string, on bool) error {
	a.mu.Lock()
	held, holding := a.held, a.holding
	a.held, a.holding = nil, nil
	late := a.lateNext
	a.lateNext = false
	a.mu.Unlock()
	if late {
		time.Sleep(3 * time.Millisecond)
	}
	if held != nil {
		close(holding)
		<-held
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.offline:
		return source.ErrNoConnection
	case a.limited:
		return source.ErrRateLimited
	case a.refuse || a.failNext || a.noUnlike && what == "like" && !on:
		a.failNext = false
		return fmt.Errorf("refused")
	}
	a.told = append(a.told, fmt.Sprintf("%s %s %t", what, id, on))
	if what == "dislike" && !on && !a.ever[id] {
		a.foreign = append(a.foreign, id)
	}
	a.ever[id] = a.ever[id] || what == "dislike" && on
	a.liked[id] = what == "like" && on
	a.disliked[id] = what == "dislike" && on
	if a.loseNext {
		a.loseNext = false
		return context.DeadlineExceeded
	}
	return nil
}

func (a *account) holds(id string) (liked, disliked bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.liked[id], a.disliked[id]
}

func (a *account) SetFavorite(_ context.Context, _, id string, on bool) error {
	return a.tell("like", id, on)
}
func (a *account) SetDislike(_ context.Context, id string, on bool) error {
	return a.tell("dislike", id, on)
}
func (a *account) Favorites(context.Context) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}

func (a *account) KnownDisliked(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.before[id]
}

func (a *account) set(offline, refuse bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.offline, a.refuse = offline, refuse
}

func (a *account) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.told
	a.told = nil
	return out
}

// hold keeps the next request on its way: wait returns once it is, release
// lets it arrive.
func (a *account) hold() (wait, release func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	held, holding := make(chan struct{}), make(chan struct{})
	a.held, a.holding = held, holding
	return func() { <-holding }, func() { close(held) }
}

type blockRig struct {
	*recsRig
	acc  *account
	deps ipc.Deps
}

// newBlockRig is the daemon's part in blocking over a real socket.
func newBlockRig(t *testing.T) *blockRig {
	return newBlockRigOf(t, 4)
}

func newBlockRigOf(t *testing.T, artists int) *blockRig {
	b := &blockRig{acc: &account{liked: map[string]bool{}, disliked: map[string]bool{}, ever: map[string]bool{}}}
	b.recsRig = newRecsRig(t, artists, func(s *shelfSource) source.Source {
		b.acc.shelfSource = s
		return b.acc
	})
	ctx, cancel := context.WithCancel(context.Background())
	bus := ipc.NewBus()
	pl := player.New(player.Config{Socket: filepath.Join(t.TempDir(), "mpv.sock"), Resolver: b.libs, Blocked: blockedEntry})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	b.deps = ipc.Deps{Bus: bus, Player: pl, Libraries: b.libs, Ctx: ctx, Marks: pendingmarks.Open(filepath.Join(t.TempDir(), "marks.json"))}
	b.deps.Marks.Every = 0
	startBlocking(&b.deps)
	b.libs.SetBlocked(func(t source.Track) bool { return b.svc.SongBlocked(t.Ref()) || b.svc.ArtistBlocked(t) })

	r := ipc.NewRegistry()
	ipc.RegisterMarks(r, &b.deps)
	ipc.RegisterLibraries(r, &b.deps)
	ipc.RegisterPlayer(r, &b.deps)
	recommend.RegisterBlocks(r, recommender.Load, blocking{func() ipc.Deps { return b.deps }})
	srv := ipc.NewServer(r, bus)
	require.NoError(t, srv.Listen())
	served := make(chan struct{})
	go func() { _ = srv.Serve(ctx); close(served) }()
	t.Cleanup(func() { cancel(); <-served })
	return b
}

func (b *blockRig) call(t testing.TB, method string, params map[string]any) {
	t.Helper()
	require.NoError(t, call(false, method, params, nil), method)
}

func (b *blockRig) block(t testing.TB, track source.Track) {
	b.call(t, "blocked.addSong", map[string]any{"library": track.Library, "id": track.ID, "title": track.Title, "artist": track.Artist})
}

func (b *blockRig) unblock(t testing.TB, track source.Track) {
	b.call(t, "blocked.removeSong", map[string]any{"library": track.Library, "id": track.ID})
}

func (b *blockRig) heart(t testing.TB, track source.Track, on bool) {
	b.call(t, "marks.setFavorite", map[string]any{"library": track.Library, "kind": "track", "id": track.ID, "favorite": on})
}

// heartMeanwhile hearts while a request is on its way and checks that the heart
// returns at once.
func (b *blockRig) heartMeanwhile(t testing.TB, track source.Track) {
	finished := make(chan error, 1)
	go func() {
		finished <- call(false, "marks.setFavorite", map[string]any{"library": track.Library, "kind": "track", "id": track.ID, "favorite": true}, nil)
	}()
	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-time.After(testenv.Wait):
		require.FailNow(t, "the heart waited for the request on its way")
	}
}

func (b *blockRig) sent(t testing.TB, want ...string) {
	t.Helper()
	var got []string
	ok := testenv.Poll(func() bool {
		got = append(got, b.acc.take()...)
		return len(got) >= len(want) && b.deps.Marks.Len() == 0
	})
	require.True(t, ok, "told %v", got)
	assert.Equal(t, want, got)
}

// settled waits until the account was told something and nothing waits any more.
func (b *blockRig) settled(t testing.TB) {
	t.Helper()
	require.True(t, testenv.Poll(func() bool {
		b.acc.mu.Lock()
		defer b.acc.mu.Unlock()
		return slices.ContainsFunc(b.acc.told, func(s string) bool { return strings.HasPrefix(s, "dislike") }) && b.deps.Marks.Len() == 0
	}))
}

func (b *blockRig) quiet(t testing.TB) {
	t.Helper()
	ipc.FlushMarks(t.Context(), b.deps)
	assert.Empty(t, b.acc.take())
}

func TestBlockingASongDislikesItInTheAccount(t *testing.T) {
	s := testenv.NewSteps(t)
	b := newBlockRig(t)
	one, two, three := b.tracks[0], b.tracks[1], b.tracks[2]

	s.Step("blocked, disliked; unblocked, taken back")
	b.block(s, one)
	b.sent(s, "dislike "+one.ID+" true")
	b.unblock(s, one)
	b.sent(s, "dislike "+one.ID+" false")

	s.Step("blocking takes the heart away, and a heart unblocks")
	b.heart(s, one, true)
	b.sent(s, "like "+one.ID+" true")
	b.call(s, "blocked.addSong", map[string]any{"library": one.Library, "id": one.ID, "favorite": true})
	b.settled(s)
	// What changes while it is being sent goes out again, so both may repeat.
	told := b.acc.take()
	assert.Equal(s, "like "+one.ID+" false", told[0])
	assert.Equal(s, "dislike "+one.ID+" true", told[len(told)-1])
	assert.Subset(s, []string{"like " + one.ID + " false", "dislike " + one.ID + " true"}, told)
	b.heart(s, one, true)
	b.sent(s, "like "+one.ID+" true")
	assert.False(s, b.svc.SongBlocked(one.Ref()))
	b.quiet(s)

	s.Step("offline, it waits and goes out later")
	b.acc.set(true, false)
	b.block(s, two)
	require.Eventually(s, func() bool { return b.deps.Marks.Len() == 1 }, testenv.Wait, 5*time.Millisecond)
	b.acc.set(false, false)
	_, err := b.libs.Retry(t.Context(), two.Library)
	require.NoError(s, err)
	require.Eventually(s, func() bool { ipc.FlushMarks(t.Context(), b.deps); return b.deps.Marks.Len() == 0 }, testenv.Wait, 20*time.Millisecond)
	b.sent(s, "dislike "+two.ID+" true")
	b.unblock(s, two)
	b.sent(s, "dislike "+two.ID+" false")

	s.Step("taken back before it was sent, nothing goes out")
	b.acc.set(true, false)
	b.block(s, two)
	b.quiet(s) // the try that finds it out of reach is over
	b.unblock(s, two)
	b.acc.set(false, false)
	_, err = b.libs.Retry(t.Context(), two.Library)
	require.NoError(s, err)
	b.quiet(s)
	assert.Zero(s, b.deps.Marks.Len())

	s.Step("an old account's dislike is never taken back in the new one")
	b.block(s, two)
	b.sent(s, "dislike "+two.ID+" true")
	forgetDislikes(t.Context(), two.Library)
	b.unblock(s, two)
	b.quiet(s)

	s.Step("a dislike made on the service stays through a block and its removal")
	b.acc.mu.Lock()
	b.acc.before = map[string]bool{three.ID: true}
	b.acc.mu.Unlock()
	b.block(s, three)
	b.quiet(s)
	b.unblock(s, three)
	b.quiet(s)

	s.Step("with Sync favorites off the account hears nothing")
	_, err = b.libs.SetOptions(t.Context(), two.Library, libraryOptions(false))
	require.NoError(s, err)
	b.block(s, two)
	b.unblock(s, two)
	b.quiet(s)
}

func TestARefusedDislikeIsGivenUpAndSaid(t *testing.T) {
	b := newBlockRig(t)
	said := make(chan map[string]any, 8)
	b.deps.Bus.On(b.deps.Ctx, func(_ string, data any) {
		if ev, _ := data.(map[string]any); ev["type"] == "dislikeFailed" {
			said <- ev
		}
	}, recommend.TopicBlocked)
	one := b.tracks[0]
	b.acc.set(false, true)
	b.block(t, one)
	require.Eventually(t, func() bool { ipc.FlushMarks(t.Context(), b.deps); return b.deps.Marks.Len() == 0 }, testenv.Wait, 5*time.Millisecond)
	select {
	case ev := <-said:
		assert.Equal(t, one.Library, ev["library"])
	case <-time.After(testenv.Wait):
		t.Fatal("nobody was told")
	}
	b.acc.set(false, false)
	b.unblock(t, one)
	b.quiet(t)
}

// Where a blocked song or artist is kept out, by where the track comes from.
func TestWhatIsBlockedNeverComesUpByItself(t *testing.T) {
	s := testenv.NewSteps(t)
	b := newBlockRig(t)
	ctx := t.Context()
	song, other := b.tracks[0], b.tracks[10]
	b.block(s, song)
	b.call(s, "blocked.addArtist", map[string]any{"artist": other.Artist})

	queued := map[string]struct {
		item         player.Item
		song, artist bool
	}{
		"album or playlist": {player.Item{}, true, false},
		"added by hand":     {player.Item{Added: true}, true, false},
		"autoplay":          {player.Item{Auto: true}, true, true},
	}
	for name, tc := range queued {
		of := func(t source.Track) player.Item {
			it := tc.item
			it.Track = t
			return it
		}
		assert.Equal(s, tc.song, blockedEntry(of(song)), "%s: song", name)
		assert.Equal(s, tc.artist, blockedEntry(of(other)), "%s: artist", name)
		assert.False(s, blockedEntry(of(b.tracks[1])), name)
	}

	out := func(t source.Track) bool { return t.ID == song.ID || t.Artist == other.Artist }

	s.Step("autoplay, alike or at random")
	next := continueQueue(b.libs)
	for _, mode := range []string{player.ContinueSimilar, player.ContinueRandom} {
		for range 20 {
			ts, _, err := next(ctx, mode, b.tracks[1:2], map[source.Ref]bool{})
			require.NoError(s, err)
			require.NotEmpty(s, ts)
			assert.False(s, slices.ContainsFunc(ts, out), mode)
		}
	}

	s.Step("library shuffle")
	for _, albums := range []bool{false, true} {
		sh, err := b.libs.PickSource(ctx, "library", "Music", albums)
		require.NoError(s, err)
		// the player tells feeds apart by comparing them
		assert.NotPanics(s, func() { _ = sh.Feed == sh.Feed }, "albums %t", albums)
		for range 5 {
			ts, err := sh.Feed.Next(ctx, 20)
			require.NoError(s, err)
			assert.False(s, slices.ContainsFunc(ts, out), "albums %t", albums)
		}
	}

	s.Step("in a list of only blocked ones it is refused, named alone it plays")
	ref := song.Library + ":" + song.ID
	assert.ErrorContains(s, call(false, "player.play", map[string]any{"tracks": []string{ref, ref}}, nil), "none of the remaining")
	// The fake has nothing to stream, so only the refusal would be about the block.
	if err := call(false, "player.play", map[string]any{"tracks": []string{ref}}, nil); err != nil {
		assert.NotContains(s, err.Error(), "none of the remaining")
	}

	s.Step("unblocked, both come again")
	b.unblock(s, song)
	b.call(s, "blocked.removeArtist", map[string]any{"artist": other.Artist})
	sh, err := b.libs.ShuffleSource(ctx, "tracks", "")
	require.NoError(s, err)
	ts, err := sh.Feed.Next(ctx, len(b.tracks))
	require.NoError(s, err)
	assert.True(s, slices.ContainsFunc(ts, out))
}

func libraryOptions(sync bool) library.Options { return library.Options{SyncFavorites: &sync} }

func TestAChangeWhileADislikeIsOnItsWay(t *testing.T) {
	s := testenv.NewSteps(t)
	b := newBlockRig(t)
	one, two, three := b.tracks[0], b.tracks[1], b.tracks[2]

	s.Step("unblocked meanwhile, it is taken back")
	wait, release := b.acc.hold()
	b.block(s, one)
	wait()
	b.unblock(s, one)
	release()
	b.sent(s, "dislike "+one.ID+" true", "dislike "+one.ID+" false")

	s.Step("hearted meanwhile, the heart wins")
	wait, release = b.acc.hold()
	b.block(s, two)
	wait()
	b.heartMeanwhile(s, two)
	release()
	// The dislike sees the heart and takes itself back with a like, then the
	// heart goes too.
	b.sent(s, "dislike "+two.ID+" true", "like "+two.ID+" true", "like "+two.ID+" true")

	s.Step("signed in as someone else meanwhile, the new account is left alone")
	wait, release = b.acc.hold()
	b.block(s, three)
	wait()
	b.deps.Marks.DropLibrary(three.Library)
	forgetDislikes(t.Context(), three.Library)
	release()
	b.sent(s, "dislike "+three.ID+" true")
	b.unblock(s, three)
	b.quiet(s)
}

func TestAHangingRequestHoldsUpNothing(t *testing.T) {
	b := newBlockRig(t)
	one, two := b.tracks[0], b.tracks[1]
	wait, release := b.acc.hold()
	b.block(t, one)
	wait()

	b.heartMeanwhile(t, one)
	b.heartMeanwhile(t, two)
	read := make(chan error, 1)
	go func() { read <- call(false, "marks.favorites", map[string]any{"library": one.Library}, nil) }()
	select {
	case err := <-read:
		require.NoError(t, err)
	case <-time.After(testenv.Wait):
		require.FailNow(t, "the page waited for the request on its way")
	}

	release()
	require.Eventually(t, func() bool { return b.deps.Marks.Len() == 0 }, testenv.Wait, 5*time.Millisecond)
	for _, track := range []source.Track{one, two} {
		liked, disliked := b.acc.holds(track.ID)
		assert.True(t, liked)
		assert.False(t, disliked)
	}
}

// The block takes the heart away in the background, and a new heart may not be
// undone by that arriving, or being tried again, afterwards.
func TestAHeartAfterABlockStays(t *testing.T) {
	for name, delay := range map[string]func(*blockRig) (wait, release func()){
		"while the removal is on its way": func(b *blockRig) (func(), func()) { return b.acc.hold() },
		"after the removal was refused": func(b *blockRig) (func(), func()) {
			refuse := func(on bool) {
				b.acc.mu.Lock()
				defer b.acc.mu.Unlock()
				b.acc.noUnlike = on
			}
			refuse(true)
			return func() {}, func() { refuse(false) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBlockRig(t)
			one := b.tracks[0]
			b.heart(t, one, true)
			wait, release := delay(b)
			b.call(t, "blocked.addSong", map[string]any{"library": one.Library, "id": one.ID, "favorite": true})
			wait()
			b.heartMeanwhile(t, one)
			release()
			require.Eventually(t, func() bool { ipc.FlushMarks(t.Context(), b.deps); return b.deps.Marks.Len() == 0 }, testenv.Wait, 5*time.Millisecond)
			liked, disliked := b.acc.holds(one.ID)
			assert.True(t, liked)
			assert.False(t, disliked)
		})
	}
}

func TestADislikeWhoseAnswerWasLost(t *testing.T) {
	s := testenv.NewSteps(t)
	b := newBlockRig(t)
	one := b.tracks[0]
	lose := func() {
		b.acc.mu.Lock()
		defer b.acc.mu.Unlock()
		b.acc.loseNext = true
	}
	tried := func() {
		require.Eventually(s, func() bool {
			b.acc.mu.Lock()
			defer b.acc.mu.Unlock()
			return !b.acc.loseNext
		}, testenv.Wait, 5*time.Millisecond)
	}
	ends := func(disliked bool) {
		require.Eventually(s, func() bool { ipc.FlushMarks(t.Context(), b.deps); return b.deps.Marks.Len() == 0 }, testenv.Wait, 5*time.Millisecond)
		_, got := b.acc.holds(one.ID)
		assert.Equal(s, disliked, got)
	}

	s.Step("unblocked before the retry, it is taken back")
	lose()
	b.block(s, one)
	tried()
	b.unblock(s, one)
	ends(false)

	s.Step("a lost removal is made good by blocking again")
	b.block(s, one)
	ends(true)
	lose()
	b.unblock(s, one)
	tried()
	b.block(s, one)
	ends(true)
}

// Switching Sync favorites on is what has the owed dislikes sent, all of them,
// also more than the queue of the user's own changes holds.
func TestOwedDislikesGoOutOnceSyncFavoritesIsSwitchedOn(t *testing.T) {
	s := testenv.NewSteps(t)
	b := newBlockRig(t)
	ctx := t.Context()
	lib := b.tracks[0].Library
	const n = 1001
	block := func() {
		for i := range n {
			require.NoError(s, b.svc.BlockSong(ctx, history.BlockedSong{Library: lib, ID: fmt.Sprintf("x%d", i), Disliked: true}))
		}
	}
	told := func() int {
		b.acc.mu.Lock()
		defer b.acc.mu.Unlock()
		return len(b.acc.told)
	}
	limit := func(on bool) {
		b.acc.mu.Lock()
		defer b.acc.mu.Unlock()
		b.acc.limited = on
	}

	s.Step("blocks that only appear in the database, as from a restore, send nothing")
	block()
	b.quiet(s)

	s.Step("a service that says to slow down costs no entry its place")
	b.sync(s, lib, false)
	limit(true)
	b.sync(s, lib, true)
	for range 8 {
		ipc.FlushMarks(ctx, b.deps)
		ipc.FlushPaced(ctx, b.deps)
	}
	assert.Zero(s, told())
	limit(false)
	// a thousand writes to the database take a small CI machine a while under the race detector
	require.Eventually(s, func() bool { ipc.FlushMarks(ctx, b.deps); return told() == n && b.deps.Marks.Len() == 0 }, 6*testenv.Wait, 20*time.Millisecond)

	s.Step("another account hears nothing of what waited for the old one")
	b.sync(s, lib, false)
	b.acc.take()
	b.acc.set(true, false)
	for i := range 3 {
		require.NoError(s, b.svc.UnblockSong(ctx, source.Ref{Library: lib, ID: fmt.Sprintf("x%d", i)}))
	}
	b.sync(s, lib, true)
	b.deps.Marks.DropLibrary(lib)
	forgetDislikes(ctx, lib)
	b.online(s, lib, true)
	b.sync(s, lib, false)
	b.sync(s, lib, true)
	b.quiet(s)
}
