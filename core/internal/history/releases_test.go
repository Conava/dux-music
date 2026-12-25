package history

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
)

// june is a time of 2027, a month in which last year's releases aren't recent.
var june = time.Date(2027, 6, 15, 12, 0, 0, 0, time.UTC)

func albums(year int, ids ...string) []source.Album {
	out := []source.Album{}
	for _, id := range ids {
		out = append(out, source.Album{Library: "yt", ID: id, Name: id, Year: year})
	}
	return out
}

func newIDs(t *testing.T, s *Store, artist string) []string {
	t.Helper()
	return lines(t, s, "SELECT album_id FROM releases WHERE artist_id = '"+artist+"' AND album_id != '' AND baseline = 0 ORDER BY album_id")
}

func storeAt(t *testing.T, at time.Time) *Store {
	s := openStore(t)
	s.now = func() time.Time { return at }
	s.loc = time.UTC
	return s
}

func TestWhatAFollowedArtistsFirstCheckListsIsNeverNew(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name          string
		first, second []source.Album
		want          []string
	}{
		{"the listed releases are the baseline", albums(2027, "a", "b"), albums(2027, "c", "a", "b"), []string{"c"}},
		{"an empty baseline doesn't swallow the debut", nil, albums(2027, "debut"), []string{"debut"}},
		{"a release moving from albums to singles stays known", albums(2027, "album", "other"), albums(2027, "other", "album"), nil},
		{"a release that drops out and comes back stays known", albums(2027, "a"), nil, nil},
		{"one without a year is kept", nil, albums(0, "undated"), []string{"undated"}},
		{"an old one the page only now lists isn't new", albums(2027, "a"), albums(2019, "old"), nil},
		{"last year's is new, the page may be late", nil, albums(2026, "december"), []string{"december"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storeAt(t, june)
			require.NoError(t, s.SeenReleases(ctx, "yt", "ann", tc.first))
			require.NoError(t, s.SeenReleases(ctx, "yt", "ann", tc.second))
			assert.Equal(t, tc.want, newIDs(t, s, "ann"))
			require.NoError(t, s.SeenReleases(ctx, "yt", "ann", tc.first))
			assert.Equal(t, tc.want, newIDs(t, s, "ann"), "the ids are merged, never replaced")
		})
	}
}

// Rows of a version that noted only the recent releases.
func TestAnArtistReadBeforeChecksTakesAWholeBaseline(t *testing.T) {
	ctx := context.Background()
	s := storeAt(t, june)
	_, err := s.db.ExecContext(ctx, `INSERT INTO releases (library, artist_id, album_id, first_seen, baseline)
		VALUES ('yt', 'ann', '', 100, 1), ('yt', 'ann', 'known', 100, 1)`)
	require.NoError(t, err)
	page := append(albums(2027, "known", "since"), albums(2026, "lastyear")...)
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", append(page, albums(0, "undated")...)))
	assert.Equal(t, []string{"since"}, newIDs(t, s, "ann"))
	assert.Equal(t, []string{"100"}, lines(t, s, "SELECT first_seen FROM releases WHERE album_id = 'known'"), "an existing row keeps its date")
}

func TestAChecksListingAndDatesAreRead(t *testing.T) {
	ctx := context.Background()
	s := storeAt(t, june)
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", albums(2027, "a")))
	later := june.Add(48 * time.Hour)
	s.now = func() time.Time { return later }
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", albums(2027, "b", "a")))
	require.NoError(t, s.SeenReleases(ctx, "yt", "bob", nil))
	require.NoError(t, s.SeenReleases(ctx, "other", "eve", albums(2027, "e")))

	checks, err := s.ReleaseChecks(ctx, "yt")
	require.NoError(t, err)
	assert.Equal(t, map[string]source.ReleaseCheck{
		"ann": {At: later.Unix(), Albums: albums(2027, "b", "a"), New: map[string]int64{"b": later.Unix()}},
		"bob": {At: later.Unix(), Albums: []source.Album{}, New: map[string]int64{}},
	}, checks)
	times, err := s.CheckTimes(ctx, "yt")
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{"ann": later.Unix(), "bob": later.Unix()}, times)

	require.NoError(t, s.Clear(ctx))
	times, err = s.CheckTimes(ctx, "yt")
	require.NoError(t, err)
	assert.Empty(t, times)
}

func TestEarlierFilesTakeTheReleaseChecks(t *testing.T) {
	ctx := context.Background()
	for _, from := range []int{3, 4, 5, 6} {
		t.Run("schema "+string(rune('0'+from)), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.db")
			old, err := library.OpenDB(ctx, path, migrations[:from])
			require.NoError(t, err)
			if from == 6 {
				_, err = old.ExecContext(ctx, `INSERT INTO releases VALUES ('yt', 'ann', '', 100, 1), ('yt', 'ann', 'a', 200, 0)`)
				require.NoError(t, err)
			}
			require.NoError(t, old.Close())

			s, err := Open(ctx, path)
			require.NoError(t, err)
			defer s.Close()
			require.NoError(t, s.SeenReleases(ctx, "yt", "bob", albums(2027, "b")))
			times, err := s.CheckTimes(ctx, "yt")
			require.NoError(t, err)
			assert.Len(t, times, 1)
			if from == 6 {
				assert.Equal(t, []string{"200"}, lines(t, s, "SELECT first_seen FROM releases WHERE album_id = 'a'"))
			}
		})
	}
}

// With the history off the checks keep what the pages list, but no dates, and
// what was listed meanwhile isn't new once it is on again.
func TestNoFirstSeenDatesWhileTheHistoryIsOff(t *testing.T) {
	ctx := context.Background()
	s := storeAt(t, june)
	on := false
	s.Recording = func() (bool, bool) { return on, on }
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", albums(2027, "a")))
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", albums(2027, "b", "a")))
	assert.Empty(t, lines(t, s, "SELECT album_id FROM releases WHERE first_seen != 0"))
	times, err := s.CheckTimes(ctx, "yt")
	require.NoError(t, err)
	assert.Len(t, times, 1, "the last check is kept")

	on = true
	require.NoError(t, s.SeenReleases(ctx, "yt", "ann", albums(2027, "c", "b", "a")))
	assert.Equal(t, []string{"c"}, newIDs(t, s, "ann"))
}
