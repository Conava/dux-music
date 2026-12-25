package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/recommend"
	"github.com/Conava/dux-music/core/internal/source"
)

// recommender is set once the feature started.
var recommender atomic.Pointer[recommend.Service]

func init() {
	var stop func()
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			recommend.Register(r, recommender.Load, func(_ context.Context, h *recommend.Home) { finishHome(d.Deps, h) })
		},
		start: func(d *daemon) error {
			svc := recommend.New(recommend.Config{
				History: historyStore.Load,
				Catalog: suggestible{catalog{d.Libraries}},
				Online: recommend.Online{
					Similar: servedSimilar(d.Libraries),
					Find:    findOnline(d.Libraries),
					Album:   onlineAlbum(d.Libraries),
				},
				Publish: d.Bus.Publish,
			})
			recommender.Store(svc)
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
				ev, _ := data.(map[string]any)
				// A deleted history must not go on shaping what is suggested.
				svc.Changed(topic == history.Topic && ev["type"] == "cleared")
			}, history.Topic, ipc.TopicReaction, library.TopicLibraries)
			return nil
		},
		stop: func() {
			if stop != nil {
				stop()
			}
		},
	})
	rootCmd.AddCommand(suggestionsCmd())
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
		if l.Enabled {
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

func (c suggestible) PlaylistGone(ctx context.Context, lib, id string) bool {
	svc := localPlaylists.Load()
	if lib != "" || svc == nil {
		return false
	}
	_, err := svc.Store.Get(ctx, id)
	return errors.Is(err, source.ErrNotFound)
}

func servedSimilar(libs *library.Manager) func(context.Context, source.Track) ([]source.Track, bool, error) {
	ask := serverSimilar(libs)
	return func(ctx context.Context, seed source.Track) ([]source.Track, bool, error) {
		src, err := libs.Get(seed.Library)
		if err != nil {
			return nil, false, nil
		}
		if _, ok := src.(source.SimilarTracks); !ok {
			return nil, false, nil
		}
		ts, err := ask(ctx, seed)
		for i := range ts {
			if ts[i].Library == "" {
				ts[i].Library = seed.Library
			}
		}
		if f, ok := src.(source.AIFilter); ok && err == nil {
			ts = f.LeaveOutAI(ctx, ts)
		}
		return ts, true, err
	}
}

// findOnline looks an artist up in the libraries with an online catalog.
func findOnline(libs *library.Manager) func(context.Context, string) (*source.Artist, error) {
	return func(ctx context.Context, name string) (*source.Artist, error) {
		srcs, err := libs.Working(ctx)
		if err != nil {
			return nil, err
		}
		for _, src := range srcs {
			c, ok := src.(source.OnlineCatalog)
			if !ok {
				continue
			}
			found, err := c.CatalogSearch(ctx, name, 5)
			if err != nil {
				return nil, err
			}
			for _, a := range found.Artists {
				if recommend.ArtistKey("", "", a.Name) == recommend.ArtistKey("", "", name) {
					a.Library = src.Library().ID
					return &a, nil
				}
			}
		}
		return nil, nil
	}
}

func onlineAlbum(libs *library.Manager) func(context.Context, string, string) (source.Album, bool, error) {
	return func(ctx context.Context, lib, id string) (source.Album, bool, error) {
		src, err := libs.Get(lib)
		if err != nil {
			return source.Album{}, false, nil
		}
		c, ok := src.(source.OnlineCatalog)
		if !ok {
			return source.Album{}, false, nil
		}
		a, err := c.CatalogAlbum(ctx, id)
		if errors.Is(err, source.ErrNotFound) {
			return source.Album{}, false, nil
		}
		return a, true, err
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
		Short: "Suggest an artist less, or hide them from suggestions and autoplay",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	for _, c := range []struct{ use, short, method, done string }{
		{"less", "Suggest an artist less for half a year", "recs.less", "Suggesting %s less\n"},
		{"hide", "Never suggest an artist or pick them in autoplay", "recs.hide", "Hid %s\n"},
		{"unhide", "Suggest a hidden artist again", "recs.unhide", "Showing %s again\n"},
		{"undo", "Take the last less or hide of an artist back", "recs.undo", "Took back the last choice about %s\n"},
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
	cmd.AddCommand(&cobra.Command{
		Use:   "hidden",
		Short: "List the hidden artists",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			var hidden []recommend.HiddenArtist
			if err := call(true, "recs.hidden", nil, &hidden); err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(hidden)
			}
			for _, a := range hidden {
				fmt.Println(a.Artist.Artist)
			}
			return nil
		},
	})
	return cmd
}
