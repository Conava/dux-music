package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// sandboxHome gives a test its own folders, as a fresh account would have.
func sandboxHome(t testing.TB) string {
	t.Helper()
	home := testenv.SocketDir(t)
	for name, dir := range map[string]string{
		"HOME": "", "XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache",
		"XDG_STATE_HOME": "state", "XDG_RUNTIME_DIR": "run",
	} {
		path := filepath.Join(home, dir)
		require.NoError(t, os.MkdirAll(path, 0o700))
		t.Setenv(name, path)
	}
	t.Setenv("DMUSIC_SOCKET", "")
	t.Setenv("DMUSIC_BACKEND", "builtin")
	return home
}

// journey is one person's use of the app: a home of their own, the daemon
// running in the test process and the commands they type.
type journey struct {
	*testing.T
	home   string
	done   chan exit
	before []string
	// secrets is the keyring of the session.
	secrets *testenv.Secrets
	// conns are the subscriptions of the running daemon.
	conns []net.Conn
}

// newJourney is a fresh account with the daemon running. A command never
// starts a second daemon: it would run the test binary.
// The window a journey opens is this binary: TestMain makes it wait for the
// daemon to stop it.
func fakeUI(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, os.Args[0], append([]string{"qs"}, args...)...)
}

func newJourney(t *testing.T, setup ...func()) *journey {
	t.Helper()
	j := &journey{T: t, home: sandboxHome(t)}
	bus := testenv.PrivateBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", bus)
	j.secrets = testenv.FakeSecrets(t, bus)
	spawn := spawnDaemon
	spawnDaemon = func() (string, error) { return "", fmt.Errorf("the journey's daemon is not running") }
	t.Cleanup(func() { spawnDaemon = spawn })
	// What the daemon only reads as it starts.
	for _, f := range setup {
		f()
	}
	j.start()
	t.Cleanup(j.stop)
	return j
}

// start runs the daemon and returns once it answers requests.
func (j *journey) start() {
	j.Helper()
	j.before = appGoroutines()
	done := make(chan exit, 1)
	j.done = done
	go func() {
		next, err := runDaemon()
		done <- exit{next, err}
	}()
	deadline := time.Now().Add(testenv.Wait)
	for {
		if _, err := ipc.FindRunningSocket(); err == nil {
			break
		}
		select {
		case out := <-done:
			j.done = nil
			j.Fatalf("the daemon ended at start: %v", out.err)
		case <-time.After(2 * time.Millisecond):
		}
		require.True(j, time.Now().Before(deadline), "the daemon did not come up")
	}
	require.NoError(j, call(false, "ping", nil, nil))
}

// stop quits the daemon as dmusic quit does.
func (j *journey) stop() {
	if j.done == nil {
		return
	}
	j.Helper()
	require.NoError(j, call(false, "daemon.quit", nil, nil))
	j.ended()
}

// ended waits for runDaemon to return, checks that it left nothing running and
// no socket behind, and returns the relaunch it asked for.
func (j *journey) ended() *relaunch {
	j.Helper()
	var out exit
	select {
	case out = <-j.done:
		require.NoError(j, out.err)
	case <-time.After(testenv.Wait):
		j.Fatalf("the daemon did not stop:\n%s", strings.Join(appGoroutines(), "\n\n"))
	}
	j.done = nil
	// The process ending would close them.
	for _, c := range j.conns {
		_ = c.Close()
	}
	j.conns = nil
	var left []string
	if !testenv.Poll(func() bool {
		left = slices.DeleteFunc(appGoroutines(), func(g string) bool { return slices.Contains(j.before, g) })
		return len(left) == 0
	}) {
		j.Errorf("goroutines the daemon left:\n%s", strings.Join(left, "\n\n"))
	}
	sockets, _ := filepath.Glob(filepath.Join(j.home, "run", "*.sock"))
	mpv, _ := filepath.Glob(filepath.Join(j.home, "run", ipc.AppName, "*.sock"))
	assert.Empty(j, append(sockets, mpv...), "sockets the daemon left")
	return out.next
}

// relaunched starts the daemon again after one that asked for it, with what
// its relaunch would hand over.
func (j *journey) relaunched() {
	j.Helper()
	next := j.ended()
	require.NotNil(j, next, "no restart was asked for")
	if restore := next.restore(); restore != "" {
		j.Setenv(restoreEnv, restore)
	}
	j.start()
}

type exit struct {
	next *relaunch
	err  error
}

func (j *journey) restart() {
	j.Helper()
	j.stop()
	j.start()
}

// appGoroutines are the goroutines running the app's code, named by their
// stack without ids and addresses.
func appGoroutines() []string {
	buf := make([]byte, 4<<20)
	var out []string
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if !strings.Contains(g, "dux-music/core/") || strings.Contains(g, "testing.tRunner") || strings.Contains(g, "assert.Eventually") ||
			// The fake servers are the test's own.
			strings.Contains(g, "internal/testenv.") ||
			// The thread that starts processes lives as long as the program.
			strings.Contains(g, "player.init.func") {
			continue
		}
		var lines []string
		for _, line := range strings.Split(g, "\n")[1:] {
			if strings.HasPrefix(line, "\t") {
				line, _, _ = strings.Cut(line, " +0x")
			} else {
				line, _, _ = strings.Cut(line, "(0x")
				line, _, _ = strings.Cut(line, " in goroutine ")
			}
			lines = append(lines, line)
		}
		out = append(out, strings.Join(lines, "\n"))
	}
	return out
}

// run types a command and returns what it printed.
func (j *journey) run(args ...string) (string, error) {
	j.Helper()
	resetFlags(rootCmd)
	out, err := os.CreateTemp(j.TempDir(), "stdout")
	require.NoError(j, err)
	defer out.Close()
	stdout := os.Stdout
	os.Stdout = out
	rootCmd.SetArgs(append([]string{}, args...)) // with nil it reads the test's own
	rootCmd.SetOut(out)
	rootCmd.SetErr(io.Discard)
	err = rootCmd.Execute()
	os.Stdout = stdout
	printed, readErr := os.ReadFile(out.Name())
	require.NoError(j, readErr)
	return string(printed), err
}

// cmd is run for a command that has to work.
func (j *journey) cmd(args ...string) string {
	j.Helper()
	out, err := j.run(args...)
	require.NoError(j, err, "dmusic %s", strings.Join(args, " "))
	return out
}

// Cobra keeps flag values between runs in one process.
func resetFlags(c *cobra.Command) {
	// Set by hand where a signed number switches flag parsing off.
	jsonOutput = false
	for _, set := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
		set.VisitAll(func(f *pflag.Flag) {
			if !f.Changed {
				return
			}
			if list, ok := f.Value.(pflag.SliceValue); ok {
				_ = list.Replace(nil)
			} else {
				_ = f.Value.Set(f.DefValue)
			}
			f.Changed = false
		})
	}
	for _, sub := range c.Commands() {
		resetFlags(sub)
	}
}

// params is the parameters of an IPC request.
type params = map[string]any

// request sends a request that has to work and decodes the answer into T.
func request[T any](j *journey, method string, p params) T {
	j.Helper()
	var out T
	require.NoError(j, call(false, method, p, &out), method)
	return out
}

func (j *journey) do(method string, p params) {
	j.Helper()
	require.NoError(j, call(false, method, p, nil), method)
}

// until waits for a state the daemon reaches on its own.
func (j *journey) until(what string, ok func() bool) {
	j.Helper()
	require.Eventually(j, ok, testenv.Wait, 5*time.Millisecond, what)
}

func (j *journey) status() player.Status { return request[player.Status](j, "player.status", nil) }

// playing waits until the track called title plays.
func (j *journey) playing(title string) {
	j.Helper()
	var st player.Status
	ok := testenv.Poll(func() bool {
		st = j.status()
		return st.State == player.StatePlaying && st.Track != nil && st.Track.Title == title
	})
	require.True(j, ok, "%q never played; status %s", title, asJSON(st))
}

func asJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func titles(tracks []source.Track) []string {
	var out []string
	for _, t := range tracks {
		out = append(out, t.Title)
	}
	return out
}

// song is a tagged track of silence.
type song struct {
	Title, Artist, Album string
	Track, Seconds       int
}

// album is n songs of half a minute.
func album(artist, name string, n int) []song {
	var out []song
	for i := range n {
		out = append(out, song{Title: fmt.Sprintf("%s %d", name, i+1), Artist: artist, Album: name, Track: i + 1, Seconds: 30})
	}
	return out
}

// writeMusic writes the songs as WAV files below dir and returns their paths.
func writeMusic(t testing.TB, dir string, songs ...song) []string {
	t.Helper()
	const rate = 8000
	var paths []string
	for _, s := range songs {
		n := rate * s.Seconds
		data := make([]byte, 44+2*n)
		copy(data, "RIFF")
		binary.LittleEndian.PutUint32(data[4:], uint32(36+2*n))
		copy(data[8:], "WAVEfmt ")
		binary.LittleEndian.PutUint32(data[16:], 16)
		binary.LittleEndian.PutUint16(data[20:], 1)
		binary.LittleEndian.PutUint16(data[22:], 1)
		binary.LittleEndian.PutUint32(data[24:], rate)
		binary.LittleEndian.PutUint32(data[28:], rate*2)
		binary.LittleEndian.PutUint16(data[32:], 2)
		binary.LittleEndian.PutUint16(data[34:], 16)
		copy(data[36:], "data")
		binary.LittleEndian.PutUint32(data[40:], uint32(2*n))
		path := filepath.Join(dir, s.Artist, s.Album, fmt.Sprintf("%02d %s.wav", s.Track, s.Title))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, data, 0o600))
		require.NoError(t, taglib.WriteTags(path, map[string][]string{
			taglib.Title: {s.Title}, taglib.Artist: {s.Artist}, taglib.Album: {s.Album},
			taglib.TrackNumber: {fmt.Sprint(s.Track)}, taglib.Date: {"2021-03-04"},
		}, 0))
		paths = append(paths, path)
	}
	return paths
}

type libraryInfo struct {
	ID, Name, Kind, Error string
	Enabled, Synced       bool
}

func (j *journey) library(id string) libraryInfo {
	j.Helper()
	for _, l := range request[[]libraryInfo](j, "libraries.list", nil) {
		if l.ID == id {
			return l
		}
	}
	return libraryInfo{}
}

// addFolder adds a local library of songs and waits for its scan.
func (j *journey) addFolder(name string, songs ...song) string {
	j.Helper()
	dir := filepath.Join(j.home, "music", name)
	writeMusic(j, dir, songs...)
	lib := request[libraryInfo](j, "libraries.add", params{"kind": "local", "name": name, "folders": []string{dir}})
	j.until("the scan of "+name, func() bool { return len(j.tracks(lib.ID)) == len(songs) })
	return lib.ID
}

func (j *journey) tracks(lib string) []source.Track {
	j.Helper()
	return request[struct{ Tracks []source.Track }](j, "browse.tracks", params{"library": lib}).Tracks
}

// startPython runs one of the fake services of the headless runs and returns
// the port it listens on.
func startPython(t testing.TB, script string, args func(portFile string) []string) string {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	portFile := filepath.Join(t.TempDir(), "port")
	log, err := os.Create(portFile + ".log")
	require.NoError(t, err)
	cmd := exec.Command(python, append([]string{"-I", filepath.Join("..", "..", "..", "scripts", "headless", script)}, args(portFile)...)...)
	cmd.Stdout, cmd.Stderr = log, log
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = log.Close()
	})
	var port []byte
	if !assert.Eventually(t, func() bool {
		port, err = os.ReadFile(portFile)
		return err == nil && len(port) > 0
	}, testenv.Wait, 2*time.Millisecond) {
		out, _ := os.ReadFile(log.Name())
		t.Fatalf("%s did not start: %s", script, out)
	}
	return string(port)
}

// subsonicServer serves songs as an (Open)Subsonic server.
func subsonicServer(j *journey, songs ...song) *server {
	j.Helper()
	dir := j.TempDir()
	paths := writeMusic(j, dir, songs...)
	type albumOf struct {
		Name   string   `json:"name"`
		Tracks []params `json:"tracks"`
	}
	type artistOf struct {
		Name   string     `json:"name"`
		Albums []*albumOf `json:"albums"`
	}
	var artists []*artistOf
	for i, s := range songs {
		a := slices.IndexFunc(artists, func(a *artistOf) bool { return a.Name == s.Artist })
		if a < 0 {
			a, artists = len(artists), append(artists, &artistOf{Name: s.Artist})
		}
		al := slices.IndexFunc(artists[a].Albums, func(al *albumOf) bool { return al.Name == s.Album })
		if al < 0 {
			al, artists[a].Albums = len(artists[a].Albums), append(artists[a].Albums, &albumOf{Name: s.Album})
		}
		artists[a].Albums[al].Tracks = append(artists[a].Albums[al].Tracks, params{"title": s.Title, "track": s.Track, "duration": s.Seconds, "path": paths[i]})
	}
	manifest := filepath.Join(dir, "manifest.json")
	require.NoError(j, os.WriteFile(manifest, []byte(asJSON(params{"artists": artists})), 0o600))
	port := startPython(j, "fakesubsonic.py", func(portFile string) []string { return []string{manifest, portFile} })
	return newServer(j.T, httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:" + port}))
}

// fast plays eight times as fast from the next start of the player on, for a
// journey that has to hear a track out. Faster and the steps between position
// reports are too long to count as heard.
func fast(t testing.TB) {
	t.Cleanup(player.PlayToNothing(8))
}

// event is one line a subscriber gets.
type event struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// subscribe follows topics as an open window does, until the test or the
// daemon ends. Events that nothing takes are dropped.
func (j *journey) subscribe(topics ...string) <-chan event {
	j.Helper()
	sock, err := ipc.FindRunningSocket()
	require.NoError(j, err)
	conn, err := net.Dial("unix", sock)
	require.NoError(j, err)
	j.conns = append(j.conns, conn)
	_, err = io.WriteString(conn, asJSON(params{"id": 1, "method": "subscribe", "params": params{"topics": topics}})+"\n")
	require.NoError(j, err)
	lines := bufio.NewScanner(conn)
	lines.Buffer(nil, 4<<20)
	// The greeting and the reply to subscribe: what follows is missed by nobody.
	require.True(j, lines.Scan() && lines.Scan(), "no reply to subscribe")
	events := make(chan event, 1024)
	go func() {
		for lines.Scan() {
			var ev event
			if json.Unmarshal(lines.Bytes(), &ev) == nil && ev.Event != "" {
				select {
				case events <- ev:
				default:
				}
			}
		}
	}()
	return events
}

// await waits for an event of the topic whose data holds part.
func (j *journey) await(events <-chan event, topic, part string) string {
	j.Helper()
	timeout := time.After(testenv.Wait)
	for {
		select {
		case ev := <-events:
			if ev.Event == topic && strings.Contains(string(ev.Data), part) {
				return string(ev.Data)
			}
		case <-timeout:
			j.Fatalf("no %s event with %q", topic, part)
		}
	}
}

// collectLines sends what r delivers, line by line, until it ends.
func collectLines(r io.Reader, out chan<- string) {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		select {
		case out <- lines.Text():
		default:
		}
	}
}

// screen gives the journey a window to open: a UI tree whose process is the
// test binary, which does nothing.
func (j *journey) screen() {
	j.Helper()
	dir := j.TempDir()
	require.NoError(j, os.WriteFile(filepath.Join(dir, "shell.qml"), nil, 0o600))
	require.NoError(j, os.MkdirAll(filepath.Join(dir, "DCommon", "Widgets"), 0o700))
	require.NoError(j, os.WriteFile(filepath.Join(dir, "DCommon", "Widgets", "DIcon.qml"), nil, 0o600))
	j.Setenv("DMUSIC_SHELL_DIR", dir)
}
