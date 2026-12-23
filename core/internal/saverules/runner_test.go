package saverules

import (
	"cmp"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/Conava/dux-music/core/internal/transfer"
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
	refusal error // what a refused track fails with; nil is ErrStreamRefused
	// refuseAll fails every stream; wait is what the gate says; asked counts
	// the streams asked for.
	refuseAll error
	wait      time.Duration
	asked     int
	gates     int   // how often the gate was asked
	albumErr  error // what reading an album fails with
	albumAsks int
	looked    int // lookups of tracks
	trackErr  map[string]error
	// ending, when set, holds a canceled stream lookup back until it closes.
	ending chan struct{}
	atGate func() // runs when the gate is asked
	// originals are the files of a server, suffixes what it calls their types.
	originals map[string][]byte
	suffixes  map[string]string
	songs     []string // an artist's songs in the catalog
	status    int      // what the server answers for an original, 0 for the file
	gone      map[string]bool
	limited   bool
	atAlbum   func()          // runs when an album is read
	bad       map[string]bool // originals and lists that always get a 502
	down      bool            // the server answers nothing
	favAlbums []string
	library   []string       // the albums of the whole library
	spared    string         // the one original it still gives then
	served    []string       // the originals asked for, in order
	listed    map[string]int // how often each item was listed
	listedAt  []time.Time    // when the catalog was asked for a list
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
	f.cat.looked++
	if err := f.cat.trackErr[id]; err != nil {
		return source.Track{}, err
	}
	t, ok := f.cat.tracks[id]
	if !ok {
		return t, source.ErrNotFound
	}
	t.Library = f.lib.ID
	return t, nil
}
func (f *fake) StreamURL(context.Context, string) (string, error) { return "", nil }
func (f *fake) FormatStreamURL(ctx context.Context, id, format string) (string, string, error) {
	f.cat.mu.Lock()
	refused, refusal := f.cat.refused[id], f.cat.refusal
	all := f.cat.refuseAll
	ending := f.cat.ending
	f.cat.asked++
	f.cat.mu.Unlock()
	if ending != nil {
		<-ctx.Done()
		<-ending
		return "", "", ctx.Err()
	}
	if all != nil {
		return "", "", all
	}
	if refused {
		return "", "", cmp.Or(refusal, error(source.ErrStreamRefused))
	}
	container := map[string]string{source.FormatOpus: "webm", source.FormatAAC: "mp4"}[format]
	return f.cat.url + "/" + format + "/" + id, container, nil
}
func (f *fake) StreamsWait(bool) time.Duration {
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	f.cat.gates++
	if f.cat.atGate != nil {
		f.cat.atGate()
	}
	return f.cat.wait
}
func (f *fake) Favorites(context.Context) (source.SearchResult, error) {
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	f.cat.listedAt = append(f.cat.listedAt, time.Now())
	res := source.SearchResult{Tracks: f.cat.list(f.cat.favs)}
	for _, id := range f.cat.favAlbums {
		res.Albums = append(res.Albums, source.Album{ID: id})
	}
	return res, nil
}
func (f *fake) Ping(context.Context) (source.ServerInfo, error) {
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	if f.cat.down {
		return source.ServerInfo{}, reply(http.StatusBadGateway)
	}
	return source.ServerInfo{}, nil
}
func (f *fake) SetFavorite(context.Context, string, string, bool) error { return nil }
func (f *fake) Cover(context.Context, string, int) (string, error)      { return f.cat.cover, nil }
func (f *fake) Artists(context.Context) ([]source.Artist, error)        { return nil, nil }
func (f *fake) Albums(_ context.Context, artist string) ([]source.Album, error) {
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	if artist != "" {
		return nil, nil
	}
	f.cat.listedAt = append(f.cat.listedAt, time.Now())
	var out []source.Album
	for _, id := range f.cat.library {
		out = append(out, source.Album{ID: id})
	}
	return out, nil
}
func (f *fake) Album(_ context.Context, id string) (source.Album, error) {
	f.cat.mu.Lock()
	at := f.cat.atAlbum
	f.cat.mu.Unlock()
	if at != nil {
		at()
	}
	f.cat.mu.Lock()
	defer f.cat.mu.Unlock()
	f.cat.albumAsks++
	if f.cat.listed == nil {
		f.cat.listed = map[string]int{}
	}
	f.cat.listed[id]++
	f.cat.listedAt = append(f.cat.listedAt, time.Now())
	if f.cat.bad[id] || f.cat.down {
		return source.Album{}, reply(http.StatusBadGateway)
	}
	if f.cat.gone[id] {
		return source.Album{}, source.ErrNotFound
	}
	if f.cat.albumErr != nil {
		return source.Album{}, f.cat.albumErr
	}
	return source.Album{ID: id, Name: "Album " + id, Artist: "Album Band", Year: 2020, Tracks: f.cat.list(f.cat.albums[id])}, nil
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
	states []transfer.Event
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
	return source.Track{ID: id, Title: title, Artist: "Band", AlbumArtist: "Band", Album: "Record", AlbumID: "A1", TrackNo: no, Year: 2020, Genre: "Rock", CoverID: "c"}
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
		if format == "original" {
			cat.mu.Lock()
			defer cat.mu.Unlock()
			cat.served = append(cat.served, id)
			if cat.bad[id] || cat.down && id != cat.spared {
				http.Error(w, "away", http.StatusBadGateway)
				return
			}
			if cat.status != 0 {
				http.Error(w, "busy", cat.status)
				return
			}
			_, _ = w.Write(cat.originals[id])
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

	libraryDB := filepath.Join(t.TempDir(), "library.db")
	testenv.Template(t, "library", libraryDB, func(path string) (*library.Store, error) { return library.Open(ctx, path) })
	store, err := library.Open(ctx, libraryDB)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	reg := source.Registry{
		"fake": func(lib source.Library, _ source.Env) (source.Source, error) { return &fake{lib: lib, cat: cat}, nil },
		"nosave": func(lib source.Library, _ source.Env) (source.Source, error) {
			return struct{ source.Source }{&fake{lib: lib, cat: cat}}, nil
		},
		"server": func(lib source.Library, _ source.Env) (source.Source, error) {
			f := &fake{lib: lib, cat: cat}
			return &server{stored: f, f: f}, nil
		},
		"syncing": func(lib source.Library, _ source.Env) (source.Source, error) {
			f := &fake{lib: lib, cat: cat}
			return syncing{&server{stored: f, f: f}}, nil
		},
		"online": func(lib source.Library, _ source.Env) (source.Source, error) {
			f := &fake{lib: lib, cat: cat}
			return &online{service: f, f: f}, nil
		},
	}
	m := library.NewManager(store, reg, source.Env{Secrets: noSecrets{}})
	t.Cleanup(m.Close)
	lib, err := m.Add(ctx, "fake", "Music", map[string]any{}, nil)
	require.NoError(t, err)
	other, err := m.Add(ctx, "nosave", "Plain", map[string]any{}, nil)
	require.NoError(t, err)

	e := &env{cat: cat, lib: lib.ID, plain: other.ID, folder: t.TempDir(), cfgDir: t.TempDir(), dataDir: t.TempDir()}
	testenv.Template(t, "saved", filepath.Join(e.dataDir, "saved.db"), func(path string) (*library.DB, error) {
		return library.OpenDB(ctx, path, migrations)
	})
	e.r, err = Open(ctx, Config{DataDir: e.dataDir, ConfigDir: e.cfgDir, Libraries: m,
		Publish: func(topic string, data any) {
			e.mu.Lock()
			defer e.mu.Unlock()
			switch topic {
			case Topic:
				e.events = append(e.events, data.(map[string]any))
			case TopicState:
				e.states = append(e.states, data.(transfer.Event))
			}
		}})
	require.NoError(t, err)
	e.r.pause, e.r.poll, e.r.every = 0, 5*time.Millisecond, 0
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
	}, 20*testenv.Wait, 5*time.Millisecond)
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
	s := testenv.NewSteps(t)
	e := setup(t)
	ctx := context.Background()

	s.Step("nothing runs without a rule or a request")
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Empty(s, e.eventTypes())
	assert.Empty(s, e.files(t))
	assert.Zero(s, e.hits("a"))

	s.Step("a rule writes the liked tracks with their tags, cover and length")
	_, err := e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(s, err)
	e.idle(s.T)
	assert.ElementsMatch(s, []string{"Band/Record/01 One.opus", "Band/Record/02 Two.opus"}, e.files(s.T))
	path := filepath.Join(e.folder, "Band", "Record", "01 One.opus")
	tags, err := taglib.ReadTags(path)
	require.NoError(s, err)
	for key, want := range map[string]string{taglib.Title: "One", taglib.Artist: "Band", taglib.Album: "Record",
		taglib.TrackNumber: "1", taglib.Date: "2020", taglib.Genre: "Rock"} {
		assert.Equal(s, []string{want}, tags[key], key)
	}
	img, err := taglib.ReadImage(path)
	require.NoError(s, err)
	assert.NotEmpty(s, img)
	props, err := taglib.ReadProperties(path)
	require.NoError(s, err)
	assert.InDelta(s, 0.5, props.Length.Seconds(), 0.1)
	assert.Equal(s, []string{"progress", "progress", "progress", "done"}, e.eventTypes())

	s.Step("a sync without news writes nothing")
	e.r.LibraryScanned(e.lib)
	e.idle(s.T)
	assert.Equal(s, 1, e.hits("a"))
	assert.Len(s, e.files(s.T), 2)

	s.Step("a new like is written by the next sync, and nothing else")
	e.cat.set(func() { e.cat.favs = append(e.cat.favs, "c") })
	e.r.LibraryScanned(e.lib)
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 3)
	assert.Equal(s, 1, e.hits("a"))
	assert.Equal(s, 1, e.hits("c"))
	for _, f := range e.files(s.T) {
		assert.False(s, strings.HasPrefix(filepath.Base(f), "."), "temp file left: %s", f)
	}

	s.Step("AAC writes an M4A with its length, tags and cover")
	e.folder = t.TempDir()
	require.NoError(s, e.r.SetFormat(source.FormatAAC))
	_, err = e.r.SaveTracks(ctx, []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(s, err)
	e.idle(s.T)
	require.Equal(s, []string{"Band/Record/01 One.m4a"}, e.files(s.T))
	path = filepath.Join(e.folder, "Band", "Record", "01 One.m4a")
	props, err = taglib.ReadProperties(path)
	require.NoError(s, err)
	assert.Equal(s, "mp4", props.Format)
	assert.InDelta(s, 1.0, props.Length.Seconds(), 1.0)
	assert.Greater(s, props.Length, 500*time.Millisecond)
	tags, err = taglib.ReadTags(path)
	require.NoError(s, err)
	assert.Equal(s, []string{"One"}, tags[taglib.Title])
	img, err = taglib.ReadImage(path)
	require.NoError(s, err)
	assert.NotEmpty(s, img)
}

func TestAFailedTrackLeavesNoFileAndIsTriedAgainNextRun(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)
	e.cat.broken["a"] = true

	s.Step("a first track that can't be fetched makes no folders")
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(s, err)
	e.idle(t)
	entries, err := os.ReadDir(e.folder)
	require.NoError(s, err)
	assert.Empty(s, entries)

	s.Step("the others are saved, and the failure is told with its track")
	_, err = e.r.AddRule(context.Background(), Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(s, err)
	e.idle(s.T)
	assert.Equal(s, []string{"Band/Record/02 Two.opus"}, e.files(s.T))
	e.mu.Lock()
	var failed map[string]any
	for _, ev := range e.events {
		if ev["type"] == "failed" {
			failed = ev
		}
	}
	e.mu.Unlock()
	require.NotNil(s, failed)
	assert.Equal(s, "saveFailed", failed["code"])
	assert.Equal(s, map[string]string{"library": e.lib, "id": "a", "title": "One"}, failed["track"])
	assert.Equal(s, map[string]any{"type": "done", "saved": 1, "failed": 1}, e.last())

	s.Step("the next run tries it again")
	e.cat.set(func() { e.cat.broken["a"] = false })
	e.r.LibraryScanned(e.lib)
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 2)
}

// A file that couldn't be put on record would be saved twice, so it goes again
// with the artist and album folders made for it.
func TestATrackThatFailsAtTheLastStepLeavesNoFolders(t *testing.T) {
	e := setup(t)
	_, err := e.r.db.Exec("CREATE TRIGGER no BEFORE INSERT ON saved BEGIN SELECT raise(ABORT, 'no'); END")
	require.NoError(t, err)
	_, err = e.r.SaveTracks(context.Background(), e.more(1), e.folder)
	require.NoError(t, err)
	e.idle(t)

	assert.Equal(t, 1, e.asked())
	left, err := os.ReadDir(e.folder)
	require.NoError(t, err)
	assert.Empty(t, left)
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
	e := setup(t)
	_, err := e.r.publish(context.Background(), tmp, root, []string{"..", "up.opus"})
	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(filepath.Dir(root), "up.opus"))
}

type heldError struct{ error }

func (heldError) HeldFor() time.Duration { return time.Millisecond }
func (e heldError) Unwrap() error        { return e.error }

// more adds n tracks to the catalog and returns their refs.
func (e *env) more(n int) []source.Ref {
	e.cat.mu.Lock()
	defer e.cat.mu.Unlock()
	var out []source.Ref
	for i := range n {
		id := string(rune('k' + i))
		e.cat.tracks[id] = track(id, "T"+id, i+1)
		out = append(out, source.Ref{Library: e.lib, ID: id})
	}
	return out
}

// refuse makes every stream fail with err, and the service's gate say wait.
func (e *env) refuse(err error, wait time.Duration) {
	e.cat.mu.Lock()
	defer e.cat.mu.Unlock()
	e.cat.refuseAll, e.cat.wait = err, wait
}

func (e *env) asked() int {
	e.cat.mu.Lock()
	defer e.cat.mu.Unlock()
	return e.cat.asked
}

func (e *env) waitsFor(t *testing.T, code string) {
	t.Helper()
	require.Eventually(t, func() bool {
		st := e.r.Status()
		return st.Running != nil && st.Running.Waiting == code
	}, testenv.Wait, time.Millisecond)
}

func (e *env) last() map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.events[len(e.events)-1]
}

// A refusal holds a save up and loses none of it. Nothing is asked of the
// service until its gate opens.
func TestASaveWaitsOutARefusal(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		wait time.Duration
		code string
	}{
		"the connection": {source.ErrBotCheck, time.Hour, "botCheck"},
		"a hold":         {heldError{source.ErrRateLimited}, 0, ""},
		"its turn":       {heldError{source.ErrAgeRestricted}, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.refuse(tt.err, tt.wait)
			_, err := e.r.SaveTracks(context.Background(), e.more(4), e.folder)
			require.NoError(t, err)
			if tt.code != "" {
				e.waitsFor(t, tt.code)
				time.Sleep(50 * time.Millisecond)
				assert.Equal(t, 1, e.asked())
				assert.Equal(t, map[string]any{"type": "progress", "done": 0, "total": 4, "waiting": tt.code}, e.last())
			} else {
				require.Eventually(t, func() bool { return e.asked() > 0 }, testenv.Wait, time.Millisecond)
			}
			e.refuse(nil, 0)
			e.idle(t)
			assert.Len(t, e.files(t), 4)
			assert.Equal(t, map[string]any{"type": "done", "saved": 4, "failed": 0}, e.last())
			assert.NotContains(t, e.eventTypes(), "failed")
		})
	}
}

func (e *env) reopen(t *testing.T) {
	t.Helper()
	e.r.Close()
	old := e.r
	r, err := Open(context.Background(), old.cfg)
	require.NoError(t, err)
	r.pause, r.poll, r.every = old.pause, old.poll, old.every
	t.Cleanup(r.Close)
	e.r = r
	r.Resume()
}

func TestAOneTimeSaveSurvivesARestart(t *testing.T) {
	e := setup(t)
	refs := e.more(4)
	e.refuse(source.ErrBotCheck, time.Hour)
	_, err := e.r.SaveTracks(context.Background(), refs, e.folder)
	require.NoError(t, err)
	e.waitsFor(t, "botCheck")
	e.refuse(nil, 0)
	e.cat.mu.Lock()
	e.cat.broken["n"] = true
	e.cat.mu.Unlock()
	e.reopen(t)
	e.idle(t)
	assert.Len(t, e.files(t), 3)
	assert.Equal(t, map[string]any{"type": "done", "saved": 3, "failed": 1}, e.last())

	before := e.asked()
	e.reopen(t)
	e.idle(t)
	assert.Equal(t, before, e.asked(), "nothing is left, not even what failed for good")
}

func TestRemovingTheRuleOrTheLibraryEndsWhatWaits(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.refuse(source.ErrBotCheck, time.Hour)
	rule, err := e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindAlbum, ItemID: "A1", Folder: e.folder})
	require.NoError(t, err)
	e.waitsFor(t, "botCheck")
	// picked by hand too, so it doesn't go with the rule
	_, err = e.r.SaveTracks(ctx, []source.Ref{{Library: e.lib, ID: "b"}}, e.folder)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		e.r.mu.Lock()
		defer e.r.mu.Unlock()
		for _, j := range e.r.jobs {
			if j.hand {
				return true
			}
		}
		return false
	}, testenv.Wait, time.Millisecond)
	require.NoError(t, e.r.RemoveRule(rule.ID))
	assert.Equal(t, 1, e.r.Status().Running.Total)

	require.NoError(t, e.r.DropLibrary(ctx, e.lib))
	e.idle(t)
	e.refuse(nil, 0)
	e.reopen(t)
	e.idle(t)
	assert.Empty(t, e.files(t))
}

// A saved track between refusals starts the count again, so the run goes on;
// refusal after refusal makes the library wait.
func TestALibraryThatRefusesStreamAfterStreamWaits(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)

	s.Step("a saved track between refusals keeps the run going")
	e.cat.refused = map[string]bool{"k": true, "l": true, "m": true, "n": true, "p": true, "q": true}
	var refs []source.Ref
	for i, id := range []string{"k", "l", "m", "n", "a", "p", "q"} {
		e.cat.tracks[id] = track(id, "T"+id, i+1)
		refs = append(refs, source.Ref{Library: e.lib, ID: id})
	}
	_, err := e.r.SaveTracks(context.Background(), refs, e.folder)
	require.NoError(s, err)
	e.idle(t)
	assert.Equal(s, map[string]any{"type": "done", "saved": 1, "failed": 6}, e.last())

	s.Step("stream after stream refused makes the library wait")
	e.refuse(source.ErrStreamRefused, 0)
	_, err = e.r.SaveTracks(context.Background(), e.more(9), t.TempDir())
	require.NoError(s, err)
	e.waitsFor(s.T, codeRefused)
	st := e.r.Status()
	assert.Equal(s, refusedLimit, st.Running.Done)
	assert.Equal(s, 9, st.Running.Total)
}

// A folder that takes nothing is no track's fault.
func TestASaveWaitsForItsFolder(t *testing.T) {
	e := setup(t)
	root := filepath.Join(e.folder, "share")
	require.NoError(t, os.Mkdir(root, 0o755))
	e.refuse(source.ErrBotCheck, time.Hour)
	_, err := e.r.SaveTracks(context.Background(), e.more(3), root)
	require.NoError(t, err)
	e.waitsFor(t, "botCheck")
	require.NoError(t, os.Remove(root))
	asked := e.asked()
	e.refuse(nil, 0)
	e.waitsFor(t, codeFolderGone)
	assert.NotContains(t, checkFolder(root, "").Error(), root)
	assert.Equal(t, asked, e.asked(), "nothing is fetched for it")

	require.NoError(t, os.Mkdir(root, 0o555))
	e.r.mu.Lock()
	e.r.folders = map[string]folderHold{}
	e.r.mu.Unlock()
	if os.Geteuid() != 0 {
		e.waitsFor(t, codeFolderReadOnly)
	}
	require.NoError(t, os.Chmod(root, 0o755))
	e.r.mu.Lock()
	e.r.folders = map[string]folderHold{}
	e.r.mu.Unlock()
	e.idle(t)
	assert.Len(t, e.files(t), 3)
}

// A start after a crash neither saves a finished file twice nor leaves a
// hidden one behind.
func TestFilesOfACutOffRunAreClearedUp(t *testing.T) {
	e := setup(t)
	dir := filepath.Join(e.folder, "Band", "Record")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	named, half := filepath.Join(dir, "01 One.opus"), filepath.Join(dir, ".dmusic-2.part")
	require.NoError(t, os.WriteFile(named, []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(half, []byte("x"), 0o600))
	for _, row := range [][]any{
		{filepath.Join(dir, ".dmusic-1.part"), named, e.folder, e.lib, "a"},
		{half, filepath.Join(dir, "02 Two.opus"), e.folder, e.lib, "b"},
	} {
		_, err := e.r.db.Exec("INSERT INTO writing (tmp, path, folder, library, track, format) VALUES (?, ?, ?, ?, ?, 'opus')", row...)
		require.NoError(t, err)
	}
	e.reopen(t)
	e.idle(t)
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.ElementsMatch(t, []string{"Band/Record/01 One.opus", "Band/Record/02 Two.opus"}, e.files(t))
	assert.Zero(t, e.hits("a"))
}

// A music server may scan the folder at any moment: a file has its name only
// once it is complete.
func TestNoUnfinishedFileHasAMusicFilesName(t *testing.T) {
	e := setup(t)
	stop, seen := make(chan struct{}), make(chan string, 1)
	go func() {
		for {
			select {
			case <-stop:
				close(seen)
				return
			default:
			}
			_ = filepath.WalkDir(e.folder, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() || strings.HasSuffix(p, ".part") {
					return nil
				}
				if tags, err := taglib.ReadTags(p); err != nil || len(tags[taglib.Title]) == 0 {
					select {
					case seen <- p:
					default:
					}
				}
				return nil
			})
		}
	}()
	_, err := e.r.SaveTracks(context.Background(), e.more(9), e.folder)
	require.NoError(t, err)
	e.idle(t)
	close(stop)
	for p := range seen {
		t.Errorf("%s was there before it was complete", p)
	}
	assert.Len(t, e.files(t), 9)
}

// What a search result lacks comes from its album.
func TestATrackGetsItsPlaceFromItsAlbum(t *testing.T) {
	e := setup(t)
	bare := track("z", "Three", 0)
	bare.Year, bare.AlbumArtist = 0, ""
	e.cat.tracks["z"] = bare
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "z"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	require.Equal(t, []string{"Album Band/Record/03 Three.opus"}, e.files(t))
	tags, err := taglib.ReadTags(filepath.Join(e.folder, "Album Band", "Record", "03 Three.opus"))
	require.NoError(t, err)
	assert.Equal(t, []string{"3"}, tags[taglib.TrackNumber])
	assert.Equal(t, []string{"Album Band"}, tags[taglib.AlbumArtist])
	assert.Equal(t, []string{"2020"}, tags[taglib.Date])
}

func TestTracksAreSpacedOutByThePause(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)
	e.r.pause = 150 * time.Millisecond

	s.Step("each track waits its turn after the one before")
	start := time.Now()
	_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}, {Library: e.lib, ID: "c"}}, e.folder)
	require.NoError(s, err)
	e.idle(t)
	assert.Len(s, e.files(t), 3)
	assert.GreaterOrEqual(s, time.Since(start), 2*e.r.pause)

	s.Step("the pace is shared with the library's other downloads")
	e.r.pause = 300 * time.Millisecond
	start = time.Now()
	// what the offline cache does
	e.r.cfg.Libraries.Pacer(e.lib).Done(e.r.pause, nil)
	_, err = e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}}, t.TempDir())
	require.NoError(s, err)
	e.idle(s.T)
	assert.GreaterOrEqual(s, time.Since(start), e.r.pause)
}

func TestRemovingALibraryDropsItsRulesAndSavedRows(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)
	ctx := context.Background()
	_, err := e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)

	s.Step("what was saved is still known after a reopen")
	e.reopen(t)
	saved, err := e.r.isSaved(ctx, e.folder, source.Ref{Library: e.lib, ID: "a"}, false)
	require.NoError(s, err)
	require.True(s, saved)

	s.Step("removing the library drops its rules and saved rows")
	require.NoError(s, e.r.DropLibrary(ctx, e.lib))
	assert.Empty(s, e.r.Status().Rules)
	saved, err = e.r.isSaved(ctx, e.folder, source.Ref{Library: e.lib, ID: "a"}, false)
	require.NoError(s, err)
	assert.False(s, saved)
	again, err := readRules(e.cfgDir)
	require.NoError(s, err)
	assert.Empty(s, again.rules)
}

func TestOneOffSaveQueuesEachTrackOnceEvenFromTwoRequests(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)
	ctx := context.Background()

	s.Step("a track asked for twice is saved once")
	refs := []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}}
	n, err := e.r.SaveTracks(ctx, refs, e.folder)
	require.NoError(s, err)
	assert.Equal(s, 2, n)
	_, err = e.r.SaveTracks(ctx, refs, e.folder)
	require.NoError(s, err)
	e.idle(t)
	assert.Len(s, e.files(t), 2)
	assert.Equal(s, 1, e.hits("a"))

	s.Step("an item asked for twelve times at once is one save")
	e.folder = t.TempDir()
	e.refuse(source.ErrBotCheck, time.Hour)
	ref := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 12 {
		wg.Go(func() {
			<-start
			_, err := e.r.SaveItem(context.Background(), ref, e.folder)
			assert.NoError(s, err)
		})
	}
	close(start)
	wg.Wait()
	e.refuse(nil, 0)
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 3)
	assert.Equal(s, []int{2, 2, 1}, []int{e.hits("a"), e.hits("b"), e.hits("c")}, "once more each for the new folder")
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

type gaveUp struct{ source.CodeError }

func (gaveUp) GivenUp() bool { return true }

// Every lookup is followed by the pause, also when the track only has to wait
// for its turn, and no album is asked for then. A track behind such ones is
// still reached soon.
func TestTracksThatWaitTheirTurnAreAskedForAtThePaceOfOthers(t *testing.T) {
	e := setup(t)
	e.r.pause = 40 * time.Millisecond
	refs := e.more(9)
	e.cat.mu.Lock()
	for id, tr := range e.cat.tracks {
		tr.Year = 0 // so that its album is wanted
		e.cat.tracks[id] = tr
	}
	e.cat.mu.Unlock()
	e.refuse(heldError{source.ErrAgeRestricted}, time.Hour)
	start := time.Now()
	_, err := e.r.SaveTracks(context.Background(), refs, e.folder)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return e.asked() == 4 }, testenv.Wait, time.Millisecond)
	// 1 + 2 + 4 pauses lie between four lookups
	assert.GreaterOrEqual(t, time.Since(start), 7*e.r.pause)
	e.cat.mu.Lock()
	assert.Zero(t, e.cat.albumAsks)
	e.cat.refuseAll, e.cat.wait = nil, time.Hour
	e.cat.mu.Unlock()
	require.Eventually(t, func() bool { return len(e.files(t)) == 5 }, testenv.Wait, time.Millisecond, "the others go on while the gate is shut")
	e.refuse(nil, 0)
	e.idle(t)
	assert.Len(t, e.files(t), 9)
}

func TestAWaitingQueueAsksItsGateOnceALook(t *testing.T) {
	e := setup(t)
	e.r.poll = time.Hour
	e.refuse(heldError{source.ErrAgeRestricted}, time.Hour)
	_, err := e.r.SaveTracks(context.Background(), e.more(9), e.folder)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return e.asked() == 9 }, testenv.Wait, time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	gates := func() int { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.gates }
	before := gates()
	e.r.next()
	assert.Equal(t, 1, gates()-before)
}

func TestRulesLeaveGivenUpTracksAlone(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.refuse(gaveUp{source.ErrAgeNotConfirmed}, 0)
	_, err := e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)
	require.Equal(t, 2, e.asked())
	e.mu.Lock()
	assert.Equal(t, "ageNotConfirmed", e.events[len(e.events)-3]["code"], "the reason is told")
	e.mu.Unlock()
	e.refuse(nil, 0)
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	e.reopen(t)
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	require.Equal(t, 2, e.asked(), "neither a sync nor a restart asks again")

	_, err = e.r.SaveTracks(ctx, []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.Len(t, e.files(t), 1, "by hand")
	e.r.SignedIn(e.lib)
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.Len(t, e.files(t), 2, "after a new sign-in")
}

func TestRulesWaitWhileTheConnectionIsMetered(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	e := setup(t)
	var metered atomic.Bool
	e.r.cfg.Metered = metered.Load
	e.refuse(source.ErrBotCheck, time.Hour)
	_, err := e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindAlbum, ItemID: "A1", Folder: e.folder})
	require.NoError(t, err)

	s.Step("a track a rule saves shows its state")
	e.waitsFor(t, "botCheck")
	assert.Equal(s, transfer.Track{Ref: source.Ref{Library: e.lib, ID: "c"}, State: transfer.Pending, Code: "botCheck", Folder: e.folder}, e.track(t, e.lib, "c"))

	s.Step("the rule waits once the connection is metered")
	metered.Store(true)
	e.refuse(nil, 0)
	e.waitsFor(s.T, codeMetered)

	s.Step("a track picked by hand is saved all the same")
	_, err = e.r.SaveTracks(ctx, []source.Ref{{Library: e.lib, ID: "b"}}, e.folder)
	require.NoError(s, err)
	require.Eventually(s, func() bool { return len(e.files(s.T)) == 1 }, testenv.Wait, time.Millisecond)
	e.waitsFor(s.T, codeMetered)
	time.Sleep(30 * time.Millisecond)
	assert.Equal(s, []string{"Band/Record/02 Two.opus"}, e.files(s.T), "only the one picked by hand")

	s.Step("the rule goes on once the connection is free")
	metered.Store(false)
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 3)
	assert.Equal(s, transfer.Done, e.track(s.T, e.lib, "c").State)

	s.Step("a later sync saves nothing new while metered")
	e.cat.set(func() {
		e.cat.tracks["d"] = track("d", "Four", 4)
		e.cat.albums["A1"] = append(e.cat.albums["A1"], "d")
	})
	metered.Store(true)
	e.r.LibraryScanned(e.lib)
	e.idle(s.T)
	assert.Len(s, e.files(s.T), 3)
}

func TestCancelingOneTimeSaves(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		all  bool
		gone int
		left int // tracks saved in the end
	}{"one folder's": {false, 3, 5}, "all": {true, 5, 3}} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			one, two := filepath.Join(e.folder, "one"), filepath.Join(e.folder, "two")
			for _, d := range []string{one, two} {
				require.NoError(t, os.Mkdir(d, 0o755))
			}
			refs := e.more(5)
			_, err := e.r.SaveTracks(ctx, refs[3:4], one)
			require.NoError(t, err)
			e.idle(t)
			e.refuse(source.ErrBotCheck, time.Hour)
			_, err = e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: one})
			require.NoError(t, err)
			_, err = e.r.SaveTracks(ctx, refs[:3], one)
			require.NoError(t, err)
			_, err = e.r.SaveTracks(ctx, refs[:2], two)
			require.NoError(t, err)
			require.Eventually(t, func() bool { s := e.r.Status(); return s.Running != nil && s.Running.Total == 7 }, testenv.Wait, time.Millisecond)

			folder := one + "/"
			if tt.all {
				folder = ""
			}
			n, err := e.r.CancelPending(ctx, folder)
			require.NoError(t, err)
			assert.Equal(t, tt.gone, n)
			assert.Equal(t, 7-tt.gone, e.r.Status().Running.Total, "what the rule saves goes on")
			e.refuse(nil, 0)
			e.reopen(t)
			e.idle(t)
			e.r.LibraryScanned(e.lib)
			e.idle(t)
			assert.Len(t, e.files(t), tt.left, "what was finished stays, the rule goes on")
		})
	}
}

// A fault while the album loads must not file the track without its place.
func TestAnAlbumThatCantBeReadIsAskedForAgain(t *testing.T) {
	for name, fault := range map[string]error{"too slow": context.DeadlineExceeded, "server fault": innertubeFault{}} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			bare := track("z", "Three", 0)
			e.cat.tracks["z"] = bare
			e.cat.albumErr = fault
			_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "z"}}, e.folder)
			require.NoError(t, err)
			asks := func() int { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.albumAsks }
			require.Eventually(t, func() bool { return asks() == 1 }, testenv.Wait, time.Millisecond)
			time.Sleep(30 * time.Millisecond)
			assert.Equal(t, 1, asks(), "not at once")
			assert.Empty(t, e.files(t))
			e.cat.mu.Lock()
			e.cat.albumErr = nil
			e.cat.mu.Unlock()
			e.r.board.Forget(source.Ref{Library: e.lib, ID: "z"}) // the minute is over
			e.idle(t)
			assert.Equal(t, []string{"Band/Record/03 Three.opus"}, e.files(t))
		})
	}
}

type innertubeFault struct{}

func (innertubeFault) Error() string   { return "status 503" }
func (innertubeFault) Temporary() bool { return true }

// After hours without the album a track picked by hand is saved all the same.
func TestTheLastTrySavesWithoutTheAlbum(t *testing.T) {
	for name, hand := range map[string]bool{"by hand": true, "by a rule": false} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.cat.tracks["z"] = track("z", "Three", 0)
			e.cat.favs = []string{"z"}
			e.cat.albumErr = context.DeadlineExceeded
			var err error
			if hand {
				_, err = e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "z"}}, e.folder)
			} else {
				_, err = e.r.AddRule(context.Background(), Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
			}
			require.NoError(t, err)
			for i := range maxAlbumTries + 1 {
				require.Eventually(t, func() bool { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.albumAsks == i+1 }, testenv.Wait, time.Millisecond)
				require.Eventually(t, func() bool {
					e.r.mu.Lock()
					defer e.r.mu.Unlock()
					return e.r.current == nil
				}, testenv.Wait, time.Millisecond)
				if i < maxAlbumTries {
					assert.Empty(t, e.files(t))
				}
				e.r.board.Forget(source.Ref{Library: e.lib, ID: "z"}) // the wait is over
			}
			e.idle(t)
			if hand {
				assert.Equal(t, []string{"Band/Record/Three.opus"}, e.files(t))
			} else {
				assert.Empty(t, e.files(t), "its next sync tries again")
			}
		})
	}
}

// A track that a rule and the user want is dropped only when neither does.
func TestCancelingKeepsWhatARuleWants(t *testing.T) {
	ctx := context.Background()
	for name, ruleFirst := range map[string]bool{"rule first": true, "hand first": false} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.refuse(source.ErrBotCheck, time.Hour)
			refs := []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "c"}}
			var rule Rule
			total := func(n int) {
				t.Helper()
				require.Eventually(t, func() bool { s := e.r.Status(); return s.Running != nil && s.Running.Total == n }, testenv.Wait, time.Millisecond)
			}
			steps := []func(){func() {
				var err error
				rule, err = e.r.AddRule(ctx, Rule{Library: e.lib, Kind: KindFavorites, Folder: e.folder})
				require.NoError(t, err)
			}, func() {
				_, err := e.r.SaveTracks(ctx, refs, e.folder)
				require.NoError(t, err)
			}}
			if !ruleFirst {
				slices.Reverse(steps)
			}
			for i, step := range steps {
				step()
				total(2 + i) // a and b, then c as well, or the other way round
			}
			// both expansions are through once the job of a has both owners
			require.Eventually(t, func() bool {
				e.r.mu.Lock()
				defer e.r.mu.Unlock()
				return slices.ContainsFunc(e.r.jobs, func(j job) bool { return j.hand && len(j.rules) == 1 })
			}, testenv.Wait, time.Millisecond)

			if ruleFirst {
				n, err := e.r.CancelPending(ctx, "")
				require.NoError(t, err)
				assert.Equal(t, 2, n)
				e.refuse(nil, 0)
				e.idle(t)
				assert.ElementsMatch(t, []string{"Band/Record/01 One.opus", "Band/Record/02 Two.opus"}, e.files(t))
				return
			}
			require.NoError(t, e.r.RemoveRule(rule.ID))
			e.refuse(nil, 0)
			e.idle(t)
			assert.ElementsMatch(t, []string{"Band/Record/01 One.opus", "Band/Record/03 Three.opus"}, e.files(t))
		})
	}
}

// One track that is gone must not turn into a burst of lookups, nor hold the
// others up until all are looked up.
func TestLookingUpOneByOneIsPaced(t *testing.T) {
	e := setup(t)
	e.r.pause = 40 * time.Millisecond
	refs := append(e.more(4), source.Ref{Library: e.lib, ID: "gone"})
	slices.Reverse(refs)
	start := time.Now()
	_, err := e.r.SaveTracks(context.Background(), refs, e.folder)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(e.files(t)) == 1 }, testenv.Wait, time.Millisecond)
	e.cat.mu.Lock()
	assert.LessOrEqual(t, e.cat.looked, 5+3, "the five at once, the one that is gone and little more")
	e.cat.mu.Unlock()
	e.idle(t)
	assert.Len(t, e.files(t), 4)
	assert.Equal(t, map[string]any{"type": "done", "saved": 4, "failed": 1}, e.last())
	// five lookups and four streams
	assert.GreaterOrEqual(t, time.Since(start), 8*e.r.pause)
}

func TestATrackPickedAgainWhileItsCanceledSaveEnds(t *testing.T) {
	ctx := context.Background()
	for name, again := range map[string]bool{"picked again": true, "not again": false} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			ending := make(chan struct{})
			e.cat.ending = ending
			refs := []source.Ref{{Library: e.lib, ID: "a"}}
			_, err := e.r.SaveTracks(ctx, refs, e.folder)
			require.NoError(t, err)
			require.Eventually(t, func() bool { return e.asked() == 1 }, testenv.Wait, time.Millisecond)
			_, err = e.r.CancelPending(ctx, "")
			require.NoError(t, err)
			e.cat.mu.Lock()
			e.cat.ending = nil
			e.cat.mu.Unlock()
			if again {
				_, err = e.r.SaveTracks(ctx, refs, e.folder)
				require.NoError(t, err)
			}
			close(ending)
			e.idle(t)
			if again {
				assert.Len(t, e.files(t), 1)
				assert.Equal(t, map[string]any{"type": "done", "saved": 1, "failed": 0}, e.last())
			} else {
				assert.Empty(t, e.files(t))
			}
		})
	}
}

func TestALookupThatFailsForNowLosesNoTrack(t *testing.T) {
	for name, fault := range map[string]error{"too slow": context.DeadlineExceeded, "server fault": innertubeFault{}} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.cat.trackErr = map[string]error{"a": fault}
			_, err := e.r.SaveTracks(context.Background(), []source.Ref{{Library: e.lib, ID: "a"}, {Library: e.lib, ID: "b"}}, e.folder)
			require.NoError(t, err)
			require.Eventually(t, func() bool { return len(e.files(t)) == 1 }, testenv.Wait, time.Millisecond, "the other one is saved")
			ref := source.Ref{Library: e.lib, ID: "a"}
			assert.True(t, e.r.isPending(e.folder, ref))
			e.cat.mu.Lock()
			e.cat.trackErr = nil
			e.cat.mu.Unlock()
			e.r.mu.Lock()
			for i := range e.r.tasks {
				e.r.tasks[i].until = time.Time{} // the minute is over
			}
			e.r.mu.Unlock()
			e.idle(t)
			assert.Len(t, e.files(t), 2)
			assert.NotContains(t, e.eventTypes(), "failed")
		})
	}
}

func TestASaveCanceledJustAsItIsPutOffIsGone(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.refuse(source.ErrBotCheck, time.Hour)
	e.cat.atGate = func() {
		e.cat.atGate = nil
		_, err := e.r.CancelPending(ctx, "")
		assert.NoError(t, err)
	}
	_, err := e.r.SaveTracks(ctx, []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.Empty(t, e.r.jobs)
	assert.Equal(t, map[string]any{"type": "done", "saved": 0, "failed": 0}, e.last())
}
