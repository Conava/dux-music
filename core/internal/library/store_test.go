package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// What rereading, partial scans and removals leave in the database.
func TestScanningIntoTheStore(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context, s *Store)
	}{
		// A file reread after a tag write keeps its measurement; changed audio is
		// measured again.
		{"a reread keeps the measurement", func(t *testing.T, ctx context.Context, s *Store) {
			tests := []struct {
				name     string
				duration float64
				size     int64
				kept     bool
			}{
				{"tags rewritten", 200, 10_000_100, true},
				{"other length", 201, 10_000_100, false},
				{"other size", 200, 12_000_000, false},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					ctx := context.Background()
					s, err := Open(ctx, dbPath(t))
					require.NoError(t, err)
					defer s.Close()
					require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
					put := func(gen int64, tr IndexedTrack) {
						b, err := s.Begin(ctx, "l", gen)
						require.NoError(t, err)
						require.NoError(t, b.PutTrack(ctx, tr, ""))
						_, err = b.Finish(ctx)
						require.NoError(t, err)
					}
					tr := IndexedTrack{Path: "/m/a.flac", Size: 10_000_000, MTime: 1}
					tr.Library, tr.ID, tr.AlbumID, tr.ArtistID, tr.Duration = "l", "a", "al", "ar", 200
					put(1, tr)
					require.NoError(t, s.SetMeasured(ctx, "l", "a", &loudness.Result{Gain: -3, Silence: loudness.Silence{Start: 1, End: 2}}))
					tr.Size, tr.Duration, tr.MTime = tt.size, tt.duration, 2
					put(2, tr)
					_, ok := s.LoudnessGain(ctx, "l", "a")
					require.Equal(t, tt.kept, ok)
					pending, err := s.PendingMeasure(ctx, "l", true, 10)
					require.NoError(t, err)
					require.Equal(t, !tt.kept, len(pending) == 1)
				})
			}
		}},
		// An album shows the genre most of its tracks carry; the Genres page lists
		// albums by it.
		{"album genre", func(t *testing.T, ctx context.Context, s *Store) {
			tests := []struct {
				name   string
				genres []string
				want   string
			}{
				{"most common wins", []string{"A", "B", "A"}, "A"},
				{"empty tags ignored", []string{"", "", "B"}, "B"},
				{"no genre", []string{"", ""}, ""},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					ctx := context.Background()
					s, err := Open(ctx, dbPath(t))
					require.NoError(t, err)
					defer s.Close()
					require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
					b, err := s.Begin(ctx, "l", 1)
					require.NoError(t, err)
					for i, g := range tt.genres {
						tr := IndexedTrack{Path: fmt.Sprintf("/m/%d.flac", i)}
						tr.Library, tr.ID, tr.AlbumID, tr.ArtistID, tr.Genre = "l", fmt.Sprint(i), "al", "ar", g
						require.NoError(t, b.PutTrack(ctx, tr, ""))
					}
					_, err = b.Finish(ctx)
					require.NoError(t, err)
					al, err := s.Album(ctx, "l", "al")
					require.NoError(t, err)
					require.Equal(t, tt.want, al.Genre)
				})
			}
		}},
		{"album moves", func(t *testing.T, ctx context.Context, s *Store) {
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
			artists := []source.ArtistRef{{ID: "ar", Name: "Ar"}}
			gen := int64(0)
			// scan indexes the folder's one track and groups it into album.
			scan := func(album string) {
				gen++
				b, err := s.Begin(ctx, "l", gen)
				require.NoError(t, err)
				tr := IndexedTrack{Path: "/m/x/1.flac", AlbumArtists: artists}
				tr.Library, tr.ID, tr.AlbumID, tr.ArtistID = "l", "t", "a", "ar"
				require.NoError(t, b.PutTrack(ctx, tr, ""))
				tracks, err := b.FolderTracks(ctx, "/m/x")
				require.NoError(t, err)
				_, err = b.RegroupFolder(ctx, "/m/x", []AlbumGroup{{ID: album, Name: album, Artist: "Ar", Artists: artists, Tracks: tracks}})
				require.NoError(t, err)
				_, err = b.Finish(ctx)
				require.NoError(t, err)
			}
			moves := func() map[string]string {
				m, err := s.AlbumMoves(ctx, "l")
				require.NoError(t, err)
				return m
			}
			scan("a")
			assert.Empty(t, moves(), "a new track moves nothing")
			scan("b")
			scan("c")
			assert.Equal(t, map[string]string{"a": "c", "b": "c"}, moves())
			require.NoError(t, s.SetMark(ctx, "l", source.ItemAlbum, "c", new(true), nil))
			scan("a")
			assert.Equal(t, map[string]string{"b": "a", "c": "a"}, moves(), "a is an album again, its old move is over")
			got, err := s.Album(ctx, "l", "b")
			require.NoError(t, err)
			assert.Equal(t, "a", got.ID)
			assert.True(t, got.Favorite, "the favorite went along")
		}},
		// A scan of one path cleans up after what it touched, and only that.
		{"no orphans", func(t *testing.T, ctx context.Context, s *Store) {
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
			track := func(path, album, artist, albumArtist string, feat ...string) IndexedTrack {
				tr := IndexedTrack{Path: path, MTime: 1}
				tr.ID, tr.Title, tr.Album, tr.AlbumID, tr.AlbumArtist, tr.ArtistID, tr.Artist = path, path, album, album, albumArtist, albumArtist, artist
				tr.Artists = []source.ArtistRef{{ID: artist, Name: artist}}
				for _, f := range feat {
					tr.Artists = append(tr.Artists, source.ArtistRef{ID: f, Name: f})
				}
				tr.AlbumArtists = []source.ArtistRef{{ID: albumArtist, Name: albumArtist}}
				return tr
			}
			rows := func(q string) (out []string) {
				r, err := s.db.QueryContext(ctx, q)
				require.NoError(t, err)
				defer r.Close()
				for r.Next() {
					var v string
					require.NoError(t, r.Scan(&v))
					out = append(out, v)
				}
				require.NoError(t, r.Err())
				return out
			}
			b, err := s.Begin(ctx, "l", 1)
			require.NoError(t, err)
			for _, tr := range []IndexedTrack{
				track("/m/a", "First", "Ann", "Ann", "Guest"),
				track("/m/b", "Second", "Bo", "Various"),
				track("/m/c", "Third", "Cid", "Cid"),
			} {
				require.NoError(t, b.PutTrack(ctx, tr, ""))
			}
			_, err = b.Finish(ctx)
			require.NoError(t, err)

			// a is retagged and b is deleted; c is out of scope.
			b, err = s.Begin(ctx, "l", 2)
			require.NoError(t, err)
			require.NoError(t, b.PutTrack(ctx, track("/m/a", "New", "Dee", "Dee"), ""))
			removed, err := b.Finish(ctx, "/m/a", "/m/b")
			require.NoError(t, err)
			assert.Equal(t, 1, removed)

			assert.Equal(t, []string{"New", "Third"}, rows("SELECT id FROM albums ORDER BY id"))
			assert.Equal(t, []string{"Cid", "Dee"}, rows("SELECT id FROM artists ORDER BY id"))
			assert.Equal(t, []string{"album New", "album Third", "track /m/a", "track /m/c"},
				rows("SELECT kind || ' ' || item_id FROM item_artists ORDER BY 1"))
		}},
		// A polled folder compares its files against its own tracks only, without
		// those of a folder that merely shares its name prefix or another library.
		{"file stamps of one folder", func(t *testing.T, ctx context.Context, s *Store) {
			for _, id := range []string{"l", "m"} {
				require.NoError(t, s.AddLibrary(ctx, source.Library{ID: id, Kind: "local", Name: id, Enabled: true}))
			}
			put := func(lib string, paths ...string) {
				b, err := s.Begin(ctx, lib, 1)
				require.NoError(t, err)
				for i, p := range paths {
					tr := IndexedTrack{Path: p, Size: int64(10 + i), MTime: int64(100 + i)}
					tr.Library, tr.ID, tr.AlbumID, tr.ArtistID = lib, p, "al", "ar"
					require.NoError(t, b.PutTrack(ctx, tr, ""))
				}
				_, err = b.Finish(ctx)
				require.NoError(t, err)
			}
			put("l", "/m/a.flac", "/m/sub/b.flac", "/m2/c.flac", "/m")
			put("m", "/m/d.flac")
			_, err := s.MarkMissing(ctx, "l", "/m/sub")
			require.NoError(t, err)

			got, err := s.FileStampsUnder(ctx, "l", "/m")
			require.NoError(t, err)
			assert.Equal(t, map[string][2]int64{"/m": {13, 103}, "/m/a.flac": {10, 100}, "/m/sub/b.flac": {-1, 101}}, got)
		}},
		{"removal deletes only its covers", func(t *testing.T, ctx context.Context, s *Store) {
			cache := t.TempDir()
			m := NewManager(s, source.Registry{}, source.Env{CacheDir: cache, Secrets: sinkSecrets{}})
			t.Cleanup(m.Close)
			file := func(parts ...string) string {
				p := filepath.Join(append([]string{cache}, parts...)...)
				require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
				require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
				return p
			}
			mine, other, outside := file("covers", "lib", "a.jpg"), file("covers", "other", "a.jpg"), file("audio", "a")
			// A damaged database must not turn an id into a path.
			for _, id := range []string{"lib", "..", "../audio", "."} {
				require.NoError(t, s.AddLibrary(ctx, source.Library{ID: id, Kind: "fake", Name: id}))
				require.NoError(t, m.Remove(ctx, id))
			}
			assert.NoDirExists(t, filepath.Dir(mine))
			assert.FileExists(t, other)
			assert.FileExists(t, outside)
		}},
		{"a refresh asks once", func(t *testing.T, ctx context.Context, s *Store) {
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "lib", Kind: "fake", Name: "Lib", Enabled: true}))
			src := counting{library: new(atomic.Int32), track: new(atomic.Int32)}
			m := NewManager(s, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return src, nil }}, source.Env{})
			t.Cleanup(m.Close)
			require.NoError(t, m.Load(ctx))
			// Publishing the finished start asks the library too.
			require.Eventually(t, func() bool {
				m.mu.RLock()
				defer m.mu.RUnlock()
				return m.reported["lib"] != ""
			}, testenv.Wait, time.Millisecond)
			require.NoError(t, s.AddServerTrack(ctx, "lib", source.Track{ID: "a", Title: "Fresh"}))
			src.library.Store(0)

			tracks := []source.Track{
				{Library: "lib", ID: "a", Title: "Old"},
				{Library: "lib", ID: "b", Title: "Kept"},
				{Library: "lib", ID: "a", Title: "Old"},
				{Library: "none", ID: "c", Title: "Lost"},
			}
			m.Refresh(ctx, tracks)

			var got []string
			for _, t := range tracks {
				got = append(got, t.Title+": "+t.UnavailableCode)
			}
			assert.Equal(t, []string{"Fresh: " + CodeFolderMissing, "Kept: " + CodeFolderMissing, "Fresh: " + CodeFolderMissing, "Lost: " + libraryOff.Code}, got)
			assert.EqualValues(t, 1, src.library.Load())
			assert.Zero(t, src.track.Load(), "the reason comes before any track's")
		}},
		// Live results read the app's hearts in batches; ids past a batch's end
		// count as much as the first.
		{"marks across batches", func(t *testing.T, ctx context.Context, _ *Store) {
			s := serverStore(t)
			on, off := true, false
			ids := make([]string, 1201)
			for i := range ids {
				ids[i] = fmt.Sprintf("t%04d", i)
			}
			for _, i := range []int{0, 499, 500, 1000, 1200} {
				require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, ids[i], &on, nil))
			}
			require.NoError(t, s.SetMark(ctx, "srv", source.ItemTrack, ids[7], &off, nil))
			require.NoError(t, s.SetMark(ctx, "srv", source.ItemAlbum, ids[8], &on, nil))

			got, err := s.FavoriteMarks(ctx, "srv", source.ItemTrack, ids)
			require.NoError(t, err)
			assert.Equal(t, map[string]bool{"t0000": true, "t0499": true, "t0500": true, "t1000": true, "t1200": true}, got)

			got, err = s.FavoriteMarks(ctx, "srv", source.ItemTrack, nil)
			require.NoError(t, err)
			assert.Empty(t, got)
			_, err = s.FavoriteMarks(ctx, "srv", "playlist", ids)
			assert.Error(t, err)
		}},
		{"compacting returns space", func(t *testing.T, ctx context.Context, _ *Store) {
			s := testenv.NewSteps(t)
			path := filepath.Join(t.TempDir(), "x.db")
			db, err := OpenDB(ctx, path, []string{"CREATE TABLE t (a)"})
			require.NoError(s, err)
			defer db.Close()
			require.Equal(s, 1, pragma(s.T, db.DB, "synchronous"))
			// OpenDB's own compaction would otherwise shrink the file before it is measured.
			db.bg.Wait()
			var mode int
			require.NoError(s, db.QueryRow(autoVacuumQuery).Scan(&mode))
			require.Equal(s, 2, mode)
			emptyWAL := func() {
				wal, err := os.Stat(path + "-wal")
				require.NoError(s, err)
				require.Zero(s, wal.Size())
			}

			s.Step("deleted pages leave the file and the WAL")
			fill(s.T, db.DB, 500)
			_, err = db.Exec("DELETE FROM junk")
			require.NoError(s, err)
			require.Greater(s, pragma(s.T, db.DB, "freelist_count"), 100)
			before, _ := os.Stat(path)
			require.NoError(s, db.Compact(ctx))
			after, _ := os.Stat(path)
			require.Equal(s, 0, pragma(s.T, db.DB, "freelist_count"))
			require.Less(s, after.Size(), before.Size()/10)
			emptyWAL()

			s.Step("calls at once all empty the WAL")
			for range 5 {
				fill(s.T, db.DB, 50)
				_, err = db.Exec("DELETE FROM junk")
				require.NoError(s, err)
				var wg sync.WaitGroup
				errs := make([]error, 4)
				for i := range errs {
					wg.Go(func() { errs[i] = db.Compact(ctx) })
				}
				wg.Wait()
				for _, err := range errs {
					require.NoError(s, err)
				}
				emptyWAL()
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { s.Close() })
			tt.run(t, ctx, s)
		})
	}
}

// What the store answers.
func TestStoreQueries(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context, s *Store)
	}{
		// With the built-in player, a file in a format only mpv plays can't play,
		// in lists and for the queue; with mpv everything plays.
		{"formats only mpv plays", func(t *testing.T, ctx context.Context, s *Store) {
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
			b, err := s.Begin(ctx, "l", 1)
			require.NoError(t, err)
			for id, path := range map[string]string{"flac": "/m/a.FLAC", "m4a": "/m/b.m4a"} {
				tr := IndexedTrack{Path: path}
				tr.Library, tr.ID, tr.AlbumID, tr.ArtistID = "l", id, "al", "ar"
				require.NoError(t, b.PutTrack(ctx, tr, ""))
			}
			_, err = b.Finish(ctx)
			require.NoError(t, err)

			for _, tt := range []struct {
				playable []string
				want     map[string]string
			}{
				{nil, map[string]string{"flac": "", "m4a": ""}},
				{[]string{"flac", "mp3"}, map[string]string{"flac": "", "m4a": CodeNeedsMPV}},
			} {
				s.SetPlayable(tt.playable)
				for id, code := range tt.want {
					require.Equal(t, code, s.TrackReason(ctx, "l", id).Code, "%s with %v", id, tt.playable)
					got, err := s.Track(ctx, "l", id)
					require.NoError(t, err)
					require.Equal(t, code, got.UnavailableCode, "%s listed with %v", id, tt.playable)
				}
			}
		}},
		// A scan writing its batch must not stall lookups: playback asks the index
		// on its loop while a big library is scanned.
		{"reads don't wait for a scan", func(t *testing.T, ctx context.Context, s *Store) {
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))

			b, err := s.Begin(ctx, "l", 1)
			require.NoError(t, err)
			tr := IndexedTrack{Path: "/m/a.flac"}
			tr.Library, tr.ID, tr.AlbumID, tr.ArtistID = "l", "a", "al", "ar"
			require.NoError(t, b.PutTrack(ctx, tr, ""))

			done := make(chan error, 1)
			go func() {
				_, err := s.Libraries(ctx)
				done <- err
			}()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(2 * time.Second):
				b.Abort()
				t.Fatal("a read waited for the scan's batch")
			}
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			got, err := s.Track(ctx, "l", "a")
			require.NoError(t, err)
			require.Equal(t, "/m/a.flac", got.Path)
		}},
		{"similar tracks", func(t *testing.T, ctx context.Context, s *Store) {
			for _, id := range []string{"l", "m"} {
				require.NoError(t, s.AddLibrary(ctx, source.Library{ID: id, Kind: "local", Name: id, Enabled: true}))
			}
			ref := func(ids ...string) []source.ArtistRef {
				var out []source.ArtistRef
				for _, id := range ids {
					out = append(out, source.ArtistRef{ID: id, Name: id})
				}
				return out
			}
			put := func(b *Batch, lib, id, genre string, artists, albumArtists []string) {
				tr := IndexedTrack{Path: "/" + lib + "/" + id + ".flac"}
				tr.Library, tr.ID, tr.AlbumID, tr.ArtistID, tr.Genre = lib, id, "al-"+id, artists[0], genre
				tr.Artists = ref(artists...)
				tr.AlbumArtists = ref(albumArtists...)
				require.NoError(t, b.PutTrack(ctx, tr, ""))
			}
			b, err := s.Begin(ctx, "l", 1)
			require.NoError(t, err)
			put(b, "l", "1", "Rock", []string{"a", "b"}, []string{"a", "b"}) // b shares a track and an album
			put(b, "l", "2", "rock", []string{"a", "c"}, []string{"a"})
			put(b, "l", "3", "Jazz", []string{"b"}, []string{"b"})
			put(b, "l", "4", "Jazz", []string{"d"}, []string{"d"})
			put(b, "l", "5", "Rock", []string{"a", "b", "e"}, []string{"a"}) // e shares one item with both a and b
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			// Same ids in another library must never leak in.
			b, err = s.Begin(ctx, "m", 1)
			require.NoError(t, err)
			put(b, "m", "1", "Rock", []string{"a", "z"}, []string{"a"})
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			_, err = s.db.ExecContext(ctx, "UPDATE tracks SET missing = 1 WHERE library_id = 'l' AND id = '5'")
			require.NoError(t, err)

			ids := func(ts []source.Track) []string {
				out := []string{}
				for _, t := range ts {
					out = append(out, t.ID)
				}
				return out
			}
			byA, err := s.TracksByArtists(ctx, "l", []string{"b"}, 10)
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"1", "3"}, ids(byA), "a featured artist counts; missing and other libraries don't")
			byA, err = s.TracksByArtists(ctx, "l", []string{"c", "d"}, 10)
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"2", "4"}, ids(byA))
			byA, err = s.TracksByArtists(ctx, "l", []string{"a", "b"}, 2)
			require.NoError(t, err)
			require.Len(t, byA, 2)

			col, err := s.Collaborators(ctx, "l", []string{"a"}, 10)
			require.NoError(t, err)
			// b: track 1, album 1, track 5; e: track 5; c: track 2.
			require.Equal(t, []Collaborator{{"b", 3}, {"c", 1}, {"e", 1}}, col)
			col, err = s.Collaborators(ctx, "l", []string{"a", "b"}, 10)
			require.NoError(t, err)
			for _, c := range col {
				require.NotContains(t, []string{"a", "b"}, c.ID)
			}
			require.Equal(t, 1, col[0].Count, "an item with both seeds counts once")
			col, err = s.Collaborators(ctx, "l", []string{"a"}, 1)
			require.NoError(t, err)
			require.Equal(t, []Collaborator{{"b", 3}}, col)

			g, err := s.TracksByGenre(ctx, "l", "ROCK", 10)
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"1", "2"}, ids(g), "missing and other libraries don't count")
			g, err = s.TracksByGenre(ctx, "l", "rock", 1)
			require.NoError(t, err)
			require.Len(t, g, 1)

			// More matches than the limit: calls must not keep returning one slice.
			b, err = s.Begin(ctx, "m", 2)
			require.NoError(t, err)
			for i := range 50 {
				put(b, "m", fmt.Sprintf("x%d", i), "Pop", []string{"q"}, []string{"q"})
			}
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			seenA, seenG := map[string]bool{}, map[string]bool{}
			for range 5 {
				byA, err = s.TracksByArtists(ctx, "m", []string{"q"}, 10)
				require.NoError(t, err)
				for _, id := range ids(byA) {
					seenA[id] = true
				}
				g, err = s.TracksByGenre(ctx, "m", "pop", 10)
				require.NoError(t, err)
				for _, id := range ids(g) {
					seenG[id] = true
				}
			}
			require.Greater(t, len(seenA), 10, "artist pool is a random slice")
			require.Greater(t, len(seenG), 10, "genre pool is a random slice")
		}},
		{"tracks by genre", func(t *testing.T, ctx context.Context, s *Store) {
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
			b, err := s.Begin(ctx, "l", 1)
			require.NoError(t, err)
			for id, genre := range map[string]string{"1": "Rock; Pop", "2": "rock", "3": "Rockabilly", "4": "Électro; Rock", "5": ""} {
				tr := IndexedTrack{Path: "/m/" + id + ".flac"}
				tr.Library, tr.ID, tr.AlbumID, tr.ArtistID, tr.Genre = "l", id, "al", "ar", genre
				require.NoError(t, b.PutTrack(ctx, tr, ""))
			}
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			for _, tt := range []struct {
				genre string
				want  []string
			}{
				{"Rock", []string{"1", "2", "4"}},
				{"POP", []string{"1"}},
				{"electro", []string{"4"}},
				{"Rock; Pop", []string{}},
			} {
				got, err := s.TracksByGenre(ctx, "l", tt.genre, 10)
				require.NoError(t, err)
				ids := []string{}
				for _, tr := range got {
					ids = append(ids, tr.ID)
				}
				assert.ElementsMatch(t, tt.want, ids, tt.genre)
			}
		}},
		// Path lookups seek in the (library_id, path) index instead of reading every
		// track of the library.
		{"path lookups use the index", func(t *testing.T, ctx context.Context, s *Store) {
			rows, err := s.db.Query("EXPLAIN QUERY PLAN SELECT path FROM tracks WHERE "+under+" AND library_id = ?2", "/m/a", "l")
			require.NoError(t, err)
			defer rows.Close()
			var plan []string
			for rows.Next() {
				var a, b, c int
				var detail string
				require.NoError(t, rows.Scan(&a, &b, &c, &detail))
				plan = append(plan, detail)
			}
			require.NoError(t, rows.Err())
			assert.Contains(t, strings.Join(plan, "\n"), "path>? AND path<?")
		}},
		// A server's disc titles come with its albums; its tracks come without them.
		{"disc titles", func(t *testing.T, ctx context.Context, s *Store) {
			require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "subsonic", Name: "L", Enabled: true}))
			track := source.Track{ID: "t", Title: "T", AlbumID: "al", Album: "A", DiscNo: 2}
			walk := func(titles map[int]string) {
				b := s.BeginCatalog("l", 1, 0)
				require.NoError(t, b.PutServerAlbum(ctx, source.Album{ID: "al", Name: "A", ReleaseType: "ep", OriginalYear: 1977, DiscTitles: titles}, false))
				require.NoError(t, b.PutServerTrack(ctx, track, false))
				_, err := b.Finish(ctx)
				require.NoError(t, err)
			}
			title := func() string {
				a, err := s.Album(ctx, "l", "al")
				require.NoError(t, err)
				assert.Equal(t, "ep", a.ReleaseType)
				assert.Equal(t, 1977, a.OriginalYear)
				require.Len(t, a.Tracks, 1)
				return a.Tracks[0].DiscTitle
			}
			walk(map[int]string{2: "Outtakes"})
			assert.Equal(t, "Outtakes", title())
			require.NoError(t, s.AddServerTrack(ctx, "l", track))
			assert.Equal(t, "Outtakes", title(), "a track stored alone keeps it")
			walk(map[int]string{})
			assert.Empty(t, title(), "the server dropped it")
		}},
		{"songs name every artist", func(t *testing.T, ctx context.Context, s *Store) {
			for _, lib := range []string{"l", "other"} {
				require.NoError(t, s.AddLibrary(ctx, source.Library{ID: lib, Kind: "local", Name: lib, Enabled: true}))
			}
			duet := []source.ArtistRef{{ID: "a", Name: "Ann"}, {ID: "b", Name: "Bo"}}
			b, err := s.Begin(ctx, "l", 1)
			require.NoError(t, err)
			for id, artists := range map[string][]source.ArtistRef{"both": duet, "gone": duet[:1]} {
				tr := IndexedTrack{Path: "/m/" + id}
				tr.Library, tr.ID, tr.Title, tr.AlbumID, tr.Artists = "l", id, id, "al", artists
				tr.Artist, tr.ArtistID, tr.AlbumArtist = "Ann", "a", "Ann"
				require.NoError(t, b.PutTrack(ctx, tr, ""))
			}
			_, err = b.Finish(ctx)
			require.NoError(t, err)
			_, err = s.db.ExecContext(ctx, "UPDATE tracks SET missing = 1 WHERE id = 'gone'")
			require.NoError(t, err)

			got, err := s.Songs(ctx, "l")
			require.NoError(t, err)
			assert.Equal(t, []source.Track{{Library: "l", ID: "both", Title: "both", Artist: "Ann", ArtistID: "a", Artists: duet}}, got)
			none, err := s.Songs(ctx, "other")
			require.NoError(t, err)
			assert.Empty(t, none)
		}},
		// Walking the library once per album takes a minute with 50,000 tracks.
		{"album tags", func(t *testing.T, ctx context.Context, s *Store) {
			rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+albumTags+"library_id = ?1 AND id IN (SELECT value FROM json_each(?2))", "l", "[]")
			require.NoError(t, err)
			defer rows.Close()
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
				if strings.Contains(detail, " t ") {
					plan = append(plan, detail)
				}
			}
			require.NoError(t, rows.Err())
			require.Len(t, plan, 2, "the value and the EXISTS subquery")
			for _, step := range plan {
				assert.Contains(t, step, "tracks_album")
			}
		}},
		{"which data belongs to another server", func(t *testing.T, ctx context.Context, s *Store) {
			yt := func(c map[string]any) source.Library { return source.Library{Kind: "ytmusic", Config: c} }
			server := func(url, user string) source.Library {
				return source.Library{Kind: "subsonic", Config: map[string]any{"url": url, "username": user}}
			}
			for name, c := range map[string]struct {
				a, b  source.Library
				other bool
			}{
				"index 0 written later":    {yt(map[string]any{"username": "me", "accountIndex": 0.0, "accountPage": ""}), yt(map[string]any{"username": "me"}), false},
				"username learned later":   {yt(map[string]any{"username": "@me", "accountKey": "k"}), yt(map[string]any{"accountKey": "k"}), false},
				"handle changed, same key": {yt(map[string]any{"username": "@new", "accountKey": "k"}), yt(map[string]any{"username": "@old", "accountKey": "k", "accountIndex": 1.0}), false},
				"another key":              {yt(map[string]any{"accountKey": "k"}), yt(map[string]any{"accountKey": "l"}), true},
				"another index":            {yt(map[string]any{}), yt(map[string]any{"accountIndex": 1.0}), true},
				"slash at the end":         {server("https://m.example", "me"), server("https://m.example/", "me"), false},
				"another user":             {server("https://m.example", "me"), server("https://m.example", "her"), true},
				"a key, then a user":       {server("https://m.example", ""), server("https://m.example", "her"), true},
				"a user, then a key":       {server("https://m.example", "her"), server("https://m.example", ""), true},
				"a key on both":            {server("https://m.example", ""), server("https://m.example", ""), false},
				"another server":           {server("https://m.example", "me"), server("https://n.example", "me"), true},
			} {
				t.Run(name, func(t *testing.T) { assert.Equal(t, c.other, OtherData(c.a, c.b)) })
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s, err := Open(ctx, dbPath(t))
			require.NoError(t, err)
			t.Cleanup(func() { s.Close() })
			tt.run(t, ctx, s)
		})
	}
}

// Loose files without album tags are one album, however many there are.
func TestAFolderOfManyLooseFilesGroups(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, s.AddLibrary(ctx, source.Library{ID: "l", Kind: "local", Name: "L", Enabled: true}))
	b, err := s.Begin(ctx, "l", 1)
	require.NoError(t, err)
	tracks := make([]FolderTrack, 40_000)
	for i := range tracks {
		tracks[i] = FolderTrack{ID: fmt.Sprint(i), AlbumID: "a", From: "old"}
	}
	artists := []source.ArtistRef{{ID: "ar", Name: "Ar"}}
	_, err = b.RegroupFolder(ctx, "/m", []AlbumGroup{{ID: "al", Name: "Al", Artist: "Ar", Artists: artists, Tracks: tracks}})
	require.NoError(t, err)
	b.Abort()
}
