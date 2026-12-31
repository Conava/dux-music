package player

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// FromTop as a start index plays a list from its first track that may play,
// as a Play button does; any other index is a track the user chose.
const FromTop = -1

// choose marks the current item as the track the user asked for by name, which
// plays also while it is blocked.
func (p *Player) choose() {
	p.pick()
	p.chosen = p.queue.currentUID()
}

// BlocksChanged applies what may come up by itself from now on. added is a
// song that was just blocked: if it is the current one, playback moves on.
func (p *Player) BlocksChanged(ctx context.Context, added source.Ref) error {
	return p.doPlay(ctx, func(ctx context.Context) error {
		p.queue.version++
		it, ok := p.queue.Current()
		if !ok || added.ID == "" || it.Track.Ref() != added {
			p.syncNext(ctx)
			p.publishQueue()
			p.publishStatus()
			return nil
		}
		p.chosen = 0
		moved := p.queue.Advance()
		switch {
		case !p.active && p.loading == nil:
			if moved {
				p.pos = 0
			}
		case moved:
			p.turn = turnNext
			return p.loadCurrentOrStop(ctx, p.startPending())
		default:
			p.stop(ctx)
			p.pos = 0
		}
		p.publishQueue()
		p.publishStatus()
		p.markDirty()
		return nil
	})
}
