// Package playreport tells a service what was really heard of its tracks,
// slowly and only while nothing speaks against it. Nothing is queued for
// later and no failed request is sent again.
package playreport

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/atomicfile"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
)

const (
	// A play is reported once this much of it was heard, or half of a shorter track.
	startAfter = 30.0
	// The stretches heard since are sent this often.
	sendEvery = 40.0
	// maxStep is the largest move of the position that counts as listening.
	maxStep = 3.0
	// stepSlack allows for the jitter between two position reports.
	stepSlack = 0.5
	// Plays opened in an hour, and repeats of one track without any input.
	maxPerHour  = 60
	maxRepeats  = 10
	callTimeout = 30 * time.Second
	stateFile   = "play-reports.json"
	// How long reporting rests when the history lacks what was reported.
	historyPause = 24 * time.Hour
)

// Why the settings row says more than what the switch does.
const (
	ReasonRefused    = "refusedTracks" // the app turned the switch off
	ReasonNotArrived = "notArrived"    // the reports don't show up in the history
)

// Notice is what the window shows about the reporting.
type Notice struct {
	Reason string `json:"reason"`
	// SwitchedOff is set only in the event sent when the app turns the
	// setting off.
	SwitchedOff bool `json:"switchedOff,omitempty"`
}

// The pauses after refusals in a row.
var refusalPauses = []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour}

type Config struct {
	// Dir keeps the pauses, which outlast a restart.
	Dir     string
	Enabled func() bool
	// Reporter is the library's source, false when it can't report plays. A
	// source built anew, as after a sign-in, is another value.
	Reporter func(library string) (source.PlayReporter, bool)
	// SwitchOff turns the setting off.
	SwitchOff func()
	// Changed is told when the reason changes; may be nil.
	Changed func(Notice)
}

// play is one time through a track. The events' goroutine owns it, apart from
// report and dead, which the sender owns.
type play struct {
	library, id string
	reporter    source.PlayReporter
	duration    float64
	pos         float64
	at          int64
	playing     bool
	stretches   []source.Stretch
	heard, sent float64
	opened      bool

	report source.PlayReport
	dead   bool
	// accepted says the first follow-up of the play went through.
	accepted bool

	// gone marks a play of which nothing more is collected or sent: switched
	// off, another account, or one repeat too many.
	gone bool
	// gen is Reporter.gen when the play began.
	gen uint64
}

type job struct {
	play      *play
	open      bool
	stretches []source.Stretch
	final     bool
}

// state is what outlasts a restart.
type state struct {
	Until    int64  `json:"until,omitempty"`
	Refusals int    `json:"refusals,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// SignedOut holds the libraries whose session was refused, until they
	// sign in anew.
	SignedOut []string `json:"signedOut,omitempty"`
}

// Reporter follows the player. Status, Position, Forget, SignedIn and Switch
// are called from one goroutine; Run sends.
type Reporter struct {
	cfg  Config
	jobs chan job

	cur     *play
	muted   bool
	repeats int

	// The sender's.
	opened     []time.Time
	noTracking int
	refusedTo  map[string]bool // tracks whose content was refused

	mu    sync.Mutex
	state state
	on    bool
	// gen counts the switch-offs: a play from before one is never sent.
	gen    uint64
	cancel context.CancelFunc
	// checked are the libraries whose history was seen to hold a report,
	// misses how often it lacked one.
	checked map[string]bool
	misses  map[string]int
}

func New(cfg Config) *Reporter {
	r := &Reporter{cfg: cfg, jobs: make(chan job, 32), refusedTo: map[string]bool{}, checked: map[string]bool{}, misses: map[string]int{}, on: cfg.Enabled()}
	data, err := os.ReadFile(filepath.Join(cfg.Dir, stateFile))
	if err == nil {
		err = json.Unmarshal(data, &r.state)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// A pause that can't be read is taken for the longest one.
		r.state = state{Until: time.Now().Add(refusalPauses[len(refusalPauses)-1]).Unix()}
	}
	return r
}

// Notice says why the reporting rests or was turned off, if it has a reason.
func (r *Reporter) Notice() Notice {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Reason == ReasonNotArrived && time.Now().Unix() >= r.state.Until {
		return Notice{}
	}
	return Notice{Reason: r.state.Reason}
}

func (r *Reporter) changed(n Notice) {
	if r.cfg.Changed != nil {
		r.cfg.Changed(n)
	}
}

// Switch follows the setting. Off drops the running play and cancels the
// request on its way; on starts with the next play.
func (r *Reporter) Switch(on bool) {
	r.mu.Lock()
	cleared := on && !r.on && r.state.Reason == ReasonRefused
	r.on = on
	if !on {
		r.gen++
		if r.cancel != nil {
			r.cancel()
		}
	}
	if cleared {
		r.state.Reason = ""
		r.save()
	}
	r.mu.Unlock()
	if !on && r.cur != nil {
		r.cur.gone, r.cur.stretches = true, nil
	}
	if cleared {
		r.changed(Notice{})
	}
}

// SignedIn takes back that a library's session was refused.
func (r *Reporter) SignedIn(library string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.checked, library)
	delete(r.misses, library)
	if i := slices.Index(r.state.SignedOut, library); i >= 0 {
		r.state.SignedOut = slices.Delete(r.state.SignedOut, i, i+1)
		r.save()
	}
}

// Status follows track changes, pauses and the volume.
func (r *Reporter) Status(st player.Status) {
	r.muted = st.Muted || st.Volume <= 0
	if st.Track == nil || st.State == player.StateStopped {
		r.finish()
		return
	}
	if r.cur == nil || r.cur.library != st.Track.Library || r.cur.id != st.Track.ID {
		r.finish()
		r.repeats = 0
		r.begin(st.Track.Library, st.Track.ID, st.Track.Duration)
	}
	if st.State == player.StatePaused && r.cur != nil {
		r.repeats = 0
		r.flush(false)
	}
}

func (r *Reporter) begin(library, id string, duration float64) {
	r.cur = nil
	if rep, ok := r.cfg.Reporter(library); ok {
		r.mu.Lock()
		gen := r.gen
		r.mu.Unlock()
		// Kept even when nothing of it is collected, to see a repeat begin.
		r.cur = &play{library: library, id: id, reporter: rep, duration: duration, gen: gen,
			gone: !r.cfg.Enabled() || r.repeats >= maxRepeats}
	}
}

// Position adds what was heard since the last report of the position. A seek
// adds nothing.
func (r *Reporter) Position(p player.Position) {
	c := r.cur
	if c == nil {
		return
	}
	if p.Duration > 0 {
		c.duration = p.Duration
	}
	// Back at the start after enough of it was heard: another play.
	if (c.opened || c.gone) && p.Position < maxStep && c.pos-p.Position > startAfter/2 {
		r.finish()
		r.repeats++
		r.begin(c.library, c.id, c.duration)
		if c = r.cur; c == nil {
			return
		}
	}
	if c.gone {
		c.pos, c.at, c.playing = p.Position, p.At, p.Playing
		return
	}
	step, elapsed := p.Position-c.pos, float64(p.At-c.at)/1000
	if c.at > 0 && c.playing && !r.muted && step > 0 && step <= maxStep && step <= elapsed*max(p.Speed, 1)+stepSlack {
		if n := len(c.stretches); n > 0 && c.stretches[n-1].To == c.pos {
			c.stretches[n-1].To = p.Position
		} else {
			c.stretches = append(c.stretches, source.Stretch{From: c.pos, To: p.Position})
		}
		c.heard += step
	}
	c.pos, c.at, c.playing = p.Position, p.At, p.Playing
	need := startAfter
	if c.duration > 0 {
		need = min(startAfter, c.duration/2)
	}
	switch {
	case !c.opened && c.heard >= need:
		c.opened = true
		r.send(job{play: c, open: true})
		r.flush(false)
	case !p.Playing:
		r.flush(false)
	case c.heard-c.sent >= sendEvery:
		r.flush(false)
	}
}

// flush sends what was heard and not sent yet.
func (r *Reporter) flush(final bool) {
	c := r.cur
	if c == nil || c.gone || !c.opened || len(c.stretches) == 0 && !final {
		return
	}
	stretches := c.stretches
	if len(stretches) == 0 {
		// The end of a play that claims nothing more.
		stretches = []source.Stretch{{From: c.pos, To: c.pos}}
	}
	c.stretches, c.sent = nil, c.heard
	r.send(job{play: c, stretches: stretches, final: final})
}

func (r *Reporter) finish() {
	r.flush(true)
	r.cur = nil
}

// Forget drops the running play of a library whose account changed.
func (r *Reporter) Forget(library string) {
	r.mu.Lock()
	delete(r.checked, library)
	delete(r.misses, library)
	r.mu.Unlock()
	if r.cur != nil && r.cur.library == library {
		r.cur.gone, r.cur.stretches = true, nil
	}
}

// send drops the job when the sender is far behind: nothing waits for later.
func (r *Reporter) send(j job) {
	select {
	case r.jobs <- j:
	default:
	}
}

// Run sends the reports, one at a time, until ctx ends.
func (r *Reporter) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-r.jobs:
			r.do(ctx, j)
		}
	}
}

func (r *Reporter) do(ctx context.Context, j job) {
	p := j.play
	if p.dead {
		return
	}
	rep, ok := r.cfg.Reporter(p.library)
	r.mu.Lock()
	// Paused, signed out, or the library acts as someone else by now.
	if !ok || rep != p.reporter ||
		slices.Contains(r.state.SignedOut, p.library) || time.Now().Unix() < r.state.Until {
		r.mu.Unlock()
		p.dead = true
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	r.cancel = cancel
	r.mu.Unlock()
	allowed := func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return p.gen == r.gen && r.cfg.Enabled()
	}
	var err error
	switch {
	case !allowed():
		p.dead = true
		return
	case j.open:
		r.opened = slices.DeleteFunc(r.opened, func(t time.Time) bool { return time.Since(t) >= time.Hour })
		if len(r.opened) >= maxPerHour {
			p.dead = true
			return
		}
		r.opened = append(r.opened, time.Now())
		p.report, err = rep.OpenPlayReport(ctx, p.id, allowed)
	case p.report != nil:
		err = p.report.Heard(ctx, j.stretches, j.final)
	default:
		return
	}
	switch {
	case !allowed():
		// What a cancelled request says counts for nothing.
		p.dead = true
	case err != nil:
		p.dead = true
		r.failed(p, err)
	case j.open:
		r.noTracking = 0
		clear(r.refusedTo)
	default:
		r.accepted(p)
		if j.final && allowed() {
			r.checkHistory(ctx, p)
		}
	}
}

// accepted ends a row of refusals: the start and the first follow-up of a
// play both went through.
func (r *Reporter) accepted(p *play) {
	if p.accepted {
		return
	}
	p.accepted = true
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Refusals != 0 {
		r.state.Refusals = 0
		r.save()
	}
}

// checkHistory looks once whether a report arrived. A service that takes the
// requests and drops the play would otherwise go unnoticed.
func (r *Reporter) checkHistory(ctx context.Context, p *play) {
	r.mu.Lock()
	done := r.checked[p.library]
	r.mu.Unlock()
	if done {
		return
	}
	found, err := p.reporter.InHistory(ctx, p.id)
	if err != nil {
		if ctx.Err() == nil {
			r.failed(p, err)
		}
		return
	}
	r.mu.Lock()
	var tell bool
	if found {
		r.checked[p.library] = true
		delete(r.misses, p.library)
		tell = r.state.Reason == ReasonNotArrived
		if tell {
			r.state.Reason = ""
			r.save()
		}
	} else if r.misses[p.library]++; r.misses[p.library] >= 2 {
		delete(r.misses, p.library)
		r.state.Until, r.state.Reason, tell = time.Now().Add(historyPause).Unix(), ReasonNotArrived, true
		log.Warnf("play report: the history lacks what was reported; nothing is reported for %v", historyPause)
		r.save()
	}
	reason := r.state.Reason
	r.mu.Unlock()
	if tell {
		r.changed(Notice{Reason: reason})
	}
}

// failed applies the stop rules. A failure never touches playback.
func (r *Reporter) failed(p *play, err error) {
	var e *source.ReportError
	if !errors.As(err, &e) {
		log.Infof("play report: %v", err)
		return
	}
	log.Infof("play report: %v", err)
	var pause time.Duration
	var switchOff bool
	r.mu.Lock()
	switch e.Failure {
	case source.ReportRefused:
		r.state.Refusals++
		pause = max(refusalPauses[min(r.state.Refusals, len(refusalPauses))-1], min(e.RetryAfter, 24*time.Hour))
	case source.ReportSignedOut:
		if !slices.Contains(r.state.SignedOut, p.library) {
			r.state.SignedOut = append(r.state.SignedOut, p.library)
			r.save()
		}
	case source.ReportDistrusted:
		pause = 24 * time.Hour
	case source.ReportNoTracking:
		if r.noTracking++; r.noTracking >= 3 {
			r.noTracking, pause = 0, 24*time.Hour
		}
	case source.ReportUnavailable:
		// Two tracks that play here and are refused to the account look like
		// a block on it.
		r.refusedTo[p.id] = true
		if len(r.refusedTo) >= 2 {
			log.Warnf("play report: tracks are refused to the account; reporting plays is turned off")
			clear(r.refusedTo)
			switchOff = true
			r.state.Reason = ReasonRefused
			r.save()
		}
	}
	if pause > 0 {
		r.state.Until = time.Now().Add(pause).Unix()
		log.Warnf("play report: nothing is reported for %v", pause)
		r.save()
	}
	r.mu.Unlock()
	if switchOff {
		r.cfg.SwitchOff()
		r.changed(Notice{Reason: ReasonRefused, SwitchedOff: true})
	}
}

// save writes the state; the caller holds mu.
func (r *Reporter) save() {
	data, err := json.Marshal(r.state)
	if err == nil {
		err = atomicfile.WriteFile(filepath.Join(r.cfg.Dir, stateFile), data, 0o600)
	}
	if err != nil {
		log.Warnf("play report: keep the pause: %v", err)
	}
}
