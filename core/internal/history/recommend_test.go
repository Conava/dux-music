package history

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func TestAnOlderHistoryTakesArtistChoicesAndKeepsThemWhenCleared(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.db")
	old, err := library.OpenDB(ctx, path, migrations[:8])
	require.NoError(s, err)
	require.NoError(s, old.Close())
	h, err := Open(ctx, path)
	require.NoError(s, err)
	defer func() { h.Close() }()
	choice := ArtistChoice{Key: "someone", Library: "l", ArtistID: "7", Artist: "Someone", HiddenAt: 5}
	require.NoError(s, h.ChooseArtist(ctx, choice))
	require.NoError(s, h.KeepRecommended(ctx, h.Generation(), []Recommended{{Day: 20260301, Shelf: "discover", Items: []byte("{}")}}, 0))
	require.NoError(s, h.KeepSimilarList(ctx, h.Generation(), SimilarList{Source: "tracks", Library: "l", Seed: "t", At: 9, Items: []byte("[]")}))

	s.Step("deleting the history deletes what was made of it, not the choice")
	before := h.Generation()
	require.NoError(s, h.Clear(ctx))
	require.ErrorIs(s, h.KeepRecommended(ctx, before, []Recommended{{Day: 20260301, Shelf: "discover", Items: []byte("{}")}}, 0), ErrCleared)
	require.ErrorIs(s, h.KeepSimilarList(ctx, before, SimilarList{Source: "tracks", Seed: "t", At: 9, Items: []byte("[]")}), ErrCleared)
	shelves, err := h.Recommended(ctx, 0)
	require.NoError(s, err)
	assert.Empty(s, shelves)
	lists, err := h.SimilarLists(ctx, time.Unix(0, 0))
	require.NoError(s, err)
	assert.Empty(s, lists)
	require.NoError(s, h.Close())
	h, err = Open(ctx, path)
	require.NoError(s, err)
	choices, err := h.ArtistChoices(ctx)
	require.NoError(s, err)
	assert.Equal(s, []ArtistChoice{choice}, choices)

	s.Step("taken back, nothing is left")
	choice.HiddenAt = 0
	require.NoError(s, h.ChooseArtist(ctx, choice))
	choices, err = h.ArtistChoices(ctx)
	require.NoError(s, err)
	assert.Empty(s, choices)
}

func TestListensReadBackAsTheyWereTold(t *testing.T) {
	ctx := t.Context()
	s := openStore(t)
	s.loc = time.FixedZone("east", 2*3600)
	track := source.Track{Library: "l", ID: "a", Title: "A", AlbumID: "x", Duration: 200}
	require.NoError(t, s.writeRows(ctx, "l", []source.Track{{ID: "a", Title: "A", PlayCount: 5, LastPlayed: 80}, {ID: "b", Title: "B", PlayCount: 1}}, 1))
	require.NoError(t, record(ctx, s, player.Listen{Seq: 1, Track: track, Start: 1000, Heard: 150, Duration: 200, Counted: true, Began: player.BeganPicked, End: player.EndPlayed,
		Origin: player.Origin{Kind: "album", Library: "l", ID: "x", Name: "X"}}))
	require.NoError(t, record(ctx, s, player.Listen{Seq: 2, Track: track, Start: 2000, Heard: 9, Duration: 200, Began: player.BeganAuto, End: player.EndNext, Auto: true, Shuffle: true}))
	_, err := s.Import(ctx, []Imported{{Track: track, StartedAt: 500, Heard: 200}}, nil)
	require.NoError(t, err)

	var got []Heard
	require.NoError(t, s.EachHeard(ctx, func(h Heard) { got = append(got, h) }))
	row := got[0].Track
	assert.Equal(t, []Heard{
		{Track: row, At: 500, Local: 7700, Seconds: 200, Duration: 200, Counted: true, Imported: true},
		{Track: row, Origin: got[1].Origin, At: 1000, Local: 8200, Seconds: 150, Duration: 200, Counted: true, Began: player.BeganPicked, End: player.EndPlayed},
		{Track: row, At: 2000, Local: 9200, Seconds: 9, Duration: 200, Auto: true, Shuffle: true, Began: player.BeganAuto, End: player.EndNext},
	}, got)
	tracks, err := s.HeardTracks(ctx)
	require.NoError(t, err)
	assert.Equal(t, "A", tracks[row].Title)
	origins, err := s.HeardOrigins(ctx)
	require.NoError(t, err)
	assert.Equal(t, "X", origins[got[1].Origin].Name)

	plays, err := s.ServerPlays(ctx)
	require.NoError(t, err)
	require.Len(t, plays, 2)
	assert.Equal(t, 3, plays[0].Count, "without the two counted here")
	assert.Equal(t, 1, plays[1].Count)
}
