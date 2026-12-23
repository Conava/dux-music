package ytmusic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiscoverySearchShowsTheWholeCatalog(t *testing.T) {
	d, f, rem := newTestDiscovery(t, map[string]string{"search daft punk": "search-all.json"})

	res, err := d.CatalogSearch(t.Context(), "daft punk", 0)
	require.NoError(t, err)

	assert.Equal(t, []string{"UCRr1xG_2WIDs18a6cIiCxeA", "UClYV6hHlupm_S_ObS1W-DYw"}, discIDs(res.Artists, func(a source.Artist) string { return a.ID }))
	assert.Equal(t, []string{"MPREb_K8qWMWVqXGi", "MPREb_CtOaObihCXA"}, discIDs(res.Albums, func(a source.Album) string { return a.ID }))
	assert.Equal(t, []string{"mZdfvOuRvFc", "khnokW3Mw24", "52fNscjkST4", "iNjGNNoUjkk", "4j064xpolDw", "RRMbhEdmhYw"}, discIDs(res.Tracks, discTrackID))
	for _, a := range res.Artists {
		assert.Equal(t, "yt", a.Library)
		assert.NotEmpty(t, a.CoverID)
	}
	for _, a := range res.Albums {
		assert.Equal(t, "yt", a.Library)
		assert.NotEmpty(t, a.CoverID)
		assert.NotEmpty(t, a.Artist)
	}
	assert.Equal(t, "Daft Punk", res.Tracks[0].Artist, "the card's songs belong to the card's artist")
	assert.Equal(t, "UCRr1xG_2WIDs18a6cIiCxeA", res.Tracks[0].ArtistID)
	assert.Equal(t, discIDs(res.Tracks, discTrackID), discIDs(rem.tracks, discTrackID), "every parsed track is discRemembered")
	assert.Equal(t, 1, f.count("search daft punk"))

	cut, err := d.CatalogSearch(t.Context(), "daft punk", 1)
	require.NoError(t, err)
	assert.Len(t, cut.Artists, 1)
	assert.Len(t, cut.Albums, 1)
	assert.Len(t, cut.Tracks, 1)
	assert.Equal(t, 2, f.count("search daft punk"), "search is never cached")
}

func TestDiscoverySearchKeepsUploadsAndLeavesOfficialVideosAndPodcastsOut(t *testing.T) {
	base := discFixture(t, "search-all.json")
	for kind, kept := range map[string]bool{"MUSIC_VIDEO_TYPE_OMV": false, "MUSIC_VIDEO_TYPE_UGC": true, "MUSIC_VIDEO_TYPE_PODCAST_EPISODE": false} {
		d, _, _ := newTestDiscovery(t, map[string]string{"search q": strings.ReplaceAll(base, "MUSIC_VIDEO_TYPE_ATV", kind)})
		res, err := d.CatalogSearch(t.Context(), "q", 10)
		require.NoError(t, err)
		assert.Equal(t, kept, len(res.Tracks) > 0, kind)
		assert.NotEmpty(t, res.Albums, kind)
	}
}

func TestDiscoverySearchTopCardCanBeAVideo(t *testing.T) {
	card := `{"musicCardShelfRenderer":{"title":{"runs":[{"text":"DITZKICKZ - RING MY BELL","navigationEndpoint":{"watchEndpoint":{"videoId":"Zgsy_2Tgl1s","watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"MUSIC_VIDEO_TYPE_UGC"}}}}}]},
	"subtitle":{"runs":[{"text":"Video"},{"text":" \u2022 "},{"text":"DITZKICKZ","navigationEndpoint":{"browseEndpoint":{"browseId":"UCJmzc5-R03VCLwd0Ygi3CNg","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_USER_CHANNEL"}}}}},{"text":" \u2022 "},{"text":"47K views"},{"text":" \u2022 "},{"text":"2:16"}]}}}`
	body := `{"contents":{"tabbedSearchResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[` + card + `]}}}}]}}}`
	d, _, _ := newTestDiscovery(t, map[string]string{"search q": body})

	res, err := d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)

	require.Len(t, res.Tracks, 1)
	assert.Equal(t, "Zgsy_2Tgl1s", res.Tracks[0].ID)
	assert.Equal(t, "DITZKICKZ", res.Tracks[0].Artist)
	assert.InDelta(t, 136, res.Tracks[0].Duration, 0.5)
}

func TestDiscoverySearchReadsPlaylists(t *testing.T) {
	row := `{"musicResponsiveListItemRenderer":{"thumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"https://lh3.googleusercontent.com/abc=w60-h60","width":60,"height":60}]}}},
	"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Chill mix"}]}}},
	{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Playlist"},{"text":" \u2022 "},{"text":"Someone"},{"text":" \u2022 "},{"text":"40 songs"}]}}}],
	"navigationEndpoint":{"browseEndpoint":{"browseId":"VLPLabc123","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_PLAYLIST"}}}}}}`
	body := `{"contents":{"tabbedSearchResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"itemSectionRenderer":{"contents":[` + row + `]}}]}}}}]}}}`
	d, _, _ := newTestDiscovery(t, map[string]string{"search mix": body})

	res, err := d.CatalogSearch(t.Context(), "mix", 10)
	require.NoError(t, err)

	require.Len(t, res.Playlists, 1)
	p := res.Playlists[0]
	assert.Equal(t, "PLabc123", p.ID)
	assert.Equal(t, "Chill mix", p.Name)
	assert.Equal(t, "Someone", p.Owner)
	assert.Equal(t, "yt", p.Library)
	assert.True(t, p.ReadOnly)
}

func TestSearchPageCursorsAreCheckedAndEndTheList(t *testing.T) {
	t.Run("bad input is refused before any request", func(t *testing.T) {
		d, f, _ := newTestDiscovery(t, nil)
		cases := []struct{ name, query, kind, cursor string }{
			{"too long", "q", source.CatalogTracks, strings.Repeat("a", 4097)},
			{"control character", "q", source.CatalogTracks, "abc\ndef"},
			{"quote", "q", source.CatalogTracks, `abc"def`},
			{"space", "q", source.CatalogTracks, "ab cd"},
			{"non-ascii", "q", source.CatalogTracks, "é"},
			{"empty query", " \x00 ", source.CatalogTracks, ""},
			{"unknown kind", "q", "videos", ""},
		}
		for _, c := range cases {
			_, err := d.CatalogSearchPage(t.Context(), c.query, c.kind, c.cursor)
			assert.Error(t, err, c.name)
		}
		assert.Empty(t, f.hits)
	})
	t.Run("an empty query is refused by the whole search too", func(t *testing.T) {
		d, f, _ := newTestDiscovery(t, nil)
		_, err := d.CatalogSearch(t.Context(), " \x00 ", 10)
		require.Error(t, err)
		assert.Empty(t, f.hits)
	})
	t.Run("a cursor at the limit is sent", func(t *testing.T) {
		d, f, _ := newTestDiscovery(t, map[string]string{"search": "search-songs-cont.json"})
		_, err := d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, strings.Repeat("a", 4096))
		require.NoError(t, err)
		assert.NotEmpty(t, f.hits)
	})
	t.Run("a page that names its own cursor ends the list", func(t *testing.T) {
		d, _, _ := newTestDiscovery(t, map[string]string{"search": "search-songs-cont.json"})
		p, err := d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, "CONT-search-songs-cont-1")
		require.NoError(t, err)
		assert.NotEmpty(t, p.Tracks)
		assert.Empty(t, p.Cursor)
	})
}

const (
	songsFilter     = "EgWKAQIIAWoSEAUQCRADEAQQChAQEBUQDhAR"
	albumsFilter    = "EgWKAQIYAWoSEAUQCRADEAQQChAQEBUQDhAR"
	artistsFilter   = "EgWKAQIgAWoSEAUQCRADEAQQChAQEBUQDhAR"
	playlistsFilter = "EgeKAQQoAEABahIQBRAJEAMQBBAKEBAQFRAOEBE%3D"
)

// A continuation request has no query or params, so the fake keys it as plain "search".
func TestCatalogSearchPagesListTheirKindAndContinue(t *testing.T) {
	filter := map[string]string{source.CatalogTracks: songsFilter, source.CatalogAlbums: albumsFilter,
		source.CatalogArtists: artistsFilter, source.CatalogPlaylists: playlistsFilter}
	for _, tc := range []struct {
		name, kind, query, first, next string
		check                          func(t *testing.T, d *discovery, p source.CatalogPage, f *discTube, rem *discRemembered)
	}{
		{"songs continue without repeats and are remembered", source.CatalogTracks, "daft punk", "search-songs-page.json", "search-songs-cont.json",
			func(t *testing.T, d *discovery, p1 source.CatalogPage, f *discTube, rem *discRemembered) {
				require.NotEmpty(t, p1.Tracks)
				require.Equal(t, "CONT-search-songs-page-1", p1.Cursor)
				assert.Empty(t, p1.Albums)
				p2, err := d.CatalogSearchPage(t.Context(), "daft punk", source.CatalogTracks, p1.Cursor)
				require.NoError(t, err)
				require.NotEmpty(t, p2.Tracks)
				assert.Equal(t, "CONT-search-songs-cont-1", p2.Cursor)
				ids := map[string]bool{}
				for _, tr := range append(append([]source.Track{}, p1.Tracks...), p2.Tracks...) {
					assert.False(t, ids[tr.ID], "page two repeats %s", tr.ID)
					ids[tr.ID] = true
					assert.Equal(t, "yt", tr.Library)
				}
				assert.Len(t, rem.tracks, len(ids), "every listed track is remembered")
				assert.Equal(t, []string{"search daft punk " + songsFilter, "search"}, f.hits)
			}},
		{"albums continue and singles are marked", source.CatalogAlbums, "daft punk", "search-albums.json", "search-albums-cont.json",
			func(t *testing.T, d *discovery, p1 source.CatalogPage, _ *discTube, _ *discRemembered) {
				require.NotEmpty(t, p1.Albums)
				require.NotEmpty(t, p1.Cursor)
				assert.Equal(t, map[string]int{source.ReleaseAlbum: 4, source.ReleaseSingle: 1}, albumTypes(p1.Albums))
				p2, err := d.CatalogSearchPage(t.Context(), "daft punk", source.CatalogAlbums, p1.Cursor)
				require.NoError(t, err)
				require.NotEmpty(t, p2.Albums)
				assert.NotEqual(t, p1.Albums[0].ID, p2.Albums[0].ID)
				assert.Equal(t, "yt", p2.Albums[0].Library)
			}},
		{"artists end without a continuation", source.CatalogArtists, "daft punk", "search-artists.json", "",
			func(t *testing.T, _ *discovery, p source.CatalogPage, _ *discTube, _ *discRemembered) {
				assert.Len(t, p.Artists, 4)
				assert.Empty(t, p.Cursor)
			}},
		{"playlists are read-only", source.CatalogPlaylists, "mix", "search-playlists.json", "",
			func(t *testing.T, _ *discovery, p source.CatalogPage, _ *discTube, _ *discRemembered) {
				require.NotEmpty(t, p.Playlists)
				assert.True(t, p.Playlists[0].ReadOnly)
				assert.Equal(t, "yt", p.Playlists[0].Library)
				assert.NotEmpty(t, p.Cursor)
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes := map[string]string{"search " + tc.query + " " + filter[tc.kind]: tc.first}
			if tc.next != "" {
				routes["search"] = tc.next
			}
			d, f, rem := newTestDiscovery(t, routes)
			p, err := d.CatalogSearchPage(t.Context(), tc.query, tc.kind, "")
			require.NoError(t, err)
			tc.check(t, d, p, f, rem)
		})
	}
}

func TestCatalogSearchPageSendsNoCookiesAndTheCursor(t *testing.T) {
	var cookie, body string
	var signed bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie = r.Header.Get("Cookie") + r.Header.Get("Authorization")
		signed = strings.Contains(cookie, "SAPISID") || strings.Contains(cookie, "SAPISIDHASH")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = w.Write([]byte(discFixture(t, "search-songs-cont.json")))
	}))
	t.Cleanup(srv.Close)
	c, err := innertube.New(innertube.Options{Base: srv.URL, Cookies: "SAPISID=x; __Secure-3PAPISID=x", Rate: testRate})
	require.NoError(t, err)
	require.True(t, c.SignedIn())
	d := newDiscovery(c, func([]source.Track) {})
	d.library = "yt"

	_, err = d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, "tok-en_1%3D")
	require.NoError(t, err)
	assert.False(t, signed, "the session never goes with a search: %q", cookie)
	assert.Contains(t, body, `"continuation":"tok-en_1%3D"`)
}

func TestCatalogSearchPageDropsRowsOfOtherKindsAndVideos(t *testing.T) {
	base := discFixture(t, "search-songs-cont.json")
	d, _, _ := newTestDiscovery(t, map[string]string{"search": strings.ReplaceAll(base, "MUSIC_VIDEO_TYPE_ATV", "MUSIC_VIDEO_TYPE_OMV")})
	p, err := d.CatalogSearchPage(t.Context(), "q", source.CatalogTracks, "abc")
	require.NoError(t, err)
	assert.Empty(t, p.Tracks)
}

func albumTypes(albums []source.Album) map[string]int {
	n := map[string]int{}
	for _, a := range albums {
		n[a.ReleaseType]++
	}
	return n
}

func TestDiscoverySearchFillsLengthsTheListLeavesOut(t *testing.T) {
	row := func(id, title, byline string) string {
		return `{"musicResponsiveListItemRenderer":{"flexColumns":[` +
			`{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"` + title + `","navigationEndpoint":{"watchEndpoint":{"videoId":"` + id + `","watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"MUSIC_VIDEO_TYPE_ATV"}}}}}]}}},` +
			`{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[` + byline + `]}}}]}}`
	}
	artist := `{"text":"Yoshiko","navigationEndpoint":{"browseEndpoint":{"browseId":"UCaaaaaaaaaaaaaaaaaaaaaa","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_ARTIST"}}}}}`
	rows := row("AAAAAAAAAAA", "Known", `{"text":"Song"},{"text":" • "},`+artist+`,{"text":" • "},{"text":"2:28"}`) + "," +
		row("BBBBBBBBBBB", "Pop it", `{"text":"Song"},{"text":" • "},`+artist) + "," +
		row("CCCCCCCCCCC", "Outro", `{"text":"Song"},{"text":" • "},`+artist)
	search := `{"contents":{"tabbedSearchResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"musicShelfRenderer":{"contents":[` + rows + `]}}]}}}}]}}}`
	panel := func(id, length string) string {
		return `{"playlistPanelVideoRenderer":{"videoId":"` + id + `","lengthText":{"runs":[{"text":"` + length + `"}]}}}`
	}
	queue := `{"queueDatas":[{"content":` + panel("BBBBBBBBBBB", "3:18") + `}]}`
	d, f, _ := newTestDiscovery(t, map[string]string{"search q": search, "music/get_queue": queue})

	res, err := d.CatalogSearch(t.Context(), "q", 10)
	require.NoError(t, err)

	got := map[string]float64{}
	for _, tr := range res.Tracks {
		got[tr.ID] = tr.Duration
	}
	assert.Equal(t, map[string]float64{"AAAAAAAAAAA": 148, "BBBBBBBBBBB": 198, "CCCCCCCCCCC": 0}, got, "only the tracks without a length are asked for")
	assert.Equal(t, 1, f.count("music/get_queue"), "one request for all of them")
}

func TestDiscoverySearchSkipsTheLengthRequestWhenNoneIsMissing(t *testing.T) {
	d, f, _ := newTestDiscovery(t, map[string]string{"search q": discFixture(t, "search-all.json")})
	res, err := d.CatalogSearch(t.Context(), "q", 1)
	require.NoError(t, err)
	require.Len(t, res.Tracks, 1)
	require.NotZero(t, res.Tracks[0].Duration)
	assert.Zero(t, f.count("music/get_queue"))
}
