package playlists

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/local"
)

// batchSize is how many tracks one request describes.
const batchSize = 50

// ImportResult is what an import made: a playlist and the entries that
// matched no track, or what a backup added.
type ImportResult struct {
	Playlist   *Playlist `json:"playlist,omitempty"`
	Unresolved []string  `json:"unresolved"`
	// Missed counts all unresolved entries; Unresolved lists the first ones.
	Missed int            `json:"missed"`
	Backup *BackupSummary `json:"backup,omitempty"`
}

// BackupSummary is what an import of another app's backup added.
type BackupSummary struct {
	Playlists int `json:"playlists"`
	// Unavailable names the playlists whose tracks neither the backup nor a
	// library has.
	Unavailable []string `json:"unavailable"`
	// Likes and Follows are being sent to the library in the background.
	Likes   int `json:"likes"`
	Follows int `json:"follows"`
	Plays   int `json:"plays"`
	// PlaysFailed says the listening history wasn't taken.
	PlaysFailed bool `json:"playsFailed"`
}

// Import reads a playlist file into a new playlist, or hands a backup (a zip,
// whatever its name) to Backup. Each path becomes the indexed track of that
// file, or a loose file when no library has it; each link a track of the
// library that knows it. The rest is reported.
func (s *Service) Import(ctx context.Context, path, name string) (ImportResult, error) {
	res := ImportResult{Unresolved: []string{}}
	if !filepath.IsAbs(path) {
		return res, errors.New("the playlist path must be absolute")
	}
	zipped, err := isZip(path)
	if err != nil {
		return res, err
	}
	if zipped {
		if s.Backup == nil {
			return res, errors.New("backups can't be imported")
		}
		sum, err := s.Backup(ctx, path)
		if err != nil {
			return res, err
		}
		res.Backup = &sum
		return res, nil
	}
	data, err := readPlaylistFile(path)
	if err != nil {
		return res, err
	}
	entries, err := Parse(data, filepath.Dir(path))
	if err != nil {
		return res, err
	}
	linked, err := s.links(ctx, entries)
	if err != nil {
		return res, err
	}
	var tracks []source.Track
	for i, e := range entries {
		t, ok := linked[i]
		if !ok {
			t, ok = s.resolve(ctx, e)
		}
		if !ok {
			res.Missed++
			if len(res.Unresolved) < maxUnresolved {
				res.Unresolved = append(res.Unresolved, source.Clean(e.String()))
			}
			continue
		}
		tracks = append(tracks, t)
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	p, err := s.Store.Create(ctx, name, tracks)
	if err != nil {
		return res, err
	}
	res.Playlist = &p
	s.changed(p.ID)
	s.Complete(p.ID)
	return res, nil
}

func isZip(path string) (bool, error) {
	f, err := OpenRegular(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head := make([]byte, 4)
	_, err = io.ReadFull(f, head)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return false, nil
	}
	return string(head) == "PK\x03\x04", err
}

// links are the tracks of the entries that are links a library knows, by
// entry: the library's indexed row where it has one, else what the file says.
func (s *Service) links(ctx context.Context, entries []Entry) (map[int]source.Track, error) {
	out := map[int]source.Track{}
	srcs, err := s.Libraries.LinkSources(ctx)
	if err != nil {
		return nil, err
	}
	ids := map[string][]string{}
	for i, e := range entries {
		if e.URL == "" {
			continue
		}
		t, ok := library.ResolveLink(srcs, e.URL)
		if !ok {
			if s.Unclaimed != nil {
				if err := s.Unclaimed(e.URL); err != nil {
					return nil, err
				}
			}
			continue
		}
		t.Title, t.Artist, t.Album, t.Duration = e.Title, e.Artist, e.Album, e.Duration
		if t.Title == "" {
			t.Title = t.ID
		}
		out[i] = t
		ids[t.Library] = append(ids[t.Library], t.ID)
	}
	for lib, list := range ids {
		rows, err := s.Libraries.Store().TracksByID(ctx, lib, list)
		if err != nil {
			return nil, err
		}
		for i, t := range out {
			if row, ok := rows[t.ID]; ok && t.Library == lib {
				out[i] = row
			}
		}
	}
	return out, nil
}

func (s *Service) resolve(ctx context.Context, e Entry) (source.Track, bool) {
	if e.Path == "" {
		return source.Track{}, false
	}
	ref, ok := s.Libraries.Store().TrackByPath(ctx, e.Path)
	if !ok {
		ref = source.Ref{Library: local.FilesLibrary, ID: e.Path}
	}
	tracks, err := s.Libraries.Tracks(ctx, []source.Ref{ref})
	if err != nil || len(tracks) == 0 {
		return source.Track{}, false
	}
	return tracks[0], true
}

// Complete asks in the background, a batch at a time, for what a file didn't
// say about the tracks of the playlists: artists, album, length, cover.
func (s *Service) Complete(playlists ...string) {
	if len(playlists) == 0 {
		return
	}
	s.background.Go(func() {
		if err := s.complete(s.Ctx, playlists); err != nil && s.Ctx.Err() == nil {
			log.Infof("import: completing tracks stopped: %v", err)
		}
	})
}

// Wait returns once the background work of earlier imports has ended.
func (s *Service) Wait() { s.background.Wait() }

func (s *Service) complete(ctx context.Context, playlists []string) error {
	// Per library, in the order the tracks stand in.
	wanted, seen := map[string][]string{}, map[source.Ref]bool{}
	for _, id := range playlists {
		p, err := s.Store.Get(ctx, id)
		if err != nil {
			return err
		}
		for _, t := range p.Tracks {
			if t.ArtistID != "" && t.Duration > 0 || seen[t.Ref()] {
				continue
			}
			seen[t.Ref()] = true
			wanted[t.Library] = append(wanted[t.Library], t.ID)
		}
	}
	first := true
	for lib, ids := range wanted {
		src, err := s.Libraries.Get(lib)
		if err != nil {
			continue
		}
		batch, ok := src.(source.TrackBatch)
		if !ok {
			continue
		}
		// Indexed tracks are read fresh from the index, so they need nothing.
		rows, err := s.Libraries.Store().TracksByID(ctx, lib, ids)
		if err != nil {
			return err
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { _, ok := rows[id]; return ok })
		for chunk := range slices.Chunk(ids, batchSize) {
			if !first {
				select {
				case <-time.After(s.Pause):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			first = false
			full, err := batch.TracksByID(ctx, chunk)
			if err != nil {
				return err
			}
			if err := s.fill(ctx, playlists, lib, full); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) fill(ctx context.Context, playlists []string, lib string, full []source.Track) error {
	byID := make(map[string]source.Track, len(full))
	for _, t := range full {
		byID[t.ID] = t
	}
	for _, id := range playlists {
		changed, err := s.Store.Fill(ctx, id, func(t source.Track) (source.Track, bool) {
			f, ok := byID[t.ID]
			if !ok || t.Library != lib {
				return t, false
			}
			return completed(t, f), true
		})
		// A playlist deleted meanwhile needs nothing.
		if errors.Is(err, source.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if changed {
			s.changed(id)
		}
	}
	return nil
}

// completed is the service's description of a track, with the file's where
// the service names nothing.
func completed(had, full source.Track) source.Track {
	full.Library, full.ID = had.Library, had.ID
	if full.Title == "" {
		full.Title = had.Title
	}
	if full.Artist == "" {
		full.Artist, full.ArtistID, full.Artists = had.Artist, had.ArtistID, had.Artists
	}
	if full.Album == "" {
		full.Album, full.AlbumID = had.Album, had.AlbumID
	}
	if full.Duration == 0 {
		full.Duration = had.Duration
	}
	if full.CoverID == "" {
		full.CoverID = had.CoverID
	}
	return full
}
