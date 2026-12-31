package player

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/capture"
	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/player/engine"
)

// Variables so tests can shorten them.
var (
	commandTimeout = 5 * time.Second
	startTimeout   = 5 * time.Second
	// readyTimeout guards a new mpv whose core never comes up: it is
	// killed and started once more.
	readyTimeout = 15 * time.Second
)

const (
	// mpv lines are small; a metadata blob with an embedded lyric tag is the
	// largest thing it sends.
	maxLine = 4 << 20
)

// message is one line from mpv: a reply when Event is empty, an event
// otherwise.
type message struct {
	RequestID int64           `json:"request_id"`
	Error     string          `json:"error"`
	Data      json.RawMessage `json:"data"`

	Event     string `json:"event"`
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Reason    string `json:"reason"`
	FileError string `json:"file_error"`
	EntryID   int64  `json:"playlist_entry_id"`

	// log-message events
	Prefix string `json:"prefix"`
	Level  string `json:"level"`
	Text   string `json:"text"`

	// read counts the messages of its connection, in the order they came.
	read int64
}

func parseMessage(line []byte) (message, error) {
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		return message{}, fmt.Errorf("decode mpv message: %w", err)
	}
	if m.Event == "" && m.RequestID == 0 {
		return message{}, errors.New("mpv message is neither a reply nor an event")
	}
	return m, nil
}

func (m message) isReply() bool { return m.Event == "" }

// replyError maps mpv's "error" field to a Go error; "success" is nil.
func (m message) replyError() error {
	if m.Error == "" || m.Error == "success" {
		return nil
	}
	return fmt.Errorf("mpv: %s", m.Error)
}

// conn is a JSON IPC connection to one mpv process.
type conn struct {
	nc     net.Conn
	writeM sync.Mutex
	nextID atomic.Int64

	// backend names the peer in errors: "mpv" or "the built-in player".
	backend string

	mu      sync.Mutex
	pending map[int64]chan message
	closed  bool

	// Events queue without bound: a blocked reader would starve replies,
	// and a dropped start-file would desync the queue.
	events []message
	// pauseSet is the read of the reply to the last pause set through command.
	pauseSet int64
	notify   chan struct{}
	done     chan struct{}
	err      error
}

func newConn(nc net.Conn, backend string) *conn {
	c := &conn{
		nc:      nc,
		backend: backend,
		pending: make(map[int64]chan message),
		notify:  make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *conn) readLoop() {
	sc := bufio.NewScanner(c.nc)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for read := int64(1); sc.Scan(); read++ {
		m, err := parseMessage(sc.Bytes())
		if err != nil {
			continue
		}
		m.read = read
		if m.isReply() {
			c.deliver(m)
			continue
		}
		c.mu.Lock()
		c.events = append(c.events, m)
		c.mu.Unlock()
		select {
		case c.notify <- struct{}{}:
		default:
		}
	}
	err := sc.Err()
	if err == nil {
		err = fmt.Errorf("%s closed the connection", c.backend)
	}
	c.shutdown(err)
}

func (c *conn) deliver(m message) {
	c.mu.Lock()
	ch, ok := c.pending[m.RequestID]
	delete(c.pending, m.RequestID)
	c.mu.Unlock()
	if ok {
		ch <- m
	}
}

// outdated says m reports the pause state from before the last pause set: mpv
// sends events and replies in order, so what came before the reply is older.
func (c *conn) outdated(m message) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return m.read < c.pauseSet
}

// takeEvents returns and clears the queued events.
func (c *conn) takeEvents() []message {
	c.mu.Lock()
	defer c.mu.Unlock()
	evs := c.events
	c.events = nil
	return evs
}

func (c *conn) shutdown(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	c.err = err
	c.nc.Close()
	close(c.done)
}

// cause is why the connection ended, nil while it is open.
func (c *conn) cause() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *conn) close() { c.shutdown(errors.New("connection closed")) }

// command sends args as an mpv command and waits for its reply.
func (c *conn) command(ctx context.Context, args ...any) (json.RawMessage, error) {
	return c.commandWithin(ctx, commandTimeout, args...)
}

func (c *conn) commandWithin(ctx context.Context, timeout time.Duration, args ...any) (json.RawMessage, error) {
	return c.send(ctx, timeout, map[string]any{"command": args}, args)
}

// commandAsync is commandWithin for a command that takes long: mpv answers the
// others meanwhile.
func (c *conn) commandAsync(ctx context.Context, timeout time.Duration, args ...any) (json.RawMessage, error) {
	return c.send(ctx, timeout, map[string]any{"command": args, "async": true}, args)
}

func (c *conn) send(ctx context.Context, timeout time.Duration, req map[string]any, args []any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	id := c.nextID.Add(1)
	req["request_id"] = id
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, fmt.Errorf("mpv %v: %w", args[0], c.err)
	}
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	c.writeM.Lock()
	_ = c.nc.SetWriteDeadline(time.Now().Add(commandTimeout))
	_, err = c.nc.Write(append(line, '\n'))
	c.writeM.Unlock()
	if err != nil {
		return nil, fmt.Errorf("mpv %v: write: %w", args[0], err)
	}

	select {
	case m := <-ch:
		err := m.replyError()
		if err == nil && len(args) > 1 && args[0] == "set_property" && args[1] == "pause" {
			c.mu.Lock()
			c.pauseSet = m.read
			c.mu.Unlock()
		}
		return m.Data, err
	case <-c.done:
		return nil, fmt.Errorf("mpv %v: %w", args[0], c.err)
	case <-ctx.Done():
		return nil, fmt.Errorf("mpv %v: %w", args[0], ctx.Err())
	}
}

// process is a running mpv with its IPC connection, or the built-in engine
// answering the same IPC in-process.
type process struct {
	builtin bool
	// pid is mpv's, 0 for the engine.
	pid int
	// signal reaches mpv's process; nil for the engine, which ends with conn.
	signal func(os.Signal) error
	conn   *conn
	socket string
	exited chan struct{}
	// exitErr is how the process ended; read it after exited closes.
	exitErr error
}

// builtinOutput is where the built-in engine plays; tests replace it.
var builtinOutput = func(ctx context.Context) (engine.Output, error) { return engine.Pulse(ctx) }

// startBuiltin starts the built-in engine; env is what mpv would get
// (PIPEWIRE_PROPS).
func startBuiltin(ctx context.Context, env []string) (*process, error) {
	out, err := builtinOutput(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNoSound, err)
	}
	a, b := net.Pipe()
	p := &process{builtin: true, exited: make(chan struct{})}
	go func() {
		defer close(p.exited)
		p.exitErr = engine.Serve(a, out, playEnv("", env))
		if p.exitErr != nil {
			log.Debugf("built-in player stopped: %v", p.exitErr)
		}
	}()
	p.conn = newConn(b, "the built-in player")
	if _, err := p.conn.command(ctx, "get_property", "mpv-version"); err != nil {
		p.kill()
		return nil, fmt.Errorf("built-in player: %w", err)
	}
	return p, nil
}

func baseArgs(socket string) []string {
	return []string{
		"--idle=yes",
		"--no-video",
		"--audio-display=no",
		"--no-terminal",
		"--no-config",
		"--input-default-bindings=no",
		"--prefetch-playlist=yes",
		"--network-timeout=20",
		// FFmpeg's default for https is no certificate check; stream URLs
		// carry credentials.
		"--tls-verify=yes",
		// A playlist or .ref file must not make mpv open other URLs or files.
		"--access-references=no",
		"--audio-client-name=dmusic",
		"--input-ipc-server=" + socket,
	}
}

// scriptArgs turns off mpv's built-in scripts and youtube-dl hook. An mpv
// built without scripting lacks these options and won't start with them;
// it can't run scripts anyway.
func scriptArgs(ctx context.Context, binary string) []string {
	var args []string
	for _, a := range []string{"--load-scripts=no", "--ytdl=no"} {
		if !rejectsOption(ctx, binary, a) {
			args = append(args, a)
		}
	}
	return args
}

// scriptProbe keeps scriptArgs for one mpv binary, so a backend restart
// doesn't probe again until the file at that path changes.
type scriptProbe struct {
	key    scriptProbeKey
	result []string
}

type scriptProbeKey struct {
	path string
	mod  time.Time
	size int64
}

// args is scriptArgs for binary, probed again only when its resolved path,
// modification time or size differs from the last probe.
func (c *scriptProbe) args(ctx context.Context, binary string) []string {
	path, err := exec.LookPath(binary)
	if err != nil {
		return scriptArgs(ctx, binary)
	}
	info, err := os.Stat(path)
	if err != nil {
		return scriptArgs(ctx, path)
	}
	key := scriptProbeKey{path: path, mod: info.ModTime(), size: info.Size()}
	if c.key == key {
		return slices.Clip(c.result)
	}
	result := scriptArgs(ctx, path)
	if ctx.Err() == nil {
		c.key, c.result = key, result
	}
	return slices.Clip(result)
}

// rejectsOption says whether mpv refuses arg. mpv parses every option
// before it handles --version and exits with 1 on an unknown one; any other
// outcome keeps the option.
func rejectsOption(ctx context.Context, binary, arg string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var exitErr *exec.ExitError
	err := exec.CommandContext(ctx, binary, "--no-config", arg, "--version").Run()
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && ctx.Err() == nil
}

// playEnv is env plus the opt-out from WirePlumber's remembered target, which
// would pin each new stream to the output a mixer once moved the app to, over
// the default one. A process has one PIPEWIRE_PROPS, so env's or else the
// inherited one is merged in.
func playEnv(inherited string, env []string) []string {
	const key = "PIPEWIRE_PROPS="
	out, props := []string(nil), inherited
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key); ok {
			props = v
		} else {
			out = append(out, kv)
		}
	}
	props = strings.TrimSpace(props)
	if inner, ok := strings.CutPrefix(props, "{"); ok {
		props = strings.TrimSpace(strings.TrimSuffix(inner, "}"))
	}
	if props != "" {
		props += " "
	}
	return append(out, key+"{ state.restore-target = false "+props+"}")
}

// loopbackDirect keeps mpv's requests to this machine away from a proxy: the
// stream addresses there carry sign-ins, which the proxy would get in clear
// text.
func loopbackDirect(vars []string) []string {
	set := map[string]string{}
	for _, kv := range vars {
		if key, value, _ := strings.Cut(kv, "="); strings.EqualFold(key, "no_proxy") {
			set[key] = value
		}
	}
	for _, key := range []string{"no_proxy", "NO_PROXY"} {
		kept, ok := set[key]
		if !ok {
			kept = cmp.Or(set["no_proxy"], set["NO_PROXY"])
		}
		// "*" alone means every host; with more beside it mpv no longer reads it so.
		if kept == "*" {
			vars = append(vars, key+"=*")
			continue
		}
		if kept != "" {
			kept += ","
		}
		vars = append(vars, key+"="+kept+"127.0.0.1,localhost,::1")
	}
	return vars
}

func startProcess(ctx context.Context, binary, socket string, extra, env []string) (*process, error) {
	_ = os.Remove(socket)
	args := append(baseArgs(socket), extra...)
	cmd := exec.Command(binary, args...)
	cmd.Env = loopbackDirect(append(os.Environ(), playEnv(os.Getenv("PIPEWIRE_PROPS"), env)...))
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := StartLocked(cmd); err != nil {
		return nil, fmt.Errorf("start mpv: %w", err)
	}
	p := &process{pid: cmd.Process.Pid, signal: cmd.Process.Signal, socket: socket, exited: make(chan struct{})}
	go func() {
		p.exitErr = cmd.Wait()
		close(p.exited)
	}()

	nc, err := dialSocket(ctx, socket, p.exited)
	if err != nil {
		p.kill()
		return nil, err
	}
	if err := p.attach(ctx, nc); err != nil {
		return nil, err
	}
	return p, nil
}

// attach takes over the connection to a started mpv and waits for its core;
// it kills an mpv that doesn't answer.
func (p *process) attach(ctx context.Context, nc net.Conn) error {
	p.conn = newConn(nc, "mpv")
	if _, err := p.conn.commandWithin(ctx, readyTimeout, "get_property", "mpv-version"); err != nil {
		p.kill()
		return fmt.Errorf("mpv started but did not answer within %s: %w", readyTimeout, err)
	}
	return nil
}

// pipewireReachable says whether a PipeWire server answers where libpipewire
// looks for it. mpv 0.41 lists audio devices through every backend, and its
// PipeWire backend sometimes deadlocks mpv's core when it can't connect, so
// without a server the device list is never asked for.
func pipewireReachable() bool {
	name := cmp.Or(os.Getenv("PIPEWIRE_REMOTE"), "pipewire-0")
	if !filepath.IsAbs(name) {
		name = filepath.Join(cmp.Or(os.Getenv("PIPEWIRE_RUNTIME_DIR"), os.Getenv("XDG_RUNTIME_DIR")), name)
	}
	c, err := net.DialTimeout("unix", name, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func dialSocket(ctx context.Context, socket string, exited <-chan struct{}) (net.Conn, error) {
	deadline := time.Now().Add(startTimeout)
	for {
		nc, err := net.DialTimeout("unix", socket, time.Second)
		if err == nil {
			return nc, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("mpv ipc socket did not come up: %w", err)
		}
		select {
		case <-exited:
			return nil, errors.New("mpv exited during startup")
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Pdeathsig fires when the thread that forked the child exits, not the
// process, and the Go runtime retires idle threads. Children started
// through StartLocked are forked from one locked thread that never exits.
var spawner = sync.OnceValue(func() chan func() {
	ch := make(chan func())
	go func() {
		runtime.LockOSThread()
		for f := range ch {
			f()
		}
	}()
	return ch
})

// StartLocked is cmd.Start for a child that sets Pdeathsig.
func StartLocked(cmd *exec.Cmd) error {
	errc := make(chan error, 1)
	spawner() <- func() { errc <- cmd.Start() }
	return <-errc
}

// kill ends the backend and returns once it is gone.
func (p *process) kill() {
	p.release()
	p.wait()
}

// release closes the connection, frees the socket's path for the next mpv
// and asks the backend to end. It doesn't block.
func (p *process) release() {
	if p.conn != nil {
		p.conn.close()
	}
	if p.socket != "" {
		_ = os.Remove(p.socket)
	}
	if p.signal != nil {
		_ = p.signal(syscall.SIGTERM)
	}
}

// wait follows release until the backend is gone, killing an mpv that takes
// more than two seconds.
func (p *process) wait() {
	select {
	case <-p.exited:
	case <-time.After(2 * time.Second):
		if p.signal == nil {
			log.Warnf("built-in player did not stop")
			return
		}
		_ = p.signal(os.Kill)
		<-p.exited
	}
}

// MinMPV is the oldest mpv the player is tested with.
var MinMPV = [2]int{0, 38}

var mpvVersionPattern = regexp.MustCompile(`^mpv v?(\d+)\.(\d+)`)

// CheckMPV runs `mpv --version` and returns its version, or why it can't be used.
func CheckMPV(ctx context.Context, binary string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--version")
	out := capture.Head{Max: 4 << 10}
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s --version: %w", binary, err)
	}
	line, _, _ := strings.Cut(out.String(), "\n")
	m := mpvVersionPattern.FindStringSubmatch(line)
	if m == nil {
		return "", fmt.Errorf("%s --version printed %q, not an mpv version", binary, logtext.Clean(line))
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	version := m[1] + "." + m[2]
	if major < MinMPV[0] || major == MinMPV[0] && minor < MinMPV[1] {
		return version, fmt.Errorf("mpv %s is too old; dmusic needs %d.%d or newer", version, MinMPV[0], MinMPV[1])
	}
	return version, nil
}
