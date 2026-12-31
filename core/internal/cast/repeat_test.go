package cast

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// repeatsTold is what the receiver was told to repeat, in order.
func repeatsTold(commands func() []map[string]any) []any {
	var out []any
	for _, c := range commands() {
		if c["cmd"] == "repeat" || c["cmd"] == "queue" && c["repeat"] != nil {
			out = append(out, c["repeat"])
		}
	}
	return out
}

func TestRepeatOneReachesTheReceiver(t *testing.T) {
	s := testenv.NewSteps(t)
	b, pl, commands := newBridge(s.T, "3")
	told := func(want ...any) {
		require.Eventually(s, func() bool { return slices.Equal(want, repeatsTold(commands)) }, testenv.Wait, 5*time.Millisecond,
			"want %v", want)
	}
	cmds := func() (out []any) {
		for _, c := range commands() {
			if c["cmd"] == "queue" || c["cmd"] == "edit" || c["cmd"] == "jump" {
				out = append(out, c["cmd"])
			}
		}
		return out
	}

	s.Step("set before the cast, it goes with the queue")
	b.SetRepeatOne(true)
	require.NoError(s, b.Play(context.Background(), "tv1"))
	require.Eventually(s, func() bool { u, _ := pl.seen(); return len(u) > 0 }, testenv.Wait, 5*time.Millisecond)
	told("item")

	s.Step("changing it leaves the song playing")
	b.SetRepeatOne(false)
	b.SetRepeatOne(true)
	told("item", "", "item")
	assert.Equal(s, []any{"queue"}, cmds()[:1])
	assert.NotContains(s, cmds()[1:], "queue")

	s.Step("an entry before the one a stop rule ends at still repeats")
	// The fake receiver is on the second entry.
	b.Load(pl.items, 0, -1, true)
	require.Eventually(s, func() bool { return lastCmd(commands) == "edit" }, testenv.Wait, 5*time.Millisecond)
	told("item", "", "item")

	s.Step("a skip onto the stop entry plays it once")
	b.Load(pl.items, 1, 0, true)
	told("item", "", "item", "")
	require.Eventually(s, func() bool { return lastCmd(commands) == "jump" }, testenv.Wait, 5*time.Millisecond)

	s.Step("and a skip back repeats again")
	b.Load(pl.items, 0, 0, true)
	told("item", "", "item", "", "item")
}
