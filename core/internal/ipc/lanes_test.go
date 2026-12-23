package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
)

// laneRig is a server whose methods answer at once, except those held.
type laneRig struct {
	conn    net.Conn
	replies chan int
	hold    map[string]chan struct{}
	mu      sync.Mutex
	sent    int
}

func newLaneRig(t *testing.T, held []string, methods ...MethodSpec) *laneRig {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	rig := &laneRig{replies: make(chan int, 1024), hold: map[string]chan struct{}{}}
	for _, m := range held {
		rig.hold[m] = make(chan struct{})
	}
	r := NewRegistry()
	r.Group("t", func(ctx context.Context, w *ConnWriter, req Request) {
		if c := rig.hold[req.Method]; c != nil {
			select {
			case <-c:
			case <-ctx.Done():
			}
		}
		w.Respond(req.ID, true)
	}, methods...)
	srv := NewServer(r, NewBus())
	require.NoError(t, srv.Listen())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = srv.Serve(ctx) }()
	c, err := net.Dial("unix", srv.SocketPath())
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	rig.conn = c
	rd := bufio.NewScanner(c)
	require.True(t, rd.Scan(), "handshake")
	go func() {
		for rd.Scan() {
			var resp struct {
				ID int `json:"id"`
			}
			if json.Unmarshal(rd.Bytes(), &resp) == nil {
				rig.replies <- resp.ID
			}
		}
	}()
	return rig
}

func (r *laneRig) send(t require.TestingT, method, library string) int {
	r.sent++
	line, err := json.Marshal(Request{ID: r.sent, Method: method, Params: map[string]any{"library": library}})
	require.NoError(t, err)
	_, err = r.conn.Write(append(line, '\n'))
	require.NoError(t, err)
	return r.sent
}

// answered waits for the replies of exactly these requests, in any order.
func (r *laneRig) answered(t require.TestingT, ids ...int) {
	var got []int
	timeout := time.After(testenv.Wait)
	for range ids {
		select {
		case id := <-r.replies:
			got = append(got, id)
		case <-timeout:
			require.FailNowf(t, "no reply", "got %v, want %v", got, ids)
		}
	}
	assert.ElementsMatch(t, ids, got)
}

// A favorite that hangs on its server holds back only what depends on it.
func TestAHangingWriteHoldsUpOnlyWhatDependsOnIt(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newLaneRig(t, []string{"marks.setFavorite"},
		MethodSpec{Name: "marks.setFavorite"}, MethodSpec{Name: "player.pause"}, MethodSpec{Name: "player.seek"},
		MethodSpec{Name: "catalog.album", Read: true}, MethodSpec{Name: "playlists.get", Read: true},
		MethodSpec{Name: "browse.album", Read: true}, MethodSpec{Name: "browse.cover", Read: true})

	s.Step("playback commands and page reads answer while the favorite hangs")
	fav := rig.send(s, "marks.setFavorite", "a")
	dependent := rig.send(s, "browse.album", "a")
	free := []int{
		rig.send(s, "player.pause", ""), rig.send(s, "player.seek", ""),
		rig.send(s, "catalog.album", "a"), rig.send(s, "playlists.get", "a"),
		rig.send(s, "browse.album", "b"), rig.send(s, "browse.cover", "a"),
	}
	rig.answered(s, free...)

	s.Step("the library's own pages wait for the favorite")
	close(rig.hold["marks.setFavorite"])
	rig.answered(s, fav, dependent)
}

// Covers that pile up, waiting for the decoder, delay neither the next command
// nor the next page.
func TestSlowCoversDoNotDelayACommandOrAPage(t *testing.T) {
	rig := newLaneRig(t, []string{"browse.cover"},
		MethodSpec{Name: "browse.cover", Read: true}, MethodSpec{Name: "browse.album", Read: true},
		MethodSpec{Name: "player.pause"})
	for range 3 * maxReads {
		rig.send(t, "browse.cover", "a")
	}
	rig.answered(t, rig.send(t, "player.pause", ""), rig.send(t, "browse.album", "a"))
	close(rig.hold["browse.cover"])
}

// What waits for what: a client relies on the order wherever this says true.
func TestLaneOrder(t *testing.T) {
	p := func(kv ...string) map[string]any {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	a, b := p("library", "a"), p("library", "b")
	// Methods not in the table are these two.
	reads := map[string]bool{"new.read": true}
	for _, tc := range []struct {
		first  string
		params map[string]any
		then   string
		with   map[string]any
		waits  bool
	}{
		{"marks.setFavorite", a, "player.pause", nil, false},
		{"marks.setFavorite", a, "queue.list", nil, false},
		{"marks.setFavorite", a, "marks.setRating", a, true},
		{"marks.setFavorite", a, "marks.setRating", b, false},
		{"marks.setFavorite", a, "marks.favorites", nil, true},
		{"marks.setRating", a, "browse.tracks", a, true},
		{"marks.setRating", a, "browse.search", b, false},
		{"marks.setRating", a, "browse.cover", a, false},
		{"marks.setWriteToFiles", a, "libraries.list", nil, true},
		{"marks.writeFiles", a, "marks.fileStatus", nil, true},
		{"queue.clear", nil, "queue.add", nil, true},
		{"queue.add", nil, "queue.list", nil, true},
		{"player.play", nil, "player.status", nil, true},
		{"player.pause", nil, "player.toggle", nil, true},
		{"queue.add", nil, "localPlaylists.saveQueue", nil, true},
		{"playlists.update", a, "playlists.get", a, true},
		{"playlists.create", a, "playlists.list", a, true},
		{"playlists.update", a, "playlists.get", b, false},
		{"playlists.update", a, "queue.add", p("playlist", "a:1"), true},
		{"playlists.update", a, "queue.add", p("tracks", "a:1"), false},
		{"playlists.update", a, "player.pause", nil, false},
		{"localPlaylists.add", nil, "localPlaylists.get", nil, true},
		{"localPlaylists.add", nil, "localPlaylists.play", nil, true},
		{"localPlaylists.add", nil, "player.shuffleFrom", p("from", "playlist"), true},
		{"libraries.setEnabled", a, "libraries.list", nil, true},
		{"libraries.setEnabled", a, "browse.albums", a, true},
		{"libraries.setEnabled", a, "browse.albums", b, false},
		{"libraries.setOptions", a, "catalog.search", a, true},
		{"libraries.scan", a, "libraries.list", nil, true},
		{"libraries.update", a, "player.pause", nil, false},
		{"libraries.add", nil, "libraries.list", nil, true},
		{"libraries.add", nil, "browse.albums", b, false},
		{"libraries.retry", a, "libraries.list", nil, false},
		{"libraries.retry", a, "libraries.retry", a, true},
		{"libraries.windowSignIn", nil, "libraries.windowSignInState", nil, true},
		{"libraries.windowSignIn", nil, "libraries.windowSignInCancel", nil, true},
		{"settings.set", nil, "settings.get", nil, true},
		{"settings.set", nil, "player.status", nil, true},
		{"history.clear", nil, "history.list", nil, true},
		{"cache.removeRule", a, "cache.status", nil, true},
		{"cache.removeRule", a, "player.pause", nil, false},
		{"cache.removeRule", a, "browse.album", a, false},
		{"save.item", nil, "save.state", nil, true},
		{"devices.select", nil, "devices.list", nil, true},
		{"devices.select", nil, "player.pause", nil, false},
		{"lyrics.choose", a, "lyrics.get", a, true},
		{"lyrics.setOffset", nil, "lyrics.setOffset", nil, true},
		{"lyrics.choose", a, "player.next", nil, false},
		{"player.next", nil, "lyrics.get", nil, true},
		{"scrobble.connect", nil, "scrobble.status", nil, true},
		{"subscribe", nil, "unsubscribe", nil, true},
		{"marks.setFavorite", a, "daemon.quit", nil, true},
		{"marks.setFavorite", a, "ping", nil, false},
		{"daemon.restart", nil, "player.pause", nil, true},
		{"daemon.restart", nil, "ping", nil, true},
		{"marks.setFavorite", a, "new.write", nil, true},
		{"new.write", nil, "player.pause", nil, true},
		{"marks.setFavorite", a, "new.read", nil, true},
		{"new.read", nil, "player.pause", nil, false},
	} {
		var o order
		o.enter(tc.first, tc.params, reads[tc.first])
		wait, _ := o.enter(tc.then, tc.with, reads[tc.then])
		assert.Equal(t, tc.waits, len(wait) > 0, "%s %v then %s %v", tc.first, tc.params, tc.then, tc.with)
	}
}

func TestAFinishedWriteHoldsNothingUp(t *testing.T) {
	var o order
	_, release := o.enter("player.pause", nil, false)
	release()
	wait, _ := o.enter("player.seek", nil, false)
	assert.Empty(t, wait)
}
