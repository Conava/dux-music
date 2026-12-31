package main

import (
	"context"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Without the background checks, Home reads old releases again as often as it
// rebuilds its shelf.
const releasesStaleUnchecked = 2 * time.Hour

// releaseStore is source.Env.Releases: the history, once it is open.
type releaseStore struct{ prefs *settings.Store }

func (releaseStore) ReleaseChecks(ctx context.Context, library string) (map[string]source.ReleaseCheck, error) {
	s := historyStore.Load()
	if s == nil {
		return nil, nil
	}
	return s.ReleaseChecks(ctx, library)
}

func (releaseStore) Followed(ctx context.Context, library string) ([]string, error) {
	s := historyStore.Load()
	if s == nil {
		return nil, nil
	}
	return s.Followed(ctx, library)
}

func (releaseStore) SetFollowed(ctx context.Context, library string, ids []string) error {
	s := historyStore.Load()
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	return s.SetFollowed(ctx, library, ids)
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
		return 0 // the checks catch up by themselves, one artist at a time
	}
	return releasesStaleUnchecked
}

// newReleaseChecker rests while the checks are off or not confirmed, or the
// connection is metered. Once confirmed, the first check doesn't wait.
func newReleaseChecker(s *history.Store, sources func(context.Context) ([]source.Source, error), prefs *settings.Store, metered func() bool) *history.Checker {
	var checker *history.Checker
	unconfirmed := false // only read and written by the checker's own goroutine
	checker = history.NewChecker(s, sources, func() bool {
		p := prefs.Get()
		if !p.ServicesSeen {
			unconfirmed = true
		} else if unconfirmed {
			unconfirmed = false
			checker.Now()
		}
		return !p.Allows(settings.ReleaseChecks) || metered()
	})
	return checker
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
