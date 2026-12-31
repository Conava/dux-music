package playlists

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
)

const (
	Topic = "localPlaylists"

	// An import reports at most this many entries it couldn't place.
	maxUnresolved = 50
)

// Service is local playlists as the daemon offers them: tracks resolved
// through the libraries, edits announced on the event bus.
type Service struct {
	Store     *Store
	Libraries *library.Manager
	Player    *player.Player
	Publish   func(topic string, data any)
	// Unclaimed says why a link no library knows can't be imported; nil for
	// a link no library would take.
	Unclaimed func(link string) error
	// Backup imports another app's backup.
	Backup func(ctx context.Context, path string) (BackupSummary, error)
	// Ctx bounds what goes on after a reply, Pause is the wait between two of
	// its requests.
	Ctx   context.Context
	Pause time.Duration
	// Online says whether the online catalog may be asked; Retry is the first
	// wait of an import that paused.
	Online func() bool
	Retry  time.Duration

	background sync.WaitGroup
	importMu   sync.Mutex
	job        *importJob
}

func (s *Service) changed(id string) {
	s.Publish(Topic, map[string]any{"type": "changed", "id": id})
}

func (s *Service) foldersChanged() {
	s.Publish(Topic, map[string]any{"type": "folders"})
}

// Listed is told the playlists a library was just read to have; those gone
// from the server leave their folders.
func (s *Service) Listed(ctx context.Context, lib string, ids []string) {
	changed, err := s.Store.PruneFolders(ctx, lib, ids)
	switch {
	case err != nil:
		log.Warnf("playlist folders: %v", err)
	case changed:
		s.foldersChanged()
	}
}

// Get returns a playlist whose tracks say whether they can play now. Tracks
// of indexed libraries are read fresh from the index; the others are the
// copies stored when they were added.
func (s *Service) Get(ctx context.Context, id string) (Playlist, error) {
	p, err := s.Store.Get(ctx, id)
	if err != nil {
		return p, err
	}
	s.Libraries.Refresh(ctx, p.Tracks)
	p.Mosaic = mosaicOf(p.Tracks)
	return p, nil
}

// List is the playlists, their mosaics made of the covers the songs show now:
// a rescan can give an indexed song another one than it was added with.
func (s *Service) List(ctx context.Context) ([]Playlist, error) {
	list, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		items, err := s.Store.coverItems(ctx, list[i].ID)
		if err != nil {
			return nil, err
		}
		ids := map[string][]string{}
		for _, t := range items {
			ids[t.Library] = append(ids[t.Library], t.ID)
		}
		now := map[string]map[string]string{}
		for lib, list := range ids {
			if now[lib], err = s.Libraries.Store().LocalCovers(ctx, lib, list); err != nil {
				return nil, err
			}
		}
		for n, t := range items {
			if cover, ok := now[t.Library][t.ID]; ok {
				items[n].CoverID = cover
			}
		}
		list[i].Mosaic = mosaicOf(items)
	}
	return list, nil
}

// mosaicOf is the first covers among tracks, each once.
func mosaicOf(tracks []source.Track) []CoverRef {
	out := []CoverRef{}
	for _, t := range tracks {
		c := CoverRef{Library: t.Library, CoverID: t.CoverID}
		if c.CoverID != "" && !slices.Contains(out, c) {
			if out = append(out, c); len(out) == mosaic {
				break
			}
		}
	}
	return out
}

// reason is one of the ipc.Edit reasons, empty for an add by hand.
func (s *Service) Create(ctx context.Context, name string, refs []source.Ref, reason string) (Playlist, error) {
	tracks, err := s.Libraries.Tracks(ctx, refs)
	if err != nil {
		return Playlist{}, err
	}
	p, err := s.Store.Create(ctx, name, tracks)
	if err == nil {
		s.changed(p.ID)
		s.edited(true, tracks, reason)
	}
	return p, err
}

// edited tells of tracks the user put into or took out of a playlist by hand.
func (s *Service) edited(added bool, tracks []source.Track, reason string) {
	if len(tracks) == 0 || reason == ipc.EditQueueSaved {
		return
	}
	refs := make([]source.Ref, len(tracks))
	for i, t := range tracks {
		refs[i] = t.Ref()
	}
	s.Publish(ipc.TopicReaction, ipc.PlaylistChange{Added: added, Undo: reason == ipc.EditUndo, Tracks: refs, Told: time.Now()})
}

// SaveQueue stores the current queue, in queue order, as a new playlist.
func (s *Service) SaveQueue(ctx context.Context, name string) (Playlist, error) {
	q, err := s.Player.Queue(ctx)
	if err != nil {
		return Playlist{}, err
	}
	if len(q.Items) == 0 {
		return Playlist{}, errors.New("the queue is empty")
	}
	tracks := make([]source.Track, len(q.Items))
	for i, it := range q.Items {
		tracks[i] = it.Track
	}
	p, err := s.Store.Create(ctx, name, tracks)
	if err == nil {
		s.changed(p.ID)
	}
	return p, err
}

// duplicates is one of the ipc.Duplicates choices, empty to refuse an add of
// a track the playlist has.
func (s *Service) Add(ctx context.Context, id string, refs []source.Ref, at int, reason, duplicates string) error {
	check, err := ipc.CheckDuplicates(duplicates, reason)
	if err != nil {
		return err
	}
	tracks, err := s.Libraries.Tracks(ctx, refs)
	if err != nil {
		return err
	}
	if check {
		p, err := s.Store.Get(ctx, id)
		if err != nil {
			return err
		}
		held := make([]source.Ref, len(p.Tracks))
		for i, t := range p.Tracks {
			held[i] = t.Ref()
		}
		tracks, err = ipc.Unheld(tracks, source.Track.Ref, held, duplicates)
		if err != nil || len(tracks) == 0 {
			return err
		}
	}
	add := s.Store.Add
	if reason == ipc.EditUndo {
		add = s.Store.Restore
	}
	err = s.done(id, add(ctx, id, tracks, at))
	if err == nil {
		s.edited(true, tracks, reason)
	}
	return err
}

func (s *Service) Rename(ctx context.Context, id, name string) error {
	return s.done(id, s.Store.Rename(ctx, id, name))
}

func (s *Service) SetCover(ctx context.Context, id string, c Cover) error {
	return s.done(id, s.Store.SetCover(ctx, id, c))
}

func (s *Service) Remove(ctx context.Context, id string, positions []int) error {
	gone, err := s.Store.Remove(ctx, id, positions)
	if err = s.done(id, err); err != nil {
		return err
	}
	s.edited(false, gone, "")
	return nil
}

func (s *Service) Move(ctx context.Context, id string, from, to int) error {
	return s.done(id, s.Store.Move(ctx, id, from, to))
}

func (s *Service) Delete(ctx context.Context, id string) error {
	return s.done(id, s.Store.Delete(ctx, id))
}

func (s *Service) done(id string, err error) error {
	if err == nil {
		s.changed(id)
	}
	return err
}

// Duplicate copies a local playlist, or a server playlist when library is
// set, into a new local one.
func (s *Service) Duplicate(ctx context.Context, lib, id, name string) (Playlist, error) {
	var src source.Playlist
	if lib == "" {
		p, err := s.Store.Get(ctx, id)
		if err != nil {
			return Playlist{}, err
		}
		src = source.Playlist{Name: p.Name, Tracks: p.Tracks}
	} else {
		lsrc, err := s.Libraries.Get(lib)
		if err != nil {
			return Playlist{}, err
		}
		pls, ok := lsrc.(source.Playlists)
		if !ok {
			return Playlist{}, fmt.Errorf("source %s has no playlists", lib)
		}
		if src, err = pls.Playlist(ctx, id); err != nil {
			return Playlist{}, err
		}
	}
	if name == "" {
		name = src.Name
	}
	p, err := s.Store.Create(ctx, name, src.Tracks)
	if err == nil {
		s.changed(p.ID)
	}
	return p, err
}

// Play replaces the queue with the playlist from index; tracks that can't
// play are passed over by the queue.
func (s *Service) Play(ctx context.Context, id string, index int, shuffle bool, shelf string) error {
	p, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	origin := player.Origin{Kind: "playlist", ID: p.ID, Name: p.Name, Shelf: shelf}
	if shuffle {
		return s.Player.PlayShuffled(ctx, p.Tracks, origin, player.StartPlaying)
	}
	return s.Player.Play(ctx, p.Tracks, index, origin)
}

// ExportResult says what an export wrote and left out.
type ExportResult struct {
	Path    string `json:"path"`
	Written int    `json:"written"`
	// Skipped tracks have no file a playlist file could point at (server
	// tracks: their stream address carries credentials).
	Skipped int `json:"skipped"`
}

// Export writes the playlist as .m3u8 or .pls (by format, else by the file
// extension) to an absolute path.
func (s *Service) Export(ctx context.Context, id, path, format string) (ExportResult, error) {
	if !filepath.IsAbs(path) {
		return ExportResult{}, errors.New("the export path must be absolute")
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".m3u" && ext != ".m3u8" && ext != ".pls" {
		return ExportResult{}, errors.New("the export file must end in .m3u8, .m3u or .pls")
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return ExportResult{}, fmt.Errorf("%s exists and is not a playlist file", path)
	}
	if format == "" {
		format = strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	}
	p, err := s.Store.Get(ctx, id)
	if err != nil {
		return ExportResult{}, err
	}
	res := ExportResult{Path: path}
	var entries []Entry
	for _, t := range p.Tracks {
		file := s.file(ctx, t.Ref())
		if file == "" || strings.ContainsAny(file, "\r\n") {
			res.Skipped++
			continue
		}
		entries = append(entries, Entry{Path: file, Title: title(t), Duration: t.Duration})
	}
	var data []byte
	switch format {
	case "m3u8", "m3u":
		data = FormatM3U(entries)
	case "pls":
		data = FormatPLS(entries)
	default:
		return ExportResult{}, errors.New("format must be m3u8 or pls")
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return ExportResult{}, err
	}
	// A user document, not app state.
	if err := atomicfile.WriteFile(path, data, 0o644); err != nil {
		return ExportResult{}, err
	}
	res.Written = len(entries)
	return res, nil
}

func title(t source.Track) string {
	if t.Artist != "" {
		return t.Artist + " - " + t.Title
	}
	return t.Title
}

// file is the local file of a track, if it has one.
func (s *Service) file(ctx context.Context, ref source.Ref) string {
	if ref.Library == local.FilesLibrary {
		return ref.ID
	}
	p, _ := s.Libraries.Store().Path(ctx, ref.Library, ref.ID)
	return p
}

// OpenRegular opens a regular file to read. Non-blocking, so a FIFO fails
// instead of hanging the request.
func OpenRegular(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%s is not a playlist file", path)
	}
	return f, nil
}

// readPlaylistFile reads a regular file of bounded size.
func readPlaylistFile(path string) ([]byte, error) {
	f, err := OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err == nil && len(data) > maxFileBytes {
		err = fmt.Errorf("the playlist file is larger than %d MB", maxFileBytes>>20)
	}
	return data, err
}
