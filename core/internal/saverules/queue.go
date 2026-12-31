package saverules

import (
	"context"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// enqueue adds a task and starts the worker when none runs.
func (r *Runner) enqueue(t task) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil {
		return
	}
	r.tasks = append(r.tasks, t)
	if r.busy {
		r.wakeUp()
		return
	}
	r.busy = true
	r.work.Go(r.run)
}

// next takes the next task to expand or job to write that needn't wait. Both
// nil and not ended means that everything left has to. With nothing left, or
// once the runner closes, it ends the run under the same lock, so work queued
// after it starts a new run with fresh counters, and returns the old run's.
func (r *Runner) next() (t *task, j *job, ended *summary) {
	r.board.Look()
	metered := r.cfg.Metered != nil && r.cfg.Metered()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.metered = metered
	if r.ctx.Err() == nil {
		if t := r.takeTask(false); t != nil {
			return t, nil, nil
		}
		if j := r.takeJob(""); j != nil {
			return nil, j, nil
		}
		if t := r.takeTask(true); t != nil {
			return t, nil, nil
		}
		if len(r.tasks)+len(r.jobs) > 0 {
			return nil, nil, nil
		}
	}
	ended = &summary{r.reported, r.saved, r.failed, r.skipped}
	r.total, r.done, r.saved, r.failed, r.skipped = 0, 0, 0, 0, 0
	r.refused, r.reported, r.waiting = 0, false, ""
	r.busy = false
	return nil, nil, ended
}

// takeJob makes the first job that needn't wait the current one, of any library
// but one.
func (r *Runner) takeJob(but string) *job {
	for i, j := range r.jobs {
		if _, waits := r.waitsLocked(j); waits || j.track.Library == but {
			continue
		}
		r.jobs = slices.Delete(r.jobs, i, i+1)
		r.current = &j
		r.saving, r.cancel = context.WithCancel(source.WithUrgency(r.ctx, source.Download))
		return &j
	}
	return nil
}

// listTurn runs one read of a listing in its turn, and saves what there is of
// other libraries until that comes: a long list takes many turns.
func (r *Runner) listTurn(ctx context.Context, lib string, read func() error) error {
	if !r.listing {
		r.listing = true
		for r.ctx.Err() == nil && r.cfg.Libraries.TurnIn(lib) > 0 && r.workBut(lib) {
		}
		r.listing = false
	}
	return r.turn(ctx, lib, read)
}

// workBut does one task or job of another library than lib, false without one.
func (r *Runner) workBut(lib string) bool {
	r.board.Look()
	metered := r.cfg.Metered != nil && r.cfg.Metered()
	r.mu.Lock()
	r.metered = metered
	for i, t := range r.tasks {
		if t.library() != lib && !r.taskWaits(t) {
			r.tasks = slices.Delete(r.tasks, i, i+1)
			r.mu.Unlock()
			r.expand(t)
			return true
		}
	}
	j := r.takeJob(lib)
	r.mu.Unlock()
	if j == nil {
		return false
	}
	r.write(*j)
	return true
}

func (r *Runner) takeTask(single bool) *task {
	for i, t := range r.tasks {
		if t.single == single && !r.taskWaits(t) {
			r.tasks = slices.Delete(r.tasks, i, i+1)
			return &t
		}
	}
	return nil
}

// taskWaits says whether the library of t can't be asked for its tracks now.
// One that refuses streams alone still lists them.
func (r *Runner) taskWaits(t task) bool {
	if time.Now().Before(t.until) || t.rule.ID != "" && r.metered {
		return true
	}
	code, waits := r.board.Waits(source.Ref{Library: t.library()})
	return waits && (code == source.ErrRateLimited.Code || code == source.ErrNoConnection.Code)
}

// waitsLocked says whether j has to wait, and the code of the reason.
func (r *Runner) waitsLocked(j job) (code string, waits bool) {
	if !j.hand && r.metered {
		return codeMetered, true
	}
	if h, ok := r.folders[j.folder]; ok {
		if time.Now().Before(h.until) {
			return h.code, true
		}
		delete(r.folders, j.folder)
	}
	return r.board.WaitsFor(j.track.Ref(), j.hand)
}

func (r *Runner) run() {
	for {
		t, j, ended := r.next()
		switch {
		case ended != nil:
			if ended.reported && r.ctx.Err() == nil {
				ev := map[string]any{"type": "done", "saved": ended.saved, "failed": ended.failed}
				if ended.skipped > 0 {
					ev["skipped"] = ended.skipped
				}
				r.sendMu.Lock()
				r.send(ev)
				r.sendMu.Unlock()
			}
			return
		case t != nil:
			r.expand(*t)
		case j != nil:
			r.write(*j)
		default:
			r.await()
		}
	}
}

// await reports why everything waits and returns once that may have changed.
func (r *Runner) await() {
	r.mu.Lock()
	why := ""
	for _, j := range r.jobs {
		if why, _ = r.waitsLocked(j); why != "" {
			break
		}
	}
	for i := 0; why == "" && i < len(r.tasks); i++ {
		if r.tasks[i].rule.ID != "" && r.metered {
			why = codeMetered
			break
		}
		if why, _ = r.board.Waits(source.Ref{Library: r.tasks[i].library()}); why == "" && time.Now().Before(r.tasks[i].until) {
			why = r.tasks[i].why
		}
	}
	changed := r.waiting != why
	r.waiting = why
	r.mu.Unlock()
	if changed {
		r.progress()
		r.touchWaiting()
	}
	t := time.NewTimer(r.poll)
	defer t.Stop()
	select {
	case <-t.C:
	case <-r.wake:
	case <-r.ctx.Done():
	}
}

// expand turns a task into jobs for the tracks not saved yet.
func (r *Runner) expand(t task) {
	tracks := t.tracks
	if id := t.id(); id != nil {
		r.mu.Lock()
		r.expanding[id] = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			delete(r.expanding, id)
			r.mu.Unlock()
		}()
	}
	if t.item != 0 {
		r.expandItem(t)
		return
	}
	if t.rule.ID != "" {
		list, err := r.scope(r.ctx, t.rule)
		err = source.Unreachable(err)
		tracks = list.Tracks
		if err != nil {
			if r.ctx.Err() != nil {
				return
			}
			log.Warnf("save: %v", err)
			v, away := r.away(t.rule.Library, t.id(), err)
			switch {
			case !r.hasRule(t.rule.ID):
				r.tally.Forget(t.id())
				return
			case away && !v.Out && v.Count < maxAwayRule:
				r.putOff(t, v)
				return
			case away && !v.Out:
				// It runs again later and is no reason to keep the run open.
				r.tally.Forget(t.id())
				r.ruleFailed(t.rule.ID, false)
				return
			case away:
				r.tally.Forget(t.id())
				err = keepsFailing(err)
			case r.board.Later(source.Ref{Library: t.rule.Library}, err):
				r.again(t)
				return
			}
			if r.hasRule(t.rule.ID) && r.ruleFailed(t.rule.ID, true) {
				r.fail(source.Track{}, err)
			}
			return
		}
		if !r.hasRule(t.rule.ID) {
			return // removed while its tracks were listed
		}
		r.mu.Lock()
		delete(r.failing, t.rule.ID)
		r.mu.Unlock()
		r.tally.Forget(t.id())
		r.nameRule(t.rule, list.Name)
	} else if found, ok := r.lookUp(t); ok {
		tracks = append(tracks, found...)
	} else {
		return
	}
	r.takeAll(t, tracks)
}

func (r *Runner) takeAll(t task, tracks []source.Track) {
	var added []source.Ref
	for _, track := range tracks {
		if r.take(t, track) {
			added = append(added, track.Ref())
		}
	}
	if len(added) > 0 {
		r.progress()
		r.notify.Touch(nil, added...)
	}
}

// take queues a track of t unless it is saved, given up or no longer wanted.
func (r *Runner) take(t task, track source.Track) bool {
	ref := track.Ref()
	if ref.Library == "" || ref.ID == "" {
		return false
	}
	saved, err := r.isSaved(r.ctx, t.folder, ref, t.rule.ID == "")
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	switch {
	case err != nil:
		r.fail(track, err)
		return false
	case t.rule.ID != "":
		if saved || r.isGivenUp(ref) || !r.hasRule(t.rule.ID) {
			return false
		}
	case saved:
		r.dropPending(t.folder, ref)
		return false
	case !r.describePending(t.folder, track):
		return false
	}
	j := job{track: track, folder: t.folder, mount: t.mount, hand: t.rule.ID == ""}
	if !j.hand {
		j.rules = []string{t.rule.ID}
	}
	return r.add(j)
}

// add queues j unless its track is on its way to that folder already, which
// then is for both.
func (r *Runner) add(j job) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.queued[j.key()] {
		r.queued[j.key()] = true
		r.jobs = append(r.jobs, j)
		r.total++
		return true
	}
	join := func(have *job) {
		have.hand = have.hand || j.hand
		for _, id := range j.rules {
			have.rules = append(without(have.rules, id), id)
		}
	}
	for i := range r.jobs {
		if r.jobs[i].key() == j.key() {
			join(&r.jobs[i])
		}
	}
	return false
}
