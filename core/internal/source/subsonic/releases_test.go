package subsonic

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAlbumReleaseFacts(t *testing.T) {
	f := newFake(t, "demo", map[string]string{"ping": strings.Replace(okEnvelope, "%s", "", 1),
		"getAlbum": reply(`"album":{"id":"al","name":"A","year":2019,"releaseTypes":["Album","Live"],
			"originalReleaseDate":{"year":1977,"month":3},"discTitles":[{"disc":2,"title":"Outtakes"},{"disc":3,"title":""}],
			"song":[{"id":"1","title":"One","discNumber":1},{"id":"2","title":"Two","discNumber":2}]}`)})
	a, err := newSource(t, f, "demo").Album(context.Background(), "al")
	require.NoError(t, err)
	assert.Equal(t, "live", a.ReleaseType)
	assert.Equal(t, 1977, a.OriginalYear)
	assert.Equal(t, 2019, a.Year)
	assert.Equal(t, map[int]string{2: "Outtakes"}, a.DiscTitles)
	require.Len(t, a.Tracks, 2)
	assert.Empty(t, a.Tracks[0].DiscTitle)
	assert.Equal(t, "Outtakes", a.Tracks[1].DiscTitle)
}

// Fields that were not read before must not fail an answer that worked.
func TestOddReleaseFactsDontFailTheAlbum(t *testing.T) {
	for name, facts := range map[string]string{
		"strings for objects": `"originalReleaseDate":"1977-03-01","discTitles":"Outtakes","releaseTypes":{"name":"Live"}`,
		"numbers and bools":   `"originalReleaseDate":1977,"discTitles":[{"disc":1,"title":7}],"releaseTypes":[true]`,
		"lists for objects":   `"originalReleaseDate":[{"year":1977}],"discTitles":[["x"]],"releaseTypes":[{"a":1}]`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, "demo", map[string]string{"ping": strings.Replace(okEnvelope, "%s", "", 1),
				"getAlbum": reply(`"album":{"id":"al","name":"A","year":2019,` + facts + `,"song":[{"id":"1","title":"One"}]}`)})
			a, err := newSource(t, f, "demo").Album(context.Background(), "al")
			require.NoError(t, err)
			assert.Equal(t, 2019, a.Year)
			assert.Zero(t, a.OriginalYear)
			assert.Empty(t, a.ReleaseType)
			assert.Empty(t, a.DiscTitles)
			assert.Len(t, a.Tracks, 1)
		})
	}
}
