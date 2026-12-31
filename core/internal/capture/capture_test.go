package capture_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/capture"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// The writer takes everything, so a process never blocks on it, and keeps the
// first Max bytes.
func TestHeadKeepsTheFirstBytes(t *testing.T) {
	h := capture.Head{Max: 5}
	for _, p := range []string{"abc", "defg", "hij"} {
		n, err := h.Write([]byte(p))
		require.NoError(t, err)
		assert.Equal(t, len(p), n)
	}
	assert.Equal(t, "abcde", h.String())
	assert.Equal(t, []byte("abcde"), h.Bytes())
}
