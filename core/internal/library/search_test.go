package library

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// song is one indexed file; its album and album artist ids derive from the names.
type song struct{ title, artist, album, albumArtist string }

func searchStore(t testing.TB, songs []song) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
	b, err := s.Begin(ctx, "l", 1)
	require.NoError(t, err)
	for i, so := range songs {
		if so.albumArtist == "" {
			so.albumArtist = so.artist
		}
		tr := IndexedTrack{Path: fmt.Sprintf("/m/%d.flac", i)}
		tr.Library, tr.ID, tr.Title, tr.Artist, tr.Album, tr.AlbumArtist = "l", fmt.Sprint(i), so.title, so.artist, so.album, so.albumArtist
		tr.AlbumID, tr.ArtistID = so.albumArtist+"/"+so.album, so.albumArtist
		require.NoError(t, b.PutTrack(ctx, tr, ""))
	}
	_, err = b.Finish(ctx)
	require.NoError(t, err)
	return s
}

func names(r source.SearchResult) (tracks, albums, artists []string) {
	tracks, albums, artists = []string{}, []string{}, []string{}
	for _, t := range r.Tracks {
		tracks = append(tracks, t.Title)
	}
	for _, a := range r.Albums {
		albums = append(albums, a.Name)
	}
	for _, a := range r.Artists {
		artists = append(artists, a.Name)
	}
	return tracks, albums, artists
}

func TestTheAlbumCalledSummerHitsRanksAboveAlbumsThatOnlyContainSummer(t *testing.T) {
	var songs []song
	for i := range 60 {
		songs = append(songs, song{fmt.Sprintf("Afterglow %02d", i), fmt.Sprintf("Band %02d", i), fmt.Sprintf("Run Summer %02d", i), ""})
	}
	songs = append(songs, song{"Hit 1", "Machines Black", "Summer Hits 2003", "Various Artists"})
	s := searchStore(t, songs)

	r, err := s.Search(context.Background(), "l", "summer", 50)
	require.NoError(t, err)
	tracks, albums, _ := names(r)
	require.Len(t, albums, 50)
	assert.Equal(t, "Summer Hits 2003", albums[0])
	assert.Equal(t, "Hit 1", tracks[0], "a track on it comes before tracks on albums that only contain the word")
}

func TestBjorkFindsBjörkAndBJÖRKFindsBjörk(t *testing.T) {
	s := searchStore(t, []song{
		{"Jóga", "Björk", "Homogenic", ""},
		{"Army of Me", "björk", "Post", ""},
		{"Unrelated", "Someone", "Else", ""},
	})
	for _, tt := range []struct {
		query   string
		tracks  []string
		albums  []string
		artists []string
	}{
		{"bjork", []string{"Army of Me", "Jóga"}, []string{"Homogenic", "Post"}, []string{"björk", "Björk"}},
		{"BJÖRK", []string{"Army of Me", "Jóga"}, []string{"Homogenic", "Post"}, []string{"björk", "Björk"}},
		{"joga", []string{"Jóga"}, []string{}, []string{}},
	} {
		r, err := s.Search(context.Background(), "l", tt.query, 50)
		require.NoError(t, err)
		tracks, albums, artists := names(r)
		assert.ElementsMatch(t, tt.tracks, tracks, tt.query)
		assert.ElementsMatch(t, tt.albums, albums, tt.query)
		assert.ElementsMatch(t, tt.artists, artists, tt.query)
	}
}

func TestDaftLoseFindsLoseYourselfTonightByDaftRobotsFeatX(t *testing.T) {
	s := searchStore(t, []song{
		{"Lose Yourself Tonight", "Daft Robots feat. Pharrell Williams", "Random Access Daydreams", "Daft Robots"},
		{"Lose Control", "Other Band", "Random Access Daydreams", "Daft Robots"},
		{"Daft Punk Is Playing", "LCD", "Sound", ""},
	})
	r, err := s.Search(context.Background(), "l", "daft lose", 50)
	require.NoError(t, err)
	tracks, albums, artists := names(r)
	// The second track matches "daft" through its album artist only, which
	// isn't one of a track's search fields.
	assert.Equal(t, []string{"Lose Yourself Tonight"}, tracks)
	assert.Empty(t, albums)
	assert.Empty(t, artists)
}

func TestAnExactTitleMatchIsKeptWhenMoreThanTheLimitMatch(t *testing.T) {
	var songs []song
	for i := range 60 {
		songs = append(songs, song{fmt.Sprintf("Alpha Love %02d", i), "A", "Album", ""})
	}
	songs = append(songs, song{"Love", "Z", "Zeta", ""}, song{"Lovely Day", "Z", "Zeta", ""})
	s := searchStore(t, songs)
	r, err := s.Search(context.Background(), "l", "love", 50)
	require.NoError(t, err)
	tracks, _, _ := names(r)
	require.Len(t, tracks, 50)
	assert.Equal(t, []string{"Love", "Lovely Day", "Alpha Love 00"}, tracks[:3], "exact, then prefix, then word start")
}

func TestAYearFindsTheAlbumsOfThatYear(t *testing.T) {
	ctx := context.Background()
	s := searchStore(t, []song{{"Song", "A", "Old", ""}, {"Other", "B", "New", ""}, {"1999", "C", "Party", ""}})
	_, err := s.db.ExecContext(ctx, "UPDATE tracks SET year = 1999 WHERE album = 'Old'")
	require.NoError(t, err)
	_, err = s.db.ExecContext(ctx, "UPDATE albums SET year = 1999 WHERE name = 'Old'")
	require.NoError(t, err)
	r, err := s.Search(ctx, "l", "1999", 50)
	require.NoError(t, err)
	tracks, albums, _ := names(r)
	assert.Equal(t, []string{"1999", "Song"}, tracks, "a title above a year")
	assert.Equal(t, []string{"Old"}, albums)
}

func TestTracksOfOneRankKeepNumbersInNaturalOrder(t *testing.T) {
	s := searchStore(t, []song{{"Hit 10", "A", "X", ""}, {"hit 2", "A", "X", ""}, {"Hit 1", "A", "X", ""}})
	r, err := s.Search(context.Background(), "l", "hit", 50)
	require.NoError(t, err)
	tracks, _, _ := names(r)
	assert.Equal(t, []string{"Hit 1", "hit 2", "Hit 10"}, tracks)
}

// Search scans every row of a kind, so it is measured on a large library:
// go test -run '^$' -bench Search ./internal/library/
func BenchmarkSearchSixtyThousandTracks(b *testing.B) {
	words := []string{"summer", "night", "Björk", "love", "river", "Ænima", "dream", "城市", "fire", "blue"}
	var songs []song
	for i := range 60000 {
		w := func(k int) string { return words[(i/k)%len(words)] }
		songs = append(songs, song{fmt.Sprintf("%s %s %d", w(1), w(7), i), fmt.Sprintf("Artist %s %d", w(3), i%900),
			fmt.Sprintf("%s Album %d", w(11), i/12), fmt.Sprintf("Artist %d", i/12%900)})
	}
	s := searchStore(b, songs)
	ctx := context.Background()
	for _, q := range []string{"summer", "bjork night", "e", "zzz"} {
		b.Run(q, func(b *testing.B) {
			for b.Loop() {
				_, err := s.Search(ctx, "l", q, 50)
				require.NoError(b, err)
			}
		})
	}
}
