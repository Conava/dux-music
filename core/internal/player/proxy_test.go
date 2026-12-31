package player

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A real mpv sends both kinds of stream through the proxy it is given, one set
// while it already runs too.
func TestRealMPVStreamsThroughTheProxy(t *testing.T) {
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		// FFmpeg 9 adds the default port.
		seen = append(seen, r.Method+" "+strings.TrimSuffix(r.Host, ":80"))
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	reached := func(want string) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return slices.Contains(seen, want) }
	}
	res := pathResolver{"a": "http://plain.invalid/a.wav", "b": "https://tls.invalid/b.wav"}
	p := New(Config{Binary: bin, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), ExtraArgs: []string{"--ao=null"}, Resolver: res, Options: DefaultOptions()})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run(t, ctx, p)
	_, _ = p.AudioDevices(ctx)

	o := DefaultOptions()
	o.HTTPProxy = "http://dux:token@" + strings.TrimPrefix(server.URL, "http://")
	require.NoError(t, p.Configure(ctx, o))
	_ = p.Play(ctx, tracks("a"), 0, Origin{Kind: "adhoc"})
	require.Eventually(t, reached("GET plain.invalid"), testenv.Wait, testenv.Wait/500)
	_ = p.Play(ctx, tracks("b"), 0, Origin{Kind: "adhoc"})
	require.Eventually(t, reached("CONNECT tls.invalid:443"), testenv.Wait, testenv.Wait/500)
}
