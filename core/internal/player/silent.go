package player

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/player/engine"
)

// PlayToNothing makes the built-in player play into nothing, speed times as
// fast as real time, until restore is called. It is for tests that run the
// whole daemon on a machine with no sound server.
func PlayToNothing(speed float64) (restore func()) {
	old := builtinOutput
	builtinOutput = func(context.Context) (engine.Output, error) {
		out := engine.NewNull(false)
		out.Speed = speed
		return out, nil
	}
	return func() { builtinOutput = old }
}
