package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// load is a current-track load waiting for its stream URL.
type load struct {
	uid   uint64
	start float64
	// play unpauses once loaded; otherwise the pause state stays.
	play bool
	// goesOn lets another library's track play when this one's is held.
	goesOn bool
	// waited is set when a caller waits on done for the result; otherwise
	// a failure is published as a player error.
	waited bool
	// settled is set by who comes first: the caller that stops waiting, after
	// which a failure is published, or the result.
	settled atomic.Bool
	done    chan error
	// cancel ends the lookup of a load nobody wants any more.
	cancel context.CancelFunc
}

// finish reports the result to the waiter; only the first one counts.
func (l *load) finish(err error) {
	select {
	case l.done <- err:
	default:
	}
}

// errLoading is loadCurrent saying it finishes off the loop (see doPlay).
var errLoading = errors.New("loading")

// loadfile loads it on proc, or on the main mpv when proc is nil; opts are
// extra per-file options.
func (p *Player) loadfile(ctx context.Context, proc *process, it Item, st Stream, mode string, start float64, opts ...string) (int64, error) {
	args := []any{"loadfile", st.URL, mode, "-1"}
	if start > 0 {
		opts = append(opts, "start="+strconv.FormatFloat(start, 'f', 3, 64))
	}
	if gain := p.loadGain(it.Track, st); gain != nil {
		// Per-file option: mpv uses it when the file has no ReplayGain tags.
		opts = append(opts, "replaygain-fallback="+strconv.FormatFloat(*gain, 'f', 2, 64))
	}
	if len(opts) > 0 {
		args = append(args, strings.Join(opts, ","))
	}
	send := p.cmd
	if proc != nil {
		send = proc.conn.command
	}
	data, err := send(ctx, args...)
	if err != nil {
		// The error text never includes the URL, which may carry a token.
		return 0, fmt.Errorf("load %q: %w", it.Track.Title, err)
	}
	var reply struct {
		EntryID int64 `json:"playlist_entry_id"`
	}
	if err := json.Unmarshal(data, &reply); err != nil || reply.EntryID == 0 {
		return 0, errors.New("mpv did not return a playlist entry id (mpv 0.38 or newer is required)")
	}
	return reply.EntryID, nil
}

// stream is the kept stream of an item that can still be opened.
func (p *Player) stream(uid uint64) (Stream, bool) {
	st, ok := p.streams[uid]
	return st, ok && !st.gone
}

// keepStream keeps a resolved stream; one without any gain is probed, and
// the gain applies once it is in.
func (p *Player) keepStream(it Item, st Stream) {
	if old := p.streams[it.UID]; old.gone && st.GainDB == nil {
		st.GainDB = old.GainDB
	}
	p.streams[it.UID] = st
	pr, ok := p.cfg.Resolver.(Prober)
	if !ok || p.opts.ReplayGain == "no" || p.fallbackGain(st.track(it.Track), st.GainDB) != nil {
		return
	}
	ref := st.track(it.Track).Ref()
	if p.probes[it.UID] != nil {
		return
	}
	ctx, cancel := context.WithCancel(p.runCtx)
	p.probes[it.UID] = cancel
	pr.Probe(ctx, ref, func(gain float64) {
		_ = p.do(p.runCtx, func(ctx context.Context) error { p.gainProbed(ctx, ref, gain); return nil })
	})
}

// StreamReady resolves the next track again once ref's local copy changed:
// ready, so it plays from that instead of the stream lined up before, or
// deleted.
func (p *Player) StreamReady(ctx context.Context, ref source.Ref) error {
	return p.do(ctx, func(ctx context.Context) error {
		// The playing track keeps its entry for the gain and silence.
		cur, playing := p.queue.Current()
		if playing && cur.Track.Ref() == ref {
			if st, ok := p.streams[cur.UID]; ok && fileGone(st.URL) {
				st.gone = true
				p.streams[cur.UID] = st
			}
		}
		next, ok := p.queue.Peek()
		if !ok || next.Track.Ref() != ref || !p.active || p.remote != nil {
			return nil
		}
		p.lineUpAgain(ctx, next, playing && next.UID == cur.UID)
		return nil
	})
}

// lineUpAgain looks the next entry's stream up anew. playing says it is also
// the current one, as with repeat all and one track.
func (p *Player) lineUpAgain(ctx context.Context, next Item, playing bool) {
	if _, resolved := p.streams[next.UID]; !resolved {
		if p.resolving[next.UID] {
			p.outdated[next.UID] = true
		}
		return
	}
	if st := p.streams[next.UID]; playing {
		st.gone = true
		p.streams[next.UID] = st
	} else {
		delete(p.streams, next.UID)
	}
	if p.fadeLinedUp() && p.xf.uid == next.UID {
		p.stopFade()
	}
	if p.nextUID == next.UID {
		if _, err := p.cmd(ctx, "playlist-clear"); err != nil {
			log.Warnf("mpv playlist-clear: %v", err)
		}
		p.nextEntry, p.nextUID = 0, 0
	}
	p.prefetch(next)
}

// Repick looks up the streams of these songs again, after which copy they play
// from changed; nil refs is every song. With now, the playing one changes over
// at its position.
func (p *Player) Repick(ctx context.Context, refs []source.Ref, now bool) error {
	return p.do(ctx, func(ctx context.Context) error {
		hit := func(it Item) bool { return refs == nil || slices.Contains(refs, it.Track.Ref()) }
		cur, ok := p.queue.Current()
		if !ok {
			return nil
		}
		on := p.active || p.loading != nil
		if hit(cur) && !on {
			delete(p.streams, cur.UID)
		}
		if hit(cur) && on && now {
			if p.remote != nil {
				if r, ok := p.remote.(interface{ Reread() }); ok {
					r.Reread()
					p.loadRemote(p.pos)
				}
				return nil
			}
			at, play := p.pos, !p.paused
			if p.loading != nil {
				at, play = p.loading.start, p.loading.play
			}
			p.cancelLoad()
			delete(p.streams, cur.UID)
			p.pick()
			if err := p.reloadCurrent(ctx, at, play); err != nil && !errors.Is(err, errLoading) {
				return err
			}
			return nil
		}
		if next, more := p.queue.Peek(); more && next.UID != cur.UID && hit(next) && p.active && p.remote == nil {
			p.lineUpAgain(ctx, next, false)
		}
		return nil
	})
}

// leaveCopy goes back to the entry's own stream, at the position, after the
// copy it played from failed.
func (p *Player) leaveCopy(ctx context.Context, it Item, st Stream, undecodable bool) {
	log.Warnf("playback: the copy of %q can't be played, using its own stream", it.Track.Title)
	if t, ok := p.cfg.Resolver.(CopyTeller); ok {
		if undecodable || filepath.IsAbs(st.URL) {
			t.CopyFailed(st.Copy.Ref())
		} else {
			t.CopyBroke(st.Copy.Ref())
			// Songs already looked up on that server would run into it too.
			maps.DeleteFunc(p.streams, func(_ uint64, s Stream) bool {
				return s.Copy != nil && s.Copy.Library == st.Copy.Library && !filepath.IsAbs(s.URL)
			})
		}
	}
	delete(p.streams, it.UID)
	p.pick()
	if err := p.reloadCurrent(ctx, p.pos, !p.halted()); err != nil && !errors.Is(err, errLoading) {
		p.publishFailure(err)
	}
}

// cutSlack is how far before the song's end a server's answer has to stop to
// count as broken off: the length a server names is not exact.
const cutSlack = 10.0

// cutShort says a song ended well before its end: a server's answer broke off,
// or the file is gone, as when its drive was pulled.
func (p *Player) cutShort(it Item, st Stream) bool {
	if !filepath.IsAbs(st.URL) {
		// The library may not know the length, and the backend's own may shrink
		// with what it got.
		end := max(st.track(it.Track).Duration, p.dur)
		if p.endAt > 0 && p.endAt < end {
			end = p.endAt
		}
		return end-p.pos > cutSlack
	}
	if p.dur-p.pos <= 2 {
		return false
	}
	_, err := os.Stat(st.URL)
	return err != nil
}

// cutWaits is how long to wait before each try for the rest of a song.
var cutWaits = []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// cutOff is the song a server broke off, where that was and how often the rest
// was asked for, until it plays on.
type cutOff struct {
	uid   uint64
	at    float64
	tries int
	// unseekable says mpv can't seek in the stream, which it then has to be
	// made to for the rest.
	unseekable bool
}

// askForRest goes on with a song its server broke off, which backends report as
// the song's end, for as long as cutWaits lasts. reason is how the entry ended,
// or its lookup.
func (p *Player) askForRest(it Item, reason string) bool {
	st, known := p.streams[it.UID]
	again := p.cut.uid == it.UID
	switch {
	case known && !remoteStream(st.URL):
		return false
	case reason == "eof" && again:
		// It ends here after all, only the library says it is longer.
		p.cut = cutOff{}
		return false
	case !again:
		broke := reason == "eof" || reason == "error" && p.loaded
		if !broke || !p.cutShort(it, st) {
			return false
		}
		p.cut = cutOff{uid: it.UID, at: p.pos, unseekable: p.noSeek && !p.builtin()}
	case p.cut.tries == len(cutWaits):
		p.cut = cutOff{}
		return false
	}
	log.Warnf("playback: %q broke off at %.0f s, asking for the rest", it.Track.Title, p.pos)
	p.passWait = cutWaits[p.cut.tries]
	p.cut.tries++
	delete(p.streams, it.UID)
	if err := p.reloadCurrent(context.Background(), p.pos, !p.halted()); err != nil && !errors.Is(err, errLoading) {
		p.publishFailure(err)
	}
	return true
}

func fileGone(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// gainProbed gives the current or next track its probed gain: the playing
// one glides to it, a lined-up one is lined up again.
func (p *Player) gainProbed(ctx context.Context, ref source.Ref, gain float64) {
	cur, _ := p.queue.Current()
	next, _ := p.queue.Peek()
	for _, it := range []Item{cur, next} {
		st, ok := p.streams[it.UID]
		if !ok || st.GainDB != nil || st.track(it.Track).Ref() != ref {
			continue
		}
		st.GainDB = &gain
		p.streams[it.UID] = st
		switch {
		case it.UID == cur.UID:
			p.startGlide(ctx, gain)
		case p.fadeLinedUp() && p.xf.uid == it.UID && p.xf.in != nil:
			p.stopFade()
			p.syncNext(ctx)
		case p.nextUID == it.UID:
			p.dropNext(ctx)
			p.syncNext(ctx)
		}
	}
}

// fallbackGain picks the gain for a file whose own tags may be missing: the
// server's ReplayGain value for the current mode, else the measured one.
func (p *Player) fallbackGain(t source.Track, measured *float64) *float64 {
	if rg := t.ReplayGain; rg != nil {
		if p.opts.ReplayGain == "album" && rg.Album != nil {
			return rg.Album
		}
		if rg.Track != nil {
			return rg.Track
		}
		if rg.Album != nil {
			return rg.Album
		}
	}
	return measured
}

// loadCurrent replaces whatever plays with the queue's current item; play
// unpauses it. A stream not resolved yet is looked up off the loop, and
// loadCurrent returns errLoading: the old track stops and the new one
// starts once its URL is in (doPlay waits for that).
func (p *Player) loadCurrent(ctx context.Context, start float64, play bool) error {
	return p.load(ctx, start, play, false)
}

// reloadCurrent is loadCurrent for the item that stays current: its listen
// goes on, also from position 0.
func (p *Player) reloadCurrent(ctx context.Context, start float64, play bool) error {
	return p.load(ctx, start, play, true)
}

func (p *Player) load(ctx context.Context, start float64, play, reload bool) error {
	it, ok := p.queue.Current()
	if !ok {
		return errors.New("queue is empty")
	}
	picked := it.UID == p.picked || start > 0
	if !reload {
		p.cut = cutOff{}
	}
	wait := p.passWait
	p.picked, p.passWait = 0, 0
	blocked := p.queue.blocked != nil && p.queue.blocked(it) && it.UID != p.chosen && start == 0
	if blocked || p.queue.skip != nil && p.queue.skip(it) {
		if !p.queue.Advance() {
			return errNoneCanPlay
		}
		it, _ = p.queue.Current()
		start, picked = 0, false
	}
	if !picked && p.remote == nil && !p.stopsAtEnd() && p.isHeld(it) && p.passRefused(p.cut.uid == it.UID) {
		it, _ = p.queue.Current()
	}
	// The old track is over now, also while the new one still resolves.
	p.reloading = 0
	if reload && it.UID == p.playUID {
		p.reloading = it.UID
	}
	if it.UID != p.playUID || start == 0 && p.reloading == 0 {
		p.endListen(p.turn.end)
	}
	p.clearEnded()
	p.settle(ctx)
	p.stopFade()
	p.cancelLoad()
	p.cueing = false
	if p.remote != nil {
		p.tellDue(it)
		p.loadRemote(start)
		if play {
			p.setProp(ctx, "pause", false)
		}
		return nil
	}
	st, known := p.stream(it.UID)
	// A server that fails one stream after the other gets its pause all the same.
	if known && (wait == 0 || p.fails.servers[it.Track.Library] < 2) {
		p.tellDue(it)
		return p.open(ctx, it, st, start, play)
	}
	// A lookup already made for this track goes on: the load below joins it.
	ahead := p.ahead
	if ahead.uid == it.UID {
		p.ahead = dueLookup{}
	}
	if p.active {
		p.stop(ctx)
	}
	if ahead.uid == it.UID {
		p.ahead = ahead
	}
	p.tellDue(it)
	lctx, cancel := context.WithCancel(source.WithUrgency(p.runCtx, source.Due))
	l := &load{uid: it.UID, start: start, play: play, goesOn: !picked || p.cut.uid == it.UID, done: make(chan error, 1), cancel: cancel}
	p.loading = l
	p.pos, p.dur = start, it.Track.Duration
	// Clients show the new queue and its origin now, not once the stream is in.
	p.publishQueue()
	go func() {
		defer cancel()
		select {
		case <-time.After(wait):
		case <-lctx.Done():
		}
		var err error
		if !known {
			st, err = p.resolve(lctx, it)
		}
		if p.do(p.runCtx, func(ctx context.Context) error { p.finishLoad(ctx, l, it, st, err); return nil }) != nil {
			l.finish(errors.New("player stopped"))
		}
	}()
	p.publishStatus()
	return errLoading
}

// startPending says a play still waits for its stream: a skip meanwhile takes
// its place and keeps its wish to play.
func (p *Player) startPending() bool { return p.loading != nil && p.loading.play }

// loadCurrentOrStop is loadCurrent for a current item that just changed: when
// nothing can be loaded it stops, so the old track does not keep playing.
func (p *Player) loadCurrentOrStop(ctx context.Context, play bool) error {
	return p.stopOnLoadError(ctx, p.loadCurrent(ctx, 0, play))
}

// stopOnLoadError stops and publishes the changed queue when err is a failed load.
func (p *Player) stopOnLoadError(ctx context.Context, err error) error {
	if err != nil && !errors.Is(err, errLoading) {
		p.stop(ctx)
		p.pos = 0
		p.publishQueue()
		p.publishStatus()
	}
	return err
}

func (p *Player) resolve(ctx context.Context, it Item) (Stream, error) {
	timeout := resolveTimeout
	if source.UrgencyOf(ctx) == source.Due {
		timeout = DueTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	st, err := p.cfg.Resolver.Stream(WithEntry(ctx, it.Track), it.Track.Ref())
	if errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, source.ErrTimedOut) {
		err = fmt.Errorf("%w (%w)", source.ErrTimedOut, err)
	}
	if err != nil {
		return st, fmt.Errorf("resolve %q: %w", it.Track.Title, err)
	}
	return st, nil
}

func (p *Player) finishLoad(ctx context.Context, l *load, it Item, st Stream, err error) {
	if p.loading != l {
		return
	}
	p.loading = nil
	cueing := p.cueing
	if err == nil {
		if st.Copy == nil {
			p.streamWorked(it)
		}
		p.keepStream(it, st)
		if st.Copy != nil {
			p.tellDue(it) // the copy that plays is what's due
		}
		err = p.open(ctx, it, st, l.start, l.play)
	} else if cueing {
		p.cueing = false
	} else if p.cut.uid == it.UID && p.askForRest(it, "error") {
		l.finish(nil)
		return
	} else if namedLibrary(err) == "" && (errors.Is(err, ErrNoCopy) || p.queue.skip != nil && p.queue.skip(it)) && p.goPast(it) {
		// Its copy failed too, or it went away while it was looked up. What a
		// server said of its stream is told all the same.
		p.loadInstead(ctx, l)
		return
	} else if h, ok := p.cfg.Resolver.(StreamHolder); ok && h.StreamFailed(it.Track.Ref(), err) {
		// Its own service is held from now on. Without a copy to open, goPast has
		// tried what is left, and loading again would only repeat that.
		p.refusals[it.Track.Library] = err
		noCopy := errors.Is(err, ErrNoCopy)
		if !noCopy && p.standsIn(it) {
			p.loadInstead(ctx, l)
			return
		}
		heard := p.cut.uid == it.UID || l.start > 0
		if !noCopy && l.goesOn && !p.stopsAtEnd() && p.passRefused(heard) {
			// A song that broke off is what changes here; others are told of as
			// the one standing in starts.
			if heard {
				p.tellPassed(it.Track.Library)
			}
			p.loadInstead(ctx, l)
			return
		}
		p.toldHeld[it.Track.Library] = true
		p.refused, p.refusedHeard = it.UID, heard
	} else if l.goesOn && p.passOver(ctx, it, err, l.play) {
		l.finish(nil)
		return
	}
	if err != nil {
		p.haltListen(EndFailed)
		p.publishStatus()
		if cueing || p.toldPassed && !l.waited {
			log.Warnf("playback: %v", err)
		} else if !l.waited || l.settled.Swap(true) {
			// Once per library and reason, however many of its songs fail.
			if coded, lib := errorCoder(nil), namedLibrary(err); lib != "" && errors.As(err, &coded) {
				p.tellFailure(err.Error(), coded.ErrorCode(), lib)
			} else {
				p.publishFailure(err)
			}
		} else {
			log.Warnf("playback: %v", err)
		}
		if _, more := p.queue.Peek(); (!more || p.onlyHeld()) && l.goesOn && !cueing && !p.stopsAtEnd() {
			p.ranOut()
			p.publishStatus()
		}
	}
	l.finish(err)
}

// goPast moves on from a track that can't play; false when no other is left to
// try, so a queue of such tracks ends, also when it repeats.
func (p *Player) goPast(it Item) bool {
	if p.stopsAtEnd() {
		return false
	}
	p.queue.fail(it.UID)
	return p.queue.find(true) >= 0 && p.queue.Advance()
}

func (p *Player) standsIn(it Item) bool {
	c, ok := p.cfg.Resolver.(CopyFinder)
	return ok && c.StandsIn(it.Track)
}

// loadInstead loads what the queue now says in place of the failed load l.
func (p *Player) loadInstead(ctx context.Context, l *load) {
	if err := p.loadCurrent(ctx, 0, l.play); err != nil && !errors.Is(err, errLoading) {
		p.publishFailure(err)
	}
	p.publishQueue()
	p.publishStatus()
	l.finish(nil)
}

// passOver goes on with the next track when one couldn't be looked up; the
// others of its library may. Every track gets one try until something is heard,
// so a queue of such tracks ends, also when it repeats.
func (p *Player) passOver(ctx context.Context, it Item, err error, play bool) bool {
	if p.stopsAtEnd() {
		return false
	}
	p.fail("")
	if !p.queue.PassHeld() {
		return false
	}
	switch coded := errorCoder(nil); {
	case errors.Is(err, source.ErrAgeRestricted):
		if !p.toldAge {
			p.toldAge, p.toldPassed = true, true
			p.publishFailure(err)
		}
	case errors.As(err, &coded):
		p.tellFailure(err.Error(), coded.ErrorCode(), namedLibrary(err))
	default:
		p.tellFailure(err.Error(), CodeTrackFailed, "")
	}
	if cur, _ := p.queue.Current(); cur.Track.Library == it.Track.Library {
		p.passWait = p.passPause
		if songsOwn(err) && p.songAlone(it.Track.Library) {
			p.passWait = failPause
		}
	}
	if err := p.loadCurrent(ctx, 0, play); err != nil && !errors.Is(err, errLoading) {
		p.publishFailure(err)
	}
	p.publishQueue()
	p.publishStatus()
	return true
}

// passRefused goes on from a refused current track to one that can play. One
// that was heard in part is done with; another stays to come.
func (p *Player) passRefused(heard bool) bool {
	if !heard {
		return p.queue.PassHeld()
	}
	next, ok := p.queue.Peek()
	return ok && !p.isHeld(next) && p.queue.Advance()
}

// tellPassed says why a library's tracks are passed over, once until one of
// them plays again.
func (p *Player) tellPassed(library string) {
	err := p.refusals[library]
	if err == nil || p.toldHeld[library] {
		return
	}
	p.toldHeld[library] = true
	e := map[string]any{"message": err.Error(), "goesOn": true}
	var coded errorCoder
	if errors.As(err, &coded) {
		e["code"] = coded.ErrorCode()
	}
	if namedLibrary(err) != "" {
		e["library"] = library
	}
	log.Warnf("playback: %v", err)
	p.cfg.Publish(TopicError, e)
}

func (p *Player) streamWorked(it Item) {
	if h, ok := p.cfg.Resolver.(StreamHolder); ok && h.StreamWorked(it.Track.Ref()) {
		delete(p.toldHeld, it.Track.Library)
		delete(p.refusals, it.Track.Library)
	}
}

// pick marks the current item as the user's own choice: it is asked for
// whatever is known of its library, and nothing plays instead if it fails.
func (p *Player) pick() { p.picked = p.queue.currentUID() }

// cancelLoad drops a pending load; its waiter gets nil.
func (p *Player) cancelLoad() {
	if l := p.loading; l != nil {
		p.loading = nil
		l.cancel()
		l.settled.Store(true)
		l.finish(nil)
	}
}

// open plays it on the main mpv from start, replacing what plays there. On
// failure nothing plays, so the queue and mpv agree.
func (p *Player) open(ctx context.Context, it Item, st Stream, start float64, play bool) error {
	head, _ := trimmed(p.opts, st.Silence, false, false)
	from := start
	if from == 0 {
		from = p.pastIntro(it, head)
	}
	// mpv starts a stream it can't seek in from 0 unless told to take it as one
	// it can, when it reads up to the start.
	var opts []string
	forced := p.cut.uid == it.UID && p.cut.unseekable
	if forced {
		opts = append(opts, "force-seekable=yes")
	}
	id, err := p.loadfile(ctx, nil, it, st, "replace", from, opts...)
	if err != nil {
		p.stop(ctx)
		p.haltListen(EndFailed)
		return err
	}
	p.curEntry, p.endedInto = id, 0
	p.forcedEntry = 0
	if forced {
		p.forcedEntry = id
	}
	p.nextEntry, p.nextUID = 0, 0
	p.dropGlide()
	p.gain, p.gainWritten = p.appliedGain(it.Track, st), false
	p.openedAt = time.Now()
	p.active = true
	p.loaded, p.noSeek = false, forced
	p.dropSeek()
	p.placeAt(from, -1)
	p.startAt, p.endAt = head, 0
	p.dur = it.Track.Duration
	p.beginPlay(it.UID, start, from)
	if play {
		p.setProp(ctx, "pause", false)
	}
	p.syncNext(ctx)
	p.publishQueue()
	p.publishStatus()
	return nil
}
