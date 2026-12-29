package link

import (
	"io"
	"net"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReceivedCountsWhatTheConnectionsTookIn(t *testing.T) {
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
