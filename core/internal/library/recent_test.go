package library

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const day = 24 * 3600

// recentAlbum is an album as a sync stores it, with the dates of its songs
// (0: the source gives none).
type recentAlbum struct {
	lib, id string
	added   int64
	unsaved bool
	tracks  []int64
}

// recentNote is songs that came into a playlist at one time.
type recentNote struct {
	lib, album string
	at         int64
	songs      []string
}

func recentOf(t *testing.T, albums []recentAlbum, notes []recentNote, off ...string) []string {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	libs := map[string]bool{}
	ensure := func(lib string) {
		if !libs[lib] {
			libs[lib] = true
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: lib, Kind: "subsonic", Name: lib, Enabled: true}))
		}
	}
	for _, a := range albums {
		ensure(a.lib)
	}
	for _, n := range notes {
		ensure(n.lib)
	}
	for lib := range libs {
		b := s.BeginCatalog(lib, 1, 0)
		require.NoError(t, b.UnlistAlbums(ctx))
		for _, a := range albums {
			if a.lib != lib {
				continue
			}
			album := source.Album{ID: a.id, Name: a.id, Added: a.added}
			if a.unsaved {
				require.NoError(t, b.putServerAlbum(ctx, album, true, false))
			} else {
				require.NoError(t, b.PutServerAlbum(ctx, album, true))
			}
			for i, at := range a.tracks {
				id := fmt.Sprintf("%s%d", a.id, i+1)
				require.NoError(t, b.PutServerTrack(ctx, source.Track{ID: id, Title: id, Album: a.id, AlbumID: a.id, Added: at}, true))
			}
		}
		require.NoError(t, b.Commit())
	}
	for i, n := range notes {
		playlist := fmt.Sprintf("p%d", i)
		var tracks []source.Track
		for _, id := range n.songs {
			tracks = append(tracks, source.Track{ID: id, Title: id, Album: n.album, AlbumID: n.album})
		}
		// The first note of a playlist dates nothing.
		require.NoError(t, s.NotePlaylist(ctx, n.lib, source.Playlist{ID: playlist, Tracks: []source.Track{{ID: "there-before"}}}, 1, true))
		require.NoError(t, s.NotePlaylist(ctx, n.lib, source.Playlist{ID: playlist, Tracks: append(tracks, source.Track{ID: "there-before"})}, n.at, true))
	}
	for _, lib := range off {
		require.NoError(t, s.SetEnabled(ctx, lib, false))
	}
	entries, err := s.Recent(ctx, 50)
	require.NoError(t, err)
	out := []string{}
	for _, e := range entries {
		if e.Album != nil {
			out = append(out, fmt.Sprintf("album:%s/%s@%d", e.Album.Library, e.Album.ID, e.Album.Added/day))
		} else {
			out = append(out, fmt.Sprintf("track:%s/%s@%d", e.Track.Library, e.Track.ID, e.Track.Added/day))
		}
	}
	return out
}

func TestRecentlyAddedShowsWhatCameInTogether(t *testing.T) {
	const d = day
	for name, c := range map[string]struct {
		albums []recentAlbum
		notes  []recentNote
		off    []string
		want   []string
	}{
		"an album with one song is the song": {
			albums: []recentAlbum{{lib: "a", id: "single", added: 10 * d, tracks: []int64{10 * d}}},
			want:   []string{"track:a/single1@10"},
		},
		"songs added within a day of each other are the album": {
			albums: []recentAlbum{{lib: "a", id: "lp", added: 10 * d, tracks: []int64{10 * d, 10*d + 3600, 10*d + d/2 + 3600}}},
			want:   []string{"album:a/lp@10"},
		},
		"one new song in an older album is the song, the album keeps its place": {
			albums: []recentAlbum{
				{lib: "a", id: "old", added: 10 * d, tracks: []int64{10 * d, 10 * d, 30 * d}},
				{lib: "a", id: "mid", added: 20 * d, tracks: []int64{20 * d, 20 * d}},
			},
			want: []string{"track:a/old3@30", "album:a/mid@20", "album:a/old@10"},
		},
		"an album comes once, at its newest addition": {
			albums: []recentAlbum{{lib: "a", id: "lp", added: 10 * d, tracks: []int64{10 * d, 10 * d, 30 * d, 30 * d}}},
			want:   []string{"album:a/lp@30"},
		},
		"a saved album without song dates has the album's": {
			albums: []recentAlbum{
				{lib: "y", id: "saved", added: 40 * d, tracks: []int64{0, 0}},
				{lib: "y", id: "one", added: 30 * d, tracks: []int64{0}},
				{lib: "y", id: "there", tracks: []int64{0, 0}},
				{lib: "y", id: "liked", unsaved: true, tracks: []int64{0}},
			},
			want: []string{"album:y/saved@40", "track:y/one1@30", "album:y/there@0"},
		},
		"several songs of an album in a playlist are the album, one is the song": {
			notes: []recentNote{
				{lib: "y", album: "pair", at: 30 * d, songs: []string{"p1", "p2"}},
				{lib: "y", album: "lone", at: 20 * d, songs: []string{"l1"}},
			},
			want: []string{"album:y/pair@30", "track:y/l1@20"},
		},
		"songs without an album id stay songs": {
			notes: []recentNote{{lib: "y", at: 30 * d, songs: []string{"v1", "v2"}}},
			want:  []string{"track:y/v1@30", "track:y/v2@30"},
		},
		"a saved album and its songs in a playlist are one entry": {
			albums: []recentAlbum{{lib: "y", id: "saved", added: 30 * d, tracks: []int64{0, 0}}},
			notes:  []recentNote{{lib: "y", album: "saved", at: 30*d + 60, songs: []string{"saved1", "saved2"}}},
			want:   []string{"album:y/saved@30"},
		},
		"sources without dates take turns, by their place": {
			albums: []recentAlbum{
				{lib: "a", id: "new", added: 30 * d, tracks: []int64{30 * d, 30 * d}},
				{lib: "a", id: "older", added: 20 * d, tracks: []int64{20 * d, 20 * d}},
				{lib: "y", id: "first", tracks: []int64{0, 0}},
				{lib: "y", id: "second", tracks: []int64{0, 0}},
			},
			want: []string{"album:a/new@30", "album:y/first@0", "album:a/older@20", "album:y/second@0"},
		},
		"a source that is off is left out": {
			albums: []recentAlbum{
				{lib: "a", id: "on", added: 10 * d, tracks: []int64{10 * d, 10 * d}},
				{lib: "b", id: "gone", added: 20 * d, tracks: []int64{20 * d, 20 * d}},
			},
			notes: []recentNote{{lib: "b", album: "gone", at: 25 * d, songs: []string{"n1"}}},
			off:   []string{"b"},
			want:  []string{"album:a/on@10"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, recentOf(t, c.albums, c.notes, c.off...))
		})
	}
}

// A date before 1970 or well in the future is no date.
func TestRecentlyAddedTakesImpossibleDatesAsNone(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "l", Enabled: true}))
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "s", Kind: "subsonic", Name: "s", Enabled: true}))
	now := time.Now().Unix()
	ahead := now + 30*day

	local, err := s.Begin(ctx, "l", 1)
	require.NoError(t, err)
	for id, mtime := range map[string]int64{"old": -5e9, "ahead": ahead * 1e9, "real": 10 * day * 1e9} {
		require.NoError(t, local.PutTrack(ctx, IndexedTrack{Track: source.Track{ID: id, Title: id, AlbumID: id}, Path: "/" + id, MTime: mtime}, ""))
	}
	require.NoError(t, local.Commit())
	server := s.BeginCatalog("s", 1, 0)
	for id, at := range map[string]int64{"ancient": -62135596800, "later": ahead} {
		require.NoError(t, server.PutServerAlbum(ctx, source.Album{ID: id, Name: id, Added: at}, true))
		require.NoError(t, server.PutServerTrack(ctx, source.Track{ID: id, Title: id, AlbumID: id, Added: at}, true))
	}
	require.NoError(t, server.Commit())

	check := func(when string) {
		entries, err := s.Recent(ctx, 10)
		require.NoError(t, err)
		dates := map[string]int64{}
		for _, e := range entries {
			require.NotNil(t, e.Track, when)
			dates[e.Track.ID] = e.Track.Added
		}
		assert.Len(t, dates, 5, when)
		assert.Equal(t, int64(10*day), dates["real"], when)
		for _, id := range []string{"old", "ahead", "ancient"} {
			assert.LessOrEqual(t, dates[id], now+60, when+": "+id)
			assert.GreaterOrEqual(t, dates[id], int64(0), when+": "+id)
		}
		assert.LessOrEqual(t, dates["later"], now+60, when)
	}
	check("as stored now")

	// rows an earlier version stored
	for _, q := range []string{
		"UPDATE tracks SET added = -62135596800 WHERE id IN ('old', 'ancient')",
		"UPDATE albums SET added = -62135596800 WHERE id IN ('old', 'ancient')",
		fmt.Sprintf("UPDATE tracks SET added = %d WHERE id IN ('ahead', 'later')", ahead),
		fmt.Sprintf("UPDATE albums SET added = %d WHERE id IN ('ahead', 'later')", ahead),
	} {
		_, err := s.db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	check("as stored before")
}

func TestMixRecentTakesAnyDate(t *testing.T) {
	entries := []recent{
		{addition: addition{lib: "a", track: "negative", at: -5}},
		{addition: addition{lib: "a", track: "dated", at: 5}},
		{addition: addition{lib: "b", track: "min", at: math.MinInt64}},
	}
	assert.Len(t, mixRecent(entries, 10), 3)
}
