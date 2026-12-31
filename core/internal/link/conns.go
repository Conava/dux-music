package link

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

var errGone = fmt.Errorf("%w: the connection's address is gone", source.ErrNoConnection)

// open are the connections of this process that Drop may close.
var open = struct {
	sync.Mutex
	conns map[*tracked]bool
}{conns: map[*tracked]bool{}}

type tracked struct {
	net.Conn
	dropped atomic.Bool
}

// Tracked is c, closed by Drop once its local address is gone.
func Tracked(c net.Conn) net.Conn {
	if t, ok := c.(*tracked); ok {
		return t
	}
	t := &tracked{Conn: c}
	open.Lock()
	defer open.Unlock()
	open.conns[t] = true
	return t
}

func (t *tracked) Read(p []byte) (int, error) {
	n, err := t.Conn.Read(p)
	return n, t.explain(err)
}

func (t *tracked) Write(p []byte) (int, error) {
	n, err := t.Conn.Write(p)
	return n, t.explain(err)
}

func (t *tracked) explain(err error) error {
	if err != nil && t.dropped.Load() {
		return errGone
	}
	return err
}

func (t *tracked) Close() error {
	open.Lock()
	delete(open.conns, t)
	open.Unlock()
	return t.Conn.Close()
}

// Drop closes every connection, also one in use, whose local address is gone,
// and returns how many.
func Drop(gone func(netip.Addr) bool) int {
	open.Lock()
	var dead []*tracked
	for t := range open.conns {
		if a, err := netip.ParseAddrPort(t.LocalAddr().String()); err == nil && gone(plain(a.Addr())) {
			dead = append(dead, t)
		}
	}
	open.Unlock()
	for _, t := range dead {
		t.dropped.Store(true)
		_ = t.Close()
	}
	return len(dead)
}

// Unsent says the kernel still holds bytes of c that the other end never
// confirmed, so a request on it can't have been answered. False when it can't
// tell. Tests replace it: loopback confirms everything.
var Unsent = unsent

func unsent(c net.Conn) bool {
	for {
		switch w := c.(type) {
		case *tracked:
			c = w.Conn
		case interface{ NetConn() net.Conn }:
			c = w.NetConn()
		case syscall.Conn:
			raw, err := w.SyscallConn()
			if err != nil {
				return false
			}
			held := false
			_ = raw.Control(func(fd uintptr) {
				info, err := unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
				held = err == nil && (info.Unacked > 0 || info.Notsent_bytes > 0)
			})
			return held
		default:
			return false
		}
	}
}

func plain(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }

type dialFunc = func(context.Context, string, string) (net.Conn, error)

// Tune makes tr's connections ones Drop can close, and has it ping the HTTP/2
// ones so that a silent one doesn't stay in the pool.
func Tune(tr *http.Transport) {
	dial := tr.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: dialTimeout}).DialContext
		// Go turns HTTP/2 off on a transport with its own dialer.
		tr.ForceAttemptHTTP2 = tr.ForceAttemptHTTP2 || tr.TLSClientConfig == nil
	}
	tr.DialContext = trackDial(dial)
	h2 := http.HTTP2Config{}
	if tr.HTTP2 != nil {
		h2 = *tr.HTTP2
	}
	h2.SendPingTimeout, h2.PingTimeout = pingAfter, pingTimeout
	tr.HTTP2 = &h2
}

func trackDial(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return Tracked(c), nil
	}
}

// Holds says whether the process has a TCP connection whose local address is
// gone, as far as the kernel tells: a program's own connections can't be closed
// from here.
func Holds(pid int, gone func(netip.Addr) bool) bool {
	dir := fmt.Sprintf("/proc/%d", pid)
	fds, err := os.ReadDir(dir + "/fd")
	if err != nil {
		return false
	}
	sockets := map[string]bool{}
	for _, fd := range fds {
		to, err := os.Readlink(dir + "/fd/" + fd.Name())
		if inode, ok := strings.CutPrefix(to, "socket:["); err == nil && ok {
			sockets[strings.TrimSuffix(inode, "]")] = true
		}
	}
	for _, table := range []string{"/net/tcp", "/net/tcp6"} {
		f, err := os.Open(dir + table)
		if err != nil {
			continue
		}
		found := scanTCP(bufio.NewScanner(f), sockets, gone)
		_ = f.Close()
		if found {
			return true
		}
	}
	return false
}

// Received is how many bytes the process's TCP connections have taken in, 0
// where the kernel doesn't let it be asked: only a process of our own can be.
func Received(pid int) uint64 {
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return 0
	}
	proc, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = unix.Close(proc) }()
	var total uint64
	for _, f := range fds {
		to, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, f.Name()))
		n, numErr := strconv.Atoi(f.Name())
		if err != nil || numErr != nil || !strings.HasPrefix(to, "socket:[") {
			continue
		}
		fd, err := unix.PidfdGetfd(proc, n, 0)
		if err != nil {
			continue
		}
		if info, err := unix.GetsockoptTCPInfo(fd, unix.IPPROTO_TCP, unix.TCP_INFO); err == nil {
			total += info.Bytes_received
		}
		_ = unix.Close(fd)
	}
	return total
}

// scanTCP reads a /proc/net/tcp table: local address second, state fourth,
// inode tenth.
func scanTCP(lines *bufio.Scanner, sockets map[string]bool, gone func(netip.Addr) bool) bool {
	const listening = "0A"
	for lines.Scan() {
		f := strings.Fields(lines.Text())
		if len(f) < 10 || f[3] == listening || !sockets[f[9]] {
			continue
		}
		host, _, _ := strings.Cut(f[1], ":")
		b, err := hex.DecodeString(host)
		if err != nil {
			continue
		}
		// The kernel prints each 32-bit word in the machine's byte order.
		for i := 0; i+4 <= len(b); i += 4 {
			binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(b[i:]))
		}
		if a, ok := netip.AddrFromSlice(b); ok && gone(plain(a)) {
			return true
		}
	}
	return false
}
