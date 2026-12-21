package source

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ids(ts []Track) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

// online is a source with a catalog; songs is its artist's list, partial cuts
// its playlist short.
type online struct {
	discoverySource
	songs    []Track
	partial  bool
	empty    bool
	songsErr error
	noList   bool
	noTop    bool
	// hollow is a release without tracks, next to one that has some.
	hollow string
}

func (o online) CatalogAlbum(_ context.Context, id string) (Album, error) {
	if o.empty || id == o.hollow {
		return Album{ID: id, Name: "Album " + id}, nil
	}
	return Album{ID: id, Name: "Album " + id, Tracks: []Track{{ID: id + "1", AlbumID: id, Title: "One"}, {ID: id + "2", AlbumID: id, Title: "Two"}}}, nil
}
func (o online) CatalogPlaylist(context.Context, string) (Playlist, error) {
	return Playlist{Name: "List", Partial: o.partial, Tracks: []Track{{ID: "p"}}}, nil
}
func (o online) CatalogArtist(_ context.Context, id string) (ArtistPage, error) {
	p := ArtistPage{Artist: Artist{ID: id, Name: "Singer"}, SongsID: "all", TopTracks: []Track{{ID: "top"}},
		Sections: []ArtistSection{{Albums: []Album{{ID: "X"}}}}}
	if o.noList {
		p.SongsID = ""
	}
	if o.noTop {
		p.TopTracks = nil
	}
	if o.hollow != "" {
		p.Sections[0].Albums = []Album{{ID: o.hollow}, {ID: "X"}}
	}
	return p, nil
}
func (o online) CatalogArtistSongs(_ context.Context, _, _ string, offset, _ int) ([]Track, int, error) {
	if o.songsErr != nil {
		return nil, 0, o.songsErr
	}
	if offset+2 < len(o.songs) {
		return o.songs[offset : offset+2], offset + 2, nil
	}
	return o.songs[offset:], -1, nil
}

// ArtistSongsLimited says so of any list longer than five.
func (o online) ArtistSongsLimited(string) bool { return len(o.songs) > 5 }

// saved is a Browser that knows one album of the artist, with half its tracks.
type saved struct{}

func (saved) Artists(context.Context) ([]Artist, error) { return nil, nil }
func (saved) Albums(context.Context, string) ([]Album, error) {
	return []Album{{ID: "S", Artist: "Singer", ArtistID: "R"}}, nil
}
func (saved) Album(_ context.Context, id string) (Album, error) {
	return Album{ID: id, Name: "Saved", Tracks: []Track{{ID: "s1", AlbumID: id, Title: "Kept"}}}, nil
}
func (saved) Search(context.Context, string, int) (SearchResult, error) { return SearchResult{}, nil }

type browsing struct {
	plainSource
	saved
}

func TestListerListsWholeItems(t *testing.T) {
	// s9 is the saved album's song as another recording.
	songs := []Track{{ID: "a"}, {ID: "s9", AlbumID: "S", Title: "kept"}, {ID: "b"}, {ID: "s1"}, {ID: "c"}}
	many := append(slices.Clone(songs), Track{ID: "d"})
	tests := []struct {
		name, kind string
		l          Lister
		want       []string
		title      string
		turns      int
	}{
		{"an album of a server", ItemAlbum, Lister{Src: browsing{}}, []string{"s1"}, "Saved", 0},
		{"an album of a catalog comes whole", ItemAlbum, Lister{Src: online{}, Browser: saved{}}, []string{"R1", "R2"}, "Album R", 1},
		{"a playlist of a catalog", ItemPlaylist, Lister{Src: online{}}, []string{"p"}, "List", 1},
		{"an artist of a server", ItemArtist, Lister{Src: browsing{}}, []string{"s1"}, "Singer", 2},
		{"all songs of an artist", ItemArtist, Lister{Src: online{songs: many}}, []string{"a", "s9", "b", "s1", "c", "d"}, "Singer", 4},
		{"with the saved albums", ItemArtist, Lister{Src: online{songs: songs}, Browser: saved{}}, []string{"s1", "a", "b", "c"}, "Singer", 4},
		{"an artist without a list", ItemArtist, Lister{Src: online{noList: true}}, []string{"top", "X1", "X2"}, "Singer", 2},
		{"a release without tracks is left out", ItemArtist, Lister{Src: online{noList: true, hollow: "H"}}, []string{"top", "X1", "X2"}, "Singer", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			turns := 0
			tt.l.Turn = func(_ context.Context, read func() error) error { turns++; return read() }
			got, err := tt.l.Item(t.Context(), tt.kind, "R")
			require.NoError(t, err)
			assert.Equal(t, tt.want, ids(got.Tracks))
			assert.Equal(t, tt.title, got.Name)
			assert.Equal(t, tt.name == "all songs of an artist", got.Limited)
			assert.Equal(t, tt.turns, turns)
		})
	}
}

func TestListerGivesNoCutShortList(t *testing.T) {
	boom := errors.New("boom")
	_, err := Lister{Src: online{partial: true}}.Item(t.Context(), ItemPlaylist, "P")
	require.Error(t, err)
	// An empty reply is a fault of the service, not an empty item.
	for _, kind := range []string{ItemAlbum, ItemArtist} {
		for _, src := range []online{{empty: true}, {empty: true, noList: true, noTop: true}} {
			_, err = Lister{Src: src, Browser: saved{}}.Item(t.Context(), kind, "R")
			require.ErrorIs(t, err, errNoTracks, kind)
		}
	}
	_, err = Lister{Src: online{songsErr: boom}, Browser: saved{}}.Item(t.Context(), ItemArtist, "R")
	require.ErrorIs(t, err, boom)
	_, err = Lister{Src: plainSource{}}.Item(t.Context(), ItemAlbum, "A")
	require.ErrorIs(t, err, ErrUnsupported)
}

type reply int

func (r reply) Error() string   { return "HTTP" }
func (r reply) HTTPStatus() int { return int(r) }

func TestAServerThatIsAwayOrBusyCountsAsUnreachable(t *testing.T) {
	for code, away := range map[int]bool{429: true, 502: true, 503: true, 504: true, 500: false, 404: false, 501: false} {
		err := Unreachable(fmt.Errorf("getSong: %w", reply(code)))
		assert.Equal(t, away, errors.Is(err, ErrNoConnection), code)
		assert.ErrorIs(t, err, reply(code))
	}
	assert.NoError(t, Unreachable(nil))
}

type waits struct{ error }

func (waits) HeldFor() (d time.Duration) { return 1 }
func (w waits) Unwrap() error            { return w.error }

func TestOnlyATrackOutOfReachNeedsAnAccount(t *testing.T) {
	assert.True(t, NeedsAccount(fmt.Errorf("gate: %w", ErrAgeRestricted)))
	assert.False(t, NeedsAccount(waits{ErrAgeRestricted}), "its turn hasn't come")
	assert.False(t, NeedsAccount(fmt.Errorf("%w (%w)", ErrNeedsYtDlp, ErrAgeRestricted)), "a tool is missing")
	assert.False(t, NeedsAccount(ErrTrackUnavailable))
}

// wholeSpy notes whether each catalog read of an artist asked for the whole list.
type wholeSpy struct {
	online
	mu    *sync.Mutex
	reads map[string]bool
}

func (w wholeSpy) note(ctx context.Context, read string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reads[read] = IsWhole(ctx)
}

func (w wholeSpy) CatalogArtist(ctx context.Context, id string) (ArtistPage, error) {
	w.note(ctx, "page")
	return w.online.CatalogArtist(ctx, id)
}

func (w wholeSpy) CatalogArtistSongs(ctx context.Context, id, sort string, offset, limit int) ([]Track, int, error) {
	w.note(ctx, "songs")
	return w.online.CatalogArtistSongs(ctx, id, sort, offset, limit)
}

func (w wholeSpy) CatalogArtistReleases(ctx context.Context, _, _ string) ([]Album, error) {
	w.note(ctx, "releases")
	return []Album{{ID: "X"}}, nil
}

func TestListerReadsAnArtistWholeSoNoFilterShortensARuleOrADownload(t *testing.T) {
	for name, src := range map[string]online{"with a list of songs": {songs: []Track{{ID: "a"}}}, "without one": {noList: true}} {
		t.Run(name, func(t *testing.T) {
			spy := wholeSpy{online: src, mu: &sync.Mutex{}, reads: map[string]bool{}}
			_, err := Lister{Src: spy}.Item(t.Context(), ItemArtist, "R")
			require.NoError(t, err)
			require.NotEmpty(t, spy.reads)
			for read, whole := range spy.reads {
				assert.True(t, whole, "the %s read", read)
			}
		})
	}
}
