package playlists

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// catalog is an online catalog that answers a query with what it was given,
// after the errors it was given; down, when set, fails every search.
type catalog struct {
	linkSource
	source.OnlineCatalog

	mu      sync.Mutex
	answers map[string][]source.Track
	errs    []error
	down    error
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
	if c.down != nil {
		return source.CatalogResult{}, c.down
	}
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
	w := dial(s.T, func() *Service { return r.Service }, "")
	status := func() (got ImportState) {
		w.do(s, "imports.status", nil, &got)
		return got
	}
	params := func(job string, more map[string]any) map[string]any {
		more["job"] = job
		return more
	}

	s.Step("opening names the playlists and matches nothing yet")
	var state ImportState
	w.do(s, "imports.open", map[string]any{"path": path}, &state)
	assert.True(s, state.Handled)
	assert.Equal(s, ImportChoose, state.State)
	assert.Equal(s, []ImportListState{{Name: "Late drive", Songs: 6, Chosen: true}, {Name: "Gym", Songs: 1, Chosen: true}}, state.Lists)
	assert.Empty(s, r.online.asked())

	s.Step("only the chosen playlist is matched: libraries first, the catalog for the rest")
	assert.NotEmpty(s, w.send(s, "imports.start", params(state.Job, map[string]any{"lists": "one"}), nil))
	w.do(s, "imports.start", params(state.Job, map[string]any{"lists": []any{0}}), nil)
	got := r.until(s, ImportCheck)
	assert.Equal(s, 6, got.Total)
	assert.Equal(s, []int{4, 1, 1}, []int{got.Matched, got.ToCheck, got.NotFound})
	assert.Equal(s, []string{"Halogen: *halogen", "Marram: *marram", "Ferry Lights: *lights", "Halogen: *halogen"}, rows(got.Sure))
	assert.Equal(s, []string{"Tideline (Radio Edit): tideline live"}, rows(got.Check))
	assert.Equal(s, []string{"Kitchen Radio:"}, rows(got.Missing))
	assert.Equal(s, 4, got.Import, "found in another version only")
	assert.Equal(s, "on", got.Online)

	s.Step("a search offers more for a song, a pick takes or leaves it")
	missing := got.Missing[0].Row
	r.online.answers["kitchen orchard"] = []source.Track{{ID: "found", Title: "Kitchen Radio (Demo)", Artist: "Low Orchard"}}
	w.do(s, "imports.search", params(state.Job, map[string]any{"row": missing, "query": "kitchen orchard"}), nil)
	w.do(s, "imports.pick", params(state.Job, map[string]any{"row": missing, "candidate": 0}), nil)
	check := got.Check[0].Row
	w.do(s, "imports.pick", params(state.Job, map[string]any{"row": check, "candidate": 0}), nil)
	assert.Equal(s, 6, status().Import)
	w.do(s, "imports.pick", params(state.Job, map[string]any{"row": check, "candidate": -1}), nil)
	for _, bad := range []map[string]any{
		params(state.Job, map[string]any{"row": check, "candidate": 2}),
		params(state.Job, map[string]any{"row": check}),
		params(state.Job, map[string]any{"row": "first", "candidate": 0}),
		params("gone", map[string]any{"row": check, "candidate": 0}),
	} {
		assert.NotEmpty(s, w.send(s, "imports.pick", bad, nil), bad)
	}
	assert.NotEmpty(s, w.send(s, "imports.status", map[string]any{"limit": "all"}, nil))
	got = status()
	assert.Equal(s, 5, got.Import)

	s.Step("nothing is written before finishing")
	lists, err := r.Store.List(ctx)
	require.NoError(s, err)
	assert.Empty(s, lists)

	s.Step("finishing makes the playlist in the file's order")
	var done ImportDone
	w.do(s, "imports.finish", params(state.Job, map[string]any{}), &done)
	require.Len(s, done.Playlists, 1)
	p, err := r.Store.Get(ctx, done.Playlists[0].ID)
	require.NoError(s, err)
	assert.Equal(s, "Late drive", p.Name)
	assert.Equal(s, []string{"disk:halogen", "yt:marram", "yt:found", "srv:lights", "disk:halogen"}, ids(p.Tracks))
	assert.Equal(s, ImportNone, status().State)
}

// Each case is one list matched against the libraries of importing and, unless
// offline, the online catalog.
func TestHowSongsAreMatched(t *testing.T) {
	const disk = "disk"
	for name, tc := range map[string]struct {
		index   map[string][]source.Track
		online  []source.Track // answers "saltwater choir marram"
		offline bool
		csv     string
		counts  []int // matched, to check, not found
		check   []string
		imports int
		asked   []string
		// songs made when what wants checking is left out too
		matchedOnly int
	}{
		"only what is certain is taken without asking": {
			online: []source.Track{{ID: "video", Title: "Marram", Artist: "Saltwater Choir", Duration: 187, Video: true}},
			csv: "title,artist,album,duration\n" +
				"Halogen,Neon Tundra,,200\n" + // same by length
				"Halogen,Neon Tundra,Fold,\n" + // no length, same release
				"Halogen,Neon Tundra,,\n" + // no length, no album
				"Marram,Saltwater Choir,,187\n", // only a music video
			counts: []int{2, 2, 0}, imports: 4, matchedOnly: 2,
		},
		"two equally good tracks are never certain": {
			index: map[string][]source.Track{
				disk: {{ID: "a", Title: "Intro", Artist: "Neon Tundra", Album: "Fold", TrackNo: 1, Duration: 60},
					{ID: "b", Title: "Intro", Artist: "Neon Tundra", Album: "Fold", TrackNo: 7, Duration: 61},
					{ID: "long", Title: "Marram", Artist: "Neon Tundra", Album: "Fold", Duration: 200},
					{ID: "short", Title: "Marram", Artist: "Neon Tundra", Album: "Fold", Duration: 150},
					{ID: "flac", Title: "Argon", Artist: "Neon Tundra", Album: "Fold", TrackNo: 3, Duration: 100},
					{ID: "mp3", Title: "Argon", Artist: "Neon Tundra", Album: "Fold", TrackNo: 3, Duration: 101},
					{ID: "own", Title: "Tideline", Artist: "Velvet Harbour", Album: "Undertow", Duration: 180}},
				"srv": {{ID: "copy", Title: "Tideline", Artist: "Velvet Harbour", Album: "Undertow", Duration: 180}},
			},
			csv: "title,artist,album,duration\n" +
				"Intro,Neon Tundra,Fold,60\n" + // two tracks of one album, both fit
				"Marram,Neon Tundra,Fold,\n" + // no length to tell them apart
				"Argon,Neon Tundra,Fold,100\n" + // one track twice
				"Tideline,Velvet Harbour,Undertow,180\n", // the same track in two libraries
			counts: []int{2, 2, 0}, check: []string{"Intro: *a b", "Marram: *long short"}, imports: 4,
		},
		"a song found only in another version starts left out": {
			index: map[string][]source.Track{disk: {
				{ID: "remix", Title: "Argon (Juno Remix)", Artist: "Neon Tundra", Duration: 100},
				{ID: "orchestral", Title: "Marram (with Orchestra)", Artist: "Saltwater Choir", Duration: 187},
				{ID: "edit", Title: "Kitchen Radio", Artist: "The Low Orchard", Duration: 150}}},
			csv:    "title,artist,duration\nArgon,Neon Tundra,100\nMarram,Saltwater Choir,187\nKitchen Radio,The Low Orchard,200\n",
			counts: []int{0, 3, 0}, check: []string{"Argon: remix", "Marram: orchestral", "Kitchen Radio: *edit"}, imports: 1,
		},
		"a guest only the title names starts picked and to check": {
			index: map[string][]source.Track{disk: {
				{ID: "stay", Title: "STAY", Artist: "The Kid LAROI", Duration: 141},
				{ID: "sing", Title: "Sing", Artist: "Neon Tundra", Duration: 100},
				{ID: "tall", Title: "Tall", Artist: "Neon Tundra", Duration: 100}}},
			csv: "title,artist,duration\nSTAY (with Justin Bieber),The Kid LAROI,141\n" +
				"Sing (feat. Chicago Children's Choir),Neon Tundra,100\nTall (with Orchestra),Neon Tundra,100\n",
			counts: []int{0, 3, 0}, check: []string{"STAY (with Justin Bieber): *stay", "Sing (feat. Chicago Children's Choir): *sing", "Tall (with Orchestra): tall"}, imports: 2,
		},
		"a song in the list twice asks the catalog once": {
			csv:    "title,artist\nArgon,Neon Tundra\nArgon,Neon Tundra\n",
			counts: []int{0, 0, 2}, asked: []string{"Neon Tundra Argon"},
		},
		"without online search no catalog is asked": {
			offline: true,
			csv:     "title,artist,album\nHalogen,Neon Tundra,Fold\nMarram,Saltwater Choir,\n",
			counts:  []int{1, 0, 1}, imports: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := importing(t)
			r.enabled = !tc.offline
			r.online.answers["saltwater choir marram"] = tc.online
			for lib, tracks := range tc.index {
				index(t, r.Libraries.Store(), lib, tracks...)
			}

			got := r.start(t, tc.csv)

			assert.Equal(t, tc.counts, []int{got.Matched, got.ToCheck, got.NotFound})
			assert.Equal(t, tc.imports, got.Import)
			if tc.check != nil {
				assert.Equal(t, tc.check, rows(got.Check))
			}
			if tc.asked != nil || tc.offline {
				assert.Equal(t, tc.asked, r.online.asked())
			}
			if tc.offline {
				assert.Equal(t, "off", got.Online)
				require.NoError(t, r.ImportSearch(context.Background(), got.Job, got.Missing[0].Row, "halogen"))
				assert.Equal(t, []string{"Marram: halogen"}, rows(r.ImportStatus(10).Missing), "the search still reads the libraries")
				assert.Empty(t, r.online.asked())
			}
			if tc.matchedOnly > 0 {
				done, err := r.ImportFinish(context.Background(), got.Job, true)
				require.NoError(t, err)
				assert.Equal(t, tc.matchedOnly, done.Playlists[0].Songs, "matched only")
			}
		})
	}
}

var errSignedOut = errors.New("signed out")

type busy struct{}

func (busy) Error() string   { return "HTTP 500" }
func (busy) Temporary() bool { return true }

// four songs no library has for certain, the last one with a doubtful match
const unsure = "title,artist\nArgon,Neon Tundra\nMarram,Saltwater Choir\nKitchen Radio,The Low Orchard\nTideline (Live),Velvet Harbour\n"

// An outage is waited out and one unanswered song is passed over; a catalog
// that keeps failing is given up on after three songs, without waiting.
func TestWhenTheCatalogFails(t *testing.T) {
	five := func(err error) []error { return []error{err, err, err, err, err} }
	const marram = "title,artist,duration\nMarram,Saltwater Choir,187\n"
	for name, tc := range map[string]struct {
		errs   []error
		down   error
		csv    string
		counts []int // matched, to check, not found
		asked  int
		online string
		paused string
	}{
		"rate limit":            {errs: five(source.ErrRateLimited), csv: marram, counts: []int{1, 0, 0}, asked: 6, online: "on", paused: "rateLimited"},
		"lost connection":       {errs: five(source.ErrNoConnection), csv: marram, counts: []int{1, 0, 0}, asked: 6, online: "on", paused: "noConnection"},
		"one song unanswered":   {errs: []error{busy{}, busy{}}, csv: "title,artist,duration\nArgon,Neon Tundra,100\nMarram,Saltwater Choir,187\n", counts: []int{1, 0, 1}, asked: 3, online: "on", paused: "noAnswer"},
		"signed out":            {down: errSignedOut, csv: unsure, counts: []int{0, 1, 3}, asked: 3, online: "failed"},
		"a reply it can't read": {down: errors.New("unexpected reply"), csv: unsure, counts: []int{0, 1, 3}, asked: 3, online: "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			r := importing(t)
			if tc.down != nil {
				r.Retry = time.Hour
			}
			r.online.errs, r.online.down = tc.errs, tc.down
			r.online.answers["saltwater choir marram"] = []source.Track{{ID: "marram", Title: "Marram", Artist: "Saltwater Choir", Duration: 187}}

			got := r.start(t, tc.csv)

			assert.Equal(t, tc.counts, []int{got.Matched, got.ToCheck, got.NotFound}, "no song is given up as not found over an outage")
			assert.Len(t, r.online.asked(), tc.asked)
			assert.Equal(t, tc.online, got.Online)
			if tc.paused != "" {
				assert.Contains(t, r.seen(), "paused:"+tc.paused)
			}
			if tc.down != nil {
				assert.Equal(t, []string{"Tideline (Live): tideline"}, rows(got.Check), "what the libraries found stays")
			}
		})
	}
}

// One import is cancelled, one goes on without the catalog and tries it again.
func TestAnImportWithoutItsCatalog(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	r := importing(t)
	w := dial(s.T, func() *Service { return r.Service }, "")
	r.Retry = time.Hour
	set := func(down error, hold chan struct{}) {
		r.online.mu.Lock()
		defer r.online.mu.Unlock()
		r.online.down, r.online.hold = down, hold
	}

	s.Step("one job at a time, finished only once matched, and cancelling leaves nothing")
	set(nil, make(chan struct{}))
	state, err := r.ImportOpen(ctx, write(s.T, "songs.csv", unsure))
	require.NoError(s, err)
	require.NoError(s, r.ImportStart(state.Job, nil))
	_, err = r.ImportOpen(ctx, write(s.T, "more.csv", unsure))
	assert.ErrorIs(s, err, ErrImportRunning)
	_, err = r.ImportFinish(ctx, state.Job, false)
	assert.Error(s, err)
	w.do(s, "imports.cancel", map[string]any{"job": state.Job}, nil)
	r.Wait()
	assert.Equal(s, ImportNone, r.ImportStatus(10).State)
	lists, err := r.Store.List(ctx)
	require.NoError(s, err)
	assert.Empty(s, lists)

	s.Step("a paused import goes on without the catalog")
	set(source.ErrNoConnection, nil)
	state, err = r.ImportOpen(ctx, write(s.T, "songs.csv", unsure))
	require.NoError(s, err)
	require.NoError(s, r.ImportStart(state.Job, nil))
	r.until(s, ImportPaused)
	w.do(s, "imports.skipOnline", map[string]any{"job": state.Job}, nil)
	got := r.until(s, ImportCheck)
	assert.Equal(s, "skipped", got.Online)
	assert.Len(s, r.online.asked(), 1)
	assert.Equal(s, []int{0, 1, 3}, []int{got.Matched, got.ToCheck, got.NotFound})
	r.ImportCancel(state.Job)
	r.Wait()

	s.Step("a search keeps what the libraries found when the catalog fails")
	set(errSignedOut, nil)
	state, err = r.ImportOpen(ctx, write(s.T, "songs.csv", unsure))
	require.NoError(s, err)
	require.NoError(s, r.ImportStart(state.Job, nil))
	got = r.until(s, ImportCheck)
	require.Equal(s, "failed", got.Online)
	require.NoError(s, r.ImportSearch(ctx, state.Job, 1, "halogen"))
	assert.Contains(s, rows(r.ImportStatus(10).Missing), "Marram: halogen")
	assert.ErrorIs(s, r.ImportSearch(ctx, state.Job, 1, "nothing at all"), errSignedOut)

	s.Step("trying again asks for the songs never answered and keeps a pick made by hand")
	require.NoError(s, r.ImportPick(state.Job, got.Check[0].Row, -1))
	r.online.mu.Lock()
	r.online.down = nil
	r.online.answers["neon tundra argon"] = []source.Track{{ID: "argon", Title: "Argon", Artist: "Neon Tundra", Duration: 100}}
	r.online.mu.Unlock()
	w.do(s, "imports.retryOnline", map[string]any{"job": state.Job}, nil)
	got = r.until(s, ImportCheck)
	assert.Equal(s, "on", got.Online)
	require.NotEmpty(s, got.Check)
	assert.Equal(s, "Argon: *argon", rows(got.Check)[0])
	assert.Contains(s, rows(got.Check), "Tideline (Live): tideline")
	assert.NotEmpty(s, w.send(s, "imports.retryOnline", map[string]any{"job": state.Job}, nil), "nothing failed")
}

func TestAnImportThatCannotBeWrittenIsStillThereAfterwards(t *testing.T) {
	ctx := context.Background()
	s := testenv.NewSteps(t)
	r := importing(t)
	_, err := r.Store.db.Exec(`CREATE TRIGGER full BEFORE INSERT ON playlists WHEN NEW.name = 'Evening' BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	require.NoError(s, err)
	got := r.start(s.T, "title,artist,playlist\nHalogen,Neon Tundra,Morning\nTideline,Velvet Harbour,Evening\n")

	s.Step("the list that was written leaves the page and takes no change")
	done, err := r.ImportFinish(ctx, got.Job, false)
	require.Error(s, err)
	assert.Len(s, done.Playlists, 1)
	status := r.ImportStatus(10)
	assert.Equal(s, ImportCheck, status.State)
	assert.Equal(s, 1, status.Import)
	assert.Len(s, status.Check, 1)
	assert.Error(s, r.ImportPick(got.Job, 0, -1))

	s.Step("trying again reports every playlist and writes none twice")
	_, err = r.Store.db.Exec(`DROP TRIGGER full`)
	require.NoError(s, err)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	done, err = r.ImportFinish(gone, got.Job, false)
	require.NoError(s, err, "writing doesn't stop with the connection that asked for it")
	assert.Len(s, done.Playlists, 2)
	all, err := r.Store.List(ctx)
	require.NoError(s, err)
	assert.Len(s, all, 2)
	assert.Empty(s, r.ImportStatus(0).State)
}

func TestSongsOfALibraryTurnedOffInTheMeantime(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		csv     string
		songs   int // imported while the library is off, 0 for a refusal
		counted []int
	}{
		"are left out":                 {"title,artist\nHalogen,Neon Tundra\nFerry Lights,Paper Lanterns\n", 1, []int{1, 1}},
		"keep the import if all of it": {"title,artist\nFerry Lights,Paper Lanterns\n", 0, []int{0, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			r := importing(t)
			got := r.start(t, tc.csv)
			require.NoError(t, r.Libraries.Store().SetEnabled(ctx, "srv", false))
			status := r.ImportStatus(10)
			assert.Equal(t, tc.counted, []int{status.Import, status.TurnedOff})

			done, err := r.ImportFinish(ctx, got.Job, false)

			if tc.songs > 0 {
				require.NoError(t, err)
				require.Len(t, done.Playlists, 1)
				assert.Equal(t, tc.songs, done.Playlists[0].Songs)
				return
			}
			assert.ErrorIs(t, err, errLibraryOff)
			assert.Equal(t, []string{"Ferry Lights: *lights"}, rows(r.ImportStatus(10).Check), "the job and its picks stay")
			require.NoError(t, r.Libraries.Store().SetEnabled(ctx, "srv", true))
			done, err = r.ImportFinish(ctx, got.Job, false)
			require.NoError(t, err)
			assert.Len(t, done.Playlists, 1)
		})
	}
}
