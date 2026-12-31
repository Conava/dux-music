package player

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// cutCopy plays the copy from a server until it failed.
type cutCopy struct {
	otherCopies
	url string
}

func (r cutCopy) Stream(context.Context, source.Ref) (Stream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(*r.failed) == 0 {
		return Stream{URL: r.url, Copy: &source.Track{Library: "home", ID: "c", Duration: 60}}, nil
	}
	return Stream{URL: r.own}, nil
}

// The server's answer breaks off early, which mpv reports as the file's end.
func TestCopyCutShortGoesOnFromTheStream(t *testing.T) {
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	own := filepath.Join(dir, "own.wav")
	writeWAV(t, own, 60)
	audio, err := os.ReadFile(own)
	require.NoError(t, err)
	var mu sync.Mutex
	served := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		again := served
		served = true
		mu.Unlock()
		if again {
			http.Error(w, "gone", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Content-Length", strconv.Itoa(len(audio)))
		// The handler returns short of the length, so the connection closes.
		_, _ = w.Write(audio[:len(audio)/20])
	}))
	t.Cleanup(srv.Close)
	res := cutCopy{otherCopies{own, &sync.Mutex{}, new(string), new([]source.Ref)}, srv.URL}
	p := New(Config{Binary: bin, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"),
		Resolver: res, Publish: func(string, any) {}})
	ctx := run(t, context.Background(), p)
	require.NoError(t, p.Play(ctx, []source.Track{{Library: "yt", ID: "v", Title: "a", Duration: 60}}, 0, Origin{Kind: "track"}))
	require.Eventually(t, func() bool {
		st, err := p.Status(ctx)
		return err == nil && st.State == StatePlaying && !st.Loading && st.PlaysFrom == "yt" && st.Position >= 4
	}, testenv.Wait, 20*time.Millisecond)
	res.mu.Lock()
	defer res.mu.Unlock()
	assert.Len(t, *res.failed, 1)
}
