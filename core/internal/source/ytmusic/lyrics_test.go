package ytmusic

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestLyricsComeFromTheLyricsTabAsPlainLines(t *testing.T) {
	t.Run("the tab gives plain lines", func(t *testing.T) {
		t.Parallel()
		srv := newCoreServer(t)
		srv.next[coreVideo] = coreFixture(t, "next-radio.json")
		srv.browse["MPLYt_9x5Za81pHy6"] = coreFixture(t, "lyrics.json")
		src := coreSource(t, srv)

		l, err := src.Lyrics(t.Context(), coreVideo)
		require.NoError(t, err)

		assert.Empty(t, l.Synced, "no timing")
		lines := bytes.Split([]byte(l.Plain), []byte("\n"))
		require.Len(t, lines, 12)
		assert.Equal(t, "Lyric line 1", string(lines[0]))
		assert.Equal(t, "Lyric line 12", string(lines[11]))
		assert.NotContains(t, l.Plain, "\r")
	})
	t.Run("a track without the tab has none and asks for none", func(t *testing.T) {
		t.Parallel()
		srv := newCoreServer(t)
		noTab := bytes.ReplaceAll(coreFixture(t, "next-radio.json"), []byte("MUSIC_PAGE_TYPE_TRACK_LYRICS"), []byte("MUSIC_PAGE_TYPE_NOTHING"))
		srv.next[coreVideo] = noTab
		src := coreSource(t, srv)

		l, err := src.Lyrics(t.Context(), coreVideo)

		require.NoError(t, err)
		assert.Empty(t, l.Plain)
		assert.Empty(t, l.Synced)
		assert.Equal(t, 0, srv.count("browse:"), "no tab, no lyrics request")

		_, err = src.Lyrics(t.Context(), "no id")
		assert.ErrorIs(t, err, source.ErrNotFound)
	})
}
