package ipc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
)

// scanCounting counts the scans that reach the local source.
type scanCounting struct {
	*local.Source
	n *atomic.Int32
}

func (s scanCounting) Scan(ctx context.Context, p func(int, int)) (source.ScanStats, error) {
	s.n.Add(1)
	return s.Source.Scan(ctx, p)
}

// Changing the subfolders switch of an idle library makes the daemon scan by
// itself, once, and the window hears the scan start and finish.
func TestUpdateRescansOnceAndReports(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "Deep"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "top.wav"), wav, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "Deep", "low.wav"), wav, 0o644))

	store, err := library.Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	var scans atomic.Int32
	factory := local.Factory(store)
	counted := func(lib source.Library, env source.Env) (source.Source, error) {
		s, err := factory(lib, env)
		if err != nil {
			return nil, err
		}
		return scanCounting{s.(*local.Source), &scans}, nil
	}
	m := library.NewManager(store, source.Registry{local.Kind: counted}, source.Env{CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	conn, peer := net.Pipe()
	t.Cleanup(func() { conn.Close(); peer.Close() })
	go func() { _, _ = io.Copy(io.Discard, peer) }()
	deps := Deps{Bus: NewBus(), Libraries: m, Ctx: ctx, KindOptions: map[string][]string{local.Kind: {source.ConfigSubfolders}}}
	m.SetRescan(func(id string) { Rescan(deps, id) })

	lib, err := m.Add(ctx, local.Kind, "M", map[string]any{"folders": []any{root}}, nil)
	require.NoError(t, err)
	_, err = m.Scan(ctx, lib.ID, nil)
	require.NoError(t, err)
	scans.Store(0)

	var mu sync.Mutex
	var types []string
	var first map[string]any
	done := make(chan struct{})
	deps.Bus.On(ctx, func(_ string, data any) {
		ev := data.(map[string]any)
		mu.Lock()
		if first == nil {
			first = ev
		}
		types = append(types, fmt.Sprint(ev["type"]))
		mu.Unlock()
		if ev["type"] == "scanDone" {
			close(done)
		}
	}, library.TopicLibraries)

	w := duxipc.NewConnWriter(conn)
	handleLibraries(ctx, w, Request{ID: 1, Method: "libraries.update",
		Params: map[string]any{"library": lib.ID, "subfolders": false}}, deps)
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("no scanDone after the update")
	}
	// Close returns once every scan the update could have started has run.
	m.Close()

	p, err := store.TrackPage(ctx, lib.ID, source.TrackQuery{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, p.Total)
	require.EqualValues(t, 1, scans.Load())
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "scanProgress", types[0])
	require.Equal(t, 0, first["total"], "the window hears the scan start before any file is read")
	require.Equal(t, "scanDone", types[len(types)-1])
	require.Equal(t, 1, countOf(types, "scanDone"))
}

func countOf(list []string, s string) int {
	n := 0
	for _, v := range list {
		if v == s {
			n++
		}
	}
	return n
}

// The window reloads a library after a scan only when something changed, and
// only the named items when they are; a scan that doesn't say counts as changed.
func TestScanDoneSaysWhatChanged(t *testing.T) {
	yes, no := true, false
	items := &source.Items{Tracks: []string{"t"}, Albums: []string{}, Artists: []string{}}
	for _, tc := range []struct {
		name    string
		changed *bool
		items   *source.Items
		want    map[string]any
	}{
		{"unsaid", nil, nil, map[string]any{"changed": true}},
		{"nothing new", &no, nil, map[string]any{"changed": false}},
		{"something new", &yes, items, map[string]any{"changed": true, "items": items}},
	} {
		stats := source.ScanStats{Seen: 1, Changed: tc.changed, Items: tc.items}
		tc.want["type"], tc.want["library"], tc.want["stats"] = "scanDone", "a", stats
		assert.Equal(t, tc.want, scanDone("a", stats), tc.name)
		data, err := json.Marshal(stats)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "tracks", "the ids go out once")
	}
}
