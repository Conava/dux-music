package local

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestDetails(t *testing.T) {
	st := testenv.NewSteps(t)
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "Ex/a.wav")
	writeWAV(t, path, map[string][]string{taglib.Title: {"A"}, taglib.Album: {"Ex"}, taglib.DiscNumber: {"1/2"}, taglib.Genre: {"Jazz", "Funk"},
		"REPLAYGAIN_TRACK_GAIN": {"-6.5 dB"}, "REPLAYGAIN_TRACK_PEAK": {"0.98"}, "REPLAYGAIN_ALBUM_PEAK": {"-1"},
		"MUSICBRAINZ_TRACKID": {"rec-1"}, "MUSICBRAINZ_ALBUMID": {"al-1"}})
	writeWAV(t, filepath.Join(root, "Ex/b.wav"), map[string][]string{taglib.Title: {"B"}, taglib.Album: {"Ex"}, taglib.DiscNumber: {"2"},
		taglib.Genre: {"Jazz"}})
	s, _ := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	st.Step("a track is read from its file")
	d, err := s.Details(ctx, "track", hashID(path))
	require.NoError(st, err)
	assert.Equal(st, []any{"WAV", 8000, 1, 16, 2}, []any{d.Format, d.SampleRate, d.Channels, d.BitDepth, d.DiscCount})
	assert.Greater(st, d.Size, int64(16044), "the file with its tags")
	assert.Equal(st, []string{"Jazz", "Funk"}, d.Genres)
	require.NotNil(st, d.ReplayGain)
	assert.InDelta(st, -6.5, *d.ReplayGain.TrackGain, 0.001)
	assert.InDelta(st, 0.98, *d.ReplayGain.TrackPeak, 0.001)
	assert.Nil(st, d.ReplayGain.AlbumPeak, "a peak out of range")
	assert.Equal(st, map[string]string{"recordingId": "rec-1", "albumId": "al-1"}, d.MusicBrainz)
	assert.Equal(st, []string{"A"}, d.Tags[taglib.Title])

	st.Step("an album is summed up over its tracks")
	albums, err := s.Albums(ctx, "")
	require.NoError(st, err)
	require.Len(st, albums, 1)
	got, err := s.Details(ctx, "album", albums[0].ID)
	require.NoError(st, err)
	assert.Equal(st, filepath.Join(root, "Ex"), got.Path)
	assert.Equal(st, "WAV", got.Format)
	assert.Equal(st, 2, got.DiscCount)
	assert.Greater(st, got.Size, d.Size)
	assert.ElementsMatch(st, []string{"Jazz; Funk", "Jazz"}, got.Genres)
	assert.Equal(st, map[string]string{"albumId": "al-1"}, got.MusicBrainz, "only the ids an album has")

	st.Step("what isn't there is an error")
	for _, c := range [][2]string{{"track", "nothing"}, {"album", "nothing"}, {"genre", "Jazz"}} {
		_, err := s.Details(ctx, c[0], c[1])
		assert.Error(st, err, c)
	}
}
