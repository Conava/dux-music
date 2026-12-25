// Package playreport tells a service what was really heard of its tracks,
// slowly and only while nothing speaks against it. Nothing is queued for
// later and no failed request is sent again.
package playreport

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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
)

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

	// gone marks a play whose account changed: nothing more of it is sent.
	gone bool
}

type job struct {
	play      *play
	open      bool
	stretches []source.Stretch
	final     bool
}

// state is what outlasts a restart.
type state struct {
	Until    int64 `json:"until,omitempty"`
	Refusals int   `json:"refusals,omitempty"`
}

// Reporter follows the player. Status, Position and Forget are called from
// one goroutine; Run sends.
type Reporter struct {
	cfg  Config
	jobs chan job

	cur     *play
	muted   bool
	repeats int

	// The sender's.
	state      state
	opened     []time.Time
	noTracking int
	refusedTo  map[string]bool // tracks whose content was refused
	signedOut  map[source.PlayReporter]bool
}

func New(cfg Config) *Reporter {
	r := &Reporter{cfg: cfg, jobs: make(chan job, 32), refusedTo: map[string]bool{}, signedOut: map[source.PlayReporter]bool{}}
	if data, err := os.ReadFile(filepath.Join(cfg.Dir, stateFile)); err == nil {
		if err := json.Unmarshal(data, &r.state); err != nil {
			// A pause that can't be read is taken for the longest one.
			r.state = state{Until: time.Now().Add(refusalPauses[2]).Unix()}
		}
	}
	return r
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
	if !r.cfg.Enabled() {
		return
	}
	if rep, ok := r.cfg.Reporter(library); ok {
		r.cur = &play{library: library, id: id, reporter: rep, duration: duration}
	}
}

// Position adds what was heard since the last report of the position. A seek
// adds nothing.
func (r *Reporter) Position(p player.Position) {
	c := r.cur
	if c == nil || c.gone {
		return
	}
	if p.Duration > 0 {
		c.duration = p.Duration
	}
	// Back at the start after enough of it was heard: another play.
	if c.opened && p.Position < maxStep && c.pos-p.Position > startAfter/2 {
		r.finish()
		r.repeats++
		r.begin(c.library, c.id, c.duration)
		if c = r.cur; c == nil {
			return
		}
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
	case !c.opened && c.heard >= need && r.repeats < maxRepeats:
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
	if r.cur != nil && r.cur.library == library {
		r.cur.gone = true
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
	// Switched off, paused, or the library acts as someone else by now.
	rep, ok := r.cfg.Reporter(p.library)
	if !r.cfg.Enabled() || !ok || rep != p.reporter || r.signedOut[rep] || time.Now().Unix() < r.state.Until {
		p.dead = true
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var err error
	switch {
	case j.open:
		r.opened = slices.DeleteFunc(r.opened, func(t time.Time) bool { return time.Since(t) >= time.Hour })
		if len(r.opened) >= maxPerHour {
			p.dead = true
			return
		}
		r.opened = append(r.opened, time.Now())
		p.report, err = rep.OpenPlayReport(ctx, p.id)
	case p.report != nil:
		err = p.report.Heard(ctx, j.stretches, j.final)
	}
	if err != nil {
		p.dead = true
		r.failed(p, err)
		return
	}
	r.noTracking = 0
	clear(r.refusedTo)
	if r.state.Refusals != 0 {
		r.state.Refusals = 0
		r.save()
	}
}

// failed applies the stop rules. A failure never touches playback.
func (r *Reporter) failed(p *play, err error) {
	var e *source.ReportError
	if !errors.As(err, &e) {
		log.Infof("play report: %v", err)
		return
	}
	var pause time.Duration
	switch e.Failure {
	case source.ReportRefused:
		r.state.Refusals++
		pause = max(refusalPauses[min(r.state.Refusals, len(refusalPauses))-1], e.RetryAfter)
	case source.ReportSignedOut:
		r.signedOut[p.reporter] = true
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
			r.cfg.SwitchOff()
		}
	}
	log.Infof("play report: %v", err)
	if pause > 0 {
		r.state.Until = time.Now().Add(pause).Unix()
		log.Warnf("play report: nothing is reported for %v", pause)
		r.save()
	}
}

func (r *Reporter) save() {
	data, err := json.Marshal(r.state)
	if err == nil {
		err = atomicfile.WriteFile(filepath.Join(r.cfg.Dir, stateFile), data, 0o600)
	}
	if err != nil {
		log.Warnf("play report: keep the pause: %v", err)
	}
}
