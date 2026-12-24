package history

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
)

const testNow = int64(1_800_000_000)

var (
	trackA = source.Track{Library: "l", ID: "a", Title: "a", AlbumID: "A", Album: "Alpha", Artist: "Ann", Genre: "Rock", Duration: 200}
	trackB = source.Track{Library: "l", ID: "b", Title: "b", AlbumID: "B", Album: "Beta", Artist: "Bob", Genre: "Jazz", Duration: 100}
)

func recordStore(t *testing.T) *Store {
	t.Helper()
	s := openStore(t)
	s.now = func() time.Time { return time.Unix(testNow, 0) }
	s.loc = time.UTC
	return s
}

// rows is every listen as stored, one line each.
func rows(t *testing.T, s *Store) []string {
	t.Helper()
	res, err := s.db.QueryContext(context.Background(), `SELECT format('%s %d %d counted=%d heard=%s %s-%s/%s began=%s ended=%s flags=%d off=%s src=%s',
			t.track_id, l.id / 1000, l.id % 1000, l.counted, ifnull(l.heard, '?'), ifnull(l.start_pos, '?'), ifnull(l.end_pos, '?'), ifnull(l.duration, '?'),
			ifnull(l.began, '?'), ifnull(l.ended, '?'), l.flags, ifnull(l.utc_offset, '?'), ifnull(s.kind || ':' || s.name, '?'))
		FROM listens l JOIN tracks t ON t.id = l.track LEFT JOIN sources s ON s.id = l.source ORDER BY l.id`)
	require.NoError(t, err)
	defer res.Close()
	var out []string
	for res.Next() {
		var line string
		require.NoError(t, res.Scan(&line))
		out = append(out, line)
	}
	require.NoError(t, res.Err())
	return out
}

func tables(t *testing.T, s *Store) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, table := range []string{"listens", "tracks", "sources", "reactions", "releases"} {
		var n int
		require.NoError(t, s.db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&n))
		out[table] = n
	}
	return out
}

// ended is a listen that is over; counted as the player would have it.
func ended(seq uint64, tr source.Track, start int64, heard float64, how string) player.Listen {
	return player.Listen{Seq: seq, Track: tr, Start: start, Heard: heard, To: heard, Duration: tr.Duration,
		Began: player.BeganPicked, End: how, Counted: heard >= tr.Duration/2}
}

func TestAListenIsOneRow(t *testing.T) {
	ctx := context.Background()
	album := player.Origin{Kind: "playlist", Library: "l", ID: "p", Name: "Evening"}
	running := player.Listen{Seq: 1, Track: trackA, Start: testNow - 500, Heard: 100, To: 100, Duration: 200, Began: player.BeganNext, Origin: album, Shuffle: true, Auto: true, Counted: true}
	done := running
	done.Heard, done.To, done.End, done.Cast = 150.4, 199.6, player.EndPlayed, true
	for _, tc := range []struct {
		name  string
		tell  []player.Listen
		want  []string
		plays int
	}{
		{name: "stored when it counts", tell: []player.Listen{running},
			want: []string{"a 1799999500 0 counted=1 heard=? 0-?/200 began=3 ended=? flags=5 off=0 src=playlist:Evening"}, plays: 1},
		{name: "completed when it ends", tell: []player.Listen{running, done},
			want: []string{"a 1799999500 0 counted=1 heard=150 0-200/200 began=3 ended=1 flags=13 off=0 src=playlist:Evening"}, plays: 1},
		{name: "stored at its end when it never counted", tell: []player.Listen{ended(2, trackA, testNow, 12, player.EndNext)},
			want: []string{"a 1800000000 0 counted=0 heard=12 0-12/200 began=1 ended=2 flags=0 off=0 src=?"}},
		{name: "stored whole at its end when the count was lost", tell: []player.Listen{done},
			want: []string{"a 1799999500 0 counted=1 heard=150 0-200/200 began=3 ended=1 flags=13 off=0 src=playlist:Evening"}, plays: 1},
		{name: "two begun in one second", tell: []player.Listen{ended(1, trackA, testNow, 150, player.EndNext), ended(2, trackB, testNow, 60, player.EndNext)},
			want: []string{
				"a 1800000000 0 counted=1 heard=150 0-150/200 began=1 ended=2 flags=0 off=0 src=?",
				"b 1800000000 1 counted=1 heard=60 0-60/100 began=1 ended=2 flags=0 off=0 src=?",
			}, plays: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := recordStore(t)
			for _, l := range tc.tell {
				require.NoError(t, record(ctx, s, l))
			}
			assert.Equal(t, tc.want, rows(t, s))
			list, err := s.List(ctx, 10, 0)
			require.NoError(t, err)
			assert.Len(t, list, tc.plays)
			shown := []source.Track{trackA, trackB}
			s.Annotate(shown)
			assert.Equal(t, tc.plays, shown[0].PlayCount+shown[1].PlayCount)
		})
	}
}

// A listen that didn't count is in none of the answers about plays.
func TestASkipIsNoPlay(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	require.NoError(t, record(ctx, s, ended(1, trackA, testNow-3000, 200, player.EndPlayed)))
	before := answers(t, s)
	stats, err := s.Stats(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(200), stats.Listened)

	for i, how := range []string{player.EndNext, player.EndPick, player.EndStopped, player.EndPrevious} {
		require.NoError(t, record(ctx, s, ended(uint64(i+2), trackB, testNow-2000+int64(i), 10, how)))
	}

	assert.Equal(t, before, answers(t, s), "history, top, recent, albums, statistics and counts")
	stats, err = s.Stats(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(240), stats.Listened)
	assert.Equal(t, 2, stats.Skipped, "next and another pick")

	// a server's count isn't raised by skips either
	_, err = s.db.ExecContext(ctx, `INSERT INTO server_counts VALUES ('l', 'b', 4, 10, 10, 1, '{"library":"l","id":"b"}')`)
	require.NoError(t, err)
	var after int
	require.NoError(t, s.db.QueryRowContext(ctx, strings.Replace(serverQuery(source.ItemTrack), "c.track_id, c.count, c.last, ", "", 1), "l").Scan(&after))
	assert.Zero(t, after)
}

// The newest snapshot of a track is the one shown, and its plays go with it to
// another album.
func TestATrackKeepsItsNewestSnapshot(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	require.NoError(t, record(ctx, s, ended(1, trackA, testNow-100, 200, player.EndPlayed)))
	retagged := trackA
	retagged.Title, retagged.AlbumID, retagged.PlayCount = "A", "B", 7
	require.NoError(t, record(ctx, s, ended(2, retagged, testNow-50, 5, player.EndNext)))

	list, err := s.List(ctx, 10, 0)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "A", list[0].Track.Title)
	assert.Zero(t, list[0].Track.PlayCount)
	albums := []source.Album{{Library: "l", ID: "A"}, {Library: "l", ID: "B"}}
	s.Annotate(albums)
	assert.Equal(t, 0, albums[0].PlayCount)
	assert.Equal(t, 1, albums[1].PlayCount)
}

func TestClearAndPruneLeaveNothingBehind(t *testing.T) {
	ctx := context.Background()
	old, recent := testNow-400*24*3600, testNow-100
	yes := true
	fill := func(s *Store) {
		a := ended(1, trackA, old, 150, player.EndNext)
		a.Origin = player.Origin{Kind: "album", Library: "l", ID: "A"}
		require.NoError(t, record(ctx, s, a))
		b := ended(2, trackB, recent, 10, player.EndNext)
		b.Origin = player.Origin{Kind: "tracks"}
		require.NoError(t, record(ctx, s, b))
		require.NoError(t, s.React(ctx, ipc.Reaction{Library: "l", Kind: "artist", ID: "x", Favorite: &yes}))
		require.NoError(t, s.SeenReleases(ctx, "l", "x", []string{"r1"}))
	}

	t.Run("clear", func(t *testing.T) {
		s := recordStore(t)
		fill(s)
		running := ended(3, trackA, testNow, 150, "")
		require.NoError(t, record(ctx, s, running))
		require.NoError(t, s.Clear(ctx))
		running.End = player.EndPlayed
		require.NoError(t, record(ctx, s, running))
		assert.Equal(t, map[string]int{"listens": 0, "tracks": 0, "sources": 0, "reactions": 0, "releases": 0}, tables(t, s),
			"nor does the running listen come back when it ends")
	})

	t.Run("prune", func(t *testing.T) {
		s := recordStore(t)
		fill(s)
		require.NoError(t, s.Prune(ctx, 12))
		assert.Equal(t, map[string]int{"listens": 1, "tracks": 1, "sources": 1, "reactions": 1, "releases": 2}, tables(t, s))
		albums := []source.Album{{Library: "l", ID: "A"}}
		s.Annotate(albums)
		assert.Zero(t, albums[0].PlayCount)
	})
}

func TestReactionsAreTheChangesTheUserMade(t *testing.T) {
	ctx := context.Background()
	yes, no := true, false
	four := 4
	s := recordStore(t)
	react := func(r ipc.Reaction) {
		r.Library, r.Kind, r.ID = "l", "track", cmpID(r.ID)
		require.NoError(t, s.React(ctx, r))
	}
	react(ipc.Reaction{Favorite: &yes})
	react(ipc.Reaction{Favorite: &yes})
	react(ipc.Reaction{Rating: &four})
	react(ipc.Reaction{Favorite: &no})
	react(ipc.Reaction{Favorite: &yes})
	react(ipc.Reaction{ID: "other", Favorite: &yes})

	res, err := s.db.QueryContext(ctx, "SELECT format('%d %s %s %s=%d', at, kind, id, what, value) FROM reactions ORDER BY rowid")
	require.NoError(t, err)
	defer res.Close()
	var got []string
	for res.Next() {
		var line string
		require.NoError(t, res.Scan(&line))
		got = append(got, strings.TrimPrefix(line, fmt.Sprint(testNow)+" "))
	}
	assert.Equal(t, []string{"track a favorite=1", "track a rating=4", "track a favorite=0", "track a favorite=1", "track other favorite=1"}, got)
}

func cmpID(id string) string {
	if id == "" {
		return "a"
	}
	return id
}

func TestReleasesOutBeforeAnArtistWasFirstReadAreNeverNew(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	now := testNow
	s.now = func() time.Time { return time.Unix(now, 0) }
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", []string{"old1", "old2"}))
	require.NoError(t, s.SeenReleases(ctx, "yt", "quiet", nil))
	now += 3600
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", []string{"new", "old1", "old2"}))
	require.NoError(t, s.SeenReleases(ctx, "yt", "quiet", []string{"debut"}))
	require.NoError(t, s.SeenReleases(ctx, "yt", "bob", []string{"bobs"}))

	res, err := s.db.QueryContext(ctx, "SELECT format('%s %s %d baseline=%d', artist_id, album_id, first_seen - ?, baseline) FROM releases WHERE album_id != '' ORDER BY artist_id, album_id", testNow)
	require.NoError(t, err)
	defer res.Close()
	var got []string
	for res.Next() {
		var line string
		require.NoError(t, res.Scan(&line))
		got = append(got, line)
	}
	assert.Equal(t, []string{"ann new 3600 baseline=0", "ann old1 0 baseline=1", "ann old2 0 baseline=1", "bob bobs 3600 baseline=1", "quiet debut 3600 baseline=0"}, got)
}

// The offset is the one the zone had when the listen began, summer time
// included.
func TestAListenKeepsItsOffsetFromUTC(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		zone  string
		start int64
		want  string
	}{
		{"Europe/Berlin", 1_800_000_000, "off=60"},
		{"Europe/Berlin", 1_815_000_000, "off=120"},
		{"America/New_York", 1_800_000_000, "off=-300"},
		{"Asia/Kolkata", 1_800_000_000, "off=330"},
	} {
		t.Run(fmt.Sprint(tc.zone, " ", tc.want), func(t *testing.T) {
			s := recordStore(t)
			loc, err := time.LoadLocation(tc.zone)
			require.NoError(t, err)
			s.loc = loc
			require.NoError(t, record(ctx, s, ended(1, trackA, tc.start, 150, player.EndNext)))
			assert.Contains(t, rows(t, s)[0], tc.want+" ")
		})
	}
}

func TestImport(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	var told []any
	s.Announce(func(_ string, data any) { told = append(told, data) })
	require.NoError(t, record(ctx, s, ended(1, trackA, testNow-5000, 150, player.EndNext)))

	offset := 120
	theirs := trackA
	theirs.Title = "their title"
	long := source.Track{Library: "yt", ID: "long", AlbumID: "L"}
	short := source.Track{Library: "yt", ID: "short", Duration: 20}
	older := source.Track{Library: "yt", ID: "c", Title: "older", AlbumID: "C", Duration: 100}
	newer := older
	newer.Title = "newer"
	listens := []Imported{
		{Track: theirs, StartedAt: testNow - 9000, Offset: &offset, Heard: 99},
		{Track: theirs, StartedAt: testNow - 8000, Heard: 100.4},
		// the one this device recorded itself
		{Track: theirs, StartedAt: testNow - 5000, Heard: 200},
		{Track: older, StartedAt: testNow - 7000, Heard: 50},
		{Track: newer, StartedAt: testNow - 6000, Heard: 49},
		{Track: long, StartedAt: testNow - 4000, Heard: 239},
		{Track: long, StartedAt: testNow - 3000, Heard: 240},
		{Track: short, StartedAt: testNow - 2000, Heard: 20},
		{Track: long, StartedAt: testNow - 2000, Heard: 0.5},
		{Track: long, StartedAt: 0, Heard: 300},
		{Track: source.Track{ID: "nolibrary"}, StartedAt: testNow, Heard: 300},
	}
	marks := []ImportedMark{
		{At: testNow - 100, Library: "yt", Kind: "track", ID: "long"},
		{At: testNow - 100, Library: "yt", Kind: "track", ID: "long"},
		{At: testNow - 100, Library: "yt", Kind: "planet", ID: "x"},
	}

	added, err := s.Import(ctx, listens, marks)
	require.NoError(t, err)
	assert.Equal(t, 7, added)
	want := []string{
		"a 1799991000 0 counted=0 heard=99 ?-?/200 began=? ended=? flags=32 off=120 src=?",
		"a 1799992000 0 counted=1 heard=100 ?-?/200 began=? ended=? flags=32 off=? src=?",
		"c 1799993000 0 counted=1 heard=50 ?-?/100 began=? ended=? flags=32 off=? src=?",
		"c 1799994000 0 counted=0 heard=49 ?-?/100 began=? ended=? flags=32 off=? src=?",
		"a 1799995000 0 counted=1 heard=150 0-150/200 began=1 ended=2 flags=0 off=0 src=?",
		"long 1799996000 0 counted=0 heard=239 ?-?/? began=? ended=? flags=32 off=? src=?",
		"long 1799997000 0 counted=1 heard=240 ?-?/? began=? ended=? flags=32 off=? src=?",
		"short 1799998000 0 counted=0 heard=20 ?-?/20 began=? ended=? flags=32 off=? src=?",
	}
	assert.Equal(t, want, rows(t, s))
	assert.Equal(t, []any{map[string]any{"type": "imported"}}, told)
	shown := []source.Track{trackA, older, long}
	s.Annotate(shown)
	assert.Equal(t, []int{2, 1, 1}, []int{shown[0].PlayCount, shown[1].PlayCount, shown[2].PlayCount})
	list, err := s.List(ctx, 10, 0)
	require.NoError(t, err)
	var titles []string
	for _, p := range list {
		titles = append(titles, p.Track.Title)
	}
	assert.Equal(t, []string{"", "a", "newer", "a"}, titles, "our snapshot stays; a new track gets the newest of theirs")

	added, err = s.Import(ctx, listens, marks)
	require.NoError(t, err)
	assert.Zero(t, added)
	assert.Equal(t, want, rows(t, s))
	assert.Equal(t, 1, tables(t, s)["reactions"])
	assert.Len(t, told, 1, "nothing new, nothing to tell")

	// an imported mark is not the current value a later one of ours repeats
	yes := true
	require.NoError(t, s.React(ctx, ipc.Reaction{Library: "yt", Kind: "track", ID: "long", Favorite: &yes}))
	assert.Equal(t, 2, tables(t, s)["reactions"])

	_, err = s.Import(ctx, make([]Imported, maxImport+1), nil)
	assert.Error(t, err)
}

// The same track arrives with and without its album: what is known stays, and
// a real change wins.
func TestAPoorerSnapshotTakesNothingAway(t *testing.T) {
	ctx := context.Background()
	full := source.Track{Library: "l", ID: "a", Title: "a", AlbumID: "A", Album: "Alpha", AlbumArtist: "Ann", Artist: "Ann", ArtistID: "ann",
		Artists: []source.ArtistRef{{ID: "ann", Name: "Ann"}}, Genre: "Rock", Year: 2001, TrackNo: 3, CoverID: "c", Duration: 200}
	bare := source.Track{Library: "l", ID: "a", Title: "a", Artist: "Ann"}
	renamed := bare
	renamed.Title, renamed.Genre = "a (remaster)", "Pop"
	moved := bare
	moved.AlbumID, moved.Album = "B", "Beta"
	movedWant := full
	movedWant.AlbumID, movedWant.Album, movedWant.AlbumArtist, movedWant.Year, movedWant.TrackNo, movedWant.CoverID = "B", "Beta", "", 0, 0, ""
	otherArtist := bare
	otherArtist.Artist = "Bea"
	otherWant := full
	otherWant.Artist, otherWant.ArtistID, otherWant.Artists = "Bea", "", nil
	renamedWant := full
	renamedWant.Title, renamedWant.Genre = "a (remaster)", "Pop"
	// albums only their names tell apart
	one := source.Track{Library: "l", ID: "a", Title: "a", Album: "One", AlbumArtist: "Ann", CoverID: "c1", Year: 2001, Duration: 200}
	two := source.Track{Library: "l", ID: "a", Title: "a", Album: "Two", Duration: 200}
	t.Run("another album without ids takes nothing of the first", func(t *testing.T) {
		s := recordStore(t)
		require.NoError(t, record(ctx, s, ended(1, one, testNow-20, 200, player.EndPlayed)))
		require.NoError(t, record(ctx, s, ended(2, two, testNow-10, 200, player.EndPlayed)))
		list, err := s.List(ctx, 1, 0)
		require.NoError(t, err)
		assert.Equal(t, two, list[0].Track)
	})
	for _, tc := range []struct {
		name string
		then source.Track
		want source.Track
	}{
		{"without its album and details", bare, full},
		{"renamed", renamed, renamedWant},
		{"on another album", moved, movedWant},
		{"by someone else", otherArtist, otherWant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := recordStore(t)
			for i := range 5 {
				require.NoError(t, record(ctx, s, ended(uint64(i+1), full, testNow-1000+int64(i), 200, player.EndPlayed)))
			}
			// a skip, and a play that counts
			skip := ended(6, tc.then, testNow-10, 2, player.EndNext)
			skip.Counted = false
			require.NoError(t, record(ctx, s, skip))
			play := ended(7, tc.then, testNow-5, 200, player.EndPlayed)
			play.Counted = true
			require.NoError(t, record(ctx, s, play))
			list, err := s.List(ctx, 1, 0)
			require.NoError(t, err)
			assert.Equal(t, tc.want, list[0].Track)
			albums := []source.Album{{Library: "l", ID: tc.want.AlbumID}}
			s.Annotate(albums)
			assert.Equal(t, 6, albums[0].PlayCount)
			require.NoError(t, s.reload(ctx))
			after := []source.Album{{Library: "l", ID: tc.want.AlbumID}}
			s.Annotate(after)
			assert.Equal(t, albums, after, "the counts in memory are those of the database")
		})
	}
}

// A write that failed can be repeated: the listen stays one row.
func TestAFailedWriteIsRepeatable(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	rename := func(from, to string) {
		_, err := s.db.ExecContext(ctx, "ALTER TABLE "+from+" RENAME TO "+to)
		require.NoError(t, err)
	}
	l := ended(1, trackA, testNow, 150, "")
	require.NoError(t, record(ctx, s, l))
	l.End = player.EndPlayed
	rename("listens", "away")
	require.Error(t, record(ctx, s, l))
	rename("away", "listens")
	require.NoError(t, record(ctx, s, l))
	assert.Equal(t, []string{"a 1800000000 0 counted=1 heard=150 0-150/200 began=1 ended=1 flags=0 off=0 src=?"}, rows(t, s))
}

func TestOnlyPlaysFromBeforeListeningTimeCountAsTheirLength(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	// still running: nothing heard is known yet
	require.NoError(t, record(ctx, s, ended(1, trackA, testNow-10, 150, "")))
	_, err := s.db.ExecContext(ctx, "INSERT INTO listens (id, track, counted, flags) VALUES (?, 1, 1, 0)", firstID(testNow-20))
	require.NoError(t, err)
	stats, err := s.Stats(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(200), stats.Listened)
	assert.Equal(t, 2, stats.Plays)
}

func imported(id string, at int64, heard float64) Imported {
	return Imported{Track: source.Track{Library: "yt", ID: id, Duration: 100}, StartedAt: at, Heard: heard}
}

func TestAnImportOfManyChunks(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	var listens []Imported
	var marks []ImportedMark
	for i := range 2*importChunk + 1 {
		listens = append(listens, imported(fmt.Sprint(i%10), testNow-int64(i), 60))
		marks = append(marks, ImportedMark{At: testNow, Library: "yt", Kind: "track", ID: fmt.Sprint(i)})
	}
	added, err := s.Import(ctx, listens, marks)
	require.NoError(t, err)
	assert.Equal(t, len(listens), added)
	assert.Equal(t, len(listens), tables(t, s)["listens"])
	assert.Equal(t, len(marks), tables(t, s)["reactions"])
	shown := []source.Track{{Library: "yt", ID: "0"}}
	s.Annotate(shown)
	assert.Equal(t, importChunk/5+1, shown[0].PlayCount)
}

// Deleting the history ends an import under way: it doesn't bring rows back.
func TestClearStopsAnImport(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	s.writing.Lock()
	cleared := s.cleared
	s.writing.Unlock()
	require.NoError(t, s.Clear(ctx))
	ran := false
	err := s.importTx(ctx, cleared, func(*sql.Tx) (func(), error) { ran = true; return func() {}, nil })
	assert.Error(t, err)
	assert.False(t, ran)
}

// Sources with day-only dates put many listens into one second.
func TestOneSecondHoldsAThousandListens(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	listens := []Imported{imported("after", testNow+1, 60)}
	for i := range perSecond + 2 {
		listens = append(listens, imported(fmt.Sprint(i), testNow, 60))
	}
	added, err := s.Import(ctx, listens, nil)
	require.NoError(t, err)
	assert.Equal(t, perSecond+1, added, "the rest of the full second is left out")
	require.NoError(t, record(ctx, s, ended(1, trackA, testNow, 150, player.EndPlayed)))
	assert.Equal(t, perSecond+1, tables(t, s)["listens"], "as is a listen of our own there")

	// a free id within the second is used, not the next second's
	s = recordStore(t)
	_, err = s.db.ExecContext(ctx, "INSERT INTO listens (id, track, counted, flags) VALUES (?, 1, 1, 0)", firstID(testNow)+perSecond-1)
	require.NoError(t, err)
	require.NoError(t, record(ctx, s, ended(1, trackA, testNow, 150, player.EndPlayed)))
	assert.Contains(t, rows(t, s)[0], fmt.Sprintf("a %d 0 ", testNow))
}

func TestOddNumbersDontStopAnImport(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	with := func(id string, change func(*Imported)) Imported {
		l := imported(id, testNow, 300)
		change(&l)
		return l
	}
	added, err := s.Import(ctx, []Imported{
		with("inf", func(l *Imported) { l.Track.Duration = math.Inf(1) }),
		with("nan", func(l *Imported) { l.Track.Duration = math.NaN() }),
		with("huge", func(l *Imported) { l.Track.Duration = 1e300 }),
		with("gain", func(l *Imported) { gain := math.NaN(); l.Track.ReplayGain = &source.ReplayGain{Track: &gain} }),
		with("heard", func(l *Imported) { l.Heard = math.NaN() }),
		imported("ok", testNow, 60),
	}, []ImportedMark{{At: math.MaxInt64, Library: "yt", Kind: "track", ID: "ok"}})
	require.NoError(t, err)
	assert.Equal(t, 4, added)
	var durations int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(duration) FROM listens").Scan(&durations))
	assert.Equal(t, 1, durations)
	assert.Zero(t, tables(t, s)["reactions"])
}

// An app may have stored the time of a mark as local time once and as UTC
// later.
func TestImportedMarksWithinADayAreOne(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	told := 0
	s.Announce(func(string, any) { told++ })
	yes := true
	require.NoError(t, s.React(ctx, ipc.Reaction{Library: "yt", Kind: "track", ID: "a", Favorite: &yes}))
	mark := func(at int64) int {
		_, err := s.Import(ctx, nil, []ImportedMark{{At: at, Library: "yt", Kind: "track", ID: "a"}})
		require.NoError(t, err)
		return tables(t, s)["reactions"]
	}
	assert.Equal(t, 2, mark(testNow), "our own mark is another one")
	assert.Equal(t, 2, mark(testNow+2*3600))
	assert.Equal(t, 2, mark(testNow-24*3600))
	assert.Equal(t, 1, told, "nothing added, nothing told")
	assert.Equal(t, 3, mark(testNow+24*3600+1))
}

// An import is stored in chunks: an error keeps those before it, and the rest
// comes with the next try.
func TestAFailedImportKeepsItsEarlierChunks(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	told := 0
	s.Announce(func(string, any) { told++ })
	var listens []Imported
	for i := range importChunk + 1 {
		listens = append(listens, imported("a", testNow-int64(i), 60))
	}
	// the oldest, stored last
	listens[importChunk].Heard = 99
	_, err := s.db.ExecContext(ctx, "CREATE TRIGGER broken BEFORE INSERT ON listens WHEN NEW.heard = 99 BEGIN SELECT RAISE(ABORT, 'broken'); END")
	require.NoError(t, err)

	added, err := s.Import(ctx, listens, nil)
	assert.Error(t, err)
	assert.Equal(t, importChunk, added)
	assert.Equal(t, importChunk, tables(t, s)["listens"])
	assert.Equal(t, 1, told)

	_, err = s.db.ExecContext(ctx, "DROP TRIGGER broken")
	require.NoError(t, err)
	added, err = s.Import(ctx, listens, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, added)
}

// What was told before the history was deleted, and only now gets written,
// stays deleted.
func TestAListenToldBeforeAClearIsNotStored(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	before := ended(1, trackA, testNow-10, 150, player.EndNext)
	before.Told = time.Now()
	counted := ended(2, trackB, testNow-5, 60, "")
	counted.Told = before.Told
	require.NoError(t, s.Clear(ctx))
	require.NoError(t, record(ctx, s, before))
	require.NoError(t, record(ctx, s, counted))
	counted.End, counted.Told = player.EndPlayed, time.Now()
	require.NoError(t, record(ctx, s, counted))
	assert.Empty(t, rows(t, s))

	yes := true
	reaction := ipc.Reaction{Library: "l", Kind: "track", ID: "a", Favorite: &yes, Told: before.Told}
	require.NoError(t, s.React(ctx, reaction))
	assert.Zero(t, tables(t, s)["reactions"])
	reaction.Told = time.Now()
	require.NoError(t, s.React(ctx, reaction))
	assert.Equal(t, 1, tables(t, s)["reactions"])

	later := ended(3, trackA, testNow, 150, player.EndNext)
	later.Told = time.Now()
	require.NoError(t, record(ctx, s, later))
	assert.Len(t, rows(t, s), 1)
}
