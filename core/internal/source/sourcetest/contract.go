// Package sourcetest holds the contract every server library keeps, for the
// tests of its package.
package sourcetest

import (
	"context"
	"os"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// Library is what the contract asks of a server library.
type Library interface {
	source.Source
	Artists(context.Context) ([]source.Artist, error)
	Albums(context.Context, string) ([]source.Album, error)
	Album(context.Context, string) (source.Album, error)
	Search(context.Context, string, int) (source.SearchResult, error)
	RandomTracks(context.Context, int) ([]source.Track, error)
	ArtistInfo(context.Context, string) (source.ArtistInfo, error)
	Lyrics(context.Context, string) (*duxlyrics.Lyrics, error)
	Cover(context.Context, string, int) (string, error)
	NowPlaying(context.Context, string) error
	Scrobble(context.Context, string, time.Time) error
	SetFavorite(context.Context, string, string, bool) error
	Favorites(context.Context) (source.SearchResult, error)
	Playlists(context.Context) ([]source.Playlist, error)
	Playlist(context.Context, string) (source.Playlist, error)
	CreatePlaylist(context.Context, string, []string) (source.Playlist, error)
	DeletePlaylist(context.Context, string) error
	Details(context.Context, string, string) (source.Details, error)
	Notices() []source.Notice
}

// Cover is the image the fake server answers with.
const Cover = "\x89PNG\r\n\x1a\ncover"

// Contract runs over a server that holds the artist ar1 "Ann", her album al1
// "Alpha" with the songs t1 "One" and t2 "Two", a playlist pl1 "Mix" of t1, the
// favorite t1, synced lyrics of t1 and Cover as c1; a new playlist is pl2.
// asked says whether the server got a change, revoke makes it refuse the
// sign-in.
func Contract(t *testing.T, lib Library, password string, asked func(change, id string) bool, revoke func()) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	titles := func(tracks []source.Track) []string {
		var out []string
		for _, tr := range tracks {
			assert.Equal(s, lib.Library().ID, tr.Library)
			out = append(out, tr.Title)
		}
		return out
	}

	s.Step("browsing")
	artists, err := lib.Artists(ctx)
	require.NoError(s, err)
	require.Len(s, artists, 1)
	assert.Equal(s, "Ann", artists[0].Name)
	albums, err := lib.Albums(ctx, "ar1")
	require.NoError(s, err)
	require.Len(s, albums, 1)
	assert.Equal(s, "Alpha", albums[0].Name)
	album, err := lib.Album(ctx, "al1")
	require.NoError(s, err)
	assert.Equal(s, []string{"One", "Two"}, titles(album.Tracks))
	track, err := lib.Track(ctx, "t1")
	require.NoError(s, err)
	assert.Equal(s, "One", track.Title)
	for _, kind := range []string{"track", "album"} {
		id := map[string]string{"track": "t1", "album": "al1"}[kind]
		details, err := lib.Details(ctx, kind, id)
		require.NoError(s, err, kind)
		assert.NotEmpty(s, details.Server, kind)
		if kind == "track" {
			assert.Equal(s, "FLAC", details.Format)
		}
	}
	_, err = lib.Details(ctx, "artist", "ar1")
	require.Error(s, err)
	info, err := lib.ArtistInfo(ctx, "ar1")
	require.NoError(s, err)
	assert.Equal(s, "Sings.", info.Biography)
	found, err := lib.Search(ctx, "o", 5)
	require.NoError(s, err)
	assert.Equal(s, []string{"One", "Two"}, titles(found.Tracks))
	assert.Len(s, found.Artists, 1)
	assert.Len(s, found.Albums, 1)
	random, err := lib.RandomTracks(ctx, 2)
	require.NoError(s, err)
	assert.Len(s, random, 2)

	s.Step("playing")
	u, err := lib.StreamURL(ctx, "t1")
	require.NoError(s, err)
	assert.Contains(s, u, "t1")
	assert.NotContains(s, u, password, "the password stays out of the address")
	require.NoError(s, lib.NowPlaying(ctx, "t1"))
	assert.True(s, asked("playing", "t1"))
	require.NoError(s, lib.Scrobble(ctx, "t1", time.Unix(100, 0)))
	assert.True(s, asked("played", "t1"))
	words, err := lib.Lyrics(ctx, "t1")
	require.NoError(s, err)
	assert.Equal(s, []duxlyrics.Line{{Start: 1, Text: "la"}}, words.Synced)
	path, err := lib.Cover(ctx, "c1", 100)
	require.NoError(s, err)
	data, err := os.ReadFile(path)
	require.NoError(s, err)
	assert.Equal(s, Cover, string(data))

	s.Step("favorites")
	require.NoError(s, lib.SetFavorite(ctx, source.ItemTrack, "t2", true))
	assert.True(s, asked("favorite", "t2"))
	require.NoError(s, lib.SetFavorite(ctx, source.ItemTrack, "t1", false))
	assert.True(s, asked("unfavorite", "t1"))
	require.Error(s, lib.SetFavorite(ctx, "genre", "t1", true))
	favorites, err := lib.Favorites(ctx)
	require.NoError(s, err)
	assert.Equal(s, []string{"One"}, titles(favorites.Tracks))

	s.Step("playlists")
	lists, err := lib.Playlists(ctx)
	require.NoError(s, err)
	require.Len(s, lists, 1)
	assert.Equal(s, "Mix", lists[0].Name)
	list, err := lib.Playlist(ctx, "pl1")
	require.NoError(s, err)
	assert.Equal(s, []string{"One"}, titles(list.Tracks))
	made, err := lib.CreatePlaylist(ctx, "New", []string{"t2"})
	require.NoError(s, err)
	assert.Equal(s, "pl2", made.ID)
	require.NoError(s, lib.DeletePlaylist(ctx, "pl1"))
	assert.True(s, asked("delete", "pl1"))

	s.Step("a plain http server is pointed out")
	codes := func() (out []string) {
		for _, n := range lib.Notices() {
			out = append(out, n.Code)
		}
		return out
	}
	assert.Empty(s, codes(), "https and loopback need no notice")

	s.Step("sign-in lost")
	revoke()
	_, err = lib.Artists(ctx)
	require.ErrorIs(s, err, source.ErrSignInRefused)
	_, err = lib.Playlists(ctx)
	require.ErrorIs(s, err, source.ErrSignInRefused)
}
