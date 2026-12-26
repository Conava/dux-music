// Hundreds of libraries one after another: the race detector finds nothing
// there and makes it several times slower.
//go:build !race

package library

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNoOrderOfEventsLeavesALibraryToBeRemoved(t *testing.T) {
	names := make([]string, 0, len(cabinEvents))
	for name := range cabinEvents {
		names = append(names, name)
	}
	slices.Sort(names)
	for start, before := range cabinStarts {
		for _, first := range names {
			for _, then := range names {
				c := newCabin(t)
				c.do(before...)
				c.do(first, then)
				// Only a wrong server taken from the first address stays when
				// the addresses are corrected; removing the second one ends it.
				wrong := c.known() == "wrong first"
				c.correct()
				if wrong {
					c.do("go home", "remove it")
					c.correct()
				}
				require.True(t, c.works(), "%s: %s, %s", start, first, then)
			}
		}
	}
}
