package link

import (
	"errors"
	"io"
	"net"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestReceivedCountsWhatTheConnectionsTookIn(t *testing.T) {
	proc, err := unix.PidfdOpen(os.Getpid(), 0)
	require.NoError(t, err)
	defer func() { _ = unix.Close(proc) }()
	// Docker's default seccomp profile forbids it.
	fd, err := unix.PidfdGetfd(proc, proc, 0)
	if errors.Is(err, unix.EPERM) {
		t.Skip("the kernel doesn't hand out a process's sockets here")
	}
	require.NoError(t, err)
	require.NoError(t, unix.Close(fd))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()
	c, err := net.Dial("tcp", l.Addr().String())
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	s, err := l.Accept()
	require.NoError(t, err)
	defer func() { _ = s.Close() }()

	before := Received(os.Getpid())
	const sent = 4096
	_, err = s.Write(make([]byte, sent))
	require.NoError(t, err)
	_, err = io.ReadFull(c, make([]byte, sent))
	require.NoError(t, err)
	assert.GreaterOrEqual(t, Received(os.Getpid())-before, uint64(sent))
}
