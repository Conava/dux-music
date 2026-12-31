package ytmusic

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

// discTube serves recorded fixtures as an InnerTube server. Routes map
// "endpoint key" to a file in testdata or a raw JSON body; a key that
// isn't routed answers 404.
type discTube struct {
	routes map[string]string
	mu     sync.Mutex
	hits   []string
	// gate, when set, runs after a request is recorded and before it answers.
	gate func(key string)
	// localize rewrites the body of requests that ask for a language other than English.
	localize *strings.Replacer
}

func (f *discTube) key(endpoint string, body map[string]any) string {
	str := func(k string) string { s, _ := body[k].(string); return s }
	switch endpoint {
	case "browse":
		if c := str("continuation"); c != "" {
			return "browse continuation " + c
		}
		return strings.TrimSpace("browse " + str("browseId") + " " + str("params"))
	case "search":
		return strings.TrimSpace("search " + str("query") + " " + str("params"))
	case "next":
		if c := str("continuation"); c != "" {
			return "next continuation " + c
		}
		return "next " + str("videoId") + " " + str("playlistId")
	}
	return endpoint
}

func (f *discTube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	k := f.key(strings.TrimPrefix(r.URL.Path, "/youtubei/v1/"), body)
	hl := "en"
	if cl, ok := body["context"].(map[string]any); ok {
		if c, ok := cl["client"].(map[string]any); ok {
			hl, _ = c["hl"].(string)
		}
	}
	f.mu.Lock()
	f.hits = append(f.hits, k)
	f.mu.Unlock()
	if f.gate != nil {
		f.gate(k)
	}
	route, ok := f.routes[k]
	if !ok {
		http.NotFound(w, r)
		return
	}
	data := []byte(route)
	if !strings.HasPrefix(route, "{") {
		var err error
		if data, err = os.ReadFile(filepath.Join("testdata", route)); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
	}
	if hl != "en" && f.localize != nil {
		data = []byte(f.localize.Replace(string(data)))
	}
	_, _ = w.Write(data)
}

func (f *discTube) count(k string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, h := range f.hits {
		if h == k {
			n++
		}
	}
	return n
}

type discRemembered struct {
	mu     sync.Mutex
	tracks []source.Track
}

func (r *discRemembered) add(t []source.Track) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tracks = append(r.tracks, t...)
}

func newTestDiscovery(t *testing.T, routes map[string]string) (*discovery, *discTube, *discRemembered) {
	t.Helper()
	return newTestDiscoveryIn(t, routes, "", nil)
}

// newTestDiscoveryIn is newTestDiscovery with a client in lang whose
// non-English replies are rewritten by localize.
func newTestDiscoveryIn(t *testing.T, routes map[string]string, lang string, localize *strings.Replacer) (*discovery, *discTube, *discRemembered) {
	t.Helper()
	f := &discTube{routes: routes, localize: localize}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := innertube.New(innertube.Options{Base: srv.URL, Lang: lang, Rate: testRate})
	require.NoError(t, err)
	rem := &discRemembered{}
	d := newDiscovery(c, rem.add)
	d.library = "yt"
	d.random = func() float64 { return 0 } // radios in the service's order
	return d, f, rem
}

func discFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return string(data)
}

// jsonAt decodes a fixture and returns the value at path.
func discJSONAt(t *testing.T, name string, path ...string) any {
	t.Helper()
	var v any
	require.NoError(t, json.Unmarshal([]byte(discFixture(t, name)), &v))
	for _, k := range path {
		m, ok := v.(map[string]any)
		require.True(t, ok, k)
		v = m[k]
	}
	return v
}

func discMarshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

func discIDs[T any](list []T, id func(T) string) []string {
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = id(x)
	}
	return out
}

func discTrackID(t source.Track) string { return t.ID }

func TestDiscoveryCacheExpiresAndStaysBounded(t *testing.T) {
	d, f, _ := newTestDiscovery(t, map[string]string{"browse FEmusic_home": "home.json"})
	now := time.Unix(1_700_000_000, 0)
	d.now = func() time.Time { return now }

	_, err := d.Recommendations(t.Context())
	require.NoError(t, err)
	now = now.Add(9 * time.Minute)
	_, err = d.Recommendations(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, f.count("browse FEmusic_home"))
	now = now.Add(2 * time.Minute)
	_, err = d.Recommendations(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, f.count("browse FEmusic_home"), "an entry older than ten minutes is read again")

	for i := range 3 * discoveryEntries {
		now = now.Add(time.Second)
		d.store(fmt.Sprint("k", i), i)
	}
	assert.LessOrEqual(t, len(d.cache), discoveryEntries)
}

func TestARadioFillsTheQueueAndSimilarTracksLeaveTheSeedOut(t *testing.T) {
	t.Run("a radio starts with its seed and reads only the pages it draws from", func(t *testing.T) {
		cont := discMarshal(t, map[string]any{"continuationContents": map[string]any{"playlistPanelContinuation": map[string]any{
			"contents": discJSONAt(t, "next-radio.json", "contents", "singleColumnMusicWatchNextResultsRenderer", "tabbedRenderer", "watchNextTabbedResultsRenderer", "tabs").([]any)[0].(map[string]any)["tabRenderer"].(map[string]any)["content"].(map[string]any)["musicQueueRenderer"].(map[string]any)["content"].(map[string]any)["playlistPanelRenderer"].(map[string]any)["contents"],
		}}})
		for i, id := range []string{"IluRBvnYMoY", "IuwwuuvnvCs", "D-NvQ6VJYtE", "s3a4OQR-10M", "WuzkuHDrBAo"} {
			cont = strings.ReplaceAll(cont, id, fmt.Sprintf("cont%07d", i))
		}
		d, f, rem := newTestDiscovery(t, map[string]string{
			"next IluRBvnYMoY RDAMVMIluRBvnYMoY":  "next-radio.json",
			"next D-NvQ6VJYtE RDAMVMD-NvQ6VJYtE":  "next-radio.json",
			"next continuation CONT-next-radio-1": cont,
		})

		got, err := d.Radio(t.Context(), "IluRBvnYMoY", 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"IluRBvnYMoY", "IuwwuuvnvCs"}, discIDs(got, discTrackID))
		assert.Equal(t, 0, f.count("next continuation CONT-next-radio-1"), "no more pages than the count needs")
		assert.Equal(t, "Daft Punk", got[0].Artist)
		assert.Equal(t, "yt", got[0].Library)
		assert.Equal(t, discIDs(got, discTrackID), discIDs(rem.tracks, discTrackID))

		more, err := d.Radio(t.Context(), "IluRBvnYMoY", 8)
		require.NoError(t, err)
		assert.Len(t, more, 8, "the radio continues through its next page")
		assert.Equal(t, "IluRBvnYMoY", more[0].ID)

		moved, err := d.Radio(t.Context(), "D-NvQ6VJYtE", 5)
		require.NoError(t, err)
		assert.Equal(t, "D-NvQ6VJYtE", moved[0].ID, "the seed comes first even when the service lists it later")

		all, err := d.Radio(t.Context(), "IluRBvnYMoY", 1000)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(all), source.MaxRadioTracks)

		_, err = d.Radio(t.Context(), "bad id", 5)
		assert.Error(t, err)
	})
	t.Run("a radio is another draw each time, the early tracks more often", func(t *testing.T) {
		d, _, _ := newTestDiscovery(t, map[string]string{"next D-NvQ6VJYtE RDAMVMD-NvQ6VJYtE": "next-radio.json"})
		d.random = rand.New(rand.NewPCG(1, 2)).Float64
		drawn, lists := map[string]int{}, map[string]bool{}
		for range 400 {
			got, err := d.Radio(t.Context(), "D-NvQ6VJYtE", 3)
			require.NoError(t, err)
			list := discIDs(got, discTrackID)
			require.Len(t, list, 3)
			require.Equal(t, "D-NvQ6VJYtE", list[0])
			lists[strings.Join(list, " ")] = true
			for _, id := range list[1:] {
				drawn[id]++
			}
		}
		assert.Len(t, lists, 12, "every pair of the other four, in either order")
		assert.Greater(t, 2*drawn["IluRBvnYMoY"], 3*drawn["WuzkuHDrBAo"], "the service's first comes up far more than its last")
	})
	t.Run("similar tracks leave the seed out", func(t *testing.T) {
		d, _, _ := newTestDiscovery(t, map[string]string{"next IluRBvnYMoY RDAMVMIluRBvnYMoY": "next-radio.json"})

		got, err := d.SimilarTracks(t.Context(), source.Track{ID: "IluRBvnYMoY"}, 3)
		require.NoError(t, err)
		assert.Equal(t, []string{"IuwwuuvnvCs", "D-NvQ6VJYtE", "s3a4OQR-10M"}, discIDs(got, discTrackID))

		_, err = d.SimilarTracks(t.Context(), source.Track{}, 3)
		assert.Error(t, err)
	})
}
