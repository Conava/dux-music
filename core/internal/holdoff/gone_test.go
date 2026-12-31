package holdoff

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestALibraryThatIsGoneWaitsAsAWhole(t *testing.T) {
	b := New(func(string) time.Duration { return 0 })
	assert.True(t, b.Later(source.Ref{Library: "nd", ID: "1"}, source.ErrNoMusic))
	code, waits := b.Waits(source.Ref{Library: "nd", ID: "2"})
	assert.True(t, waits, "not asked song by song")
	assert.Equal(t, source.ErrNoMusic.Code, code)
	_, waits = b.Waits(source.Ref{Library: "other", ID: "1"})
	assert.False(t, waits)
}

// A drive that isn't there fails for every song, and the server's index may not
// say so.
func TestSongsInARowWithoutAFileHoldTheirLibrary(t *testing.T) {
	b := New(func(string) time.Duration { return 0 })
	try := func(id string, err error) { b.Tried(source.Ref{Library: "nd", ID: id}, err) }
	missing := fmt.Errorf("couldn't keep it: %w", source.ErrFileMissing)
	waits := func() bool {
		_, waits := b.Waits(source.Ref{Library: "nd", ID: "next"})
		return waits
	}

	for _, id := range []string{"1", "2", "3", "4", "4", "4", "4", "4"} {
		try(id, missing)
	}
	assert.False(t, waits(), "one song tried again is one song")
	try("5", nil)
	for _, id := range []string{"5", "6", "7", "8"} {
		try(id, missing)
	}
	try("x", errors.New("something else"))
	assert.False(t, waits(), "a song that got through ends the row")
	assert.False(t, b.MissingHeld("nd"))

	try("9", missing)

	assert.True(t, waits())
	assert.True(t, b.MissingHeld("nd"))
	code, _ := b.Waits(source.Ref{Library: "nd", ID: "next"})
	assert.Empty(t, code, "nothing to tell")
	_, hand := b.WaitsFor(source.Ref{Library: "nd", ID: "next"}, true)
	assert.False(t, hand, "a song picked by hand is tried")
	try("next", nil)
	assert.False(t, waits(), "and ends the hold once it gets through")
}
