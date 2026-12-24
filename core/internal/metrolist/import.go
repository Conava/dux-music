package metrolist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
)

const (
	// maxFetched bounds the account playlists an import reads from the
	// service, fetchTimeout each of them.
	maxFetched   = 50
	fetchTimeout = time.Minute
)

// Listen is one play of the history: StartedAt in unix seconds, Offset in
// minutes east of UTC (nil when unknown), Heard in seconds.
type Listen struct {
	Track     source.Track
	StartedAt int64
	Offset    *int
	Heard     float64
}

// Mark is when an item was liked or followed.
type Mark struct {
	At                int64
	Library, Kind, ID string
}

// History takes imported listens; importing one twice adds it once.
type History interface {
	Import(ctx context.Context, listens []Listen, marks []Mark) (added int, err error)
}

// Importer adds a backup to the app.
type Importer struct {
	Libraries *library.Manager
	Playlists *playlists.Service
	History   History
	// Favorite hearts an item, as marks.setFavorite does.
	Favorite func(ctx context.Context, library, kind, id string) error
	// NoLibrary is the refusal when no library can play what a backup lists.
	NoLibrary error
	// Temp is where the database is unpacked, Location the zone for times a
	// backup stored without one.
	Temp     string
	Location *time.Location
	// Ctx bounds the likes sent after a reply, Pause is the wait between two.
	Ctx   context.Context
	Pause time.Duration

	mu      sync.Mutex
	stop    context.CancelFunc
	sending chan struct{}
}

// Import reads the backup at path into the first enabled library that knows
// YouTube links. Playlists and history are in when it returns; likes and
// follows are sent afterwards.
func (i *Importer) Import(ctx context.Context, path string) (playlists.BackupSummary, error) {
	sum := playlists.BackupSummary{Unavailable: []string{}}
	b, err := Read(ctx, path, i.Temp, i.Location)
	if err != nil {
		return sum, err
	}
	target, err := i.target(ctx)
	if err != nil {
		return sum, err
	}
	lib := target.Library().ID
	tracks, err := i.tracks(ctx, target, b)
	if err != nil {
		return sum, err
	}
	if err := i.playlists(ctx, target, b, tracks, &sum); err != nil {
		return sum, err
	}
	i.history(ctx, lib, b, tracks, &sum)
	var marks []mark
	for _, a := range b.Artists {
		marks = append(marks, mark{source.ItemArtist, a.ID})
	}
	sum.Follows = len(marks)
	for _, a := range b.Albums {
		marks = append(marks, mark{source.ItemAlbum, a.ID})
	}
	// Oldest first, so the newest like ends up the newest.
	for _, id := range slices.Backward(b.Likes) {
		if _, ok := tracks[id]; ok {
			marks = append(marks, mark{source.ItemTrack, id})
		}
	}
	sum.Likes = len(marks) - sum.Follows
	i.send(lib, marks)
	return sum, nil
}

// target is the first enabled library that knows a YouTube link.
func (i *Importer) target(ctx context.Context) (source.Source, error) {
	srcs, err := i.Libraries.LinkSources(ctx)
	if err != nil {
		return nil, err
	}
	for _, src := range srcs {
		if _, ok := library.ResolveLink([]source.Source{src}, playlists.WatchURL+"aaaaaaaaaaa"); ok {
			return src, nil
		}
	}
	return nil, i.NoLibrary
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

func (i *Importer) playlists(ctx context.Context, target source.Source, b *Backup, tracks map[string]source.Track, sum *playlists.BackupSummary) error {
	store := i.Playlists.Store
	list, err := store.List(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, p := range list {
		have[p.ID] = true
	}
	account := map[string]bool{}
	if pls, ok := target.(source.Playlists); ok {
		listed, err := pls.Playlists(ctx)
		if err != nil {
			// Better a copy of an account playlist than none of it.
			log.Infof("import: the account's playlists can't be listed: %v", err)
		}
		for _, p := range listed {
			account[p.ID] = true
		}
	}
	var added []string
	fetched := 0
	for _, p := range b.Playlists {
		id := playlistID(p.ID)
		// LM and SE are the account's Liked Music and saved episodes.
		if have[id] || p.BrowseID == "LM" || p.BrowseID == "SE" || account[p.BrowseID] {
			continue
		}
		var items []source.Track
		for _, song := range p.Songs {
			if t, ok := tracks[song]; ok {
				items = append(items, t)
			}
		}
		// The backup of an account playlist may hold only some of it, or none.
		short := p.BrowseID != "" && (len(p.Songs) == 0 || len(p.Songs) < p.RemoteCount)
		if reader, ok := target.(source.PlaylistReader); ok && short && fetched < maxFetched {
			fetched++
			if full := fetch(ctx, reader, target.Library().ID, p.BrowseID); len(full) > len(items) {
				items = full
			}
		}
		name := source.Clean(p.Name)
		if name == "" {
			name = "Metrolist"
		}
		if len(items) == 0 && (p.BrowseID != "" || len(p.Songs) > 0) {
			sum.Unavailable = append(sum.Unavailable, name)
			continue
		}
		if _, err := store.CreateWithID(ctx, id, name, items[:min(len(items), playlists.MaxItems)]); err != nil {
			return err
		}
		have[id] = true
		added = append(added, id)
	}
	sum.Playlists = len(added)
	if len(added) > 0 {
		i.Playlists.Publish(playlists.Topic, map[string]any{"type": "changed"})
		i.Playlists.Complete(added...)
	}
	return nil
}

func fetch(ctx context.Context, reader source.PlaylistReader, lib, id string) []source.Track {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	p, err := reader.Playlist(ctx, id)
	if err != nil {
		log.Infof("import: read playlist %s: %v", id, err)
		return nil
	}
	for n := range p.Tracks {
		p.Tracks[n].Library = lib
	}
	return p.Tracks
}

func (i *Importer) history(ctx context.Context, lib string, b *Backup, tracks map[string]source.Track, sum *playlists.BackupSummary) {
	listens := make([]Listen, 0, len(b.Plays))
	for _, p := range b.Plays {
		if t, ok := tracks[p.Song]; ok {
			listens = append(listens, Listen{Track: t, StartedAt: p.StartedAt, Offset: p.Offset, Heard: p.Heard})
		}
	}
	var marks []Mark
	for _, id := range b.Likes {
		if _, ok := tracks[id]; ok && b.Songs[id].LikedAt > 0 {
			marks = append(marks, Mark{b.Songs[id].LikedAt, lib, source.ItemTrack, id})
		}
	}
	for kind, list := range map[string][]Marked{source.ItemAlbum: b.Albums, source.ItemArtist: b.Artists} {
		for _, m := range list {
			if m.At > 0 {
				marks = append(marks, Mark{m.At, lib, kind, m.ID})
			}
		}
	}
	if len(listens)+len(marks) == 0 {
		return
	}
	added, err := i.History.Import(ctx, listens, marks)
	if err != nil {
		log.Warnf("import: listening history: %v", err)
		sum.PlaysFailed = true
		return
	}
	sum.Plays = added
}
