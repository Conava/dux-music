package player

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/player/engine"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// quickEnd is how soon after its start a track that ends counts as one
	// without sound, once quickEnds of them came in a row.
	quickEnd  = 100 * time.Millisecond
	quickEnds = 3
	// failPause is kept between two tries once several tracks in a row failed.
	// It doubles with each one of the same server, up to passPause.
	failPause = 100 * time.Millisecond
	// giveUpAfter is how long nothing may be heard while tracks fail or are
	// waited for, so that music doesn't start again long after it stopped.
	giveUpAfter = 90 * time.Second
	// ownMost is how many songs of one library may fail for themselves before
	// that counts against its server too: a server that answers every request
	// with an error page looks like a run of damaged files.
	ownMost = 30
)

var errGaveUp = errors.New("nothing that plays came in time")

// failRun is the tracks in a row that couldn't be played, from the first one to
// the next second of sound. Each is tried once, and each kind of failure is
// told once.
type failRun struct {
	n    int
	told map[string]bool
	// quick is how many tracks in a row ended as soon as they began.
	quick int
	// servers counts by library the failures that may be the server's, own
	// those of a song alone.
	servers, own map[string]int
	// since is when the silence began: with the first failure or the wait.
	since time.Time
	tick  <-chan time.Time
}

// songsOwn says that err is about the song: it is gone or refused for itself.
func songsOwn(err error) bool {
	return errors.Is(err, source.ErrNotFound) || errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, source.ErrAgeRestricted) || errors.Is(err, source.ErrTrackUnavailable) || errors.Is(err, source.ErrFileMissing)
}

// streamOwn is songsOwn for a stream that broke with the backend's fileError.
func (p *Player) streamOwn(it Item, fileError string) bool {
	// The first and last are mpv's words.
	if fileError == "unrecognized file format" || engine.Damaged(fileError) || fileError == noSound ||
		fileError == "no audio or video data played" {
		return true
	}
	t, ok := p.cfg.Resolver.(FailureTeller)
	return ok && songsOwn(t.StreamFailure(it.Track.Ref()))
}

// songAlone counts a failure that is the song's own and says whether it still
// says nothing about its server.
func (p *Player) songAlone(library string) bool {
	if p.fails.own == nil {
		p.fails.own = map[string]int{}
	}
	p.fails.own[library]++
	return p.fails.own[library] <= ownMost
}

// fail notes that the queue's current entry can't be played; server is the
// library whose server sent no stream that plays.
func (p *Player) fail(server string) {
	p.queue.fail(p.queue.currentUID())
	p.fails.n++
	p.giveUpAt()
	if server == "" {
		return
	}
	if p.fails.servers == nil {
		p.fails.servers = map[string]int{}
	}
	p.fails.servers[server]++
}

// pauseAfterFailures has the load of the current entry wait when several
// tracks failed before it.
func (p *Player) pauseAfterFailures() {
	if !p.failing() {
		return
	}
	it, _ := p.queue.Current()
	p.passWait = min(failPause<<min(p.fails.servers[it.Track.Library], 10), p.passPause)
}

// giveUpAt is when the silence has lasted long enough.
func (p *Player) giveUpAt() time.Time {
	if p.fails.since.IsZero() {
		p.fails.since = time.Now()
	}
	return p.fails.since.Add(giveUpAfter)
}

func (p *Player) armGiveUp() {
	switch {
	case !p.waiting() && (p.fails.n == 0 || p.loading == nil || p.halted()):
		p.fails.tick = nil
	case p.fails.tick == nil:
		p.fails.tick = time.After(time.Until(p.giveUpAt()))
	}
}

// giveUp stops playback that found nothing to play. What still arrives is only
// added to the queue.
func (p *Player) giveUp(ctx context.Context) {
	_, more := p.queue.Peek()
	p.ended = p.waiting() && !more
	p.goOn, p.fails.tick = false, nil
	p.haltListen(EndFailed)
	p.stop(ctx)
	p.publishFailure(cmp.Or(p.more.err, errGaveUp))
	p.publishStatus()
}

// tellFailure publishes why a track failed, once per run and code, and library
// where the message names one.
func (p *Player) tellFailure(msg, code, library string) {
	key := code + "\x00" + library
	if p.fails.told[key] {
		log.Debugf("playback: %s", msg)
		return
	}
	if p.fails.told == nil {
		p.fails.told = map[string]bool{}
	}
	p.fails.told[key] = true
	log.Warnf("playback: %s", msg)
	e := map[string]string{"message": msg}
	if code != "" {
		e["code"] = code
	}
	if library != "" {
		e["library"] = library
	}
	p.cfg.Publish(TopicError, e)
}

// forgetFailures lets everything be tried again: something was heard, or the
// user started a track.
func (p *Player) forgetFailures() {
	if p.fails.n > 1 {
		log.Warnf("playback: %d tracks in a row couldn't be played", p.fails.n)
	}
	p.fails, p.more.fails = failRun{}, 0
	p.toldPassed = false
	p.queue.forgetFailed()
}

// failing says that tracks fail one after the other, so the next one isn't
// lined up but loaded after a pause.
func (p *Player) failing() bool { return p.fails.n > 1 }

// endedAtOnce says the track that just ended had no sound, as an empty
// recording has none. A single short one is none of them.
func (p *Player) endedAtOnce() bool {
	if time.Since(p.openedAt) >= quickEnd {
		p.fails.quick = 0
		return false
	}
	p.fails.quick++
	return p.fails.quick > quickEnds
}
