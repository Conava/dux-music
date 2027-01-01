package ytmusic

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestDiscoveryArtistPageAndFullSection(t *testing.T) {
	st := testenv.NewSteps(t)
	d, f, rem := newTestDiscovery(t, artistRoutes())

	st.Step("the page lists top songs, album shelves and similar artists")
	page, err := d.CatalogArtist(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA")
	require.NoError(st, err)

	assert.Equal(st, "Daft Punk", page.Artist.Name)
	assert.Equal(st, "UCRr1xG_2WIDs18a6cIiCxeA", page.Artist.ID)
	assert.NotEmpty(st, page.Artist.CoverID)
	assert.False(st, page.Artist.Favorite)
	assert.Len(st, page.TopTracks, 5)
	assert.Equal(st, "khnokW3Mw24", page.TopTracks[0].ID)
	require.Len(st, page.Sections, 2, "only shelves of albums are sections")
	assert.Equal(st, "Albums", page.Sections[0].Title)
	assert.True(st, page.Sections[0].More)
	assert.Equal(st, "ggMIegYIARoCAQI%3D", page.Sections[0].ID)
	assert.Len(st, page.Sections[0].Albums, 5)
	assert.Equal(st, "Singles & EPs", page.Sections[1].Title)
	assert.Len(st, page.Related, 5)
	assert.Equal(st, "Daft Punk", page.Sections[0].Albums[0].Artist)
	assert.Len(st, rem.tracks, 5)

	all, err := d.CatalogArtistAlbums(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA", page.Sections[0].ID)
	require.NoError(st, err)
	assert.Len(st, all, 5)
	for _, a := range all {
		assert.Equal(st, "yt", a.Library)
		assert.True(st, strings.HasPrefix(a.ID, "MPREb_"), a.ID)
	}

	_, err = d.CatalogArtist(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA")
	require.NoError(st, err)
	_, err = d.CatalogArtistAlbums(t.Context(), "UCRr1xG_2WIDs18a6cIiCxeA", page.Sections[0].ID)
	require.NoError(st, err)
	assert.Equal(st, 1, f.count("browse UCRr1xG_2WIDs18a6cIiCxeA"), "artist pages are cached")
	assert.Equal(st, 1, f.count("browse MPADUCRr1xG_2WIDs18a6cIiCxeA ggMIegYIARoCAQI%3D"))

	st.Step("it names its songs playlist and marks each release")
	again := page
	assert.Equal(st, artistSongsID, again.SongsID)
	for _, s := range again.Sections {
		for _, a := range s.Albums {
			assert.Contains(st, []string{source.ReleaseAlbum, source.ReleaseSingle}, a.ReleaseType, a.Name)
		}
	}
	assert.Equal(st, source.ReleaseSingle, again.Sections[1].Albums[0].ReleaseType)
}

func TestAnArtistPageListsOnlyTheArtistsOwnPlaylists(t *testing.T) {
	const channel = "UC_kRDKYrUlrbtrSiyu5Tflg"
	names := func(ps []source.Playlist) []string {
		out := []string{}
		for _, p := range ps {
			out = append(out, p.Name)
		}
		return out
	}
	own := []string{
		"Daft Punk - Discovery (Full Album)", "Daft Punk - Alive 2007 (Full Album)", "Daft Punk - Discovery (Official Videos)",
		"Daft Punk - Homework (Full Album)", "Daft Punk - Official Videos",
	}

	t.Run("not those featuring them", func(t *testing.T) {
		d, _, _ := newTestDiscovery(t, artistRoutes())
		page, err := d.CatalogArtist(t.Context(), artistID)
		require.NoError(t, err)
		require.Equal(t, own, names(page.Playlists))
		assert.Equal(t, source.Playlist{
			Library: "yt", ID: "PLSdoVPM5WnndSQEXRz704yQkKwx76GvPV", Name: own[0], Owner: "Daft Punk",
			CoverID: page.Playlists[0].CoverID, ReadOnly: true,
		}, page.Playlists[0])
		assert.NotEmpty(t, page.Playlists[0].CoverID)
	})

	t.Run("not those of another channel", func(t *testing.T) {
		// the first playlist's owner link is the first one after its title
		before, after, found := strings.Cut(discFixture(t, "artist.json"), own[0])
		require.True(t, found)
		routes := artistRoutes()
		routes["browse "+artistID] = before + own[0] + strings.Replace(after, channel, "UCsomeoneelse00000000000", 1)
		d, _, _ := newTestDiscovery(t, routes)
		page, err := d.CatalogArtist(t.Context(), artistID)
		require.NoError(t, err)
		assert.Equal(t, own[1:], names(page.Playlists))
	})

	// "Featured on" can hold the artist's own playlists too
	t.Run("each once", func(t *testing.T) {
		page := mustJSON(t, []byte(discFixture(t, "artist.json"))).(map[string]any)
		list := page["contents"].(map[string]any)["singleColumnBrowseResultsRenderer"].(map[string]any)["tabs"].([]any)[0].(map[string]any)["tabRenderer"].(map[string]any)["content"].(map[string]any)["sectionListRenderer"].(map[string]any)
		list["contents"] = append(list["contents"].([]any), list["contents"].([]any)...)
		routes := artistRoutes()
		routes["browse "+artistID] = discMarshal(t, page)
		d, _, _ := newTestDiscovery(t, routes)
		got, err := d.CatalogArtist(t.Context(), artistID)
		require.NoError(t, err)
		assert.Equal(t, own, names(got.Playlists))
	})

	// an unlinked owner must not match the missing channel
	t.Run("none without a channel", func(t *testing.T) {
		routes := artistRoutes()
		routes["browse "+artistID] = strings.ReplaceAll(discFixture(t, "artist.json"), `"channelId":"`+channel+`",`, "")
		d, _, _ := newTestDiscovery(t, routes)
		page, err := d.CatalogArtist(t.Context(), artistID)
		require.NoError(t, err)
		assert.Empty(t, page.Playlists)
	})
}

func TestAnArtistThatCannotBeShownIsRefused(t *testing.T) {
	t.Run("an artist that is gone is not found", func(t *testing.T) {
		d, _, _ := newTestDiscovery(t, map[string]string{"browse UCgone": `{"contents":{}}`})
		_, err := d.CatalogArtist(t.Context(), "UCgone")
		assert.ErrorIs(t, err, source.ErrNotFound)
	})
	t.Run("hostile ids never reach the network", func(t *testing.T) {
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
	})
	t.Run("bad arguments for songs", func(t *testing.T) {
		d, f, _ := newTestDiscovery(t, songsRoutes("artist-songs.json"))
		for name, c := range map[string]struct {
			artist, sort  string
			offset, limit int
		}{
			"bad artist":      {"a/b", source.SortPlays, 0, 2},
			"unknown sort":    {artistID, "popular", 0, 2},
			"empty sort":      {artistID, "", 0, 2},
			"negative offset": {artistID, source.SortPlays, -1, 2},
			"offset past end": {artistID, source.SortPlays, 6, 2},
			"no limit":        {artistID, source.SortPlays, 0, 0},
			"negative limit":  {artistID, source.SortPlays, 0, -5},
		} {
			_, _, err := d.CatalogArtistSongs(t.Context(), c.artist, c.sort, c.offset, c.limit)
			assert.Error(t, err, name)
		}
		page, next, err := d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 5, 2)
		require.NoError(t, err)
		assert.Empty(t, page, "an offset at the end is an empty last page")
		assert.Equal(t, -1, next)
		assert.Equal(t, 1, f.count(songsBrowse))
	})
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

func TestArtistReleasesJoinAlbumsAndSinglesInSortOrder(t *testing.T) {
	t.Run("newest first", func(t *testing.T) {
		d, f, _ := newTestDiscovery(t, artistRoutes())

		got, err := d.CatalogArtistReleases(t.Context(), artistID, source.SortNewest)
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

		_, err = d.CatalogArtistReleases(t.Context(), artistID, source.SortNewest)
		require.NoError(t, err)
		assert.Equal(t, 1, f.count("browse MPAD"+artistID+" ggMIegYIAhoCAQI%3D"), "the result is cached")
	})
	t.Run("popular sums the songs' plays per release", func(t *testing.T) {
		songs := strings.NewReplacer(
			"MPREb_yw4jv9byKCr", "MPREb_MD3Idh7KEhP", // Get Lucky, 1.9B, alone onto Human After All
			"MPREb_uWQeJO6Z53u", "MPREb_K8qWMWVqXGi", // One More Time, 865M, onto Random Access Memories
			"MPREb_dMHztPsrDgN", "MPREb_K8qWMWVqXGi", // Around the World, 306M, too: with the 1.2B song already there it sums to 2.37B, above Human After All's single 1.9B
		).Replace(discFixture(t, "artist-songs.json"))
		d, _, _ := newTestDiscovery(t, songsRoutes(songs))

		got, err := d.CatalogArtistReleases(t.Context(), artistID, source.SortPopular)
		require.NoError(t, err)

		assert.Equal(t, []string{
			"MPREb_K8qWMWVqXGi", "MPREb_MD3Idh7KEhP",
			"MPREb_OgeEnoHTsCm", "MPREb_X1DQ1j0PPrX", "MPREb_7VGCTgAVWt7", "MPREb_0TDFwaZe4b2",
			"MPREb_BQHrCwSBM37", "MPREb_juoC2uOEXE1", "MPREb_AkAwWpvJOOS", "MPREb_3vX2038FZkI",
		}, discIDs(got, func(a source.Album) string { return a.ID }), "summed plays first, the rest newest first")

		newest, err := d.CatalogArtistReleases(t.Context(), artistID, source.SortNewest)
		require.NoError(t, err)
		assert.Equal(t, "MPREb_OgeEnoHTsCm", newest[0].ID)

		_, err = d.CatalogArtistReleases(t.Context(), artistID, "plays")
		assert.Error(t, err)
	})
	t.Run("albums credited to others are left out", func(t *testing.T) {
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

		got, err := d.CatalogArtistReleases(t.Context(), artistID, source.SortNewest)
		require.NoError(t, err)

		names := discIDs(got, func(a source.Album) string { return a.Name })
		assert.NotContains(t, names, "Credited Elsewhere")
		assert.Contains(t, names, "Unlinked Credit")
	})
	t.Run("only linked credits judge whose it is", func(t *testing.T) {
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
	})
}

func TestAnArtistListThatIsCutShortFailsInsteadOfBeingKept(t *testing.T) {
	releases := func(t *testing.T, d *discovery) error {
		_, err := d.CatalogArtistReleases(t.Context(), artistID, source.SortNewest)
		return err
	}
	for _, tc := range []struct {
		name   string
		routes func(t *testing.T) map[string]string
		read   func(t *testing.T, d *discovery) error
	}{
		{"a release section fails", func(*testing.T) map[string]string {
			routes := artistRoutes()
			delete(routes, "browse MPAD"+artistID+" ggMIegYIAhoCAQI%3D")
			return routes
		}, releases},
		{"a section's continuation fails", func(t *testing.T) map[string]string {
			more := mustJSON(t, []byte(discFixture(t, "artist-more.json"))).(map[string]any)
			more["nextContinuationData"] = map[string]any{"continuation": "CONT-1"}
			routes := artistRoutes()
			routes["browse MPAD"+artistID+" ggMIegYIARoCAQI%3D"] = discMarshal(t, more)
			return routes
		}, releases},
		{"an id that is none", func(*testing.T) map[string]string { return artistRoutes() }, func(t *testing.T, d *discovery) error {
			_, err := d.CatalogArtistReleases(t.Context(), "a/b", source.SortNewest)
			return err
		}},
		{"the songs' continuation fails", func(*testing.T) map[string]string {
			routes := songsRoutes("artist-songs.json")
			delete(routes, "browse continuation CONT-artist-songs-1")
			return routes
		}, func(t *testing.T, d *discovery) error {
			_, _, err := d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 100)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, _ := newTestDiscovery(t, tc.routes(t))
			assert.Error(t, tc.read(t, d))
		})
	}
}

func mustJSON(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	require.NoError(t, json.Unmarshal(data, &v))
	return v
}

func TestDiscoveryArtistCarriesSubscribersAndPlays(t *testing.T) {
	const id = "UCRr1xG_2WIDs18a6cIiCxeA"
	base := discFixture(t, "artist.json")
	for _, c := range []struct {
		name        string
		body        string
		subscribers int64
		plays       []int64
	}{
		{"recorded counts", base, 7_240_000, []int64{1_200_000_000, 1_900_000_000, 865_000_000, 306_000_000, 115_000_000}},
		{"unreadable counts are left out", strings.NewReplacer(`"7.24M"`, `"7,24 Mio."`, `"1.2B plays"`, `"plays"`, `"865M plays"`, `"Random Access Memories"`).Replace(base),
			0, []int64{0, 1_900_000_000, 0, 306_000_000, 115_000_000}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, _, _ := newTestDiscovery(t, map[string]string{"browse " + id: c.body})
			page, err := d.CatalogArtist(t.Context(), id)
			require.NoError(t, err)
			assert.Equal(t, c.subscribers, page.Artist.Subscribers)
			plays := make([]int64, len(page.TopTracks))
			for i, tr := range page.TopTracks {
				plays[i] = tr.Plays
			}
			assert.Equal(t, c.plays, plays)
			data, err := json.Marshal(page.Artist)
			require.NoError(t, err)
			assert.Equal(t, c.subscribers != 0, strings.Contains(string(data), `"subscribers"`))
		})
	}
}

const (
	songsBrowse  = "browse VL" + artistSongsID + " ggMCCAI%3D"
	songsEndCont = `{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[]}}}`
)

// songsRoutes serves the artist page, its discography and its recorded
// songs playlist, whose continuation is empty.
func songsRoutes(songs string) map[string]string {
	routes := artistRoutes()
	routes[songsBrowse] = songs
	routes["browse continuation CONT-artist-songs-1"] = songsEndCont
	return routes
}

// allSongs pages through an artist's songs two at a time.
func allSongs(t *testing.T, d *discovery, sort string) []source.Track {
	t.Helper()
	var out []source.Track
	for offset := 0; offset >= 0; {
		page, next, err := d.CatalogArtistSongs(t.Context(), artistID, sort, offset, 2)
		require.NoError(t, err)
		require.LessOrEqual(t, len(page), 2)
		out = append(out, page...)
		require.True(t, next == -1 || next == offset+len(page), "next %d after %d", next, offset)
		offset = next
	}
	return out
}

func TestArtistSongsPageThroughEverySongOnceInSortOrder(t *testing.T) {
	t.Run("the songs playlist opens with every row", func(t *testing.T) {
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
	})
	t.Run("every page of both sorts comes from one read", func(t *testing.T) {
		d, f, rem := newTestDiscovery(t, songsRoutes("artist-songs.json"))

		byPlays := allSongs(t, d, source.SortPlays)
		newest := allSongs(t, d, source.SortNewest)

		assert.Equal(t, []string{"Rgrt_8mXrK8", "khnokW3Mw24", "wU26xVT_vBU", "Jb6gcoR266U", "qe8Q7mjxjig"}, discIDs(byPlays, discTrackID))
		assert.Equal(t, []int64{1_900_000_000, 1_200_000_000, 865_000_000, 306_000_000, 115_000_000},
			pluck(byPlays, func(t source.Track) int64 { return t.Plays }))
		assert.Equal(t, []string{"khnokW3Mw24", "Rgrt_8mXrK8", "wU26xVT_vBU", "Jb6gcoR266U", "qe8Q7mjxjig"}, discIDs(newest, discTrackID),
			"Random Access Memories (2013) first, songs of albums outside the releases after it in playlist order")
		assert.Equal(t, []int{2013, 0, 0, 0, 0}, pluck(newest, func(t source.Track) int { return t.Year }))
		assert.Equal(t, 1, f.count(songsBrowse), "one read serves both sorts and every page")
		assert.False(t, d.ArtistSongsLimited(artistID))
		assert.NotEmpty(t, rem.tracks, "served songs can be played")
	})
	t.Run("counts stay readable on a German system", func(t *testing.T) {
		german := strings.NewReplacer(
			"1.9B plays", "1,9 Mrd. Aufrufe", "1.2B plays", "1,2 Mrd. Aufrufe",
			"865M plays", "865 Mio. Aufrufe", "306M plays", "306 Mio. Aufrufe", "115M plays", "115 Mio. Aufrufe")
		d, f, _ := newTestDiscoveryIn(t, songsRoutes("artist-songs.json"), "de", german)

		byPlays := allSongs(t, d, source.SortPlays)

		assert.Equal(t, []string{"Rgrt_8mXrK8", "khnokW3Mw24", "wU26xVT_vBU", "Jb6gcoR266U", "qe8Q7mjxjig"}, discIDs(byPlays, discTrackID),
			"the songs playlist is requested in English, so the counts stay readable")
		assert.Equal(t, 1, f.count(songsBrowse))
	})
}

func TestArtistSongsAreReadOncePerArtist(t *testing.T) {
	t.Run("shared while fresh, read again when stale", func(t *testing.T) {
		d, f, _ := newTestDiscovery(t, songsRoutes("artist-songs.json"))
		now := time.Unix(1_700_000_000, 0)
		var clock sync.Mutex
		d.now = func() time.Time { clock.Lock(); defer clock.Unlock(); return now }
		_, err := d.CatalogArtist(t.Context(), artistID)
		require.NoError(t, err)

		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				if i%2 == 0 {
					_, _, err := d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 100)
					assert.NoError(t, err)
					return
				}
				_, err := d.CatalogArtistReleases(t.Context(), artistID, source.SortPopular)
				assert.NoError(t, err)
			})
		}
		wg.Wait()
		assert.Equal(t, 1, f.count(songsBrowse), "concurrent misses share one read")

		clock.Lock()
		now = now.Add(11 * time.Minute)
		clock.Unlock()
		_, _, err = d.CatalogArtistSongs(t.Context(), artistID, source.SortNewest, 0, 100)
		require.NoError(t, err)
		assert.Equal(t, 2, f.count(songsBrowse), "a stale list is read again")
	})
	t.Run("the first caller cancelling doesn't end the read", func(t *testing.T) {
		d, f, _ := newTestDiscovery(t, songsRoutes("artist-songs.json"))
		reached, release := make(chan struct{}), make(chan struct{})
		var once, releaseOnce sync.Once
		t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
		f.gate = func(k string) {
			if k == songsBrowse {
				once.Do(func() { close(reached) })
				<-release
			}
		}
		first, cancel := context.WithCancel(t.Context())
		firstErr := make(chan error, 1)
		go func() {
			_, _, err := d.CatalogArtistSongs(first, artistID, source.SortPlays, 0, 100)
			firstErr <- err
		}()
		select {
		case <-reached:
		case <-time.After(5 * time.Second):
			t.Fatal("the read never started")
		}
		type result struct {
			songs []source.Track
			err   error
		}
		second := make(chan result, 1)
		go func() {
			songs, _, err := d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 100)
			second <- result{songs, err}
		}()
		cancel()
		select {
		case err := <-firstErr:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(5 * time.Second):
			t.Fatal("the first caller kept waiting after cancelling")
		}
		releaseOnce.Do(func() { close(release) })

		got := <-second
		require.NoError(t, got.err)
		assert.Len(t, got.songs, 5)
		assert.Equal(t, 1, f.count(songsBrowse), "the second waiter shares the one read")
	})
}

// songRows makes rows like the first of the recorded songs playlist, with the
// video id and album id replaced.
func songRows(t *testing.T) func(videoID, albumID string) string {
	t.Helper()
	rows := discJSONAt(t, "artist-songs.json", "contents", "singleColumnBrowseResultsRenderer", "tabs")
	row := corePath(t, rows, 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0, "musicPlaylistShelfRenderer", "contents", 0)
	first := discMarshal(t, row)
	return func(videoID, albumID string) string {
		return strings.NewReplacer("khnokW3Mw24", videoID, "MPREb_K8qWMWVqXGi", albumID).Replace(first)
	}
}

func TestArtistSongsReadStopsAtItsBounds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		perPage, wantSongs, wantPages int
	}{
		"a thousand songs":      {150, 1000, 7},
		"ten pages of one song": {1, 10, 10},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			songRow := songRows(t)
			page := func(n int) string {
				rows := make([]string, c.perPage)
				for i := range rows {
					rows[i] = songRow(fmt.Sprintf("v%05d%05d", n, i), "MPREb_K8qWMWVqXGi")
				}
				return `{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[` + strings.Join(rows, ",") +
					`],"continuations":[{"nextContinuationData":{"continuation":"CONT-` + fmt.Sprint(n+1) + `"}}]}}}`
			}
			routes := artistRoutes()
			routes[songsBrowse] = page(0)
			for n := 1; n < 20; n++ {
				routes["browse continuation CONT-"+fmt.Sprint(n)] = page(n)
			}
			d, f, _ := newTestDiscovery(t, routes)

			songs, next, err := d.CatalogArtistSongs(t.Context(), artistID, source.SortPlays, 0, 2000)

			require.NoError(t, err)
			assert.Equal(t, c.wantSongs, len(songs))
			assert.True(t, d.ArtistSongsLimited(artistID), "the list says that it was cut off")
			assert.Equal(t, -1, next)
			reads := f.count(songsBrowse)
			for n := 1; n < 20; n++ {
				reads += f.count("browse continuation CONT-" + fmt.Sprint(n))
			}
			assert.Equal(t, c.wantPages, reads)
		})
	}
}

func pluck[T, V any](list []T, f func(T) V) []V {
	out := make([]V, len(list))
	for i, x := range list {
		out[i] = f(x)
	}
	return out
}
