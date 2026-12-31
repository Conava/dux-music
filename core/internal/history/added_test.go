package history

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A first sight never takes the place of a source's own date.
func TestKeptTracksPreferTheSourcesDate(t *testing.T) {
	dated, seen := source.Track{Added: 10}, source.Track{Added: 90, AddedSeen: true}
	for name, tc := range map[string]struct{ now, old, want source.Track }{
		"none now":          {source.Track{}, seen, seen},
		"seen now":          {seen, dated, dated},
		"dated now":         {dated, seen, dated},
		"nothing held":      {seen, source.Track{}, seen},
		"newer source date": {source.Track{Added: 20}, dated, source.Track{Added: 20}},
	} {
		t.Run(name, func(t *testing.T) {
			got := tc.now
			keepKnown(&got, tc.old)
			assert.Equal(t, [2]any{tc.want.Added, tc.want.AddedSeen}, [2]any{got.Added, got.AddedSeen})
		})
	}
}
