package history

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestPlaysCountAndAge(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }

	a1 := source.Track{Library: "l", ID: "a1", AlbumID: "A", Album: "Alpha", Title: "one"}
	a2 := source.Track{Library: "l", ID: "a2", AlbumID: "A", Album: "Alpha", Title: "two"}
	b1 := source.Track{Library: "l", ID: "b1", AlbumID: "B", Album: "Beta", Title: "three"}
	plays := []struct {
		t   source.Track
		ago time.Duration
	}{
		{b1, 3 * time.Hour}, {a1, 2 * time.Hour}, {a2, time.Hour}, {a1, 30 * time.Minute},
	}
	for _, p := range plays {
		require.NoError(t, s.Add(ctx, p.t, now.Add(-p.ago)))
	}

	top, err := s.Top(ctx, source.ItemTrack, 10, false)
	require.NoError(t, err)
	require.Len(t, top, 3)
	assert.Equal(t, "a1", top[0].Track.ID)
	assert.Equal(t, 2, top[0].Count)

	albums, err := s.Top(ctx, source.ItemAlbum, 10, false)
	require.NoError(t, err)
	assert.Equal(t, "A", albums[0].Album.ID)
	assert.Equal(t, 3, albums[0].Count)

	recent, err := s.Top(ctx, source.ItemTrack, 10, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"a1", "a2", "b1"}, []string{recent[0].Track.ID, recent[1].Track.ID, recent[2].Track.ID})

	page, err := s.List(ctx, 2, 0)
	require.NoError(t, err)
	require.Len(t, page, 2)
	rest, err := s.List(ctx, 10, page[1].PlayedAt)
	require.NoError(t, err)
	assert.Equal(t, []string{"a1", "b1"}, []string{rest[0].Track.ID, rest[1].Track.ID}, "paging with before continues after the last item")

	album := source.Album{Library: "l", ID: "A", Tracks: []source.Track{a1, a2}}
	s.Annotate(&album)
	assert.Equal(t, 3, album.PlayCount)
	assert.Equal(t, 2, album.Tracks[0].PlayCount)
	assert.Equal(t, now.Add(-30*time.Minute).Unix(), album.Tracks[0].LastPlayed)

	require.NoError(t, s.Clear(ctx))
	s.Annotate(&album)
	assert.Zero(t, album.PlayCount)
}

func TestPlayedAlbumsListsEachAlbumOnce(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	now := time.Unix(1_800_000_000, 0)
	for i, tr := range []source.Track{
		{Library: "l", ID: "a1", AlbumID: "A", Album: "Alpha", AlbumArtist: "Ann", Artist: "Ann"},
		{Library: "l", ID: "a2", AlbumID: "A", Album: "Alpha", AlbumArtist: "Ann", Artist: "Ann"},
		{Library: "l", ID: "b1", AlbumID: "B", Album: "Beta", Artist: "Bob"},
		{Library: "l", ID: "loose", Title: "no album"},
	} {
		require.NoError(t, s.Add(ctx, tr, now.Add(time.Duration(i)*time.Minute)))
	}

	got, err := s.PlayedAlbums(ctx)
	require.NoError(t, err)

	assert.ElementsMatch(t, []PlayedAlbum{{"l", "A", "Alpha", "Ann"}, {"l", "B", "Beta", "Bob"}}, got)
}

func TestAnnotateKeepsServerCounts(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	s.Server = func(lib string) bool { return lib == "srv" }
	local := source.Track{Library: "loc", ID: "a"}
	remote := source.Track{Library: "srv", ID: "b", PlayCount: 7, LastPlayed: 100}
	require.NoError(t, s.Add(ctx, local, time.Unix(50, 0)))
	require.NoError(t, s.Add(ctx, remote, time.Unix(60, 0)))
	got := []source.Track{local, remote}
	s.Annotate(got)
	assert.Equal(t, 1, got[0].PlayCount)
	assert.Equal(t, 7, got[1].PlayCount)
	assert.Equal(t, int64(100), got[1].LastPlayed)
}

// jellyfinLike lists all its played tracks; subsonicLike pages its tracks
// and lists the recently played ones.
type jellyfinLike struct {
	source.Source
	tracks []source.Track
	calls  atomic.Int32
}

func (f *jellyfinLike) Library() source.Library { return source.Library{ID: "jf"} }
func (f *jellyfinLike) PlayStats(context.Context) ([]source.Track, error) {
	f.calls.Add(1)
	return f.tracks, nil
}

type subsonicLike struct {
	source.Source
	mu     sync.Mutex
	all    []source.Track
	recent []source.Track
	pages  int
}

func (f *subsonicLike) Library() source.Library { return source.Library{ID: "nd"} }
func (f *subsonicLike) RecentPlays(context.Context) ([]source.Track, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.recent, nil
}
func (f *subsonicLike) TrackPage(_ context.Context, q source.TrackQuery) (source.TrackPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pages++
	return source.TrackPage{Total: len(f.all), Tracks: source.Window(f.all, q.Offset, q.Limit)}, nil
}

func TestTopMergesServerCounts(t *testing.T) {
	pagePause = 0
	ctx := context.Background()
	s := openStore(t)
	// atomic: a background full read reads the clock while the test moves it
	var clock atomic.Int64
	clock.Store(1_800_000_000)
	s.now = func() time.Time { return time.Unix(clock.Load(), 0) }
	now := s.now()
	day := int64(24 * 3600)
	ann := []source.ArtistRef{{ID: "ann", Name: "Ann"}}
	duo := []source.ArtistRef{{ID: "ann", Name: "Ann"}, {ID: "bob", Name: "Bob"}}
	jf := &jellyfinLike{tracks: []source.Track{
		{Library: "jf", ID: "old", AlbumID: "X", Artists: ann, PlayCount: 40, LastPlayed: now.Unix() - 200*day},
		// the server's 5 hold the plays scrobbled from here before the read
		{Library: "jf", ID: "both", AlbumID: "Y", Artists: duo, PlayCount: 5, LastPlayed: now.Unix() - 2*day},
	}}
	// 1200 songs, every 100th played: the full read pages through all of them
	nd := &subsonicLike{}
	for i := range 1200 {
		tr := source.Track{Library: "nd", ID: fmt.Sprint("s", i), AlbumID: "Z"}
		if i%100 == 0 {
			tr.PlayCount = 2
		}
		nd.all = append(nd.all, tr)
	}
	s.Sources = func(context.Context) ([]source.Source, error) { return []source.Source{jf, nd}, nil }
	local := source.Track{Library: "loc", ID: "l1", AlbumID: "L", Artists: []source.ArtistRef{{ID: "cy", Name: "Cy"}}}
	for _, ago := range []int64{3, 2, 1} {
		require.NoError(t, s.Add(ctx, local, time.Unix(now.Unix()-ago*day, 0)))
	}
	require.NoError(t, s.Add(ctx, jf.tracks[1], time.Unix(now.Unix()-3*day, 0)))

	counts := func(kind string) map[string]int {
		top, err := s.Top(ctx, kind, 500, false)
		require.NoError(t, err)
		out := map[string]int{}
		for _, c := range top {
			switch {
			case c.Track != nil:
				out[c.Track.ID] = c.Count
			case c.Album != nil:
				out[c.Album.ID] = c.Count
			default:
				out[c.Artist.ID] = c.Count
			}
		}
		return out
	}
	require.Eventually(t, func() bool { return len(counts(source.ItemTrack)) == 3+12 }, testenv.Wait, 10*time.Millisecond,
		"the full read stores every played song")
	tracks := counts(source.ItemTrack)
	assert.Equal(t, 40, tracks["old"], "a server count as it is")
	assert.Equal(t, 5, tracks["both"], "the server count already holds the scrobbled local play")
	assert.Equal(t, 3, tracks["l1"])
	assert.Equal(t, map[string]int{"ann": 45, "bob": 5, "cy": 3}, counts(source.ItemArtist), "a track counts for each artist")
	assert.Equal(t, map[string]int{"X": 40, "Y": 5, "L": 3, "Z": 24}, counts(source.ItemAlbum))

	require.NoError(t, s.Add(ctx, jf.tracks[1], now))
	assert.Equal(t, 6, counts(source.ItemTrack)["both"], "a play after the read adds to the stored server count")
	assert.Equal(t, int32(1), jf.calls.Load(), "server counts are refreshed at most every 15 minutes")

	nd.mu.Lock()
	pages := nd.pages
	nd.recent = []source.Track{{Library: "nd", ID: "s5", AlbumID: "Z", PlayCount: 1}}
	nd.mu.Unlock()
	clock.Add(int64(20 * time.Minute / time.Second))
	require.Eventually(t, func() bool { return counts(source.ItemTrack)["s5"] == 1 }, testenv.Wait, 10*time.Millisecond,
		"the recent refresh adds a newly played song")
	nd.mu.Lock()
	assert.Equal(t, pages, nd.pages, "no second full read the same day")
	nd.mu.Unlock()
}

func TestRefreshRunsOnceWhenAnotherEndsBeforeTheClaim(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	// The first clock read is the late caller's due check: it holds there
	// until the other caller has run.
	var reads atomic.Int32
	checked, release := make(chan struct{}), make(chan struct{})
	s.now = func() time.Time {
		if reads.Add(1) == 1 {
			close(checked)
			<-release
		}
		return time.Unix(1_800_000_000, 0)
	}
	var runs atomic.Int32
	refresh := func() {
		s.refresh(ctx, "nd", refreshFull, fullEvery, fullRetry, time.Minute, func(context.Context) error {
			runs.Add(1)
			return nil
		})
	}
	late := make(chan struct{})
	go func() { defer close(late); refresh() }()
	<-checked
	first := make(chan struct{})
	go func() { defer close(first); refresh() }()
	// The first caller either runs or waits for the late one's slot.
	select {
	case <-first:
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-late
	<-first
	assert.Equal(t, int32(1), runs.Load(), "a run that just ended is not repeated")
}

func TestStats(t *testing.T) {
	ctx := context.Background()
	newStore := func(t *testing.T) (*Store, time.Time) {
		s := openStore(t)
		// A zone with DST: the week before 2026-03-29 spans the spring change.
		var err error
		s.loc, err = time.LoadLocation("Europe/Berlin")
		require.NoError(t, err)
		now := time.Date(2026, 3, 30, 15, 0, 0, 0, s.loc)
		s.now = func() time.Time { return now }
		return s, now
	}

	t.Run("range counts only its days", func(t *testing.T) {
		s, now := newStore(t)
		loc := s.loc
		tr := source.Track{Library: "l", ID: "a", Artist: "A"}
		for _, at := range []time.Time{
			now,
			time.Date(2026, 3, 29, 23, 59, 0, 0, loc),
			time.Date(2026, 3, 24, 0, 0, 0, 0, loc), // first day of the range
			time.Date(2026, 3, 23, 23, 59, 0, 0, loc),
		} {
			require.NoError(t, s.Add(ctx, tr, at))
		}
		st, err := s.Stats(ctx, 7)
		require.NoError(t, err)
		require.Len(t, st.PerDay, 7)
		got := map[string]int{}
		for _, d := range st.PerDay {
			got[d.Date] = d.Plays
		}
		assert.Equal(t, "2026-03-24", st.PerDay[0].Date)
		assert.Equal(t, "2026-03-30", st.PerDay[6].Date)
		assert.Equal(t, map[string]int{"2026-03-30": 1, "2026-03-29": 1, "2026-03-24": 1,
			"2026-03-25": 0, "2026-03-26": 0, "2026-03-27": 0, "2026-03-28": 0}, got)
		assert.Equal(t, 3, st.Plays)
	})

	t.Run("artists and genres group like the top lists", func(t *testing.T) {
		s, now := newStore(t)
		plays := []source.Track{
			{Library: "l", ID: "1", ArtistID: "x", Artist: "Ex", Genre: "Rock"},
			{Library: "l", ID: "2", ArtistID: "x", Artist: "Ex", Genre: "rock"},
			{Library: "l", ID: "3", Artist: "Name", Genre: " "},
			{Library: "l", ID: "4", Artist: "NAME", Genre: "Pop"},
			{Library: "m", ID: "5", ArtistID: "x", Artist: "Ex", Genre: "Jazz"},
			{Library: "m", ID: "6", ArtistID: "y", Artist: "Why", Genre: "Folk"},
		}
		for i, tr := range plays {
			require.NoError(t, s.Add(ctx, tr, now.Add(-time.Duration(len(plays)-i)*time.Minute)))
		}
		st, err := s.Stats(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, 6, st.Plays)
		assert.Equal(t, 3, st.Artists, "x of both libraries, a name in any case, y")
		require.Len(t, st.TopArtists, 3)
		assert.Equal(t, 3, st.TopArtists[0].Count)
		assert.Equal(t, "Ex", st.TopArtists[0].Artist.Name)
		assert.Equal(t, "m", st.TopArtists[0].Artist.Library, "the latest play's")
		assert.Equal(t, 2, st.TopArtists[1].Count)
		assert.Equal(t, "NAME", st.TopArtists[1].Artist.Name)
		assert.Equal(t, []GenreCount{{"rock", 2}, {"Folk", 1}, {"Jazz", 1}}, st.Genres)
		assert.Equal(t, 1, st.OtherGenres, "Pop is the fourth genre")
	})

	t.Run("an artist spelled two ways shows once with all plays", func(t *testing.T) {
		s, now := newStore(t)
		for i, name := range []string{"D-Block & S-te-Fan", "D\u2010Block & S\u2010te\u2010Fan", "Mia", "M.I.A."} {
			require.NoError(t, s.Add(ctx, source.Track{Library: "l", ID: name, ArtistID: name, Artist: name}, now.Add(time.Duration(i-9)*time.Minute)))
		}
		require.NoError(t, s.Add(ctx, source.Track{Library: "m", ID: "bare", Artist: "Mia"}, now))
		st, err := s.Stats(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, 3, st.Artists)
		require.Len(t, st.TopArtists, 3)
		assert.Equal(t, []int{2, 2, 1}, []int{st.TopArtists[0].Count, st.TopArtists[1].Count, st.TopArtists[2].Count})
		assert.Equal(t, &Artist{Library: "l", ID: "Mia", Name: "Mia"}, st.TopArtists[0].Artist, "a later credit without an id keeps the one with it")

		for _, recent := range []bool{false, true} {
			top, err := s.Top(ctx, source.ItemArtist, 10, recent)
			require.NoError(t, err)
			require.Len(t, top, 3, "recent %v", recent)
			assert.Equal(t, &Artist{Library: "l", ID: "Mia", Name: "Mia"}, top[0].Artist, "recent %v", recent)
			assert.Equal(t, 2, top[0].Count, "recent %v", recent)
		}
	})

	t.Run("a track crediting two spellings of one artist counts a play once", func(t *testing.T) {
		s, now := newStore(t)
		require.NoError(t, s.Add(ctx, source.Track{Library: "l", ID: "1", Artists: []source.ArtistRef{
			{Name: "D\u2010Block"}, {ID: "d", Name: "D-Block"}, {ID: "e", Name: "Ex"},
		}}, now))
		st, err := s.Stats(ctx, 1)
		require.NoError(t, err)
		top, err := s.Top(ctx, source.ItemArtist, 10, false)
		require.NoError(t, err)
		for _, got := range [][]Count{st.TopArtists, top} {
			require.Len(t, got, 2)
			byID := map[string]int{got[0].Artist.ID: got[0].Count, got[1].Artist.ID: got[1].Count}
			assert.Equal(t, map[string]int{"d": 1, "e": 1}, byID)
		}
	})

	t.Run("a play counts for each of its genres", func(t *testing.T) {
		s, now := newStore(t)
		for i, g := range []string{"Rock; Pop", "rock", "Jazz"} {
			require.NoError(t, s.Add(ctx, source.Track{Library: "l", ID: fmt.Sprint(i), Genre: g}, now.Add(-time.Minute)))
		}
		st, err := s.Stats(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, []GenreCount{{"rock", 2}, {"Jazz", 1}, {"Pop", 1}}, st.Genres)
		assert.Zero(t, st.OtherGenres)
	})

	t.Run("a genre repeated in one file counts the play once", func(t *testing.T) {
		s, now := newStore(t)
		for i, g := range []string{"Rock;Rock", "Rock; rock; Pop"} {
			require.NoError(t, s.Add(ctx, source.Track{Library: "l", ID: fmt.Sprint(i), Genre: g}, now.Add(-time.Minute)))
		}
		st, err := s.Stats(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, []GenreCount{{"Rock", 2}, {"Pop", 1}}, st.Genres)
		assert.Zero(t, st.OtherGenres)
	})

	t.Run("empty history gives zero days and empty lists", func(t *testing.T) {
		s, _ := newStore(t)
		st, err := s.Stats(ctx, 14)
		require.NoError(t, err)
		assert.Len(t, st.PerDay, 14)
		assert.Zero(t, st.Plays)
		assert.NotNil(t, st.TopArtists)
		assert.NotNil(t, st.Genres)
		out, _ := json.Marshal(st)
		assert.Contains(t, string(out), `"topArtists":[]`)
		assert.Contains(t, string(out), `"genres":[]`)
	})
}

// mergedIndex puts tracks into a library's folder, each first in an album of its
// own, then all in one album, the way a scan merges a split album.
func mergedIndex(t *testing.T, fragments map[string]string, merged string) *library.Store {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
	scan := func(gen int64, album func(track string) string) {
		b, err := store.Begin(ctx, "l", gen)
		require.NoError(t, err)
		for id := range fragments {
			tr := library.IndexedTrack{Path: "/m/Mix/" + id + ".flac", AlbumArtists: []source.ArtistRef{{ID: "ar", Name: "Ar"}}}
			tr.Library, tr.ID, tr.AlbumID, tr.ArtistID = "l", id, fragments[id], "ar"
			require.NoError(t, b.PutTrack(ctx, tr, ""))
		}
		tracks, err := b.FolderTracks(ctx, "/m/Mix")
		require.NoError(t, err)
		var groups []library.AlbumGroup
		for _, tr := range tracks {
			groups = append(groups, library.AlbumGroup{ID: album(tr.ID), Name: "Mix", Artist: "Ar",
				Artists: []source.ArtistRef{{ID: "ar", Name: "Ar"}}, Tracks: []library.FolderTrack{tr}})
		}
		_, err = b.RegroupFolder(ctx, "/m/Mix", groups)
		require.NoError(t, err)
		_, err = b.Finish(ctx)
		require.NoError(t, err)
	}
	scan(1, func(id string) string { return fragments[id] })
	scan(2, func(string) string { return merged })
	return store
}

func TestPlaysRecordedUnderAFragmentCountForTheMergedAlbumAfterAScan(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	fragments := map[string]string{"t1": "frag1", "t2": "frag2"}
	for i, id := range []string{"t1", "t2", "t1"} {
		tr := source.Track{Library: "l", ID: id, AlbumID: fragments[id], CoverID: fragments[id], Album: "Mix"}
		require.NoError(t, s.Add(ctx, tr, time.Unix(int64(100+i), 0)))
	}
	other := source.Track{Library: "l", ID: "x", AlbumID: "other", Album: "Other"}
	require.NoError(t, s.Add(ctx, other, time.Unix(50, 0)))

	store := mergedIndex(t, fragments, "mix")
	s.Moves = store.AlbumMoves
	require.NoError(t, s.FollowMoves(ctx))
	require.NoError(t, s.FollowMoves(ctx), "a second run changes nothing")

	top, err := s.Top(ctx, source.ItemAlbum, 10, false)
	require.NoError(t, err)
	require.Len(t, top, 2)
	assert.Equal(t, "mix", top[0].Album.ID)
	assert.Equal(t, 3, top[0].Count)
	assert.Equal(t, "mix", top[0].Album.CoverID, "a local album's cover id is its id")
	assert.Equal(t, "other", top[1].Album.ID)
	album := source.Album{Library: "l", ID: "mix"}
	s.Annotate(&album)
	assert.Equal(t, 3, album.PlayCount)
}

// seedPlays fills the store with n plays over years, newest last, spread over
// tracks tracks, in one transaction, every column of a recorded listen set.
func seedPlays(t testing.TB, s *Store, n, tracks int, now time.Time, years int) {
	t.Helper()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	rows := make([]int64, tracks)
	for id := range tracks {
		row, _, _, err := putTrack(ctx, tx, source.Track{Library: "l", ID: fmt.Sprint("t", id), AlbumID: fmt.Sprint("al", id/12), Album: "Album", Title: "A title that is about as long as real ones are",
			Artist: "Some Artist", Artists: []source.ArtistRef{{ID: fmt.Sprint("ar", id/30), Name: "Some Artist"}}, Genre: "Rock", AlbumArtist: "Some Album Artist", CoverID: "cover-0123456789abcdef", Year: 2001, Duration: 213})
		require.NoError(t, err)
		rows[id] = row
	}
	_, err = tx.Exec("INSERT INTO sources (id, kind, library, ref, name) VALUES (1, 'playlist', 'l', 'p1', 'Evening')")
	require.NoError(t, err)
	stmt, err := tx.Prepare(`INSERT INTO listens (id, track, source, utc_offset, counted, heard, start_pos, end_pos, duration, began, ended, flags)
		VALUES (?, ?, 1, 120, 1, 213, 0, 213, 213, 2, 1, 4)`)
	require.NoError(t, err)
	span := int64(years) * 365 * 24 * 3600
	for i := range n {
		_, err = stmt.Exec(firstID(now.Unix()-span+span*int64(i)/int64(n)), rows[i*7919%tracks])
		require.NoError(t, err)
	}
	require.NoError(t, stmt.Close())
	require.NoError(t, tx.Commit())
	require.NoError(t, s.reload(ctx))
}

// Plays are kept without limit, so every read the app makes after each play
// has to go through an index. BenchmarkTenYearsOfPlays times them.
func TestPlayReadsUseTheirIndexes(t *testing.T) {
	testenv.NotUnderRace(t, "query plans only; TestPlaysCountAndAge and TestStats run the same reads under -race")
	ctx := context.Background()
	s := openStore(t)
	now := time.Unix(1_800_000_000, 0)
	seedPlays(t, s, 20_000, 800, now, 10)
	_, err := s.db.ExecContext(ctx, "ANALYZE")
	require.NoError(t, err)

	plan := func(query string, args ...any) string {
		rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
		require.NoError(t, err)
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
			lines = append(lines, detail)
		}
		require.NoError(t, rows.Err())
		return strings.Join(lines, "\n")
	}
	wholeTable := regexp.MustCompile(`(?m)^SCAN (listens|l)$`)
	const byID, byTrack = "USING INTEGER PRIMARY KEY", "USING COVERING INDEX listens_track"
	for _, c := range []struct {
		name, query, uses string
		args              []any
	}{
		{"history page", listQuery, "SEARCH l " + byID, []any{firstID(now.Unix()), 50}},
		{"statistics", statsQuery, "SEARCH listens " + byID, []any{firstID(now.Unix())}},
		{"track and album counts", countsQuery, byTrack, nil},
		{"top tracks", localQuery(source.ItemTrack), byTrack, nil},
		{"top albums", localQuery(source.ItemAlbum), byTrack, nil},
		{"top artists", localQuery(source.ItemArtist), byTrack, nil},
		{"a server's counts", serverQuery(source.ItemTrack), "USING COVERING INDEX listens_track (track=? AND rowid>?)", []any{"l"}},
	} {
		got := plan(c.query, c.args...)
		assert.Contains(t, got, c.uses, c.name)
		assert.NotRegexp(t, wholeTable, got, c.name)
	}
}

func BenchmarkTenYearsOfPlays(b *testing.B) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(b.TempDir(), "history.db"))
	require.NoError(b, err)
	defer s.Close()
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	seedPlays(b, s, 200_000, 8000, now, 10)
	read := func(name string, f func() error) {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				require.NoError(b, f())
			}
		})
	}
	read("history page", func() error { _, err := s.List(ctx, 50, 0); return err })
	read("statistics of 30 days", func() error { _, err := s.Stats(ctx, 30); return err })
	for _, kind := range []string{source.ItemTrack, source.ItemAlbum, source.ItemArtist} {
		read("top "+kind, func() error { _, err := s.Top(ctx, kind, 50, false); return err })
	}
}

// Deleting the listening data empties every reading made from the plays and
// leaves the servers' own counts.
func TestClearDeletesLocalPlaysOnly(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	tr := source.Track{Library: "l", ID: "a", AlbumID: "A", Artist: "X"}
	require.NoError(t, s.Add(ctx, tr, now))
	_, err := s.db.ExecContext(ctx, `INSERT INTO server_counts VALUES ('srv', 'b', 4, 10, 10, 1, '{"library":"srv","id":"b"}')`)
	require.NoError(t, err)

	require.NoError(t, s.Clear(ctx))

	list, err := s.List(ctx, 10, 0)
	require.NoError(t, err)
	assert.Empty(t, list)
	st, err := s.Stats(ctx, 7)
	require.NoError(t, err)
	assert.Zero(t, st.Plays)
	album := source.Album{Library: "l", ID: "A"}
	s.Annotate(&album)
	assert.Zero(t, album.PlayCount)
	var kept int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_counts").Scan(&kept))
	assert.Equal(t, 1, kept)
}

// Another account's play counts replace the old one's; the plays this device
// counted stay.
func TestForgetServerKeepsLocalPlays(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	require.NoError(t, s.Add(ctx, source.Track{Library: "srv", ID: "a", AlbumID: "A", Artist: "X"}, now))
	for _, lib := range []string{"srv", "other"} {
		_, err := s.db.ExecContext(ctx, `INSERT INTO server_counts VALUES (?, 'b', 4, 10, 10, 1, '{}')`, lib)
		require.NoError(t, err)
		_, err = s.db.ExecContext(ctx, `INSERT INTO server_refresh (library, full_at, recent_at) VALUES (?, 5, 5)`, lib)
		require.NoError(t, err)
	}

	require.NoError(t, s.ForgetServer(ctx, "srv"))

	var counts, refreshes, plays int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_counts WHERE library = 'srv'").Scan(&counts))
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_refresh WHERE library = 'srv'").Scan(&refreshes))
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM listens").Scan(&plays))
	assert.Zero(t, counts)
	assert.Zero(t, refreshes)
	assert.Equal(t, 1, plays)
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_counts WHERE library = 'other'").Scan(&counts))
	assert.Equal(t, 1, counts)
}

// A read that began before the account changed must not bring the old
// account's counts or its refresh stamp back.
func TestForgetServerDropsAReadInFlight(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	reading := make(chan struct{})
	forgotten := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.refresh(ctx, "srv", refreshFull, time.Hour, time.Minute, time.Minute, func(ctx context.Context) error {
			// the read has its account by now; a forget before this point starts the read for the new account
			close(reading)
			<-forgotten
			return s.store(ctx, "srv", []source.Track{{ID: "old", PlayCount: 3}}, true)
		})
	}()
	<-reading

	require.NoError(t, s.ForgetServer(ctx, "srv"))
	close(forgotten)
	<-done

	var counts, stamps int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_counts").Scan(&counts))
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_refresh").Scan(&stamps))
	assert.Zero(t, counts)
	assert.Zero(t, stamps)
}
