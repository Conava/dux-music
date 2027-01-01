package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// listenResolver streams every track but "bad" and those broken since; the
// gone ones can't play any more.
type listenResolver struct {
	mu           sync.Mutex
	broken, gone map[string]bool
}

func (l *listenResolver) Stream(_ context.Context, ref source.Ref) (Stream, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ref.ID == "bad" || l.broken[ref.ID] {
		return Stream{}, errors.New("no stream")
	}
	return Stream{URL: "/music/" + ref.ID}, nil
}

func (l *listenResolver) Skip(ref source.Ref) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gone[ref.ID]
}

func (*listenResolver) Failed(source.Ref, func()) bool { return false }

func (l *listenResolver) set(broken, gone string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.broken, l.gone = map[string]bool{broken: true}, map[string]bool{gone: true}
}

// noBackend is a backend that doesn't start.
func noBackend(context.Context, string, string, []string, []string) (*process, error) {
	return nil, errors.New("no backend")
}

// refusingMPV answers like mpv but takes no file.
func refusingMPV(c net.Conn) {
	enc := json.NewEncoder(c)
	for req := range fakeRequests(c) {
		reply := map[string]any{"request_id": req.RequestID, "error": "success"}
		if req.Command[0] == "loadfile" {
			reply["error"] = "error running command"
		}
		_ = enc.Encode(reply)
	}
}

// listenRig is a player on playingMPV and what it told about its listens. It
// runs in a synctest bubble, so seconds cost nothing.
type listenRig struct {
	t      *testing.T
	p      *Player
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	res    *listenResolver

	mu      sync.Mutex
	counted []Listen
	ended   []Listen
	plays   int
	// playedAt is the time each play was told with, as scrobbled.
	playedAt   []int64
	turnedDown func(TurnedDown)
}

func newListenRig(t *testing.T, cfg Config) *listenRig {
	r := &listenRig{t: t, done: make(chan struct{})}
	r.res = &listenResolver{}
	cfg.Resolver = r.res
	cfg.Socket = filepath.Join(t.TempDir(), "mpv.sock")
	cfg.Publish = func(topic string, data any) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch topic {
		case TopicTurnedDown:
			if r.turnedDown != nil {
				r.turnedDown(data.(TurnedDown))
			}
		case TopicPlayed:
			r.plays++
			r.playedAt = append(r.playedAt, data.(Played).PlayedAt)
		case TopicListen:
			if l := data.(Listen); l.End == "" {
				r.counted = append(r.counted, l)
			} else {
				r.ended = append(r.ended, l)
			}
		}
	}
	r.p = New(cfg)
	useFake(r.p, playingMPV(""))
	r.ctx, r.cancel = context.WithCancel(context.Background())
	go func() {
		defer close(r.done)
		r.p.Run(r.ctx)
	}()
	return r
}

func (r *listenRig) ok(err error) {
	r.t.Helper()
	require.NoError(r.t, err)
	synctest.Wait()
}

// listen lets playback run for s seconds.
func (r *listenRig) listen(s int) {
	time.Sleep(time.Duration(s)*time.Second + 200*time.Millisecond)
	synctest.Wait()
}

func (r *listenRig) play(ids ...string) {
	r.t.Helper()
	list := tracks(ids...)
	for i := range list {
		list[i].Duration = fakeDuration
	}
	r.ok(r.p.Play(r.ctx, list, 0, Origin{Kind: "album", Library: "l", ID: "al", Name: "An album"}))
}

// playShort plays a track of the given length. The fake reports every file as
// fakeDuration long, so the length is set again after the load.
func (r *listenRig) playShort(length float64) {
	r.t.Helper()
	list := tracks("a")
	list[0].Duration = length
	r.ok(r.p.Play(r.ctx, list, 0, Origin{}))
	r.listen(0)
	r.on(func(p *Player) { p.dur = length })
}

func (r *listenRig) seek(pos float64) {
	r.t.Helper()
	r.ok(r.p.Seek(r.ctx, pos, false))
	r.listen(0)
}

// on runs fn on the player loop, as events of the backend are.
func (r *listenRig) on(fn func(p *Player)) {
	r.t.Helper()
	r.ok(r.p.do(r.ctx, func(context.Context) error { fn(r.p); return nil }))
}

// endFile is the backend ending the current file. A lined-up next one then
// starts from 0, which playingMPV only does when asked.
func (r *listenRig) endFile(reason string) {
	r.t.Helper()
	r.on(func(p *Player) {
		next := p.nextEntry
		p.handle(message{Event: "end-file", EntryID: p.curEntry, Reason: reason})
		if next == 0 {
			return
		}
		p.handle(message{Event: "start-file", EntryID: next})
		require.NoError(r.t, p.seek(r.ctx, 0, false, false))
		p.handle(message{Event: "file-loaded"})
	})
	r.listen(0)
}

// quit stops the player and returns a line per ended listen.
func (r *listenRig) quit() []string {
	r.cancel()
	<-r.done
	var out []string
	for _, l := range r.ended {
		line := fmt.Sprintf("%s %s>%s %.0fs", l.Track.ID, l.Began, l.End, math.Round(l.Heard))
		if l.Counted {
			line += " counted"
		}
		if l.Cast {
			line += " cast"
		}
		out = append(out, line)
	}
	return out
}

// Every way a listen begins and ends. Each case ends with the daemon quitting.
func TestEveryListenBeginsAndEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(r *listenRig)
		want []string
		// plays are the plays told to the scrobbler.
		plays int
	}{
		{name: "quit in the middle", do: func(r *listenRig) { r.play("a"); r.listen(5) },
			want: []string{"a picked>quit 5s"}},
		{name: "next", do: func(r *listenRig) { r.play("a", "b"); r.listen(5); r.ok(r.p.Next(r.ctx)); r.listen(3) },
			want: []string{"a picked>next 5s", "b next>quit 3s"}},
		{name: "previous", do: func(r *listenRig) {
			r.play("a", "b")
			r.ok(r.p.Jump(r.ctx, 1))
			r.listen(2)
			r.ok(r.p.Previous(r.ctx))
			r.listen(4)
		}, want: []string{"b picked>previous 2s", "a previous>quit 4s"}},
		{name: "previous that only restarts the track", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.Previous(r.ctx))
			r.listen(5)
		}, want: []string{"a picked>quit 10s"}},
		{name: "a jump in the queue", do: func(r *listenRig) {
			r.play("a", "b", "c")
			r.listen(5)
			r.ok(r.p.Jump(r.ctx, 2))
			r.listen(3)
		}, want: []string{"a picked>pick 5s", "c picked>quit 3s"}},
		{name: "another list", do: func(r *listenRig) { r.play("a"); r.listen(5); r.play("b"); r.listen(3) },
			want: []string{"a picked>pick 5s", "b picked>quit 3s"}},
		{name: "another list, staged without loading it", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.PlayShuffled(r.ctx, tracks("b"), Origin{}, StartStaged))
		}, want: []string{"a picked>pick 5s"}},
		{name: "a skip within a second is nothing", do: func(r *listenRig) {
			r.play("a", "b")
			r.ok(r.p.Next(r.ctx))
			r.listen(3)
		}, want: []string{"b next>quit 3s"}},
		{name: "played out into the next one", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(35)
			r.endFile("eof")
			r.listen(3)
		}, want: []string{"a picked>played 35s counted", "b auto>quit 3s"}, plays: 1},
		{name: "played out at the queue's end", do: func(r *listenRig) { r.play("a"); r.listen(35); r.endFile("eof") },
			want: []string{"a picked>played 35s counted"}, plays: 1},
		{name: "played out, and then played again", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.endFile("eof")
			r.ok(r.p.Resume(r.ctx))
			r.listen(3)
		}, want: []string{"a picked>played 5s", "a picked>quit 3s"}},
		{name: "a crossfade", do: func(r *listenRig) {
			r.on(func(p *Player) { p.opts.Crossfade = 2 })
			r.play("a", "b")
			r.listen(1)
			r.seek(50)
			r.listen(12)
		}, want: []string{"a picked>played 9s", "b auto>quit 4s"}},
		{name: "removed from the queue while playing", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.ok(r.p.Remove(r.ctx, 0))
			r.listen(3)
		}, want: []string{"a picked>removed 5s", "b auto>quit 3s"}},
		{name: "the only track removed", do: func(r *listenRig) { r.play("a"); r.listen(5); r.ok(r.p.Remove(r.ctx, 0)) },
			want: []string{"a picked>removed 5s"}},
		{name: "the queue cleared", do: func(r *listenRig) { r.play("a", "b"); r.listen(5); r.ok(r.p.Clear(r.ctx, false)) },
			want: []string{"a picked>removed 5s"}},
		{name: "the queue cleared around the playing track", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.ok(r.p.Clear(r.ctx, true))
			r.listen(5)
		}, want: []string{"a picked>quit 10s"}},
		{name: "its library removed", do: func(r *listenRig) { r.play("a"); r.listen(5); r.ok(r.p.DropLibrary(r.ctx, "l")) },
			want: []string{"a picked>removed 5s"}},
		{name: "stopped for good", do: func(r *listenRig) { r.play("a"); r.listen(5); r.ok(r.p.Stop(r.ctx)) },
			want: []string{"a picked>stopped 5s"}},
		{name: "stopped, then another track", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Next(r.ctx))
			r.listen(3)
		}, want: []string{"a picked>stopped 5s", "b next>quit 3s"}},
		{name: "stopped and resumed is one listen, counted once", do: func(r *listenRig) {
			r.play("a")
			r.listen(20)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Resume(r.ctx))
			r.listen(15)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Resume(r.ctx))
			r.listen(5)
		}, want: []string{"a picked>quit 41s counted"}, plays: 1},
		{name: "the backend fails the track", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.endFile("error")
			r.listen(3)
		}, want: []string{"a picked>failed 5s", "b auto>quit 3s"}},
		{name: "the next track can't be loaded", do: func(r *listenRig) {
			r.play("a", "bad")
			r.listen(5)
			require.Error(r.t, r.p.Next(r.ctx))
			synctest.Wait()
		}, want: []string{"a picked>next 5s"}},
		{name: "the player crashes and reloads", do: func(r *listenRig) {
			r.play("a")
			r.listen(20)
			r.on(func(p *Player) { require.NoError(r.t, p.proc.signal(os.Kill)) })
			r.listen(15)
		}, want: []string{"a picked>quit 35s counted"}, plays: 1},
		{name: "a new audio output", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.SetAudioOutput(r.ctx, "sink", []string{"PIPEWIRE_PROPS={}"}))
			r.listen(5)
		}, want: []string{"a picked>quit 10s"}},
		{name: "repeat one gives one per round", do: func(r *listenRig) {
			r.ok(r.p.SetRepeat(r.ctx, RepeatOne))
			r.play("a")
			r.listen(35)
			// the end of the track, then mpv looping to the start
			r.seek(59)
			r.seek(0)
			r.listen(5)
			time.Sleep(200 * time.Millisecond) // away from half a second
			r.seek(59)
			r.seek(0)
			r.listen(3)
		}, want: []string{"a picked>played 35s counted", "a auto>played 6s", "a auto>quit 3s"}, plays: 1},
		{name: "a counted track taken back to its start", do: func(r *listenRig) {
			r.play("a")
			r.listen(35)
			r.ok(r.p.Previous(r.ctx))
			r.listen(5)
		}, want: []string{"a picked>previous 35s counted", "a previous>quit 5s"}, plays: 1},
		{name: "half of a short track counts", do: func(r *listenRig) {
			r.playShort(20)
			r.listen(11)
		}, want: []string{"a picked>quit 11s counted"}, plays: 1},
		{name: "a counted short track taken back to its start", do: func(r *listenRig) {
			r.playShort(20)
			r.listen(12)
			r.ok(r.p.Previous(r.ctx))
			r.listen(5)
		}, want: []string{"a picked>previous 12s counted", "a previous>quit 5s"}, plays: 1},
		{name: "a counted short track taken back while stopped", do: func(r *listenRig) {
			r.playShort(20)
			r.listen(12)
			r.ok(r.p.Stop(r.ctx))
			r.seek(0)
			r.ok(r.p.Resume(r.ctx))
			r.listen(5)
		}, want: []string{"a picked>stopped 12s counted", "a previous>quit 5s"}, plays: 1},
		{name: "the cast device reporting an entry that is gone", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.play("a")
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 2, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 99, 4, false, -1))
		}, want: []string{"a picked>quit 4s cast"}},
		{name: "handed to a cast device and back", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 7, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 9, false, -1))
			r.ok(r.p.SetRemote(r.ctx, nil, true))
			r.listen(3)
		}, want: []string{"a picked>quit 12s cast"}},
		{name: "the cast device moving on at the end", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.play("a", "b")
			for _, pos := range []float64{1, 2, 3, 55} {
				r.ok(r.p.RemoteUpdate(r.ctx, 1, pos, false, -1))
			}
			r.ok(r.p.RemoteUpdate(r.ctx, 2, 0, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 2, 2, false, -1))
		}, want: []string{"a picked>played 3s cast", "b auto>quit 2s cast"}},
		{name: "a skip on the cast device", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.play("a", "b")
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 2, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 2, 0, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 2, 2, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 0, false, -1))
		}, want: []string{"a picked>next 2s cast", "b next>previous 2s cast"}},
		{name: "a sleep timer at the end of the track", do: func(r *listenRig) {
			r.play("a", "b")
			r.ok(r.p.SetSleep(r.ctx, SleepEndOfTrack, 0))
			r.listen(5)
			r.endFile("eof")
		}, want: []string{"a picked>played 5s"}},
		{name: "next past the queue's end continues it", do: func(r *listenRig) {
			r.on(func(p *Player) {
				p.cfg.Continue = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
					return tracks("d"), nil, nil
				}
			})
			r.play("a")
			r.listen(5)
			r.ok(r.p.Next(r.ctx))
			r.listen(3)
		}, want: []string{"a picked>next 5s", "d next>quit 3s"}},
		{name: "a new output with the track at its start again", do: func(r *listenRig) {
			r.play("a")
			r.listen(10)
			r.ok(r.p.Pause(r.ctx))
			r.seek(0)
			r.ok(r.p.SetAudioOutput(r.ctx, "sink", []string{"PIPEWIRE_PROPS={}"}))
		}, want: []string{"a picked>quit 10s"}},
		{name: "the same after the track began gaplessly", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.endFile("eof")
			r.listen(10)
			r.ok(r.p.Pause(r.ctx))
			r.seek(0)
			r.ok(r.p.SetAudioOutput(r.ctx, "sink", []string{"PIPEWIRE_PROPS={}"}))
		}, want: []string{"a picked>played 5s", "b auto>quit 10s"}},
		{name: "cast from the start of the track, and back at the start", do: func(r *listenRig) {
			r.play("a")
			r.listen(10)
			r.ok(r.p.Pause(r.ctx))
			r.seek(0)
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 2, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 0, false, -1))
			r.ok(r.p.SetRemote(r.ctx, nil, true))
			r.listen(3)
		}, want: []string{"a picked>quit 15s cast"}},
		{name: "resumed at the start after a stop", do: func(r *listenRig) {
			r.play("a")
			r.listen(10)
			r.seek(0)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Resume(r.ctx))
			r.listen(3)
		}, want: []string{"a picked>quit 14s"}},
		{name: "a counted track, stopped and replayed from the start", do: func(r *listenRig) {
			r.play("a")
			r.listen(40)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Previous(r.ctx))
			r.ok(r.p.Resume(r.ctx))
			r.listen(45)
		}, want: []string{"a picked>stopped 40s counted", "a previous>quit 45s counted"}, plays: 2},
		{name: "a counted track, replayed from the start on a cast", do: func(r *listenRig) {
			r.play("a")
			r.listen(40)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Previous(r.ctx))
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 1, false, -1))
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 2, false, -1))
		}, want: []string{"a picked>stopped 40s counted", "a previous>quit 2s cast"}, plays: 1},
		{name: "a counted track, restarted after the cast ended by itself", do: func(r *listenRig) {
			r.play("a")
			r.listen(40)
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.SetRemote(r.ctx, nil, false))
			r.ok(r.p.Previous(r.ctx))
			r.ok(r.p.Resume(r.ctx))
			r.listen(45)
		}, want: []string{"a picked>stopped 40s counted cast", "a previous>quit 45s counted"}, plays: 2},
		{name: "a seek by hand on the cast is no new round", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.SetRepeat(r.ctx, RepeatAll))
			r.play("a")
			for _, pos := range []float64{1, 2, 52} {
				r.ok(r.p.RemoteUpdate(r.ctx, 1, pos, false, -1))
			}
			r.ok(r.p.Seek(r.ctx, 5, false))
			for _, pos := range []float64{53, 6, 7} {
				r.ok(r.p.RemoteUpdate(r.ctx, 1, pos, false, -1))
			}
		}, want: []string{"a picked>quit 4s cast"}},
		{name: "repeat one on the cast with more queued gives one per round", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.SetRepeat(r.ctx, RepeatOne))
			r.play("a", "b")
			for _, pos := range []float64{1, 2, 55, 1, 2} {
				r.ok(r.p.RemoteUpdate(r.ctx, 1, pos, false, -1))
			}
		}, want: []string{"a picked>played 2s cast", "a auto>quit 1s cast"}},
		{name: "a cast position slipping back on a short track", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.SetRepeat(r.ctx, RepeatAll))
			list := tracks("a")
			list[0].Duration = 15
			r.ok(r.p.Play(r.ctx, list, 0, Origin{}))
			for _, pos := range []float64{1, 3, 5, 7, 6.9, 8} {
				r.ok(r.p.RemoteUpdate(r.ctx, 1, pos, false, -1))
			}
		}, want: []string{"a picked>quit 8s counted cast"}, plays: 1},
		{name: "the cast ending by itself, then another list", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.play("a")
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 2, false, -1))
			r.ok(r.p.SetRemote(r.ctx, nil, false))
			r.play("b")
			r.listen(3)
		}, want: []string{"a picked>stopped 2s cast", "b picked>quit 3s"}},
		{name: "one track on repeat all, cast", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.ok(r.p.SetRepeat(r.ctx, RepeatAll))
			r.play("a")
			for _, pos := range []float64{1, 2, 3, 55, 4, 5, 6, 56, 1, 2} {
				r.ok(r.p.RemoteUpdate(r.ctx, 1, pos, false, -1))
			}
		}, want: []string{"a picked>played 3s cast", "a auto>played 2s cast", "a auto>quit 1s cast"}},
		{name: "a track the source gave up on gives way to the next", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.res.set("", "a")
			r.on(func(p *Player) { _ = p.recheck(r.ctx) })
			r.listen(3)
		}, want: []string{"a picked>failed 5s", "b auto>quit 3s"}},
		{name: "a track the source gave up on, with nothing to follow", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.res.set("", "a")
			r.on(func(p *Player) { _ = p.recheck(r.ctx) })
		}, want: []string{"a picked>failed 5s"}},
		{name: "the track brought back paused fails", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.Stop(r.ctx))
			r.ok(r.p.Cue(r.ctx))
			r.endFile("error")
		}, want: []string{"a picked>failed 5s"}},
		{name: "no stream for the track taken up again", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.Stop(r.ctx))
			r.res.set("a", "")
			require.Error(r.t, r.p.Resume(r.ctx))
			synctest.Wait()
		}, want: []string{"a picked>failed 5s"}},
		{name: "the backend refuses the track taken up again", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.Stop(r.ctx))
			r.on(func(p *Player) {
				p.dropProc()
				useFake(p, refusingMPV)
			})
			require.Error(r.t, r.p.Resume(r.ctx))
			synctest.Wait()
		}, want: []string{"a picked>failed 5s"}},
		{name: "the backend doesn't come back for a new output", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.on(func(p *Player) { p.start = noBackend })
			require.Error(r.t, r.p.SetAudioOutput(r.ctx, "sink", []string{"PIPEWIRE_PROPS={}"}))
			synctest.Wait()
		}, want: []string{"a picked>failed 5s"}},
		{name: "the backend keeps crashing", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.on(func(p *Player) {
				p.restarts = slices.Repeat([]time.Time{time.Now()}, maxRestarts)
				require.NoError(r.t, p.proc.signal(os.Kill))
			})
			r.listen(0) // the exit is noticed after what the backend still sends
		}, want: []string{"a picked>failed 5s"}},
		{name: "a stop rule ending the cast", do: func(r *listenRig) {
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.play("a")
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 2, false, -1))
			r.ok(r.p.SetSleep(r.ctx, SleepEndOfTrack, 0))
			r.ok(r.p.RemoteRanOut(r.ctx, 1))
		}, want: []string{"a picked>played 2s cast"}},
		{name: "played out before the next one was lined up", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.on(func(p *Player) { p.nextEntry = 0 })
			r.endFile("eof")
			r.listen(3)
		}, want: []string{"a picked>played 5s", "b auto>quit 3s"}},
		{name: "failed before the next one was lined up", do: func(r *listenRig) {
			r.play("a", "b")
			r.listen(5)
			r.on(func(p *Player) { p.nextEntry = 0 })
			r.endFile("error")
			r.listen(3)
		}, want: []string{"a picked>failed 5s", "b auto>quit 3s"}},
		{name: "its library removed with more to play", do: func(r *listenRig) {
			list := tracks("a", "b")
			list[1].Library = "m"
			r.ok(r.p.Play(r.ctx, list, 0, Origin{}))
			r.listen(5)
			r.ok(r.p.DropLibrary(r.ctx, "l"))
			r.listen(3)
		}, want: []string{"a picked>removed 5s", "b auto>quit 3s"}},
		{name: "played out, then loaded paused again", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.endFile("eof")
			r.ok(r.p.Cue(r.ctx))
			r.ok(r.p.Resume(r.ctx))
			r.listen(3)
		}, want: []string{"a picked>played 5s", "a picked>quit 3s"}},
		{name: "a new output for a track that can't play any more", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.res.set("", "a")
			require.Error(r.t, r.p.SetAudioOutput(r.ctx, "sink", []string{"PIPEWIRE_PROPS={}"}))
			synctest.Wait()
		}, want: []string{"a picked>failed 5s"}},
		{name: "the backend refuses the stream held when the cast hands back", do: func(r *listenRig) {
			r.play("a")
			r.listen(5)
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.on(func(p *Player) {
				it, _ := p.queue.Current()
				p.keepStream(it, Stream{URL: "/music/a"})
				p.dropProc()
				useFake(p, refusingMPV)
			})
			require.Error(r.t, r.p.SetRemote(r.ctx, nil, true))
			synctest.Wait()
		}, want: []string{"a picked>failed 5s cast"}},
		{name: "a stop rule ending the cast, then continuing", do: func(r *listenRig) {
			r.on(func(p *Player) {
				p.cfg.Continue = func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error) {
					return tracks("d"), nil, nil
				}
			})
			r.ok(r.p.SetRemote(r.ctx, &fakeRemote{}, false))
			r.play("a")
			r.ok(r.p.RemoteUpdate(r.ctx, 1, 2, false, -1))
			r.ok(r.p.SetSleep(r.ctx, SleepEndOfTrack, 0))
			r.ok(r.p.RemoteRanOut(r.ctx, 1))
			r.ok(r.p.Continue(r.ctx, ContinueRandom))
			r.listen(3)
		}, want: []string{"a picked>played 2s cast", "d auto>quit 3s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newListenRig(t, Config{})
				defer r.cancel()
				tc.do(r)
				assert.Equal(t, strings.Join(tc.want, "\n"), strings.Join(r.quit(), "\n"))
				assert.Equal(t, tc.plays, r.plays, "plays told")
				for _, l := range r.counted {
					assert.Empty(t, l.End)
					assert.True(t, l.Counted)
				}
			})
		})
	}
}

// A listen starts when it is first heard, also hours after its track was
// loaded, and the scrobble says the same time.
func TestAListenStartsWhenItIsFirstHeard(t *testing.T) {
	for _, tc := range []struct {
		name string
		load func(t *testing.T) *listenRig
	}{
		{"shuffled paused", func(t *testing.T) *listenRig {
			r := newListenRig(t, Config{})
			list := tracks("a")
			list[0].Duration = fakeDuration
			r.ok(r.p.PlayShuffled(r.ctx, list, Origin{}, StartPaused))
			return r
		}},
		{"brought back paused after a restart", func(t *testing.T) *listenRig {
			state := filepath.Join(t.TempDir(), "state.json")
			r := newListenRig(t, Config{StatePath: state})
			r.play("a")
			r.quit()
			r = newListenRig(t, Config{StatePath: state})
			r.ok(r.p.Cue(r.ctx))
			return r
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := tc.load(t)
				defer r.cancel()
				time.Sleep(9 * time.Hour)
				heard := time.Now().Unix()
				r.ok(r.p.Resume(r.ctx))
				r.listen(35)
				r.ok(r.p.Pause(r.ctx))
				time.Sleep(time.Hour)
				r.quit()
				require.Len(t, r.ended, 1)
				assert.InDelta(t, heard, r.ended[0].Start, 1)
				assert.Equal(t, []int64{r.ended[0].Start}, r.playedAt)
			})
		})
	}
}

// The position a listen ended at is the file's end only when it got there.
func TestAListenPlayedOutEndsWhereItGot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		listen int
		to     float64
	}{
		{"at the end", 59, fakeDuration},
		{"a stream cut short", 5, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newListenRig(t, Config{})
				defer r.cancel()
				r.play("a")
				r.listen(tc.listen)
				r.endFile("eof")
				r.quit()
				require.Len(t, r.ended, 1)
				assert.Equal(t, EndPlayed, r.ended[0].End)
				assert.InDelta(t, tc.to, r.ended[0].To, 0.5)
			})
		})
	}
}

// A listen says what was played from where, how the track got into the queue
// and where in it the listening began and ended.
func TestAListenSaysWhereItCameFrom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newListenRig(t, Config{})
		defer r.cancel()
		r.play("a")
		r.ok(r.p.Enqueue(r.ctx, []source.Track{{Library: "l", ID: "b", Duration: fakeDuration}}, false))
		r.seek(20)
		r.listen(4)
		r.ok(r.p.SetShuffle(r.ctx, true))
		r.ok(r.p.Next(r.ctx))
		r.listen(3)
		r.quit()
		require.Len(t, r.ended, 2)
		a, b := r.ended[0], r.ended[1]
		assert.Equal(t, Origin{Kind: "album", Library: "l", ID: "al", Name: "An album"}, a.Origin)
		assert.False(t, a.Added || a.Auto || a.Shuffle)
		assert.InDelta(t, 0, a.From, 0.5)
		assert.InDelta(t, 24, a.To, 1)
		assert.InDelta(t, 4, a.Heard, 0.5, "a seek is not listening")
		assert.Equal(t, fakeDuration, a.Duration)
		assert.Equal(t, time.Now().Unix()-7, a.Start)
		assert.True(t, b.Added && b.Shuffle)
		assert.NotEqual(t, a.Seq, b.Seq)
	})
}

// A track queued from a shelf is listened to as from there, wherever it goes
// in the queue; the queue's own origin stays what it was.
func TestAQueuedTrackKeepsWhereItWasQueuedFrom(t *testing.T) {
	queueOrigin := Origin{Kind: "album", Library: "l", ID: "al", Name: "An album"}
	from := Origin{Kind: "track", Library: "l", ID: "q", Name: "Queued", Shelf: "discover"}
	queued := []source.Track{{Library: "l", ID: "q", Duration: fakeDuration}}
	for _, tc := range []struct {
		name string
		// do edits the queue "a b q" with a playing; restart quits and starts
		// again before q is played.
		do      func(r *listenRig)
		restart bool
		want    Origin
	}{
		{name: "added to the queue", want: from},
		{name: "moved", do: func(r *listenRig) { r.ok(r.p.Move(r.ctx, 2, 1)) }, want: from},
		{name: "removed and inserted again", do: func(r *listenRig) {
			r.ok(r.p.Remove(r.ctx, 2))
			r.ok(r.p.Insert(r.ctx, queued, 2))
		}, want: from},
		{name: "shuffled and back", do: func(r *listenRig) {
			r.ok(r.p.SetShuffle(r.ctx, true))
			r.ok(r.p.SetShuffle(r.ctx, false))
		}, want: from},
		{name: "after a restart", restart: true, want: from},
		{name: "removed and added again without saying where from", do: func(r *listenRig) {
			r.ok(r.p.Remove(r.ctx, 2))
			r.ok(r.p.Enqueue(r.ctx, queued, false))
		}, want: queueOrigin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := Config{StatePath: filepath.Join(t.TempDir(), "state.json")}
				r := newListenRig(t, cfg)
				defer func() { r.cancel() }()
				r.play("a", "b")
				r.ok(r.p.EnqueueFrom(r.ctx, queued, false, &from))
				if tc.do != nil {
					tc.do(r)
				}
				if tc.restart {
					r.quit()
					r = newListenRig(t, cfg)
					r.ok(r.p.Resume(r.ctx))
				}
				snap, err := r.p.Queue(r.ctx)
				require.NoError(t, err)
				got := snap.Origin
				got.Modified = false
				assert.Equal(t, queueOrigin, got)
				at := slices.IndexFunc(snap.Items, func(it Item) bool { return it.Track.ID == "q" })
				r.ok(r.p.Jump(r.ctx, at))
				r.listen(3)
				r.quit()
				last := r.ended[len(r.ended)-1]
				require.Equal(t, "q", last.Track.ID)
				last.Origin.Modified = false
				assert.Equal(t, tc.want, last.Origin)
				for _, l := range r.ended[:len(r.ended)-1] {
					assert.Empty(t, l.Origin.Shelf, l.Track.ID)
				}
			})
		})
	}
}

// What plays after a restart is told apart from what was picked.
func TestAListenAfterARestartIsRestored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := filepath.Join(t.TempDir(), "state.json")
		r := newListenRig(t, Config{StatePath: state})
		r.play("a", "b")
		r.listen(10)
		assert.Equal(t, []string{"a picked>quit 10s"}, r.quit())

		r = newListenRig(t, Config{StatePath: state})
		defer r.cancel()
		r.ok(r.p.Resume(r.ctx))
		r.listen(5)
		r.ok(r.p.Next(r.ctx))
		r.listen(3)
		assert.Equal(t, []string{"a restored>next 5s", "b next>quit 3s"}, r.quit())

		// A jump to the restored item is a pick like any other.
		r = newListenRig(t, Config{StatePath: state})
		r.ok(r.p.Jump(r.ctx, 1))
		r.listen(3)
		assert.Equal(t, []string{"b picked>quit 3s"}, r.quit())
	})
}
