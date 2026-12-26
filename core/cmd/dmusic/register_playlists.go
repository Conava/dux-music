package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/metrolist"
	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic"
)

// localPlaylists is set as the daemon starts; the cache, started earlier,
// reads kept playlists through it.
var localPlaylists atomic.Pointer[playlists.Service]

// playlistsProblem says why the daemon runs without local playlists.
var playlistsProblem atomic.Pointer[string]

// importPause is the wait between two requests of an import's background work.
const importPause = time.Second

var errNeedsYouTube = source.CodeError{Code: "needsYouTubeMusic", Message: "add a YouTube Music library first"}

func init() {
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			playlists.Register(r, func() *playlists.Service { return localPlaylists.Load() }, func() string {
				if why := playlistsProblem.Load(); why != nil {
					return *why
				}
				return ""
			})
		},
		start: func(d *daemon) error {
			path := filepath.Join(d.DataDir, "playlists.db")
			store, err := playlists.Open(d.Ctx, path)
			if err != nil {
				// The file stays as it is, and a backup can still be restored.
				log.Warnf("local playlists unavailable: %v", err)
				why := openProblem("playlists", path, err)
				playlistsProblem.Store(&why)
				return nil
			}
			go func() {
				<-d.Ctx.Done()
				store.Close()
			}()
			svc := &playlists.Service{Store: store, Libraries: d.Libraries, Player: d.Player, Publish: d.Bus.Publish,
				Unclaimed: unclaimedLink, Ctx: d.Ctx, Pause: importPause}
			svc.Backup = backupImport(d, svc)
			localPlaylists.Store(svc)
			return nil
		},
	})
}

// savedTrack is source.Env.Saved.
func savedTrack(store *library.Store) func(lib, id string) bool {
	return func(lib, id string) bool {
		ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
		defer cancel()
		if store.Saved(ctx, lib, id) {
			return true
		}
		svc := localPlaylists.Load()
		return svc != nil && svc.Store.Holds(ctx, lib, id)
	}
}

// unclaimedLink refuses a YouTube link that no library took.
func unclaimedLink(link string) error {
	if _, ok := ytmusic.LinkedTrack(link); ok {
		return errNeedsYouTube
	}
	return nil
}

// backupImport imports Metrolist backups; nil, and so refused, when there is
// no folder to unpack them in.
func backupImport(d *daemon, svc *playlists.Service) func(context.Context, string) (playlists.BackupSummary, error) {
	// Emptied at start: a killed import leaves its copy of the database.
	tmp := filepath.Join(d.CacheDir, "import")
	if err := errors.Join(os.RemoveAll(tmp), os.MkdirAll(tmp, 0o700)); err != nil {
		log.Warnf("backup import unavailable: %v", err)
		return nil
	}
	imp := &metrolist.Importer{Libraries: d.Libraries, Playlists: svc, History: importListens, NoLibrary: errNeedsYouTube,
		Temp: tmp, Location: time.Local, Ctx: d.Ctx, Pause: importPause,
		Favorite: func(ctx context.Context, lib, kind, id string) error {
			return ipc.SetFavorite(ctx, d.Deps, lib, kind, id)
		}}
	return imp.Import
}

// importListens hands a backup's listens to the play history.
func importListens(ctx context.Context, listens []history.Imported, marks []history.ImportedMark) (int, error) {
	s := historyStore.Load()
	if s == nil {
		return 0, errors.New("the play history isn't open")
	}
	return s.Import(ctx, listens, marks)
}
