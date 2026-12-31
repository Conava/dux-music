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

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// laneRig is a server whose methods answer at once, except those held.
type laneRig struct {
	conn    net.Conn
	replies chan int
	hold    map[string]chan struct{}
	mu      sync.Mutex
	sent    int
}

func newLaneRig(t testing.TB, held []string, methods ...MethodSpec) *laneRig {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	rig := &laneRig{replies: make(chan int, 8192), hold: map[string]chan struct{}{}}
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
	// A server that stopped reading fails the test instead of hanging it.
	require.NoError(t, r.conn.SetWriteDeadline(time.Now().Add(testenv.Wait)))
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
		rig.send(s, "catalog.album", "a"), rig.send(s, "playlists.get", "b"),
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
	var covers []int
	for range 2000 {
		covers = append(covers, rig.send(t, "browse.cover", "a"))
	}
	rig.answered(t, rig.send(t, "player.pause", ""), rig.send(t, "browse.album", "a"))
	close(rig.hold["browse.cover"])
	rig.answered(t, covers...)
}

func TestCoversPastTheLimitAreRefused(t *testing.T) {
	rig := newLaneRig(t, []string{"browse.cover"},
		MethodSpec{Name: "browse.cover", Read: true}, MethodSpec{Name: "player.pause"})
	for range maxCovers {
		rig.send(t, "browse.cover", "a")
	}
	rig.answered(t, rig.send(t, "browse.cover", "a"), rig.send(t, "player.pause", ""))
	close(rig.hold["browse.cover"])
}

// A list being fetched for the queue holds back the queue, not the player.
// The window sends what was seen as it opens the next page, which must not wait
// for that to be stored.
func TestNoPageWaitsForSuggestionCounts(t *testing.T) {
	var o order
	_, release := o.enter("history.suggested", nil, false)
	defer release()
	for _, page := range []string{"browse.album", "browse.artist", "browse.tracks", "history.list"} {
		wait, done := o.enter(page, nil, true)
		assert.Empty(t, wait, page)
		done()
	}
	for _, later := range []string{"history.suggestedArtists", "history.clear"} {
		wait, done := o.enter(later, nil, later != "history.clear")
		assert.NotEmpty(t, wait, later)
		done()
	}
}

func TestAQueueFetchHoldsUpTheQueueNotThePlayer(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newLaneRig(t, []string{"queue.add"},
		MethodSpec{Name: "queue.add"}, MethodSpec{Name: "queue.clear"}, MethodSpec{Name: "player.pause"},
		MethodSpec{Name: "player.seek"}, MethodSpec{Name: "player.next"}, MethodSpec{Name: "player.volume"})

	s.Step("pause, seek, next and volume answer while the add hangs")
	add := rig.send(s, "queue.add", "")
	emptied := rig.send(s, "queue.clear", "")
	rig.answered(s, rig.send(s, "player.pause", ""), rig.send(s, "player.seek", ""),
		rig.send(s, "player.next", ""), rig.send(s, "player.volume", ""))

	s.Step("the clear sent after the add runs after it")
	close(rig.hold["queue.add"])
	rig.answered(s, add, emptied)
}

// Sequences on one connection: each request and which of the earlier ones it
// waits for, while none of them has finished.
func TestQueueSequences(t *testing.T) {
	type sent struct {
		method string
		waits  []int
	}
	for name, seq := range map[string][]sent{
		"play next, then add to queue": {{"queue.add", nil}, {"queue.add", []int{0}}},
		"clear after add":              {{"queue.add", nil}, {"queue.clear", []int{0}}},
		"transport during a fetch": {{"queue.add", nil}, {"player.pause", nil}, {"player.seek", []int{1}},
			{"player.toggle", []int{1, 2}}, {"player.next", []int{1, 2, 3}}},
		"clear does not hold back pause": {{"queue.add", nil}, {"queue.clear", []int{0}}, {"player.pause", nil}},
		"skip after an edit":             {{"queue.remove", nil}, {"player.next", []int{0}}},
		"skip past an edit behind a fetch": {{"queue.add", nil}, {"queue.remove", []int{0}},
			{"player.next", nil}, {"player.pause", []int{2}}},
		"pause after a play behind a fetch": {{"queue.add", nil}, {"player.play", []int{0}}, {"player.pause", []int{1}}},
		"pause while a link is read":        {{"links.open", nil}, {"player.pause", nil}},
		"play after a link":                 {{"links.open", nil}, {"player.play", []int{0}}},
		"add after play":                    {{"player.play", nil}, {"queue.add", []int{0}}},
		"play after add":                    {{"queue.add", nil}, {"player.play", []int{0}}},
		"save, then clear":                  {{"localPlaylists.saveQueue", nil}, {"queue.clear", []int{0}}},
	} {
		var o order
		var pending []<-chan struct{}
		for i, req := range seq {
			wait, release := o.enter(req.method, nil, false)
			var want []<-chan struct{}
			for _, j := range req.waits {
				want = append(want, pending[j])
			}
			assert.ElementsMatch(t, want, wait, "%s: request %d, %s", name, i, req.method)
			// The write entered last is this request's; keeping release open
			// leaves it pending.
			_ = release
			pending = append(pending, o.pending[len(o.pending)-1].done)
		}
	}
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
		// Undo of a block hearts the song again.
		// A redraw takes long, and playback waits behind a block.
		{"recs.refresh", nil, "blocked.addArtist", nil, false},
		{"recs.refresh", nil, "blocked.addSong", a, false},
		{"recs.refresh", nil, "player.pause", nil, false},
		{"recs.less", nil, "recs.refresh", nil, true},
		{"blocked.addSong", a, "marks.setFavorite", a, true},
		{"blocked.addSong", a, "marks.setFavorite", b, false},
		{"marks.setRating", a, "browse.tracks", a, true},
		{"marks.setRating", a, "browse.search", b, false},
		{"marks.setRating", a, "browse.cover", a, false},
		{"marks.setWriteToFiles", a, "libraries.list", nil, true},
		{"marks.writeFiles", a, "marks.fileStatus", nil, true},
		{"queue.clear", nil, "queue.add", nil, true},
		{"queue.add", nil, "queue.list", nil, true},
		{"queue.add", nil, "player.status", nil, true},
		{"queue.add", nil, "player.pause", nil, false},
		{"queue.add", nil, "player.seek", nil, false},
		{"queue.add", nil, "player.volume", nil, false},
		{"queue.add", nil, "player.next", nil, false},
		{"queue.add", nil, "queue.jump", nil, true},
		{"queue.add", nil, "queue.move", nil, true},
		{"queue.add", nil, "player.shuffle", nil, true},
		{"queue.add", nil, "player.shuffleFrom", nil, true},
		{"queue.add", nil, "localPlaylists.play", nil, true},
		{"player.pause", nil, "queue.add", nil, true},
		{"queue.remove", nil, "player.previous", nil, true},
		{"queue.move", nil, "player.sleep", nil, true},
		{"queue.remove", nil, "player.next", nil, true},
		{"marks.setFavorite", a, "player.shuffleFrom", p("from", "favorites"), true},
		{"marks.setFavorite", a, "player.shuffleFrom", p("from", "tracks"), false},
		{"marks.setFavorite", a, "player.play", p("favorites", "true"), true},
		{"marks.setFavorite", a, "queue.add", p("favorites", "true"), true},
		{"marks.setFavorite", a, "player.play", p("favorites", "false"), false},
		{"marks.setFavorite", a, "playlists.get", a, true},
		{"marks.setFavorite", a, "playlists.get", b, false},
		{"marks.setFavorite", a, "localPlaylists.get", nil, true},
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
		{"services.confirm", nil, "settings.get", nil, true},
		{"services.confirm", nil, "player.status", nil, true},
		{"settings.set", nil, "catalog.search", nil, true},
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

// Volume and mute act on what is heard, whatever plays: only daemon.quit and
// daemon.restart, which have no row, hold them up.
func TestVolumeWaitsForNothingButItself(t *testing.T) {
	for _, first := range RowNames() {
		for _, then := range []string{"player.volume", "player.mute"} {
			var o order
			o.enter(first, nil, false)
			wait, _ := o.enter(then, nil, false)
			own := first == "player.volume" || first == "player.mute"
			assert.Equal(t, own, len(wait) > 0, "%s then %s", first, then)
		}
	}
	for _, reader := range []string{"player.status", "subscribe"} {
		var o order
		o.enter("player.volume", nil, false)
		wait, _ := o.enter(reader, nil, reader == "player.status")
		assert.NotEmpty(t, wait, reader)
	}
}

func TestAFinishedWriteHoldsNothingUp(t *testing.T) {
	var o order
	_, release := o.enter("player.pause", nil, false)
	release()
	wait, _ := o.enter("player.seek", nil, false)
	assert.Empty(t, wait)
}
