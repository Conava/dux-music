package playreport

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
)

// account records what a library's account is told.
type account struct {
	told []string
	fail error
}

func (a *account) OpenPlayReport(_ context.Context, id string) (source.PlayReport, error) {
	a.told = append(a.told, "open "+id)
	if a.fail != nil {
		return nil, a.fail
	}
	return a, nil
}

func (a *account) Heard(_ context.Context, s []source.Stretch, final bool) error {
	line := "heard"
	for _, st := range s {
		line += fmt.Sprintf(" %v-%v", st.From, st.To)
	}
	if final {
		line += " final"
	}
	a.told = append(a.told, line)
	return nil
}

type rig struct {
	*Reporter
	acc         *account
	on          bool
	now         int64
	pos         float64
	switchedOff int
	ctx         context.Context
}

// newRig must run in a synctest bubble; the sender stops with the test.
func newRig(t *testing.T, dir string) *rig {
	ctx, cancel := context.WithCancel(context.Background())
	g := &rig{acc: &account{}, on: true, now: 1000, ctx: ctx}
	g.Reporter = New(Config{Dir: dir, Enabled: func() bool { return g.on }, SwitchOff: func() { g.switchedOff++ },
		Reporter: func(lib string) (source.PlayReporter, bool) { return g.acc, lib == "yt" }})
	done := make(chan struct{})
	go func() { g.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return g
}

func (g *rig) status(state player.State, lib, id string, duration float64) {
	g.Status(player.Status{State: state, Volume: 100, Track: &source.Track{Library: lib, ID: id, Duration: duration}})
	synctest.Wait()
}

func (g *rig) position(pos float64, playing bool) {
	g.Position(player.Position{Position: pos, Playing: playing, Speed: 1, At: g.now})
	g.pos = pos
	synctest.Wait()
}

// listen plays on for n seconds from where the position is.
func (g *rig) listen(n int) {
	for range n {
		g.now += 1000
		g.position(g.pos+1, true)
	}
}

func (g *rig) start(id string, duration float64) {
	g.status(player.StatePlaying, "yt", id, duration)
	g.now += 1000
	g.position(0, true)
}

func (g *rig) took() []string {
	told := g.acc.told
	g.acc.told = nil
	return told
}

func bubble(t *testing.T, f func(t *testing.T, g *rig)) {
	synctest.Test(t, func(t *testing.T) { f(t, newRig(t, t.TempDir())) })
}

func TestOnlyWhatWasHeardIsReported(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.start("a", 200)
		g.listen(29)
		assert.Empty(t, g.took(), "not before 30 s")
		g.listen(1)
		assert.Equal(t, []string{"open a", "heard 0-30"}, g.took())

		g.listen(39)
		assert.Empty(t, g.took())
		g.listen(1)
		assert.Equal(t, []string{"heard 30-70"}, g.took(), "every 40 s")

		g.listen(5)
		g.now += 1000
		g.position(150, true) // a seek
		g.listen(5)
		g.now += 1000
		g.position(155, false)
		assert.Equal(t, []string{"heard 70-75 150-155"}, g.took(), "on pause, without what was skipped")

		g.now += 60_000
		g.position(155, true)
		g.listen(3)
		g.status(player.StatePlaying, "local", "x", 100)
		assert.Equal(t, []string{"heard 155-158 final"}, g.took())
		g.listen(60)
		assert.Empty(t, g.took(), "a library that can't report")
	})
}

func TestAShortTrackCountsFromItsHalfAndARepeatIsItsOwnPlay(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.start("a", 40)
		g.listen(20)
		assert.Equal(t, []string{"open a", "heard 0-20"}, g.took())
		g.listen(18)
		g.now += 1000
		g.position(0, true)
		assert.Equal(t, []string{"heard 20-38 final"}, g.took())
		g.listen(20)
		assert.Equal(t, []string{"open a", "heard 0-20"}, g.took())
	})
}

func TestARepeatedTrackStopsAfterTen(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.start("a", 40)
		opened := 0
		for range 15 {
			g.listen(38)
			g.now += 1000
			g.position(0, true)
		}
		for _, line := range g.took() {
			if line == "open a" {
				opened++
			}
		}
		assert.Equal(t, maxRepeats, opened)
	})
}

func TestNothingUnheardIsReported(t *testing.T) {
	for name, play := range map[string]func(g *rig){
		"switched off": func(g *rig) { g.on = false; g.start("a", 200); g.listen(60) },
		"muted": func(g *rig) {
			g.Status(player.Status{State: player.StatePlaying, Muted: true, Volume: 100, Track: &source.Track{Library: "yt", ID: "a"}})
			g.listen(60)
		},
		"paused": func(g *rig) {
			g.start("a", 200)
			for range 60 {
				g.now += 1000
				g.position(0, false)
			}
		},
		"seeking through": func(g *rig) {
			g.start("a", 2000)
			for i := range 60 {
				g.now += 100
				g.position(float64(2*i), true)
			}
		},
		"the account changed": func(g *rig) {
			g.start("a", 200)
			g.listen(10)
			g.Forget("yt")
			g.status(player.StatePlaying, "yt", "a", 200)
			g.listen(60)
		},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, g *rig) {
				play(g)
				assert.Empty(t, g.took())
			})
		})
	}
}

// Another source for the library, built after a sign-in or account change,
// doesn't get the rest of a play the one before began.
func TestAPlayStaysWithItsAccount(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.start("a", 200)
		g.listen(30)
		g.took()
		old := g.acc
		g.acc = &account{}
		g.listen(40)
		assert.Empty(t, g.took())
		assert.Empty(t, old.told)
	})
}

func (g *rig) song(id string) {
	g.start(id, 200)
	g.listen(30)
}

func TestStopRules(t *testing.T) {
	failing := func(f source.ReportFailure, after time.Duration) error {
		return &source.ReportError{Failure: f, RetryAfter: after}
	}
	for _, tc := range []struct {
		name  string
		err   error
		songs int           // failing songs
		quiet time.Duration // nothing is sent this long after
		off   int
	}{
		{name: "a network error drops one play", err: failing(source.ReportDropped, 0), songs: 1},
		{name: "a refusal", err: failing(source.ReportRefused, 0), songs: 1, quiet: time.Hour},
		{name: "a longer wait is kept", err: failing(source.ReportRefused, 3*time.Hour), songs: 1, quiet: 3 * time.Hour},
		{name: "a bot check", err: failing(source.ReportDistrusted, 0), songs: 1, quiet: 24 * time.Hour},
		{name: "two songs without tracking", err: failing(source.ReportNoTracking, 0), songs: 2},
		{name: "three songs without tracking", err: failing(source.ReportNoTracking, 0), songs: 3, quiet: 24 * time.Hour},
		{name: "one refused song", err: failing(source.ReportUnavailable, 0), songs: 1},
		{name: "two refused songs", err: failing(source.ReportUnavailable, 0), songs: 2, off: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				g := newRig(t, dir)
				g.acc.fail = tc.err
				for i := range tc.songs {
					g.song(fmt.Sprint("f", i))
				}
				assert.Len(t, g.took(), tc.songs, "one try each")
				assert.Equal(t, tc.off, g.switchedOff)

				if tc.quiet > 0 {
					time.Sleep(tc.quiet - time.Minute)
					again := newRig(t, dir) // the daemon restarted
					again.song("b")
					assert.Empty(t, again.took(), "the pause outlasts a restart")
					time.Sleep(2 * time.Minute)
					g = again
				}
				g.acc.fail = nil
				g.song("c")
				assert.Equal(t, []string{"open c", "heard 0-30"}, g.took())
			})
		})
	}
}

func TestRefusalsPauseLongerEachTime(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		for _, pause := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
			g.acc.fail = &source.ReportError{Failure: source.ReportRefused}
			g.song("a")
			assert.Equal(t, []string{"open a"}, g.took())
			time.Sleep(pause - time.Minute)
			g.song("b")
			assert.Empty(t, g.took(), "%v", pause)
			time.Sleep(time.Minute)
		}
	})
}

// A signed-out account isn't asked again until the library is signed in anew.
func TestSignedOutStopsUntilTheNextSignIn(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.acc.fail = &source.ReportError{Failure: source.ReportSignedOut}
		g.song("a")
		g.took()
		g.song("b")
		assert.Empty(t, g.took())
		g.acc = &account{}
		g.song("c")
		assert.Equal(t, []string{"open c", "heard 0-30"}, g.took())
	})
}

func TestAtMostSixtyPlaysAnHour(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		for i := range maxPerHour + 5 {
			g.song(fmt.Sprint(i))
		}
		opened := 0
		for _, line := range g.took() {
			if line[0] == 'o' {
				opened++
			}
		}
		assert.Equal(t, maxPerHour, opened)
		time.Sleep(time.Hour)
		g.song("later")
		assert.Contains(t, g.took(), "open later")
	})
}
