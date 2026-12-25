package player

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// A track auto-continue added and the user didn't want is told: removed before
// it played, or left within its first second.
func TestAutoTracksTurnedDownAreTold(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(r *listenRig)
		want []string
	}{
		{name: "removed before it played", do: func(r *listenRig) { r.ok(r.p.Remove(r.ctx, 3)) }, want: []string{"d"}},
		{name: "a picked track removed", do: func(r *listenRig) { r.ok(r.p.Remove(r.ctx, 1)) }},
		{name: "skipped at once", do: func(r *listenRig) { r.ok(r.p.Jump(r.ctx, 1)); r.ok(r.p.Next(r.ctx)) }},
		{name: "left at once", do: func(r *listenRig) { r.ok(r.p.Jump(r.ctx, 2)); r.ok(r.p.Next(r.ctx)) }, want: []string{"c"}},
		{name: "jumped away at once", do: func(r *listenRig) { r.ok(r.p.Jump(r.ctx, 2)); r.ok(r.p.Jump(r.ctx, 0)) }, want: []string{"c"}},
		{name: "gone back at once", do: func(r *listenRig) { r.ok(r.p.Jump(r.ctx, 2)); r.ok(r.p.Previous(r.ctx)) }, want: []string{"c"}},
		{name: "removed as it began", do: func(r *listenRig) { r.ok(r.p.Jump(r.ctx, 2)); r.ok(r.p.Remove(r.ctx, 2)) }, want: []string{"c"}},
		{name: "left after a while", do: func(r *listenRig) { r.ok(r.p.Jump(r.ctx, 2)); r.listen(3); r.ok(r.p.Next(r.ctx)) }},
		{name: "removed after it played", do: func(r *listenRig) {
			r.ok(r.p.Jump(r.ctx, 2))
			r.listen(3)
			r.ok(r.p.Next(r.ctx))
			r.ok(r.p.Remove(r.ctx, 2))
		}},
		{name: "the queue cleared", do: func(r *listenRig) { r.ok(r.p.Clear(r.ctx, false)) }},
		{name: "the queue replaced", do: func(r *listenRig) {
			r.ok(r.p.Jump(r.ctx, 2))
			r.play("a")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				opts := DefaultOptions()
				opts.AutoContinue = ContinueOff
				var got []string
				r := newListenRig(t, Config{Options: opts,
					Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
						c := tracks("c", "d")
						for i := range c {
							c[i].Duration = fakeDuration
						}
						return c, nil, nil
					}})
				r.turnedDown = func(v TurnedDown) { got = append(got, v.Track.ID) }
				r.play("a", "b")
				r.ok(r.p.Continue(r.ctx, ContinueSimilar))
				synctest.Wait()
				tc.do(r)
				synctest.Wait()
				assert.Equal(t, tc.want, got)
				r.quit()
			})
		})
	}
}

// A track that was heard wasn't turned down, and one that was is told once.
func TestATrackIsTurnedDownOnceAndOnlyUnheard(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(r *listenRig, restart func() *listenRig) *listenRig
		want []string
	}{
		{name: "heard, gone back and removed", do: func(r *listenRig, _ func() *listenRig) *listenRig {
			r.ok(r.p.Jump(r.ctx, 2))
			r.listen(35)
			r.ok(r.p.Jump(r.ctx, 0))
			r.ok(r.p.Remove(r.ctx, 2))
			return r
		}},
		{name: "heard, come back to and left at once", do: func(r *listenRig, _ func() *listenRig) *listenRig {
			r.ok(r.p.Jump(r.ctx, 2))
			r.listen(35)
			r.ok(r.p.Next(r.ctx))
			r.listen(1)
			r.ok(r.p.Previous(r.ctx))
			r.ok(r.p.Next(r.ctx))
			return r
		}},
		{name: "heard before a restart", do: func(r *listenRig, restart func() *listenRig) *listenRig {
			r.ok(r.p.Jump(r.ctx, 2))
			r.listen(25)
			r = restart()
			r.ok(r.p.Resume(r.ctx))
			r.ok(r.p.Next(r.ctx))
			return r
		}},
		{name: "heard, stopped and resumed", do: func(r *listenRig, _ func() *listenRig) *listenRig {
			r.ok(r.p.Jump(r.ctx, 2))
			r.listen(20)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Resume(r.ctx))
			r.ok(r.p.Next(r.ctx))
			return r
		}},
		{name: "left at once twice, then removed", want: []string{"c"}, do: func(r *listenRig, _ func() *listenRig) *listenRig {
			r.ok(r.p.Jump(r.ctx, 2))
			r.ok(r.p.Next(r.ctx))
			r.listen(1)
			r.ok(r.p.Previous(r.ctx))
			r.ok(r.p.Next(r.ctx))
			r.ok(r.p.Remove(r.ctx, 2))
			return r
		}},
		{name: "last, Next while nothing can follow, then heard", do: func(r *listenRig, _ func() *listenRig) *listenRig {
			r.ok(r.p.Remove(r.ctx, 3))
			r.ok(r.p.Jump(r.ctx, 2))
			for range 3 {
				require.Error(r.t, r.p.Next(r.ctx))
				synctest.Wait()
			}
			r.listen(35)
			return r
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var got []string
				cfg := autoRigConfig(t)
				start := func() *listenRig {
					r := newListenRig(t, cfg)
					r.turnedDown = func(v TurnedDown) { got = append(got, v.Track.ID) }
					return r
				}
				r := start()
				r.play("a", "b")
				r.ok(r.p.Continue(r.ctx, ContinueSimilar))
				r = tc.do(r, func() *listenRig {
					r.quit()
					return start()
				})
				synctest.Wait()
				// the removal that sets the last row up is told rightly
				if tc.name == "last, Next while nothing can follow, then heard" {
					got = got[1:]
				}
				assert.ElementsMatch(t, tc.want, got)
				r.quit()
			})
		})
	}
}

// autoRigConfig continues with c and d once, and finds nothing after.
func autoRigConfig(t *testing.T) Config {
	opts := DefaultOptions()
	opts.AutoContinue = ContinueOff
	calls := 0
	return Config{Options: opts, StatePath: filepath.Join(t.TempDir(), "state.json"),
		Continue: func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
			if calls++; calls > 1 {
				return nil, nil, errors.New("offline")
			}
			c := tracks("c", "d")
			why := map[source.Ref]Why{}
			for i := range c {
				c[i].Duration = fakeDuration
				why[c[i].Ref()] = Why{Mode: ContinueSimilar, Signal: "genre"}
			}
			return c, why, nil
		}}
}

// Undo puts a removed track back as it was, and takes the rejection back.
func TestUndoKeepsAnAutoTrackAuto(t *testing.T) {
	c := func() []source.Track {
		t := tracks("c")
		t[0].Duration = fakeDuration
		return t
	}
	for _, tc := range []struct {
		name string
		do   func(r *listenRig)
		want []string
		// anew: the track comes back as a new one queued by hand
		anew bool
	}{
		{name: "put in again from a place", want: []string{"c"}, anew: true, do: func(r *listenRig) {
			r.ok(r.p.Remove(r.ctx, 2))
			r.ok(r.p.InsertFrom(r.ctx, c(), 2, &Origin{Kind: "track", Library: "l", ID: "c"}))
		}},
		{name: "a removal", want: []string{"c", "c undone"}, do: func(r *listenRig) {
			r.ok(r.p.Remove(r.ctx, 2))
			r.ok(r.p.Insert(r.ctx, c(), 2))
		}},
		{name: "a clear", do: func(r *listenRig) {
			r.ok(r.p.Clear(r.ctx, true))
			r.ok(r.p.Insert(r.ctx, tracks("b", "c"), 1))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var got []string
				r := newListenRig(t, autoRigConfig(t))
				r.turnedDown = func(v TurnedDown) {
					line := v.Track.ID
					if v.Undone {
						line += " undone"
					}
					got = append(got, line)
				}
				r.play("a", "b")
				r.ok(r.p.Continue(r.ctx, ContinueSimilar))
				tc.do(r)
				snap, err := r.p.Queue(r.ctx)
				require.NoError(t, err)
				it := snap.Items[2]
				require.Equal(t, "c", it.Track.ID)
				assert.Equal(t, !tc.anew, it.Auto)
				assert.Equal(t, tc.anew, it.Added)
				if !tc.anew {
					assert.Equal(t, &Why{Mode: ContinueSimilar, Signal: "genre"}, it.Why)
				}
				assert.Equal(t, tc.want, got)
				r.quit()
			})
		})
	}
}
