package main

import (
	"context"
	"time"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/settings"
	"github.com/Conava/dux-music/core/internal/source"
)

const (
	// The checks read each followed artist daily, so a stored release is
	// current for longer than a day. Without them, Home reads again as often
	// as it rebuilds its shelf.
	releasesStale          = 36 * time.Hour
	releasesStaleUnchecked = 2 * time.Hour
)

// releaseStore is source.Env.Releases: the history, once it is open.
type releaseStore struct{ prefs *settings.Store }

func (releaseStore) ReleaseChecks(ctx context.Context, library string) (map[string]source.ReleaseCheck, error) {
	s := historyStore.Load()
	if s == nil {
		return nil, nil
	}
	return s.ReleaseChecks(ctx, library)
}

func (releaseStore) SeenReleases(ctx context.Context, library, artistID string, albums []source.Album) error {
	s := historyStore.Load()
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	return s.SeenReleases(ctx, library, artistID, albums)
}

func (r releaseStore) StaleAfter() time.Duration {
	if r.prefs.Get().CheckNewReleases {
		return releasesStale
	}
	return releasesStaleUnchecked
}

// runReleaseChecks runs the background checks for new releases until stop.
// watch waits for the first answer on whether the connection is metered.
func runReleaseChecks(ctx context.Context, bus *ipc.Bus, checker *history.Checker, watch func(context.Context, func(bool)) bool) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	bus.On(ctx, func(topic string, data any) {
		ev, _ := data.(map[string]any)
		lib, _ := ev["library"].(string)
		switch {
		case topic == ipc.TopicMarks:
			noteFollow(checker, lib, ev)
		case ev["type"] == "accountChanged":
			checker.AccountChanged(lib)
		default:
			checker.Wake()
		}
	}, ipc.TopicMarks, ipc.TopicSettings, library.TopicLibraries)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watch(ctx, func(bool) { checker.Wake() })
		checker.Run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// noteFollow passes a marks event on when it follows or unfollows artists.
func noteFollow(checker *history.Checker, library string, ev map[string]any) {
	followed, ok := ev["favorite"].(bool)
	if !ok || ev["kind"] != source.ItemArtist {
		return
	}
	ids, _ := ev["ids"].([]string)
	if id, ok := ev["id"].(string); ok {
		ids = append(ids, id)
	}
	for _, id := range ids {
		checker.Follow(library, id, followed)
	}
}
