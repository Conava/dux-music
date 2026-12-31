package recommend

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func blockedSong(t source.Track) history.BlockedSong {
	return history.BlockedSong{Library: t.Library, ID: t.ID, Title: t.Title, Artist: t.Artist}
}

func songsOn(h Home) map[source.Ref]bool {
	out := map[source.Ref]bool{}
	for _, shelf := range h.Shelves {
		for _, it := range shelf.Items {
			if it.Track != nil {
				out[it.Track.Ref()] = true
			}
		}
	}
	return out
}

func TestABlockedSongIsNeverSuggested(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	l := newListener(t, 100, Online{})
	l.imports(l.shop.order[:600], 6, 100)
	before := l.home()
	require.NotEmpty(s, before[ShelfForgotten].Items)
	unwanted := *before[ShelfForgotten].Items[0].Track

	s.Step("off Home at once, and no later day brings it back")
	require.NoError(s, l.svc.BlockSong(ctx, blockedSong(unwanted)))
	h, err := l.svc.Home(ctx)
	require.NoError(s, err)
	assert.NotContains(s, songsOn(h), unwanted.Ref())
	l.restart(Online{})
	for range 10 {
		l.home()
		assert.NotContains(s, songsOn(*l.svc.home), unwanted.Ref(), "takes no place")
		l.pass(day)
	}
	play := l.svc.Autoplay(ctx)
	assert.True(s, play.Hidden(unwanted))
	assert.True(s, l.svc.SongBlocked(unwanted.Ref()))
	assert.False(s, play.Hidden(l.shop.order[999]))

	s.Step("deleting the history keeps the block")
	require.NoError(s, l.store.Clear(ctx))
	l.svc.Cleared()
	l.restart(Online{})
	require.NoError(s, l.svc.Load(ctx))
	assert.True(s, l.svc.SongBlocked(unwanted.Ref()))

	s.Step("unblocked, it may come up again")
	require.NoError(s, l.svc.UnblockSong(ctx, unwanted.Ref()))
	assert.False(s, l.svc.Autoplay(ctx).Hidden(unwanted))
	list, err := l.svc.Blocks(ctx)
	require.NoError(s, err)
	assert.Empty(s, list.Songs)
}

// effects records what a change of the blocks asks of the rest of the app.
type effects struct {
	account bool
	log     []string
}

func (e *effects) Dislikes(source.Ref) bool { return e.account }
func (e *effects) Blocked(_ context.Context, b history.BlockedSong, favorite bool) {
	e.log = append(e.log, "blocked "+b.ID+flag(b.Disliked, " disliked")+flag(favorite, " favorite"))
}
func (e *effects) Unblocked(_ context.Context, b history.BlockedSong) {
	e.log = append(e.log, "unblocked "+b.ID+flag(b.Disliked, " disliked"))
}
func (e *effects) Changed(_ context.Context, added source.Ref) {
	e.log = append(e.log, "changed "+added.ID)
}

func flag(on bool, word string) string {
	if on {
		return word
	}
	return ""
}

func (e *effects) take() []string {
	out := e.log
	e.log = nil
	return out
}

func TestBlockedOverIPC(t *testing.T) {
	s := testenv.NewSteps(t)
	l := newListener(t, 4, Online{})
	fx := &effects{account: true}
	handle := BlocksHandler(func() *Service { return l.svc }, fx)
	ask := func(method string, params map[string]any, out any) string {
		server, client := net.Pipe()
		defer server.Close()
		defer client.Close()
		go handle(t.Context(), duxipc.NewConnWriter(server), ipc.Request{ID: 1, Method: method, Params: params})
		require.NoError(s, client.SetReadDeadline(time.Now().Add(testenv.Wait)))
		var resp struct {
			Error  string          `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		require.NoError(s, json.NewDecoder(bufio.NewReader(client)).Decode(&resp))
		if out != nil && resp.Error == "" {
			require.NoError(s, json.Unmarshal(resp.Result, out))
		}
		return resp.Error
	}
	type listed struct {
		Songs   []history.BlockedSong
		Artists []HiddenArtist
	}
	list := func() (got listed) {
		require.Empty(s, ask("blocked.list", nil, &got))
		return got
	}
	song := map[string]any{"library": "l", "id": "t1", "title": "One\x1b", "artist": "A", "favorite": true}

	s.Step("a song is stored once, with what it needs to be told apart in a list")
	require.Empty(s, ask("blocked.addSong", song, nil))
	assert.Equal(s, []string{"changed t1", "blocked t1 disliked favorite"}, fx.take())
	require.Empty(s, ask("blocked.addSong", song, nil))
	assert.Empty(s, fx.take(), "blocking twice changes nothing")
	require.Len(s, list().Songs, 1)
	assert.Equal(s, "One", list().Songs[0].Title)
	assert.Positive(s, list().Songs[0].At)

	s.Step("the dislike is remembered, so unblocking takes back only what blocking did")
	require.Empty(s, ask("blocked.removeSong", map[string]any{"library": "l", "id": "t1"}, nil))
	assert.Equal(s, []string{"unblocked t1 disliked", "changed "}, fx.take())
	require.Empty(s, ask("blocked.removeSong", map[string]any{"library": "l", "id": "t1"}, nil))
	assert.Empty(s, fx.take())

	s.Step("artists by name")
	require.Empty(s, ask("blocked.addArtist", map[string]any{"artist": "Artist 1"}, nil))
	require.Len(s, list().Artists, 1)
	assert.True(s, l.svc.ArtistBlocked(l.shop.order[10]))
	require.Empty(s, ask("blocked.removeArtist", map[string]any{"artist": "artist 1"}, nil))
	assert.Empty(s, list().Artists)

	s.Step("the songs the window had hidden move over once, without touching hearts or accounts")
	fx.take()
	old := map[string]any{"songs": []any{
		map[string]any{"library": "l", "id": "h1", "name": "Old one", "artist": "B"},
		map[string]any{"library": "l", "id": "h2", "name": "Old two"},
		map[string]any{"id": "no library"},
		"nonsense",
	}}
	require.Empty(s, ask("blocked.import", old, nil))
	require.Empty(s, ask("blocked.import", old, nil))
	assert.Equal(s, []string{"changed "}, fx.take())
	require.Len(s, list().Songs, 2)
	assert.Equal(s, "Old one", list().Songs[0].Title)
	require.Empty(s, ask("blocked.removeSong", map[string]any{"library": "l", "id": "h1"}, nil))
	assert.Equal(s, []string{"unblocked h1", "changed "}, fx.take())

	s.Step("another account takes over: nothing is left to take back there")
	require.Empty(s, ask("blocked.addSong", song, nil))
	require.NoError(s, l.svc.ForgetDislikes(t.Context(), "l"))
	fx.take()
	require.Empty(s, ask("blocked.removeSong", map[string]any{"library": "l", "id": "t1"}, nil))
	assert.Equal(s, []string{"unblocked t1", "changed "}, fx.take())

	published := 0
	publish := l.svc.cfg.Publish
	l.svc.cfg.Publish = func(topic string, data any) {
		if topic == TopicBlocked {
			published++
		}
		publish(topic, data)
	}
	said := func() int {
		n := published
		published = 0
		return n
	}

	s.Step("a list moves in full past the limit, and is told once")
	l.svc.mu.Lock()
	for i := range maxBlockedSongs {
		l.svc.songs[source.Ref{Library: "full", ID: strconv.Itoa(i)}] = history.BlockedSong{}
	}
	l.svc.mu.Unlock()
	many := map[string]any{"songs": []any{map[string]any{"library": "l", "id": "m1"}, map[string]any{"library": "l", "id": "m2"}}}
	require.Empty(s, ask("blocked.import", many, nil))
	assert.True(s, l.svc.SongBlocked(source.Ref{Library: "l", ID: "m2"}))
	assert.Equal(s, 1, said())
	require.Empty(s, ask("blocked.import", many, nil))
	assert.Zero(s, said())
	assert.NotEmpty(s, ask("blocked.addSong", map[string]any{"library": "l", "id": "one more"}, nil), "one at a time stops at the limit")

	s.Step("only a change of what is blocked is told")
	require.NoError(s, l.svc.Less(t.Context(), Artist{Artist: "Artist 2"}))
	assert.Zero(s, said())
	require.NoError(s, l.svc.BlockArtist(t.Context(), Artist{Artist: "Artist 2"}))
	assert.Equal(s, 1, said())

	s.Step("nothing named is refused")
	assert.NotEmpty(s, ask("blocked.addSong", map[string]any{"library": "l"}, nil))
	assert.NotEmpty(s, ask("blocked.addSong", map[string]any{"id": "x"}, nil))
	assert.NotEmpty(s, ask("blocked.addArtist", nil, nil))

	s.Step("what an account is owed follows what it was told")
	ref := source.Ref{Library: "acc", ID: "t1"}
	l.svc.mu.Lock()
	l.svc.songs[ref] = history.BlockedSong{Library: "acc", ID: "t1", Disliked: true}
	l.svc.mu.Unlock()
	assert.Contains(s, l.svc.OwedDislikes("acc"), ref)
	epoch := l.svc.Epoch()
	require.NoError(s, l.svc.SetDisliked(t.Context(), ref, true, epoch))
	want, has := l.svc.DislikeState(ref)
	assert.True(s, want && has)
	assert.NotContains(s, l.svc.OwedDislikes("acc"), ref)

	s.Step("a dislike the account keeps refusing is given up, and then taken back there")
	require.NoError(s, l.svc.ForgetDislike(t.Context(), ref))
	assert.Contains(s, l.svc.OwedDislikes("acc"), ref)
	require.NoError(s, l.svc.SetDisliked(t.Context(), ref, false, epoch))
	assert.NotContains(s, l.svc.OwedDislikes("acc"), ref)

	s.Step("news about an account that was forgotten changes nothing")
	require.NoError(s, l.svc.ForgetDislikes(t.Context(), "acc"))
	require.NoError(s, l.svc.SetDisliked(t.Context(), ref, true, epoch))
	_, has = l.svc.DislikeState(ref)
	assert.False(s, has)

	s.Step("the recs methods, and both sets registered")
	r := ipc.NewRegistry()
	finished, lifted := 0, 0
	RegisterBlocks(r, func() *Service { return l.svc }, fx)
	Register(r, func() *Service { return l.svc }, func(context.Context, *Home) { finished++ }, func(context.Context) { lifted++ })
	handle = Handler(func() *Service { return l.svc }, func(context.Context, *Home) { finished++ }, func(context.Context) { lifted++ })
	require.Empty(s, ask("recs.home", nil, nil))
	require.Empty(s, ask("recs.less", map[string]any{"artist": "Artist 3"}, nil))
	require.Empty(s, ask("recs.undo", map[string]any{"artist": "Artist 3"}, nil))
	assert.Equal(s, []int{1, 1}, []int{finished, lifted})
	assert.NotEmpty(s, ask("recs.less", nil, nil))
	handle = Handler(func() *Service { return nil }, nil, nil)
	assert.Contains(s, ask("recs.home", nil, nil), "not available")
	handle = BlocksHandler(func() *Service { return nil }, fx)
	assert.Contains(s, ask("blocked.list", nil, nil), "not available")
}
