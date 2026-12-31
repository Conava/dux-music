package saverules

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// away is holdoff's verdict on err of a library.
func (r *Runner) away(lib string, key any, err error) (v holdoff.Verdict, ok bool) {
	return r.board.Away(&r.tally, lib, key, err, r.cfg.Libraries.Gated(lib),
		func() bool { return r.cfg.Libraries.Answers(r.ctx, lib) })
}

// putOff queues a task whose server was away for later.
func (r *Runner) putOff(t task, v holdoff.Verdict) {
	t.until, t.why = time.Now().Add(v.Wait), source.ErrNoConnection.Code
	r.requeue(t)
}

var errKeepsFailing = source.CodeError{Code: codeFailed, Message: "the server keeps failing with it"}

// keepsFailing is err of one track or list on a server that works otherwise.
func keepsFailing(err error) error { return fmt.Errorf("%w: %v", errKeepsFailing, err) }

func (r *Runner) again(t task) {
	t.until = time.Now().Add(r.poll)
	r.requeue(t)
}

func (r *Runner) requeue(t task) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tasks = append(r.tasks, t)
}

func (r *Runner) hasRule(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.file.rules, func(x Rule) bool { return x.ID == id })
}

// lookUp finds the tracks picked by hand that aren't known yet. False means
// that they are left for later.
func (r *Runner) lookUp(t task) ([]source.Track, bool) {
	if len(t.refs) == 0 {
		return nil, true
	}
	rest := task{folder: t.folder, mount: t.mount, refs: t.refs, single: true}
	if !t.single {
		found, err := r.cfg.Libraries.Tracks(r.ctx, t.refs)
		if err == nil {
			return found, true
		}
		// One of them is in the way, and the others are to be saved all the
		// same: they are looked up one by one, each saved before the next.
		r.requeue(rest)
		return nil, true
	}
	for !r.isPending(t.folder, t.refs[0]) { // canceled meanwhile
		if t.refs = t.refs[1:]; len(t.refs) == 0 {
			return nil, true
		}
	}
	ref := t.refs[0]
	rest.refs = t.refs[1:]
	var found []source.Track
	err := r.listTurn(r.ctx, ref.Library, func() error {
		var err error
		found, err = r.cfg.Libraries.Tracks(r.ctx, []source.Ref{ref})
		return source.Unreachable(err)
	})
	switch {
	case err == nil:
		r.tally.Forget(ref)
	case r.ctx.Err() != nil, r.parked(ref.Library):
		return nil, false
	case r.cfg.Libraries.Gated(ref.Library) && r.board.Later(source.Ref{Library: ref.Library}, err):
		log.Warnf("save: %v", err)
		r.again(t)
		return nil, false
	case errors.Is(err, source.ErrNoConnection):
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		v, _ := r.away(ref.Library, ref, err)
		if !v.Out {
			r.putOff(task{folder: t.folder, mount: t.mount, refs: []source.Ref{ref}, single: true}, v)
			break
		}
		r.leaveOut(t.folder, ref, keepsFailing(err))
	case r.board.Later(source.Ref{Library: ref.Library}, err):
		log.Warnf("save: %v", err)
		r.again(t)
		return nil, false
	case passes(err):
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		r.requeue(task{folder: t.folder, mount: t.mount, refs: []source.Ref{ref}, single: true, until: time.Now().Add(brokenWait)})
	default:
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		r.leaveOut(t.folder, ref, err)
	}
	if len(rest.refs) > 0 {
		r.requeue(rest)
	}
	return found, true
}

// leaveOut ends the wait for a picked track that can't be looked up.
func (r *Runner) leaveOut(folder string, ref source.Ref, err error) {
	r.tally.Forget(ref)
	r.skip(ref, errCode(err))
	r.dropPending(folder, ref)
	r.fail(source.Track{Library: ref.Library, ID: ref.ID}, err)
}

// parked says whether a library exists but is turned off or doesn't work. What
// was picked from it by hand stays on record until its next sync.
func (r *Runner) parked(lib string) bool {
	info, err := r.cfg.Libraries.Library(r.ctx, lib)
	if err != nil {
		return !errors.Is(err, source.ErrNotFound)
	}
	if !info.Enabled {
		return true
	}
	_, err = r.cfg.Libraries.Get(lib)
	return err != nil
}

// fail counts a failure and reports the first few. An age-blocked track is
// left out and no failure.
func (r *Runner) fail(t source.Track, err error) {
	code := errCode(err)
	r.mu.Lock()
	if source.AgeBlocked(err) {
		r.skipped++
		r.mu.Unlock()
		return
	}
	r.failed++
	report := r.failed <= maxFailEvents
	r.mu.Unlock()
	if report {
		r.send(map[string]any{"type": "failed", "track": map[string]string{"library": t.Library, "id": t.ID, "title": t.Title},
			"code": code, "error": err.Error()})
	}
}

func errCode(err error) string {
	switch {
	case errors.Is(err, source.ErrNotFound):
		return library.CodeNotFound
	case errors.Is(err, source.ErrSignInRefused):
		return library.CodeSignInExpired
	}
	return source.CodeOf(err, codeFailed)
}

// countRefused makes the library wait when too many refused streams come in a
// row.
func (r *Runner) countRefused(j job, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil || errCode(err) != codeRefused {
		r.refused = 0
		return
	}
	if r.refused++; r.refused >= refusedLimit {
		r.refused = 0
		r.board.Hold(j.track.Library, codeRefused, refusedWait)
		log.Warnf("save: the service refuses the streams, waiting: %v", err)
	}
}
