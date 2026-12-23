package main

import (
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
)

// historyStore is set once the history has opened; nil while it is
// unavailable.
var historyStore atomic.Pointer[history.Store]

func init() {
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			history.Register(r, historyStore.Load, func(t string, v any) { d.Bus.Publish(t, v) })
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
			s.Announce(d.Bus.Publish)
			historyStore.Store(s)
			d.Stats = s
			go func() {
				<-d.Ctx.Done()
				s.Close()
			}()
			scanned := make(chan struct{}, 1)
			scanned <- struct{}{}
			go followMoves(d, s, scanned)
			d.Bus.On(d.Ctx, func(topic string, data any) {
				switch topic {
				case library.TopicLibraries:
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
					return
				}
				ev := data.(player.Played)
				if err := s.Add(d.Ctx, ev.Track, time.Unix(ev.PlayedAt, 0)); err != nil {
					log.Warnf("history: %v", err)
					return
				}
				d.Bus.Publish(history.Topic, map[string]any{"type": "played", "track": ev.Track, "playedAt": ev.PlayedAt})
			}, player.TopicPlayed, library.TopicLibraries)
			return nil
		},
	})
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
