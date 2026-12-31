package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"path/filepath"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// How long a streamed track may get nothing before it is asked for again on a
// new connection, and then before its server counts as unreachable. Variables
// so tests can shorten them.
var (
	stallAfter = 8 * time.Second
	stallEvery = time.Second
)

// CodeNotResponding is the code of a TopicError for a server that stopped
// sending a track.
const CodeNotResponding = "notResponding"

// stallWatch is how far the playing stream has come.
type stallWatch struct {
	tick <-chan time.Time
	uid  uint64
	pos  float64
	// bytes is how much of the stream the backend held at the last look.
	bytes float64
	since time.Time
	// retried says the track was asked for again and nothing came since.
	retried bool
	// told are the libraries reported until one of their streams moves on.
	told map[string]bool
}

// remoteStream says the stream comes over the network.
func remoteStream(url string) bool {
	return strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")
}

// streaming is the current item while it should be getting bytes from a server.
func (p *Player) streaming() (Item, bool) {
	it, ok := p.queue.Current()
	st, known := p.streams[it.UID]
	return it, ok && known && p.active && p.remote == nil && !p.paused && remoteStream(st.URL)
}

func (p *Player) armStall() {
	if _, ok := p.streaming(); !ok {
		p.stall.tick, p.stall.since = nil, time.Time{}
	} else if p.stall.tick == nil {
		p.stall.tick = time.After(stallEvery)
	}
}

func (p *Player) checkStall(ctx context.Context) {
	it, ok := p.streaming()
	if !ok {
		return
	}
	w := &p.stall
	// A track loaded again for the same entry keeps what was tried.
	if it.UID != w.uid {
		w.uid, w.pos, w.bytes, w.since, w.retried = it.UID, p.pos, 0, time.Now(), false
		return
	}
	if moved := math.Abs(p.pos-w.pos) > 0.01; moved || w.since.IsZero() {
		if moved {
			w.retried = false
			delete(w.told, it.Track.Library)
		}
		w.pos, w.since = p.pos, time.Now()
		return
	}
	// A slow start fills the cache long before it plays. It doesn't count as
	// moving on, or a server that sends a little each time would never be told.
	if n := p.received(ctx); n > 0 && n != w.bytes {
		w.bytes, w.since = n, time.Now()
		return
	}
	if time.Since(w.since) < stallAfter {
		return
	}
	w.since = time.Now()
	if !w.retried {
		w.retried = true
		log.Warnf("playback: nothing arrives of %q, asking for it again", it.Track.Title)
		p.reopen(ctx)
		return
	}
	p.giveUpOn(ctx, it)
}

// received is how many bytes of the playing stream the backend holds. mpv can't
// tell before it has opened the file, which takes long with a huge cover in it,
// and its cache stands still while it reads up to the rest of a stream it can't
// seek in, so then it is what came in over its connections.
func (p *Player) received(ctx context.Context) float64 {
	var state struct {
		Total float64 `json:"total-bytes"`
	}
	data, err := p.cmd(ctx, "get_property", "demuxer-cache-state")
	if err != nil || p.curEntry == p.forcedEntry {
		if p.proc == nil || p.proc.builtin {
			return 0
		}
		return float64(p.arrived(p.proc.pid))
	}
	_ = json.Unmarshal(data, &state)
	return state.Total
}

// reopen loads the current track again at its position, on a new connection.
func (p *Player) reopen(ctx context.Context) {
	it, ok := p.queue.Current()
	if !ok {
		return
	}
	delete(p.streams, it.UID)
	p.pick()
	if err := p.reloadCurrent(ctx, p.pos, !p.halted()); err != nil && !errors.Is(err, errLoading) {
		p.publishFailure(err)
	}
}

// giveUpOn treats the track's server as unreachable: the queue goes on with
// another library, or stops.
func (p *Player) giveUpOn(ctx context.Context, it Item) {
	ref := it.Track.Ref()
	err := fmt.Errorf("%w: the server stopped sending %q", source.ErrNoConnection, it.Track.Title)
	log.Warnf("playback: %v", err)
	if !p.stall.told[ref.Library] {
		p.stall.told[ref.Library] = true
		p.cfg.Publish(TopicError, map[string]string{"message": err.Error(), "code": CodeNotResponding, "library": ref.Library})
	}
	if h, ok := p.cfg.Resolver.(StreamHolder); ok {
		h.StreamFailed(ref, err)
	}
	p.check(ref)
	p.turn = turnFailed
	p.endListen(EndFailed)
	at := p.pos
	next, ok := p.queue.Peek()
	if ok && next.Track.Library != ref.Library && !p.stopsAtEnd() && p.passRefused(true) {
		if err := p.loadCurrent(ctx, 0, !p.halted()); err != nil && !errors.Is(err, errLoading) {
			p.publishFailure(err)
		}
		p.publishQueue()
		p.publishStatus()
		return
	}
	p.stop(ctx)
	p.pos = at
	p.publishStatus()
}

// Reconnect follows a change of network: mpv holds its own connections to the
// server, which may be dead now. moved says the way out changed, gone which
// addresses went. The built-in player's connections are closed by their owner.
func (p *Player) Reconnect(ctx context.Context, moved bool, gone func(netip.Addr) bool) error {
	return p.do(ctx, func(ctx context.Context) error {
		if p.remote != nil || p.proc == nil || p.proc.builtin || !p.active {
			return nil
		}
		if !moved && !p.holds(p.proc.pid, gone) {
			return nil
		}
		cur, ok := p.queue.Current()
		if st, known := p.streams[cur.UID]; ok && known && remoteStream(st.URL) {
			log.Infof("playback: the network changed, loading %q again", cur.Track.Title)
			p.reopen(ctx)
			return nil
		}
		// A local file plays on; the stream lined up after it may be dead.
		next, more := p.queue.Peek()
		if st, known := p.streams[next.UID]; more && next.UID != cur.UID && known && !filepath.IsAbs(st.URL) {
			p.lineUpAgain(ctx, next, false)
		}
		return nil
	})
}
