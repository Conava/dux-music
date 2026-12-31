package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// awaySource is a server that can't be reached.
type awaySource struct{ *shelfSource }

func (awaySource) Ping(context.Context) (source.ServerInfo, error) {
	return source.ServerInfo{}, source.ErrNoConnection
}

// The player asks again after an error only.
func TestAContinueFailsWhileTheOnlySourceIsAway(t *testing.T) {
	rig := newRecsRig(t, 2, func(s *shelfSource) source.Source { return awaySource{s} })
	_, err := rig.libs.Retry(t.Context(), rig.tracks[0].Library)
	require.NoError(t, err)
	for _, mode := range []string{player.ContinueSimilar, player.ContinueRandom} {
		ts, _, err := continueQueue(rig.libs)(t.Context(), mode, rig.tracks[:1], map[source.Ref]bool{})
		require.Error(t, err, mode)
		require.Empty(t, ts)
	}
}

// A source whose service refuses streams adds nothing to the queue either.
func TestAContinuePicksNothingOfAHeldSource(t *testing.T) {
	rig := newRecsRig(t, 4, func(s *shelfSource) source.Source { return s })
	pick := func(mode string) []source.Track {
		ts, _, err := continueQueue(rig.libs)(t.Context(), mode, rig.tracks[:1], map[source.Ref]bool{})
		require.NoError(t, err, mode)
		return ts
	}
	require.NotEmpty(t, pick(player.ContinueRandom))
	require.True(t, rig.libs.StreamFailed(rig.tracks[0].Ref(), source.ErrNoConnection))
	for _, mode := range []string{player.ContinueSimilar, player.ContinueRandom} {
		require.Empty(t, pick(mode), mode)
	}
}
