package testenv

import (
	"net"
	"sync"
	"sync/atomic"
)

// mutable is a conn whose traffic can be swallowed both ways without closing
// it, the way a connection is left when its interface goes away.
type mutable struct {
	net.Conn
	dead *atomic.Bool
}

func (c mutable) Read(p []byte) (int, error) {
	for {
		n, err := c.Conn.Read(p)
		if err != nil || !c.dead.Load() {
			return n, err
		}
	}
}

// muted are the addresses of the peers Mute silenced.
var muted sync.Map

// Muted says a connection of this process goes to a silenced peer. A real
// dead path confirms no bytes, which loopback always does, so a test that
// mutes puts this in place of link.Unsent.
func Muted(c net.Conn) bool {
	_, ok := muted.Load(c.LocalAddr().String())
	return ok
}

func (c mutable) Write(p []byte) (int, error) {
	if c.dead.Load() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// NetConn is the connection that is being muted.
func (c mutable) NetConn() net.Conn { return c.Conn }

// MuteListener accepts connections that Mute can silence.
type MuteListener struct {
	net.Listener
	mu    sync.Mutex
	conns []mutable
}

func (l *MuteListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	dead := &atomic.Bool{}
	l.mu.Lock()
	l.conns = append(l.conns, mutable{c, dead})
	l.mu.Unlock()
	return mutable{c, dead}, nil
}

// Mute silences every connection made so far and returns their number.
func (l *MuteListener) Mute() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.conns {
		c.dead.Store(true)
		muted.Store(c.RemoteAddr().String(), true)
	}
	return len(l.conns)
}
