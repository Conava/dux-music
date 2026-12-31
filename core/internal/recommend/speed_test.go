package recommend

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// The history of ten years and more, read whole for each new day.
func TestAHundredThousandListensAreReadInTime(t *testing.T) {
	testenv.NotUnderRace(t, "measures time; TestTheDaemonPreparesInTheBackgroundAndSaysSo runs the same goroutines")
	l := newListener(t, 1000, Online{})
	const listens = 100_000
	in := make([]history.Imported, listens)
	for i := range in {
		in[i] = history.Imported{Track: l.shop.order[(i*i)%len(l.shop.order)], StartedAt: noon.Add(-time.Duration(i) * 50 * time.Minute).Unix(), Heard: 200}
	}
	added, err := l.store.Import(t.Context(), in, nil)
	require.NoError(t, err)
	require.Equal(t, listens, added)
	for d := range 60 {
		var batch []history.Suggestion
		for i := range 200 {
			batch = append(batch, history.Suggestion{Shelf: ShelfDiscover, Library: "l", Kind: "album", ID: fmt.Sprintf("al%d-0", (d*7+i)%1000), Artist: fmt.Sprintf("artist %d", (d*7+i)%1000), Shown: true, Passed: i%2 == 0, Position: i})
		}
		require.NoError(t, l.store.Suggested(t.Context(), batch))
		l.pass(day)
	}

	_, err = l.svc.Home(t.Context())
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, l.svc.Prepare(t.Context()))
	prepared := time.Since(start)
	start = time.Now()
	h, err := l.svc.Home(t.Context())
	require.NoError(t, err)
	answered := time.Since(start)
	assert.Greater(t, len(h.Shelves), 3)
	t.Logf("prepared in %v, answered in %v", prepared, answered)
	assert.Less(t, prepared, 5*time.Second)
	assert.Less(t, answered, 200*time.Millisecond)
}
