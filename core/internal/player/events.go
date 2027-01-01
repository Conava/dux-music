package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/player/engine"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func (p *Player) handle(m message) {
	switch m.Event {
	case "property-change":
		// The value is already known, but trySetProp leaves the status to the event.
		if m.Name == "pause" && (p.remote != nil || p.proc != nil && p.proc.conn.outdated(m)) {
			p.publishStatus()
			return
		}
		p.onProperty(m.Name, m.Data)
	case "start-file":
		p.onStartFile(m.EntryID)
	case "end-file":
		p.onEndFile(m)
	case engine.OutputError:
		msg := "audio output failed: " + m.FileError
		log.Warnf("playback: %s", msg)
		p.cfg.Publish(TopicError, map[string]string{"message": msg, "code": CodeNoOutput})
	case "file-loaded":
		// The backend can move on to the lined-up track before a stop reaches
		// it. That track's position must not replace the one the stop kept.
		if !p.active {
			return
		}
		p.loaded, p.cueing = true, false
		p.endGlide(context.Background())
		p.applyEnd(context.Background())
		if p.pendingSeek >= 0 {
			if err := p.sendSeek(context.Background()); err != nil {
				log.Warnf("%s seek: %v", p.backendName(), err)
			}
		}
		p.publishStatus()
		p.checkLoaded(context.Background(), p.builtin())
		p.watchLoaded()
	case "seek":
		// mpv also sends one for seeks of its own, such as looping a file.
		if p.loaded && p.sentSeek >= 0 {
			p.seekLanded()
		}
		p.publishStatus()
		p.watchLoaded()
	case "log-message":
		if m.Prefix == dumpLog {
			return
		}
		log.Warnf("mpv %s: %s", m.Prefix, logtext.Clean(m.Text))
	}
}

func (p *Player) onProperty(name string, data json.RawMessage) {
	switch name {
	case "pause":
		was := p.paused
		_ = json.Unmarshal(data, &p.paused)
		// the position stood still while paused
		p.timePos = posStamp{}
		p.publishStatus()
		if p.loaded && was != p.paused {
			p.publishPosition()
		}
		// see trySetProp
		p.lastPos = -1
	case "time-pos":
		var pos float64
		// Until a pending seek lands, mpv reports where it was before, which
		// would overwrite the position the user asked for. Before the new
		// file is loaded, a time-pos is still the old track's.
		if json.Unmarshal(data, &pos) != nil || !p.loaded {
			return
		}
		if p.pendingSeek >= 0 {
			if p.sentSeek >= 0 && time.Since(p.sentAt) < seekLost {
				return
			}
			// A seek that got lost is likely followed by more, so the
			// position counts again without sending the waiting one.
			log.Warnf("%s didn't report the seek to %.1f s", p.backendName(), p.sentSeek)
			p.dropSeek()
		}
		p.pos = pos
		if pos > p.cut.at+1 {
			p.cut = cutOff{}
		}
		p.timePos = posStamp{pos: pos, at: time.Now()}
		p.countPlay(pos)
		p.skipOfftopic(context.Background())
		if p.pendingSeek >= 0 {
			return
		}
		if math.Abs(pos-p.lastPos) >= 1 {
			p.publishPosition()
		}
		if math.Abs(pos-p.savedPos) >= positionSaveEvery {
			p.markDirty()
		}
		p.lastCall()
		p.crossfade()
	case "duration":
		var d float64
		if json.Unmarshal(data, &d) == nil {
			p.dur = d
			p.publishStatus()
		}
	case "volume":
		if p.systemTarget() {
			return
		}
		_ = json.Unmarshal(data, &p.volume)
		p.publishStatus()
	case "audio-device-list":
		p.deviceList = data
		p.cfg.Publish(TopicAudioDevices, data)
	case "demuxer-cache-idle":
		var idle bool
		if json.Unmarshal(data, &idle) == nil && idle && p.loaded {
			p.checkLoaded(context.Background(), true)
		}
	case "seekable":
		var v bool
		if json.Unmarshal(data, &v) == nil && p.loaded {
			p.noSeek = !v || p.curEntry == p.forcedEntry
			// mpv drops a seek in a stream it can't seek, with no seek event.
			if p.noSeek {
				p.dropSeek()
			}
			p.publishStatus()
		}
	}
}

// A start-file for the prefetched entry is mpv moving on by itself: the
// gapless transition. Advance the queue and line up the next track.
func (p *Player) onStartFile(entry int64) {
	p.endedInto = 0
	// Loads get rising ids, so a later one that isn't lined up was taken back
	// out too late: mpv had already moved into it. Without a current entry a
	// cast has taken over.
	if p.curEntry != 0 && entry > p.curEntry && entry != p.nextEntry {
		if p.active {
			p.enterDropped(context.Background())
		} else if _, err := p.cmd(context.Background(), "stop"); err != nil {
			log.Warnf("mpv stop: %v", err)
		}
		return
	}
	if entry == 0 || entry != p.nextEntry {
		return
	}
	p.stopFade()
	p.goOn = false
	p.queue.advanceTo(p.nextUID)
	p.curEntry = entry
	p.forcedEntry = 0
	p.dropGlide()
	// mpv is on the new file before this event is read, so a change made for
	// the old one may have landed on it.
	rewrite := p.gainWritten
	p.gain, p.gainWritten = p.nextGain, false
	p.openedAt = time.Now()
	if rewrite {
		p.writeGain(context.Background(), p.gain)
	}
	start := p.nextStart
	p.nextEntry, p.nextUID = 0, 0
	// -1: the new track's first time-pos is reported at once.
	p.placeAt(start, -1)
	p.startAt, p.endAt = start, 0
	p.turn = turnPlayed
	p.beginPlay(p.queue.currentUID(), 0, start)
	if it, ok := p.queue.Current(); ok {
		p.tellDue(it)
		// mpv sends no duration change when both tracks are equally long.
		p.dur = it.Track.Duration
	}
	p.loaded, p.noSeek = false, false
	p.dropSeek()
	ctx := context.Background()
	if _, err := p.cmd(ctx, "playlist-clear"); err != nil {
		log.Warnf("mpv playlist-clear: %v", err)
	}
	p.syncNext(ctx)
	p.publishQueue()
	p.publishStatus()
}

// enterDropped follows mpv into a next entry the queue removed or moved after
// the current file ended: the queue moves on to what it now says is next.
func (p *Player) enterDropped(ctx context.Context) {
	_, more := p.queue.Peek()
	if more && !p.stopsAtEnd() && p.queue.Advance() {
		if err := p.loadCurrent(ctx, 0, false); err != nil && !errors.Is(err, errLoading) {
			p.publishFailure(err)
		}
		p.publishQueue()
		p.publishStatus()
		return
	}
	p.stop(ctx)
	p.pos = 0
	p.ended = !more
	switch {
	case p.stopsAtEnd():
		p.finishAtStop()
	case !more:
		p.ranOut()
	}
	p.publishStatus()
}

// finishAtStop ends a stop rule that fired: the next track is lined up, which
// resume then plays, and the rule clears. With repeat one the track stays.
func (p *Player) finishAtStop() {
	if p.queue.Repeat() == RepeatOne {
		p.ended = false
	} else {
		p.queue.Advance()
	}
	p.setSleep(Sleep{Mode: SleepOff})
	if p.proc != nil {
		p.applyRepeat(context.Background())
	}
	p.publishQueue()
}

// noSound is why a track that ends as it begins failed.
const noSound = "there is no sound in it"

func (p *Player) onEndFile(m message) {
	if m.EntryID != p.curEntry {
		return
	}
	if p.cueing && m.Reason == "error" {
		log.Warnf("load the paused track %q: %s", p.currentTitle(), m.FileError)
		p.endListen(EndFailed)
		p.stop(context.Background())
		p.publishStatus()
		return
	}
	it, cur := p.queue.Current()
	if st := p.streams[it.UID]; cur && st.Copy != nil && (m.Reason == "error" || m.Reason == "eof" && p.cutShort(it, st)) {
		undecodable := m.FileError == "unrecognized file format" || m.FileError == engine.NeedsMPV
		p.leaveCopy(context.Background(), it, st, undecodable)
		return
	}
	// A forced start that found nothing left to play is the song's end.
	if m.Reason == "error" && m.FileError == "no audio or video data played" && m.EntryID == p.forcedEntry {
		m.Reason = "eof"
	}
	if cur && p.askForRest(it, m.Reason) {
		return
	}
	if cur && m.Reason == "error" && p.askWhy(it, m.FileError) {
		return
	}
	reason := m.Reason
	if reason == "eof" && p.endedAtOnce() {
		reason, m.FileError = "error", noSound
	}
	switch reason {
	case "error":
		p.trackFailed(it, p.streams[it.UID].URL, m.FileError)
	case "eof":
		if p.xf != nil && p.xf.in != nil {
			// Ended before a position update reached the fade's start.
			p.startFade()
			return
		}
		p.turn = turnPlayed
		p.endListen(EndPlayed)
		p.moveOn(func() {})
	}
}

// trackFailed deals with the current track, whose stream at url the backend
// couldn't play.
func (p *Player) trackFailed(it Item, url, fileError string) {
	_, cur := p.queue.Current()
	p.turn = turnFailed
	p.endListen(EndFailed)
	server := ""
	if remoteStream(url) && (!p.streamOwn(it, fileError) || !p.songAlone(it.Track.Library)) {
		server = it.Track.Library
	}
	p.fail(server)
	why, code := p.whyFailed(it, fileError)
	if cur && code != CodeNeedsMPV {
		p.check(it.Track.Ref())
	}
	// The backend goes on by itself with what is lined up, which may be this
	// entry again.
	if p.nextEntry != 0 && (p.failing() || p.queue.failed[p.nextUID]) {
		p.dropNext(context.Background())
	}
	p.moveOn(func() {
		if p.ended && !p.goOn && code == CodeTrackFailed {
			code = "" // nothing is skipped, playback stops
		}
		p.tellFailure(fmt.Sprintf("couldn't play %q: %s", it.Track.Title, why), code, "")
	})
}

// moveOn follows a track that is over: the backend goes on with what is lined
// up, or the next one is loaded. tell says why it is over, once it is known
// what follows.
func (p *Player) moveOn(tell func()) {
	if p.nextEntry != 0 {
		p.endedInto = p.nextEntry
		tell()
		return
	}
	p.active = false
	p.placeAt(0, 0)
	_, more := p.queue.Peek()
	p.ended = !more
	if !more && !p.stopsAtEnd() {
		p.ranOut()
	}
	tell()
	if p.stopsAtEnd() {
		p.finishAtStop()
	} else if more && p.queue.Advance() {
		p.goOn = false
		// The next track never lined up: it was still resolving, or failed.
		p.pauseAfterFailures()
		if err := p.loadCurrent(context.Background(), 0, !p.halted()); err != nil && !errors.Is(err, errLoading) {
			p.publishFailure(err)
		}
		p.publishQueue()
	}
	p.publishStatus()
}

// whyFailed words the backend's error for the entry and gives the code the UI
// tells it by.
func (p *Player) whyFailed(it Item, fileError string) (why, code string) {
	if fileError == engine.NeedsMPV {
		return "its format requires mpv", CodeNeedsMPV
	}
	why, code = fileError, CodeTrackFailed
	t, ok := p.cfg.Resolver.(FailureTeller)
	if !ok {
		return why, code
	}
	err := t.StreamFailure(it.Track.Ref())
	switch {
	case err == nil:
		return why, code
	// The UI words these two itself; others keep the generic skip.
	case errors.Is(err, source.ErrNoConnection):
		code = source.ErrNoConnection.Code
	case errors.Is(err, source.ErrTimedOut):
		code = source.ErrTimedOut.Code
	}
	return err.Error(), code
}

// sounded is the first second heard of a track.
func (p *Player) sounded() {
	p.fails.quick, p.fails.since = 0, time.Time{}
	p.more.fails, p.more.err = 0, nil
	if p.fails.n == 0 && len(p.queue.failed) == 0 {
		return
	}
	p.forgetFailures()
	p.syncNext(context.Background())
	p.maybeFeed()
}

// recheck follows a change in what can play: a current track that can't
// any more is passed over, and the prefetched one is lined up again.
func (p *Player) recheck(ctx context.Context) error {
	if p.waiting() {
		p.syncNext(ctx)
		if p.waiting() && !p.feeding && p.more.at.IsZero() {
			p.ranOut()
		}
		p.publishQueue()
		p.publishStatus()
		return nil
	}
	if !p.active {
		return nil
	}
	if it, ok := p.queue.Current(); ok && p.queue.skip != nil && p.queue.skip(it) {
		p.turn = turnFailed
		if err := p.loadCurrent(ctx, 0, false); err != nil && !errors.Is(err, errLoading) {
			p.endListen(EndFailed)
			p.stop(ctx)
			p.publishFailure(err)
			p.publishStatus()
		}
		return nil
	}
	p.syncNext(ctx)
	return nil
}

func (p *Player) currentTitle() string {
	it, ok := p.queue.Current()
	if !ok {
		return ""
	}
	return it.Track.Title
}
