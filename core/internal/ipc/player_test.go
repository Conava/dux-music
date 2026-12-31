package ipc

import (
	"bufio"
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func writeWAV(t testing.TB, path string) {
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
