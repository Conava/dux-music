package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

type plainSource struct{}

func (plainSource) Library() Library                                  { return Library{} }
func (plainSource) Track(context.Context, string) (Track, error)      { return Track{}, nil }
func (plainSource) StreamURL(context.Context, string) (string, error) { return "", nil }
func (plainSource) Close() error                                      { return nil }

type discoverySource struct{ plainSource }

func (discoverySource) CatalogSearch(context.Context, string, int) (CatalogResult, error) {
	return CatalogResult{}, nil
}
func (discoverySource) CatalogAlbum(context.Context, string) (Album, error) { return Album{}, nil }
func (discoverySource) CatalogArtist(context.Context, string) (ArtistPage, error) {
	return ArtistPage{}, nil
}
func (discoverySource) CatalogArtistAlbums(context.Context, string, string) ([]Album, error) {
	return nil, nil
}
func (discoverySource) CatalogPlaylist(context.Context, string) (Playlist, error) {
	return Playlist{}, nil
}
func (discoverySource) Recommendations(context.Context) ([]Shelf, error) { return nil, nil }
func (discoverySource) Explore(context.Context) (ExplorePage, error)     { return ExplorePage{}, nil }
func (discoverySource) ExploreCategory(context.Context, string) ([]Shelf, error) {
	return nil, nil
}
func (discoverySource) Radio(context.Context, string, int) ([]Track, error) { return nil, nil }
func (discoverySource) FormatStreamURL(context.Context, string, string) (string, string, error) {
	return "", "", nil
}

func TestCapabilitiesListDiscoveryAndSaving(t *testing.T) {
	assert.Empty(t, Capabilities(plainSource{}))
	assert.ElementsMatch(t,
		[]string{CapOnlineCatalog, CapRecommendations, CapExplore, CapRadio, CapSaveFiles, CapSaveFormat},
		Capabilities(discoverySource{}))
}

type pagedSource struct{ plainSource }

func (pagedSource) CatalogSearchPage(context.Context, string, string, string) (CatalogPage, error) {
	return CatalogPage{}, nil
}

type releasesSource struct{ plainSource }

func (releasesSource) CatalogArtistReleases(context.Context, string, string) ([]Album, error) {
	return nil, nil
}

type songsSource struct{ plainSource }

func (songsSource) CatalogArtistSongs(context.Context, string, string, int, int) ([]Track, int, error) {
	return nil, -1, nil
}

type shelvesSource struct{ plainSource }

func (shelvesSource) HomeShelf(context.Context, string) (Shelf, error) { return Shelf{}, nil }

func TestCapabilitiesListCatalogPagesReleasesAndShelves(t *testing.T) {
	for name, tc := range map[string]struct {
		src  Source
		want []string
	}{
		"plain":    {plainSource{}, nil},
		"pages":    {pagedSource{}, []string{CapCatalogPages}},
		"releases": {releasesSource{}, []string{CapArtistReleases}},
		"shelves":  {shelvesSource{}, []string{CapHomeShelves}},
		"songs":    {songsSource{}, []string{CapArtistSongs}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ElementsMatch(t, tc.want, Capabilities(tc.src))
		})
	}
	assert.Equal(t, "catalogPages", CapCatalogPages)
	assert.Equal(t, "artistReleases", CapArtistReleases)
	assert.Equal(t, "homeShelves", CapHomeShelves)
	assert.Equal(t, "artistSongs", CapArtistSongs)
}

func TestValidCatalogKindAndHomeShelf(t *testing.T) {
	for _, k := range []string{CatalogTracks, CatalogAlbums, CatalogArtists, CatalogPlaylists} {
		assert.True(t, ValidCatalogKind(k), k)
	}
	for _, k := range []string{"", "track", "Albums"} {
		assert.False(t, ValidCatalogKind(k), k)
	}
	for _, id := range []string{ShelfNewFromArtists, ShelfMixes, ShelfDiscover, ShelfNewReleases, ShelfTrending} {
		assert.True(t, ValidHomeShelf(id), id)
	}
	for _, id := range []string{"", "home", "Mixes"} {
		assert.False(t, ValidHomeShelf(id), id)
	}
}

func TestCatalogPageJSONAlwaysHasCursor(t *testing.T) {
	b, err := json.Marshal(CatalogPage{})
	assert.NoError(t, err)
	assert.JSONEq(t, `{"cursor":""}`, string(b))
}

func TestCodeErrorsMatchThroughWrapping(t *testing.T) {
	wrapped := fmt.Errorf("resolve %q: %w", "x", ErrNeedsYtDlp)
	assert.ErrorIs(t, wrapped, ErrNeedsYtDlp)
	assert.NotErrorIs(t, wrapped, ErrStreamRefused)
	var coded interface{ ErrorCode() string }
	assert.True(t, errors.As(wrapped, &coded))
	assert.Equal(t, "needsYtDlp", coded.ErrorCode())
	assert.Equal(t, "streamRefused", ErrStreamRefused.ErrorCode())
}
