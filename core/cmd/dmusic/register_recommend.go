package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/artists"
	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/match"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/recommend"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/similarartists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// recommender is set once the feature started.
var recommender atomic.Pointer[recommend.Service]

func init() {
	addFeatureFunc(func() feature {
		var stop func()
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				recommend.Register(r, recommender.Load, func(_ context.Context, h *recommend.Home) { finishHome(d.Deps, h) },
					func(ctx context.Context) { blocking{func() ipc.Deps { return d.Deps }}.Changed(ctx, source.Ref{}) })
			},
			start: func(d *daemon) error {
				may := asking{d.Settings.Get, d.Metered.Metered}
				svc := recommend.New(recommend.Config{
					History: historyStore.Load,
					Catalog: suggestible{catalog{d.Libraries}},
					Online: recommend.Online{
						MaySearch: maySearch(d.Libraries, may),
						Similar:   likeOnline(d.Libraries, may, servedSimilar(d.Libraries, may)),
						Artists:   listenedWith(may, similarArtists.Load),
						Find:      findOnline(d.Libraries, may),
						Genres:    knownGenres(may, artistService.Load),
						Playlists: serverPlaylists(d.Libraries, may),
					},
					Watched: d.Window.Running,
					Publish: d.Bus.Publish,
				})
				recommender.Store(svc)
				svc.SearchAll(may.allSources())
				// The queue and library shuffles ask from memory.
				if err := svc.Load(d.Ctx); err != nil {
					log.Warnf("recommendations: blocks: %v", err)
				}
				d.Libraries.SetBlocked(func(t source.Track) bool { return svc.SongBlocked(t.Ref()) || svc.ArtistBlocked(t) })
				ctx, cancel := context.WithCancel(d.Ctx)
				done := make(chan struct{})
				go func() {
					defer close(done)
					svc.Run(ctx)
				}()
				stop = func() {
					cancel()
					<-done
				}
				d.Bus.On(ctx, func(topic string, data any) {
					if topic == ipc.TopicSettings {
						svc.SearchAll(may.allSources())
						return
					}
					ev, _ := data.(map[string]any)
					followSuggestions(ctx, svc, topic, ev)
				}, history.Topic, ipc.TopicReaction, library.TopicLibraries, playlists.Topic, ipc.TopicSettings)
				return nil
			},
			stop: func() {
				if stop != nil {
					stop()
				}
			},
		}
	})
	rootCmd.AddCommand(suggestionsCmd())
}

// followSuggestions tells svc what changed. A play only counts once Home is
// next looked at, and the progress of a scan changes nothing.
func followSuggestions(ctx context.Context, svc *recommend.Service, topic string, ev map[string]any) {
	switch topic {
	case library.TopicLibraries:
		switch ev["type"] {
		case "scanDone":
			if changed, known := ev["changed"].(bool); known && !changed {
				return
			}
		case "indexChanged", "changed", "removed", "accountChanged":
		default:
			return
		}
		svc.LibrariesChanged(ctx, ev["type"] == "scanDone")
	case playlists.Topic:
		svc.PlaylistsChanged(ctx)
	case history.Topic:
		if ev["type"] == "cleared" {
			svc.Cleared()
			return
		}
		svc.Changed(false)
	default:
		svc.Changed(false)
	}
}

// asking says what may be asked for in the background. A server of the user's
// own needs no switch.
type asking struct {
	prefs   func() settings.Settings
	metered func() bool
}

func (a asking) ownServer() bool { return !a.metered() }
func (a asking) listenBrainz() bool {
	return !a.metered() && a.prefs().Allows(settings.SimilarArtists)
}
func (a asking) catalogs() bool {
	return !a.metered() && a.prefs().Allows(settings.CatalogLookups)
}

// allSources says whether the music of files and servers may be searched for in online catalogs.
func (a asking) allSources() bool { return a.prefs().Allows(settings.ImprovedDiscovery) }

// maySearch is for an online catalog's own artists, and with Improved discovery
// for those of files and servers too.
func maySearch(libs *library.Manager, may asking) func(string) bool {
	return func(lib string) bool { return onlineCatalog(libs, lib) != nil || may.allSources() }
}

// finishHome gives the items the favorites, play counts and availability of now.
func finishHome(d ipc.Deps, h *recommend.Home) {
	shelves := make([]source.Shelf, len(h.Shelves))
	for i, s := range h.Shelves {
		for _, it := range s.Items {
			shelves[i].Items = append(shelves[i].Items, it.ShelfItem)
		}
	}
	shelves = ipc.FinishShelves(d, shelves)
	for i, s := range h.Shelves {
		for j := range s.Items {
			s.Items[j].ShelfItem = shelves[i].Items[j]
		}
	}
}

// suggestible is the catalog without asking a server: libraries that aren't
// indexed have nothing to offer.
type suggestible struct{ catalog }

func (c suggestible) Libraries(ctx context.Context) ([]string, error) {
	all, err := c.libs.Store().Libraries(ctx)
	var out []string
	for _, l := range all {
		if l.Enabled && !c.libs.SignedOut(l.ID) {
			out = append(out, l.ID)
		}
	}
	return out, err
}

func (c suggestible) TracksByArtists(ctx context.Context, lib string, ids []string, limit int) ([]source.Track, error) {
	if !c.indexed(ctx, lib) {
		return nil, nil
	}
	return c.catalog.TracksByArtists(ctx, lib, ids, limit)
}

func (c suggestible) TracksByGenre(ctx context.Context, lib, genre string, limit int) ([]source.Track, error) {
	if !c.indexed(ctx, lib) {
		return nil, nil
	}
	return c.catalog.TracksByGenre(ctx, lib, genre, limit)
}

func (c suggestible) Albums(ctx context.Context, lib string) ([]source.Album, error) {
	return c.libs.Store().Albums(ctx, lib, "")
}

func (c suggestible) Songs(ctx context.Context, lib string) ([]source.Track, error) {
	return c.libs.Store().Songs(ctx, lib)
}

func (c suggestible) Favorites(ctx context.Context, lib string) (source.SearchResult, error) {
	return c.libs.Store().Favorites(ctx, lib)
}

// Present drops what a fully indexed library no longer has. An online catalog
// plays more than is saved of it, and one never read can't tell.
func (c suggestible) Present(ctx context.Context, tracks []source.Track) []source.Track {
	ids := map[string][]string{}
	for _, t := range tracks {
		ids[t.Library] = append(ids[t.Library], t.ID)
	}
	rows := map[string]map[string]source.Track{}
	whole := map[string]bool{}
	for lib, list := range ids {
		found, err := c.libs.Store().TracksByID(ctx, lib, list)
		if err != nil {
			log.Warnf("recommendations: tracks of %s: %v", lib, err)
		}
		rows[lib] = found
		src, srcErr := c.libs.Get(lib)
		_, online := src.(source.OnlineCatalog)
		whole[lib] = err == nil && c.indexed(ctx, lib) && srcErr == nil && !online
	}
	out := make([]source.Track, 0, len(tracks))
	for _, t := range tracks {
		if row, ok := rows[t.Library][t.ID]; ok {
			t = row
		} else if whole[t.Library] {
			continue
		}
		out = append(out, t)
	}
	return out
}

func (c suggestible) ArtistName(ctx context.Context, lib, id string) string {
	return c.libs.Store().ItemName(ctx, lib, source.ItemArtist, id)
}

func (c suggestible) Playlists(ctx context.Context) ([]source.Playlist, error) {
	svc := localPlaylists.Load()
	if svc == nil {
		return nil, nil
	}
	all, err := svc.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []source.Playlist
	for _, p := range source.Window(all, 0, maxPlaylists) {
		full, err := svc.Store.Get(ctx, p.ID)
		if err != nil {
			return out, err
		}
		out = append(out, source.Playlist{ID: full.ID, Name: full.Name, TrackCount: full.TrackCount, Tracks: source.Window(full.Tracks, 0, playlistSample)})
	}
	return out, nil
}

func (c suggestible) PlaylistGone(ctx context.Context, lib, id string) bool {
	svc := localPlaylists.Load()
	if lib != "" || svc == nil {
		return false
	}
	_, err := svc.Store.Get(ctx, id)
	return errors.Is(err, source.ErrNotFound)
}

func servedSimilar(libs *library.Manager, may asking) func(context.Context, source.Track, recommend.Spend) ([]source.Track, bool, error) {
	ask := serverSimilar(libs)
	return func(ctx context.Context, seed source.Track, spend recommend.Spend) ([]source.Track, bool, error) {
		src, err := libs.Get(seed.Library)
		if err != nil {
			return nil, false, nil
		}
		if _, ok := src.(source.SimilarTracks); !ok {
			return nil, false, nil
		}
		allowed := may.ownServer
		if _, online := src.(source.OnlineCatalog); online {
			allowed = may.catalogs
		}
		if !allowed() {
			return nil, false, nil
		}
		if err := spend(1); err != nil {
			return nil, false, err
		}
		ts, err := ask(ctx, seed)
		for i := range ts {
			if ts[i].Library == "" {
				ts[i].Library = seed.Library
			}
		}
		return ts, true, err
	}
}

// listenedWith are the artists ListenBrainz names.
func listenedWith(may asking, client func() *similarartists.Client) func(context.Context, string, string, recommend.Spend) ([]recommend.Similar, bool, error) {
	return func(ctx context.Context, name, mbid string, spend recommend.Spend) ([]recommend.Similar, bool, error) {
		c := client()
		if c == nil || !may.listenBrainz() {
			return nil, false, nil
		}
		requests := 1
		if mbid == "" {
			requests++ // MusicBrainz is asked for the id first
		}
		if err := spend(requests); err != nil {
			return nil, false, err
		}
		found, err := c.SimilarArtists(ctx, name, mbid)
		out := make([]recommend.Similar, len(found))
		for i, a := range found {
			out[i] = recommend.Similar(a)
		}
		return out, true, err
	}
}

// onlineCatalog is the library's when it has one.
func onlineCatalog(libs *library.Manager, lib string) source.OnlineCatalog {
	src, err := libs.Get(lib)
	if err != nil {
		return nil
	}
	c, _ := src.(source.OnlineCatalog)
	return c
}

// searchOnline asks the libraries with an online catalog until one has what
// pick looks for. The answer is false when none may be asked.
func searchOnline(ctx context.Context, libs *library.Manager, may asking, query string, spend recommend.Spend, pick func(source.Source, source.CatalogResult) bool) (bool, error) {
	if !may.catalogs() {
		return false, nil
	}
	srcs, err := libs.Working(ctx)
	if err != nil {
		return false, err
	}
	asked := false
	for _, src := range srcs {
		c, ok := src.(source.OnlineCatalog)
		if !ok {
			continue
		}
		if err := spend(1); err != nil {
			return false, err
		}
		asked = true
		found, err := c.CatalogSearch(ctx, query, 20)
		if err != nil {
			return false, err
		}
		if pick(src, found) {
			return true, nil
		}
	}
	return asked, nil
}

// likeOnline asks an online catalog about a song of a library without one, by
// title and artist. When none has the song, the library's own service answers.
func likeOnline(libs *library.Manager, may asking, own func(context.Context, source.Track, recommend.Spend) ([]source.Track, bool, error)) func(context.Context, source.Track, recommend.Spend) ([]source.Track, bool, error) {
	return func(ctx context.Context, seed source.Track, spend recommend.Spend) ([]source.Track, bool, error) {
		if onlineCatalog(libs, seed.Library) != nil || !may.allSources() {
			return own(ctx, seed, spend)
		}
		var there source.Track
		asked, err := searchOnline(ctx, libs, may, seed.Artist+" "+seed.Title, spend, func(src source.Source, found source.CatalogResult) bool {
			song := match.Parse(seed)
			for _, t := range found.Tracks {
				// Another length will do: what goes with one goes with the other.
				is := song.Compare(match.Parse(t))
				if is == match.Same || is == match.Maybe && there.ID == "" && !song.OtherVersion(match.Parse(t)) {
					there = t
					there.Library = src.Library().ID
				}
				if is == match.Same {
					break
				}
			}
			return there.ID != ""
		})
		if err != nil {
			return nil, false, err
		}
		if there.ID != "" {
			return own(ctx, there, spend)
		}
		ts, ok, err := own(ctx, seed, spend)
		return ts, ok || asked, err
	}
}

// findOnline looks an artist and their best known songs up in the libraries
// with an online catalog.
func findOnline(libs *library.Manager, may asking) func(context.Context, string, recommend.Spend) (*recommend.Found, bool, error) {
	return func(ctx context.Context, name string, spend recommend.Spend) (*recommend.Found, bool, error) {
		var out *recommend.Found
		key := recommend.ArtistKey("", "", name)
		asked, err := searchOnline(ctx, libs, may, name, spend, func(src source.Source, found source.CatalogResult) bool {
			for _, a := range found.Artists {
				if recommend.ArtistKey("", "", a.Name) != key {
					continue
				}
				a.Library = src.Library().ID
				out = &recommend.Found{Artist: a}
				for _, t := range found.Tracks {
					if t.ArtistID == a.ID || recommend.ArtistKey("", "", t.Artist) == key {
						t.Library = a.Library
						out.Songs = append(out.Songs, t)
					}
				}
				return true
			}
			return false
		})
		return out, asked, err
	}
}

// knownGenres are those MusicBrainz lists for artists, asked for with the
// artists like them.
func knownGenres(may asking, client func() *artists.Service) func(context.Context, []string, recommend.Spend) (map[string][]string, bool, error) {
	return func(ctx context.Context, names []string, spend recommend.Spend) (map[string][]string, bool, error) {
		c := client()
		if c == nil || !may.listenBrainz() {
			return nil, false, nil
		}
		if err := spend(1); err != nil {
			return nil, false, err
		}
		found, err := c.Genres(ctx, names, may.listenBrainz)
		// Nothing comes back when the question wasn't sent after all.
		return found, err == nil && found != nil, err
	}
}

const (
	// listedPlaylists are read of a library on a day at most.
	listedPlaylists = 6
	// A longer playlist holds a bit of everything.
	longPlaylist = 300
	// playlistPage is what a service sends of a playlist at once.
	playlistPage = 100
)

// serverPlaylists reads a few of a server's playlists that aren't known yet.
func serverPlaylists(libs *library.Manager, may asking) func(context.Context, string, func(string) bool, recommend.Spend) ([]source.Playlist, bool, error) {
	return func(ctx context.Context, lib string, known func(string) bool, spend recommend.Spend) ([]source.Playlist, bool, error) {
		src, err := libs.Get(lib)
		if err != nil {
			return nil, false, nil
		}
		lists, ok := src.(source.Playlists)
		allowed := may.ownServer
		if onlineCatalog(libs, lib) != nil {
			allowed = may.catalogs
		}
		if !ok || !allowed() {
			return nil, false, nil
		}
		if err := spend(1); err != nil {
			return nil, false, err
		}
		all, err := lists.Playlists(ctx)
		if err != nil {
			return nil, false, err
		}
		var out []source.Playlist
		for _, p := range all {
			if known(p.ID) || p.TrackCount > longPlaylist {
				continue
			}
			if len(out) == listedPlaylists {
				break
			}
			if err := spend(1 + max(p.TrackCount-1, 0)/playlistPage); err != nil {
				return out, true, err
			}
			full, err := lists.Playlist(ctx, p.ID)
			if err != nil {
				return out, true, err
			}
			full.Library = lib
			for i := range full.Tracks {
				full.Tracks[i].Library = lib
			}
			out = append(out, full)
		}
		return out, true, nil
	}
}

// autoplayTaste is what autoplay asks about its candidates; without the
// feature every track may play and weighs the same.
func autoplayTaste(ctx context.Context) recommend.Autoplay {
	if svc := recommender.Load(); svc != nil {
		return svc.Autoplay(ctx)
	}
	return recommend.Autoplay{Hidden: func(source.Track) bool { return false }}
}

func suggestionsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "suggestions",
		Short: "Manage the app's suggestions",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "refresh [shelf]",
		Short: "Draw new suggestions for Home, or for one shelf like discover",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var params map[string]any
			if len(args) > 0 {
				params = map[string]any{"shelf": args[0]}
			}
			if err := call(true, "recs.refresh", params, nil); err != nil {
				return err
			}
			if !jsonOutput {
				fmt.Println("Drew new suggestions")
			}
			return nil
		},
	})
	for _, c := range []struct{ use, short, method, done string }{
		{"less", "Suggest an artist less for half a year", "recs.less", "Suggesting %s less\n"},
		{"undo", "Take the last less or block of an artist back", "recs.undo", "Took back the last choice about %s\n"},
	} {
		cmd.AddCommand(&cobra.Command{
			Use:   c.use + " <artist>",
			Short: c.short,
			Args:  cobra.MinimumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				name := strings.Join(args, " ")
				if err := call(true, c.method, map[string]any{"artist": name}, nil); err != nil {
					return err
				}
				if !jsonOutput {
					fmt.Printf(c.done, name)
				}
				return nil
			},
		})
	}
	return cmd
}
