package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/recommend"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func init() {
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			recommend.RegisterBlocks(r, recommender.Load, blocking{func() ipc.Deps { return d.Deps }})
		},
		start: func(d *daemon) error {
			startBlocking(&d.Deps)
			return nil
		},
	})
	rootCmd.AddCommand(blockCmd(), unblockCmd())
}

// startBlocking ties the blocks to hearts and pending changes. It runs before
// the first flush of those.
func startBlocking(deps *ipc.Deps) {
	deps.Hearted = func(ctx context.Context, ref source.Ref) {
		unblockHearted(context.WithoutCancel(ctx), *deps, ref)
	}
	deps.Dislikes = dislikeBook{}
	if deps.Marks != nil {
		deps.Marks.GaveUp = func(c pendingmarks.Change) { dislikeGivenUp(*deps, c) }
	}
}

// blockedEntry is what the queue passes over: blocked songs, and what
// auto-continue added before its artist was blocked.
func blockedEntry(it player.Item) bool {
	s := recommender.Load()
	return s != nil && (s.SongBlocked(it.Track.Ref()) || it.Auto && s.ArtistBlocked(it.Track))
}

// blocking is what a change of the blocks does to the rest of the daemon.
type blocking struct{ deps func() ipc.Deps }

// A dislike set on the service before the block isn't the block's to take back.
func (b blocking) Dislikes(ref source.Ref) bool {
	deps := b.deps()
	if !ipc.TakesDislikes(deps, ref.Library) {
		return false
	}
	// One the app set itself, and still has to take back, is the app's.
	if s := recommender.Load(); s != nil {
		if _, told := s.DislikeState(ref); told {
			return true
		}
	}
	src, err := deps.Libraries.Get(ref.Library)
	if err != nil {
		return false
	}
	known, ok := src.(source.KnownDislikes)
	return !ok || !known.KnownDisliked(ref.ID)
}

func (b blocking) Blocked(ctx context.Context, s history.BlockedSong, favorite bool) {
	deps := b.deps()
	ref := source.Ref{Library: s.Library, ID: s.ID}
	if err := ipc.Unfavorite(ctx, deps, ref, favorite); err != nil {
		log.Warnf("block: take the heart away: %v", err)
	}
	ipc.SettleDislike(deps, ref)
}

func (b blocking) Unblocked(_ context.Context, s history.BlockedSong) {
	ipc.SettleDislike(b.deps(), source.Ref{Library: s.Library, ID: s.ID})
}

func (b blocking) Changed(ctx context.Context, added source.Ref) {
	if err := b.deps().Player.BlocksChanged(ctx, added); err != nil {
		log.Warnf("block: playback: %v", err)
	}
}

// unblockHearted lifts the block of a song the user hearted.
func unblockHearted(ctx context.Context, deps ipc.Deps, ref source.Ref) {
	s := recommender.Load()
	if s == nil || !s.SongBlocked(ref) {
		return
	}
	if err := s.UnblockSong(ctx, ref); err != nil {
		log.Warnf("unblock a hearted song: %v", err)
		return
	}
	blocking{func() ipc.Deps { return deps }}.Changed(ctx, source.Ref{})
}

// dislikeGivenUp says so once and stops asking for it.
func dislikeGivenUp(deps ipc.Deps, c pendingmarks.Change) {
	svc := recommender.Load()
	if !c.Dislike || svc == nil {
		return
	}
	ref := source.Ref{Library: c.Library, ID: c.ID}
	want, has := svc.DislikeState(ref)
	var err error
	switch {
	case want:
		err = svc.ForgetDislike(deps.Ctx, ref)
	case !has:
		return
	default:
		err = svc.SetDisliked(deps.Ctx, ref, false, svc.Epoch())
	}
	if err != nil {
		log.Warnf("forget a dislike: %v", err)
	}
	deps.Bus.Publish(recommend.TopicBlocked, map[string]any{"type": "dislikeFailed", "library": c.Library, "disliked": want})
}

// dislikeBook reads the recommender only when asked: it exists only in the
// daemon.
type dislikeBook struct{}

func (dislikeBook) DislikeState(ref source.Ref) (want, has bool) {
	if s := recommender.Load(); s != nil {
		return s.DislikeState(ref)
	}
	return false, false
}

func (dislikeBook) OwedDislikes(library string) []source.Ref {
	if s := recommender.Load(); s != nil {
		return s.OwedDislikes(library)
	}
	return nil
}

func (dislikeBook) Epoch() int {
	if s := recommender.Load(); s != nil {
		return s.Epoch()
	}
	return 0
}

func (dislikeBook) SetDisliked(ctx context.Context, ref source.Ref, disliked bool, epoch int) error {
	if s := recommender.Load(); s != nil {
		return s.SetDisliked(ctx, ref, disliked, epoch)
	}
	return nil
}

// forgetDislikes is for a library that changed accounts.
func forgetDislikes(ctx context.Context, library string) {
	if s := recommender.Load(); s != nil {
		if err := s.ForgetDislikes(ctx, library); err != nil {
			log.Warnf("forget the old account's dislikes: %v", err)
		}
	}
}

func blockCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "block",
		Short: "Block the playing song: it never comes up by itself again",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			var st player.Status
			if err := call(true, "player.status", nil, &st); err != nil {
				return err
			}
			t := st.Track
			if t == nil {
				return errors.New("nothing is playing")
			}
			params := map[string]any{"library": t.Library, "id": t.ID, "title": t.Title, "artist": t.Artist, "favorite": t.Favorite}
			return report("blocked.addSong", params, "Blocked %s\n", t.Title)
		},
	}
	cmd.AddCommand(artistCmd("Keep an artist out of suggestions, autoplay and source shuffles", "blocked.addArtist", "Blocked %s\n"))
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the blocked songs and artists",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			var list recommend.Blocks
			if err := call(true, "blocked.list", nil, &list); err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(list)
			}
			for _, s := range list.Songs {
				fmt.Printf("song\t%s\t%s\t%s\t%s\n", s.Library, s.ID, s.Artist, s.Title)
			}
			for _, a := range list.Artists {
				fmt.Printf("artist\t%s\n", a.Artist.Artist)
			}
			return nil
		},
	})
	return cmd
}

func unblockCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unblock",
		Short: "Unblock a song or an artist",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "song <source> <id>",
		Short: "Unblock a song, by the library and id that block list shows",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return report("blocked.removeSong", map[string]any{"library": args[0], "id": args[1]}, "Unblocked %s\n", args[1])
		},
	}, artistCmd("Unblock an artist", "blocked.removeArtist", "Unblocked %s\n"))
	return cmd
}

func artistCmd(short, method, done string) *cobra.Command {
	return &cobra.Command{
		Use:   "artist <name>",
		Short: short,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := strings.Join(args, " ")
			return report(method, map[string]any{"artist": name}, done, name)
		},
	}
}

// report calls a method and says what was done.
func report(method string, params map[string]any, done, of string) error {
	if err := call(true, method, params, nil); err != nil {
		return err
	}
	if !jsonOutput {
		fmt.Printf(done, of)
	}
	return nil
}
