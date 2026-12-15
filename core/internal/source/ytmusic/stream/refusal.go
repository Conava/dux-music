package stream

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/source/ytmusic/link"
)

const (
	// refusalPeriod is how long a refused connection is left alone; a
	// Retry-After replaces it within the bounds.
	refusalPeriod = 15 * time.Minute
	refusalMin    = time.Minute
	refusalMax    = time.Hour
	// Meanwhile a track that is due may ask the player once per askEvery, or
	// once per askEverySigned while signed runs play the tracks.
	askEvery       = 10 * time.Second
	askEverySigned = 5 * time.Minute
	// signedGap is the least time between the starts of two signed runs that
	// go around a refusal.
	signedGap = 10 * time.Second
)

// refused is the service turning this connection away, in its own words.
type refused struct {
	code   source.CodeError // source.ErrBotCheck or source.ErrTooManyRequests
	reason string
	after  time.Duration // what a 429 asked to wait, if it did
}

func (e *refused) Error() string { return e.reason }
func (e *refused) Unwrap() error { return e.code }

func tooManyRequests(resp *http.Response) error {
	after, _ := link.RetryAfter(resp.Header)
	return &refused{code: source.ErrTooManyRequests, reason: "HTTP error 429", after: after}
}

// refusal remembers that the service refuses this connection.
type refusal struct {
	mu  sync.Mutex
	now func() time.Time
	// err is why, nil when nothing is refused; until is when it is forgotten.
	err   error
	until time.Time
	// asked is when the player was last asked, ask when a due track may again.
	asked, ask time.Time
	// play and load keep signed runs from starting after one failed: those for
	// tracks to play and those for downloads.
	play, load pause
	// ageBy is an account the service keeps age-restricted tracks from. One to
	// play asks again after ageUntil; downloads need another sign-in.
	ageBy    *account
	ageUntil time.Time
}

// pause is a failed signed run and the time until the next may start.
type pause struct {
	err   error
	until time.Time
	// by is whose session that run had, zero when that isn't known any more.
	by account
}

// current is the refusal still in force, or nil.
func (f *refusal) current() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.currentLocked()
}

func (f *refusal) currentLocked() error {
	if f.err != nil && !f.now().Before(f.until) {
		f.err = nil
	}
	return f.err
}

// begin starts a refusal for err, unless ctx has ended: the network is then
// another one than err came from.
func (f *refusal) begin(ctx context.Context, err error) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	period, ask := refusalPeriod, askEvery
	var said *refused
	if errors.As(err, &said) && said.after > 0 {
		period = min(max(said.after, refusalMin), refusalMax)
		ask = min(max(said.after, askEvery), refusalMin)
	}
	now := f.now()
	f.err, f.until, f.asked, f.ask = err, now.Add(period), now, now.Add(ask)
	return true
}

// mayAsk takes the turn of a due track to ask the player during a refusal.
func (f *refusal) mayAsk() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if now.Before(f.ask) {
		return false
	}
	f.asked, f.ask = now, now.Add(askEvery)
	return true
}

// end forgets the refusal: the player answered with a stream.
func (f *refusal) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = nil
}

// signedWorked lets the player rest, as tracks play without it.
func (f *refusal) signedWorked() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ask = f.asked.Add(askEverySigned)
}

// signedFailed keeps the account out of it for a whole period after a run for
// u that failed or took too long. Playback and downloads have a pause each, so
// that downloads that keep failing never stop a track from playing; a refused
// connection stops both. A run that was given up says nothing.
func (f *refusal) signedFailed(ctx context.Context, u source.Urgency, by account, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.DeadlineExceeded) {
		return
	}
	p := pause{err, f.now().Add(refusalPeriod), by}
	if u == source.Due || source.ConnectionRefused(err) {
		f.play = p
	}
	if u == source.Download || source.ConnectionRefused(err) {
		f.load = p
	}
}

// signedIn lets signed runs start again when the user signed in anew. After
// too many requests they stay off: that is the connection's doing.
func (f *refusal) signedIn(by account) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range []*pause{&f.play, &f.load} {
		if by != p.by && !errors.Is(p.err, source.ErrTooManyRequests) {
			*p = pause{}
		}
	}
	if f.ageBy != nil && *f.ageBy != by {
		f.ageBy = nil
	}
}

// signedRefusal is the failure that still keeps signed runs for u from
// starting.
func (f *refusal) signedRefusal(u source.Urgency) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.play
	if u == source.Download {
		p = f.load
	}
	if f.now().Before(p.until) {
		return p.err
	}
	return nil
}

// ageAnswered notes whether the service gives by age-restricted tracks.
func (f *refusal) ageAnswered(by account, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case !ok:
		f.ageBy, f.ageUntil = &by, f.now().Add(refusalPeriod)
	case f.ageBy != nil && *f.ageBy == by:
		f.ageBy = nil
	}
}

// ageRefused says whether an age-restricted track is known to be out of by's
// reach.
func (f *refusal) ageRefused(u source.Urgency, by account) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ageBy != nil && *f.ageBy == by && (u == source.Download || f.now().Before(f.ageUntil))
}

// remaining is how long downloads have to wait, for a track that needs the
// session also for the pause of signed runs.
func (f *refusal) remaining(session bool) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	var wait time.Duration
	now := f.now()
	if f.currentLocked() != nil {
		wait = f.until.Sub(now)
	}
	if session {
		wait = max(wait, f.load.until.Sub(now))
	}
	return max(wait, 0)
}

// reset forgets everything: another network is another connection.
func (f *refusal) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err, f.play, f.load = nil, pause{}, pause{}
}

// signedRuns lets one yt-dlp run with the session go at a time, those of
// tracks to play before those of downloads.
type signedRuns struct {
	slot  chan struct{}
	gap   time.Duration
	sleep func(ctx context.Context, d time.Duration) error

	mu sync.Mutex
	// last is when a run for a due track started, lastDownload when one for a
	// download did; due counts the due tracks that want the slot or hold it.
	last, lastDownload time.Time
	due                int
	// preempt ends the download run that holds the slot.
	preempt context.CancelCauseFunc
}

// downloadGap is the least time between the starts of two signed runs for
// downloads.
const downloadGap = time.Minute

var errPreempted = errors.New("a track to play goes first")

// acquire takes the slot for a due track, ending a download run that holds
// it.
func (s *signedRuns) acquire(ctx context.Context) (release func(), err error) {
	s.mu.Lock()
	s.due++
	if s.preempt != nil {
		s.preempt(errPreempted)
	}
	s.mu.Unlock()
	leave := func() {
		s.mu.Lock()
		s.due--
		s.mu.Unlock()
	}
	select {
	case s.slot <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
	return func() { <-s.slot; leave() }, nil
}

// pace waits until the gap since the last run for a due track is over and
// takes the turn. The slot must be held.
func (s *signedRuns) pace(ctx context.Context, now func() time.Time) error {
	s.mu.Lock()
	wait := s.last.Add(s.gap).Sub(now())
	s.mu.Unlock()
	if wait > 0 {
		if err := s.sleep(ctx, wait); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	s.last = now()
	s.mu.Unlock()
	return nil
}

// downloadWait is how long a download has to wait for its turn.
func (s *signedRuns) downloadWait(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downloadWaitLocked(now)
}

func (s *signedRuns) downloadWaitLocked(now time.Time) time.Duration {
	wait := max(s.lastDownload.Add(downloadGap).Sub(now), s.last.Add(s.gap).Sub(now), 0)
	if s.due > 0 {
		wait = max(wait, s.gap)
	}
	return wait
}

// acquireDownload takes the slot for a download if its turn has come, and
// otherwise says how long to wait. The run must use the returned context.
func (s *signedRuns) acquireDownload(ctx context.Context, now time.Time) (run context.Context, release func(), wait time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if wait := s.downloadWaitLocked(now); wait > 0 {
		return nil, nil, wait
	}
	select {
	case s.slot <- struct{}{}:
	default:
		return nil, nil, s.gap
	}
	s.lastDownload = now
	run, s.preempt = context.WithCancelCause(ctx)
	return run, func() {
		s.mu.Lock()
		s.preempt(nil)
		s.preempt = nil
		s.mu.Unlock()
		<-s.slot
	}, 0
}

// delayed is a download whose turn hasn't come.
type delayed struct {
	after time.Duration
	err   error
}

func (e *delayed) Error() string          { return "later: " + e.err.Error() }
func (e *delayed) Unwrap() error          { return e.err }
func (e *delayed) HeldFor() time.Duration { return e.after }

// StreamsWait is how long a download has to wait before it may ask again.
func (r *Resolver) StreamsWait(ageRestricted bool) time.Duration {
	r.conn.Link.Check()
	now := r.conn.now()
	wait := r.conn.refusal.remaining(ageRestricted)
	if ageRestricted {
		wait = max(wait, r.conn.signed.downloadWait(now))
	}
	return wait
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SessionAccepted says that the user signed in and the service accepted it.
func (r *Resolver) SessionAccepted() {
	if signed, err := r.signedSetup(); err == nil {
		r.conn.refusal.signedIn(signed.by)
		r.conn.save()
	}
}

var errNotDue = errors.New("the session is only for tracks that are due")

// gaveUp ends the attempts to download a track; see source.GivenUp.
type gaveUp struct{ error }

func (gaveUp) GivenUp() bool   { return true }
func (e gaveUp) Unwrap() error { return e.error }

// runSigned is the only way to a yt-dlp run with the session. A track that is
// due gets one whatever keeps it from playing; a download only for the age
// gate, in its turn. Never two at a time, at a distance from each other, and
// none for a while once one has failed.
func (r *Resolver) runSigned(ctx context.Context, id string, prefer Prefer, signed *signedRun, gate error) (Format, error) {
	runs, f := &r.conn.signed, &r.conn.refusal
	u, ageGate := source.UrgencyOf(ctx), errors.Is(gate, source.ErrAgeRestricted)
	if u != source.Due && (u != source.Download || !ageGate) {
		return Format{}, errNotDue
	}
	if ageGate && f.ageRefused(u, signed.by) {
		return Format{}, gaveUp{source.ErrAgeNotConfirmed}
	}
	if u == source.Due {
		// Asked here too, as taking the slot ends a download's run.
		if err := f.signedRefusal(u); err != nil {
			return Format{}, err
		}
		release, err := runs.acquire(ctx)
		if err != nil {
			return Format{}, err
		}
		defer release()
		if err := f.signedRefusal(u); err != nil {
			return Format{}, err
		}
		if err := runs.pace(ctx, r.conn.now); err != nil {
			return Format{}, err
		}
	} else {
		if err := f.signedRefusal(u); err != nil {
			return Format{}, &delayed{f.remaining(true), err}
		}
		run, release, wait := runs.acquireDownload(ctx, r.conn.now())
		if wait > 0 {
			return Format{}, &delayed{wait, gate}
		}
		defer release()
		// Before it starts, so that a restart meanwhile keeps the distance.
		r.conn.save()
		ctx = run
	}
	format, err := r.ytdlpFormat(ctx, id, prefer, signed)
	switch {
	case err == nil:
		if ageGate {
			f.ageAnswered(signed.by, true)
		}
		format.signed = true
		return format, nil
	case errors.Is(context.Cause(ctx), errPreempted):
		return Format{}, &delayed{runs.downloadWait(r.conn.now()), gate}
	case errors.Is(err, source.ErrAgeNotConfirmed):
		f.ageAnswered(signed.by, false)
		return Format{}, gaveUp{err}
	case errors.Is(err, ErrUnavailable):
		return Format{}, err
	}
	f.signedFailed(ctx, u, signed.by, err)
	r.conn.save()
	if u != source.Download || ctx.Err() != nil {
		return Format{}, err
	}
	if !source.ConnectionRefused(err) && r.giveUp(id) {
		return Format{}, gaveUp{err}
	}
	return Format{}, &delayed{f.remaining(true), err}
}

// aroundRefusal plays a due track with the library's session while the
// service refuses the connection for why.
func (r *Resolver) aroundRefusal(ctx context.Context, id string, prefer Prefer, why error) (Format, error) {
	signed, err := r.signedSetup()
	switch {
	case errors.Is(err, errNoYtDlp):
		return Format{}, fmt.Errorf("%w (%w)", source.ErrRefusedNeedsYtDlp, why)
	case errors.Is(err, errNoRuntime):
		return Format{}, fmt.Errorf("%w (%w)", source.ErrRefusedNeedsJSRuntime, why)
	case err != nil:
		return Format{}, why
	}
	f, err := r.runSigned(ctx, id, prefer, signed, why)
	switch {
	case err == nil:
		r.conn.refusal.signedWorked()
		return f, nil
	case ctx.Err() != nil:
		return Format{}, ctx.Err()
	case errors.Is(err, ErrUnavailable), errors.Is(err, source.ErrAgeNotConfirmed):
		return Format{}, err
	}
	return Format{}, fmt.Errorf("%w; signed in: %w", why, err)
}

// ageGated gets an age-restricted track, which no anonymous client can, with
// the library's session when it is due or a download. gate is the player's
// refusal and is what every other caller gets, and any without a session.
func (r *Resolver) ageGated(ctx context.Context, id string, prefer Prefer, gate error) (Format, error) {
	signed, err := r.signedSetup()
	switch u := source.UrgencyOf(ctx); {
	case errors.Is(err, errNoSession), u != source.Due && u != source.Download:
		return Format{}, gate
	case errors.Is(err, errNoYtDlp):
		return Format{}, fmt.Errorf("%w (%w)", source.ErrNeedsYtDlp, gate)
	case errors.Is(err, errNoRuntime):
		return Format{}, fmt.Errorf("%w (%w)", source.ErrNeedsJSRuntime, err)
	case err != nil:
		return Format{}, fmt.Errorf("%w (%w)", source.ErrStreamRefused, err)
	}
	f, err := r.runSigned(ctx, id, prefer, signed, gate)
	switch {
	case err == nil:
		return f, nil
	case ctx.Err() != nil:
		return Format{}, ctx.Err()
	case errors.Is(err, ErrUnavailable), errors.Is(err, source.ErrAgeNotConfirmed):
		return Format{}, err
	}
	if after, ok := source.HeldFor(err); ok {
		// Of this track alone, as the gate it also wraps says.
		return Format{}, &delayed{after, fmt.Errorf("%w (signed in: %w)", gate, err)}
	}
	code := source.ErrStreamRefused
	var said *refused
	if errors.As(err, &said) {
		code = said.code
	}
	return Format{}, fmt.Errorf("%w (%w; signed in: %w)", code, gate, err)
}
