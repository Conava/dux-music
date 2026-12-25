package history

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
)

// With a switch off nothing of that kind is stored, what is there stays, and
// taking something back still works.
func TestWhatIsSwitchedOffIsNotStored(t *testing.T) {
	ctx := context.Background()
	favorite := true
	for _, tc := range []struct {
		name                   string
		listening, suggestions bool
		listens, reactions     int
		shown, rejected        int
	}{
		{name: "both on", listening: true, suggestions: true, listens: 2, reactions: 3, shown: 2, rejected: 1},
		{name: "suggestions off", listening: true, listens: 2, reactions: 3, shown: 1},
		{name: "history off", listens: 1, reactions: 1, shown: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := recordStore(t)
			// From while both were on.
			_, err := s.Record(ctx, ended(1, trackA, testNow-900, 150, player.EndPlayed))
			require.NoError(t, err)
			require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Tracks: []source.Ref{{Library: "l", ID: "old"}}}))
			require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("old")}))

			s.Recording = func() (bool, bool) { return tc.listening, tc.suggestions }
			stored, err := s.Record(ctx, ended(2, trackB, testNow-100, 90, player.EndPlayed))
			require.NoError(t, err)
			assert.Equal(t, tc.listening, stored)
			require.NoError(t, s.React(ctx, ipc.Reaction{Library: "l", Kind: "track", ID: "a", Favorite: &favorite, Told: time.Now()}))
			require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Added: true, Tracks: []source.Ref{{Library: "l", ID: "new"}}}))
			require.NoError(t, s.Suggested(ctx, []Suggestion{suggestion("new")}))
			require.NoError(t, s.TurnedDown(ctx, player.TurnedDown{Track: trackB, Told: time.Now()}))

			got := tables(t, s)
			assert.Equal(t, tc.listens, got["listens"])
			assert.Equal(t, tc.reactions, got["reactions"])
			var shown, rejected int
			require.NoError(t, s.db.QueryRowContext(ctx, "SELECT ifnull(sum(shown),0), ifnull(sum(rejected),0) FROM suggestions").Scan(&shown, &rejected))
			assert.Equal(t, tc.shown, shown)
			assert.Equal(t, tc.rejected, rejected)
			plays, err := s.List(ctx, 10, 0)
			require.NoError(t, err)
			assert.Len(t, plays, tc.listens, "what was recorded before stays readable")
		})
	}
}

// A track that played while the history was off doesn't appear when it is
// turned on before the track ends.
func TestAListenBegunWhileOffStaysOut(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	on := false
	s.Recording = func() (bool, bool) { return on, on }
	running := player.Listen{Seq: 7, Track: trackA, Start: testNow - 200, Heard: 100, Duration: 200, Counted: true}
	_, err := s.Record(ctx, running)
	require.NoError(t, err)

	on = true
	running.Heard, running.End = 180, player.EndPlayed
	stored, err := s.Record(ctx, running)
	require.NoError(t, err)
	assert.False(t, stored)
	assert.Zero(t, tables(t, s)["listens"])
}

// Undo after the switch went off still removes what was stored.
func TestUndoWorksWhileOff(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	turned := player.TurnedDown{Track: trackA, Told: time.Now()}
	require.NoError(t, s.TurnedDown(ctx, turned))
	removed := ipc.PlaylistChange{Tracks: []source.Ref{{Library: "l", ID: "a"}}}
	require.NoError(t, s.PlaylistEdited(ctx, removed))

	s.Recording = func() (bool, bool) { return false, false }
	turned.Undone = true
	require.NoError(t, s.TurnedDown(ctx, turned))
	removed.Undo = true
	require.NoError(t, s.PlaylistEdited(ctx, removed))

	assert.Zero(t, tables(t, s)["reactions"])
	var n int
	require.NoError(t, s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM suggestions").Scan(&n))
	assert.Zero(t, n)
}

// Undo of something that wasn't stored leaves what was stored before.
func TestUndoOfWhatWasNotStoredTakesNothing(t *testing.T) {
	ctx := context.Background()
	s := recordStore(t)
	turned := player.TurnedDown{Track: trackA, Told: time.Now()}
	removed := ipc.PlaylistChange{Tracks: []source.Ref{{Library: "l", ID: "a"}}}
	require.NoError(t, s.TurnedDown(ctx, turned))
	require.NoError(t, s.PlaylistEdited(ctx, removed))

	on := false
	s.Recording = func() (bool, bool) { return on, on }
	require.NoError(t, s.TurnedDown(ctx, turned))
	require.NoError(t, s.PlaylistEdited(ctx, removed))
	on = true
	undone, undo := turned, removed
	undone.Undone, undo.Undo = true, true
	require.NoError(t, s.TurnedDown(ctx, undone))
	require.NoError(t, s.PlaylistEdited(ctx, undo))

	assert.Equal(t, 1, tables(t, s)["reactions"])
	assert.Equal(t, []string{"1"}, lines(t, s, "SELECT sum(rejected) FROM suggestions"))

	require.NoError(t, s.TurnedDown(ctx, undone))
	require.NoError(t, s.PlaylistEdited(ctx, undo))
	assert.Zero(t, tables(t, s)["reactions"], "the stored one can still be undone")
}
