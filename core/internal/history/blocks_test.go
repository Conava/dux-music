package history

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestBlockedSongsAndTheAccountsDislikes(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	h := openStore(t)
	old := BlockedSong{Library: "yt", ID: "a", Title: "Old", Artist: "Ann", At: 10, Disliked: true}
	newer := BlockedSong{Library: "yt", ID: "b", Title: "New", Artist: "Bob", At: 20}
	blocked := func() []BlockedSong {
		got, err := h.BlockedSongs(ctx)
		require.NoError(s, err)
		return got
	}

	s.Step("blocks are listed latest first and outlive the history")
	require.NoError(s, h.BlockSong(ctx, old))
	require.NoError(s, h.BlockSong(ctx, newer))
	require.NoError(s, h.Clear(ctx))
	assert.Equal(s, []BlockedSong{newer, old}, blocked())

	s.Step("unblocking and replacing all")
	require.NoError(s, h.UnblockSong(ctx, "yt", "b"))
	assert.Equal(s, []BlockedSong{old}, blocked())
	require.NoError(s, h.SetBlockedSongs(ctx, []BlockedSong{newer}))
	assert.Equal(s, []BlockedSong{newer}, blocked())

	s.Step("a dislike the account has outlasts the block until taken back")
	require.NoError(s, h.SetAccountDislike(ctx, "yt", "a", true))
	require.NoError(s, h.SetAccountDislike(ctx, "yt", "a", true))
	require.NoError(s, h.UnblockSong(ctx, "yt", "a"))
	got, err := h.AccountDislikes(ctx)
	require.NoError(s, err)
	assert.Equal(s, []BlockedSong{{Library: "yt", ID: "a"}}, got)
	require.NoError(s, h.SetAccountDislike(ctx, "yt", "a", false))
	got, err = h.AccountDislikes(ctx)
	require.NoError(s, err)
	assert.Empty(s, got)

	s.Step("a title fits the list whatever it holds")
	assert.Equal(s, strings.Repeat("é", maxBlockedText), ClipBlockText(strings.Repeat("é", maxBlockedText+5)+"\x1b"))
}
