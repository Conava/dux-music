package aifilter

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Rows noted again while browsing add nothing, so nothing is written again.
func TestNotingAKnownTrackAgainDoesNotRewriteTheEvidence(t *testing.T) {
	const artist = "UCartistFFFFFFFFFFFFFFFF"
	for name, labelled := range map[string]int{"labelled": 3, "clean": 0} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			clk := &clock{}
			clk.now.Store(1_000_000)
			ck := newTestChecker(t, evidenceServer(t, artist, labelled), clk, dir)
			seed(t, ck, artist, "", labelled, 3-labelled)
			ck.Flush()
			file := filepath.Join(dir, evidenceFile)
			first, err := os.ReadFile(file)
			require.NoError(t, err)
			require.NoError(t, os.Remove(file))

			clk.now.Add(60)
			for i := range 3 {
				ck.NoteTrack(fmt.Sprintf("%s%03d", artist[:8], i), artist, "")
			}
			ck.Flush()
			assert.NoFileExists(t, file)
			assert.NotEmpty(t, first)
		})
	}
}
