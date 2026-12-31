package playlists

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// linkSource knows links of the made-up "v:<id>" service and describes
// tracks in batches.
type linkSource struct {
	lib source.Library

	mu      sync.Mutex
	batches [][]string
	fail    bool
}

func (s *linkSource) Library() source.Library { return s.lib }
func (s *linkSource) Track(context.Context, string) (source.Track, error) {
	return source.Track{}, errors.New("a request per track")
}
func (s *linkSource) StreamURL(context.Context, string) (string, error) { return "", nil }
func (s *linkSource) Close() error                                      { return nil }
func (s *linkSource) LinkedCover(string) (string, bool)                 { return "", false }

func (s *linkSource) LinkedTrack(link string) (source.Track, bool) {
	id, ok := strings.CutPrefix(link, watch)
	if !ok {
		return source.Track{}, false
	}
	return source.Track{ID: id, CoverID: "still-" + id}, true
}

func (s *linkSource) TracksByID(_ context.Context, ids []string) ([]source.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, ids)
	if s.fail {
		return nil, source.ErrRateLimited
	}
	var out []source.Track
	for _, id := range ids {
		if id == "gone" {
			continue
		}
		out = append(out, source.Track{ID: id, Title: "Full " + id, Artist: "Ann", ArtistID: "UCann", Duration: 200, CoverID: "art-" + id})
	}
	return out, nil
}

// linkRig is a service over the given libraries, each a linkSource.
func linkRig(t *testing.T, libs ...source.Library) (*Service, map[string]*linkSource) {
	t.Helper()
	ctx := context.Background()
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	sources := map[string]*linkSource{}
	for _, l := range libs {
		l.Kind = "fake"
		require.NoError(t, store.AddLibrary(ctx, l))
		sources[l.ID] = &linkSource{lib: l}
	}
	m := library.NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return sources[l.ID], nil
	}}, source.Env{}, local.Files{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	svc := &Service{Store: testStore(t), Libraries: m, Publish: func(string, any) {}, Ctx: ctx,
		Unclaimed: func(link string) error {
			if strings.HasPrefix(link, watch) {
				return source.CodeError{Code: "needsYouTubeMusic", Message: "add a YouTube Music library first"}
			}
			return nil
		}}
	return svc, sources
}

func write(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
	return path
}

func index(t *testing.T, store *library.Store, lib string, tracks ...source.Track) {
	t.Helper()
	ctx := context.Background()
	b, err := store.Begin(ctx, lib, 1)
	require.NoError(t, err)
	for _, tr := range tracks {
		tr.Library = lib
		require.NoError(t, b.PutTrack(ctx, library.IndexedTrack{Track: tr}, ""))
	}
	_, err = b.Finish(ctx)
	require.NoError(t, err)
}

func TestImportOfLinks(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	svc, src := linkRig(s.T, source.Library{ID: "b", Name: "Beta", Enabled: true}, source.Library{ID: "a", Name: "Alpha", Enabled: false})

	s.Step("indexed tracks come from the index, the rest is completed in one request")
	index(s.T, svc.Libraries.Store(), "b", source.Track{ID: "indexed", Title: "From the index", Artist: "Idx", ArtistID: "UCidx", Duration: 9})
	path := write(s.T, "Road.csv", "Title,Artist,Album,URL\nIn file,Idx,,"+watch+"indexed\nTitle two,\"Ann, Bob\",Record,"+watch+"two\n,,,"+watch+"gone\nRadio,x,,https://radio.example/s\n")
	res, err := svc.Import(ctx, path, "")
	require.NoError(s, err)
	svc.Wait()
	assert.Equal(s, "Road", res.Playlist.Name)
	assert.Equal(s, 1, res.Missed)
	assert.Equal(s, []string{"https://radio.example/s"}, res.Unresolved)
	got, err := svc.Store.Get(ctx, res.Playlist.ID)
	require.NoError(s, err)
	assert.Equal(s, []string{"b:indexed", "b:two", "b:gone"}, ids(got.Tracks), "the disabled library takes nothing")
	assert.Equal(s, "From the index", got.Tracks[0].Title)
	assert.Equal(s, [][]string{{"two", "gone"}}, src["b"].batches)
	assert.NotZero(s, got.Tracks[1].PlaylistAddedAt)
	got.Tracks[1].PlaylistAddedAt, got.Tracks[2].PlaylistAddedAt = 0, 0
	assert.Equal(s, source.Track{Library: "b", ID: "two", Title: "Full two", Artist: "Ann", ArtistID: "UCann", Album: "Record", Duration: 200, CoverID: "art-two"}, got.Tracks[1])
	assert.Equal(s, source.Track{Library: "b", ID: "gone", Title: "gone", CoverID: "still-gone"}, got.Tracks[2], "what the service no longer has keeps the file's facts")

	s.Step("a long list is completed in batches, which a refusal ends")
	var b strings.Builder
	for i := range 120 {
		fmt.Fprintf(&b, "%st%d\n", watch, i)
	}
	src["b"].batches = nil
	res, err = svc.Import(ctx, write(s.T, "big.m3u", b.String()), "")
	require.NoError(s, err)
	svc.Wait()
	require.Len(s, src["b"].batches, 3)
	assert.Len(s, src["b"].batches[0], 50)
	got, err = svc.Store.Get(ctx, res.Playlist.ID)
	require.NoError(s, err)
	assert.Equal(s, "Full t119", got.Tracks[119].Title)
	src["b"].fail, src["b"].batches = true, nil
	_, err = svc.Import(ctx, write(s.T, "big.m3u", b.String()), "again")
	require.NoError(s, err)
	svc.Wait()
	assert.Len(s, src["b"].batches, 1)

	s.Step("the window reloads a filled playlist now and then, not after every batch")
	var tracks []source.Track
	for i := range 12 * batchSize {
		tracks = append(tracks, source.Track{Library: "b", ID: fmt.Sprintf("t%d", i)})
	}
	p, err := svc.Store.Create(ctx, "Long", tracks)
	require.NoError(s, err)
	told := 0
	svc.Publish = func(string, any) { told++ }
	src["b"].fail, src["b"].batches = false, nil
	svc.CompleteNow(ctx, p.ID)
	require.Len(s, src["b"].batches, 12)
	assert.Equal(s, 2, told)
}

// A file of nothing but links needs a library for them; one with other
// entries imports those and counts the links as missed. A zip is a backup
// whatever its name is, and only a regular file is read.
func TestWhatAFileImportNeeds(t *testing.T) {
	ctx := context.Background()
	for name, libs := range map[string][]source.Library{
		"no library for the links": nil,
		"a disabled library":       {{ID: "a", Name: "A"}},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := linkRig(t, libs...)
			_, err := svc.Import(ctx, write(t, "p.m3u", watch+"one\n"+watch+"two\n"), "")
			var code source.CodeError
			require.ErrorAs(t, err, &code)
			assert.Equal(t, "needsYouTubeMusic", code.Code)
			list, err := svc.Store.List(ctx)
			require.NoError(t, err)
			assert.Empty(t, list)

			// a WAV file without samples: enough to be a loose track
			file := write(t, "local.wav", "RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
			res, err := svc.Import(ctx, write(t, "mixed.m3u", file+"\n"+watch+"one\n"), "")
			require.NoError(t, err)
			assert.Equal(t, 1, res.Missed)
			assert.Equal(t, 1, res.Playlist.TrackCount)
		})
	}
	t.Run("a backup by its content", func(t *testing.T) {
		svc, _ := linkRig(t)
		var asked string
		svc.Backup = func(_ context.Context, path string) (BackupSummary, error) {
			asked = path
			return BackupSummary{Playlists: 2}, nil
		}
		path := write(t, "Metrolist.m3u", "PK\x03\x04rest")
		res, err := svc.Import(ctx, path, "")
		require.NoError(t, err)
		assert.Equal(t, path, asked)
		assert.Equal(t, &BackupSummary{Playlists: 2}, res.Backup)
		assert.Nil(t, res.Playlist)
	})
	t.Run("a FIFO fails at once", func(t *testing.T) {
		fifo := filepath.Join(t.TempDir(), "pipe.m3u")
		require.NoError(t, syscall.Mkfifo(fifo, 0o600))
		svc, _ := linkRig(t)
		_, err := svc.Import(ctx, fifo, "")
		assert.Error(t, err)
	})
}

func TestFillAndReplace(t *testing.T) {
	ctx := context.Background()
	svc, _ := linkRig(t)
	p, err := svc.Store.Create(ctx, "P", []source.Track{{Library: "a", ID: "one"}, {Library: "a", ID: "two"}})
	require.NoError(t, err)
	stamp := func() int64 {
		got, err := svc.Store.Get(ctx, p.ID)
		require.NoError(t, err)
		return got.Updated
	}
	_, err = svc.Store.db.ExecContext(ctx, "UPDATE playlists SET updated = 1")
	require.NoError(t, err)

	for _, tc := range []struct {
		name, title string
		changed     bool
	}{{"nothing matches", "", false}, {"the same again", "", false}, {"one changes", "Two", true}} {
		name := tc.name
		changed, err := svc.Store.Fill(ctx, p.ID, func(tr source.Track) (source.Track, bool) {
			if tr.ID != "two" || name == "nothing matches" {
				return tr, false
			}
			tr.Title = tc.title
			return tr, true
		})
		require.NoError(t, err)
		assert.Equal(t, tc.changed, changed, name)
		assert.Equal(t, int64(1), stamp(), name)
	}

	full := []source.Track{{Library: "a", ID: "one"}, {Library: "a", ID: "two"}, {Library: "a", ID: "three"}}
	for name, tc := range map[string]struct {
		had      []string
		replaced bool
	}{"edited since": {[]string{"one"}, false}, "as imported": {[]string{"one", "two"}, true}} {
		replaced, err := svc.Store.Replace(ctx, p.ID, tc.had, full)
		require.NoError(t, err)
		assert.Equal(t, tc.replaced, replaced, name)
	}
	got, err := svc.Store.Get(ctx, p.ID)
	require.NoError(t, err)
	assert.Len(t, got.Tracks, 3)

	_, err = svc.Store.Fill(ctx, "gone", func(tr source.Track) (source.Track, bool) { return tr, false })
	assert.ErrorIs(t, err, source.ErrNotFound)
}
