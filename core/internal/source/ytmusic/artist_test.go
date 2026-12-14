package ytmusic

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/source"
)

func TestDiscoveryArtistPageAndFullSection(t *testing.T) {
	d, f, rem := newTestDiscovery(t, map[string]string{
		"browse UCRr1xG_2WIDs18a6cIiCxeA":                        "artist.json",
		"browse MPADUCRr1xG_2WIDs18a6cIiCxeA ggMIegYIARoCAQI%3D": "artist-more.json",
	})

	page, err := d.CatalogArtist(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA")
	require.NoError(t, err)

	assert.Equal(t, "Daft Punk", page.Artist.Name)
	assert.Equal(t, "UCRr1xG_2WIDs18a6cIiCxeA", page.Artist.ID)
	assert.NotEmpty(t, page.Artist.CoverID)
	assert.False(t, page.Artist.Favorite)
	assert.Len(t, page.TopTracks, 5)
	assert.Equal(t, "khnokW3Mw24", page.TopTracks[0].ID)
	require.Len(t, page.Sections, 2, "only shelves of albums are sections")
	assert.Equal(t, "Albums", page.Sections[0].Title)
	assert.True(t, page.Sections[0].More)
	assert.Equal(t, "ggMIegYIARoCAQI%3D", page.Sections[0].ID)
	assert.Len(t, page.Sections[0].Albums, 5)
	assert.Equal(t, "Singles & EPs", page.Sections[1].Title)
	assert.Len(t, page.Related, 5)
	assert.Equal(t, "Daft Punk", page.Sections[0].Albums[0].Artist)
	assert.Len(t, rem.tracks, 5)

	all, err := d.CatalogArtistAlbums(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA", page.Sections[0].ID)
	require.NoError(t, err)
	assert.Len(t, all, 5)
	for _, a := range all {
		assert.Equal(t, "yt", a.Library)
		assert.True(t, strings.HasPrefix(a.ID, "MPREb_"), a.ID)
	}

	_, err = d.CatalogArtist(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA")
	require.NoError(t, err)
	_, err = d.CatalogArtistAlbums(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA", page.Sections[0].ID)
	require.NoError(t, err)
	assert.Equal(t, 1, f.count("browse UCRr1xG_2WIDs18a6cIiCxeA"), "artist pages are cached")
	assert.Equal(t, 1, f.count("browse MPADUCRr1xG_2WIDs18a6cIiCxeA ggMIegYIARoCAQI%3D"))
}

func TestDiscoveryArtistSectionRefusesHostileInput(t *testing.T) {
	d, f, _ := newTestDiscovery(t, nil)
	for _, c := range []struct{ artist, section string }{
		{"UC abc", "ggMI"},
		{"UCabc", "../../x"},
		{"UCabc", ""},
		{"", "ggMI"},
	} {
		_, err := d.CatalogArtistAlbums(t.Context(), c.artist, c.section)
		assert.Error(t, err, "%+v", c)
	}
	_, err := d.CatalogArtist(t.Context(), "a/b")
	assert.Error(t, err)
	assert.Empty(t, f.hits)
}

const (
	artistID      = "UCRr1xG_2WIDs18a6cIiCxeA"
	artistSongsID = "OLAK5uy_lNVBcjNtiCwq-n95uoxJ-Gd4vsfMkyZNs"
)

func artistRoutes() map[string]string {
	return map[string]string{
		"browse " + artistID:                             "artist.json",
		"browse MPAD" + artistID + " ggMIegYIARoCAQI%3D": "artist-more.json",
		"browse MPAD" + artistID + " ggMIegYIAhoCAQI%3D": "artist-singles.json",
	}
}

func TestDiscoveryArtistPageNamesItsSongsPlaylist(t *testing.T) {
	d, _, _ := newTestDiscovery(t, artistRoutes())

	page, err := d.CatalogArtist(t.Context(), artistID)
	require.NoError(t, err)

	assert.Equal(t, artistSongsID, page.SongsID)
	for _, s := range page.Sections {
		for _, a := range s.Albums {
			assert.Contains(t, []string{source.ReleaseAlbum, source.ReleaseSingle}, a.ReleaseType, a.Name)
		}
	}
	assert.Equal(t, source.ReleaseSingle, page.Sections[1].Albums[0].ReleaseType)
}

func TestArtistSongsPlaylistOpensWithEveryRow(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	first := coreFixture(t, "artist-songs.json")
	rows := corePath(t, mustJSON(t, first), "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0, "musicPlaylistShelfRenderer", "contents").([]any)
	raw, err := json.Marshal(rows[:len(rows)-1])
	require.NoError(t, err)
	moved := string(raw)
	for _, m := range coreVideoIDs.FindAllStringSubmatch(moved, -1) {
		moved = strings.ReplaceAll(moved, m[1], m[1][:9]+"QQ")
	}
	srv.browse["VL"+artistSongsID] = first
	srv.cont["CONT-artist-songs-1"] = coreWithLoggedIn(`{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":` + moved + `}}}`)
	src := coreSource(t, srv)

	pl, err := src.CatalogPlaylist(coreCtx(t), artistSongsID)
	require.NoError(t, err)

	assert.Len(t, pl.Tracks, 2*(len(rows)-1), "the first page and its continuation")
	assert.Equal(t, 1, srv.count("continue:"))
}

func TestDiscoveryArtistReleasesJoinAlbumsAndSinglesNewestFirst(t *testing.T) {
	d, f, _ := newTestDiscovery(t, artistRoutes())

	got, err := d.CatalogArtistReleases(t.Context(), artistID)
	require.NoError(t, err)

	types := map[string]int{}
	seen := map[string]bool{}
	unknown := false
	for i, a := range got {
		types[a.ReleaseType]++
		assert.False(t, seen[a.ID], "duplicate %s", a.ID)
		seen[a.ID] = true
		unknown = unknown || a.Year == 0
		assert.False(t, unknown && a.Year != 0, "unknown years come last")
		if i > 0 && a.Year != 0 {
			assert.LessOrEqual(t, a.Year, got[i-1].Year)
		}
	}
	assert.Positive(t, types[source.ReleaseAlbum])
	assert.Positive(t, types[source.ReleaseSingle])
	assert.Equal(t, len(got), types[source.ReleaseAlbum]+types[source.ReleaseSingle], "every release has a type")

	_, err = d.CatalogArtistReleases(t.Context(), artistID)
	require.NoError(t, err)
	assert.Equal(t, 1, f.count("browse MPAD"+artistID+" ggMIegYIAhoCAQI%3D"), "the result is cached")
}

func TestDiscoveryArtistReleasesFailWhenASectionFails(t *testing.T) {
	routes := artistRoutes()
	delete(routes, "browse MPAD"+artistID+" ggMIegYIAhoCAQI%3D")
	d, _, _ := newTestDiscovery(t, routes)

	_, err := d.CatalogArtistReleases(t.Context(), artistID)
	assert.Error(t, err)

	_, err = d.CatalogArtistReleases(t.Context(), "a/b")
	assert.Error(t, err)
}

func TestDiscoveryArtistReleasesFailWhenAContinuationFails(t *testing.T) {
	more := mustJSON(t, []byte(discFixture(t, "artist-more.json"))).(map[string]any)
	more["nextContinuationData"] = map[string]any{"continuation": "CONT-1"}
	routes := artistRoutes()
	routes["browse MPAD"+artistID+" ggMIegYIARoCAQI%3D"] = discMarshal(t, more)
	d, _, _ := newTestDiscovery(t, routes)

	_, err := d.CatalogArtistReleases(t.Context(), artistID)

	assert.Error(t, err, "a cut-short discography must not be cached as whole")
}

func TestDiscoveryArtistReleasesSkipAlbumsOfOtherArtists(t *testing.T) {
	more := mustJSON(t, []byte(discFixture(t, "artist-more.json"))).(map[string]any)
	items := corePath(t, more, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0, "gridRenderer", "items").([]any)
	extra := func(id, title string, subtitle []any) any {
		raw, err := json.Marshal(items[0])
		require.NoError(t, err)
		var item map[string]any
		require.NoError(t, json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "MPREb_OgeEnoHTsCm", id)), &item))
		row := item["musicTwoRowItemRenderer"].(map[string]any)
		row["title"].(map[string]any)["runs"].([]any)[0].(map[string]any)["text"] = title
		row["subtitle"] = map[string]any{"runs": subtitle}
		return item
	}
	other := []any{
		map[string]any{"text": "Album"}, map[string]any{"text": " \u2022 "},
		map[string]any{"text": "Someone Else", "navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{
			"browseId":                              "UCotherartist00000000000",
			"browseEndpointContextSupportedConfigs": map[string]any{"browseEndpointContextMusicConfig": map[string]any{"pageType": "MUSIC_PAGE_TYPE_ARTIST"}},
		}}},
	}
	unlinked := []any{map[string]any{"text": "Álbum"}, map[string]any{"text": " \u2022 "}, map[string]any{"text": "2021"}}
	row := corePath(t, more, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0).(map[string]any)
	row["gridRenderer"].(map[string]any)["items"] = append(items, extra("MPREb_OtherArtist1", "Credited Elsewhere", other), extra("MPREb_Unlinked01", "Unlinked Credit", unlinked))
	routes := artistRoutes()
	routes["browse MPAD"+artistID+" ggMIegYIARoCAQI%3D"] = discMarshal(t, more)
	d, _, _ := newTestDiscovery(t, routes)

	got, err := d.CatalogArtistReleases(t.Context(), artistID)
	require.NoError(t, err)

	names := discIDs(got, func(a source.Album) string { return a.Name })
	assert.NotContains(t, names, "Credited Elsewhere")
	assert.Contains(t, names, "Unlinked Credit")
}

func TestIsByJudgesLinkedCreditsOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		artists []source.ArtistRef
		want    bool
	}{
		"no credits":         {nil, true},
		"only unlinked":      {[]source.ArtistRef{{Name: "Álbum"}}, true},
		"linked match":       {[]source.ArtistRef{{ID: "x"}, {ID: artistID}}, true},
		"linked other":       {[]source.ArtistRef{{ID: "x"}}, false},
		"unlinked and other": {[]source.ArtistRef{{Name: "Álbum"}, {ID: "x"}}, false},
		"unlinked and match": {[]source.ArtistRef{{Name: "Álbum"}, {ID: artistID}}, true},
	} {
		assert.Equal(t, tc.want, isBy(source.Album{Artists: tc.artists}, artistID), name)
	}
}

func mustJSON(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	require.NoError(t, json.Unmarshal(data, &v))
	return v
}
