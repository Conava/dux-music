package main

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
)

// historyStore is set once the history has opened; nil while it is
// unavailable.
var historyStore atomic.Pointer[history.Store]

func init() {
	addFeatureFunc(func() feature {
		var closeHistory func()
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				history.Register(r, historyStore.Load, publishHistory(d))
			},
			start: func(d *daemon) error {
				s, err := history.Open(d.Ctx, filepath.Join(d.DataDir, "history.db"))
				if err != nil {
					log.Warnf("play history unavailable: %v", err)
					return nil
				}
				s.Server = d.Libraries.Server
				s.Sources = d.Libraries.Working
				s.Moves = d.Libraries.Store().AlbumMoves
				s.Recording = func() (bool, bool) { return d.Settings.Get().Recording() }
				s.Released = func() {
					if svc := recommender.Load(); svc != nil {
						svc.ReleasesChanged()
					}
				}
				s.Announce(d.Bus.Publish)
				s.Local = d.Libraries.LocalFollows
				historyStore.Store(s)
				d.Stats = s
				stop := recordListening(d.Bus, s)
				checker := newReleaseChecker(s, d.Libraries.Working, d.Settings, d.Metered.Metered)
				d.onNetwork = append(d.onNetwork, checker.NetworkChanged)
				stopChecks := runReleaseChecks(d.Ctx, d.Bus, checker, d.Metered.Watch)
				// The player has ended by the time of stop, so its last listen is in.
				closeHistory = func() {
					stopChecks()
					stop()
					if err := s.Close(); err != nil {
						log.Warnf("history: %v", err)
					}
				}
				scanned := make(chan struct{}, 1)
				scanned <- struct{}{}
				go followMoves(d, s, scanned)
				d.Bus.On(d.Ctx, func(_ string, data any) {
					// A scan or a change on disk may have merged albums.
					ev, _ := data.(map[string]any)
					switch ev["type"] {
					case "scanDone", "indexChanged":
						poke(scanned)
					case "accountChanged":
						lib, _ := ev["library"].(string)
						if err := s.ForgetServer(d.Ctx, lib); err != nil {
							log.Warnf("history: forget the old account's counts: %v", err)
						}
					}
				}, library.TopicLibraries)
				return nil
			},
			stop: func() {
				if closeHistory != nil {
					closeHistory()
				}
			},
		}
	})
}

const (
	// recordTimeout bounds one write, so a stuck database can't hang the shutdown.
	recordTimeout = 5 * time.Second
	// A failed write is tried again, in order, this often with these pauses.
	recordTries = 5
	// shutdownTimeout bounds all writes of a shutdown. One begun just before it
	// can still wait out SQLite's 5 s, and quitDaemon gives up after 10.
	shutdownTimeout = 3 * time.Second
)

var recordPause = 2 * time.Second

// recordListening stores the player's listens and the user's reactions until
// stop, which stores what is still pending.
func recordListening(bus *ipc.Bus, s *history.Store) (stop func()) {
	stopping := make(chan struct{})
	// live ends every write shutdownTimeout after stopping.
	live, end := context.WithCancel(context.Background())
	drain := bus.Keep(func(_ string, data any) {
		var write func(context.Context) error
		switch v := data.(type) {
		case player.Listen:
			write = func(ctx context.Context) error {
				stored, err := s.Record(ctx, v)
				// The first of the two events of a play: the history shows it at once.
				if stored && v.End == "" {
					bus.Publish(history.Topic, map[string]any{"type": "played", "track": v.Track, "playedAt": v.Start})
				}
				return err
			}
		case player.TurnedDown:
			write = func(ctx context.Context) error { return s.TurnedDown(ctx, v) }
		case ipc.Reaction:
			write = func(ctx context.Context) error { return s.React(ctx, v) }
		case ipc.PlaylistChange:
			write = func(ctx context.Context) error { return s.PlaylistEdited(ctx, v) }
		default:
			return
		}
		if err := retry(live, stopping, write); err != nil {
			log.Warnf("history: %v", err)
		}
	}, player.TopicListen, player.TopicTurnedDown, ipc.TopicReaction)
	return func() {
		close(stopping)
		deadline := time.AfterFunc(shutdownTimeout, end)
		drain()
		deadline.Stop()
		end()
	}
}

// retry calls write until it succeeds, recordTries times at most, and only
// once when stopping is closed. No write outlives live.
func retry(live context.Context, stopping <-chan struct{}, write func(context.Context) error) error {
	for try := 1; ; try++ {
		ctx, cancel := context.WithTimeout(live, recordTimeout)
		err := write(ctx)
		cancel()
		if err == nil || try == recordTries {
			return err
		}
		select {
		case <-stopping:
			return err
		case <-time.After(recordPause):
		}
	}
}

func poke(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// followMoves rewrites the plays of merged albums at start and after each
// scan, in the background: the history works meanwhile, with the old ids.
func followMoves(d *daemon, s *history.Store, scanned <-chan struct{}) {
	for {
		select {
		case <-d.Ctx.Done():
			return
		case <-scanned:
			if err := s.FollowMoves(d.Ctx); err != nil && d.Ctx.Err() == nil {
				log.Warnf("history: follow merged albums: %v", err)
			}
		}
	}
}
