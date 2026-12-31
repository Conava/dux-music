package metrolist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// maxFetched bounds the account playlists an import reads from the
	// service, fetchTimeout each of them.
	maxFetched   = 50
	fetchTimeout = time.Minute
)

var errRunning = source.CodeError{Code: "importRunning", Message: "an import is still running"}

// Importer adds a backup to the app.
type Importer struct {
	Libraries *library.Manager
	Playlists *playlists.Service
	// History takes the listens and marks; importing one twice adds it once.
	History func(ctx context.Context, listens []history.Imported, marks []history.ImportedMark) (added int, err error)
	// Favorite hearts an item, as marks.setFavorite does.
	Favorite func(ctx context.Context, library, kind, id string) error
	// NoLibrary is the refusal when no library can play what a backup lists.
	NoLibrary error
	// Temp is where the database is unpacked, Location the zone for times a
	// backup stored without one.
	Temp     string
	Location *time.Location
	// Ctx bounds what goes on after a reply, Pause is the wait between two of
	// its requests.
	Ctx   context.Context
	Pause time.Duration

	mu      sync.Mutex
	reading bool          // one backup at a time is read
	done    chan struct{} // closed once the last background job has ended
}

// begin claims the reading of a backup.
func (i *Importer) begin() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.reading {
		return false
	}
	i.reading = true
	return true
}

func (i *Importer) end() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.reading = false
}

// queue runs j once the jobs before it have ended. After a shutdown it is
// dropped instead.
func (i *Importer) queue(j *job) {
	i.mu.Lock()
	defer i.mu.Unlock()
	before, done := i.done, make(chan struct{})
	i.done = done
	go func() {
		defer close(done)
		if before != nil {
			<-before
		}
		if i.Ctx.Err() == nil {
			j.run()
		}
	}()
}

// Wait returns once the background jobs have ended.
func (i *Importer) Wait() {
	i.mu.Lock()
	done := i.done
	i.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Import reads the backup at path into the first enabled library that knows
// YouTube links, preferring one with an account. It does only local work:
// the playlists the backup can give on its own and the history are in when it
// returns. What needs the service follows in the background, account
// playlists first, then likes and follows.
func (i *Importer) Import(ctx context.Context, path string) (playlists.BackupSummary, error) {
	sum := playlists.BackupSummary{Unavailable: []string{}}
	if !i.begin() {
		return sum, errRunning
	}
	defer i.end()
	b, err := Read(ctx, path, i.Temp, i.Location)
	if err != nil {
		return sum, err
	}
	target, err := i.target(ctx)
	if err != nil {
		return sum, err
	}
	lib := target.Library().ID
	j := &job{imp: i, target: target, lib: lib, backup: b, writes: i.Libraries.Writes(lib)}
	if j.tracks, err = i.tracks(ctx, target, b); err != nil {
		return sum, err
	}
	if err := j.local(ctx, &sum); err != nil {
		return sum, err
	}
	i.history(ctx, j, &sum)
	j.marks = marks(b, j.tracks)
	sum.Likes, sum.Follows = j.unhearted(ctx)
	sum.Pending = len(j.pending)
	i.queue(j)
	return sum, nil
}

// target is the first enabled library that knows a YouTube link and has an
// account, else the first that knows one.
func (i *Importer) target(ctx context.Context) (source.Source, error) {
	srcs, err := i.Libraries.LinkSources(ctx)
	if err != nil {
		return nil, err
	}
	var first source.Source
	for _, src := range srcs {
		if _, ok := library.ResolveLink([]source.Source{src}, playlists.WatchURL+"aaaaaaaaaaa"); !ok {
			continue
		}
		if _, account := src.(source.Playlists); account {
			return src, nil
		}
		if first == nil {
			first = src
		}
	}
	if first == nil {
		return nil, i.NoLibrary
	}
	return first, nil
}

// tracks are the backup's songs as tracks of the library, by id: the indexed
// row where there is one, else what the backup says. A song whose id the
// library doesn't know as a link is left out.
func (i *Importer) tracks(ctx context.Context, target source.Source, b *Backup) (map[string]source.Track, error) {
	lib := target.Library().ID
	links := target.(source.Links)
	ids := make([]string, 0, len(b.Songs))
	for id := range b.Songs {
		ids = append(ids, id)
	}
	rows, err := i.Libraries.Store().TracksByID(ctx, lib, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]source.Track, len(b.Songs))
	for id, s := range b.Songs {
		t, ok := links.LinkedTrack(playlists.WatchURL + id)
		if !ok {
			continue
		}
		if row, indexed := rows[id]; indexed {
			out[id] = row
			continue
		}
		t.Library, t.Title, t.Duration, t.Album, t.AlbumID = lib, s.Title, s.Duration, s.Album, s.AlbumID
		if t.Title == "" {
			t.Title = id
		}
		if cover, ok := links.LinkedCover(s.Picture); ok {
			t.CoverID = cover
		}
		for n, a := range s.Artists {
			if n > 0 {
				t.Artist += ", "
			}
			t.Artist += a.Name
		}
		t.Artists = s.Artists
		if len(s.Artists) > 0 {
			t.ArtistID = s.Artists[0].ID
		}
		out[id] = t
	}
	return out, nil
}

// playlistID is the same for the same Metrolist playlist every time, so a
// second import finds it.
func playlistID(id string) string {
	sum := sha256.Sum256([]byte(id))
	return "ml-" + hex.EncodeToString(sum[:8])
}

// listing is a playlist of the backup on its way into the app.
type listing struct {
	id, name, browseID string
	// items are what the backup has of it; short, that this may not be all.
	items []source.Track
	short bool
	// listed says the backup names songs for it, imported or not.
	listed bool
}

// local adds the playlists that need nothing from the service and notes what
// does: an account playlist waits for the account's list, so as not to copy
// one the app already shows.
func (j *job) local(ctx context.Context, sum *playlists.BackupSummary) (err error) {
	store := j.imp.Playlists.Store
	list, err := store.List(ctx)
	if err != nil {
		return err
	}
	j.have = map[string]bool{}
	for _, p := range list {
		j.have[p.ID] = true
	}
	defer func() {
		if sum.Playlists > 0 {
			j.imp.Playlists.Publish(playlists.Topic, map[string]any{"type": "changed"})
		}
		if err != nil {
			j.imp.Playlists.Complete(j.present...)
		}
	}()
	_, account := j.target.(source.Playlists)
	for _, p := range j.backup.Playlists {
		// LM and SE are the account's Liked Music and saved episodes.
		if p.BrowseID == "LM" || p.BrowseID == "SE" {
			continue
		}
		e := listing{id: playlistID(p.ID), name: source.Clean(p.Name), browseID: p.BrowseID, listed: len(p.Songs) > 0,
			short: p.BrowseID != "" && (len(p.Songs) == 0 || len(p.Songs) < p.RemoteCount)}
		if e.name == "" {
			e.name = "Metrolist"
		}
		for _, song := range p.Songs {
			if t, ok := j.tracks[song]; ok {
				e.items = append(e.items, t)
			}
		}
		e.items = e.items[:min(len(e.items), playlists.MaxItems)]
		if e.browseID != "" && (account || e.short && len(e.items) == 0) {
			j.pending = append(j.pending, e)
			continue
		}
		if !j.have[e.id] {
			added, err := j.create(ctx, e, e.items)
			if err != nil {
				return err
			}
			if !added {
				sum.Unavailable = append(sum.Unavailable, e.name)
				continue
			}
			sum.Playlists++
		}
		j.present = append(j.present, e.id)
		if e.short {
			j.short = append(j.short, e)
		}
	}
	return nil
}

// create adds a playlist, unless it should have tracks and none are known.
func (j *job) create(ctx context.Context, e listing, items []source.Track) (bool, error) {
	if len(items) == 0 && (e.browseID != "" || e.listed) {
		return false, nil
	}
	if _, err := j.imp.Playlists.Store.CreateWithID(ctx, e.id, e.name, items); err != nil {
		return false, err
	}
	j.have[e.id] = true
	return true, nil
}

func (i *Importer) history(ctx context.Context, j *job, sum *playlists.BackupSummary) {
	b := j.backup
	listens := make([]history.Imported, 0, len(b.Plays))
	for _, p := range b.Plays {
		if t, ok := j.tracks[p.Song]; ok {
			listens = append(listens, history.Imported{Track: t, StartedAt: p.StartedAt, Offset: p.Offset, Heard: p.Heard})
		}
	}
	var marks []history.ImportedMark
	for _, id := range b.Likes {
		if _, ok := j.tracks[id]; ok && b.Songs[id].LikedAt > 0 {
			marks = append(marks, history.ImportedMark{At: b.Songs[id].LikedAt, Library: j.lib, Kind: source.ItemTrack, ID: id})
		}
	}
	for kind, list := range map[string][]Marked{source.ItemAlbum: b.Albums, source.ItemArtist: b.Artists} {
		for _, m := range list {
			if m.At > 0 {
				marks = append(marks, history.ImportedMark{At: m.At, Library: j.lib, Kind: kind, ID: m.ID})
			}
		}
	}
	if len(listens)+len(marks) == 0 {
		return
	}
	added, err := i.History(ctx, listens, marks)
	if err != nil {
		log.Warnf("import: listening history: %v", err)
		sum.PlaysFailed = true
		return
	}
	sum.Plays = added
}

// marks are the items to heart: follows, albums, then songs, each oldest
// first so that the newest like ends up the newest.
func marks(b *Backup, tracks map[string]source.Track) []mark {
	var out []mark
	for _, a := range b.Artists {
		out = append(out, mark{source.ItemArtist, a.ID})
	}
	for _, a := range b.Albums {
		out = append(out, mark{source.ItemAlbum, a.ID})
	}
	for _, id := range slices.Backward(b.Likes) {
		if _, ok := tracks[id]; ok {
			out = append(out, mark{source.ItemTrack, id})
		}
	}
	return out
}
