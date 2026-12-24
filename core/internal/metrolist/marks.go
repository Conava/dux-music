package metrolist

import (
	"context"
	"errors"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
)

const (
	// maxFailures in a row end the sending: something is wrong for all.
	maxFailures  = 3
	listTimeout  = 5 * time.Minute
	heartTimeout = source.CallTimeout
)

type mark struct{ kind, id string }

// send hearts the items the library doesn't have yet, in the background and
// one after the other: with favorites synced each one is a write to the
// account. A later import takes over from an earlier one still sending.
func (i *Importer) send(lib string, marks []mark) {
	if len(marks) == 0 {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.stop != nil {
		i.stop()
	}
	ctx, stop := context.WithCancel(i.Ctx)
	before, done := i.sending, make(chan struct{})
	i.stop, i.sending = stop, done
	go func() {
		defer close(done)
		defer stop()
		if before != nil {
			<-before
		}
		if unsent := i.sendMarks(ctx, lib, marks); unsent > 0 && ctx.Err() == nil {
			i.Playlists.Publish(playlists.Topic, map[string]any{"type": "likesNotSent", "count": unsent})
		}
	}()
}

// Wait returns once the likes of earlier imports have been sent or given up.
func (i *Importer) Wait() {
	i.mu.Lock()
	done := i.sending
	i.mu.Unlock()
	if done != nil {
		<-done
	}
}

// sendMarks returns how many couldn't be sent. Only missing ones are, so
// importing again continues where this stopped.
func (i *Importer) sendMarks(ctx context.Context, lib string, marks []mark) int {
	has, err := i.favorites(ctx, lib)
	if err != nil {
		log.Warnf("import: read the favorites: %v", err)
		return len(marks)
	}
	var missing []mark
	for _, m := range marks {
		if !has[m] {
			missing = append(missing, m)
		}
	}
	var pause time.Duration
	if i.Libraries.SyncFavorites(lib) {
		pause = i.Pause
	}
	unsent, inRow := 0, 0
	for n, m := range missing {
		if n > 0 {
			select {
			case <-time.After(pause):
			case <-ctx.Done():
				return unsent + len(missing) - n
			}
		}
		call, cancel := context.WithTimeout(ctx, heartTimeout)
		err := i.Favorite(call, lib, m.kind, m.id)
		cancel()
		if err == nil {
			inRow = 0
			continue
		}
		log.Warnf("import: heart a %s: %v", m.kind, err)
		unsent++
		inRow++
		if errors.Is(err, source.ErrSignInRefused) || errors.Is(err, source.ErrRateLimited) ||
			errors.Is(err, source.ErrNoConnection) || inRow >= maxFailures {
			return unsent + len(missing) - n - 1
		}
	}
	return unsent
}

// favorites are the library's, from the index where it is synced.
func (i *Importer) favorites(ctx context.Context, lib string) (map[mark]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	var res source.SearchResult
	var err error
	if store := i.Libraries.Store(); store.Synced(ctx, lib) {
		res, err = store.Favorites(ctx, lib)
	} else {
		var f source.Favorites
		if f, err = i.Libraries.FavoritesFor(lib); err == nil {
			res, err = f.Favorites(ctx)
		}
	}
	if err != nil {
		return nil, err
	}
	out := map[mark]bool{}
	for _, t := range res.Tracks {
		out[mark{source.ItemTrack, t.ID}] = true
	}
	for _, a := range res.Albums {
		out[mark{source.ItemAlbum, a.ID}] = true
	}
	for _, a := range res.Artists {
		out[mark{source.ItemArtist, a.ID}] = true
	}
	return out, nil
}
