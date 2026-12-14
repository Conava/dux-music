package saverules

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/Conava/dux-player/core/internal/library"
	"github.com/Conava/dux-player/core/internal/source"
)

// fake is a library with FormatStream: opus as the WebM fixture, AAC as the
// fragmented MP4 fixture.
type fake struct {
	lib source.Library
	cat *catalog
}

type catalog struct {
	mu      sync.Mutex
	url     string
	cover   string
	tracks  map[string]source.Track
	favs    []string
	albums  map[string][]string
	broken  map[string]bool
	hits    map[string]int
	streams map[string]string
	refused map[string]bool
}

func (c *catalog) list(ids []string) []source.Track {
	var out []source.Track
	for _, id := range ids {
		out = append(out, c.tracks[id])
	}
	return out
}

func (f *fake) Library() source.Library { return f.lib }
func (f *fake) Close() error            { return nil }
func (f *fake) Track(_ context.Context, id string) (source.Track, error) {
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	t, ok := f.cat.tracks[id]
	if !ok {
		return t, source.ErrNotFound
	}
	t.Library = f.lib.ID
	return t, nil
}
func (f *fake) StreamURL(context.Context, string) (string, error) { return "", nil }
func (f *fake) FormatStreamURL(_ context.Context, id, format string) (string, string, error) {
	f.cat.mu.Lock()
	refused := f.cat.refused[id]
	f.cat.mu.Unlock()
	if refused {
		return "", "", source.ErrStreamRefused
	}
	container := map[string]string{source.FormatOpus: "webm", source.FormatAAC: "mp4"}[format]
	return f.cat.url + "/" + format + "/" + id, container, nil
}
func (f *fake) Favorites(context.Context) (source.SearchResult, error) {
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	return source.SearchResult{Tracks: f.cat.list(f.cat.favs)}, nil
}
func (f *fake) Ping(context.Context) (source.ServerInfo, error)         { return source.ServerInfo{}, nil }
func (f *fake) SetFavorite(context.Context, string, string, bool) error { return nil }
func (f *fake) Cover(context.Context, string, int) (string, error)      { return f.cat.cover, nil }
func (f *fake) Artists(context.Context) ([]source.Artist, error)        { return nil, nil }
func (f *fake) Albums(context.Context, string) ([]source.Album, error)  { return nil, nil }
func (f *fake) Album(_ context.Context, id string) (source.Album, error) {
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	return source.Album{ID: id, Name: "Album " + id, Tracks: f.cat.list(f.cat.albums[id])}, nil
}
func (f *fake) Search(context.Context, string, int) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}

type noSecrets struct{}

func (noSecrets) Get(string, string) (string, error) { return "", nil }
func (noSecrets) Set(string, string, string) error   { return nil }
func (noSecrets) Delete(string) error                { return nil }

type env struct {
	r       *Runner
	cat     *catalog
	lib     string
	plain   string
	folder  string
	cfgDir  string
	dataDir string

	mu     sync.Mutex
	events []map[string]any
}

func fixture(t *testing.T, path string) string {
	t.Helper()
	p, err := filepath.Abs(path)
	require.NoError(t, err)
	_, err = os.Stat(p)
	require.NoError(t, err)
	return p
}

func track(id, title string, no int) source.Track {
	return source.Track{ID: id, Title: title, Artist: "Band", Album: "Record", AlbumID: "A1", TrackNo: no, Year: 2020, Genre: "Rock", CoverID: "c"}
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	webm := fixture(t, "../container/webm/testdata/tone.webm")
	frag := fixture(t, "../container/mp4/testdata/tone-frag.m4a")
	coverPath := filepath.Join(t.TempDir(), "cover.png")
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	f, err := os.Create(coverPath)
	require.NoError(t, err)
	require.NoError(t, png.Encode(f, img))
	require.NoError(t, f.Close())

	cat := &catalog{cover: coverPath, hits: map[string]int{}, broken: map[string]bool{},
		tracks: map[string]source.Track{"a": track("a", "One", 1), "b": track("b", "Two", 2), "c": track("c", "Three", 3)},
		favs:   []string{"a", "b"}, albums: map[string][]string{"A1": {"a", "b", "c"}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		format, id, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		cat.mu.Lock()
		cat.hits[id]++
		broken := cat.broken[id]
		cat.mu.Unlock()
		if broken {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		if format == source.FormatAAC {
			http.ServeFile(w, r, frag)
			return
		}
		http.ServeFile(w, r, webm)
	}))
	t.Cleanup(srv.Close)
	cat.url = srv.URL

	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	reg := source.Registry{
		"fake": func(lib source.Library, _ source.Env) (source.Source, error) { return &fake{lib: lib, cat: cat}, nil },
		"nosave": func(lib source.Library, _ source.Env) (source.Source, error) {
			return struct{ source.Source }{&fake{lib: lib, cat: cat}}, nil
		},
	}
	m := library.NewManager(store, reg, source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	lib, err := m.Add(ctx, "fake", "Music", map[string]any{}, nil)
	require.NoError(t, err)
	other, err := m.Add(ctx, "nosave", "Plain", map[string]any{}, nil)
	require.NoError(t, err)

	e := &env{cat: cat, lib: lib.ID, plain: other.ID, folder: t.TempDir(), cfgDir: t.TempDir(), dataDir: t.TempDir()}
	e.r, err = Open(ctx, Config{DataDir: e.dataDir, ConfigDir: e.cfgDir, Libraries: m,
		Publish: func(topic string, data any) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if topic == Topic {
				e.events = append(e.events, data.(map[string]any))
			}
		}})
	require.NoError(t, err)
	e.r.pause = 0
	t.Cleanup(e.r.Close)
	return e
}

// idle waits until every queued track is handled.
func (e *env) idle(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		e.r.mu.Lock()
		defer e.r.mu.Unlock()
		return !e.r.busy
	}, 20*time.Second, 5*time.Millisecond)
}

func (e *env) eventTypes() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, ev := range e.events {
		out = append(out, ev["type"].(string))
	}
	return out
}

func (e *env) hits(id string) int {
	e.cat.mu.Lock()
	defer e.cat.mu.Unlock()
	return e.cat.hits[id]
}

func (e *env) files(t *testing.T) []string {
	t.Helper()
	var out []string
	require.NoError(t, filepath.WalkDir(e.folder, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(e.folder, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	}))
	return out
}

func TestASaveRuleOnLikedSongsWritesEachLikedTrackOnceAndANewLikeAfterTheNextSync(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	_, err := e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)

	assert.ElementsMatch(t, []string{"Band/Record/01 One.opus", "Band/Record/02 Two.opus"}, e.files(t))
	path := filepath.Join(e.folder, "Band", "Record", "01 One.opus")
	tags, err := taglib.ReadTags(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"One"}, tags[taglib.Title])
	assert.Equal(t, []string{"Band"}, tags[taglib.Artist])
	assert.Equal(t, []string{"Record"}, tags[taglib.Album])
	assert.Equal(t, []string{"1"}, tags[taglib.TrackNumber])
	assert.Equal(t, []string{"2020"}, tags[taglib.Date])
	assert.Equal(t, []string{"Rock"}, tags[taglib.Genre])
	img, err := taglib.ReadImage(path)
	require.NoError(t, err)
	assert.NotEmpty(t, img)
	props, err := taglib.ReadProperties(path)
	require.NoError(t, err)
	assert.InDelta(t, 0.5, props.Length.Seconds(), 0.1)
	assert.Equal(t, []string{"progress", "progress", "progress", "done"}, e.eventTypes())

	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Equal(t, 1, e.hits("a"))
	assert.Len(t, e.files(t), 2)

	e.cat.mu.Lock()
	e.cat.favs = append(e.cat.favs, "c")
	e.cat.mu.Unlock()
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Len(t, e.files(t), 3)
	assert.Equal(t, 1, e.hits("a"))
	assert.Equal(t, 1, e.hits("c"))
	for _, f := range e.files(t) {
		assert.False(t, strings.HasPrefix(filepath.Base(f), "."), "temp file left: %s", f)
	}
}

func TestAACWritesAnM4AWithItsLength(t *testing.T) {
	e := setup(t)
	require.NoError(t, e.r.SetFormat(source.FormatAAC))
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)

	require.Equal(t, []string{"Band/Record/01 One.m4a"}, e.files(t))
	path := filepath.Join(e.folder, "Band", "Record", "01 One.m4a")
	props, err := taglib.ReadProperties(path)
	require.NoError(t, err)
	assert.Equal(t, "mp4", props.Format)
	assert.InDelta(t, 1.0, props.Length.Seconds(), 1.0)
	assert.Greater(t, props.Length, 500*time.Millisecond)
	tags, err := taglib.ReadTags(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"One"}, tags[taglib.Title])
	img, err := taglib.ReadImage(path)
	require.NoError(t, err)
	assert.NotEmpty(t, img)
}

func TestADeletedSavedFileIsNotWrittenAgain(t *testing.T) {
	e := setup(t)
	_, err := e.r.AddRule(context.Background(), Rule{Library: e.lib, Kind: KindAlbum, ItemID: "A1", Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)
	require.Len(t, e.files(t), 3)

	require.NoError(t, os.Remove(filepath.Join(e.folder, "Band", "Record", "02 Two.opus")))
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Len(t, e.files(t), 2)
	assert.Equal(t, 1, e.hits("b"))
}

func TestAFailedTrackLeavesNoFileAndIsTriedAgainNextRun(t *testing.T) {
	e := setup(t)
	e.cat.broken["a"] = true
	_, err := e.r.AddRule(context.Background(), Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)

	assert.Equal(t, []string{"Band/Record/02 Two.opus"}, e.files(t))
	e.mu.Lock()
	var failed map[string]any
	for _, ev := range e.events {
		if ev["type"] == "failed" {
			failed = ev
		}
	}
	last := e.events[len(e.events)-1]
	e.mu.Unlock()
	require.NotNil(t, failed)
	assert.Equal(t, "saveFailed", failed["code"])
	assert.Equal(t, map[string]string{"library": e.lib, "id": "a", "title": "One"}, failed["track"])
	assert.Equal(t, map[string]any{"type": "done", "saved": 1, "failed": 1}, last)

	e.cat.mu.Lock()
	e.cat.broken["a"] = false
	e.cat.mu.Unlock()
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Len(t, e.files(t), 2)
}

func TestAFailedFirstTrackRemovesItsFolders(t *testing.T) {
	e := setup(t)
	e.cat.broken["a"] = true
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	entries, err := os.ReadDir(e.folder)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestHostileNamesStayInsideTheFolder(t *testing.T) {
	e := setup(t)
	e.cat.tracks["x"] = source.Track{ID: "x", Title: "../../../evil", Artist: "..", Album: "../..", TrackNo: 1}
	root := filepath.Join(e.folder, "inner")
	require.NoError(t, os.Mkdir(root, 0o755))
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "x"}}, root)
	require.NoError(t, err)
	e.idle(t)

	require.Equal(t, 1, strings.Count(strings.Join(e.files(t), "\n"), ".opus"))
	for _, f := range e.files(t) {
		assert.True(t, strings.HasPrefix(f, "inner/"), f)
	}
}

func TestHostileArtistAndAlbumNamesNeverWriteAboveTheFolder(t *testing.T) {
	for _, name := range []string{" ..", " .. ", ". .", ".", "..", " . ."} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.cat.tracks["x"] = source.Track{ID: "x", Title: "T", Artist: name, Album: name, TrackNo: 1}
			root := filepath.Join(e.folder, "inner")
			require.NoError(t, os.Mkdir(root, 0o755))
			_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "x"}}, root)
			require.NoError(t, err)
			e.idle(t)

			files := e.files(t)
			require.Len(t, files, 1)
			assert.True(t, strings.HasPrefix(files[0], "inner/Unknown artist/Singles/"), files[0])
		})
	}
}

func TestPublishRefusesANameAboveTheFolder(t *testing.T) {
	root := filepath.Join(t.TempDir(), "inner")
	require.NoError(t, os.Mkdir(root, 0o755))
	tmp := filepath.Join(root, ".tmp")
	require.NoError(t, os.WriteFile(tmp, []byte("x"), 0o644))
	_, err := publish(tmp, root, []string{"..", "up.opus"})
	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(filepath.Dir(root), "up.opus"))
}

func TestARunStopsAfterSeveralRefusedStreamsInARow(t *testing.T) {
	e := setup(t)
	e.cat.refused = map[string]bool{}
	var refs []source.Ref
	for i := range 9 {
		id := string(rune('k' + i))
		e.cat.tracks[id] = track(id, "T"+id, i+1)
		e.cat.refused[id] = true
		refs = append(refs, source.Ref{Library: e.lib, ID: id})
	}
	_, err := e.r.SaveTracks(context.Background(), refs, e.folder)
	require.NoError(t, err)
	e.idle(t)

	e.mu.Lock()
	last := e.events[len(e.events)-1]
	e.mu.Unlock()
	assert.Equal(t, map[string]any{"type": "done", "saved": 0, "failed": refusedLimit, "stopped": "streamRefused"}, last)
	e.r.mu.Lock()
	assert.Empty(t, e.r.queued)
	e.r.mu.Unlock()
}

func TestASavedTrackBetweenRefusalsKeepsTheRunGoing(t *testing.T) {
	e := setup(t)
	e.cat.refused = map[string]bool{"k": true, "l": true, "m": true, "n": true, "p": true, "q": true}
	var refs []source.Ref
	for i, id := range []string{"k", "l", "m", "n", "a", "p", "q"} {
		e.cat.tracks[id] = track(id, "T"+id, i+1)
		refs = append(refs, source.Ref{Library: e.lib, ID: id})
	}
	_, err := e.r.SaveTracks(context.Background(), refs, e.folder)
	require.NoError(t, err)
	e.idle(t)

	e.mu.Lock()
	last := e.events[len(e.events)-1]
	e.mu.Unlock()
	assert.Equal(t, map[string]any{"type": "done", "saved": 1, "failed": 6}, last)
}

func TestTracksAreSpacedOutByThePause(t *testing.T) {
	e := setup(t)
	e.r.pause = 150 * time.Millisecond
	start := time.Now()
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}, {Library: e.lib, ID: "c"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)

	assert.Len(t, e.files(t), 3)
	assert.GreaterOrEqual(t, time.Since(start), 2*e.r.pause)
}

func TestRemovingALibraryDropsItsRulesAndSavedRows(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	_, err := e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)
	saved, err := e.r.isSaved(ctx, e.folder, source.Ref{Library: e.lib, ID: "a"})
	require.NoError(t, err)
	require.True(t, saved)

	require.NoError(t, e.r.DropLibrary(ctx, e.lib))

	assert.Empty(t, e.r.Status().Rules)
	saved, err = e.r.isSaved(ctx, e.folder, source.Ref{Library: e.lib, ID: "a"})
	require.NoError(t, err)
	assert.False(t, saved)
	again, err := readRules(e.cfgDir)
	require.NoError(t, err)
	assert.Empty(t, again.rules)
}

func TestOneOffSaveQueuesEachTrackOnceEvenFromTwoRequests(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	refs := []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}}
	n, err := e.r.SaveTracks(ctx, refs, e.folder)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	_, err = e.r.SaveTracks(ctx, refs, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.Len(t, e.files(t), 2)
	assert.Equal(t, 1, e.hits("a"))
}

func TestAnExistingDifferentFileIsKept(t *testing.T) {
	e := setup(t)
	dir := filepath.Join(e.folder, "Band", "Record")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "01 One.opus"), []byte("mine"), 0o644))
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.ElementsMatch(t, []string{"Band/Record/01 One.opus", "Band/Record/01 One (2).opus"}, e.files(t))
	data, err := os.ReadFile(filepath.Join(dir, "01 One.opus"))
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data))
}

func TestNothingRunsWithoutARuleOrARequest(t *testing.T) {
	e := setup(t)
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Empty(t, e.eventTypes())
	assert.Empty(t, e.files(t))
	assert.Zero(t, e.hits("a"))
}

func TestMeteredConnectionSkipsRulesButNotAskedSaves(t *testing.T) {
	e := setup(t)
	_, err := e.r.AddRule(context.Background(), Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)
	e.cat.mu.Lock()
	e.cat.favs = append(e.cat.favs, "c")
	e.cat.mu.Unlock()
	e.r.cfg.Metered = func() bool { return true }
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Len(t, e.files(t), 2)
}

func TestRulesPersistKeepUnknownFieldsAndRefuseWhatCantSave(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	seed := `{"format":"aac","future":{"a":1},"rules":[
		{"id":"old","library":"` + e.lib + `","kind":"favorites","folder":"` + e.folder + `","later":"kept"},
		{"id":"bad","library":"x","kind":"nonsense","folder":"relative"}]}`
	require.NoError(t, os.WriteFile(filepath.Join(e.cfgDir, rulesFile), []byte(seed), 0o600))
	r, err := Open(ctx, Config{DataDir: t.TempDir(), ConfigDir: e.cfgDir, Libraries: e.r.cfg.Libraries})
	require.NoError(t, err)
	defer r.Close()
	st := r.Status()
	assert.Equal(t, "aac", st.Format)
	require.Len(t, st.Rules, 1)

	_, err = r.AddRule(ctx, Rule{Library: e.plain, Kind: KindEverything, Folder: e.folder})
	assert.ErrorContains(t, err, "can't save files")
	_, err = r.AddRule(ctx, Rule{Library: e.lib, Kind: KindPlaylist, Folder: e.folder})
	assert.ErrorContains(t, err, "needs an id")
	_, err = r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: "relative"})
	assert.ErrorContains(t, err, "absolute")
	_, err = r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: filepath.Join(e.folder, "missing")})
	assert.ErrorContains(t, err, "doesn't exist")
	_, err = r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	assert.ErrorContains(t, err, "already exists")

	album, err := r.AddRule(ctx, Rule{Library: e.lib, Kind: KindAlbum, ItemID: "A1", Folder: e.folder})
	require.NoError(t, err)
	assert.Equal(t, "Album A1", album.Name)
	require.NoError(t, r.SetFormat(source.FormatOpus))
	require.NoError(t, r.RemoveRule("old"))
	assert.ErrorContains(t, r.RemoveRule("old"), "no such rule")
	assert.Error(t, r.SetFormat("mp3"))

	data, err := os.ReadFile(filepath.Join(e.cfgDir, rulesFile))
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, "opus", got["format"])
	assert.Equal(t, map[string]any{"a": float64(1)}, got["future"])
	list := got["rules"].([]any)
	require.Len(t, list, 2)
	assert.Equal(t, "bad", list[1].(map[string]any)["id"])
	assert.Equal(t, album.ID, list[0].(map[string]any)["id"])

	r2, err := Open(ctx, Config{DataDir: t.TempDir(), ConfigDir: e.cfgDir, Libraries: e.r.cfg.Libraries})
	require.NoError(t, err)
	defer r2.Close()
	assert.Equal(t, []Rule{album}, withoutExtra(r2.Status().Rules))
}

func withoutExtra(rs []Rule) []Rule {
	for i := range rs {
		rs[i].extra = nil
	}
	return rs
}

func TestAnUnreadableRulesFileIsNotOverwritten(t *testing.T) {
	e := setup(t)
	path := filepath.Join(e.cfgDir, rulesFile)
	require.NoError(t, os.WriteFile(path, []byte("{broken"), 0o600))
	r, err := Open(context.Background(), Config{DataDir: t.TempDir(), ConfigDir: e.cfgDir, Libraries: e.r.cfg.Libraries})
	require.NoError(t, err)
	defer r.Close()
	assert.Error(t, r.SetFormat(source.FormatAAC))
	data, _ := os.ReadFile(path)
	assert.Equal(t, "{broken", string(data))
}

func TestSavedStateSurvivesAReopen(t *testing.T) {
	e := setup(t)
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	e.r.Close()
	r, err := Open(context.Background(), Config{DataDir: e.dataDir, ConfigDir: e.cfgDir, Libraries: e.r.cfg.Libraries})
	require.NoError(t, err)
	defer r.Close()
	saved, err := r.isSaved(context.Background(), e.folder, source.Ref{Library: e.lib, ID: "a"})
	require.NoError(t, err)
	assert.True(t, saved)
}
