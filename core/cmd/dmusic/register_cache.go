package main

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
	"github.com/duxlabs-dev/dux-music/core/internal/cache"
	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Caching of server tracks: copies in $XDG_CACHE_HOME/dmusic/tracks play
// before the stream and while the server is unreachable.
func init() {
	addFeatureFunc(func() feature {
		f, _ := cacheFeature()
		return f
	})
}

// cacheFeature is the feature, and the cache once it has started.
func cacheFeature() (feature, func() *cache.Cache) {
	var current atomic.Pointer[cache.Cache]
	return feature{
		register: func(r *ipc.Registry, d *daemon) { cache.Register(r, current.Load) },
		start: func(d *daemon) error {
			c, err := cache.Open(d.Ctx, cache.Config{Dir: filepath.Join(d.CacheDir, "tracks"), ConfigDir: d.ConfigDir,
				Libraries: d.Libraries, Meter: d.Libraries.Meter(), Publish: d.Bus.Publish, HasSubscriber: d.Bus.HasSubscriber,
				LocalPlaylist:  localPlaylistTracks,
				MostPlayed:     mostPlayedTracks,
				CountsComplete: countsComplete,
				Prefetched: func(ref source.Ref) {
					if err := d.Player.StreamReady(d.Ctx, ref); err != nil {
						log.Debugf("prefetch: %v", err)
					}
				},
				CopyLoaded:   d.Player.CopyLoaded,
				WatchMetered: d.Metered.Watch})
			if err != nil {
				log.Warnf("track cache unavailable: %v", err)
				return nil
			}
			current.Store(c)
			favorites := cache.Burst{Run: c.Favorited, Spawn: c.Spawn}
			d.Libraries.SetOffline(c)
			clearRestored(d, c)
			c.Start()
			prefs := d.Settings.Get()
			c.SetPrefetch(d.Ctx, prefs.PrefetchOnMetered)
			// Closed as the first sync begins, which covers the library changes
			// before it: one synced earlier, without all lists, isn't synced again.
			begun := make(chan struct{})
			var last source.Ref
			haveQueue := false
			d.Bus.On(d.Ctx, func(topic string, data any) {
				switch topic {
				case player.TopicStatus:
					st := data.(player.Status)
					// The queue restored at start was published before this
					// listener; it's read once something plays.
					if !haveQueue && st.State != player.StateStopped {
						if q, err := d.Player.Queue(d.Ctx); err == nil {
							haveQueue = true
							c.QueueChanged(d.Ctx, q)
						}
					}
					c.PlayerChanged(d.Ctx, st)
					if st.Track == nil || st.State != player.StatePlaying || st.Track.Ref() == last {
						return
					}
					last = st.Track.Ref()
					c.Spawn(func() { c.Played(d.Ctx, *st.Track) })
				case player.TopicLoaded:
					c.Loaded(d.Ctx, data.(player.Loaded))
				case player.TopicQueue:
					haveQueue = true
					c.QueueChanged(d.Ctx, data.(player.QueueSnapshot))
				case ipc.TopicSettings:
					if s, ok := data.(map[string]any)["settings"].(settings.Settings); ok {
						c.SetPrefetch(d.Ctx, s.PrefetchOnMetered)
					}
				case ipc.TopicMarks:
					if lib, _ := favoritesChange(data); lib != "" {
						favorites.Trigger(d.Ctx, lib)
					}
				case ipc.TopicPlaylists:
					m := data.(map[string]string)
					removed, _ := strconv.Atoi(m["removed"])
					c.Spawn(func() { c.PlaylistChanged(d.Ctx, m["library"], m["id"], removed) })
				case history.Topic:
					if lib := countedIn(data); lib != "" {
						c.Spawn(func() { c.HistoryChanged(d.Ctx, lib) })
					}
				case playlists.Topic:
					if id, _ := data.(map[string]any)["id"].(string); id != "" {
						c.Spawn(func() { c.LocalPlaylistChanged(d.Ctx, id) })
					}
				case library.TopicLibraries:
					ev := data.(map[string]any)
					switch ev["type"] {
					case "changed":
						select {
						case <-begun:
							c.Spawn(func() { c.LibrariesChanged(d.Ctx) })
						default:
						}
					case "scanDone", "accountChanged":
						// A walk takes favorites in without a marks event, and
						// another account has other favorites.
						if lib, _ := ev["library"].(string); d.Libraries.Server(lib) {
							favorites.Trigger(d.Ctx, lib)
						}
					}
				}
			}, player.TopicStatus, player.TopicLoaded, player.TopicQueue, ipc.TopicSettings, ipc.TopicMarks, library.TopicLibraries,
				playlists.Topic, ipc.TopicPlaylists, history.Topic)
			wait := cacheStartWait
			c.Spawn(func() {
				// The lists the cache reads come with features that start after it.
				late := false
				select {
				case <-d.ready:
				case <-time.After(wait):
					late = true
				case <-d.Ctx.Done():
					return
				}
				close(begun)
				c.LibrariesChanged(d.Ctx)
				if !late {
					return
				}
				select {
				case <-d.ready:
					c.Resync(d.Ctx)
				case <-d.Ctx.Done():
				}
			})
			return nil
		},
		stop: func() {
			if c := current.Load(); c != nil {
				c.Close()
			}
		},
	}, current.Load
}

// clearRestored removes the cached tracks and covers of libraries a restore
// removed or pointed at another server or account.
func clearRestored(d *daemon, c *cache.Cache) {
	dirs := d.backupDirs()
	ids := backup.StaleLibraries(dirs)
	for _, id := range ids {
		// The id names a folder.
		if id == "." || id == ".." || filepath.Base(id) != id {
			continue
		}
		if err := errors.Join(c.Clear(d.Ctx, id), os.RemoveAll(filepath.Join(d.CacheDir, "covers", id))); err != nil {
			log.Warnf("clear the cache of library %s: %v", id, err)
			return
		}
	}
	if len(ids) > 0 {
		backup.ClearStale(dirs)
	}
}

// favoritesChange is the library whose favorites a marks event changed, empty
// for any other event. reset is set when Sync favorites switched, which
// swaps the app's hearts for the service's or the other way round.
func favoritesChange(data any) (lib string, reset bool) {
	m, _ := data.(map[string]any)
	lib, _ = m["library"].(string)
	reset, _ = m["reset"].(bool)
	if _, fav := m["favorite"]; !fav && !reset {
		return "", false
	}
	return lib, reset && lib != ""
}

// An error, never an empty list: the cache deletes what an empty list no longer holds.
func localPlaylistTracks(ctx context.Context, id string) ([]source.Track, error) {
	svc := localPlaylists.Load()
	if svc == nil {
		return nil, errors.New("the local playlists aren't available")
	}
	p, err := svc.Get(ctx, id)
	return p.Tracks, err
}

func mostPlayedTracks(ctx context.Context) ([]source.Track, error) {
	h := historyStore.Load()
	if h == nil {
		return nil, errors.New("the play history isn't available")
	}
	top, err := h.Top(ctx, source.ItemTrack, math.MaxInt, false)
	out := make([]source.Track, 0, len(top))
	for _, c := range top {
		out = append(out, *c.Track)
	}
	return out, err
}

// countsComplete says whether the history's top list holds a server's own play
// counts. Ask before mostPlayedTracks, which starts the read.
func countsComplete(ctx context.Context, library string) bool {
	h := historyStore.Load()
	return h != nil && h.Counted(ctx, library)
}

// countedIn is the library whose play counts a history event moved, "" for none.
func countedIn(data any) string {
	m, _ := data.(map[string]any)
	if t, ok := m["track"].(source.Track); ok {
		return t.Library
	}
	lib, _ := m["library"].(string)
	return lib
}

// cacheStartWait is how long the first sync waits for a start that hangs.
var cacheStartWait = 30 * time.Second
