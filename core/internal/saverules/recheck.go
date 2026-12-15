package saverules

import (
	"context"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-player/core/internal/holdoff"
	"github.com/Conava/dux-player/core/internal/source"
)

const (
	// recheckEvery is how often the rules of a library that never syncs run.
	recheckEvery = 12 * time.Hour
	// recheckTick is how often that is looked at, which asks nothing of a
	// service.
	recheckTick = 15 * time.Minute
)

// recheckLoop does for libraries that never sync what LibraryScanned does for
// the others, starting with what the last run of the app left, and runs rules
// again that failed.
func (r *Runner) recheckLoop() {
	t := time.NewTicker(r.recheckTick)
	defer t.Stop()
	for {
		r.recheck(time.Now())
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (r *Runner) recheck(now time.Time) {
	infos, err := r.cfg.Libraries.List(r.ctx)
	if err != nil {
		if r.ctx.Err() == nil {
			log.Warnf("save: %v", err)
		}
		return
	}
	metered := r.cfg.Metered != nil && r.cfg.Metered()
	for _, info := range infos {
		if !info.Enabled {
			continue
		}
		still := r.cfg.Libraries.NeverSyncs(info.ID)
		r.mu.Lock()
		idle := !slices.ContainsFunc(r.tasks, func(t task) bool { return t.library() == info.ID }) &&
			!slices.ContainsFunc(r.jobs, func(j job) bool { return j.track.Library == info.ID })
		var due []Rule
		for _, rule := range r.file.rules {
			if rule.Library != info.ID || r.queuedLocked(rule.ID) {
				continue
			}
			next := r.rechecked[rule.ID].Add(recheckEvery)
			f, failed := r.failing[rule.ID]
			if failed {
				next = f.next
			}
			if (still || failed) && !now.Before(next) {
				due = append(due, rule)
			}
		}
		r.mu.Unlock()
		if idle && still {
			r.resumePending(info.ID)
			r.resumeItems(info.ID)
		}
		if metered {
			continue
		}
		for _, rule := range due {
			r.rechecked[rule.ID] = now
			r.enqueue(task{rule: rule, folder: rule.Folder, mount: rule.Mount})
		}
	}
}

// failure is a rule whose tracks couldn't be listed.
type failure struct {
	count int
	// next is when recheck runs it again.
	next time.Time
	told bool
}

// ruleFailed puts the next run of a rule off, longer with each failure in a
// row. tell asks whether to report it, which is done once.
func (r *Runner) ruleFailed(id string, tell bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.failing[id]
	f.count++
	f.next = time.Now().Add(holdoff.Backoff(f.count, recheckTick, recheckEvery))
	tell = tell && !f.told
	f.told = f.told || tell
	r.failing[id] = f
	return tell
}

// queuedLocked says whether the task of an item or a rule, by id, is queued or
// under way.
func (r *Runner) queuedLocked(id any) bool {
	return r.expanding[id] || slices.ContainsFunc(r.tasks, func(t task) bool { return t.id() == id })
}

// turn runs ask in its turn among the downloads of a library.
func (r *Runner) turn(ctx context.Context, lib string, ask func() error) error {
	return r.cfg.Libraries.Turn(ctx, lib, r.pause, ask)
}

// touch reports a track that changed, with the items being saved that hold it.
func (r *Runner) touch(ref source.Ref) {
	in, err := r.itemsWith(r.ctx, ref)
	if err != nil {
		return
	}
	r.notify.Touch(in, ref)
}
