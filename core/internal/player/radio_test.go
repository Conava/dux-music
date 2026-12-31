package player

import (
	"cmp"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestARadioPlaysItsSeedWhileTheRestIsOnItsWay(t *testing.T) {
	next := func(ctx context.Context, p *Player) error { return p.Next(ctx) }
	nextThen := func(then ...func(context.Context, *Player) error) func(context.Context, *Player) error {
		return func(ctx context.Context, p *Player) error {
			err := p.Next(ctx)
			for _, do := range then {
				err = errors.Join(err, do(ctx, p))
			}
			return err
		}
	}
	pause := func(ctx context.Context, p *Player) error { return p.Pause(ctx) }
	previous := func(ctx context.Context, p *Player) error { return p.Previous(ctx) }
	jump := func(ctx context.Context, p *Player) error { return p.Jump(ctx, 0) }
	end := func(ctx context.Context, p *Player) error {
		return p.do(ctx, func(context.Context) error {
			p.moveOn(func() {})
			return nil
		})
	}
	stopAtEnd := func(ctx context.Context, p *Player) error {
		q, err := p.Queue(ctx)
		if err != nil {
			return err
		}
		return errors.Join(p.SetSleepAfter(ctx, 0), p.RemoteRanOut(ctx, q.Items[0].UID))
	}
	enqueue := func(ctx context.Context, p *Player) error { return p.Enqueue(ctx, tracks("mine"), false) }
	for name, tc := range map[string]struct {
		brings    []source.Track
		fails     error
		meanwhile func(context.Context, *Player) error
		want      []string
		plays     string
		state     State
		noAuto    bool
		code      string
	}{
		"the rest joins behind the seed":               {brings: tracks("b", "c"), want: []string{"a", "b", "c"}, plays: "a"},
		"a blocked artist stays out":                   {brings: tracks("blocked", "b"), want: []string{"a", "b"}, plays: "a"},
		"next goes to the radio's first track":         {brings: tracks("b", "c"), meanwhile: next, want: []string{"a", "b", "c"}, plays: "b"},
		"without a radio autoplay follows":             {fails: errors.New("gone"), want: []string{"a", "auto"}, plays: "a", code: CodeNoRadio},
		"next without a radio goes on to autoplay":     {fails: errors.New("gone"), meanwhile: next, want: []string{"a", "auto"}, plays: "auto", code: CodeNoRadio},
		"a newer queue keeps the radio out":            {brings: tracks("b"), meanwhile: func(ctx context.Context, p *Player) error { return p.Play(ctx, tracks("x", "y"), 0, Origin{}) }, want: []string{"x", "y"}, plays: "x"},
		"a track queued by hand stays behind the rest": {brings: tracks("b"), meanwhile: enqueue, want: []string{"a", "b", "mine"}, plays: "a"},
		"next outlasts the end of the seed":            {fails: errors.New("gone"), meanwhile: nextThen(end), noAuto: true, want: []string{"a", "auto"}, plays: "auto", code: CodeNoRadio},
		"next and the end of the seed are one step":    {brings: tracks("b", "c"), meanwhile: nextThen(end), want: []string{"a", "b", "c"}, plays: "b"},
		"a stop at the seed's end outlasts next":       {brings: tracks("b"), meanwhile: nextThen(stopAtEnd), want: []string{"a", "b"}, plays: "a", state: StateStopped},
		"a pause takes next back":                      {fails: errors.New("gone"), meanwhile: nextThen(pause), want: []string{"a", "auto"}, plays: "a", state: StatePaused, code: CodeNoRadio},
		"previous takes next back":                     {brings: tracks("b"), meanwhile: nextThen(previous), want: []string{"a", "b"}, plays: "a"},
		"a jump takes next back":                       {brings: tracks("b"), meanwhile: nextThen(jump), want: []string{"a", "b"}, plays: "a"},
		"a track moved on to since next stays":         {brings: tracks("b"), meanwhile: nextThen(enqueue, next), want: []string{"a", "mine", "b"}, plays: "mine"},
		"next past tracks that can't play shows them":  {brings: tracks("gone"), meanwhile: next, want: []string{"a", "gone", "auto"}, plays: "a"},
	} {
		t.Run(name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.AutoContinue = ContinueSimilar
			if tc.noAuto {
				opts.AutoContinue = ContinueOff
			}
			codes := make(chan string, 10)
			var shown atomic.Int64
			p, ctx := castPlayer(t, Config{Options: opts,
				Resolver: skipper{"gone": true},
				Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
					return tracks("auto"), nil, nil
				},
				Blocked: func(it Item) bool { return it.Auto && it.Track.ID == "blocked" },
				Publish: func(topic string, data any) {
					if e, ok := data.(map[string]string); ok && topic == TopicError {
						codes <- e["code"]
					}
					if q, ok := data.(QueueSnapshot); ok && topic == TopicQueue {
						shown.Store(int64(len(q.Items)))
					}
				}})
			asked, release := make(chan struct{}, 1), make(chan struct{})
			require.NoError(t, p.PlayRadio(ctx, tracks("a")[0], Origin{Kind: "radio", ID: "a"}, func(ctx context.Context) ([]source.Track, error) {
				asked <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
				return tc.brings, tc.fails
			}))
			within(t, asked, "the radio was never asked for")
			st, err := p.Status(ctx)
			require.NoError(t, err)
			require.Equal(t, "a", st.Track.ID, "the seed waits for nothing")
			require.Equal(t, []string{"a"}, queueIDs(t, ctx, p))
			if tc.meanwhile != nil {
				require.NoError(t, tc.meanwhile(ctx, p))
			}
			close(release)

			assert.Eventually(t, func() bool {
				st, err := p.Status(ctx)
				return err == nil && queued(ctx, p) == len(tc.want) && shown.Load() == int64(len(tc.want)) &&
					st.Track.ID == tc.plays && st.State == cmp.Or(tc.state, StatePlaying)
			}, testenv.Wait, 5*time.Millisecond)
			assert.Equal(t, tc.want, queueIDs(t, ctx, p))
			if tc.code != "" {
				assert.Equal(t, tc.code, within(t, codes, "the missing radio was never told"))
			}
		})
	}
}

func TestAStopAfterNextKeepsTheRadioQuiet(t *testing.T) {
	release := make(chan struct{})
	p, ctx := castPlayer(t, Config{Options: DefaultOptions(), Resolver: skipper{}})
	require.NoError(t, p.PlayRadio(ctx, tracks("a")[0], Origin{Kind: "radio"}, func(context.Context) ([]source.Track, error) {
		<-release
		return tracks("b"), nil
	}))
	require.NoError(t, p.Next(ctx))
	require.NoError(t, p.Stop(ctx))
	close(release)

	require.Eventually(t, func() bool { return queued(ctx, p) == 2 }, testenv.Wait, 5*time.Millisecond)
	st, err := p.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, StateStopped, st.State)
	assert.Equal(t, "a", st.Track.ID)
}
