package library

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func trackOf(t require.TestingT, s *Store, id string) source.Track {
	found, err := s.TracksByID(context.Background(), "srv", []string{id})
	require.NoError(t, err)
	require.Contains(t, found, id)
	return found[id]
}

func TestASongWithoutADateHasTheDayItWasFirstSeen(t *testing.T) {
	ctx := context.Background()
	st := testenv.NewSteps(t)
	s := serverStore(st.T)
	tracks := []source.Track{{ID: "dated", Title: "D", Added: 500}, {ID: "undated", Title: "U"}}
	before := time.Now().Unix()
	put(st.T, s, 1, nil, nil, tracks)

	st.Step("the source's date wins, else the first sight")
	assert.Equal(st, int64(500), trackOf(st, s, "dated").Added)
	assert.False(st, trackOf(st, s, "dated").AddedSeen)
	seen := trackOf(st, s, "undated")
	assert.GreaterOrEqual(st, seen.Added, before)
	assert.True(st, seen.AddedSeen)

	st.Step("a first sight adds nothing to Recently added")
	recent, err := s.Recent(ctx, 10)
	require.NoError(st, err)
	require.Len(st, recent, 1)
	assert.Equal(st, "dated", recent[0].Track.ID)

	st.Step("a later sync keeps it, also of a song written back as read")
	_, err = s.db.ExecContext(ctx, "UPDATE tracks SET first_seen = 100 WHERE id = 'undated'")
	require.NoError(st, err)
	put(st.T, s, 2, nil, nil, tracks)
	require.NoError(st, s.AddServerTrack(ctx, "srv", trackOf(st, s, "undated")))
	assert.Equal(st, int64(100), trackOf(st, s, "undated").Added)
	var stored int64
	require.NoError(st, s.db.QueryRowContext(ctx, "SELECT added FROM tracks WHERE id = 'undated'").Scan(&stored))
	assert.Zero(st, stored, "never kept as the source's date")
}

// Rows of an earlier version get the earliest date the app holds for them.
func TestMigrationDatesWhatWasThere(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	old, err := OpenDB(ctx, path, migrations[:len(migrations)-1])
	require.NoError(t, err)
	for _, q := range []string{
		"INSERT INTO libraries (id, kind, name, enabled, config) VALUES ('srv', 'fake', 'S', 1, '{}')",
		`INSERT INTO albums (library_id, id, name, artist, artist_id, year, added) VALUES ('srv', 'al', 'A', '', '', 0, 300)`,
	} {
		_, err = old.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	for id, album := range map[string]string{"hearted": "al", "noted": "al", "album": "al", "nothing": "", "dated": ""} {
		added := 0
		if id == "dated" {
			added = 50
		}
		_, err = old.ExecContext(ctx, `INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist,
			track_no, disc_no, year, genre, duration, size, mtime, scan_gen, added) VALUES ('srv', ?, '', ?, '', '', '', ?, '', 0, 0, 0, '', 0, 0, 0, 0, ?)`,
			id, id, album, added)
		require.NoError(t, err)
	}
	for _, q := range []string{
		"INSERT INTO marks (library_id, kind, id, favorite, changed_at, hearted_at) VALUES ('srv', 'track', 'hearted', 1, 0, 100)",
		"INSERT INTO playlist_added (library_id, playlist_id, track_id, added) VALUES ('srv', 'p', '', 0), ('srv', 'p', 'noted', 200), ('srv', 'p', 'nothing', 0)",
	} {
		_, err = old.ExecContext(ctx, q)
		require.NoError(t, err, q)
	}
	require.NoError(t, old.Close())

	before := time.Now().Unix()
	s, err := Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	assert.Equal(t, int64(100), trackOf(t, s, "hearted").Added)
	assert.Equal(t, int64(200), trackOf(t, s, "noted").Added)
	assert.Equal(t, int64(300), trackOf(t, s, "album").Added)
	assert.GreaterOrEqual(t, trackOf(t, s, "nothing").Added, before)
	assert.Equal(t, int64(50), trackOf(t, s, "dated").Added)

	p := source.Playlist{Tracks: []source.Track{{ID: "noted"}, {ID: "nothing"}}}
	require.NoError(t, s.datePlaylist(ctx, "srv", "p", p.Tracks, 0))
	assert.Equal(t, int64(200), p.Tracks[0].PlaylistAddedAt)
	assert.GreaterOrEqual(t, p.Tracks[1].PlaylistAddedAt, before)
}

func TestServerPlaylistSongsKeepTheirFirstSight(t *testing.T) {
	ctx := context.Background()
	st := testenv.NewSteps(t)
	s := serverStore(st.T)
	note := func(now int64, partial, feed bool, ids ...string) {
		p := source.Playlist{ID: "p", Partial: partial}
		for _, id := range ids {
			p.Tracks = append(p.Tracks, source.Track{ID: id, Title: id})
		}
		require.NoError(st, s.NotePlaylist(ctx, "srv", p, now, feed))
	}
	dates := func(ids ...string) []int64 {
		tracks := make([]source.Track, len(ids))
		for i, id := range ids {
			tracks[i] = source.Track{ID: id, PlaylistAddedAt: 7}
		}
		require.NoError(st, s.datePlaylist(ctx, "srv", "p", tracks, 0))
		out := []int64{}
		for _, x := range tracks {
			out = append(out, x.PlaylistAddedAt)
		}
		return out
	}

	st.Step("a first part, then the rest, is all the first listing")
	note(100, true, true, "a")
	note(200, false, true, "a", "b")
	assert.Equal(st, []int64{100, 200, 0}, dates("a", "b", "unknown"))
	assert.Empty(st, addedIDs(st.T, s))

	st.Step("a song that came in later is dated and listed as added")
	note(300, false, true, "a", "b", "c")
	assert.Equal(st, []int64{100, 200, 300}, dates("a", "b", "c"))
	assert.Equal(st, []string{"srv/c"}, addedIDs(st.T, s))

	st.Step("a first part removes nothing")
	note(400, true, true, "a")
	assert.Equal(st, []int64{100, 200, 300}, dates("a", "b", "c"))

	st.Step("a source with dates gets them without filling Recently added")
	note(500, false, false, "a", "d")
	assert.Equal(st, []int64{100, 500, 0}, dates("a", "d", "c"))
	assert.Empty(st, addedIDs(st.T, s))
}

// followingServer is a server with dates, with one playlist of the account's and
// one it follows.
type followingServer struct{ *catalogServer }

func (followingServer) Playlists(context.Context) ([]source.Playlist, error) {
	return []source.Playlist{{ID: "own"}, {ID: "followed", ReadOnly: true}}, nil
}

func (followingServer) Playlist(_ context.Context, id string) (source.Playlist, error) {
	return source.Playlist{ID: id, ReadOnly: id != "own", Tracks: []source.Track{{ID: "t0"}}}, nil
}

func TestPlaylistsAreDatedAsTheyAreRead(t *testing.T) {
	ctx := context.Background()
	st := testenv.NewSteps(t)
	server := newCatalogServer(1)
	m, store := catalogManagerOf(st.T, server, followingServer{server})
	read := func(id string, readOnly bool) int64 {
		p := source.Playlist{ID: id, ReadOnly: readOnly, Tracks: []source.Track{{ID: "t0"}}}
		m.DatePlaylist(ctx, "srv", &p)
		return p.Tracks[0].PlaylistAddedAt
	}

	st.Step("own and listed read-only playlists are noted, others only opened aren't")
	assert.Zero(st, read("followed", true), "not known to be listed yet")
	m.PlaylistsListed(ctx, "srv", []string{"own", "followed"})
	assert.NotZero(st, read("own", false))
	assert.NotZero(st, read("followed", true))
	assert.Zero(st, read("mix", true))

	st.Step("noted ones keep their date without a new list")
	require.NoError(st, store.KeepNotedPlaylists(ctx, "srv", []string{"own", "followed"}))
	m.listed = nil
	assert.NotZero(st, read("followed", true))

	st.Step("a song that comes into a dated server's playlist is not listed as added")
	p := source.Playlist{ID: "own", Tracks: []source.Track{{ID: "t0"}, {ID: "t1"}}}
	m.DatePlaylist(ctx, "srv", &p)
	assert.NotZero(st, p.Tracks[1].PlaylistAddedAt)
	assert.Empty(st, addedIDs(st.T, store))
}

func TestLiveSongsOfTheLibraryCarryItsDate(t *testing.T) {
	ctx := context.Background()
	server := newCatalogServer(0)
	m, store := catalogManager(t, server)
	put(t, store, 1, nil, nil, []source.Track{{ID: "in", Title: "In"}})
	_, err := store.db.ExecContext(ctx, "UPDATE tracks SET first_seen = 100")
	require.NoError(t, err)
	live := []source.Track{{Library: "srv", ID: "in"}, {Library: "srv", ID: "out"}, {Library: "srv", ID: "in", Added: 9}}
	m.Overlay(ctx, live)
	assert.Equal(t, []int64{100, 0, 9}, []int64{live[0].Added, live[1].Added, live[2].Added})
	assert.True(t, live[0].AddedSeen)
}

// removals is a playlist of one server as the app reads and edits it.
type removals struct {
	t     require.TestingT
	m     *Manager
	store *Store
}

// read notes the playlist as the server listed it, and gives the dates.
func (r removals) read(ids ...string) []int64 {
	p := source.Playlist{ID: "own"}
	for _, id := range ids {
		p.Tracks = append(p.Tracks, source.Track{ID: id, Title: id})
	}
	r.m.DatePlaylist(context.Background(), "srv", &p)
	out := []int64{}
	for _, x := range p.Tracks {
		out = append(out, x.PlaylistAddedAt)
	}
	return out
}

func (r removals) rows() (out []string) {
	got, err := r.store.db.QueryContext(context.Background(), "SELECT track_id || ' ' || added || ' ' || seen || ' ' || track FROM playlist_added WHERE track_id <> '' ORDER BY track_id")
	require.NoError(r.t, err)
	defer got.Close()
	for got.Next() {
		var row string
		require.NoError(r.t, got.Scan(&row))
		out = append(out, row)
	}
	return out
}

// playlistOfAB holds a from the start and b that came in later, both dated 100.
func playlistOfAB(t *testing.T, undated bool) removals {
	server := newCatalogServer(1)
	var src source.Source = followingServer{server}
	if undated {
		src = datelessServer{server, &[]source.Track{}}
	}
	m, store := catalogManagerOf(t, server, src)
	r := removals{t, m, store}
	r.read("a")
	r.read("a", "b")
	_, err := store.db.ExecContext(context.Background(), "UPDATE playlist_added SET seen = 100, added = iif(added > 0, 100, 0) WHERE track_id <> ''")
	require.NoError(t, err)
	return r
}

// The reloads after the app's edits come in any order with its undo.
func TestAnUndoneRemovalKeepsTheDate(t *testing.T) {
	ctx := context.Background()
	remove := func(r removals) { r.m.RememberRemoval(ctx, "srv", "own", []string{"b"}) }
	undo := func(r removals) { r.m.UndoRemoval(ctx, "srv", "own", []string{"b"}) }
	for name, order := range map[string]func(removals){
		"read, then undone":              func(r removals) { remove(r); r.read("a"); undo(r) },
		"undone before any read":         func(r removals) { remove(r); undo(r) },
		"the old read is noted late":     func(r removals) { remove(r); undo(r); r.read("a") },
		"the new list is read before it": func(r removals) { remove(r); r.read("a"); r.read("a", "b"); undo(r) },
		"the service answers old once":   func(r removals) { remove(r); r.read("a"); undo(r); r.read("a") },
		"removed and undone twice":       func(r removals) { remove(r); undo(r); r.read("a"); remove(r); undo(r) },
	} {
		for _, undated := range []bool{false, true} {
			t.Run(fmt.Sprint(name, ", undated ", undated), func(t *testing.T) {
				r := playlistOfAB(t, undated)
				before := r.rows()
				order(r)
				assert.Equal(t, []int64{100, 100}, r.read("a", "b"))
				assert.Equal(t, before, r.rows())
			})
		}
	}
}

func TestASongAddedAgainByHandIsNew(t *testing.T) {
	ctx := context.Background()
	ids := []string{"b"}
	for name, order := range map[string]func(removals){
		"removed": func(r removals) {
			r.m.RememberRemoval(ctx, "srv", "own", ids)
			r.read("a")
		},
		"removed, undone and removed elsewhere": func(r removals) {
			r.m.RememberRemoval(ctx, "srv", "own", ids)
			r.m.UndoRemoval(ctx, "srv", "own", ids)
			r.m.ForgetRemoval("srv", "own", ids)
			r.read("a")
		},
		"long after the undo": func(r removals) {
			r.m.RememberRemoval(ctx, "srv", "own", ids)
			r.read("a")
			r.m.UndoRemoval(ctx, "srv", "own", ids)
			r.read("a")
			for k, v := range r.store.gone {
				v.at = v.at.Add(-goneFor)
				r.store.gone[k] = v
			}
		},
		"removed elsewhere": func(r removals) {
			r.read("a")
			r.m.UndoRemoval(ctx, "srv", "own", ids)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := playlistOfAB(t, true)
			order(r)
			assert.Greater(t, r.read("a", "b")[1], int64(100))
		})
	}
}

func TestRemovedSongsAreForgotten(t *testing.T) {
	ctx := context.Background()
	remembered := func(st require.TestingT, r removals) int {
		r.store.goneMu.Lock()
		defer r.store.goneMu.Unlock()
		return len(r.store.gone)
	}
	for name, drop := range map[string]func(*testing.T, removals){
		"with the playlist": func(_ *testing.T, r removals) { r.m.ForgetRemoval("srv", "own", nil) },
		"off the list":      func(_ *testing.T, r removals) { r.m.PlaylistsListed(ctx, "srv", []string{"other"}) },
		"with the catalog":  func(t *testing.T, r removals) { require.NoError(t, r.store.ClearCatalog(ctx, "srv", false)) },
		"with the library":  func(t *testing.T, r removals) { require.NoError(t, r.store.RemoveLibrary(ctx, "srv")) },
	} {
		t.Run(name, func(t *testing.T) {
			r := playlistOfAB(t, false)
			r.m.RememberRemoval(ctx, "srv", "own", []string{"a", "b"})
			require.Equal(t, 2, remembered(t, r))
			drop(t, r)
			assert.Zero(t, remembered(t, r))
		})
	}
	t.Run("past the limit, the oldest first", func(t *testing.T) {
		r := playlistOfAB(t, false)
		r.m.RememberRemoval(ctx, "srv", "own", []string{"a"})
		many := make([]source.Track, maxGone)
		ids := make([]string, maxGone)
		for i := range many {
			ids[i] = fmt.Sprint("m", i)
			many[i] = source.Track{ID: ids[i]}
		}
		require.NoError(t, r.store.NotePlaylist(ctx, "srv", source.Playlist{ID: "big", Tracks: many}, 100, false))
		r.m.RememberRemoval(ctx, "srv", "big", ids)
		assert.Equal(t, maxGone, remembered(t, r))
		assert.NotContains(t, r.store.gone, goneSong{"srv", "own", "a"})
	})
	t.Run("a song the server dropped by itself isn't kept", func(t *testing.T) {
		r := playlistOfAB(t, false)
		r.read("a")
		assert.Zero(t, remembered(t, r))
	})
}

func TestAListDropsTheRowsOfPlaylistsThatAreGone(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		undated bool
		listed  []string
		want    int
	}{
		"gone from the list":           {listed: []string{"other"}, want: 0},
		"still listed":                 {listed: []string{"own"}, want: 2},
		"an empty list proves nothing": {listed: []string{}, want: 2},
		"a walk's to drop":             {undated: true, listed: []string{"other"}, want: 2},
	} {
		t.Run(name, func(t *testing.T) {
			server := newCatalogServer(1)
			var src source.Source = followingServer{server}
			if tc.undated {
				src = datelessServer{server, &[]source.Track{}}
			}
			m, store := catalogManagerOf(t, server, src)
			p := source.Playlist{ID: "own", Tracks: []source.Track{{ID: "a"}}}
			m.DatePlaylist(ctx, "srv", &p)
			m.PlaylistsListed(ctx, "srv", tc.listed)
			var n int
			require.NoError(t, store.db.QueryRowContext(ctx, "SELECT count(*) FROM playlist_added WHERE playlist_id = 'own'").Scan(&n))
			assert.Equal(t, tc.want, n)
		})
	}
}

func TestReadingAPlaylistAndTheWriteLock(t *testing.T) {
	ctx := context.Background()
	st := testenv.NewSteps(t)
	server := newCatalogServer(1)
	m, store := catalogManagerOf(st.T, server, followingServer{server})
	read := func(partial bool, ids ...string) []int64 {
		p := source.Playlist{ID: "own", Partial: partial}
		for _, id := range ids {
			p.Tracks = append(p.Tracks, source.Track{ID: id})
		}
		m.DatePlaylist(ctx, "srv", &p)
		out := []int64{}
		for _, x := range p.Tracks {
			out = append(out, x.PlaylistAddedAt)
		}
		return out
	}
	first := read(false, "a", "b")

	st.Step("an unchanged playlist is read while another writes")
	tx, err := store.db.BeginTx(ctx, nil)
	require.NoError(st, err)
	at := time.Now()
	assert.Equal(st, first, read(false, "a", "b"))
	assert.Equal(st, first[:1], read(true, "a"))
	assert.Less(st, time.Since(at), 2*time.Second, "waited for the writer")
	require.NoError(st, tx.Rollback())

	st.Step("a note that fails still dates the new songs")
	_, err = store.db.ExecContext(ctx, "CREATE TRIGGER full BEFORE INSERT ON playlist_added BEGIN SELECT RAISE(ABORT, 'full'); END")
	require.NoError(st, err)
	got := read(false, "a", "c")
	assert.Equal(st, first[0], got[0])
	assert.GreaterOrEqual(st, got[1], first[0])
}
