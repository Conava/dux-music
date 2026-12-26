package playlists

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/local"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// catalog is an online catalog that answers a query with what it was given,
// after the errors it was given.
type catalog struct {
	linkSource
	source.OnlineCatalog

	mu      sync.Mutex
	answers map[string][]source.Track
	errs    []error
	queries []string
	// hold, when set, keeps every search waiting until it is closed.
	hold chan struct{}
}

func (c *catalog) CatalogSearch(ctx context.Context, query string, _ int) (source.CatalogResult, error) {
	c.mu.Lock()
	hold := c.hold
	c.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return source.CatalogResult{}, ctx.Err()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queries = append(c.queries, query)
	if len(c.errs) > 0 {
		err := c.errs[0]
		c.errs = c.errs[1:]
		return source.CatalogResult{}, err
	}
	var out []source.Track
	for _, t := range c.answers[strings.ToLower(query)] {
		t.Library = c.lib.ID
		out = append(out, t)
	}
	return source.CatalogResult{Tracks: out}, nil
}

func (c *catalog) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.queries...)
}

type importRig struct {
	*Service
	online  *catalog
	enabled bool
	mu      sync.Mutex
	states  []ImportState
}

// importing is a service over two indexed libraries and an online one.
func importing(t *testing.T) *importRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	online := &catalog{linkSource: linkSource{lib: source.Library{ID: "yt", Kind: "fake", Name: "Online", Enabled: true}}, answers: map[string][]source.Track{}}
	sources := map[string]source.Source{"yt": online}
	for _, l := range []source.Library{online.lib, {ID: "disk", Name: "Disk", Enabled: true}, {ID: "srv", Name: "Server", Enabled: true}} {
		l.Kind = "fake"
		require.NoError(t, store.AddLibrary(ctx, l))
		if sources[l.ID] == nil {
			sources[l.ID] = &linkSource{lib: l}
		}
	}
	m := library.NewManager(store, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		return sources[l.ID], nil
	}}, source.Env{}, local.Files{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))

	r := &importRig{online: online, enabled: true}
	r.Service = &Service{Store: testStore(t), Libraries: m, Ctx: ctx, Retry: time.Millisecond,
		Online: func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.enabled },
		Publish: func(topic string, data any) {
			if topic != TopicImports {
				return
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			r.states = append(r.states, data.(ImportEvent).ImportState)
		}}
	t.Cleanup(func() { cancel(); r.Wait() })

	index(t, store, "disk",
		source.Track{ID: "halogen", Title: "Halogen", Artist: "Neon Tundra", Album: "Fold", Duration: 200},
		source.Track{ID: "tideline", Title: "Tideline", Artist: "Velvet Harbour", Album: "Undertow", Duration: 180})
	index(t, store, "srv",
		source.Track{ID: "lights", Title: "Ferry Lights", Artist: "Paper Lanterns", Album: "Ferry Lights", Duration: 210})
	return r
}

// states seen since the start, without repeats.
func (r *importRig) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, s := range r.states {
		at := s.State
		if s.Code != "" {
			at += ":" + s.Code
		}
		if len(out) == 0 || out[len(out)-1] != at {
			out = append(out, at)
		}
	}
	return out
}

func (r *importRig) until(t testing.TB, state string) ImportState {
	t.Helper()
	require.Eventually(t, func() bool { return r.ImportStatus(0).State == state }, 10*time.Second, time.Millisecond)
	return r.ImportStatus(100)
}

func (r *importRig) start(t *testing.T, csv string) ImportState {
	t.Helper()
	path := write(t, "songs.csv", csv)
	state, err := r.ImportOpen(context.Background(), path)
	require.NoError(t, err)
	require.NoError(t, r.ImportStart(state.Job, nil))
	return r.until(t, ImportCheck)
}

func rows(list []ImportRow) []string {
	out := []string{}
	for _, r := range list {
		s := r.Title + ":"
		for i, c := range r.Candidates {
			if i == r.Pick {
				s += " *" + c.ID
			} else {
				s += " " + c.ID
			}
		}
		out = append(out, s)
	}
	return out
}

const twoLists = "title,artist,album,playlist\n" +
	"Halogen,Neon Tundra,Fold,Late drive\n" +
	"Tideline (Radio Edit),Velvet Harbour,,Late drive\n" +
	"Marram,Saltwater Choir,Low Tide,Late drive\n" +
	"Kitchen Radio,The Low Orchard,,Late drive\n" +
	"Ferry Lights,Paper Lanterns,Ferry Lights,Late drive\n" +
	"Halogen,Neon Tundra,Fold,Late drive\n" +
	"Argon,Neon Tundra,Fold,Gym\n"

func TestAnImportIsMatchedCheckedAndMadeIntoPlaylists(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	r := importing(t)
	r.online.answers["saltwater choir marram"] = []source.Track{{ID: "marram", Title: "Marram", Artist: "Saltwater Choir", Album: "Low Tide", Duration: 187}}
	r.online.answers["velvet harbour tideline (radio edit)"] = []source.Track{{ID: "live", Title: "Tideline (Live)", Artist: "Velvet Harbour", Duration: 250}}
	r.online.answers["the low orchard kitchen radio"] = []source.Track{{ID: "other", Title: "Kitchen Radio", Artist: "Somebody Else", Duration: 100}}
	path := write(s.T, "library.csv", twoLists)

	s.Step("opening names the playlists and matches nothing yet")
	state, err := r.ImportOpen(ctx, path)
	require.NoError(s, err)
	assert.True(s, state.Handled)
	assert.Equal(s, ImportChoose, state.State)
	assert.Equal(s, []ImportListState{{Name: "Late drive", Songs: 6, Chosen: true}, {Name: "Gym", Songs: 1, Chosen: true}}, state.Lists)
	assert.Empty(s, r.online.asked())

	s.Step("only the chosen playlist is matched: libraries first, the catalog for the rest")
	require.NoError(s, r.ImportStart(state.Job, []int{0}))
	got := r.until(s, ImportCheck)
	assert.Equal(s, 6, got.Total)
	assert.Equal(s, []int{4, 1, 1}, []int{got.Matched, got.ToCheck, got.NotFound})
	assert.Equal(s, []string{"Halogen: *halogen", "Marram: *marram", "Ferry Lights: *lights", "Halogen: *halogen"}, rows(got.Sure))
	assert.Equal(s, []string{"Tideline (Radio Edit): *tideline live"}, rows(got.Check))
	assert.Equal(s, []string{"Kitchen Radio:"}, rows(got.Missing))
	assert.Equal(s, 5, got.Import)
	assert.Equal(s, "on", got.Online)

	s.Step("a search offers more for a song, a pick takes or leaves it")
	missing := got.Missing[0].Row
	r.online.answers["kitchen orchard"] = []source.Track{{ID: "found", Title: "Kitchen Radio (Demo)", Artist: "Low Orchard"}}
	require.NoError(s, r.ImportSearch(ctx, state.Job, missing, "kitchen orchard"))
	require.NoError(s, r.ImportPick(state.Job, missing, 0))
	check := got.Check[0].Row
	require.NoError(s, r.ImportPick(state.Job, check, -1))
	require.Error(s, r.ImportPick(state.Job, check, 2))
	require.Error(s, r.ImportPick("gone", check, 0))
	got = r.ImportStatus(100)
	assert.Equal(s, 5, got.Import)

	s.Step("nothing is written before finishing")
	lists, err := r.Store.List(ctx)
	require.NoError(s, err)
	assert.Empty(s, lists)

	s.Step("finishing makes the playlist in the file's order")
	done, err := r.ImportFinish(ctx, state.Job, false)
	require.NoError(s, err)
	require.Len(s, done.Playlists, 1)
	p, err := r.Store.Get(ctx, done.Playlists[0].ID)
	require.NoError(s, err)
	assert.Equal(s, "Late drive", p.Name)
	assert.Equal(s, []string{"disk:halogen", "yt:marram", "yt:found", "srv:lights", "disk:halogen"}, ids(p.Tracks))
	assert.Equal(s, ImportNone, r.ImportStatus(0).State)
}

func TestCancellingAnImportLeavesNothing(t *testing.T) {
	ctx := context.Background()
	r := importing(t)
	r.online.hold = make(chan struct{})
	state, err := r.ImportOpen(ctx, write(t, "songs.csv", "title,artist\nArgon,Neon Tundra\n"))
	require.NoError(t, err)
	require.NoError(t, r.ImportStart(state.Job, nil))

	_, err = r.ImportOpen(ctx, write(t, "more.csv", "title,artist\nArgon,Neon Tundra\n"))
	assert.ErrorIs(t, err, errImportRunning, "one job at a time")
	_, err = r.ImportFinish(ctx, state.Job, false)
	assert.Error(t, err, "not before matching ends")

	r.ImportCancel(state.Job)
	r.Wait()
	assert.Equal(t, ImportNone, r.ImportStatus(10).State)
	lists, err := r.Store.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, lists)
}

func TestTroubleWithTheCatalogPausesAnImport(t *testing.T) {
	for name, trouble := range map[string]struct {
		err  error
		code string
	}{
		"rate limit":      {source.ErrRateLimited, "rateLimited"},
		"lost connection": {source.ErrNoConnection, "noConnection"},
		"timeout":         {context.DeadlineExceeded, "noConnection"},
	} {
		t.Run(name, func(t *testing.T) {
			r := importing(t)
			r.online.errs = []error{trouble.err, trouble.err, trouble.err, trouble.err, trouble.err}
			r.online.answers["saltwater choir marram"] = []source.Track{{ID: "marram", Title: "Marram", Artist: "Saltwater Choir", Duration: 187}}

			got := r.start(t, "title,artist,duration\nMarram,Saltwater Choir,187\n")

			assert.Equal(t, 1, got.Matched, "the song isn't given up as not found")
			assert.Contains(t, r.seen(), "paused:"+trouble.code)
			assert.Len(t, r.online.asked(), 6)
		})
	}
}

func TestWithoutOnlineSearchAnImportAsksNoCatalog(t *testing.T) {
	r := importing(t)
	r.enabled = false

	got := r.start(t, "title,artist,album\nHalogen,Neon Tundra,Fold\nMarram,Saltwater Choir,\n")

	assert.Equal(t, "off", got.Online)
	assert.Equal(t, []int{1, 1}, []int{got.Matched, got.NotFound})
	require.NoError(t, r.ImportSearch(context.Background(), got.Job, got.Missing[0].Row, "halogen"))
	assert.Equal(t, []string{"Marram: halogen"}, rows(r.ImportStatus(10).Missing), "the search still reads the libraries")
	assert.Empty(t, r.online.asked())
}

func TestASongInTheListTwiceAsksTheCatalogOnce(t *testing.T) {
	r := importing(t)

	got := r.start(t, "title,artist\nArgon,Neon Tundra\nArgon,Neon Tundra\n")

	assert.Equal(t, 2, got.NotFound)
	assert.Equal(t, []string{"Neon Tundra Argon"}, r.online.asked())
}

func TestOnlyWhatIsCertainIsTakenWithoutAsking(t *testing.T) {
	r := importing(t)
	r.online.answers["saltwater choir marram"] = []source.Track{{ID: "video", Title: "Marram", Artist: "Saltwater Choir", Duration: 187, Video: true}}

	got := r.start(t, "title,artist,album,duration\n"+
		"Halogen,Neon Tundra,,200\n"+ // same by length
		"Halogen,Neon Tundra,Fold,\n"+ // no length, same release
		"Halogen,Neon Tundra,,\n"+ // no length, no album
		"Marram,Saltwater Choir,,187\n") // only a music video

	assert.Equal(t, []int{2, 2, 0}, []int{got.Matched, got.ToCheck, got.NotFound})
	done, err := r.ImportFinish(context.Background(), got.Job, true)
	require.NoError(t, err)
	assert.Equal(t, 2, done.Playlists[0].Songs, "matched only")
}
