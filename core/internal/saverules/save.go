package saverules

import (
	"context"
	"errors"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// outcome is what became of a track.
type outcome int

func (r *Runner) write(j job) {
	r.mu.Lock()
	ctx, cancel := r.saving, r.cancel
	resumed := r.waiting != ""
	r.waiting = ""
	r.mu.Unlock()
	defer cancel()
	ref := j.track.Ref()
	if resumed {
		r.progress()
		r.touchWaiting()
	}
	r.touch(ref)
	tried, became, err := r.save(ctx, j)
	r.mu.Lock()
	j.rules, j.hand = r.current.rules, r.current.hand
	r.current, r.saving, r.cancel = nil, nil, nil
	if became == later && ctx.Err() != nil {
		became = dropped // taken out just as it was put off
	}
	switch became {
	case later:
		j.broken, j.album = oneMore(j.broken, err, transfer.ErrBroken), oneMore(j.album, err, errAlbum)
		r.jobs = append(r.jobs, j)
	case dropped:
		delete(r.queued, j.key())
		r.total--
	default:
		delete(r.queued, j.key())
		r.done++
	}
	r.mu.Unlock()
	switch {
	case became != finished:
	case err != nil:
		r.skip(ref, errCode(err))
	default:
		r.exec("DELETE FROM skipped WHERE library = ? AND track = ?", ref.Library, ref.ID)
	}
	if became == finished && j.hand {
		r.dropPending(j.folder, ref)
	} else {
		r.touch(ref)
	}
	if source.AgeBlocked(err) {
		r.exec("INSERT OR REPLACE INTO given_up (library, track, since) VALUES (?, ?, ?)", ref.Library, ref.ID, time.Now().Unix())
	}
	if became != later {
		r.board.Forget(ref)
		r.tally.Forget(ref)
		r.progress()
	}
	if tried && became == finished {
		r.countRefused(j, err)
	}
}

// oneMore is the count n after another failure with err, which ends it unless
// it is a kind again.
func oneMore(n int, err, kind error) int {
	if errors.Is(err, kind) {
		return n + 1
	}
	return 0
}

// save writes one job. tried is false when the track was already saved and
// nothing was asked of the service.
func (r *Runner) save(ctx context.Context, j job) (tried bool, became outcome, err error) {
	ref := j.track.Ref()
	if r.unsettled && checkFolder(j.folder, j.mount) == nil {
		r.settleWriting()
	}
	if saved, err := r.isSaved(ctx, j.folder, ref, j.hand); err == nil && saved {
		return false, finished, nil
	}
	r.mu.Lock()
	format := r.file.format
	r.mu.Unlock()
	err = r.writeTrack(ctx, j, format)
	if ctx.Err() == nil {
		r.board.Tried(ref, err)
	}
	if err == nil {
		r.mu.Lock()
		r.saved++
		r.mu.Unlock()
		r.tally.Won(ref.Library)
		return true, finished, nil
	}
	if ctx.Err() != nil {
		return true, dropped, err
	}
	if v, away := r.away(ref.Library, ref, err); away {
		if !v.Out {
			log.Warnf("save: waiting: %v", err)
			r.board.HoldTrack(ref, source.ErrNoConnection.Code, v.Wait)
			return true, later, err
		}
		err = keepsFailing(err)
	} else if r.waitFor(j, err) {
		return true, later, err
	}
	if r.parked(ref.Library) {
		return true, dropped, err
	}
	log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, withoutPath(err))
	r.fail(j.track, withoutPath(err))
	return true, finished, err
}

// waitFor notes what j has to wait for after err, and says false when err is
// about the track itself.
func (r *Runner) waitFor(j job, err error) bool {
	var f *folderError
	if errors.As(err, &f) {
		log.Warnf("save: the folder takes no files now: %v", err)
		r.mu.Lock()
		r.folders[j.folder] = folderHold{f.code, time.Now().Add(f.wait)}
		r.mu.Unlock()
		return true
	}
	ref := j.track.Ref()
	if errors.Is(err, source.ErrSignInRefused) && !errors.Is(err, errAlbum) {
		r.board.Hold(ref.Library, library.CodeSignInExpired, brokenWait)
		return true
	}
	if r.board.Later(ref, err) {
		if code, _ := r.board.Waits(ref); code != "" {
			log.Warnf("save: waiting: %v", err)
		}
		return true
	}
	if errors.Is(err, errAlbum) && j.album < maxAlbumTries {
		r.board.HoldTrack(ref, "", brokenWait<<(2*j.album))
		return true
	}
	if !errors.Is(err, transfer.ErrBroken) {
		return false
	}
	// A refusal can also meet a download on its way.
	if wait := r.cfg.Libraries.StreamsWait(ref.Library); wait > 0 {
		r.board.Later(ref, source.ErrBotCheck)
		return true
	}
	if j.broken < maxBroken {
		r.board.HoldTrack(ref, "", brokenWait)
		return true
	}
	return false
}
