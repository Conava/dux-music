package history

import (
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// oldPlay is a row of the plays table as earlier versions wrote it.
type oldPlay struct {
	library, id, album string
	at                 int64
	track              string
}

func oldPlays() []oldPlay {
	const day = 24 * 3600
	a1 := `{"library":"l","id":"a1","title":"one","album":"Alpha","albumId":"A","albumArtist":"Ann","artist":"Ann","artistId":"ann","genre":"Rock","duration":200}`
	a2 := `{"library":"l","id":"a2","title":"two","album":"Alpha","albumId":"A","albumArtist":"Ann","artist":"Ann","artistId":"ann","genre":"Rock; Pop","duration":180}`
	b1 := `{"library":"l","id":"b1","title":"three","album":"Beta","albumId":"B","artists":[{"id":"ann","name":"Ann"},{"id":"bob","name":"Bob"}],"genre":"Jazz","duration":240}`
	loose := `{"library":"m","id":"x","title":"loose","artist":"Cy"}`
	now := int64(1_800_000_000)
	return []oldPlay{
		{"l", "a1", "A", now - 9*day, a1},
		{"l", "b1", "B", now - 3*day, b1},
		{"l", "a1", "A", now - 2*day, a1},
		// two plays begun in the same second
		{"l", "a2", "A", now - day, a2},
		{"l", "a1", "A", now - day, a1},
		{"m", "x", "", now - day + 60, loose},
		// damaged: an older play of a track with good ones, and one that is all a track has
		{"l", "a2", "A", now - 5*day, `{"library":"l","id":`},
		{"l", "bad", "C", now - 4*day, `not a track`},
		{"l", "bad", "C", now - 3600, `not a track`},
		// damaged and the newest play of its track
		{"l", "b2", "B", now - 2*day - 5, `{"library":"l","id":"b2","title":"four","album":"Beta","albumId":"B","artist":"Bob","duration":100}`},
		{"l", "b2", "B", now - 600, `[1,2]`},
	}
}

// answers is everything the history answered about the old plays.
func answers(t *testing.T, s *Store) string {
	t.Helper()
	ctx := context.Background()
	var out strings.Builder
	name := func(tr source.Track) string { return tr.Library + "/" + tr.ID + " " + tr.Title }
	list, err := s.List(ctx, 100, 0)
	require.NoError(t, err)
	for _, p := range list {
		fmt.Fprintf(&out, "list %s %d\n", name(p.Track), p.PlayedAt)
	}
	before, err := s.List(ctx, 2, 1_800_000_000-86400)
	require.NoError(t, err)
	for _, p := range before {
		fmt.Fprintf(&out, "before %s %d\n", name(p.Track), p.PlayedAt)
	}
	for _, kind := range []string{source.ItemTrack, source.ItemAlbum, source.ItemArtist} {
		for _, recent := range []bool{false, true} {
			top, err := s.Top(ctx, kind, 100, recent)
			require.NoError(t, err)
			for _, c := range top {
				var what string
				switch {
				case c.Track != nil:
					what = name(*c.Track)
				case c.Album != nil:
					what = c.Album.ID + " " + c.Album.Name
				default:
					what = c.Artist.ID + " " + c.Artist.Name
				}
				fmt.Fprintf(&out, "top %s recent=%t %s %d %d\n", kind, recent, what, c.Count, c.LastPlayed)
			}
		}
	}
	albums, err := s.PlayedAlbums(ctx)
	require.NoError(t, err)
	for _, a := range albums {
		fmt.Fprintf(&out, "album %s/%s %s %s\n", a.Library, a.ID, a.Name, a.Artist)
	}
	st, err := s.Stats(ctx, 7)
	require.NoError(t, err)
	fmt.Fprintf(&out, "stats plays=%d artists=%d other=%d\n", st.Plays, st.Artists, st.OtherGenres)
	for _, d := range st.PerDay {
		fmt.Fprintf(&out, "day %s %d\n", d.Date, d.Plays)
	}
	for _, a := range st.TopArtists {
		fmt.Fprintf(&out, "topArtist %s %d %d\n", a.Artist.ID+a.Artist.Name, a.Count, a.LastPlayed)
	}
	for _, g := range st.Genres {
		fmt.Fprintf(&out, "genre %s %d\n", g.Name, g.Count)
	}
	annotated := []source.Track{{Library: "l", ID: "a1"}, {Library: "l", ID: "a2"}, {Library: "l", ID: "bad"}, {Library: "l", ID: "b2"}}
	s.Annotate(annotated)
	for _, tr := range annotated {
		fmt.Fprintf(&out, "annotate %s %d %d\n", tr.ID, tr.PlayCount, tr.LastPlayed)
	}
	alb := []source.Album{{Library: "l", ID: "A"}, {Library: "l", ID: "B"}, {Library: "l", ID: "C"}}
	s.Annotate(alb)
	for _, a := range alb {
		fmt.Fprintf(&out, "annotateAlbum %s %d %d\n", a.ID, a.PlayCount, a.LastPlayed)
	}
	return out.String()
}

// oldAnswers is what schema 4 itself answered to answers, except that the
// statistics now count an artist once by name (Bob).
const oldAnswers = `list m/x loose 1799913660
list l/a1 one 1799913600
list l/a2 two 1799913600
list l/a1 one 1799827200
list l/b2 four 1799827195
list l/b1 three 1799740800
list l/a1 one 1799222400
before l/a1 one 1799827200
before l/b2 four 1799827195
top track recent=false l/a1 one 3 1799913600
top track recent=false l/a2 two 2 1799913600
top track recent=false m/x loose 1 1799913660
top track recent=false l/b1 three 1 1799740800
top track recent=true m/x loose 1 1799913660
top track recent=true l/a1 one 3 1799913600
top track recent=true l/a2 two 2 1799913600
top track recent=true l/b1 three 1 1799740800
top album recent=false A Alpha 5 1799913600
top album recent=true A Alpha 5 1799913600
top artist recent=false ann Ann 6 1799913600
top artist recent=false  Cy 1 1799913660
top artist recent=false bob Bob 1 1799740800
top artist recent=true  Cy 1 1799913660
top artist recent=true ann Ann 6 1799913600
top artist recent=true bob Bob 1 1799740800
album l/A Alpha Ann
album l/B Beta 
stats plays=6 artists=3 other=0
day 2027-01-09 0
day 2027-01-10 0
day 2027-01-11 0
day 2027-01-12 1
day 2027-01-13 2
day 2027-01-14 3
day 2027-01-15 0
topArtist annAnn 4 1799913600
topArtist bobBob 2 1799827195
topArtist Cy 1 1799913660
genre Rock 3
genre Jazz 1
genre Pop 1
annotate a1 3 1799913600
annotate a2 2 1799913600
annotate bad 2 1799996400
annotate b2 2 1799999400
annotateAlbum A 5 1799913600
annotateAlbum B 3 1799999400
annotateAlbum C 2 1799996400
`

func TestPlaysOfAnEarlierVersionAnswerAsBefore(t *testing.T) {
	for _, version := range []int{3, 4, 5} {
		t.Run(fmt.Sprint("schema ", version), func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "history.db")
			old, err := library.OpenDB(ctx, path, migrations[:min(version, 4)])
			require.NoError(t, err)
			for _, p := range oldPlays() {
				_, err := old.ExecContext(ctx, "INSERT INTO plays VALUES (?, ?, ?, ?, ?)", p.library, p.id, p.album, p.at, []byte(p.track))
				require.NoError(t, err)
			}
			require.NoError(t, old.Close())
			if version == 5 {
				released, err := library.OpenDB(ctx, path, migrations[:5])
				require.NoError(t, err)
				require.NoError(t, released.Close())
			}

			s, err := Open(ctx, path)
			require.NoError(t, err)
			defer s.Close()
			s.now = func() time.Time { return time.Unix(1_800_000_000, 0) }
			assert.Equal(t, oldAnswers, answers(t, s))
		})
	}
}

// Plays of one track with and without its album keep the album, and a second
// with more plays than it has ids opens all the same.
func TestMigratingKeepsAlbumsAndCrowdedSeconds(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	old, err := library.OpenDB(ctx, path, migrations[:4])
	require.NoError(t, err)
	add := func(id, album string, at int64, track string) {
		_, err := old.ExecContext(ctx, "INSERT INTO plays VALUES ('l', ?, ?, ?, ?)", id, album, at, []byte(track))
		require.NoError(t, err)
	}
	add("a", "A", 100, `{"library":"l","id":"a","title":"old","albumId":"A","album":"Alpha"}`)
	add("a", "", 200, `{"library":"l","id":"a","title":"newer"}`)
	_, err = old.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1001)
		INSERT INTO plays SELECT 'l', 'b', '', 300, '{"library":"l","id":"b"}' FROM n`)
	require.NoError(t, err)
	add("c", "", 301, `{"library":"l","id":"c"}`)
	require.NoError(t, old.Close())

	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	list, err := s.List(ctx, 2000, 0)
	require.NoError(t, err)
	require.Len(t, list, 1004)
	assert.Equal(t, "c", list[0].Track.ID)
	assert.Equal(t, "A", list[1003].Track.AlbumID)
	albums := []source.Album{{Library: "l", ID: "A"}}
	s.Annotate(albums)
	assert.Equal(t, 2, albums[0].PlayCount)
}

// A released migration is what files on disk already went through: a change
// belongs in a new one.
func TestReleasedMigrationsNeverChange(t *testing.T) {
	assert.Equal(t, "dc4aef394d0e899d9e3322be51d6c1acaebba2bbf96a7cef6790a7b43e8680c0", fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(migrations[:5], "\x00")))))
}

// version5 writes a file as the release before shelves left it, with n listens
// of sources.
func version5(t *testing.T, path string, n int) {
	t.Helper()
	ctx := context.Background()
	db, err := library.OpenDB(ctx, path, migrations[:5])
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO tracks (id, library, track_id, album_id, track) VALUES (1, 'l', 'a', 'A', '{"library":"l","id":"a"}');
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?1)
		INSERT INTO sources (id, kind, library, ref, name) SELECT i + 6, 'album', 'l', 'r' || i, 'Album ' || i FROM n;
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?1)
		INSERT INTO listens (id, track, source, counted, flags) SELECT i * 1000, 1, i + 6, 1, 0 FROM n`, n)
	require.NoError(t, err)
	require.NoError(t, db.Close())
}

const listensBySource = `SELECT format('%d %d %s/%s %s', l.id, s.id, s.library, s.ref, s.name) FROM listens l JOIN sources s ON s.id = l.source ORDER BY l.id`

func TestAVersion5FileKeepsItsSourcesAndTakesTheNewRecords(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	version5(t, path, 2)
	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer s.Close()
	assert.Equal(t, []string{"1000 7 l/r1 Album 1", "2000 8 l/r2 Album 2"}, lines(t, s, listensBySource))
	for i, shelf := range []string{"", "discover"} {
		l := ended(uint64(i+1), trackA, testNow+int64(i), 150, player.EndNext)
		l.Origin = player.Origin{Kind: "album", Library: "l", ID: "r1", Name: "Album 1", Shelf: shelf}
		l.Auto, l.Why = shelf != "", &player.Why{Mode: player.ContinueRandom}
		require.NoError(t, record(ctx, s, l))
	}
	got := lines(t, s, listensBySource)
	assert.Equal(t, fmt.Sprintf("%d 7 l/r1 Album 1", testNow*1000), got[2], "the source it had")
	assert.Equal(t, fmt.Sprintf("%d 9 l/r1 Album 1", (testNow+1)*1000), got[3], "another one for the shelf")
	require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("a")}))
	require.NoError(t, s.Clear(ctx))
}

// A daemon killed while it migrates leaves a whole file of one version, which
// the next start takes on from.
func TestAKilledMigrationLeavesAWholeVersion(t *testing.T) {
	if path := os.Getenv("DMUSIC_TEST_KILLED_MIGRATION"); path != "" {
		require.NoError(t, sqlite.RegisterScalarFunction("die", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			return nil, syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}))
		cut := slices.Clone(migrations)
		at := os.Getenv("DMUSIC_TEST_KILL_BEFORE")
		require.Contains(t, cut[5], at)
		cut[5] = strings.Replace(cut[5], at, "SELECT die();\n"+at, 1)
		_, err := library.OpenDB(context.Background(), path, cut)
		t.Fatalf("survived the migration: %v", err)
	}
	ctx := context.Background()
	for _, from := range []int{3, 4, 5} {
		for _, before := range []string{"DROP TABLE sources", "CREATE TABLE autoplay", "CREATE INDEX suggestions_artist"} {
			t.Run(fmt.Sprintf("schema %d, %s", from, before), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "history.db")
				want := 0
				if from == 5 {
					version5(t, path, 500)
					want = 500
				} else {
					old, err := library.OpenDB(ctx, path, migrations[:from])
					require.NoError(t, err)
					for _, p := range oldPlays() {
						_, err := old.ExecContext(ctx, "INSERT INTO plays VALUES (?, ?, ?, ?, ?)", p.library, p.id, p.album, p.at, []byte(p.track))
						require.NoError(t, err)
					}
					require.NoError(t, old.Close())
					want = len(oldPlays())
				}
				child := exec.Command(os.Args[0], "-test.run=^TestAKilledMigrationLeavesAWholeVersion$")
				child.Env = append(os.Environ(), "DMUSIC_TEST_KILLED_MIGRATION="+path, "DMUSIC_TEST_KILL_BEFORE="+before)
				out, err := child.CombinedOutput()
				require.ErrorContains(t, err, "signal: killed", string(out))

				left, err := library.OpenDB(ctx, path, migrations[:5])
				require.NoError(t, err, "a whole version 5")
				var check string
				require.NoError(t, left.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&check))
				assert.Equal(t, "ok", check)
				require.NoError(t, left.Close())

				s, err := Open(ctx, path)
				require.NoError(t, err)
				defer s.Close()
				assert.Equal(t, []string{fmt.Sprint(want)}, lines(t, s, "SELECT count(*) FROM listens"))
				require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("a")}))
			})
		}
	}
}
