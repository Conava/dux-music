package ytmusic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

// The reply follows ytmusicapi's get_search_suggestions: the account's earlier searches and the service's
// suggestions, each naming the query it searches for.
const suggestReply = `{"contents":[{"searchSuggestionsSectionRenderer":{"contents":[
 {"historySuggestionRenderer":{"navigationEndpoint":{"searchEndpoint":{"query":"daft punk discovery"}}}},
 {"searchSuggestionRenderer":{"navigationEndpoint":{"searchEndpoint":{"query":"daft punk"}}}},
 {"searchSuggestionRenderer":{"navigationEndpoint":{"searchEndpoint":{"query":"daft punk"}}}},
 {"searchSuggestionRenderer":{"navigationEndpoint":{"searchEndpoint":{"query":"  daft\u0007 punk live  "}}}},
 {"searchSuggestionRenderer":{}}
]}},{"searchSuggestionsSectionRenderer":{"contents":[{"musicResponsiveListItemRenderer":{}}]}}]}`

func TestSearchSuggestionsAsksWithoutTheSession(t *testing.T) {
	var path, body, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		path, body, auth = r.URL.Path, string(data), r.Header.Get("Cookie")
		_, _ = io.WriteString(w, suggestReply)
	}))
	t.Cleanup(srv.Close)
	c, err := innertube.New(innertube.Options{Base: srv.URL, Rate: testRate, Cookies: "SAPISID=secret"})
	require.NoError(t, err)

	got, err := newDiscovery(c, func(tracks []source.Track) {}).SearchSuggestions(t.Context(), " daft ")
	require.NoError(t, err)

	assert.Equal(t, []string{"daft punk", "daft punk live"}, got, "the service's history stays out")
	assert.Equal(t, "/youtubei/v1/music/get_search_suggestions", path)
	assert.Contains(t, body, `"input":"daft"`)
	assert.NotContains(t, auth, "secret")
}
