package main

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/queuesync"
)

// queueFlush bounds the last save while the daemon shuts down.
const queueFlush = 3 * time.Second

// The play queue is kept on the servers that hold one, to go on with it on
// another device.
func init() {
	addFeatureFunc(func() feature {
		var sync *queuesync.Sync
		return feature{
			register: func(r *ipc.Registry, _ *daemon) {
				registerQueueSync(r, func() *queuesync.Sync { return sync })
			},
			start: func(d *daemon) error {
				sync = queuesync.New(queuesync.Config{Player: d.Player, Libraries: d.Libraries.QueueStores,
					Path: filepath.Join(d.StateDir, "queuesync.json"), Metered: d.Metered.Metered})
				go sync.Run(d.Ctx)
				d.Bus.On(d.Ctx, func(_ string, data any) {
					switch v := data.(type) {
					case player.Status:
						sync.Status(v)
					case player.QueueSnapshot:
						sync.Queue(v)
					case player.Position:
						sync.Position(v)
					case map[string]any:
						forgetRemoved(sync, v)
					}
				}, player.TopicStatus, player.TopicQueue, player.TopicPosition, library.TopicLibraries)
				return nil
			},
			stop: func() {
				if sync == nil {
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), queueFlush)
				defer cancel()
				sync.Close(ctx)
			},
		}
	})
	queueCmd.AddCommand(queueTakeCmd)
}

// forgetRemoved takes the libraries events.
func forgetRemoved(s *queuesync.Sync, event map[string]any) {
	if id, ok := event["library"].(string); ok && event["type"] == "removed" {
		s.Forget(id)
	}
}

// registerQueueSync adds the methods; sync is nil outside the daemon.
func registerQueueSync(r *ipc.Registry, sync func() *queuesync.Sync) {
	r.Group("queue", queueSyncHandler(sync),
		ipc.MethodSpec{Name: "queue.remote", Read: true,
			Desc: "The play queue another device left on a source's server: {offer}, null for none"},
		ipc.MethodSpec{Name: "queue.takeRemote", Desc: "Replace the queue with the one saved on the source's server and go on where it stood",
			Params: []ipc.ParamSpec{ipc.Req("library", "")}},
	)
}

func queueSyncHandler(sync func() *queuesync.Sync) ipc.Handler {
	return func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := sync()
		if s == nil {
			w.RespondError(req.ID, "the play queue sync is not available")
			return
		}
		switch req.Method {
		case "queue.remote":
			offer, err := s.Offer(ctx)
			if err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			w.Respond(req.ID, remoteQueue{offer})
		case "queue.takeRemote":
			ipc.ReplyOK(w, req.ID, s.Take(ctx, ipc.Str(req.Params, "library")))
		}
	}
}

type remoteQueue struct {
	Offer *queuesync.Offer `json:"offer"`
}

var queueTakeCmd = &cobra.Command{
	Use:   "take",
	Short: "Go on with the queue another device left on a server",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		var got remoteQueue
		if err := call(true, "queue.remote", nil, &got); err != nil {
			return err
		}
		if got.Offer == nil {
			return errors.New("no queue from another device")
		}
		if err := call(true, "queue.takeRemote", map[string]any{"library": got.Offer.Library}, nil); err != nil {
			return err
		}
		return statusCall("player.status", nil)
	},
}
