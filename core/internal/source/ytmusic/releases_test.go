package ytmusic

import (
	"context"
	"maps"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// memReleases is a source.ReleaseStore.
type memReleases struct {
	mu     sync.Mutex
	checks map[string]source.ReleaseCheck
	saved  []string
	stale  time.Duration
	list   []string
}

func (m *memReleases) Followed(context.Context, string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.list), nil
}

func (m *memReleases) SetFollowed(_ context.Context, _ string, ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = slices.Clone(ids)
	return nil
}

func (m *memReleases) ReleaseChecks(_ context.Context, library string) (map[string]source.ReleaseCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.checks), nil
}

func (m *memReleases) SeenReleases(_ context.Context, library, artist string, albums []source.Album) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved = append(m.saved, library+" "+artist)
	m.checks[artist] = source.ReleaseCheck{At: shelfDay.Unix(), Albums: albums}
	return nil
}

func (m *memReleases) StaleAfter() time.Duration { return m.stale }

func (m *memReleases) told() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Sorted(slices.Values(m.saved))
}

var shelfDay = time.Date(testYear, 3, 1, 12, 0, 0, 0, time.UTC)

func releaseSource(t *testing.T, routes map[string]string, store source.ReleaseStore) (*Source, *shelfTube) {
	t.Helper()
	f := &shelfTube{discTube: &discTube{routes: routes}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true}, source.Env{
		Secrets:  &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}},
		CacheDir: t.TempDir(), Releases: store,
	}, srv.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	shelfAt(s, shelfDay)
	return s, f
}

func shelfIDs(t *testing.T, s *Source) []string {
	t.Helper()
	shelf, err := s.HomeShelf(t.Context(), source.ShelfNewFromArtists)
	require.NoError(t, err)
	return discIDs(shelf.Items, func(it source.ShelfItem) string { return it.Album.ID })
}

func pagesAsked(f *shelfTube) (n int) {
	for _, id := range subscribedArtists {
		n += f.count("browse " + id)
	}
	return n
}

func TestReleaseWatchingReadsTheFollowedArtistsPages(t *testing.T) {
	t.Run("an artist's releases are its albums and singles", func(t *testing.T) {
		routes := map[string]string{"browse " + subscribedArtists[0]: followedArtistPage(t, 0, []int{2001, testYear}, []int{testYear - 8})}
		s, f := releaseSource(t, routes, nil)

		albums, err := s.ListedReleases(t.Context(), subscribedArtists[0])
		require.NoError(t, err)

		assert.Equal(t, []string{"MPREb_a0_0", "MPREb_a0_1", "MPREb_s0_0"}, discIDs(albums, func(a source.Album) string { return a.ID }))
		assert.Equal(t, 1, pagesAsked(f), "one request per check")
		all, unsigned := f.requests()
		assert.Equal(t, all, unsigned, "without the account")
	})
	t.Run("none is an answer, a page not understood is not", func(t *testing.T) {
		header := `"header":{"musicImmersiveHeaderRenderer":{"title":{"runs":[{"text":"New act"}]}}}`
		routes := map[string]string{
			"browse UCquiet": `{` + header + `,"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"musicDescriptionShelfRenderer":{}}]}}}}]}}}`,
			"browse UCodd":   `{` + header + `,"contents":{"somethingElse":{}}}`,
		}
		s, _ := releaseSource(t, routes, nil)

		albums, err := s.ListedReleases(t.Context(), "UCquiet")
		require.NoError(t, err)
		assert.Empty(t, albums)

		_, err = s.ListedReleases(t.Context(), "UCodd")
		assert.Error(t, err)
		_, err = s.catalogArtist(t.Context(), "UCodd")
		assert.Error(t, err, "nor is such a page kept when it is opened")
	})
	t.Run("followed artists are the subscriptions", func(t *testing.T) {
		s, _ := releaseSource(t, map[string]string{"browse FEmusic_library_corpus_artists": "library-subscriptions.json"}, nil)
		artists, err := s.FollowedArtists(t.Context())
		require.NoError(t, err)
		assert.Equal(t, subscribedArtists, discIDs(artists, func(a source.Artist) string { return a.ID }))
	})
	t.Run("without an account nothing is watched", func(t *testing.T) {
		lib := source.Library{ID: "yt", Kind: Kind, Config: map[string]any{source.ConfigAnonymous: true}}
		src, err := Factory(lib, source.Env{CacheDir: t.TempDir()})
		require.NoError(t, err)
		t.Cleanup(func() { _ = src.Close() })
		_, ok := src.(source.ReleaseWatcher)
		assert.False(t, ok)
	})
}

func TestTheShelfReadsStoredChecksInsteadOfTheArtistsPages(t *testing.T) {
	store := &memReleases{checks: map[string]source.ReleaseCheck{}, stale: 36 * time.Hour}
	read, _ := releaseSource(t, followedRoutes(t), store)
	want := shelfIDs(t, read)
	require.Len(t, want, 48)
	var four []string
	for _, id := range subscribedArtists[:4] {
		four = append(four, "yt "+id)
	}
	slices.Sort(four)
	assert.Equal(t, four, store.told(), "what was read is stored, the failing page isn't")

	s, f := releaseSource(t, followedRoutes(t), store)
	assert.Equal(t, want, shelfIDs(t, s), "the same shelf, in the same order")
	assert.Equal(t, 1, pagesAsked(f), "only the artist never checked is read")
}

func stored(ids []string, checked time.Time, albums ...[]source.Album) *memReleases {
	m := &memReleases{checks: map[string]source.ReleaseCheck{}, stale: 36 * time.Hour}
	for i, id := range ids {
		c := source.ReleaseCheck{At: checked.Unix(), Albums: []source.Album{}}
		if i < len(albums) {
			c.Albums = albums[i]
		}
		m.checks[id] = c
	}
	return m
}

func release(id string, year int) source.Album {
	return source.Album{Library: "yt", ID: id, Name: id, Year: year}
}

// What is stored is shown at once; the artists' pages are read for what was
// never checked, or behind the shelf.
func TestTheShelfShowsStoredChecks(t *testing.T) {
	t.Run("releases new since the first check lead by their date", func(t *testing.T) {
		store := stored(subscribedArtists, shelfDay.Add(-time.Hour),
			[]source.Album{release("old", testYear), release("undatedBaseline", 0)},
			[]source.Album{release("monday", testYear)},
			[]source.Album{release("tuesday", testYear), release("undatedNew", 0), release("tooOld", testYear-2)},
		)
		for artist, seen := range map[string]map[string]int64{
			subscribedArtists[1]: {"monday": shelfDay.Add(-48 * time.Hour).Unix()},
			subscribedArtists[2]: {"tuesday": shelfDay.Add(-24 * time.Hour).Unix(), "undatedNew": shelfDay.Add(-time.Hour).Unix()},
		} {
			c := store.checks[artist]
			c.New = seen
			store.checks[artist] = c
		}
		s, _ := releaseSource(t, map[string]string{"browse FEmusic_library_corpus_artists": "library-subscriptions.json"}, store)

		assert.Equal(t, []string{"undatedNew", "tuesday", "monday", "old"}, shelfIDs(t, s))
	})
	t.Run("not an unfollowed artist's", func(t *testing.T) {
		store := stored(subscribedArtists, shelfDay, []source.Album{release("kept", testYear)})
		store.checks["UCunfollowed"] = source.ReleaseCheck{At: shelfDay.Unix(), Albums: []source.Album{release("gone", testYear)}}
		s, _ := releaseSource(t, map[string]string{"browse FEmusic_library_corpus_artists": "library-subscriptions.json"}, store)

		assert.Equal(t, []string{"kept"}, shelfIDs(t, s))
	})
	t.Run("old ones are left to the checks when those are on", func(t *testing.T) {
		store := stored(subscribedArtists, shelfDay.Add(-30*24*time.Hour), []source.Album{release("stored", testYear)})
		store.stale = 0
		s, f := releaseSource(t, followedRoutes(t), store)

		assert.Equal(t, []string{"stored"}, shelfIDs(t, s))
		s.work.Wait() // for anything started behind the shelf
		assert.Zero(t, pagesAsked(f))
	})
	t.Run("a stored followed list needs no connection", func(t *testing.T) {
		store := stored(subscribedArtists, shelfDay, []source.Album{release("stored", testYear)})
		store.stale, store.list = 0, subscribedArtists
		s, _ := releaseSource(t, map[string]string{}, store)

		assert.Equal(t, []string{"stored"}, shelfIDs(t, s))
	})
}

func TestWhatIsOldIsReadAgainBehindTheShelf(t *testing.T) {
	t.Run("old checks", func(t *testing.T) {
		store := stored(subscribedArtists, shelfDay.Add(-72*time.Hour), []source.Album{release("stored", testYear)})
		release0 := make(chan struct{})
		var once sync.Once
		free := func() { once.Do(func() { close(release0) }) }
		store.stale = 2 * time.Hour
		s, f := releaseSource(t, followedRoutes(t), store)
		f.hold = func(k string) {
			if k == "browse "+subscribedArtists[0] {
				<-release0
			}
		}
		t.Cleanup(free)

		assert.Equal(t, []string{"stored"}, shelfIDs(t, s), "without waiting for any artist's page")
		free()
		require.Eventually(t, func() bool { return len(store.told()) == 4 }, testenv.Wait, 10*time.Millisecond, "the failing page doesn't end it")
		require.Eventually(t, func() bool { return pagesAsked(f) == 5 }, testenv.Wait, 10*time.Millisecond, "each artist once")
		assert.Eventually(t, func() bool { return len(shelfIDs(t, s)) == 48 }, testenv.Wait, 10*time.Millisecond, "the next shelf shows it")
	})
	t.Run("the followed list", func(t *testing.T) {
		store := stored(subscribedArtists, shelfDay, []source.Album{release("unfollowed", testYear)}, []source.Album{release("kept", testYear)})
		store.stale, store.list = 0, subscribedArtists[:1]
		s, _ := releaseSource(t, map[string]string{"browse FEmusic_library_corpus_artists": "library-subscriptions.json"}, store)

		assert.Equal(t, []string{"unfollowed"}, shelfIDs(t, s), "what is stored, at once")
		s.work.Wait()
		assert.Eventually(t, func() bool { return len(shelfIDs(t, s)) == 2 }, testenv.Wait, 10*time.Millisecond, "the next shelf has the list as read")
	})
	t.Run("a failing artist is read once, not with every shelf", func(t *testing.T) {
		store := stored(subscribedArtists, shelfDay.Add(-72*time.Hour), []source.Album{release("stored", testYear)})
		store.stale, store.list = 2*time.Hour, subscribedArtists
		routes := followedRoutes(t)
		routes["browse FEmusic_library_corpus_artists"] = "library-subscriptions.json"
		s, f := releaseSource(t, routes, store)

		for range 3 {
			shelfIDs(t, s)
			s.work.Wait()
		}
		assert.Equal(t, len(subscribedArtists), pagesAsked(f), "each once, the failing one too")
	})
}
