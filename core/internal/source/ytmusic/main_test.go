package ytmusic

import (
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// testRate takes the pauses between requests out of the tests; the limiter
// has tests of its own.
const testRate = 1000

func TestMain(m *testing.M) { testenv.Main(m, func() { clientRate = testRate }) }
