package cache

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The estimate for an unmeasured track is the median of what was measured in
// its library, each track once, or a constant while that is too little.
func TestTypicalGain(t *testing.T) {
	// odd ones out in another library, which must not count
	for _, tt := range []struct {
		name            string
		probes, entries []float64
		// both are tracks measured by a probe and again as a copy.
		both int
		want float64
	}{
		{name: "nothing measured", want: defaultGain},
		{name: "too few", probes: []float64{-3, -3, -3}, want: defaultGain},
		{name: "median of probes", probes: []float64{-20, -12, -12, -11, -11, -11, -4, -4, -4, 0}, want: -11},
		{name: "median of both kinds", probes: []float64{-9, -9, -9, -9, -9}, entries: []float64{-7, -7, -7, -7, -7, -7}, want: -7},
		{name: "a track counts once", probes: []float64{-9, -9, -9, -9, -9}, entries: []float64{-7, -7, -7, -7, -7}, both: 5, want: defaultGain},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e := setup(t, "", nil, nil)
			probe := func(lib, id string, gain float64) {
				_, err := e.c.db.ExecContext(ctx, "INSERT INTO probes (library_id, id, gain) VALUES (?, ?, ?)", lib, id, gain)
				require.NoError(t, err)
			}
			for i, g := range tt.probes {
				probe(e.lib, fmt.Sprint("p", i), g)
			}
			for i := range 20 {
				probe("other", fmt.Sprint(i), -30)
			}
			for i, g := range tt.entries {
				id := fmt.Sprint("e", i)
				if i < tt.both {
					id = fmt.Sprint("p", i)
				}
				_, err := e.c.db.ExecContext(ctx, `INSERT INTO entries (library_id, id, file, size, added, used, track, gain)
					VALUES (?, ?, ?, 1, 1, 1, '{}', ?)`, e.lib, id, id, g)
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, e.c.TypicalGain(ctx, e.lib))
		})
	}
}
