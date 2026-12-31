package link

import (
	"net"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) {
	// A muted server still confirms what it is sent, unlike a dead path.
	real := Unsent
	Unsent = func(c net.Conn) bool { return testenv.Muted(c) || real(c) }
	testenv.Main(m)
}
