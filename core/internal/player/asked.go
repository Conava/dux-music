package player

import (
	"context"
	"errors"
	"fmt"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// StreamAsker is optional on a Resolver: a server that sent no stream may say
// why.
type StreamAsker interface {
	// Asks says that WhyNoStream can tell something about ref. It must not
	// block.
	Asks(ref source.Ref) bool
	// WhyNoStream asks ref's server once, within a time of its own; nil when
	// it has nothing to say.
	WhyNoStream(ctx context.Context, ref source.Ref) error
}

// ofLibrary is a failure the UI names the library of.
type ofLibrary struct {
	error
	library string
}

func (e ofLibrary) Unwrap() error { return e.error }

// namedLibrary is the library err names, "" without one.
func namedLibrary(err error) string {
	var e ofLibrary
	errors.As(err, &e)
	return e.library
}

// askWhy has the server say why its stream never loaded, before the failure is
// dealt with: the answer decides whether the library is held. Playback stays
// loading meanwhile. False when there is nobody to ask.
func (p *Player) askWhy(it Item, fileError string) bool {
	a, ok := p.cfg.Resolver.(StreamAsker)
	st := p.streams[it.UID]
	if !ok || p.loaded || p.remote != nil || st.Copy != nil || !remoteStream(st.URL) || !a.Asks(it.Track.Ref()) {
		return false
	}
	p.turn = turnFailed
	p.endListen(EndFailed)
	// Right away: a server that is down has to be found while the question
	// waits, which a Next or another pick calls off.
	p.check(it.Track.Ref())
	start, play := p.pos, !p.halted()
	ctx, cancel := context.WithCancel(p.runCtx)
	p.stop(ctx)
	l := &load{uid: it.UID, start: start, play: play, goesOn: true, done: make(chan error, 1), cancel: cancel}
	p.loading = l
	go func() {
		defer cancel()
		err := a.WhyNoStream(ctx, it.Track.Ref())
		_ = p.do(p.runCtx, func(ctx context.Context) error {
			switch {
			case p.loading != l:
			case err == nil:
				p.loading = nil
				p.trackFailed(it, st.URL, fileError)
				l.finish(nil)
			default:
				err = fmt.Errorf("couldn't play %q: %w", it.Track.Title, ofLibrary{err, it.Track.Library})
				p.finishLoad(ctx, l, it, Stream{}, err)
			}
			return nil
		})
	}()
	p.publishStatus()
	return true
}
