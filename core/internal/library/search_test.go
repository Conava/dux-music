package library

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// song is one indexed file; its album and album artist ids derive from the names.
type song struct{ title, artist, album, albumArtist string }

func searchStore(t testing.TB, songs []song) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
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

// Search ignores case and accents, needs every word in a track's own fields,
// ranks exact before prefix before word start before elsewhere, and keeps the
// best when more match than the limit.
func TestSearch(t *testing.T) {
	var summer []song
	for i := range 60 {
		summer = append(summer, song{fmt.Sprintf("Afterglow %02d", i), fmt.Sprintf("Band %02d", i), fmt.Sprintf("Run Summer %02d", i), ""})
	}
	summer = append(summer, song{"Hit 1", "Machines Black", "Summer Hits 2003", "Various Artists"})
	var love []song
	for i := range 60 {
		love = append(love, song{fmt.Sprintf("Alpha Love %02d", i), "A", "Album", ""})
	}
	love = append(love, song{"Love", "Z", "Zeta", ""}, song{"Lovely Day", "Z", "Zeta", ""})
	bjork := []song{{"Jóga", "Björk", "Homogenic", ""}, {"Army of Me", "björk", "Post", ""}, {"Unrelated", "Someone", "Else", ""}}
	// The second track matches "daft" through its album artist only, which
	// isn't one of a track's search fields.
	daft := []song{
		{"Lose Yourself Tonight", "Daft Robots feat. Pharrell Williams", "Random Access Daydreams", "Daft Robots"},
		{"Lose Control", "Other Band", "Random Access Daydreams", "Daft Robots"},
		{"Daft Punk Is Playing", "LCD", "Sound", ""},
	}
	both := []string{"Army of Me", "Jóga"}
	bothAlbums, bothArtists := []string{"Homogenic", "Post"}, []string{"björk", "Björk"}
	none := []string{}
	exact := func(tracks, albums, artists []string) func(*testing.T, source.SearchResult) {
		return func(t *testing.T, r source.SearchResult) {
			gotTracks, gotAlbums, gotArtists := names(r)
			assert.ElementsMatch(t, tracks, gotTracks)
			assert.ElementsMatch(t, albums, gotAlbums)
			assert.ElementsMatch(t, artists, gotArtists)
		}
	}
	for _, tt := range []struct {
		name  string
		songs []song
		years string // the album whose tracks are from 1999
		query string
		check func(*testing.T, source.SearchResult)
	}{
		{"the album called Summer Hits ranks above albums that only contain summer", summer, "", "summer", func(t *testing.T, r source.SearchResult) {
			tracks, albums, _ := names(r)
			require.Len(t, albums, 50)
			assert.Equal(t, "Summer Hits 2003", albums[0])
			assert.Equal(t, "Hit 1", tracks[0], "a track on it comes before tracks on albums that only contain the word")
		}},
		{"bjork finds Björk", bjork, "", "bjork", exact(both, bothAlbums, bothArtists)},
		{"BJÖRK finds björk", bjork, "", "BJÖRK", exact(both, bothAlbums, bothArtists)},
		{"joga finds Jóga", bjork, "", "joga", exact([]string{"Jóga"}, none, none)},
		{"daft lose needs both words", daft, "", "daft lose", exact([]string{"Lose Yourself Tonight"}, none, none)},
		{"an exact title is kept when more than the limit match", love, "", "love", func(t *testing.T, r source.SearchResult) {
			tracks, _, _ := names(r)
			require.Len(t, tracks, 50)
			assert.Equal(t, []string{"Love", "Lovely Day", "Alpha Love 00"}, tracks[:3], "exact, then prefix, then word start")
		}},
		{"a year finds its albums, a title above it", []song{{"Song", "A", "Old", ""}, {"Other", "B", "New", ""}, {"1999", "C", "Party", ""}}, "Old", "1999",
			func(t *testing.T, r source.SearchResult) {
				tracks, albums, _ := names(r)
				assert.Equal(t, []string{"1999", "Song"}, tracks)
				assert.Equal(t, []string{"Old"}, albums)
			}},
		{"one rank keeps numbers in natural order", []song{{"Hit 10", "A", "X", ""}, {"hit 2", "A", "X", ""}, {"Hit 1", "A", "X", ""}}, "", "hit",
			func(t *testing.T, r source.SearchResult) {
				tracks, _, _ := names(r)
				assert.Equal(t, []string{"Hit 1", "hit 2", "Hit 10"}, tracks)
			}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := searchStore(t, tt.songs)
			if tt.years != "" {
				_, err := s.db.ExecContext(ctx, "UPDATE tracks SET year = 1999 WHERE album = ?", tt.years)
				require.NoError(t, err)
				_, err = s.db.ExecContext(ctx, "UPDATE albums SET year = 1999 WHERE name = ?", tt.years)
				require.NoError(t, err)
			}
			r, err := s.Search(ctx, "l", tt.query, 50)
			require.NoError(t, err)
			tt.check(t, r)
		})
	}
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
