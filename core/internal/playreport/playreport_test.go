package playreport

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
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
	// fail refuses the start, refuse the follow-ups.
	fail, refuse error
	// lost keeps the reports out of the history; hang keeps a start waiting
	// until it is cancelled.
	lost, hang bool
	looked     int
	history    []string
	// onOpen runs while a start is on its way.
	onOpen func()
}

func (a *account) OpenPlayReport(ctx context.Context, id string, _ func() bool) (source.PlayReport, error) {
	a.told = append(a.told, "open "+id)
	if a.hang {
		<-ctx.Done()
		a.told = append(a.told, "cancelled")
		return nil, ctx.Err()
	}
	if a.onOpen != nil {
		a.onOpen()
	}
	if a.fail != nil {
		return nil, a.fail
	}
	if !a.lost {
		a.history = append([]string{id}, a.history...)
	}
	return a, nil
}

func (a *account) History(context.Context, func() bool) ([]string, error) {
	a.looked++
	return slices.Clone(a.history), nil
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
	return a.refuse
}

type rig struct {
	*Reporter
	acc         *account
	on          bool
	now         int64
	pos         float64
	switchedOff int
	// stuck keeps the switch on, as when it can't be saved.
	stuck bool
	// mu guards notices, which the pause's timer adds to as well.
	mu      sync.Mutex
	notices []Notice
}

func (g *rig) told() []Notice {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.notices)
}

// newRig must run in a synctest bubble; the sender stops with the test.
func newRig(t *testing.T, dir string) *rig {
	ctx, cancel := context.WithCancel(context.Background())
	g := &rig{acc: &account{}, on: true, now: 1000}
	g.Reporter = New(Config{Dir: dir, Enabled: func() bool { return g.on }, SwitchOff: func() { g.switchedOff++; g.on = g.stuck },
		Changed: func(n Notice) {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.notices = append(g.notices, n)
		},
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

func (g *rig) set(on bool) {
	g.on = on
	g.Switch(on)
	synctest.Wait()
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
				g.set(false) // the settings event of a switch-off
				g.set(true)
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

func failure(f source.ReportFailure) error { return &source.ReportError{Failure: f} }

// Stretches heard while off are never sent, and nothing is asked in between.
func TestSwitchingOffActsAtOnce(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.start("a", 200)
		g.listen(45)
		g.took()
		g.set(false)
		g.listen(60)
		g.set(true)
		g.listen(60)
		g.status(player.StatePaused, "yt", "a", 200)
		assert.Empty(t, g.took(), "the rest of the play")
		g.song("b")
		assert.Equal(t, []string{"open b", "heard 0-30"}, g.took(), "the next play")

		// The switch is read before each request, also before its event came.
		g.listen(20)
		g.on = false
		g.listen(20)
		assert.Empty(t, g.took())
	})
}

func TestSwitchingOffCancelsTheRequestOnItsWay(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.acc.hang = true
		g.song("a")
		g.set(false)
		assert.Equal(t, []string{"open a", "cancelled"}, g.took())
		assert.Zero(t, g.state.Until)
	})
}

func TestAfterTooManyRepeatsNothingIsCollected(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		loop := func() {
			g.listen(38)
			g.now += 1000
			g.position(0, true)
		}
		g.start("a", 40)
		for range maxRepeats {
			loop()
		}
		g.took()
		for range 3 {
			loop()
		}
		g.listen(5)
		g.status(player.StatePaused, "yt", "a", 40)
		assert.Empty(t, g.took(), "a pause doesn't send what was skipped")
		g.status(player.StatePlaying, "yt", "a", 40)
		g.listen(33)
		g.now += 1000
		g.position(0, true)
		assert.Empty(t, g.took())
		g.listen(20)
		assert.Equal(t, []string{"open a", "heard 0-20"}, g.took(), "a pause starts the count anew")
	})
}

func TestAFasterSpeedIsListeningToo(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.start("a", 200)
		for i := range 15 {
			g.now += 1000
			g.Position(player.Position{Position: float64(2 * (i + 1)), Playing: true, Speed: 2, At: g.now})
		}
		synctest.Wait()
		assert.Equal(t, []string{"open a", "heard 0-30"}, g.took())
	})
}

// A refusal of the follow-up alone grows the pauses too, and a long wait the
// service asks for is kept up to a day.
func TestRefusedFollowUpsPauseLongerEachTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		for i, pause := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
			g := newRig(t, dir) // restarted each time
			g.acc.refuse = failure(source.ReportRefused)
			g.song("a")
			assert.Equal(t, []string{"open a", "heard 0-30"}, g.took(), "pause %d", i)
			time.Sleep(pause - time.Minute)
			g.song("b")
			assert.Empty(t, g.took(), "%v", pause)
			time.Sleep(time.Minute)
		}
		g := newRig(t, dir)
		g.song("ok")
		g.took()
		g.acc.fail = &source.ReportError{Failure: source.ReportRefused, RetryAfter: 100 * time.Hour}
		g.song("x")
		g.took()
		g.acc.fail = nil
		time.Sleep(24 * time.Hour)
		g.song("y")
		assert.NotEmpty(t, g.took(), "a day at most")
		g.acc.fail = failure(source.ReportRefused)
		g.song("z")
		time.Sleep(time.Hour)
		g.acc.fail = nil
		g.took()
		g.song("w")
		assert.NotEmpty(t, g.took(), "an accepted play starts the row anew")
	})
}

func TestAPlayWithTrackingEndsTheRowWithout(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		for _, f := range []error{failure(source.ReportNoTracking), failure(source.ReportNoTracking), nil, failure(source.ReportNoTracking), failure(source.ReportNoTracking), nil} {
			g.acc.fail = f
			g.song("a")
			assert.NotEmpty(t, g.took())
		}
	})
}

func TestAnUnreadablePauseIsTheLongestOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		assert.NoError(t, os.WriteFile(filepath.Join(dir, stateFile), []byte("{"), 0o600))
		g := newRig(t, dir)
		time.Sleep(24*time.Hour - time.Minute)
		g.song("a")
		assert.Empty(t, g.took())
		time.Sleep(time.Minute)
		g.song("b")
		assert.NotEmpty(t, g.took())
	})
}

func TestASignedOutLibraryIsAskedAgainOnlyAfterASignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := newRig(t, dir)
		g.acc.fail = failure(source.ReportSignedOut)
		g.song("a")
		g.took()
		g = newRig(t, dir) // restarted: another source, the same session
		g.song("b")
		assert.Empty(t, g.took())
		g.SignedIn("yt")
		g.song("c")
		assert.Equal(t, []string{"open c", "heard 0-30"}, g.took())
	})
}

func TestReportsThatDontArriveRestTheFeature(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := newRig(t, dir)
		g.acc.lost = true
		g.song("a")
		assert.Equal(t, 1, g.acc.looked, "the history as it was")
		g.song("b")
		assert.Equal(t, 3, g.acc.looked, "read again once the play ended")
		assert.Equal(t, Notice{}, g.Notice(), "one more try")
		g.song("c")
		assert.Equal(t, Notice{Reason: ReasonNotArrived}, g.Notice())
		assert.Equal(t, []Notice{{Reason: ReasonNotArrived}}, g.told())
		g.took()

		again := newRig(t, dir)
		assert.Equal(t, Notice{Reason: ReasonNotArrived}, again.Notice())
		again.song("d")
		assert.Empty(t, again.took())
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		assert.Equal(t, []Notice{{}}, again.told(), "the window is told when the pause ends")
		again.song("e")
		again.song("f")
		again.song("g")
		assert.Equal(t, 2, again.acc.looked, "seen there once, not read again")
	})
}

func TestOnlyANewEntryCountsAsArrived(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after []string
		want          bool
	}{
		{"not there before", []string{"x"}, []string{"a", "x"}, true},
		{"moved to the top", []string{"x", "a"}, []string{"a", "x"}, true},
		{"there once more", []string{"x", "a"}, []string{"x", "a", "a"}, true},
		{"an old entry", []string{"x", "a"}, []string{"x", "a"}, false},
		{"pushed down", []string{"x", "a"}, []string{"y", "x", "a"}, false},
		{"not there", nil, []string{"x"}, false},
	} {
		assert.Equal(t, tc.want, arrived(tc.before, tc.after, "a"), tc.name)
	}
}

// The newest entry looks the same after playing again, so another play tells.
func TestTheNewestSongIsNoProof(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.acc.lost, g.acc.history = true, []string{"a"}
		g.song("a")
		g.song("a2")
		assert.Equal(t, 2, g.acc.looked, "only the reads before")
	})
}

func TestTracksRefusedToTheAccountTurnTheSwitchOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := newRig(t, dir)
		g.acc.fail = failure(source.ReportUnavailable)
		g.song("a")
		g.song("b")
		assert.Equal(t, []Notice{{Reason: ReasonRefused, SwitchedOff: true}}, g.told())
		g.set(false) // the settings event that follows
		assert.Equal(t, Notice{Reason: ReasonRefused}, g.Notice())

		again := newRig(t, dir)
		again.on = false
		again.Switch(false)
		assert.Equal(t, Notice{Reason: ReasonRefused}, again.Notice(), "kept over a restart")
		again.set(true)
		assert.Equal(t, Notice{}, again.Notice())
		again.song("c")
		assert.NotEmpty(t, again.took(), "switching on by hand starts again")
	})
}

func TestASwitchThatCantBeSavedStillStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := newRig(t, dir)
		g.stuck = true
		g.acc.fail = failure(source.ReportUnavailable)
		g.song("a")
		g.song("b")
		g.took()
		g.acc.fail = nil
		again := newRig(t, dir)
		again.song("r")
		assert.Empty(t, again.took(), "a restart waits a day")
		time.Sleep(48 * time.Hour)
		g.Switch(true) // any other settings change
		g.song("c")
		assert.Empty(t, g.took())
		assert.Equal(t, 1, g.switchedOff)
	})
}

// A track too short to fall 15 s back still counts each loop, and stops.
func TestAShortTrackOnRepeatStopsToo(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.start("a", 12)
		for range 15 {
			g.listen(11)
			g.now += 1000
			g.position(0, true)
		}
		opened := 0
		for _, line := range g.took() {
			if line == "open a" {
				opened++
			}
		}
		assert.Equal(t, maxRepeats, opened)
		g.listen(11)
		assert.Empty(t, g.took())
	})
}

func TestTheRowSaysWhyNothingIsSent(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.acc.fail = failure(source.ReportUncertain)
		g.song("a")
		assert.Equal(t, Notice{Reason: ReasonUncertain}, g.Notice())
		g.set(false)
		assert.Equal(t, Notice{}, g.Notice(), "nothing to explain while off")
		g.set(true)
		g.acc.fail = nil
		g.song("b")
		assert.Equal(t, Notice{}, g.Notice())
		assert.Equal(t, Notice{}, g.told()[len(g.told())-1])

		g.acc.fail = failure(source.ReportSignedOut)
		g.song("c")
		assert.Equal(t, Notice{Reason: ReasonSignedOut}, g.Notice())
		g.SignedIn("yt")
		assert.Equal(t, Notice{}, g.Notice())
	})
}

// A refusal that was on its way through a session since replaced says nothing
// about the new one.
func TestAnOldSessionsAnswerCountsForNothing(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		release := make(chan struct{})
		old := g.acc
		g.acc.fail = failure(source.ReportSignedOut)
		g.acc.onOpen = func() { <-release }
		g.song("a")
		g.acc = &account{}
		g.SignedIn("yt")
		close(release)
		synctest.Wait()
		g.song("b")
		assert.Equal(t, []string{"open b", "heard 0-30"}, g.took())
		assert.Equal(t, Notice{}, g.Notice())

		// The sign-in can also land while the refusal is being read.
		g.failed(&play{library: "yt", reporter: old}, failure(source.ReportSignedOut))
		assert.Equal(t, Notice{}, g.Notice())
	})
}

func TestSwitchedOffAndOnWhileAJobWaits(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		release := make(chan struct{})
		g.acc.onOpen = func() { <-release }
		g.song("a")
		g.set(false)
		g.set(true)
		close(release)
		synctest.Wait()
		assert.Equal(t, []string{"open a"}, g.took(), "what was queued for the play is dropped")
	})
}

func TestARefusedSongBeforeAnAcceptedOneIsForgotten(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		for _, f := range []error{failure(source.ReportUnavailable), nil, failure(source.ReportUnavailable)} {
			g.acc.fail = f
			g.song("a" + fmt.Sprint(g.now))
		}
		assert.Zero(t, g.switchedOff)
	})
}

func TestAnOddStateFileCrashesNothing(t *testing.T) {
	for _, file := range []string{`{"refusals":-5}`, `{"refusals":9223372036854775807}`, `{"until":-1,"reason":"x","signedOut":null}`, `null`, `{"until":9223372036854775807}`} {
		t.Run(file, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				assert.NoError(t, os.WriteFile(filepath.Join(dir, stateFile), []byte(file), 0o600))
				g := newRig(t, dir)
				time.Sleep(24 * time.Hour)
				g.acc.fail = failure(source.ReportRefused)
				g.song("a")
				assert.Equal(t, []string{"open a"}, g.took())
				assert.Equal(t, Notice{}, g.Notice())
			})
		})
	}
}

// A refusal that looks like it is about one song must not go on for every song.
func TestSongsRefusedOneAfterAnotherPauseReporting(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		g.acc.fail = failure(source.ReportSong)
		refuse := func(songs int) (opened int) {
			for range songs {
				g.song(fmt.Sprint(g.now))
			}
			return len(g.took())
		}
		assert.Equal(t, 3, refuse(40))
		time.Sleep(24 * time.Hour)
		assert.Equal(t, 3, refuse(40), "a day later")
	})
}

func TestOnlyDifferentSongsInARowCount(t *testing.T) {
	bubble(t, func(t *testing.T, g *rig) {
		play := func(id string, f source.ReportFailure, ok bool) {
			g.acc.fail = nil
			if !ok {
				g.acc.fail = failure(f)
			}
			g.song(id)
		}
		play("a", source.ReportSong, false)
		play("a", source.ReportSong, false)
		play("b", source.ReportSong, false)
		play("c", source.ReportDropped, false) // a network error
		play("d", 0, true)                     // an accepted start
		play("e", source.ReportSong, false)
		play("f", source.ReportSong, false)
		g.took()
		play("g", 0, true)
		assert.NotEmpty(t, g.took())
	})
}

func TestASwitchLeftOnAfterARefusalStaysStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		g := newRig(t, dir)
		g.stuck = true
		g.acc.fail = failure(source.ReportUnavailable)
		g.song("a")
		g.song("b")

		again := newRig(t, dir)
		time.Sleep(48 * time.Hour)
		again.song("c")
		assert.Empty(t, again.took())
		assert.Equal(t, Notice{Reason: ReasonRefused}, again.Notice())
		again.set(false)
		again.set(true)
		again.song("d")
		assert.NotEmpty(t, again.took())
	})
}
