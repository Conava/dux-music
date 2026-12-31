package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Stream implements player.Resolver. An entry whose song another library has
// too may play from that copy; one that can't be opened falls back to the
// entry's own.
func (m *Manager) Stream(ctx context.Context, ref source.Ref) (player.Stream, error) {
	// While the song's own library can't play, the next copy is tried after a
	// failed one.
	var tried []source.Ref
	for c, ok := m.substitute(ctx, ref); ok; c, ok = m.substitute(ctx, ref, tried...) {
		st, err := m.streamOf(ctx, c.Ref())
		if err == nil && openable(st) && (!source.IsForReceiver(ctx) || source.ReceiverGets(st.URL)) {
			st.Copy = &c
			return st, nil
		}
		if ctx.Err() != nil {
			return player.Stream{}, ctx.Err()
		}
		tried = append(tried, c.Ref())
		// Anything else, like a rate limit or no connection, may pass.
		if err == nil && !openable(st) || errors.Is(err, source.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			m.CopyFailed(c.Ref())
		} else if errors.Is(err, source.ErrNoConnection) || source.ConnectionRefused(err) {
			m.CopyBroke(c.Ref())
		}
		if m.ownPlays(ctx, ref) {
			break
		}
	}
	st, err := m.streamOf(ctx, ref)
	if err != nil && len(tried) > 0 && !m.ownPlays(ctx, ref) {
		return st, fmt.Errorf("%w (%w)", player.ErrNoCopy, err)
	}
	return st, err
}

// streamOf is one library's stream of its own track. A cached or prefetched
// copy wins over the server. A server track without a gain comes with an
// estimate, as long as a measurement can follow.
func (m *Manager) streamOf(ctx context.Context, ref source.Ref) (player.Stream, error) {
	st, err := m.stream(ctx, ref)
	off := m.offline.Load()
	if err != nil || st.GainDB != nil || off == nil || !m.Server(ref.Library) {
		return st, err
	}
	if gain, ok := (*off).ProbedGain(ctx, ref); ok {
		st.GainDB = &gain
	} else if m.env.Meter.Available() {
		gain = (*off).TypicalGain(ctx, ref.Library)
		st.GuessDB = &gain
	}
	return st, nil
}

func (m *Manager) stream(ctx context.Context, ref source.Ref) (player.Stream, error) {
	if off := m.offline.Load(); off != nil {
		if st, ok := (*off).Cached(ctx, ref); ok {
			return st, nil
		}
		if st, ok := (*off).Buffered(ctx, ref); ok {
			return st, nil
		}
	}
	m.await(ctx, ref.Library)
	src, err := m.get(ref.Library)
	if err != nil {
		return player.Stream{}, err
	}
	var url string
	if ps, ok := src.(source.PlayableStream); ok && m.playableList() != nil {
		url, err = ps.StreamURLFor(ctx, ref.ID, m.playableList())
	} else {
		url, err = src.StreamURL(ctx, ref.ID)
	}
	if err != nil {
		return player.Stream{}, err
	}
	m.mu.Lock()
	delete(m.noticed, ref.Library)
	m.mu.Unlock()
	st := player.Stream{URL: url}
	if l, ok := src.(source.Loudness); ok {
		if gain, ok := l.LoudnessGain(ctx, ref.ID); ok {
			st.GainDB = &gain
		}
		st.Silence = l.Silence(ctx, ref.ID)
	}
	return st, nil
}

// StreamsDue implements player.DueTeller: each library hears of its own
// tracks, and of none once they are over.
func (m *Manager) StreamsDue(refs []source.Ref) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, src := range m.sources {
		d, ok := src.(source.DueStreams)
		if !ok {
			continue
		}
		var ids []string
		for _, ref := range refs {
			if ref.Library == id {
				ids = append(ids, ref.ID)
			}
		}
		d.StreamsDue(ids)
	}
}

// StreamFailure implements player.FailureTeller.
func (m *Manager) StreamFailure(ref source.Ref) error {
	src, err := m.get(ref.Library)
	if err != nil {
		return nil
	}
	if f, ok := src.(source.FailedStreams); ok {
		return f.StreamFailure(ref.ID)
	}
	return nil
}

// Gated says whether a library's service can refuse streams for a while, so
// that downloads from it are to be spaced out.
func (m *Manager) Gated(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.sources[id].(source.StreamGate)
	return ok
}

// Pacer spaces out all downloads from a library, whoever makes them.
func (m *Manager) Pacer(id string) *holdoff.Pacer {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pacers[id]
	if p == nil {
		p = &holdoff.Pacer{}
		m.pacers[id] = p
	}
	return p
}

// Turn runs ask in its turn among the downloads of a library that can refuse
// them, and starts the pause every after it. Other libraries need no turn.
func (m *Manager) Turn(ctx context.Context, id string, every time.Duration, ask func() error) error {
	if !m.Gated(id) {
		return ask()
	}
	p := m.Pacer(id)
	if err := p.Wait(ctx, every); err != nil {
		return err
	}
	err := ask()
	p.Done(every)
	return err
}

// StreamsWait is how long downloads from a library have to wait; see
// source.StreamGate.
func (m *Manager) StreamsWait(id string) time.Duration {
	m.mu.RLock()
	src := m.sources[id]
	m.mu.RUnlock()
	if g, ok := src.(source.StreamGate); ok {
		return g.StreamsWait()
	}
	return 0
}

// Probe implements player.Prober for server tracks.
func (m *Manager) Probe(ctx context.Context, ref source.Ref, done func(gain float64)) {
	off := m.offline.Load()
	if off == nil {
		return
	}
	// A local library measures its own files, from the whole file, and a
	// server source may already know the gain.
	if !m.Server(ref.Library) {
		return
	}
	src, err := m.Get(ref.Library)
	if err != nil {
		return
	}
	if l, ok := src.(source.Loudness); ok {
		if _, known := l.LoudnessGain(ctx, ref.ID); known {
			return
		}
	}
	m.work.Go(func() {
		gain, err := (*off).Probe(ctx, ref)
		if err != nil {
			log.Debugf("loudness probe: %v", err)
			return
		}
		done(gain)
	})
}

// streamHold is a library whose service refused a stream that was due. It ends
// with the refusal, which another network can bring about early, or at until
// where the service has no gate to ask.
type streamHold struct {
	gated bool
	until time.Time
	// looked is when the gate was last asked: the queue asks all the time.
	looked time.Time
}

const (
	// holdFor is how long a library is held that can't say it itself.
	holdFor = time.Minute
	// gateEvery is how often the gate of a held library is asked at most.
	gateEvery = time.Second
)

// StreamFailed implements player.StreamHolder.
func (m *Manager) StreamFailed(ref source.Ref, err error) bool {
	wait, isHeld := source.HeldFor(err)
	refused := source.ConnectionRefused(err)
	switch {
	case !refused && !isHeld && !errors.Is(err, source.ErrRateLimited) && !errors.Is(err, source.ErrNoConnection) &&
		!errors.Is(err, source.ErrNoMusic):
		return false
	}
	now := time.Now()
	h := &streamHold{until: now.Add(max(wait, holdFor)), looked: now}
	h.gated = refused && m.StreamsWait(ref.Library) > 0
	m.mu.Lock()
	m.held[ref.Library] = h
	m.mu.Unlock()
	m.changes.Add(1)
	return true
}

// StreamWorked implements player.StreamHolder. A copy on this device says
// nothing about the service.
func (m *Manager) StreamWorked(ref source.Ref) bool {
	if m.hasCopy(ref) {
		return false
	}
	m.endHold(ref.Library, nil)
	return true
}

// endHold lets a library go, if h still is its hold or whatever it is when h is
// nil.
func (m *Manager) endHold(id string, h *streamHold) {
	m.mu.Lock()
	cur := m.held[id]
	ends := cur != nil && (h == nil || cur == h)
	if ends {
		delete(m.held, id)
	}
	m.mu.Unlock()
	if ends {
		m.changes.Add(1)
	}
}

// CanAsk implements player.StreamHolder. Only a service with a gate says by a
// lookup whether it serves again; others name an address without being reached.
func (m *Manager) CanAsk(ref source.Ref) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	h := m.held[ref.Library]
	return h != nil && h.gated
}

// Held implements player.StreamHolder.
func (m *Manager) Held(ref source.Ref) bool { return m.holds(ref.Library) && !m.hasCopy(ref) }

// holds says whether a library is held, and ends a hold that is over.
func (m *Manager) holds(id string) bool {
	m.mu.Lock()
	h := m.held[id]
	if h == nil {
		m.mu.Unlock()
		return false
	}
	now := time.Now()
	ask := h.gated && now.Sub(h.looked) >= m.gateEvery
	if ask {
		h.looked = now
	}
	over := !h.gated && !now.Before(h.until)
	m.mu.Unlock()
	if ask {
		over = m.StreamsWait(id) <= 0
	}
	if over {
		m.endHold(id, h)
	}
	return !over
}

// Stamp implements player.StreamHolder.
func (m *Manager) Stamp() uint64 {
	m.mu.RLock()
	ids := slices.Collect(maps.Keys(m.held))
	m.mu.RUnlock()
	for _, id := range ids {
		m.holds(id)
	}
	n := m.changes.Load()
	if off := m.offline.Load(); off != nil {
		n += (*off).Changes() // both only grow
	}
	return n
}

// MusicVideo says whether the track is a music video, as far as its library
// knows.
func (m *Manager) MusicVideo(ctx context.Context, t source.Track) bool {
	src, err := m.Get(t.Library)
	if err != nil {
		return false
	}
	v, ok := src.(source.MusicVideos)
	if !ok {
		return false
	}
	if t.Video || v.MusicVideo(t.ID) {
		return true
	}
	row, err := m.store.Track(ctx, t.Library, t.ID)
	return err == nil && row.Video
}
