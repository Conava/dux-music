package ipc

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/local"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func writeWAV(t *testing.T, path string) {
	t.Helper()
	const rate, n = 8000, 8000
	data := make([]byte, 44+2*n)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], 36+2*n)
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*2)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], 2*n)
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

// silent is a cast receiver that plays nothing, so the test needs no audio.
type silent struct{}

func (silent) Load([]player.Item, int, float64, bool) {}
func (silent) SetPaused(bool)                         {}
func (silent) Seek(float64)                           {}
func (silent) SetVolume(float64)                      {}
func (silent) SetLoop(bool)                           {}
func (silent) NextDue(uint64)                         {}
func (silent) Stop()                                  {}

// One file with unreadable tags is left out and counted; the rest of the
// folder plays. A folder with nothing readable or no audio files is refused.
func TestPlayFolderSkipsUnreadableFiles(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	good := filepath.Join(dir, "good")
	bad := filepath.Join(dir, "bad")
	require.NoError(t, os.MkdirAll(good, 0o755))
	empty := filepath.Join(dir, "empty")
	require.NoError(t, os.MkdirAll(bad, 0o755))
	require.NoError(t, os.MkdirAll(empty, 0o755))
	writeWAV(t, filepath.Join(good, "a.wav"))
	writeWAV(t, filepath.Join(good, "b.wav"))
	require.NoError(t, os.WriteFile(filepath.Join(good, "c.flac"), []byte("not audio"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(bad, "x.flac"), []byte("not audio"), 0o644))

	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	libs := library.NewManager(store, source.Registry{}, source.Env{}, local.Files{})
	t.Cleanup(func() { libs.Close() })
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: libs})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	require.NoError(t, pl.SetRemote(ctx, silent{}, false))
	deps := Deps{Player: pl, Libraries: libs, Ctx: ctx}

	play := func(path string) (resp struct {
		Error  string `json:"error"`
		Result struct {
			Length  int `json:"length"`
			Skipped int `json:"skipped"`
		} `json:"result"`
	}) {
		server, client := net.Pipe()
		t.Cleanup(func() { server.Close(); client.Close() })
		go handlePlayer(ctx, duxipc.NewConnWriter(server), Request{ID: 1, Method: "player.play", Params: map[string]any{"paths": []any{path}}}, deps)
		require.NoError(t, json.NewDecoder(bufio.NewReader(client)).Decode(&resp))
		return resp
	}

	r := play(good)
	assert.Empty(t, r.Error)
	assert.Equal(t, 2, r.Result.Length)
	assert.Equal(t, 1, r.Result.Skipped)

	r = play(bad)
	assert.Contains(t, r.Error, "none of these files could be read")

	r = play(empty)
	assert.Contains(t, r.Error, "no audio files in these folders")
}

func TestQueueAddTakesAnOrigin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	song := filepath.Join(dir, "a.wav")
	writeWAV(t, song)
	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	libs := library.NewManager(store, source.Registry{}, source.Env{}, local.Files{})
	t.Cleanup(libs.Close)
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: libs})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	r := NewRegistry()
	RegisterPlayer(r, &Deps{Player: pl, Libraries: libs, Ctx: ctx, Bus: NewBus()})

	add := func(origin map[string]any) (reply, []player.Item) {
		params := map[string]any{"paths": []any{song}}
		if origin != nil {
			params["origin"] = origin
		}
		rep := call(t, r, "queue.add", params)
		q, err := pl.Queue(ctx)
		require.NoError(t, err)
		return rep, q.Items
	}
	_, items := add(map[string]any{"kind": "album", "library": "l", "id": "A", "name": "Alpha", "shelf": "discover"})
	require.Len(t, items, 1)
	assert.Equal(t, &player.Origin{Kind: "album", Library: "l", ID: "A", Name: "Alpha", Shelf: "discover"}, items[0].Origin)
	_, items = add(nil)
	require.Len(t, items, 2)
	assert.Nil(t, items[1].Origin)
	rep, items := add(map[string]any{"kind": "album", "shelf": "no shelf"})
	assert.Contains(t, rep.raw, "origin shelf is not a shelf id")
	assert.Len(t, items, 2)
	for _, tc := range []struct{ name, field, value string }{
		{"a long library", "library", strings.Repeat("l", 513)},
		{"a long id", "id", strings.Repeat("i", 513)},
		{"a control character in the library", "library", "l\n"},
		{"a control character in the id", "id", "a\x00"},
	} {
		rep, items = add(map[string]any{"kind": "album", tc.field: tc.value})
		assert.Contains(t, rep.raw, "origin "+tc.field, tc.name)
		assert.Len(t, items, 2, tc.name)
	}
}

// The UI plays a radio from its seed track and names the origin.
func TestOriginParamAcceptsRadio(t *testing.T) {
	o, ok, err := originParam(map[string]any{"origin": map[string]any{"kind": "radio", "library": "yt", "id": "seed", "name": "Song"}})
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, player.Origin{Kind: "radio", Library: "yt", ID: "seed", Name: "Song"}, o)
}

// play: false queues a shuffle and leaves it paused; without it the shuffle plays.
func TestShuffleFromQueuesPausedWithPlayFalse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	t.Setenv("PULSE_SERVER", filepath.Join(dir, "no-pulse"))
	t.Setenv("PIPEWIRE_REMOTE", filepath.Join(dir, "no-pipewire"))
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock")})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	require.NoError(t, pl.SetRemote(ctx, silent{}, false))
	sh := library.Shuffle{Tracks: []source.Track{{Library: "l", ID: "a", Title: "a"}, {Library: "l", ID: "b", Title: "b"}}}

	for _, tc := range []struct {
		params map[string]any
		want   player.State
	}{
		{map[string]any{"play": false}, player.StatePaused},
		{map[string]any{"play": "false"}, player.StatePaused},
		{map[string]any{}, player.StatePlaying},
		{map[string]any{"play": true}, player.StatePlaying},
	} {
		require.NoError(t, startShuffle(ctx, pl, sh, tc.params))
		st, err := pl.Status(ctx)
		require.NoError(t, err)
		assert.Equal(t, tc.want, st.State, "%v", tc.params)
		q, err := pl.Queue(ctx)
		require.NoError(t, err)
		assert.Len(t, q.Items, 2)
	}
}

type hangingResolver struct{}

func (hangingResolver) Stream(ctx context.Context, _ source.Ref) (player.Stream, error) {
	<-ctx.Done()
	return player.Stream{}, ctx.Err()
}

// A pause sent after a play that still waits for its stream is answered at once.
func TestPauseIsNotHeldUpByAPlayThatResolves(t *testing.T) {
	dir := testenv.SocketDir(t)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	ctx, cancel := context.WithCancel(context.Background())
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: hangingResolver{}})
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	r := NewRegistry()
	r.Group("t", func(ctx context.Context, w *ConnWriter, req Request) {
		if req.Method == "t.play" {
			_ = pl.Play(ctx, []source.Track{{Library: "l", ID: "a"}}, 0, player.Origin{})
		}
		w.Respond(req.ID, true)
	}, MethodSpec{Name: "t.play"}, MethodSpec{Name: "t.pause"})
	srv := NewServer(r, NewBus())
	require.NoError(t, srv.Listen())
	go func() { _ = srv.Serve(ctx) }()
	c, err := net.Dial("unix", srv.SocketPath())
	require.NoError(t, err)
	defer c.Close()
	require.NoError(t, c.SetDeadline(time.Now().Add(testenv.Wait)))
	rd := bufio.NewScanner(c)
	require.True(t, rd.Scan(), "handshake")
	_, err = c.Write([]byte(`{"id":1,"method":"t.play"}` + "\n" + `{"id":2,"method":"t.pause"}` + "\n"))
	require.NoError(t, err)
	require.True(t, rd.Scan(), "the pause waits for the play")
	assert.Contains(t, rd.Text(), `"id":2`)
}
