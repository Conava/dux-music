package ytmusic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
)

func shapeServer(t *testing.T, routes map[string]string) *Source {
	t.Helper()
	srv := newCoreServer(t)
	for id, file := range routes {
		srv.browse[id] = coreFixture(t, file)
	}
	return coreSource(t, srv)
}

func TestTheMixesShapeNamesEachCardsMixKindAndWhatTheParserTakes(t *testing.T) {
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	s := shapeServer(t, map[string]string{mixedForYou: "mixed-for-you.json"})
	out, err := s.PageShape(t.Context(), "mixes")
	require.NoError(t, err)

	assert.Contains(t, out, "page: mixes (FEmusic_mixed_for_you)")
	assert.Contains(t, out, "logged_in: 1")
	assert.Contains(t, out, "hl: de  auth_user: 0  brand_page: no")
	assert.Contains(t, out, "top-level keys: contents, header, maxAgeStoreSeconds, responseContext")
	assert.Contains(t, out, "gridRenderer header=- items=12 continuation=no")
	assert.Contains(t, out, "musicTwoRowItemRenderer nav=browseEndpoint{id=VLRDTM")
	assert.Contains(t, out, "page=MUSIC_PAGE_TYPE_PLAYLIST")
	assert.Contains(t, out, "mix=13")
	assert.Contains(t, out, "mix=22")
	assert.Contains(t, out, "parse=playlist")
	assert.Contains(t, out, "parser: 11 mixes (kinds 13 15 8 8 8 8 8 7 1 6 22), discover mix yes")
}

func TestTheSongsShapeReportsTheShelfItsContinuationAndTheTracksParsed(t *testing.T) {
	s := shapeServer(t, map[string]string{browseSongs: "library-songs.json"})
	out, err := s.PageShape(t.Context(), "songs")
	require.NoError(t, err)

	assert.Contains(t, out, "page: songs (FEmusic_liked_videos)")
	assert.Contains(t, out, "musicShelfRenderer header=- items=5 continuation=yes")
	assert.Contains(t, out, "musicResponsiveListItemRenderer")
	assert.Contains(t, out, "video=yes")
	assert.Contains(t, out, "parser: 5 rows, 4 tracks, next page yes")
}

func TestTheAlbumsShapeShowsAnEmptyStateAsItsOwnRenderer(t *testing.T) {
	s := shapeServer(t, map[string]string{browseSavedAlbums: "library-albums.json"})
	out, err := s.PageShape(t.Context(), "albums")
	require.NoError(t, err)

	assert.Contains(t, out, "itemSectionRenderer header=- items=1 continuation=no")
	assert.Contains(t, out, "[0] messageRenderer")
	assert.Contains(t, out, "parser: 0 rows, 0 albums, next page no")
}

func TestAShapeAnswersForAPageTheAccountSeesLoggedOut(t *testing.T) {
	srv := newCoreServer(t)
	srv.browse[browseSongs] = []byte(coreSignedOut)
	_, err := coreSource(t, srv).PageShape(t.Context(), "songs")
	assert.ErrorIs(t, err, innertube.ErrSignedOut)
}

func TestAShapeRefusesAPageItDoesNotKnow(t *testing.T) {
	_, err := shapeServer(t, nil).PageShape(t.Context(), "nope")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "songs")
	assert.Contains(t, err.Error(), "mixes")
}

func TestAShapeNeverHoldsTheTextOrTheFullIdsOfThePage(t *testing.T) {
	files := []string{"mixed-for-you.json", "library-songs.json", "liked.json", "library-artists.json",
		"library-subscriptions.json", "home-signed.json", "explore-signed.json", "moods.json", "home.json", "playlist-own.json"}
	for _, f := range files {
		t.Run(f, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", f))
			require.NoError(t, err)
			n, err := innertube.ParseNode(data)
			require.NoError(t, err)
			out := renderShape(n)
			require.NotEmpty(t, out)

			var tree any
			require.NoError(t, json.Unmarshal(data, &tree))
			texts, ids := pageTexts(tree)
			require.NotEmpty(t, texts)
			for _, txt := range texts {
				assert.NotContains(t, out, txt)
			}
			for _, id := range ids {
				assert.NotContains(t, out, id)
			}
			assert.NotContains(t, out, "http")
		})
	}
}

func TestAShapeKeepsKeysOutOfTheOutputThatAreNotSchemaNames(t *testing.T) {
	n, err := innertube.ParseNode([]byte(`{"Some Person - Song Title": 1, "contents": {"gridRenderer": {"items": [{"Odd Title Renderer": {"Free Text": 1}}]}}}`))
	require.NoError(t, err)
	out := renderShape(n)
	assert.NotContains(t, out, "Some Person")
	assert.NotContains(t, out, "Odd Title")
	assert.NotContains(t, out, "Free Text")
	assert.Contains(t, out, "?")
}

func TestAShapeCapsItemsPerSectionAndTheWholeOutput(t *testing.T) {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"musicTwoRowItemRenderer": map[string]any{"title": map[string]any{"runs": []any{map[string]any{"text": "T"}}}}}
	}
	data, err := json.Marshal(map[string]any{"contents": map[string]any{"gridRenderer": map[string]any{"items": items}}})
	require.NoError(t, err)
	n, err := innertube.ParseNode(data)
	require.NoError(t, err)
	out := renderShape(n)
	assert.Contains(t, out, "items=200")
	assert.Equal(t, shapeItemCap, strings.Count(out, "] musicTwoRowItemRenderer"))
	assert.Contains(t, out, "170 more items")
	assert.LessOrEqual(t, len(out), shapeMaxBytes)
}

// pageTexts are the visible strings of a page that hold a space or digit (a
// bare word may be an interface word that a schema name contains) and its video and channel ids.
func pageTexts(v any) (texts, ids []string) {
	var walk func(v any, key string)
	walk = func(v any, key string) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				walk(c, k)
			}
		case []any:
			for _, c := range x {
				walk(c, key)
			}
		case string:
			switch {
			case (key == "text" || key == "simpleText" || key == "label") && len(x) >= 6 && strings.ContainsAny(x, " 0123456789"):
				texts = append(texts, x)
			case key == "videoId" || key == "channelId" || key == "playlistId":
				if len(x) > 6 {
					ids = append(ids, x)
				}
			}
		}
	}
	walk(v, "")
	return texts, ids
}
