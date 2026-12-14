package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/ipc"
	"github.com/Conava/dux-player/core/internal/library"
	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/tagwrite"
)

// Only a track's heart or rating reaches the tag writer; the reset sent when
// Sync favorites switches has no item and must not crash the listener. A
// sync's batch comes from a server library, whose tags are never written.
func TestTrackMarkIgnoresEventsWithoutATrack(t *testing.T) {
	for name, tt := range map[string]struct {
		event                any
		ok, favorite, rating bool
	}{
		"heart":          {map[string]any{"library": "l", "kind": "track", "id": "t", "favorite": true}, true, true, false},
		"rating":         {map[string]any{"library": "l", "kind": "track", "id": "t", "rating": 4}, true, false, true},
		"album":          {map[string]any{"library": "l", "kind": "album", "id": "a", "favorite": true}, false, false, false},
		"a sync's batch": {map[string]any{"library": "l", "kind": "track", "ids": []string{"t"}, "favorite": true}, false, false, false},
		"reset":          {map[string]any{"library": "l", "reset": true}, false, false, false},
		"track, no id":   {map[string]any{"library": "l", "kind": "track", "favorite": true}, false, false, false},
		"another shape":  {"marks", false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			var ref source.Ref
			var fav, rating, ok bool
			assert.NotPanics(t, func() { ref, fav, rating, ok = trackMark(tt.event) })
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.favorite, fav)
			assert.Equal(t, tt.rating, rating)
			if tt.ok {
				assert.Equal(t, source.Ref{Library: "l", ID: "t"}, ref)
			}
		})
	}
}

// markedSource is a library whose marked tracks are two files that don't exist.
type markedSource struct {
	lib    source.Library
	listed *atomic.Int32
	dir    string
	// listing, when set, holds MarkedFiles until it is closed.
	listing chan struct{}
}

func (s *markedSource) Library() source.Library { return s.lib }
func (s *markedSource) Track(context.Context, string) (source.Track, error) {
	return source.Track{}, nil
}
func (s *markedSource) StreamURL(context.Context, string) (string, error) { return "", nil }
func (s *markedSource) Close() error                                      { return nil }
func (s *markedSource) TrackFile(context.Context, string) (tagwrite.Item, error) {
	return tagwrite.Item{}, nil
}
func (s *markedSource) MarkedFiles(context.Context) ([]tagwrite.Item, error) {
	s.listed.Add(1)
	if s.listing != nil {
		<-s.listing
	}
	mark := tagwrite.Mark{Favorite: true, Rating: 4}
	fields := tagwrite.Fields{Favorite: true, Rating: true}
	return []tagwrite.Item{
		{Path: filepath.Join(s.dir, "a.flac"), Mark: mark, Fields: fields},
		{Path: filepath.Join(s.dir, "b.flac"), Mark: mark, Fields: fields},
	}, nil
}

type marksRig struct {
	handler ipc.Handler
	libs    *library.Manager
	w       *tagwrite.Writer
	lib     string
	listed  *atomic.Int32
	listing chan struct{}
	events  chan map[string]any
}

// newMarksRig runs the real handler over a real library store and writer. With
// run false the writer never starts, so a queued pass stays running; with
// hold the library's listing waits until rig.listing is closed.
func newMarksRig(t *testing.T, run, hold bool) *marksRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	rig := &marksRig{listed: &atomic.Int32{}, events: make(chan map[string]any, 16)}
	if hold {
		rig.listing = make(chan struct{})
	}
	dir := t.TempDir()
	rig.libs = library.NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return &markedSource{lib: l, listed: rig.listed, dir: dir, listing: rig.listing}, nil
	}}, source.Env{})
	t.Cleanup(rig.libs.Close)
	require.NoError(t, rig.libs.Load(ctx))
	lib, err := rig.libs.Add(ctx, "fake", "Music", map[string]any{}, nil)
	require.NoError(t, err)
	rig.lib = lib.ID
	rig.w = tagwrite.New(func(topic string, data any) {
		if m, ok := data.(map[string]any); ok && topic == tagwrite.Topic {
			rig.events <- m
		}
	})
	if run {
		go rig.w.Run(ctx)
	}
	rig.handler = markFilesHandler(func() *tagwrite.Writer { return rig.w }, func() *library.Manager { return rig.libs })
	return rig
}

func (r *marksRig) setWrite(t *testing.T, on bool) {
	t.Helper()
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	req := ipc.Request{ID: 1, Method: "marks.setWriteToFiles", Params: map[string]any{"library": r.lib, "enabled": on}}
	go r.handler(context.Background(), duxipc.NewConnWriter(server), req)
	var resp struct {
		Error string `json:"error"`
	}
	require.NoError(t, client.SetReadDeadline(time.Now().Add(5*time.Second)))
	require.NoError(t, json.NewDecoder(bufio.NewReader(client)).Decode(&resp))
	require.Empty(t, resp.Error)
}

// wait polls cond; the pass runs in the background by design.
func wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	require.Eventually(t, cond, 5*time.Second, 5*time.Millisecond, what)
}

// Switching the writing on writes the marks set earlier, by itself, and
// reports the pass on the markFiles topic.
func TestSwitchingOnWritesExistingMarks(t *testing.T) {
	rig := newMarksRig(t, true, false)
	rig.setWrite(t, true)
	var done map[string]any
	timeout := time.After(5 * time.Second)
	for done == nil {
		select {
		case ev := <-rig.events:
			if ev["type"] == "done" {
				done = ev
			}
		case <-timeout:
			require.FailNow(t, "no finished pass reported")
		}
	}
	job, _ := done["job"].(tagwrite.Job)
	assert.Equal(t, tagwrite.Job{Library: rig.lib, Total: 2, Done: 2, Failed: 2}, job)
	assert.EqualValues(t, 1, rig.listed.Load())
}

// Only an off-to-on switch starts a pass, and none is running at the time.
func TestSwitchStartsNoPassWhenAlreadyOnOrTurningOff(t *testing.T) {
	rig := newMarksRig(t, true, false)
	rig.setWrite(t, false)
	time.Sleep(100 * time.Millisecond)
	require.EqualValues(t, 0, rig.listed.Load())
	rig.setWrite(t, true)
	wait(t, "first pass done", func() bool { return rig.w.Status().Last != nil })
	rig.setWrite(t, true)
	rig.setWrite(t, false)
	time.Sleep(100 * time.Millisecond)
	assert.EqualValues(t, 1, rig.listed.Load())
}

// A pass that is running keeps going, also while it still lists the library's
// marks: the switch succeeds, no second one starts and none reports a failure.
func TestSwitchOnWhileAPassRunsStartsNoSecond(t *testing.T) {
	for name, tt := range map[string]struct{ run, hold bool }{
		"queued":  {run: false},
		"listing": {run: true, hold: true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newMarksRig(t, tt.run, tt.hold)
			rig.setWrite(t, true)
			wait(t, "pass running", func() bool { return rig.listed.Load() == 1 && (tt.hold || rig.w.Status().Job != nil) })
			rig.setWrite(t, false)
			rig.setWrite(t, true)
			if tt.hold {
				close(rig.listing)
				wait(t, "pass done", func() bool { return rig.w.Status().Last != nil })
			}
			time.Sleep(100 * time.Millisecond)
			assert.EqualValues(t, 1, rig.listed.Load())
			assert.True(t, tagwrite.Enabled(context.Background(), rig.libs, rig.lib))
			for len(rig.events) > 0 {
				assert.NotEqual(t, "failed", (<-rig.events)["type"])
			}
		})
	}
}
