// Package playreport tells a service what was really heard of its tracks,
// slowly and only while nothing speaks against it. Nothing is queued for
// later and no failed request is sent again.
package playreport

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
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
	ReasonUncertain  = "uncertain"     // the account couldn't be confirmed
	ReasonSignedOut  = "signedOut"     // the session was refused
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
	// before is the history as it was when the play began, compare whether
	// the play's arrival can be told from it.
	before  []string
	compare bool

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
	skipped    map[string]bool // songs refused one by one since a start was accepted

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
	// stopped ends reporting for this run, when the switch turns off even if
	// that can't be saved.
	stopped bool
	// uncertain holds the source whose account couldn't be confirmed, by library.
	uncertain map[string]source.PlayReporter
	// expiry tells the window when a pause with a reason ends.
	expiry *time.Timer
}

func New(cfg Config) *Reporter {
	r := &Reporter{cfg: cfg, jobs: make(chan job, 32), refusedTo: map[string]bool{}, skipped: map[string]bool{}, checked: map[string]bool{}, misses: map[string]int{},
		uncertain: map[string]source.PlayReporter{}, on: cfg.Enabled()}
	data, err := os.ReadFile(filepath.Join(cfg.Dir, stateFile))
	if err == nil {
		err = json.Unmarshal(data, &r.state)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// A pause that can't be read is taken for the longest one.
		r.state = state{Until: time.Now().Add(refusalPauses[len(refusalPauses)-1]).Unix()}
	}
	// An edited or damaged file may hold anything.
	r.state.Refusals = min(max(r.state.Refusals, 0), len(refusalPauses))
	r.state.Until = min(r.state.Until, time.Now().Add(refusalPauses[len(refusalPauses)-1]).Unix())
	if r.state.Reason != ReasonRefused && r.state.Reason != ReasonNotArrived {
		r.state.Reason = ""
	}
	// The switch is still on only where turning it off could not be saved.
	r.stopped = r.on && r.state.Reason == ReasonRefused
	r.arm()
	return r
}

// Notice says why nothing is sent or why the switch was turned off, if there
// is a reason.
func (r *Reporter) Notice() Notice {
	r.mu.Lock()
	on, reason, until := r.on, r.state.Reason, r.state.Until
	signedOut, uncertain := slices.Clone(r.state.SignedOut), maps.Clone(r.uncertain)
	r.mu.Unlock()
	if reason == ReasonRefused {
		return Notice{Reason: reason}
	}
	if on {
		for _, lib := range signedOut {
			if _, ok := r.cfg.Reporter(lib); ok {
				return Notice{Reason: ReasonSignedOut}
			}
		}
		for lib, rep := range uncertain {
			if current, ok := r.cfg.Reporter(lib); ok && current == rep {
				return Notice{Reason: ReasonUncertain}
			}
		}
	}
	if reason == ReasonNotArrived && time.Now().Unix() < until {
		return Notice{Reason: reason}
	}
	return Notice{}
}

func (r *Reporter) changed(n Notice) {
	if r.cfg.Changed != nil {
		r.cfg.Changed(n)
	}
}

// publish sends the reason as it is now; the caller doesn't hold mu.
func (r *Reporter) publish() { r.changed(r.Notice()) }

// arm times the end of a pause the window shows; the caller holds mu.
func (r *Reporter) arm() {
	if r.expiry != nil {
		r.expiry.Stop()
	}
	if left := time.Until(time.Unix(r.state.Until, 0)); r.state.Reason == ReasonNotArrived && left > 0 {
		r.expiry = time.AfterFunc(left, r.publish)
	}
}

// Switch follows the setting. Off drops the running play and cancels the
// request on its way; on starts with the next play.
func (r *Reporter) Switch(on bool) {
	r.mu.Lock()
	was := r.on
	r.on = on
	if !on {
		r.gen++
		if r.cancel != nil {
			r.cancel()
		}
	}
	if on && !was {
		r.stopped = false
		if r.state.Reason == ReasonRefused {
			r.state.Reason, r.state.Until = "", 0
			r.save()
		}
	}
	r.mu.Unlock()
	if !on && r.cur != nil {
		r.cur.gone, r.cur.stretches = true, nil
	}
	if on != was {
		r.publish()
	}
}

// SignedIn takes back that a library's session was refused.
func (r *Reporter) SignedIn(library string) {
	r.mu.Lock()
	r.forget(library)
	if i := slices.Index(r.state.SignedOut, library); i >= 0 {
		r.state.SignedOut = slices.Delete(r.state.SignedOut, i, i+1)
		r.save()
	}
	r.mu.Unlock()
	r.publish()
}

// forget drops what was learned of a library's account; the caller holds mu.
func (r *Reporter) forget(library string) {
	delete(r.checked, library)
	delete(r.misses, library)
	delete(r.uncertain, library)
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
	drop := startAfter
	if c.duration > 0 {
		drop = min(startAfter, c.duration)
	}
	if (c.opened || c.gone) && p.Position < maxStep && c.pos-p.Position > drop/2 {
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
	r.forget(library)
	r.mu.Unlock()
	if r.cur != nil && r.cur.library == library {
		r.cur.gone, r.cur.stretches = true, nil
	}
	r.publish()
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

// current says whether the library still acts through the play's source. What
// an older session answers says nothing about the one there now.
func (r *Reporter) current(p *play) bool {
	rep, ok := r.cfg.Reporter(p.library)
	return ok && rep == p.reporter
}

func (r *Reporter) do(ctx context.Context, j job) {
	p := j.play
	if p.dead {
		return
	}
	if !r.current(p) {
		p.dead = true
		return
	}
	r.mu.Lock()
	if r.stopped || slices.Contains(r.state.SignedOut, p.library) || time.Now().Unix() < r.state.Until {
		r.mu.Unlock()
		p.dead = true
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	r.cancel = cancel
	r.mu.Unlock()
	allowed := func() bool {
		if !r.current(p) {
			return false
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return p.gen == r.gen && !r.stopped && r.cfg.Enabled()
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
		if err = r.lookBefore(ctx, p, allowed); err == nil {
			p.report, err = p.reporter.OpenPlayReport(ctx, p.id, allowed)
		}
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
		clear(r.skipped)
		clear(r.refusedTo)
		r.mu.Lock()
		_, was := r.uncertain[p.library]
		delete(r.uncertain, p.library)
		r.mu.Unlock()
		if was {
			r.publish()
		}
	default:
		r.accepted(p)
		if j.final && allowed() {
			// Without the title or account, which the log mustn't hold.
			if r.checkHistory(ctx, p, allowed) {
				log.Infof("play report: the history has the last report")
			} else {
				log.Infof("play report: the service took the last report")
			}
		}
	}
}

// lookBefore notes the history as it is before a play that is to be checked. A
// history that can't be read for once only leaves the check to a later play.
func (r *Reporter) lookBefore(ctx context.Context, p *play, allowed func() bool) error {
	r.mu.Lock()
	done := r.checked[p.library]
	r.mu.Unlock()
	if done {
		return nil
	}
	ids, err := p.reporter.History(ctx, allowed)
	var e *source.ReportError
	switch {
	case errors.As(err, &e) && e.Failure == source.ReportDropped:
		return nil
	case err != nil:
		return err
	}
	// The newest entry playing again would look the same afterwards.
	p.before, p.compare = ids, slices.Index(ids, p.id) != 0
	return nil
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

// arrived says whether the track is a new entry: there once more than before,
// or nearer the top.
func arrived(before, after []string, id string) bool {
	count := func(ids []string) (n int) {
		for _, v := range ids {
			if v == id {
				n++
			}
		}
		return n
	}
	was, is := slices.Index(before, id), slices.Index(after, id)
	return is >= 0 && (was < 0 || is < was || count(after) > count(before))
}

// checkHistory looks whether a report arrived, until one did. A service that
// takes the requests and drops the play would otherwise go unnoticed. True
// when this call found the play.
func (r *Reporter) checkHistory(ctx context.Context, p *play, allowed func() bool) bool {
	r.mu.Lock()
	done := r.checked[p.library]
	r.mu.Unlock()
	if done || !p.compare {
		return false
	}
	after, err := p.reporter.History(ctx, allowed)
	if !allowed() {
		return false
	}
	if err != nil {
		r.failed(p, err)
		return false
	}
	found := arrived(p.before, after, p.id)
	var tell bool
	r.mu.Lock()
	if found {
		r.checked[p.library] = true
		delete(r.misses, p.library)
		if r.state.Reason == ReasonNotArrived {
			r.state.Reason, tell = "", true
			r.arm()
			r.save()
		}
	} else if r.misses[p.library]++; r.misses[p.library] >= 2 {
		delete(r.misses, p.library)
		r.state.Until, r.state.Reason, tell = time.Now().Add(historyPause).Unix(), ReasonNotArrived, true
		log.Warnf("play report: the history lacks what was reported; nothing is reported for %v", historyPause)
		r.arm()
		r.save()
	}
	r.mu.Unlock()
	if tell {
		r.publish()
	}
	return found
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
	var switchOff, tell bool
	r.mu.Lock()
	// Asked under the lock: a sign-in can't slip in between this and the mark.
	if !r.current(p) {
		r.mu.Unlock()
		return
	}
	switch e.Failure {
	case source.ReportRefused:
		r.state.Refusals++
		pause = max(refusalPauses[min(r.state.Refusals, len(refusalPauses))-1], min(e.RetryAfter, 24*time.Hour))
	case source.ReportSignedOut:
		if !slices.Contains(r.state.SignedOut, p.library) {
			r.state.SignedOut = append(r.state.SignedOut, p.library)
			tell = true
			r.save()
		}
	case source.ReportSong:
		// Each was just heard here, so several in a row point at the account.
		r.skipped[p.id] = true
		if len(r.skipped) >= 3 {
			clear(r.skipped)
			pause = 24 * time.Hour
		}
	case source.ReportUncertain:
		r.uncertain[p.library], tell = p.reporter, true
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
			switchOff, r.stopped = true, true
			r.state.Reason, r.state.Until = ReasonRefused, time.Now().Add(historyPause).Unix()
			r.arm()
			r.save()
		}
	}
	if pause > 0 {
		r.state.Until = time.Now().Add(pause).Unix()
		if r.state.Reason == ReasonNotArrived {
			r.state.Reason, tell = "", true
		}
		log.Warnf("play report: nothing is reported for %v", pause)
		r.arm()
		r.save()
	}
	r.mu.Unlock()
	if switchOff {
		r.cfg.SwitchOff()
		r.changed(Notice{Reason: ReasonRefused, SwitchedOff: true})
	} else if tell {
		r.publish()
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
