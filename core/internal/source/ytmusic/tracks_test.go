package ytmusic

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestTrackCacheKeepsTheMostRecentlyUsed(t *testing.T) {
	t.Run("the least recently used track is dropped", func(t *testing.T) {
		c := newTrackCache(3)
		for i := 1; i <= 3; i++ {
			c.put([]source.Track{{ID: fmt.Sprint("t", i)}})
		}
		_, ok := c.get("t1") // t1 is now the newest, t2 the oldest
		assert.True(t, ok)

		c.put([]source.Track{{ID: "t4"}})

		_, gone := c.get("t2")
		assert.False(t, gone, "the least recently used track is dropped")
		for _, id := range []string{"t1", "t3", "t4"} {
			_, ok := c.get(id)
			assert.True(t, ok, id)
		}
	})
	t.Run("a second put replaces, and a track without id is ignored", func(t *testing.T) {
		c := newTrackCache(2)
		c.put([]source.Track{{ID: "a", Title: "old"}, {Title: "no id"}})
		c.put([]source.Track{{ID: "a", Title: "new"}})

		got, ok := c.get("a")
		assert.True(t, ok)
		assert.Equal(t, "new", got.Title)
		assert.Equal(t, 1, c.ll.Len())
	})
}
