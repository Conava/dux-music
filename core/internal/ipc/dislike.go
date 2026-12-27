package ipc

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/pendingmarks"
	"github.com/Conava/dux-music/core/internal/source"
)

// DislikeBook knows which songs their accounts should dislike and which ones
// were told so.
type DislikeBook interface {
	DislikeState(ref source.Ref) (want, has bool)
	OwedDislikes(library string) []source.Ref
	// Epoch and SetDisliked record what an account was told, unless it was
	// signed out of in between.
	Epoch() int
	SetDisliked(ctx context.Context, ref source.Ref, disliked bool, epoch int) error
}

// TakesDislikes says whether a library's account can be told of dislikes.
func TakesDislikes(deps Deps, lib string) bool {
	src, err := deps.Libraries.Get(lib)
	if err != nil {
		return false
	}
	_, ok := src.(source.Dislikes)
	return ok
}

// SettleDislike has a track's account told where it may be behind. It is sent
// the way hearts are: in the background, and later when the service can't be
// reached. With Sync favorites off it waits for that to be turned on.
func SettleDislike(deps Deps, ref source.Ref) {
	if deps.Dislikes == nil || deps.Marks == nil || !deps.Libraries.SyncFavorites(ref.Library) {
		return
	}
	// A dislike that is wanted is sent even when noted as told: a removal
	// whose answer got lost may have arrived.
	if want, has := deps.Dislikes.DislikeState(ref); (want || has) && queueDislike(deps, ref) {
		go FlushMarks(deps.Ctx, deps)
	}
}

// queueOwedDislikes queues what a library's account is behind on, once Sync
// favorites was switched on. Nothing else compares the two.
func queueOwedDislikes(deps Deps, lib string) {
	if deps.Dislikes == nil || deps.Marks == nil || !TakesDislikes(deps, lib) {
		return
	}
	var owed []pendingmarks.Change
	for _, ref := range deps.Dislikes.OwedDislikes(lib) {
		owed = append(owed, pendingmarks.Change{Library: lib, Kind: source.ItemTrack, ID: ref.ID, Dislike: true})
	}
	if err := deps.Marks.AddPaced(owed); err != nil {
		log.Warnf("queue the owed dislikes of %s: %v", lib, err)
	}
}

func queueDislike(deps Deps, ref source.Ref) bool {
	err := deps.Marks.Add(pendingmarks.Change{Library: ref.Library, Kind: source.ItemTrack, ID: ref.ID, Dislike: true})
	if err != nil {
		log.Warnf("queue a dislike: %v", err)
	}
	return err == nil
}

// lost says that a request may have arrived although it failed: it was on its
// way when the answer stopped coming.
func lost(err error) bool {
	var op *net.OpError
	var dns *net.DNSError
	if errors.Is(err, source.ErrNoConnection) || errors.As(err, &dns) || errors.As(err, &op) && op.Op == "dial" {
		return false
	}
	var timeout net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &timeout)
}

// accountHearted notes that a heart or its removal reached the account, where
// either one replaces a dislike.
func accountHearted(ctx context.Context, deps Deps, lib, kind, id string) {
	if deps.Dislikes == nil || kind != source.ItemTrack || !deps.Libraries.SyncFavorites(lib) {
		return
	}
	if err := deps.Dislikes.SetDisliked(ctx, source.Ref{Library: lib, ID: id}, false, deps.Dislikes.Epoch()); err != nil {
		log.Warnf("note a dislike: %v", err)
	}
}

// tellDislike sends what brings the account in line with what is blocked. It
// reads that at the moment of sending, and again afterwards for a change made
// meanwhile.
func tellDislike(ctx context.Context, deps Deps, ref source.Ref) error {
	book := deps.Dislikes
	if book == nil || !deps.Libraries.SyncFavorites(ref.Library) {
		return nil
	}
	sent := false
	for range 3 {
		want, has := book.DislikeState(ref)
		if want == has && (!want || sent) {
			return nil
		}
		src, err := deps.Libraries.Get(ref.Library)
		if err != nil {
			return err
		}
		account, ok := src.(source.Dislikes)
		if !ok {
			return nil
		}
		epoch := book.Epoch()
		if !want && hearted(ctx, deps, ref) {
			// The heart took the dislike's place. Saying it again settles a
			// dislike that arrived after it.
			f, err := deps.Libraries.FavoritesFor(ref.Library)
			if err == nil {
				err = f.SetFavorite(ctx, source.ItemTrack, ref.ID, true)
			}
			if err != nil {
				return err
			}
		} else {
			// Noted first, and kept when the answer gets lost: taking back a
			// dislike that never arrived is better than leaving one.
			if want {
				err = book.SetDisliked(ctx, ref, true, epoch)
			}
			if err == nil {
				err = account.SetDislike(ctx, ref.ID, want)
			}
			if err != nil {
				if want && !has && !lost(err) {
					_ = book.SetDisliked(context.WithoutCancel(ctx), ref, false, epoch)
				}
				return err
			}
		}
		if err := book.SetDisliked(ctx, ref, want, epoch); err != nil {
			return err
		}
		sent = true
	}
	return nil
}

func hearted(ctx context.Context, deps Deps, ref source.Ref) bool {
	t := []source.Track{{Library: ref.Library, ID: ref.ID}}
	deps.Libraries.Refresh(ctx, t)
	return t[0].Favorite
}

// Unfavorite takes a track's heart away without waiting for its service, if it
// has one; seen says the client showed it with one.
func Unfavorite(ctx context.Context, deps Deps, ref source.Ref, seen bool) error {
	// A heart may be on its way that the app doesn't show yet.
	onItsWay := deps.Marks != nil && deps.Marks.Taken(ref.Library, source.ItemTrack, ref.ID)
	if !seen && !onItsWay && !hearted(ctx, deps, ref) {
		return nil
	}
	off := false
	queued := deps.Marks != nil && deps.Libraries.Server(ref.Library) && deps.Libraries.SyncFavorites(ref.Library)
	if !queued {
		f, err := deps.Libraries.FavoritesFor(ref.Library)
		if err == nil {
			err = f.SetFavorite(ctx, source.ItemTrack, ref.ID, false)
		}
		if err != nil {
			return err
		}
	}
	applyMark(ctx, deps, map[string]any{"library": ref.Library, "kind": source.ItemTrack, "id": ref.ID, "favorite": false}, &off, nil)
	deps.Bus.Publish(TopicReaction, Reaction{Library: ref.Library, Kind: source.ItemTrack, ID: ref.ID, Favorite: &off, Told: time.Now()})
	// Queued once the app shows it: a flush reads the heart from there.
	if queued {
		if err := deps.Marks.Add(pendingmarks.Change{Library: ref.Library, Kind: source.ItemTrack, ID: ref.ID, Favorite: &off}); err != nil {
			return err
		}
		go FlushMarks(deps.Ctx, deps)
	}
	return nil
}
