package playlists

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// wire is a client of a server that has only this package's methods.
type wire struct {
	conn net.Conn
	rd   *bufio.Scanner
	sent int
}

func dial(t *testing.T, svc func() *Service, why string) *wire {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", testenv.SocketDir(t))
	r := ipc.NewRegistry()
	Register(r, svc, func() string { return why })
	srv := ipc.NewServer(r, ipc.NewBus())
	require.NoError(t, srv.Listen())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(ctx) }()
	c, err := net.Dial("unix", srv.SocketPath())
	require.NoError(t, err)
	t.Cleanup(func() { c.Close(); cancel(); srv.Close(); <-done })
	require.NoError(t, c.SetDeadline(time.Now().Add(testenv.Wait)))
	rd := bufio.NewScanner(c)
	rd.Buffer(nil, 1<<20)
	require.True(t, rd.Scan(), "handshake")
	return &wire{conn: c, rd: rd}
}

// send returns the reply's result, or what was refused.
func (w *wire) send(t require.TestingT, method string, params map[string]any, into any) string {
	w.sent++
	line, err := json.Marshal(ipc.Request{ID: w.sent, Method: method, Params: params})
	require.NoError(t, err)
	_, err = w.conn.Write(append(line, '\n'))
	require.NoError(t, err)
	require.True(t, w.rd.Scan(), method)
	var reply struct {
		ID     int             `json:"id"`
		Error  string          `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	require.NoError(t, json.Unmarshal(w.rd.Bytes(), &reply))
	require.Equal(t, w.sent, reply.ID)
	if into != nil && reply.Error == "" {
		require.NoError(t, json.Unmarshal(reply.Result, into), method)
	}
	return reply.Error
}

func (w *wire) do(t require.TestingT, method string, params map[string]any, into any) {
	require.Empty(t, w.send(t, method, params, into), method)
}

// serverLists is a library whose server has one playlist.
type serverLists struct{ knownSource }

func (serverLists) Playlists(context.Context) ([]source.Playlist, error) { return nil, nil }

func (s serverLists) Playlist(context.Context, string) (source.Playlist, error) {
	return source.Playlist{Name: "Theirs", Tracks: []source.Track{{Library: s.lib.ID, ID: "s1", Title: "s1"}}}, nil
}

type silent struct{}

func (silent) Load([]player.Item, int, float64, bool) {}
func (silent) SetPaused(bool)                         {}
func (silent) Seek(float64)                           {}
func (silent) SetVolume(float64)                      {}
func (silent) SetLoop(bool)                           {}
func (silent) NextDue(uint64)                         {}
func (silent) Stop()                                  {}

// playing gives svc a player that sends nothing anywhere.
func playing(t *testing.T, svc *Service) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	svc.Player = player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock")})
	done := make(chan struct{})
	go func() { defer close(done); svc.Player.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	require.NoError(t, svc.Player.SetRemote(ctx, silent{}, false))
}

func TestPlaylistsOverTheProtocol(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	svc, _ := linkRig(t)
	store := svc.Libraries.Store()
	for _, l := range []source.Library{{ID: "a", Kind: "known", Name: "A", Enabled: true}, {ID: "srv", Kind: "server", Name: "Server", Enabled: true}} {
		require.NoError(t, store.AddLibrary(ctx, l))
	}
	svc.Libraries = library.NewManager(store, source.Registry{
		"known": func(l source.Library, _ source.Env) (source.Source, error) {
			return knownSource{&linkSource{lib: l}}, nil
		},
		"server": func(l source.Library, _ source.Env) (source.Source, error) {
			return serverLists{knownSource{&linkSource{lib: l}}}, nil
		},
	}, source.Env{}, local.Files{})
	t.Cleanup(svc.Libraries.Close)
	require.NoError(t, svc.Libraries.Load(ctx))
	playing(t, svc)

	// what was published, in order
	var changes, hand []string
	svc.Publish = func(topic string, data any) {
		switch c := data.(type) {
		case ipc.PlaylistChange:
			assert.NotZero(t, c.Told)
			ids := ""
			for _, r := range c.Tracks {
				ids += " " + r.ID
			}
			hand = append(hand, fmt.Sprintf("added=%t undo=%t%s", c.Added, c.Undo, ids))
		case map[string]any:
			changes = append(changes, c["type"].(string))
		}
	}
	w := dial(s.T, func() *Service { return svc }, "")
	refs := func(all ...string) (out []any) {
		for _, id := range all {
			out = append(out, map[string]any{"library": "a", "id": id})
		}
		return out
	}
	get := func(id string) Playlist {
		var p Playlist
		w.do(s, "localPlaylists.get", map[string]any{"id": id}, &p)
		return p
	}

	s.Step("a playlist is made, edited and listed; each edit is announced")
	var p Playlist
	w.do(s, "localPlaylists.create", map[string]any{"name": " Mix\x07 ", "tracks": refs("x", "y")}, &p)
	assert.Equal(s, "Mix", p.Name)
	w.do(s, "localPlaylists.add", map[string]any{"id": p.ID, "tracks": refs("z"), "at": 0}, nil)
	w.do(s, "localPlaylists.move", map[string]any{"id": p.ID, "from": 0, "to": 2}, nil)
	w.do(s, "localPlaylists.remove", map[string]any{"id": p.ID, "positions": []any{0, 2}}, nil)
	w.do(s, "localPlaylists.rename", map[string]any{"id": p.ID, "name": "Road"}, nil)
	got := get(p.ID)
	assert.Equal(s, []string{"a:y"}, ids(got.Tracks))
	assert.Equal(s, "Road", got.Name)
	var all []Playlist
	w.do(s, "localPlaylists.list", nil, &all)
	require.Len(s, all, 1)
	assert.Empty(s, all[0].Tracks)
	assert.Len(s, changes, 5)
	assert.Equal(s, []string{"added=true undo=false x y", "added=true undo=false z", "added=false undo=false x z"}, hand)

	s.Step("covers, from the window as an object and from the command line as flat params")
	for _, c := range []struct {
		params map[string]any
		want   Cover
	}{
		{map[string]any{"cover": map[string]any{"type": "shape", "accent": "teal", "shape": "clover"}}, Cover{Type: "shape", Accent: "teal", Shape: "clover"}},
		{map[string]any{"cover": "art", "library": "a", "track": "y"}, Cover{Type: "art", Library: "a", ID: "y"}},
		{map[string]any{"cover": "auto"}, Cover{Type: "auto"}},
	} {
		c.params["id"] = p.ID
		w.do(s, "localPlaylists.setCover", c.params, nil)
		assert.Equal(s, c.want, get(p.ID).Cover)
	}

	s.Step("the queue saved into a playlist and an undo are no adds by hand")
	hand = nil
	var saved Playlist
	w.do(s, "localPlaylists.create", map[string]any{"name": "saved", "tracks": refs("x"), "reason": "queue"}, &saved)
	w.do(s, "localPlaylists.add", map[string]any{"id": saved.ID, "tracks": refs("x"), "reason": "queue", "duplicates": "add"}, nil)
	assert.Empty(s, hand)
	w.do(s, "localPlaylists.remove", map[string]any{"id": saved.ID, "positions": []any{0}}, nil)
	w.do(s, "localPlaylists.add", map[string]any{"id": saved.ID, "tracks": refs("x"), "reason": "undo"}, nil)
	assert.Equal(s, []string{"added=false undo=false x", "added=true undo=true x"}, hand)

	s.Step("what is refused changes and announces nothing")
	changes, hand = nil, nil
	before := get(p.ID)
	for _, bad := range []struct {
		method string
		params map[string]any
	}{
		{"create", map[string]any{"name": "n", "tracks": "x"}},
		{"create", map[string]any{"name": " "}},
		{"add", map[string]any{"id": p.ID, "tracks": refs("q"), "at": "first"}},
		{"add", map[string]any{"id": p.ID, "tracks": refs("y")}},
		{"add", map[string]any{"id": "gone", "tracks": refs("q")}},
		{"remove", map[string]any{"id": p.ID, "positions": "a"}},
		{"remove", map[string]any{"id": p.ID, "positions": []any{9}}},
		{"move", map[string]any{"id": p.ID, "from": "a", "to": 0}},
		{"rename", map[string]any{"id": p.ID, "name": " "}},
		{"delete", map[string]any{"id": "gone"}},
		{"play", map[string]any{"id": p.ID, "index": "a"}},
		{"play", map[string]any{"id": p.ID, "origin": map[string]any{"shelf": "no good"}}},
		{"play", map[string]any{"id": "gone"}},
		{"duplicate", map[string]any{"id": "gone"}},
		{"duplicate", map[string]any{"id": "p1", "library": "a"}},
		{"duplicate", map[string]any{"id": "p1", "library": "nope"}},
		{"export", map[string]any{"id": "gone", "path": "/tmp/x.m3u"}},
	} {
		assert.NotEmpty(s, w.send(s, "localPlaylists."+bad.method, bad.params, nil), "%s %v", bad.method, bad.params)
	}
	assert.Empty(s, changes)
	assert.Empty(s, hand)
	assert.Equal(s, before, get(p.ID))

	s.Step("a copy of a local and of a server playlist, which are no edits by hand")
	var copied Playlist
	w.do(s, "localPlaylists.duplicate", map[string]any{"id": p.ID, "name": "copy"}, &copied)
	assert.Equal(s, []string{"a:y"}, ids(get(copied.ID).Tracks))
	w.do(s, "localPlaylists.duplicate", map[string]any{"id": "p1", "library": "srv"}, &copied)
	assert.Equal(s, "Theirs", copied.Name)
	assert.Equal(s, []string{"srv:s1"}, ids(get(copied.ID).Tracks))
	assert.Empty(s, hand)

	s.Step("playing it and saving the queue again")
	var mix Playlist
	w.do(s, "localPlaylists.create", map[string]any{"name": "mix", "tracks": refs("x", "y", "z")}, &mix)
	assert.NotEmpty(s, w.send(s, "localPlaylists.saveQueue", map[string]any{"name": "q"}, nil), "an empty queue")
	w.do(s, "localPlaylists.play", map[string]any{"id": mix.ID, "index": 1, "origin": map[string]any{"kind": "playlist", "shelf": "speedDial"}}, nil)
	q, err := svc.Player.Queue(ctx)
	require.NoError(s, err)
	assert.Equal(s, player.Origin{Kind: "playlist", ID: mix.ID, Name: "mix", Shelf: "speedDial"}, q.Origin)
	assert.Equal(s, 1, q.Index)
	w.do(s, "localPlaylists.play", map[string]any{"id": mix.ID, "shuffle": true}, nil)
	w.do(s, "localPlaylists.play", map[string]any{"id": mix.ID}, nil)
	var queued Playlist
	w.do(s, "localPlaylists.saveQueue", map[string]any{"name": "q"}, &queued)
	assert.Equal(s, []string{"a:x", "a:y", "a:z"}, ids(get(queued.ID).Tracks))

	s.Step("an export writes the tracks that have a file, only into a playlist file")
	dir := t.TempDir()
	withFile, err := svc.Store.Create(ctx, "files", []source.Track{
		{Library: local.FilesLibrary, ID: "/m/a.flac", Title: "One", Artist: "Ann", Duration: 61},
		{Library: "srv", ID: "s1", Title: "no file"},
		{Library: local.FilesLibrary, ID: "/m/two\nlines.flac"},
	})
	require.NoError(s, err)
	require.NoError(s, os.Mkdir(filepath.Join(dir, "d.m3u8"), 0o700))
	require.NoError(s, os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "link.m3u")))
	for _, path := range []string{"rel.m3u", filepath.Join(dir, "notes.txt"), filepath.Join(dir, "d.m3u8"), filepath.Join(dir, "link.m3u"), filepath.Join(dir, "no", "a.m3u")} {
		assert.NotEmpty(s, w.send(s, "localPlaylists.export", map[string]any{"id": withFile.ID, "path": path}, nil), path)
	}
	assert.NotEmpty(s, w.send(s, "localPlaylists.export", map[string]any{"id": withFile.ID, "path": filepath.Join(dir, "a.m3u"), "format": "xspf"}, nil))
	for name, format := range map[string]string{"a.m3u8": "", "a.pls": "", "b.m3u": "pls"} {
		var res ExportResult
		path := filepath.Join(dir, name)
		w.do(s, "localPlaylists.export", map[string]any{"id": withFile.ID, "path": path, "format": format}, &res)
		assert.Equal(s, ExportResult{Path: path, Written: 1, Skipped: 2}, res)
		data, err := os.ReadFile(path)
		require.NoError(s, err)
		entries, err := Parse(data, dir)
		require.NoError(s, err)
		assert.Equal(s, []Entry{{Path: "/m/a.flac", Title: "Ann - One", Duration: 61}}, entries, name)
	}

	s.Step("folders take playlists; a server's list drops the ones it lost")
	changes = nil
	var folder, work Folder
	w.do(s, "playlistFolders.create", map[string]any{"name": "Drive", "playlist": p.ID}, &folder)
	w.do(s, "playlistFolders.create", map[string]any{"name": "Work"}, &work)
	w.do(s, "playlistFolders.move", map[string]any{"playlist": "p1", "library": "srv", "folder": folder.ID}, nil)
	w.do(s, "playlistFolders.rename", map[string]any{"folder": work.ID, "name": "Gym"}, nil)
	w.do(s, "playlistFolders.delete", map[string]any{"folder": work.ID}, nil)
	assert.NotEmpty(s, w.send(s, "playlistFolders.delete", map[string]any{"folder": work.ID}, nil))
	assert.NotEmpty(s, w.send(s, "playlistFolders.create", map[string]any{"name": " "}, nil))
	svc.Listed(ctx, "srv", []string{"other"})
	svc.Listed(ctx, "srv", []string{"other"})
	var folders []Folder
	w.do(s, "playlistFolders.list", nil, &folders)
	require.Len(s, folders, 1)
	assert.Equal(s, []FolderItem{{Library: "", ID: p.ID}}, folders[0].Items)
	assert.Equal(s, []string{"folders", "folders", "folders", "folders", "folders", "folders"}, changes, "five edits and the one list that changed something")

	s.Step("a deleted playlist is gone, and after a restart the rest is as it was")
	want := get(mix.ID)
	w.do(s, "localPlaylists.delete", map[string]any{"id": p.ID}, nil)
	assert.NotEmpty(s, w.send(s, "localPlaylists.get", map[string]any{"id": p.ID}, nil))
	var path string
	require.NoError(s, svc.Store.db.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path))
	require.NoError(s, svc.Store.Close())
	svc.Store, err = Open(ctx, path)
	require.NoError(s, err)
	t.Cleanup(func() { svc.Store.Close() })
	assert.Equal(s, want, get(mix.ID))
}

// Without a database every method says why, in the daemon's words if it has some.
func TestPlaylistsThatAreNotThere(t *testing.T) {
	for why, want := range map[string]string{"": "local playlists are not available", "the file is damaged": "the file is damaged"} {
		t.Run(want, func(t *testing.T) {
			w := dial(t, func() *Service { return nil }, why)
			assert.Equal(t, want, w.send(t, "localPlaylists.list", nil, nil))
			assert.Equal(t, "local playlists are not available", w.send(t, "imports.status", nil, nil))
			assert.Equal(t, "local playlists are not available", w.send(t, "playlistFolders.list", nil, nil))
		})
	}
}
