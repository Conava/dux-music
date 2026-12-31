package cache

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// Times after which recheck looks again: soon is a list that failed, later one
// that worked.
const (
	soon  = holdoff.RecheckTick + time.Minute
	later = holdoff.RecheckEvery + time.Minute
)

// recheckIn looks at the lists as if after had passed and downloads what that
// queued.
func (e *env) recheckIn(t *testing.T, after time.Duration) []string {
	t.Helper()
	e.c.recheck(context.Background(), time.Now().Add(after))
	e.drain(t)
	return cached(t, e.c)
}

// No sync brings news of a library without an account, so time does. A list
// that couldn't be read is read again sooner, and nothing is lost meanwhile.
func TestRulesOfALibraryThatNeverSyncsAreCheckedAgain(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.setRules(t, Rule{Kind: KindPlaylist, ID: "P", Library: lib}, Rule{Kind: KindArtist, ID: "R", Library: lib},
		Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	e.c.Sync(ctx, lib, all)
	e.drain(t)
	require.ElementsMatch(t, []string{"a", "b", "c", "d", "x"}, cached(t, e.c))

	s.Step("a list is read again once its time has come")
	e.cat.set(func(c *catalog) { c.playlists["P"] = []string{"b", "d", "n"} })
	assert.NotContains(s, e.recheckIn(s.T, holdoff.RecheckEvery-time.Minute), "n")
	assert.Contains(s, e.recheckIn(s.T, later), "n")

	s.Step("a filter on the screen shortens no list a rule reads, an empty album deletes nothing")
	src, err := e.m.Get(lib)
	require.NoError(s, err)
	src.(*online).hidden.Store("c")
	e.cat.set(func(c *catalog) { c.albums["A1"] = nil })
	assert.ElementsMatch(s, []string{"a", "b", "c", "d", "n", "x"}, e.recheckIn(s.T, later))

	s.Step("a list that fails loses nothing and is read again sooner")
	e.cat.set(func(c *catalog) { c.playlists["P"] = []string{"z"}; c.fail = true })
	assert.NotContains(s, e.recheckIn(s.T, later), "z")
	e.cat.set(func(c *catalog) { c.fail = false })
	assert.NotContains(s, e.recheckIn(s.T, holdoff.RecheckTick-time.Minute), "z")
	assert.Contains(s, e.recheckIn(s.T, soon), "z")

	s.Step("a server's failed favorites are read again too, a list that worked isn't")
	e.setRules(s.T, Rule{Kind: KindFavorites})
	e.cat.set(func(c *catalog) { c.fail = true })
	e.c.Sync(ctx, e.lib, all)
	e.cat.set(func(c *catalog) { c.fail = false })
	assert.Contains(s, e.recheckIn(s.T, soon), "e")
	e.cat.set(func(c *catalog) { c.favs = []string{"e", "f"} })
	assert.NotContains(s, e.recheckIn(s.T, later), "f")

	s.Step("a library that syncs is not read again")
	synced, err := e.m.Add(ctx, "syncing", "Syncing", map[string]any{}, nil)
	require.NoError(s, err)
	e.setRules(s.T, Rule{Kind: KindPlaylist, ID: "S", Library: synced.ID})
	e.c.Sync(ctx, synced.ID, all)
	require.Equal(s, 1, e.cat.reads("S"))
	e.recheckIn(s.T, 48*time.Hour)
	assert.Equal(s, 1, e.cat.reads("S"))
}

// The first empty answer for a playlist can be a fault of the service; the
// second, at the next look, is the playlist's.
func TestAPlaylistIsEmptyOnlyTheSecondTime(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.setRules(t, Rule{Kind: KindPlaylist, ID: "P", Library: lib})
	e.c.Sync(ctx, lib, all)
	e.drain(t)
	full := []string{"b", "d"}
	set := func(ids []string) { e.cat.set(func(c *catalog) { c.playlists["P"] = ids }) }
	set(nil)
	assert.ElementsMatch(t, full, e.recheckIn(t, later))
	e.c.Sync(ctx, lib, all)
	assert.ElementsMatch(t, full, cached(t, e.c), "an edit right after is no look")
	set(full)
	e.recheckIn(t, holdoff.RecheckEvery)
	set(nil)
	assert.ElementsMatch(t, full, e.recheckIn(t, holdoff.RecheckEvery), "it had tracks in between")
	assert.Empty(t, e.recheckIn(t, holdoff.RecheckEvery))
}

// An item that can't be listed is asked for less and less often, alone.
func TestAFailingRuleIsReadLessAndLessOften(t *testing.T) {
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.cat.set(func(c *catalog) { c.refused = "gone" })
	e.setRules(t, Rule{Kind: KindPlaylist, ID: "P", Library: lib}, Rule{Kind: KindAlbum, ID: "gone", Library: lib})
	e.cat.set(func(c *catalog) { c.gone = map[string]bool{"nowhere": true} })
	require.NoError(t, e.c.editRules(func(r []Rule) ([]Rule, error) {
		return append(r, Rule{Kind: KindAlbum, ID: "nowhere", Library: lib}), nil
	}))
	e.c.Sync(ctx, lib, all)
	assert.Equal(t, transfer.Waiting, e.item(t, lib, KindAlbum, "gone").State, "it may work later")
	assert.Equal(t, transfer.Failed, e.item(t, lib, KindAlbum, "nowhere").State, "there is no such album")
	good := e.cat.reads("P")
	var runs []time.Duration
	last := time.Duration(0)
	for at := holdoff.RecheckTick; at < holdoff.RecheckEvery; at += holdoff.RecheckTick {
		before := e.cat.reads("gone")
		// Every read is noted at the time of the test, so ages count from the last.
		e.c.recheck(ctx, time.Now().Add(at-last+time.Second))
		if e.cat.reads("gone") > before {
			runs, last = append(runs, at), at
		}
	}
	assert.Equal(t, []time.Duration{15 * time.Minute, 45 * time.Minute, 105 * time.Minute, 225 * time.Minute, 465 * time.Minute}, runs)
	assert.Equal(t, good, e.cat.reads("P"))
}

// Reading what a rule covers takes a turn among the downloads for every read,
// and so does each download from a service that can refuse them.
func TestAServiceWithAGateIsAskedAtASteadyPace(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	const pause = 60 * time.Millisecond
	e.c.pause, e.c.poll = pause, 5*time.Millisecond
	e.setRules(t, Rule{Kind: KindAlbum, ID: "A1", Library: lib}, Rule{Kind: KindAlbum, ID: "A2", Library: lib})
	e.cat.set(func(c *catalog) { c.refuse = source.ErrAgeRestricted })
	start := time.Now()
	require.NoError(t, e.m.Turn(ctx, lib, pause, func() error { return nil }))

	s.Step("each listing waits for its turn")
	e.c.Sync(ctx, lib, all)
	e.cat.mu.Lock()
	at := e.cat.listedAt
	e.cat.mu.Unlock()
	require.Len(s, at, 2)
	for i, when := range at {
		assert.GreaterOrEqual(s, when.Sub(start), time.Duration(i+1)*pause-5*time.Millisecond)
	}

	s.Step("so does each download, and others from the service wait too")
	listed := time.Now()
	e.c.Start()
	require.Eventually(s, func() bool { return e.lookups() == 3 }, testenv.Wait, time.Millisecond)
	assert.GreaterOrEqual(s, time.Since(listed), 2*pause)
	short, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()
	assert.Error(s, e.m.Pacer(lib).Wait(short, 0))
}

// Reading a whole library or its favorites takes a turn for every read, and a
// retry goes on where the last one stopped.
func TestWholeLibrariesAndFavoritesAreReadInTurns(t *testing.T) {
	for kind, first := range map[string]string{KindEverything: "albums", KindFavorites: "favorites"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			e := setup(t, "", nil, nil)
			e.c.pause = 60 * time.Millisecond
			e.cat.set(func(c *catalog) { c.favAlbums, c.refused = []string{"A1", "A2"}, "A2" })
			e.setRules(t, Rule{Kind: kind})
			start := time.Now()
			require.NoError(t, e.m.Turn(ctx, e.lib, e.c.pause, func() error { return nil }))
			e.c.Sync(ctx, e.lib, all)
			failed := 2 // the list and A2, and A1 when it came first
			e.cat.set(func(c *catalog) { failed = len(c.listedAt); c.refused = "" })
			read := e.cat.reads("A1")
			e.c.recheck(ctx, time.Now().Add(soon))
			e.cat.mu.Lock()
			at := e.cat.listedAt
			e.cat.mu.Unlock()
			assert.Len(t, at, failed+3-read)
			for i, when := range at {
				assert.GreaterOrEqual(t, when.Sub(start), time.Duration(i+1)*e.c.pause-5*time.Millisecond)
			}
			assert.Equal(t, 2, e.cat.reads(first))
			assert.Equal(t, 1, e.cat.reads("A1"), "it had answered")
			want := []string{"a", "b", "c"}
			if kind == KindFavorites {
				want = append(want, "e")
			}
			e.c.pause = 0
			e.drain(t)
			assert.ElementsMatch(t, want, cached(t, e.c))
		})
	}
}

// Nobody gets an age-restricted track without an account: it is left out, the
// rest is kept, and a rule asks for it again only a month later, since the
// account may have confirmed its age by then. Keeping it by hand asks at once.
func TestATrackOutOfReachIsSkippedWithItsReason(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.c.poll = 5 * time.Millisecond
	e.cat.set(func(c *catalog) {
		c.albums["A1"] = []string{"a", "b", "u"}
		c.later = map[string]error{"a": source.ErrAgeRestricted, "u": source.ErrTrackUnavailable}
	})
	idle := func() {
		require.Eventually(s, func() bool {
			e.c.mu.Lock()
			defer e.c.mu.Unlock()
			return len(e.c.queued) == 0
		}, testenv.Wait, time.Millisecond)
	}
	// reload reads what was given up, as a start does.
	reload := func() {
		clear(e.c.givenUp)
		require.NoError(s, e.c.loadGivenUp(ctx))
	}
	e.c.Start()
	require.NoError(t, e.c.AddRule(ctx, lib, album("A1")))
	ref := transfer.Ref{Library: lib, Kind: KindAlbum, ID: "A1"}
	want := transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Done: 1, Total: 3}

	s.Step("both are skipped, each with its reason")
	require.Eventually(s, func() bool { return len(e.item(s.T, lib, KindAlbum, "A1").Skipped) == 2 }, testenv.Wait, 5*time.Millisecond)
	got := e.item(s.T, lib, KindAlbum, "A1")
	assert.ElementsMatch(s, []transfer.Skip{{Code: "ageRestricted", Count: 1}, {Code: "trackUnavailable", Count: 1}}, got.Skipped)
	got.Skipped = nil
	assert.Equal(s, want, got)
	assert.Equal(s, transfer.Track{Ref: source.Ref{Library: lib, ID: "a"}, State: transfer.Skipped, Code: "ageRestricted", By: []string{KindAlbum}},
		e.track(s.T, lib, "a"))

	s.Step("a later sync leaves the age-restricted one alone, also after a start")
	e.cat.set(func(c *catalog) { c.later = nil })
	asked := e.lookups()
	reload()
	e.c.Sync(ctx, lib, all)
	want.Done, want.Skipped = 2, []transfer.Skip{{Code: "ageRestricted", Count: 1}}
	e.eventually(s.T, want)
	assert.Equal(s, asked+1, e.lookups(), "only the other one")

	s.Step("a month later the rule tries it again")
	_, err := e.c.db.ExecContext(ctx, "UPDATE given_up SET since = since - ?", int64((source.AgeRetryAfter+time.Hour)/time.Second))
	require.NoError(s, err)
	reload()
	e.c.Sync(ctx, lib, all)
	want.Done, want.Skipped = 3, nil
	e.eventually(s.T, want)

	s.Step("kept by hand, a given-up track is asked for at once")
	e.c.giveUp(ctx, e.ref("c"))
	e.setRules(s.T, album("A2"))
	asked = e.lookups()
	e.c.Sync(ctx, e.lib, all)
	idle()
	require.Equal(s, asked, e.lookups())
	require.NoError(s, keep(e, true, "c"))
	idle()
	assert.Equal(s, asked+1, e.lookups())
}
