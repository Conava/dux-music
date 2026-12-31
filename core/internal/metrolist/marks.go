package metrolist

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// maxFailures in a row end the sending: something is wrong for all.
	maxFailures  = 3
	listTimeout  = 5 * time.Minute
	heartTimeout = source.CallTimeout
	// indexBatch is how many items get their index rows at a time.
	indexBatch = 50
)

type mark struct{ kind, id string }

// job is what of an import needs the service.
type job struct {
	imp    *Importer
	target source.Source
	lib    string
	writes library.Writes
	backup *Backup
	tracks map[string]source.Track
	have   map[string]bool // local playlist ids
	// present are this backup's playlists in the app, short those that may
	// lack tracks, pending those still to be added.
	present        []string
	short, pending []listing
	marks          []mark
}

// run stops when the daemon does or the library changes where its writes go.
func (j *job) run() {
	ctx, cancel := context.WithCancel(j.imp.Ctx)
	defer cancel()
	defer context.AfterFunc(j.writes.Context(), cancel)()
	j.playlists(ctx)
	// The context above ends a moment after a change; this says so at once.
	if j.writes.Context().Err() == nil {
		j.imp.Playlists.CompleteNow(ctx, j.present...)
	}
	if unsent := j.heart(ctx); unsent > 0 && j.imp.Ctx.Err() == nil {
		j.imp.Playlists.Publish(playlists.Topic, map[string]any{"type": "likesNotSent", "count": unsent})
	}
}

// playlists adds the account playlists the app doesn't show yet and fills up
// those the backup held only part of.
func (j *job) playlists(ctx context.Context) {
	// An import that ran before this one may have added some since the request.
	list, err := j.imp.Playlists.Store.List(ctx)
	if err != nil {
		log.Warnf("import: list the playlists: %v", err)
		return
	}
	for _, p := range list {
		j.have[p.ID] = true
	}
	account := map[string]bool{}
	if pls, ok := j.target.(source.Playlists); ok && len(j.pending) > 0 {
		call, cancel := context.WithTimeout(ctx, listTimeout)
		listed, err := pls.Playlists(call)
		cancel()
		if err != nil {
			// Better a copy of an account playlist than none of it.
			log.Infof("import: the account's playlists can't be listed: %v", err)
		}
		for _, p := range listed {
			account[p.ID] = true
		}
	}
	added, unavailable, incomplete, fetched := 0, 0, 0, 0
	for _, e := range slices.Concat(j.short, j.pending) {
		if ctx.Err() != nil {
			return
		}
		if account[e.browseID] {
			continue
		}
		had := make([]string, len(e.items))
		for n, t := range e.items {
			had[n] = t.ID
		}
		// One already there is completed only while it is as imported.
		if j.have[e.id] && (!e.short || !j.unedited(ctx, e.id, had)) {
			j.note(e.id)
			continue
		}
		items, complete := e.items, !e.short
		if reader, ok := j.target.(source.PlaylistReader); ok && e.short && fetched < maxFetched {
			fetched++
			if full, ok := j.fetch(ctx, reader, e.browseID); ok {
				complete = true
				if len(full) > len(items) {
					items = full[:min(len(full), playlists.MaxItems)]
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		exists, created := j.have[e.id], false
		err := j.writes.Do(func(context.Context) (err error) {
			if exists {
				_, err = j.imp.Playlists.Store.Replace(ctx, e.id, had, items)
			} else {
				created, err = j.create(ctx, e, items)
			}
			return err
		})
		switch {
		case errors.Is(err, library.ErrLibraryChanged):
			return
		case exists && err != nil:
			log.Warnf("import: complete a playlist: %v", err)
			complete = false
		case exists:
		case err != nil:
			log.Warnf("import: add a playlist: %v", err)
			continue
		case !created:
			unavailable++
			continue
		default:
			added++
		}
		if !complete {
			incomplete++
		}
		j.note(e.id)
		j.imp.Playlists.Publish(playlists.Topic, map[string]any{"type": "changed"})
	}
	if added+unavailable+incomplete > 0 {
		j.imp.Playlists.Publish(playlists.Topic, map[string]any{"type": "importedPlaylists", "added": added,
			"unavailable": unavailable, "incomplete": incomplete})
	}
}

// note adds a playlist of this backup to those present.
func (j *job) note(id string) {
	if !slices.Contains(j.present, id) {
		j.present = append(j.present, id)
	}
}

func (j *job) unedited(ctx context.Context, id string, had []string) bool {
	p, err := j.imp.Playlists.Store.Get(ctx, id)
	return err == nil && slices.EqualFunc(p.Tracks, had, func(t source.Track, id string) bool { return t.ID == id })
}

func (j *job) fetch(ctx context.Context, reader source.PlaylistReader, id string) ([]source.Track, bool) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	p, err := reader.Playlist(ctx, id)
	if err != nil {
		log.Infof("import: read playlist %s: %v", id, err)
		return nil, false
	}
	for n := range p.Tracks {
		p.Tracks[n].Library = j.lib
	}
	return p.Tracks, true
}

// unhearted counts the songs and albums, and the artists, the index has no
// heart for yet.
func (j *job) unhearted(ctx context.Context) (likes, follows int) {
	ids := map[string][]string{}
	for _, m := range j.marks {
		ids[m.kind] = append(ids[m.kind], m.id)
	}
	for kind, list := range ids {
		hearts, err := j.imp.Libraries.Store().FavoriteMarks(ctx, j.lib, kind, list)
		if err != nil {
			log.Warnf("import: read the favorites: %v", err)
		}
		n := 0
		for _, id := range list {
			if !hearts[id] {
				n++
			}
		}
		if kind == source.ItemArtist {
			follows += n
		} else {
			likes += n
		}
	}
	return likes, follows
}

// heart hearts the items the library doesn't have yet, one after the other:
// with favorites synced each one is a write to the account. It returns how
// many couldn't be; importing again continues with those.
func (j *job) heart(ctx context.Context) int {
	has, err := j.favorites(ctx)
	if err != nil {
		log.Warnf("import: read the favorites: %v", err)
		return len(j.marks)
	}
	missing := slices.DeleteFunc(slices.Clone(j.marks), func(m mark) bool { return has[m] })
	var pause time.Duration
	if j.imp.Libraries.SyncFavorites(j.lib) {
		pause = j.imp.Pause
	}
	unsent, inRow, n := 0, 0, 0
	for chunk := range slices.Chunk(missing, indexBatch) {
		defer j.expect(ctx, chunk)()
		if ctx.Err() != nil {
			return unsent + len(missing) - n
		}
		for _, m := range chunk {
			if n > 0 && !wait(ctx, pause) {
				return unsent + len(missing) - n
			}
			err := j.writes.Do(func(context.Context) error {
				call, cancel := context.WithTimeout(ctx, heartTimeout)
				defer cancel()
				return j.imp.Favorite(call, j.lib, m.kind, m.id)
			})
			if errors.Is(err, library.ErrLibraryChanged) {
				return unsent + len(missing) - n
			}
			n++
			if err == nil {
				inRow = 0
				continue
			}
			log.Warnf("import: heart a %s: %v", m.kind, err)
			unsent++
			inRow++
			if errors.Is(err, source.ErrSignInRefused) || errors.Is(err, source.ErrRateLimited) ||
				errors.Is(err, source.ErrNoConnection) || inRow >= maxFailures {
				return unsent + len(missing) - n
			}
		}
	}
	return unsent
}

// wait says whether the pause passed with the job still wanted.
func wait(ctx context.Context, pause time.Duration) bool {
	select {
	case <-time.After(pause):
	case <-ctx.Done():
	}
	return ctx.Err() == nil
}

// expect hands the library what the backup says of items about to be hearted;
// hearting one it has no row for would ask the server for it, each at once.
func (j *job) expect(ctx context.Context, chunk []mark) (forget func()) {
	var rows source.SearchResult
	var thin []string
	for _, m := range chunk {
		switch m.kind {
		case source.ItemTrack:
			t := j.tracks[m.id]
			if t.ArtistID == "" || t.Duration == 0 {
				thin = append(thin, m.id)
			}
			rows.Tracks = append(rows.Tracks, t)
		case source.ItemAlbum:
			rows.Albums = append(rows.Albums, j.album(ctx, m.id))
		case source.ItemArtist:
			rows.Artists = append(rows.Artists, j.artist(m.id))
		}
	}
	if batch, ok := j.target.(source.TrackBatch); ok && len(thin) > 0 {
		full, err := batch.TracksByID(ctx, thin)
		if err != nil {
			log.Infof("import: describe liked tracks: %v", err)
		}
		for _, f := range full {
			for n, t := range rows.Tracks {
				if t.ID == f.ID {
					rows.Tracks[n] = playlists.Completed(t, f)
				}
			}
		}
	}
	return j.imp.Libraries.Expect(j.lib, rows)
}

// album is a liked album with its tracks, read from the service since the
// backup has only some of them; what the backup says if that fails.
func (j *job) album(ctx context.Context, id string) source.Album {
	out := source.Album{Library: j.lib, ID: id}
	for _, m := range j.backup.Albums {
		if m.ID == id {
			out.Name, out.Year = m.Name, m.Year
			if links, ok := j.target.(source.Links); ok {
				out.CoverID, _ = links.LinkedCover(m.Picture)
			}
		}
	}
	catalog, ok := j.target.(source.OnlineCatalog)
	if _, err := j.imp.Libraries.Store().Album(ctx, j.lib, id); err == nil || !ok || !wait(ctx, j.imp.Pause) {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, source.CallTimeout)
	defer cancel()
	full, err := catalog.CatalogAlbum(ctx, id)
	if err != nil {
		log.Infof("import: read album %s: %v", id, err)
		return out
	}
	full.Library, full.ID = j.lib, id
	for n := range full.Tracks {
		full.Tracks[n].Library = j.lib
	}
	return full
}

func (j *job) artist(id string) source.Artist {
	out := source.Artist{Library: j.lib, ID: id}
	for _, m := range j.backup.Artists {
		if m.ID == id {
			out.Name = m.Name
			if links, ok := j.target.(source.Links); ok {
				out.CoverID, _ = links.LinkedCover(m.Picture)
			}
		}
	}
	return out
}

// favorites are the library's, from the index where it is synced.
func (j *job) favorites(ctx context.Context) (map[mark]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	var res source.SearchResult
	var err error
	if store := j.imp.Libraries.Store(); store.Synced(ctx, j.lib) {
		res, err = store.Favorites(ctx, j.lib)
	} else {
		var f source.Favorites
		if f, err = j.imp.Libraries.FavoritesFor(j.lib); err == nil {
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
