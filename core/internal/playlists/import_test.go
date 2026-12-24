package playlists

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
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
	}}, source.Env{})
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
	svc, src := linkRig(t, source.Library{ID: "b", Name: "Beta", Enabled: true}, source.Library{ID: "a", Name: "Alpha", Enabled: false})
	index(t, svc.Libraries.Store(), "b", source.Track{ID: "indexed", Title: "From the index", Artist: "Idx", ArtistID: "UCidx", Duration: 9})
	path := write(t, "Road.csv", "Title,Artist,Album,URL\nIn file,Idx,,"+watch+"indexed\nTitle two,\"Ann, Bob\",Record,"+watch+"two\n,,,"+watch+"gone\nRadio,x,,https://radio.example/s\n")

	res, err := svc.Import(ctx, path, "")
	require.NoError(t, err)
	svc.Wait()

	assert.Equal(t, "Road", res.Playlist.Name)
	assert.Equal(t, 1, res.Missed)
	assert.Equal(t, []string{"https://radio.example/s"}, res.Unresolved)
	got, err := svc.Store.Get(ctx, res.Playlist.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"b:indexed", "b:two", "b:gone"}, ids(got.Tracks), "the disabled library takes nothing")
	assert.Equal(t, "From the index", got.Tracks[0].Title)
	// Completed afterwards in one request, which left the indexed track out.
	assert.Equal(t, [][]string{{"two", "gone"}}, src["b"].batches)
	assert.Equal(t, source.Track{Library: "b", ID: "two", Title: "Full two", Artist: "Ann", ArtistID: "UCann", Album: "Record", Duration: 200, CoverID: "art-two"}, got.Tracks[1])
	assert.Equal(t, source.Track{Library: "b", ID: "gone", Title: "gone", CoverID: "still-gone"}, got.Tracks[2], "what the service no longer has keeps the file's facts")
}

func TestImportCompletesInPacedBatches(t *testing.T) {
	ctx := context.Background()
	svc, src := linkRig(t, source.Library{ID: "a", Name: "A", Enabled: true})
	var b strings.Builder
	for i := range 120 {
		fmt.Fprintf(&b, "%st%d\n", watch, i)
	}
	res, err := svc.Import(ctx, write(t, "big.m3u", b.String()), "")
	require.NoError(t, err)
	svc.Wait()
	require.Len(t, src["a"].batches, 3)
	assert.Len(t, src["a"].batches[0], 50)
	got, err := svc.Store.Get(ctx, res.Playlist.ID)
	require.NoError(t, err)
	assert.Equal(t, "Full t119", got.Tracks[119].Title)

	src["a"].fail, src["a"].batches = true, nil
	_, err = svc.Import(ctx, write(t, "big.m3u", b.String()), "again")
	require.NoError(t, err)
	svc.Wait()
	assert.Len(t, src["a"].batches, 1, "a refusal ends the completion")
}

// Links that need a library fail the whole import rather than leave half a playlist.
func TestImportWithoutALibraryForTheLinks(t *testing.T) {
	ctx := context.Background()
	for name, libs := range map[string][]source.Library{
		"none":     nil,
		"disabled": {{ID: "a", Name: "A"}},
	} {
		svc, _ := linkRig(t, libs...)
		_, err := svc.Import(ctx, write(t, "p.m3u", "/music/x.flac\n"+watch+"one\n"), "")
		var code source.CodeError
		require.ErrorAs(t, err, &code, name)
		assert.Equal(t, "needsYouTubeMusic", code.Code, name)
		list, err := svc.Store.List(ctx)
		require.NoError(t, err)
		assert.Empty(t, list, name)
	}
}

// A zip is a backup whatever its name is.
func TestImportTellsABackupByContent(t *testing.T) {
	ctx := context.Background()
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
}
