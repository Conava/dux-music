package saverules

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

type reply int

func (r reply) Error() string   { return "HTTP " + strconv.Itoa(int(r)) }
func (r reply) HTTPStatus() int { return int(r) }

// originals makes every track of the catalog a file of the server.
func (e *env) originals() {
	e.cat.set(func() {
		e.cat.originals = map[string][]byte{}
		for id := range e.cat.tracks {
			e.cat.originals[id] = []byte(flacHead)
		}
	})
}

// quick shortens the waits for a server that is away.
func (e *env) quick() { e.r.board.Plain, e.r.tally.First = 40*time.Millisecond, 40*time.Millisecond }

// A server behind a proxy that is away or busy for a moment ends no save,
// wherever it says so, and neither does one that went away or refuses the
// sign-in, however long that takes. A fault with one track is that track's
// alone.
func TestASaveWaitsForItsServer(t *testing.T) {
	type wait struct {
		// fail breaks the server, mend puts it right.
		fail, mend func(c *catalog)
		code       string
		// asked is how often a stream was asked for while it waits, if it counts.
		asked int
	}
	var up string
	rows := map[string]wait{
		"away": {fail: func(c *catalog) { up, c.url = c.url, "http://127.0.0.1:1" },
			mend: func(c *catalog) { c.url = up }, code: "noConnection"},
		"signed out": {fail: func(c *catalog) { c.refuseAll = source.ErrSignInNeeded },
			mend: func(c *catalog) { c.refuseAll = nil }, code: "signInExpired", asked: 1},
	}
	for where, set := range map[string]func(c *catalog, status int){
		"file": func(c *catalog, status int) { c.status = status },
		"address": func(c *catalog, status int) {
			c.refuseAll = nil
			if status != 0 {
				c.refuseAll = reply(status)
			}
		},
		"list": func(c *catalog, status int) {
			c.albumErr = nil
			if status != 0 {
				c.albumErr = reply(status)
			}
		},
	} {
		for _, status := range []int{429, 502, 503, 504} {
			rows[where+" "+strconv.Itoa(status)] = wait{
				fail: func(c *catalog) { set(c, status) },
				mend: func(c *catalog) { set(c, 0) }, code: "noConnection"}
		}
	}
	rows["file 500"] = wait{fail: func(c *catalog) { c.status = 500 }, mend: func(*catalog) {}}
	for name, tt := range rows {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			lib := e.add(t, "server")
			e.originals()
			e.quick()
			e.cat.set(func() { tt.fail(e.cat) })
			ref := transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}
			_, err := e.r.SaveItem(t.Context(), ref, e.folder)
			require.NoError(t, err)
			if tt.code == "" {
				e.idle(t)
				assert.Equal(t, []transfer.Skip{{Code: "saveFailed", Count: 3}}, e.state(t, ref).Skipped)
				return
			}
			require.Eventually(t, func() bool {
				it := e.state(t, ref)
				return it.State == transfer.Waiting && it.Code == tt.code
			}, testenv.Wait, time.Millisecond)
			if tt.asked > 0 {
				assert.Equal(t, tt.asked, e.asked(), "the others don't ask")
			}
			e.cat.set(func() { tt.mend(e.cat) })
			e.r.board.Drop(lib)
			e.idle(t)
			assert.Len(t, e.files(t), 3)
		})
	}
}

// One item that is gone runs alone again, less and less often, and is
// reported once.
func TestAFailingRuleRunsAloneAndEverLessOften(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "online")
	e.cat.set(func() { e.cat.gone = map[string]bool{"gone": true} })
	for _, id := range []string{"A1", "gone"} {
		_, err := e.r.AddRule(t.Context(), Rule{Library: lib, Kind: KindPlaylist, ItemID: id, Folder: e.folder})
		require.NoError(t, err)
	}
	e.idle(t)
	asks := func() (good, gone int) {
		e.cat.mu.Lock()
		defer e.cat.mu.Unlock()
		return e.cat.listed["A1"], e.cat.listed["gone"]
	}
	start := time.Now()
	e.r.recheck(start) // the first look after a start runs all
	e.idle(t)
	good, _ := asks()
	var runs []time.Duration
	for at := holdoff.RecheckTick; at <= 12*time.Hour-holdoff.RecheckTick; at += holdoff.RecheckTick {
		_, before := asks()
		// The failure is noted at the time of the test: move it on to the look's.
		e.r.mu.Lock()
		f := e.r.failing[e.r.file.rules[1].ID]
		e.r.mu.Unlock()
		e.r.recheck(start.Add(at + time.Minute))
		e.idle(t)
		if _, after := asks(); after > before {
			runs = append(runs, at)
			e.r.mu.Lock()
			id := e.r.file.rules[1].ID
			now := e.r.failing[id]
			require.Equal(t, f.count+1, now.count)
			now.next = now.next.Add(at)
			e.r.failing[id] = now
			e.r.mu.Unlock()
		}
	}
	nowGood, _ := asks()
	assert.Equal(t, good, nowGood, "the rule that works isn't run along")
	assert.Equal(t, []time.Duration{15 * time.Minute, 45 * time.Minute, 105 * time.Minute, 225 * time.Minute, 465 * time.Minute}, runs)
	failed := 0
	for _, typ := range e.eventTypes() {
		if typ == "failed" {
			failed++
		}
	}
	assert.Equal(t, 1, failed)
}

// An item left while its library didn't work is taken up without a sync. What
// a sync brings needs no look of its own, and neither does anything else of a
// library that syncs.
func TestOnlyLibrariesThatNeverSyncAreLookedAt(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)

	s.Step("no sync runs a rule of a library without an account, so time does")
	lib := e.add(t, "online")
	_, err := e.r.AddRule(s.Context(), Rule{Library: lib, Kind: KindPlaylist, ItemID: "A1", Folder: e.folder})
	require.NoError(s, err)
	e.idle(s.T)
	now := time.Now()
	e.r.recheck(now)
	e.idle(s.T)
	require.Len(s, e.files(s.T), 3)
	require.NoError(s, os.Remove(filepath.Join(e.folder, "Band", "Record", "01 One.opus")))
	e.cat.set(func() {
		e.cat.tracks["d"] = track("d", "Four", 4)
		e.cat.albums["A1"] = append(e.cat.albums["A1"], "d")
	})
	e.r.recheck(now.Add(holdoff.RecheckEvery - time.Minute))
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 2)

	e.cat.set(func() { e.cat.albumErr = context.DeadlineExceeded })
	e.r.recheck(now.Add(holdoff.RecheckEvery))
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 2)
	e.cat.set(func() { e.cat.albumErr = nil })
	e.r.recheck(now.Add(holdoff.RecheckEvery + holdoff.RecheckTick))
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 3, "the new track, and not the deleted one")
	assert.FileExists(s, filepath.Join(e.folder, "Band", "Record", "04 Four.opus"))

	s.Step("an item left over is taken up without a sync")
	require.NoError(s, e.r.RemoveRule(e.r.Status().Rules[0].ID))
	e.folder = t.TempDir()
	_, err = e.r.db.Exec("INSERT INTO items (library, kind, item, folder, mount) VALUES (?, 'album', 'A1', ?, '')", lib, e.folder)
	require.NoError(s, err)
	e.r.recheck(time.Now())
	e.idle(t)
	assert.Len(s, e.files(s.T), 4)

	s.Step("a rule of a library that syncs is left to its sync")
	synced := e.add(t, "syncing")
	e.originals()
	_, err = e.r.AddRule(t.Context(), Rule{Library: synced, Kind: KindAlbum, ItemID: "A1", Folder: t.TempDir()})
	require.NoError(s, err)
	e.idle(s.T)
	asks := func() (n int) { e.cat.set(func() { n = e.cat.albumAsks }); return n }
	before := asks()
	require.Positive(s, before)
	e.r.recheck(time.Now().Add(48 * time.Hour))
	e.idle(s.T)
	assert.Equal(s, before, asks())
}

// Every read of a catalog takes its turn among the downloads. Before its first
// sync a service is read itself, a turn for every read.
func TestListingForASaveIsPaced(t *testing.T) {
	// spaced wants n reads of the catalog, each a pause after the one before.
	spaced := func(t *testing.T, e *env, start time.Time, n int) {
		t.Helper()
		e.cat.mu.Lock()
		defer e.cat.mu.Unlock()
		require.Len(t, e.cat.listedAt, n)
		for i, at := range e.cat.listedAt {
			assert.GreaterOrEqual(t, at.Sub(start), time.Duration(i+1)*e.r.pause-5*time.Millisecond)
		}
	}
	t.Run("tracks, and downloads of others", func(t *testing.T) {
		s := testenv.NewSteps(t)
		e := setup(t)
		e.r.pause = 150 * time.Millisecond

		s.Step("each track waits its turn after the one before")
		start := time.Now()
		_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}, {Library: e.lib, ID: "c"}}, e.folder)
		require.NoError(s, err)
		e.idle(t)
		assert.Len(s, e.files(t), 3)
		assert.GreaterOrEqual(s, time.Since(start), 2*e.r.pause)

		s.Step("the pace is shared with the library's other downloads")
		e.r.pause = 300 * time.Millisecond
		start = time.Now()
		// what the offline cache does
		e.r.cfg.Libraries.Pacer(e.lib).Done(e.r.pause)
		_, err = e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}}, t.TempDir())
		require.NoError(s, err)
		e.idle(s.T)
		assert.GreaterOrEqual(s, time.Since(start), e.r.pause)
	})
	t.Run("an artist's page and songs", func(t *testing.T) {
		e := setup(t)
		lib := e.add(t, "online")
		e.cat.set(func() { e.cat.songs = []string{"a"} })
		e.r.pause = 100 * time.Millisecond
		start := time.Now()
		require.NoError(t, e.r.turn(t.Context(), lib, func() error { return nil }))
		_, err := e.r.SaveItem(t.Context(), transfer.Ref{Library: lib, Kind: source.ItemArtist, ID: "R"}, e.folder)
		require.NoError(t, err)
		e.idle(t)
		spaced(t, e, start, 2)
	})
	for _, kind := range []string{KindEverything, KindFavorites} {
		t.Run(kind, func(t *testing.T) {
			e := setup(t)
			e.cat.set(func() {
				e.cat.favAlbums, e.cat.library = []string{"A1", "A2"}, []string{"A1", "A2"}
				e.cat.albums["A2"], e.cat.favs = []string{"a"}, nil
			})
			e.r.pause = 60 * time.Millisecond
			start := time.Now()
			require.NoError(t, e.r.turn(t.Context(), e.lib, func() error { return nil }))
			list, err := e.r.scope(t.Context(), Rule{Library: e.lib, Kind: kind})
			require.NoError(t, err)
			assert.Len(t, list.Tracks, 4)
			spaced(t, e, start, 3)
		})
	}
}

// A list that waits for its turn holds up no other library.
func TestOthersAreSavedWhileAListWaits(t *testing.T) {
	e := setup(t)
	lib, other := e.add(t, "online"), e.add(t, "server")
	e.originals()
	e.r.pause = time.Hour
	require.NoError(t, e.r.turn(t.Context(), lib, func() error { return nil }))
	// All wait until the worker takes the list first.
	e.r.mu.Lock()
	e.r.busy = true
	e.r.mu.Unlock()
	_, err := e.r.AddRule(t.Context(), Rule{Library: lib, Kind: KindAlbum, ItemID: "A1", Folder: t.TempDir()})
	require.NoError(t, err)
	_, err = e.r.SaveItem(t.Context(), transfer.Ref{Library: other, Kind: source.ItemAlbum, ID: "A1"}, e.folder)
	require.NoError(t, err)
	e.r.work.Go(e.r.run)
	require.Eventually(t, func() bool { return len(e.files(t)) == 3 }, testenv.Wait, 5*time.Millisecond)
}

// A share that hangs costs one question its time once, whatever it asks for.
func TestAHangingShareIsWaitedForOnce(t *testing.T) {
	e := setup(t)
	var items []transfer.Ref
	var tracks []source.Ref
	for _, id := range []string{"A1", "A2", "A3", "A4"} {
		e.cat.set(func() { e.cat.albums[id] = []string{"a", "b"} })
		items = append(items, transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: id}, transfer.Ref{Library: e.lib, Kind: source.ItemTrack, ID: "a"})
		tracks = append(tracks, source.Ref{Library: e.lib, ID: "a"})
		_, err := e.r.SaveItem(t.Context(), items[len(items)-2], e.folder)
		require.NoError(t, err)
	}
	e.idle(t)
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	e.r.lookFor, e.r.deleted = 200*time.Millisecond, func(string) bool { <-hang; return true }
	start := time.Now()
	st, err := e.r.State(t.Context(), items, tracks, true)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 2*e.r.lookFor)
	for _, it := range st.Items {
		assert.Equal(t, transfer.Done, it.State)
		assert.Zero(t, it.Missing)
	}
}

// One list that never loads holds up neither the other lists nor the tracks,
// and ends once others got through. The server itself answers all the time.
func TestABadListHoldsNothingUp(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "server")
	e.originals()
	e.quick()
	e.cat.set(func() { e.cat.bad, e.cat.albums["A2"] = map[string]bool{"A1": true}, []string{"a", "b", "c"} })
	bad, good := transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}, transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A2"}
	rules := t.TempDir()
	_, err := e.r.AddRule(t.Context(), Rule{Library: lib, Kind: KindPlaylist, ItemID: "A1", Folder: rules})
	require.NoError(t, err)
	for _, ref := range []transfer.Ref{bad, good} {
		_, err := e.r.SaveItem(t.Context(), ref, e.folder)
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool { return e.state(t, good).State == transfer.Done }, testenv.Wait, time.Millisecond)
	assert.Equal(t, 3, e.state(t, good).Done)
	e.idle(t)
	it := e.state(t, bad)
	assert.Equal(t, []string{transfer.Failed, "saveFailed"}, []string{it.State, it.Code})

	// The rule isn't lost: it runs again when the list loads.
	e.cat.set(func() { e.cat.bad = nil })
	e.r.recheck(time.Now().Add(holdoff.RecheckTick + time.Minute))
	e.idle(t)
	assert.FileExists(t, filepath.Join(rules, "Band", "Record", "01 One.flac"))
}

func TestABadFileEndsAloneAmongGoodOnes(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "server")
	e.originals()
	e.r.board.Plain, e.r.tally.First = time.Millisecond, 40*time.Millisecond
	e.cat.set(func() { e.cat.bad = map[string]bool{"a": true} })
	ref := transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}
	start := time.Now()
	_, err := e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.GreaterOrEqual(t, time.Since(start), (40+80+160)*time.Millisecond, "each wait is longer")
	it := e.state(t, ref)
	assert.Equal(t, transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Done: 2, Total: 3, Folder: e.folder,
		Skipped: []transfer.Skip{{Code: "saveFailed", Count: 1}}}, it)
	e.cat.mu.Lock()
	defer e.cat.mu.Unlock()
	assert.Equal(t, []string{"a", "b"}, e.cat.served[:2], "the good ones go first after the hold")
	assert.Len(t, e.cat.served, 6, "four tries for the bad one")
}

// Two outages, with a good spell between them, end nothing.
func TestAnOutageLosesNothing(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "server")
	e.more(6)
	e.originals()
	e.r.board.Plain, e.r.tally.First = 2*time.Millisecond, 2*time.Millisecond
	e.cat.set(func() {
		e.cat.albums["A1"] = []string{"k", "l", "m", "n", "o", "p"}
		e.cat.down = true
	})
	ref := transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}
	_, err := e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	asked := func(n int) {
		t.Helper()
		require.Eventually(t, func() bool { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.albumAsks+len(e.cat.served) >= n }, testenv.Wait, time.Millisecond)
	}
	asked(8)
	e.reaches(t, transfer.Item{Ref: ref, State: transfer.Waiting, Code: "noConnection", Folder: e.folder})
	e.cat.set(func() { // the list loads, the files don't yet
		e.cat.down, e.cat.bad = false, map[string]bool{"k": true, "l": true, "m": true, "n": true, "o": true, "p": true}
	})
	require.Eventually(t, func() bool { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return len(e.cat.served) >= 6 }, testenv.Wait, time.Millisecond)
	// One gets through, and the server is away again for the others.
	e.cat.set(func() { e.cat.down, e.cat.spared, e.cat.bad = true, "k", nil })
	require.Eventually(t, func() bool { return e.track(t, lib, "k").State == transfer.Done }, testenv.Wait, time.Millisecond)
	e.cat.mu.Lock()
	before := e.cat.albumAsks + len(e.cat.served)
	e.cat.mu.Unlock()
	asked(before + 35)
	require.Len(t, e.files(t), 1)
	e.cat.set(func() { e.cat.down = false })
	e.idle(t)
	assert.Len(t, e.files(t), 6)
	assert.NotContains(t, e.eventTypes(), "failed")
}

// A rule whose list doesn't load doesn't keep the run open, and runs again
// later, also in a library that syncs.
func TestARuleThatCantBeListedRunsAgainLater(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "syncing")
	e.originals()
	e.r.board.Plain, e.r.tally.First = time.Millisecond, time.Millisecond
	e.cat.set(func() { e.cat.bad = map[string]bool{"A1": true} })
	_, err := e.r.AddRule(t.Context(), Rule{Library: lib, Kind: KindPlaylist, ItemID: "A1", Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)
	assert.NotContains(t, e.eventTypes(), "failed", "the server may be away")
	e.cat.set(func() { e.cat.bad = nil })
	e.r.recheck(time.Now().Add(holdoff.RecheckTick - time.Minute))
	e.idle(t)
	assert.Empty(t, e.files(t))
	e.r.recheck(time.Now().Add(holdoff.RecheckTick + time.Minute))
	e.idle(t)
	assert.Len(t, e.files(t), 3)
}

// A look while a list is being read doesn't have it read twice.
func TestARunningListIsNotQueuedAgain(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "online")
	reading, read := make(chan struct{}), make(chan struct{})
	e.cat.set(func() { e.cat.atAlbum = func() { reading <- struct{}{}; <-read } })
	_, err := e.r.SaveItem(t.Context(), transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}, e.folder)
	require.NoError(t, err)
	<-reading
	e.r.recheck(time.Now())
	e.r.mu.Lock()
	assert.Empty(t, e.r.tasks)
	e.r.mu.Unlock()
	e.cat.set(func() { e.cat.atAlbum = nil })
	close(read)
	e.idle(t)
	assert.Len(t, e.files(t), 3)
}

// Files on a share that isn't there now aren't deleted.
func TestSavedFilesStaySavedWhileTheirShareIsAway(t *testing.T) {
	e := setup(t)
	share := filepath.Join(e.folder, "share")
	require.NoError(t, os.Mkdir(share, 0o755))
	ref := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}
	_, err := e.r.SaveItem(t.Context(), ref, share)
	require.NoError(t, err)
	e.idle(t)
	require.NoError(t, os.Rename(share, share+".away"))
	want := transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Code: codeFolderGone, Done: 3, Total: 3, Folder: share}
	check := func() {
		t.Helper()
		assert.Equal(t, want, e.state(t, ref))
		assert.Equal(t, transfer.Track{Ref: source.Ref{Library: e.lib, ID: "a"}, State: transfer.Done, Code: codeFolderGone, Folder: share}, e.track(t, e.lib, "a"))
		one := e.state(t, transfer.Ref{Library: e.lib, Kind: source.ItemTrack, ID: "a"})
		assert.Equal(t, []string{transfer.Done, codeFolderGone}, []string{one.State, one.Code})
	}
	check()
	// Its empty mount point is still there.
	require.NoError(t, os.Mkdir(share, 0o755))
	_, err = e.r.db.Exec("UPDATE items SET mount = ?", share)
	require.NoError(t, err)
	check()
}

func TestWorkThatIsTakenOutIsForgotten(t *testing.T) {
	e := setup(t)
	up := func() bool { return true }
	ref := source.Ref{Library: e.lib, ID: "a"}
	e.r.tally.Failed(e.lib, int64(7), up)
	e.r.tally.Failed(e.lib, ref, up)
	e.r.tasks = []task{{item: 7}, {refs: []source.Ref{ref}}}
	e.r.drop(func(task) bool { return true }, func(*job) bool { return false })
	assert.Equal(t, 1, e.r.tally.Failed(e.lib, int64(7), up).Count)
	assert.Equal(t, 1, e.r.tally.Failed(e.lib, ref, up).Count)
}
