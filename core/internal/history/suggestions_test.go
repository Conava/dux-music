package history

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

const suggestionRows = `SELECT format('%d %s %s/%s %s %s shown=%d opened=%d played=%d rejected=%d at=%s%s%s%s', day, shelf, library, id, kind, artist, shown, opened, played, rejected, ifnull(position, '-'),
		iif(reason = '', '', format(' why=%s:%s:%s', reason, seed_kind, iif(seed_library = '', '', seed_library || '/') || seed_id)),
		iif(passed = 0 AND "row" = 0, '', format(' passed=%d row=%d', passed, "row")),
		iif(policy = 0, '', format(' policy=%d', policy)))
	FROM suggestions ORDER BY day, shelf, id, reason, seed_id`

func suggestion(id string, change ...func(*Suggestion)) Suggestion {
	s := Suggestion{Shelf: "discover", Library: "yt", Kind: "track", ID: id, ArtistID: "UC" + id, Artist: "Artist " + id, Shown: true, Position: 3}
	for _, f := range change {
		f(&s)
	}
	return s
}

func wasOpened(s *Suggestion)   { s.Shown, s.Opened, s.Position = false, true, -1 }
func wasPlayed(s *Suggestion)   { s.Shown, s.Played, s.Position = false, true, -1 }
func wasRejected(s *Suggestion) { s.Shown, s.Rejected, s.Position = false, true, -1 }
func wasPassed(s *Suggestion)   { s.Shown, s.Passed, s.Position = false, true, -1 }
func byPolicy(n int) func(*Suggestion) {
	return func(s *Suggestion) { s.Policy = n }
}
func inRow(n int) func(*Suggestion) {
	return func(s *Suggestion) { s.Row = n }
}
func because(reason, kind, id string) func(*Suggestion) {
	return func(s *Suggestion) { s.Reason, s.SeedKind, s.SeedID = reason, kind, id }
}
func at(n int) func(*Suggestion) {
	return func(s *Suggestion) { s.Position = n }
}

func TestSuggestionsAreCountedPerItemShelfAndDay(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name string
		days []int
		in   [][]Suggestion
		want []string
	}{
		{name: "shown at most four times a day, with the best position",
			in:   [][]Suggestion{{suggestion("a", at(5))}, {suggestion("a", at(2))}, {suggestion("a", at(7))}, {suggestion("a")}, {suggestion("a")}, {suggestion("a")}},
			want: []string{"20260310 discover yt/a track Artist a shown=4 opened=0 played=0 rejected=0 at=2"}},
		{name: "another reason is another row",
			in: [][]Suggestion{{suggestion("a"), suggestion("a", because("similar", "track", "s1")), suggestion("a", because("similar", "track", "s2"))}},
			want: []string{
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3",
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 why=similar:track:s1",
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 why=similar:track:s2",
			}},
		{name: "the four a day hold across reasons",
			in: [][]Suggestion{{suggestion("a")}, {suggestion("a")}, {suggestion("a")}, {suggestion("a", because("server", "", ""))}, {suggestion("a", because("server", "", ""))}},
			want: []string{
				"20260310 discover yt/a track Artist a shown=3 opened=0 played=0 rejected=0 at=3",
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 why=server::",
			}},
		{name: "what was done with it has no cap and keeps the position",
			in:   [][]Suggestion{{suggestion("a")}, {suggestion("a", wasOpened), suggestion("a", wasPlayed)}, {suggestion("a", wasPlayed)}, {suggestion("a", wasRejected)}},
			want: []string{"20260310 discover yt/a track Artist a shown=1 opened=1 played=2 rejected=1 at=3"}},
		{name: "the row is that of the best position",
			in:   [][]Suggestion{{suggestion("a", at(5), inRow(1))}, {suggestion("a", at(2), inRow(3))}, {suggestion("a", at(4), inRow(2))}, {suggestion("a", wasOpened)}},
			want: []string{"20260310 discover yt/a track Artist a shown=3 opened=1 played=0 rejected=0 at=2 passed=0 row=3"}},
		{name: "passed over four times a day at most",
			in:   [][]Suggestion{{suggestion("a")}, {suggestion("a", wasPassed)}, {suggestion("a", wasPassed)}, {suggestion("a", wasPassed)}, {suggestion("a", wasPassed)}, {suggestion("a", wasPassed)}},
			want: []string{"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 passed=4 row=0"}},
		{name: "another ranking is another row, and what was done counts for the one that showed it",
			in: [][]Suggestion{{suggestion("a", byPolicy(1))}, {suggestion("a", byPolicy(1), wasPlayed)}, {suggestion("a", byPolicy(2))}, {suggestion("a")}},
			want: []string{
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3",
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=1 rejected=0 at=3 policy=1",
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 policy=2",
			}},
		{name: "another seed library is another row",
			in: [][]Suggestion{{suggestion("a", because("similar", "track", "7")), suggestion("a", because("similar", "track", "7"), func(s *Suggestion) { s.SeedLibrary = "nd" })}},
			want: []string{
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 why=similar:track:7",
				"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 why=similar:track:nd/7",
			}},
		{name: "passed over after midnight counts for the day it was shown on", days: []int{0, 1},
			in:   [][]Suggestion{{suggestion("a")}, {suggestion("a", wasPassed)}},
			want: []string{"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3 passed=1 row=0"}},
		{name: "another shelf is another row",
			in:   [][]Suggestion{{suggestion("a"), suggestion("a", func(s *Suggestion) { s.Shelf = "mixes" })}},
			want: []string{"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3", "20260310 mixes yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3"}},
		{name: "the next day counts anew", days: []int{0, 1},
			in:   [][]Suggestion{{suggestion("a")}, {suggestion("a")}},
			want: []string{"20260310 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3", "20260311 discover yt/a track Artist a shown=1 opened=0 played=0 rejected=0 at=3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openStore(t)
			for i, batch := range tc.in {
				offset := 0
				if tc.days != nil {
					offset = tc.days[i]
				}
				s.now = func() time.Time { return day.AddDate(0, 0, offset) }
				require.NoError(t, s.Suggested(ctx, batch))
			}
			assert.Equal(t, tc.want, lines(t, s, suggestionRows))
		})
	}
}

func TestSuggestionTotalsPerArtist(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	today := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
	by := func(id, name string) func(*Suggestion) {
		return func(s *Suggestion) { s.ArtistID, s.Artist = id, name }
	}
	s.now = func() time.Time { return today.AddDate(0, 0, -30) }
	require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("old", by("UC1", "One"))}))
	s.now = func() time.Time { return today }
	require.NoError(t, s.Suggested(ctx, []Suggestion{
		suggestion("a", by("UC1", "One")), suggestion("b", by("UC1", "One")),
		suggestion("b", by("UC1", "One"), wasPlayed),
		suggestion("b", by("UC1", "One"), wasPlayed),
		suggestion("e", by("UC1", "One"), func(s *Suggestion) { s.Shelf = "mixes" }), suggestion("e", by("UC1", "One"), wasPassed), suggestion("a", by("UC1", "One"), wasRejected),
		suggestion("c", by("", "Named")), suggestion("d", by("", "Other")),
		suggestion("list", by("", ""), func(s *Suggestion) { s.Kind = "playlist" }),
	}))
	s.now = func() time.Time { return today.AddDate(0, 0, -2) }
	require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("a", by("UC1", "One"), wasOpened), suggestion("b", by("UC1", "One"), wasPlayed)}))
	s.now = func() time.Time { return today }

	got, err := s.SuggestedArtists(ctx, 30)
	require.NoError(t, err)
	assert.Equal(t, []SuggestedArtist{
		// two items on one shelf are one showing of the artist, two shelves are two
		{Library: "yt", ArtistID: "UC1", Artist: "One", Shown: 2, Opened: 1, Played: 3, Rejected: 1, Passed: 1, ShownDays: 1, OpenedDays: 1, PlayedDays: 2},
		{Library: "yt", Artist: "Named", Shown: 1, ShownDays: 1},
		{Library: "yt", Artist: "Other", Shown: 1, ShownDays: 1},
	}, got)
	got, err = s.SuggestedArtists(ctx, 31)
	require.NoError(t, err)
	assert.Equal(t, []int{3, 2}, []int{got[0].Shown, got[0].ShownDays}, "a day more takes in the older row")

	for name, c := range map[string]struct {
		query, uses string
		args        []any
	}{
		"all artists since a day": {artistTotalsQuery, "SEARCH suggestions USING PRIMARY KEY (day>?", []any{1, 1, 1}},
		"one artist since a day":  {"SELECT sum(shown) FROM suggestions WHERE library = 'yt' AND artist_id = 'UC1' AND artist = 'One' AND day >= 1", "SEARCH suggestions USING INDEX suggestions_artist", nil},
	} {
		rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+c.query, c.args...)
		require.NoError(t, err)
		var plan []string
		for rows.Next() {
			var a, b, c int
			var detail string
			require.NoError(t, rows.Scan(&a, &b, &c, &detail))
			plan = append(plan, detail)
		}
		require.NoError(t, rows.Close())
		assert.Contains(t, strings.Join(plan, "\n"), c.uses, name)
	}

	require.NoError(t, s.Clear(ctx))
	got, err = s.SuggestedArtists(ctx, 400)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestSuggestionsFromTheWireAreChecked(t *testing.T) {
	item := func(change map[string]any) map[string]any {
		m := map[string]any{"shelf": "discover", "library": "yt", "kind": "album", "id": "A", "artistId": "UC", "artist": "X", "shown": true, "position": 2.0}
		for k, v := range change {
			m[k] = v
		}
		return m
	}
	good := Suggestion{Shelf: "discover", Library: "yt", Kind: "album", ID: "A", ArtistID: "UC", Artist: "X", Shown: true, Position: 2}
	with := func(f func(*Suggestion)) []Suggestion {
		s := good
		f(&s)
		return []Suggestion{s}
	}
	many := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = item(map[string]any{"id": fmt.Sprint(i)})
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		items any
		want  []Suggestion
		count int
		fails bool
	}{
		{name: "one item", items: []any{item(nil)}, want: []Suggestion{good}},
		{name: "no items", items: nil, fails: true},
		{name: "not a list", items: "x", fails: true},
		{name: "200 items", items: many(200), count: 200},
		{name: "201 items", items: many(201), fails: true},
		{name: "not an object", items: []any{"x", item(nil)}, want: []Suggestion{good}},
		{name: "an unknown kind", items: []any{item(map[string]any{"kind": "genre"})}},
		{name: "no shelf", items: []any{item(map[string]any{"shelf": ""})}},
		{name: "a shelf that is no id", items: []any{item(map[string]any{"shelf": "a b"})}},
		{name: "no library", items: []any{item(map[string]any{"library": ""})}},
		{name: "no id", items: []any{item(map[string]any{"id": 7.0})}},
		{name: "an id too long", items: []any{item(map[string]any{"id": strings.Repeat("a", 513)})}},
		{name: "a control character in an id", items: []any{item(map[string]any{"id": "a\nb"})}},
		{name: "a long name is cut and cleaned", items: []any{item(map[string]any{"artist": "a\x1b" + strings.Repeat("é", 300)})},
			want: with(func(s *Suggestion) { s.Artist = "a" + strings.Repeat("é", 255) })},
		{name: "a reason and its seed", items: []any{item(map[string]any{"reason": "similar", "seedKind": "track", "seedId": "v1"})},
			want: with(func(s *Suggestion) { s.Reason, s.SeedKind, s.SeedID = "similar", "track", "v1" })},
		{name: "a reason that is no code is left out", items: []any{item(map[string]any{"reason": "because you", "seedKind": "track", "seedId": "v1"})},
			want: []Suggestion{good}},
		{name: "a seed of an unknown kind is left out", items: []any{item(map[string]any{"reason": "server", "seedKind": "genre", "seedId": "rock"})},
			want: with(func(s *Suggestion) { s.Reason = "server" })},
		{name: "a seed id with a control character is left out", items: []any{item(map[string]any{"reason": "similar", "seedKind": "track", "seedId": "a\x00"})},
			want: with(func(s *Suggestion) { s.Reason = "similar" })},
		{name: "row, policy and passed", items: []any{item(map[string]any{"row": 2.0, "policy": 1.0, "passed": true})},
			want: with(func(s *Suggestion) { s.Row, s.Policy, s.Passed = 2, 1, true })},
		{name: "a row and a policy out of range", items: []any{item(map[string]any{"row": -1.0, "policy": 1e9})}, want: []Suggestion{good}},
		{name: "nothing happened", items: []any{item(map[string]any{"shown": false})}},
		{name: "a position out of range", items: []any{item(map[string]any{"position": 1e9})},
			want: with(func(s *Suggestion) { s.Position = -1 })},
		{name: "opened without a position", items: []any{item(map[string]any{"shown": false, "opened": true})},
			want: with(func(s *Suggestion) { s.Shown, s.Opened, s.Position = false, true, -1 })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := suggestionsParam(map[string]any{"items": tc.items})
			if tc.fails {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tc.count > 0 {
				assert.Len(t, got, tc.count)
				return
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestHistoryOverTheSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s := openStore(t)
	r := ipc.NewRegistry()
	var none atomic.Bool
	var told []any
	Register(r, func() *Store {
		if none.Load() {
			return nil
		}
		return s
	}, func(_ string, data any) { told = append(told, data) })
	require.NoError(t, s.Add(ctx, source.Track{Library: "l", ID: "t", Title: "one", AlbumID: "A", Album: "Alpha", Artist: "Ann"}, time.Now()))
	srv := ipc.NewServer(r, ipc.NewBus())
	require.NoError(t, srv.Listen())
	go func() { _ = srv.Serve(ctx) }()
	c, err := net.Dial("unix", srv.SocketPath())
	require.NoError(t, err)
	defer c.Close()
	require.NoError(t, c.SetDeadline(time.Now().Add(testenv.Wait)))
	rd := bufio.NewScanner(c)
	require.True(t, rd.Scan(), "handshake")
	call := func(request string) string {
		_, err := c.Write([]byte(request + "\n"))
		require.NoError(t, err)
		require.True(t, rd.Scan())
		return rd.Text()
	}
	sent := call(`{"id":1,"method":"history.suggested","params":{"items":[{"shelf":"mixes","library":"yt","kind":"artist","id":"UC","artistId":"UC","artist":"X","shown":true}]}}`)
	assert.Contains(t, sent, `"stored":1`)
	assert.Contains(t, call(`{"id":2,"method":"history.suggestedArtists"}`), `{"library":"yt","artistId":"UC","artist":"X","shown":1,"opened":0,"played":0,"rejected":0,"passed":0,"shownDays":1,"openedDays":0,"playedDays":0}`)
	assert.Contains(t, call(`{"id":3,"method":"history.suggested","params":{}}`), `"error":"items is not a list"`)
	// history.clear goes last: the others read what it deletes
	for _, c := range []struct{ method, want string }{
		{`"history.list","params":{"limit":1,"before":0}`, `"title":"one"`},
		{`"history.top","params":{"kind":"album"}`, `"Alpha"`},
		{`"history.recent","params":{"kind":"artist"}`, `"Ann"`},
		{`"history.albums"`, `"Alpha"`},
		{`"history.stats","params":{"days":400}`, `"plays":1`},
		{`"history.clear"`, `"ok":true`},
	} {
		assert.Contains(t, call(`{"id":4,"method":`+c.method+`}`), c.want, c.method)
	}
	assert.Equal(t, []any{map[string]any{"type": "cleared"}}, told)
	none.Store(true)
	assert.Contains(t, call(`{"id":5,"method":"history.list"}`), "history is not available")
}

// Which day a row is of, and who was passed over on it.
func TestOldSuggestionsGoByDaysThatHaveRows(t *testing.T) {
	ctx := context.Background()
	t.Run("rows go once 400 newer days have some, whatever the clock says", func(t *testing.T) {
		s := openStore(t)
		start := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
		put := func(at time.Time, id string) {
			s.now = func() time.Time { return at }
			require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion(id)}))
		}
		days := func() []string { return lines(t, s, "SELECT count(DISTINCT day) || ' ' || min(day) FROM suggestions") }
		for i := range 10 {
			put(start.AddDate(0, 0, i), "a")
		}
		put(start.AddDate(2, 0, 0), "wrong-clock")
		put(start.AddDate(0, 0, 10), "right-again")
		assert.Equal(t, []string{"12 20260310"}, days())
		got, err := s.SuggestedArtists(ctx, 400)
		require.NoError(t, err)
		var ids []string
		for _, a := range got {
			ids = append(ids, a.ArtistID)
		}
		assert.ElementsMatch(t, []string{"UCa", "UCright-again"}, ids, "a day still to come doesn't count")
		for i := 11; i <= 400; i++ {
			put(start.AddDate(0, 0, i), "a")
		}
		assert.Equal(t, []string{"400 20260312"}, days())
	})
	t.Run("the day is that of the listens' zone", func(t *testing.T) {
		s := openStore(t)
		s.loc = time.FixedZone("west", -5*3600)
		s.now = func() time.Time { return time.Date(2026, 3, 11, 2, 0, 0, 0, time.UTC) }
		require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("a")}))
		assert.Equal(t, []string{"20260310"}, lines(t, s, "SELECT day FROM suggestions"))
		got, err := s.SuggestedArtists(ctx, 1)
		require.NoError(t, err)
		assert.Len(t, got, 1)
	})
	t.Run("a taken artist is not passed over", func(t *testing.T) {
		s := openStore(t)
		other := func(s *Suggestion) { s.ID, s.ArtistID, s.Artist = "b", "UCa", "Artist a" }
		require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("a"), suggestion("b", other)}))
		require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("a", wasPassed), suggestion("b", other, wasPlayed), suggestion("c"), suggestion("c", wasPassed)}))
		got, err := s.SuggestedArtists(ctx, 1)
		require.NoError(t, err)
		passed := map[string]int{}
		for _, a := range got {
			passed[a.ArtistID] = a.Passed
		}
		assert.Equal(t, map[string]int{"UCa": 0, "UCc": 1}, passed)
	})
}

// heardAfter is every listen that followed a suggestion from its own shelf and
// reached half of the track: of the suggested track, or of anything played from
// the suggested album, playlist or artist, also on its page. What autoplay
// added after it (flag 1) is left out.
const heardAfter = `SELECT DISTINCT format('%s %s/%s: %s', g.shelf, g.kind, g.id, t.track_id)
	FROM suggestions g
	JOIN sources s ON s.shelf = g.shelf
	JOIN listens l ON l.source = s.id
	JOIN tracks t ON t.id = l.track
	WHERE (g.kind = 'track' AND t.library = g.library AND t.track_id = g.id
			OR g.kind != 'track' AND s.kind = g.kind AND s.library = g.library AND s.ref = g.id)
		AND CAST(strftime('%Y%m%d', l.id / 1000, 'unixepoch', 'localtime') AS INTEGER) >= g.day
		AND l.heard * 2 >= l.duration AND l.flags & 1 = 0
	ORDER BY 1`

func TestASuggestionJoinsTheListensThatFollowed(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	album := Suggestion{Shelf: "new-releases", Library: "l", Kind: "album", ID: "A", Shown: true, Position: 0}
	track := Suggestion{Shelf: "discover", Library: "l", Kind: "track", ID: "b", Shown: true, Position: 1}
	radio := Suggestion{Shelf: "mixes", Library: "l", Kind: "track", ID: "f", Shown: true}
	require.NoError(t, s.Suggested(ctx, []Suggestion{album, track, radio}))
	album.Shown, album.Opened, track.Shown, track.Played, radio.Shown, radio.Played = false, true, false, true, false, true
	require.NoError(t, s.Suggested(ctx, []Suggestion{album, track, radio}))

	for i, l := range []struct {
		track source.Track
		from  player.Origin
		heard float64
	}{
		{trackA, player.Origin{Kind: "album", Library: "l", ID: "A", Shelf: "new-releases"}, 100},                                            // half, from the opened page
		{trackB, player.Origin{Kind: "tracks", Shelf: "discover"}, 60},                                                                       // over half
		{source.Track{Library: "l", ID: "c", Duration: 200}, player.Origin{Kind: "album", Library: "l", ID: "A", Shelf: "new-releases"}, 40}, // skipped
		{source.Track{Library: "l", ID: "d", Duration: 200}, player.Origin{Kind: "album", Library: "l", ID: "A"}, 200},                       // not from the shelf
		{source.Track{Library: "l", ID: "e", Duration: 200}, player.Origin{Kind: "tracks", Shelf: "discover"}, 200},                          // another track of the shelf
		{source.Track{Library: "l", ID: "f", Duration: 200}, player.Origin{Kind: "radio", Library: "l", ID: "f", Shelf: "mixes"}, 200},       // the radio's seed
		{source.Track{Library: "l", ID: "g", Duration: 200}, player.Origin{Kind: "radio", Library: "l", ID: "f", Shelf: "mixes"}, 200},       // what the radio played after it
	} {
		listen := ended(uint64(i+1), l.track, testNow+int64(i), l.heard, player.EndNext)
		listen.Origin = l.from
		require.NoError(t, record(ctx, s, listen))
	}
	auto := ended(20, source.Track{Library: "l", ID: "h", Duration: 200}, testNow+20, 200, player.EndNext)
	auto.Origin, auto.Auto = player.Origin{Kind: "album", Library: "l", ID: "A", Shelf: "new-releases"}, true
	require.NoError(t, record(ctx, s, auto))
	assert.Equal(t, []string{"discover track/b: b", "mixes track/f: f", "new-releases album/A: a"}, lines(t, s, heardAfter))
}

// A removed autoplay pick is a rejection, and its Undo takes it back.
func TestATurnedDownAutoplayPickIsARejection(t *testing.T) {
	ctx := context.Background()
	t.Run("rejections", func(t *testing.T) {
		s := recordStore(t)
		track := source.Track{Library: "yt", ID: "v", Artists: []source.ArtistRef{{ID: "UC", Name: "X"}, {ID: "UC2", Name: "Y"}}}
		why := &player.Why{Mode: player.ContinueSimilar, Seed: source.Ref{Library: "yt", ID: "seed"}, Policy: 3}
		require.NoError(t, s.TurnedDown(ctx, player.TurnedDown{Track: track, Why: why}))
		require.NoError(t, s.TurnedDown(ctx, player.TurnedDown{Track: source.Track{Library: "l", ID: "w", ArtistID: "a", Artist: "Ann"}}))
		require.NoError(t, s.Clear(ctx))
		require.NoError(t, s.TurnedDown(ctx, player.TurnedDown{Track: track, Why: why, Told: time.Now().Add(-time.Hour)}))
		assert.Empty(t, lines(t, s, suggestionRows), "told before the data was deleted")
		require.NoError(t, s.TurnedDown(ctx, player.TurnedDown{Track: track, Why: why}))
		require.NoError(t, s.TurnedDown(ctx, player.TurnedDown{Track: source.Track{Library: "l", ID: "w", ArtistID: "a", Artist: "Ann"}}))
		day := suggestionDay(s.now(), 0)
		assert.Equal(t, []string{
			fmt.Sprintf("%d autoplay yt/v track X shown=0 opened=0 played=0 rejected=1 at=- why=similar:track:yt/seed policy=3", day),
			fmt.Sprintf("%d autoplay l/w track Ann shown=0 opened=0 played=0 rejected=1 at=-", day),
		}, lines(t, s, suggestionRows))
	})
	for _, tc := range []struct {
		name string
		// later is the days between the removal and its Undo.
		later int
	}{{name: "the same day"}, {name: "over midnight", later: 1}} {
		t.Run(tc.name, func(t *testing.T) {
			s := recordStore(t)
			v := player.TurnedDown{Track: source.Track{Library: "yt", ID: "v", ArtistID: "UC", Artist: "X"},
				Why: &player.Why{Mode: player.ContinueSimilar, Signal: "genre", Seed: source.Ref{Library: "nd", ID: "7"}}}
			require.NoError(t, s.TurnedDown(ctx, v))
			day := suggestionDay(s.now().In(time.UTC), 0)
			assert.Equal(t, []string{fmt.Sprintf("%d autoplay yt/v track X shown=0 opened=0 played=0 rejected=1 at=- why=similar-genre:track:nd/7", day)}, lines(t, s, suggestionRows))
			now := s.now()
			s.now = func() time.Time { return now.AddDate(0, 0, tc.later) }
			v.Undone = true
			require.NoError(t, s.TurnedDown(ctx, v))
			assert.Empty(t, lines(t, s, suggestionRows))
			require.NoError(t, s.TurnedDown(ctx, v))
			assert.Empty(t, lines(t, s, suggestionRows))
		})
	}
}
