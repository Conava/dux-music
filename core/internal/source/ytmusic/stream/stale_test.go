package stream

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ageGate = `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm your age","desktopLegacyAgeGateReason":1}}`

func TestStaleCookieDirsAreThoseWithoutTheirProcess(t *testing.T) {
	root := t.TempDir()
	self, started := os.Getpid(), startTime(os.Getpid())
	require.NotZero(t, started)
	dirs := map[string]bool{ // name: kept
		fmt.Sprintf("%s%d-%d-1", cookieDirPrefix, self, started):   true,
		fmt.Sprintf("%s%d-%d-2", cookieDirPrefix, self, started-1): false, // the id is in use again
		fmt.Sprintf("%s%d-%d-3", cookieDirPrefix, 1<<30, started):  false,
		cookieDirPrefix + "old-name":                               false,
		"unrelated":                                                true,
	}
	for name := range dirs {
		require.NoError(t, os.Mkdir(filepath.Join(root, name), 0o700))
	}
	removeStaleIn(root)
	for name, kept := range dirs {
		_, err := os.Stat(filepath.Join(root, name))
		assert.Equal(t, kept, err == nil, name)
	}
}
