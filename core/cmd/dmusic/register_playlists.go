package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/metrolist"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic"
)

// localPlaylists is set as the daemon starts; the cache, started earlier,
// reads kept playlists through it.
var localPlaylists atomic.Pointer[playlists.Service]

// playlistsProblem says why the daemon runs without local playlists.
var playlistsProblem atomic.Pointer[string]

// importPause is the wait between two requests of an import's background work.
const importPause = time.Second

// importRetry is the first wait of an import that paused for a rate limit or a
// lost connection.
const importRetry = 30 * time.Second

// ownPlaylists are the local playlists in the shape of a library's.
type ownPlaylists struct{ store *playlists.Store }

func (o ownPlaylists) Playlists(ctx context.Context) ([]source.Playlist, error) {
	list, err := o.store.List(ctx)
	out := make([]source.Playlist, len(list))
	for i, p := range list {
		out[i] = source.Playlist{ID: p.ID, Name: p.Name}
	}
	return out, err
}

func (o ownPlaylists) Playlist(ctx context.Context, id string) (source.Playlist, error) {
	p, err := o.store.Get(ctx, id)
	return source.Playlist{ID: p.ID, Name: p.Name, Tracks: p.Tracks}, err
}

var errNeedsYouTube = source.CodeError{Code: "needsYouTubeMusic", Message: "add a YouTube Music source first"}

func init() {
	importCmd.Flags().BoolVar(&importYes, "yes", false, "import the songs that match for certain, without checking the rest")
	rootCmd.AddCommand(importCmd)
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
			d.Libraries.SetOwnPlaylists(ownPlaylists{store})
			svc := &playlists.Service{Store: store, Libraries: d.Libraries, Player: d.Player, Publish: d.Bus.Publish,
				Unclaimed: unclaimedLink, Ctx: d.Ctx, Pause: importPause, Retry: importRetry,
				Online: func() bool { return d.Settings.Get().Allows(settings.Search) }}
			svc.Backup = backupImport(d, svc)
			localPlaylists.Store(svc)
			d.PlaylistsListed = svc.Listed
			return nil
		},
	})
}

var importYes bool

var importCmd = &cobra.Command{
	Use:   "import <file>",
	Short: "Import a playlist file, a Spotify export or a CSV song list",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		path, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		return runImport(path, importYes, os.Stdout)
	},
}

// importPoll is how often the command asks how far the matching is.
const importPoll = 300 * time.Millisecond

// runImport imports one file. A song list is matched first; without yes it is
// left for the window to check.
func runImport(path string, yes bool, out io.Writer) error {
	status := func() (st playlists.ImportState, err error) {
		return st, call(true, "imports.status", map[string]any{"limit": 0}, &st)
	}
	var st playlists.ImportState
	if err := call(true, "imports.open", map[string]any{"path": path}, &st); err != nil {
		// A second run with --yes finishes the job the first one left.
		left, serr := status()
		if !yes || serr != nil || !leftBehind(err, left, path) {
			return err
		}
		st = left
	} else if !st.Handled {
		var res playlists.ImportResult
		if err := call(true, "localPlaylists.import", map[string]any{"path": path}, &res); err != nil {
			return err
		}
		switch {
		case res.Backup != nil:
			fmt.Fprintf(out, "Backup imported. Playlists: %d.\n", res.Backup.Playlists)
		case res.Playlist != nil:
			fmt.Fprintf(out, "Imported %q. Not found: %d.\n", res.Playlist.Name, res.Missed)
		}
		return nil
	} else if err := call(true, "imports.start", map[string]any{"job": st.Job}, nil); err != nil {
		return err
	}
	job, said := st.Job, ""
	for st.State != playlists.ImportCheck {
		time.Sleep(importPoll)
		var err error
		if st, err = status(); err != nil {
			return err
		}
		if st.Job != job {
			return errors.New("the import was cancelled")
		}
		if st.Code != said && st.Code != "" {
			fmt.Fprintf(out, "Waiting after %d of %d songs: %s\n", st.Done, st.Total, st.Code)
		}
		said = st.Code
	}
	fmt.Fprintf(out, "Matched: %d. To check: %d. Not found: %d.\n", st.Matched, st.ToCheck, st.NotFound)
	switch st.Online {
	case "off":
		fmt.Fprintln(out, "Online search is off, only the sources were searched.")
	case "failed":
		fmt.Fprintln(out, "Online search failed, only the sources were searched after that.")
	case "skipped":
		fmt.Fprintln(out, "Online search was skipped.")
	}
	if !yes {
		fmt.Fprintln(out, "Check them in Dux Music, or run again with --yes to import the matched songs.")
		return nil
	}
	var done playlists.ImportDone
	if err := call(true, "imports.finish", map[string]any{"job": job, "matchedOnly": true}, &done); err != nil {
		return err
	}
	for _, p := range done.Playlists {
		fmt.Fprintf(out, "Imported %q. Songs: %d.\n", p.Name, p.Songs)
	}
	return nil
}

// leftBehind says whether opening path failed because an import of that very
// file waits to be checked.
func leftBehind(openErr error, left playlists.ImportState, path string) bool {
	return openErr.Error() == playlists.ErrImportRunning.Error() && left.State == playlists.ImportCheck && left.File == path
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
