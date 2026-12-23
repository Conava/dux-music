package holdoff

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/source"
)

type held struct {
	error
	d time.Duration
}

func (h held) HeldFor() time.Duration { return h.d }
func (h held) Unwrap() error          { return h.error }

// A gate that is open already must not let a refused queue run hot.
func TestARefusalWithoutAGateWaitsAllTheSame(t *testing.T) {
	board := New(func(string, bool) time.Duration { return 0 })
	ref := source.Ref{Library: "yt", ID: "a"}
	assert.True(t, board.Later(ref, source.ErrBotCheck))
	_, waits := board.Waits(ref)
	assert.True(t, waits)
}

func TestBoard(t *testing.T) {
	a, b, other := source.Ref{Library: "yt", ID: "a"}, source.Ref{Library: "yt", ID: "b"}, source.Ref{Library: "srv", ID: "a"}
	age := fmt.Errorf("gate: %w", source.ErrAgeRestricted)
	tests := []struct {
		name         string
		err          error
		later        bool
		wait         time.Duration
		code         string
		neighbour    bool // b waits as well
		opensEarlier bool // the gate can end it
	}{
		{"refused as a bot", fmt.Errorf("x: %w", source.ErrBotCheck), true, 15 * time.Minute, "botCheck", true, true},
		{"too many requests", source.ErrTooManyRequests, true, 15 * time.Minute, "tooManyRequests", true, true},
		{"held back", held{source.ErrRateLimited, 30 * time.Second}, true, 30 * time.Second, "rateLimited", true, false},
		{"offline", source.ErrNoConnection, true, plainWait, "noConnection", true, false},
		{"its turn hasn't come", held{age, time.Minute}, true, time.Minute, "", false, true},
		{"signed runs pause", held{fmt.Errorf("%w %w", age, source.ErrBotCheck), time.Minute}, true, time.Minute, "botCheck", false, true},
		{"age-restricted without a session", age, false, 0, "", false, false},
		{"unavailable", source.ErrTrackUnavailable, false, 0, "", false, false},
		{"anything else", errors.New("no"), false, 0, "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(1_800_000_000, 0)
			gate := 15 * time.Minute
			board := New(func(string, bool) time.Duration { return gate })
			board.now = func() time.Time { return now }
			waits := func(ref source.Ref) bool { board.Look(); _, w := board.Waits(ref); return w }
			assert.Equal(t, tt.later, board.Later(a, tt.err))
			code, w := board.Waits(a)
			assert.Equal(t, tt.later, w)
			assert.Equal(t, tt.code, code)
			assert.Equal(t, tt.neighbour, waits(b))
			assert.False(t, waits(other))
			if !tt.later {
				return
			}
			now = now.Add(tt.wait - time.Millisecond)
			assert.True(t, waits(a))
			if tt.opensEarlier {
				now = now.Add(time.Hour)
				assert.True(t, waits(a), "another track had the turn")
			}
			gate = 0
			assert.Equal(t, !tt.opensEarlier, waits(a))
			now = now.Add(time.Millisecond)
			assert.False(t, waits(a))
		})
	}
}

// A queue of a thousand waiting tracks asks its service's gate once a look.
func TestALookAsksEachGateOnce(t *testing.T) {
	asked := 0
	board := New(func(string, bool) time.Duration { asked++; return time.Hour })
	age := held{source.ErrAgeRestricted, time.Minute}
	for i := range 1000 {
		board.Later(source.Ref{Library: "yt", ID: fmt.Sprint(i)}, age)
	}
	asked = 0
	board.Look()
	for i := range 1000 {
		_, waits := board.Waits(source.Ref{Library: "yt", ID: fmt.Sprint(i)})
		assert.True(t, waits)
	}
	assert.Equal(t, 1, asked)

	// Forgotten ones leave nothing behind.
	for i := range 999 {
		board.Forget(source.Ref{Library: "yt", ID: fmt.Sprint(i)})
	}
	assert.Len(t, board.tracks, 1)
	board.Drop("yt")
	asked = 0
	board.Look()
	assert.Zero(t, asked)
}

func TestAwayCountsOnlyAServerThatCannotBeReached(t *testing.T) {
	ref := source.Ref{Library: "srv", ID: "t"}
	for name, tt := range map[string]struct {
		err   error
		gated bool
		want  bool
	}{
		"not reached":     {source.ErrNoConnection, false, true},
		"another failure": {errors.New("broken file"), false, false},
		"behind a gate":   {source.ErrNoConnection, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := New(func(string, bool) time.Duration { return 0 })
			v, ok := b.Away(&Tally{}, "srv", ref, tt.err, tt.gated, func() bool { return true })
			assert.Equal(t, tt.want, ok)
			_, waits := b.Waits(ref)
			assert.Equal(t, tt.want, waits, "the library waits")
			assert.Equal(t, tt.want, v.Wait > 0)
		})
	}
}
