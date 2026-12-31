package playlists

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/match"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The job that matches another service's export: one at a time, in memory, so
// it goes on with no window open and is gone after a restart. Playlists are
// only written when it is finished.

const (
	TopicImports = "imports"

	ImportNone     = ""
	ImportChoose   = "choose"
	ImportMatching = "matching"
	ImportPaused   = "paused"
	ImportCheck    = "check"

	maxCandidates = 5
	maxSearched   = 10
	searchTimeout = 30 * time.Second
	// The waits of a paused job double from Retry up to this many times it.
	maxBackoff = 20
	// A song the catalog doesn't answer this often is matched without it, and
	// after maxFailed such songs in a row so are all that follow.
	maxTries  = 2
	maxFailed = 3
	// progressEvery spaces the events of a fast matching.
	progressEvery = 200 * time.Millisecond
)

var (
	// ErrImportRunning refuses a second file while one is imported.
	ErrImportRunning = source.CodeError{Code: "importRunning", Message: "an import is still running"}
	errLibraryOff    = source.CodeError{Code: "importLibraryOff", Message: "the matched source is turned off"}
	errNoImport      = errors.New("there is no such import")
)

// ImportListState is one playlist of the file.
type ImportListState struct {
	Name   string `json:"name"`
	Songs  int    `json:"songs"`
	Chosen bool   `json:"chosen"`
}

// ImportRow is a song of the file and the tracks that could be it.
type ImportRow struct {
	Row    int    `json:"row"`
	List   int    `json:"list"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	// Candidates are best first; Pick is the one to import, -1 to leave the
	// song out.
	Candidates []source.Track `json:"candidates"`
	Pick       int            `json:"pick"`
}

// ImportState is the job as the window shows it.
type ImportState struct {
	// Handled says the file is one an import job reads.
	Handled bool              `json:"handled,omitempty"`
	Job     string            `json:"job"`
	File    string            `json:"file"`
	State   string            `json:"state"`
	Lists   []ImportListState `json:"lists"`
	Done    int               `json:"done"`
	Total   int               `json:"total"`
	// Code says why a paused job waits.
	Code string `json:"code,omitempty"`
	// Online is on, off (by the setting), none (no library has a catalog),
	// failed (it kept failing) or skipped (by the user).
	Online   string `json:"online"`
	Matched  int    `json:"matched"`
	ToCheck  int    `json:"toCheck"`
	NotFound int    `json:"notFound"`
	// Import is how many songs finishing would take.
	Import int `json:"toImport"`
	// TurnedOff counts picked songs whose library is off
	TurnedOff int `json:"turnedOff"`

	Check   []ImportRow `json:"check,omitempty"`
	Missing []ImportRow `json:"missing,omitempty"`
	Sure    []ImportRow `json:"sure,omitempty"`
}

// ImportEvent is what the imports topic carries: the state without rows.
type ImportEvent struct {
	Type string `json:"type"`
	ImportState
}

// ImportDone is what finishing made.
type ImportDone struct {
	Playlists []ImportedList `json:"playlists"`
}

type ImportedList struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Songs int    `json:"songs"`
}

type section int

const (
	sectionSure section = iota
	sectionCheck
	sectionMissing
)

type jobRow struct {
	ImportRow
	song    ImportSong
	section section
	// chosen by hand, which another try of the online search leaves alone
	touched bool
}

// importJob is guarded by Service.importMu.
type importJob struct {
	id, file, state, code, online string
	lists                         []ImportList
	chosen                        []bool
	rows                          []jobRow
	done                          int
	cancel                        context.CancelFunc
	// online requests and their waits end with onlineCtx
	onlineCtx context.Context
	skip      context.CancelFunc
	// while finishing the job takes no more changes; written are the playlists
	// made of its lists so far, by position
	finishing bool
	written   map[int]ImportedList
	// enabled are the libraries songs can be taken from, nil for all
	enabled map[string]bool
}

// ImportOpen reads a file and keeps it as the job to start. A file Import
// reads is not Handled.
func (s *Service) ImportOpen(ctx context.Context, path string) (ImportState, error) {
	lists, err := ReadImport(path)
	if err != nil || lists == nil {
		return ImportState{}, err
	}
	online := s.onlineState(ctx)
	s.importMu.Lock()
	defer s.importMu.Unlock()
	// A job not started yet makes way.
	if s.job != nil && s.job.state != ImportChoose {
		return ImportState{}, ErrImportRunning
	}
	s.job = &importJob{id: source.NewID(), file: path, state: ImportChoose, online: online,
		lists: lists, chosen: make([]bool, len(lists)), written: map[int]ImportedList{}}
	for i := range s.job.chosen {
		s.job.chosen[i] = true
	}
	s.publishLocked()
	state := s.stateLocked(0)
	state.Handled = true
	return state, nil
}

// ImportStart matches the lists at the given positions; all of them when none
// are named.
func (s *Service) ImportStart(id string, lists []int) error {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	j := s.job
	if j == nil || j.id != id || j.state != ImportChoose {
		return errNoImport
	}
	if len(lists) > 0 {
		clear(j.chosen)
		for _, n := range lists {
			if n < 0 || n >= len(j.lists) {
				return errors.New("there is no playlist at that position")
			}
			j.chosen[n] = true
		}
	}
	for n, l := range j.lists {
		if !j.chosen[n] {
			continue
		}
		for _, song := range l.Songs {
			j.rows = append(j.rows, jobRow{song: song, ImportRow: ImportRow{Row: len(j.rows), List: n,
				Title: song.Title, Artist: song.Artist, Candidates: []source.Track{}, Pick: -1}})
		}
	}
	todo := make([]int, len(j.rows))
	for i := range todo {
		todo[i] = i
	}
	s.matchLocked(j, todo)
	return nil
}

// matchLocked matches the rows at todo in the background.
func (s *Service) matchLocked(j *importJob, todo []int) {
	ctx, cancel := context.WithCancel(s.Ctx)
	j.state, j.code, j.cancel = ImportMatching, "", cancel
	j.onlineCtx, j.skip = context.WithCancel(ctx)
	j.done = len(j.rows) - len(todo)
	s.publishLocked()
	s.background.Go(func() {
		defer cancel()
		if err := s.matchJob(ctx, j, todo); err != nil && ctx.Err() == nil {
			log.Warnf("import: matching stopped: %v", err)
			s.ImportCancel(j.id)
		}
	})
}

// ImportRetryOnline asks the online search, given up on, again for the songs
// that matched without certainty.
func (s *Service) ImportRetryOnline(id string) error {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	j := s.job
	if j == nil || j.id != id || j.state != ImportCheck || j.finishing || j.online != "failed" {
		return errNoImport
	}
	var todo []int
	for i, r := range j.rows {
		if _, done := j.written[r.List]; !done && !r.touched && r.section != sectionSure {
			todo = append(todo, i)
		}
	}
	j.online = "on"
	s.matchLocked(j, todo)
	return nil
}

// ImportSkipOnline goes on matching with the libraries alone.
func (s *Service) ImportSkipOnline(id string) error {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	j := s.job
	if j == nil || j.id != id || j.state != ImportMatching && j.state != ImportPaused {
		return errNoImport
	}
	j.skip()
	j.state, j.code, j.online = ImportMatching, "", "skipped"
	s.publishLocked()
	return nil
}

func (s *Service) ImportCancel(id string) {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	if s.job == nil || s.job.id != id || s.job.finishing {
		return
	}
	s.dropLocked()
}

func (s *Service) dropLocked() {
	if s.job.cancel != nil {
		s.job.cancel()
	}
	s.job = nil
	s.publishLocked()
}

func (j *importJob) takes(t source.Track) bool { return j.enabled == nil || j.enabled[t.Library] }

// enabled are the libraries that are on, which may have changed since the
// songs matched.
func (s *Service) enabled(ctx context.Context) (map[string]bool, error) {
	libs, err := s.Libraries.Store().Libraries(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, l := range libs {
		out[l.ID] = l.Enabled
	}
	return out, nil
}

// ImportStatus is the job with at most limit rows of each section.
func (s *Service) ImportStatus(limit int) ImportState {
	enabled, err := s.enabled(s.Ctx)
	s.importMu.Lock()
	defer s.importMu.Unlock()
	if err == nil && s.job != nil {
		s.job.enabled = enabled
	}
	return s.stateLocked(limit)
}

func (s *Service) stateLocked(limit int) ImportState {
	j := s.job
	if j == nil {
		return ImportState{Lists: []ImportListState{}}
	}
	out := ImportState{Job: j.id, File: j.file, State: j.state, Code: j.code, Online: j.online, Done: j.done, Total: len(j.rows),
		Lists: make([]ImportListState, len(j.lists))}
	for i, l := range j.lists {
		out.Lists[i] = ImportListState{Name: l.Name, Songs: len(l.Songs), Chosen: j.chosen[i]}
	}
	if j.state != ImportCheck {
		return out
	}
	for _, r := range j.rows {
		if _, done := j.written[r.List]; done {
			continue
		}
		count, list := &out.Matched, &out.Sure
		switch r.section {
		case sectionCheck:
			count, list = &out.ToCheck, &out.Check
		case sectionMissing:
			count, list = &out.NotFound, &out.Missing
		}
		*count++
		switch {
		case r.Pick < 0:
		case j.takes(r.Candidates[r.Pick]):
			out.Import++
		default:
			out.TurnedOff++
		}
		if len(*list) < limit {
			*list = append(*list, r.ImportRow)
		}
	}
	return out
}

func (s *Service) publishLocked() {
	s.Publish(TopicImports, ImportEvent{Type: "changed", ImportState: s.stateLocked(0)})
}

// rowLocked is a row of the job being checked.
func (s *Service) rowLocked(id string, row int) (*jobRow, error) {
	if s.job == nil || s.job.id != id || s.job.state != ImportCheck || s.job.finishing || row < 0 || row >= len(s.job.rows) {
		return nil, errNoImport
	}
	if _, done := s.job.written[s.job.rows[row].List]; done {
		return nil, errNoImport
	}
	return &s.job.rows[row], nil
}

// ImportPick takes the candidate of a row, or with -1 leaves the song out.
func (s *Service) ImportPick(id string, row, candidate int) error {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	r, err := s.rowLocked(id, row)
	if err != nil {
		return err
	}
	if candidate < -1 || candidate >= len(r.Candidates) {
		return errors.New("there is no match at that position")
	}
	r.Pick, r.touched = candidate, true
	s.publishLocked()
	return nil
}

// ImportSearch looks the libraries, and with online search on the catalog, up
// for what the user typed and offers that for the row. A picked track stays.
func (s *Service) ImportSearch(ctx context.Context, id string, row int, query string) error {
	query = source.Clean(query)
	if query == "" {
		return errors.New("empty search")
	}
	s.importMu.Lock()
	_, err := s.rowLocked(id, row)
	s.importMu.Unlock()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	found, err := s.searchLibraries(ctx, query)
	if err != nil {
		return err
	}
	if src := s.catalog(ctx); src != nil && s.Online() {
		res, err := src.CatalogSearch(ctx, query, maxSearched)
		switch {
		case err == nil:
			found = append(found, res.Tracks...)
		// What the libraries hold is offered all the same.
		case len(found) == 0:
			return source.Unreachable(err)
		}
	}
	s.importMu.Lock()
	defer s.importMu.Unlock()
	r, err := s.rowLocked(id, row)
	if err != nil {
		return err
	}
	list := []source.Track{}
	if r.Pick >= 0 {
		list = append(list, r.Candidates[r.Pick])
		r.Pick = 0
	}
	for _, t := range found {
		if !slices.ContainsFunc(list, func(o source.Track) bool { return o.Ref() == t.Ref() }) && len(list) <= maxSearched {
			list = append(list, t)
		}
	}
	r.Candidates, r.touched = list, true
	s.publishLocked()
	return nil
}

func (s *Service) searchLibraries(ctx context.Context, query string) ([]source.Track, error) {
	libs, err := s.Libraries.Store().Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var out []source.Track
	for _, l := range libs {
		if !l.Enabled {
			continue
		}
		res, err := s.Libraries.Store().Search(ctx, l.ID, query, maxCandidates)
		if err != nil {
			return nil, err
		}
		out = append(out, res.Tracks...)
	}
	return out, nil
}

// ImportFinish makes a local playlist of each chosen list, in the file's
// order; with matchedOnly the songs that wanted checking are left out.
func (s *Service) ImportFinish(_ context.Context, id string, matchedOnly bool) (ImportDone, error) {
	done := ImportDone{Playlists: []ImportedList{}}
	// Not with the request: a client that goes away leaves no half an import.
	ctx := s.Ctx
	enabled, err := s.enabled(ctx)
	if err != nil {
		return done, err
	}
	s.importMu.Lock()
	j := s.job
	if j == nil || j.id != id || j.state != ImportCheck || j.finishing {
		s.importMu.Unlock()
		return done, errNoImport
	}
	j.enabled = enabled
	tracks := make([][]source.Track, len(j.lists))
	write, off := 0, 0
	for _, r := range j.rows {
		if _, made := j.written[r.List]; made || r.Pick < 0 || matchedOnly && r.section != sectionSure {
			continue
		}
		if !j.takes(r.Candidates[r.Pick]) {
			off++
			continue
		}
		tracks[r.List] = append(tracks[r.List], r.Candidates[r.Pick])
		write++
	}
	if write == 0 && off > 0 {
		s.publishLocked()
		s.importMu.Unlock()
		return done, errLibraryOff
	}
	j.finishing = true
	s.importMu.Unlock()
	var ids []string
	for n, l := range j.lists {
		if made, ok := j.written[n]; ok {
			done.Playlists = append(done.Playlists, made)
			continue
		}
		if len(tracks[n]) == 0 {
			continue
		}
		p, err := s.Store.Create(ctx, l.Name, tracks[n])
		if err != nil {
			// The job stays with its picks, for another try.
			s.importMu.Lock()
			j.finishing = false
			s.publishLocked()
			s.importMu.Unlock()
			s.Complete(ids...)
			return done, err
		}
		made := ImportedList{ID: p.ID, Name: p.Name, Songs: len(tracks[n])}
		s.importMu.Lock()
		j.written[n] = made
		s.importMu.Unlock()
		s.changed(p.ID)
		ids = append(ids, p.ID)
		done.Playlists = append(done.Playlists, made)
	}
	s.importMu.Lock()
	s.dropLocked()
	s.importMu.Unlock()
	s.Complete(ids...)
	return done, nil
}

// catalog is the first working library with an online catalog, or nil.
func (s *Service) catalog(ctx context.Context) source.OnlineCatalog {
	srcs, err := s.Libraries.Working(ctx)
	if err != nil {
		return nil
	}
	for _, src := range srcs {
		if c, ok := src.(source.OnlineCatalog); ok {
			return c
		}
	}
	return nil
}

func (s *Service) onlineState(ctx context.Context) string {
	switch {
	case s.catalog(ctx) == nil:
		return "none"
	case !s.Online():
		return "off"
	}
	return "on"
}

// index reads every enabled library once and keeps the tracks whose title one
// of the songs has.
func (s *Service) index(ctx context.Context, songs []match.Song) (map[string][]source.Track, error) {
	out := map[string][]source.Track{}
	for _, song := range songs {
		out[song.Title()] = nil
	}
	delete(out, "")
	libs, err := s.Libraries.Store().Libraries(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range libs {
		if !l.Enabled {
			continue
		}
		err := s.Libraries.Store().EachTrack(ctx, l.ID, func(t source.Track) {
			key := match.Parse(source.Track{Title: t.Title}).Title()
			if list, ok := out[key]; ok {
				out[key] = append(list, t)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// wantedSong is a song of the file as match takes it.
func wantedSong(s ImportSong) source.Track {
	return source.Track{Title: s.Title, Artist: s.Artist, Album: s.Album, Duration: s.Duration}
}

type candidate struct {
	track   source.Track
	verdict match.Verdict
	album   bool
	off     float64
	certain bool
	// other says it is another version of the song
	other bool
}

// rank keeps the tracks that could be the song, best first.
func rank(song source.Track, tracks []source.Track) []candidate {
	want := match.Parse(song)
	var out []candidate
	for _, t := range tracks {
		got := match.Parse(t)
		c := candidate{track: t, verdict: want.Compare(got), album: want.SameRelease(got), off: math.Inf(1), other: want.OtherVersion(got)}
		if c.verdict == match.No {
			continue
		}
		if song.Duration > 0 && t.Duration > 0 {
			c.off = math.Abs(song.Duration - t.Duration)
		}
		// A file without lengths still says which release it means. A music
		// video may differ from the song in ways its name doesn't tell.
		c.certain = !t.Video && (c.verdict == match.Same || song.Duration == 0 && c.album)
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b candidate) int {
		return cmp.Or(boolFirst(a.certain, b.certain), cmp.Compare(b.verdict, a.verdict), boolFirst(a.album, b.album), cmp.Compare(a.off, b.off))
	})
	// Two tracks that are equally good make neither of them certain.
	if len(out) > 0 && out[0].certain && slices.ContainsFunc(out[1:], func(c candidate) bool { return rivals(out[0], c) }) {
		for i := range out {
			out[i].certain = false
		}
	}
	return out
}

// rivals says whether another certain candidate is a different recording from
// the best one, and not a copy of it.
func rivals(best, other candidate) bool {
	a, b := best.track, other.track
	if !other.certain || other.album != best.album {
		return false
	}
	return math.Abs(a.Duration-b.Duration) > 3 ||
		a.Library == b.Library && a.Album == b.Album && (a.DiscNo != b.DiscNo || a.TrackNo != b.TrackNo)
}

func boolFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// matcher is what one job remembers while it matches.
type matcher struct {
	links []source.Source
	index map[string][]source.Track
	asked map[string][]source.Track
	said  time.Time
	// failed counts the songs in a row the catalog didn't answer.
	failed int
}

func (s *Service) matchJob(ctx context.Context, j *importJob, todo []int) error {
	// Only the job's goroutine changes rows while it is matching.
	links, err := s.Libraries.LinkSources(ctx)
	if err != nil {
		return err
	}
	songs := make([]match.Song, len(j.rows))
	for i := range j.rows {
		songs[i] = match.Parse(wantedSong(j.rows[i].song))
	}
	m := &matcher{links: links, asked: map[string][]source.Track{}}
	if m.index, err = s.index(ctx, songs); err != nil {
		return err
	}
	for _, i := range todo {
		r := j.rows[i]
		r.Candidates, r.Pick = []source.Track{}, -1
		if err := s.matchRow(ctx, j, m, &r, songs[i].Title()); err != nil {
			return err
		}
		s.importMu.Lock()
		j.rows[i] = r
		j.done++
		if time.Since(m.said) >= progressEvery && s.job == j {
			m.said = time.Now()
			s.publishLocked()
		}
		s.importMu.Unlock()
	}
	s.importMu.Lock()
	defer s.importMu.Unlock()
	if s.job == j {
		j.state = ImportCheck
		s.publishLocked()
	}
	return ctx.Err()
}

func (s *Service) matchRow(ctx context.Context, j *importJob, m *matcher, r *jobRow, title string) error {
	if t, ok, err := s.linked(ctx, m.links, r.song); err != nil {
		return err
	} else if ok {
		r.Candidates, r.Pick, r.section = []source.Track{t}, 0, sectionSure
		return nil
	}
	song := wantedSong(r.song)
	tracks := m.index[title]
	found := rank(song, tracks)
	if (len(found) == 0 || !found[0].certain) && m.failed < maxFailed && title != "" {
		online, err := s.ask(ctx, j, m, r.song)
		if err != nil {
			return err
		}
		found = rank(song, append(slices.Clone(tracks), online...))
	}
	r.section = sectionMissing
	if len(found) == 0 {
		return nil
	}
	if r.section = sectionCheck; found[0].certain {
		r.section, found = sectionSure, found[:1]
	}
	for _, c := range found[:min(len(found), maxCandidates)] {
		r.Candidates = append(r.Candidates, c.track)
	}
	// A song found in another version only starts as left out.
	r.Pick = slices.IndexFunc(found[:len(r.Candidates)], func(c candidate) bool { return !c.other })
	return nil
}

// linked is the track a song's link names, the indexed one where there is one.
func (s *Service) linked(ctx context.Context, srcs []source.Source, song ImportSong) (source.Track, bool, error) {
	if song.URL == "" {
		return source.Track{}, false, nil
	}
	t, ok := library.ResolveLink(srcs, song.URL)
	if !ok {
		return source.Track{}, false, nil
	}
	t.Title, t.Artist, t.Album, t.Duration = song.Title, song.Artist, song.Album, song.Duration
	rows, err := s.Libraries.Store().TracksByID(ctx, t.Library, []string{t.ID})
	if row, ok := rows[t.ID]; ok {
		t = row
	}
	return t, true, err
}

type trouble int

const (
	// outage passes and is waited out: a rate limit, no connection.
	outage trouble = iota
	// slow is a request with no answer, tried once more.
	slow
	// broken would fail the same way again.
	broken
)

func troubleOf(err error) (code string, kind trouble) {
	err = source.Unreachable(err)
	var netErr net.Error
	var later interface{ Temporary() bool }
	switch {
	case errors.Is(err, source.ErrRateLimited), errors.Is(err, source.ErrTooManyRequests):
		return source.ErrRateLimited.Code, outage
	// A deadline is a net.Error too.
	case errors.Is(err, source.ErrTimedOut), errors.Is(err, context.DeadlineExceeded):
		return "noAnswer", slow
	case errors.Is(err, source.ErrNoConnection), errors.As(err, &netErr):
		return source.ErrNoConnection.Code, outage
	case errors.As(err, &later) && later.Temporary():
		return "noAnswer", slow
	}
	return "", broken
}

// ask is the catalog's answer for a song, nil where there is none to have:
// online search off or skipped, no library with a catalog left, or a catalog
// that doesn't answer. A rate limit or a lost connection is waited out, so it
// never makes a song "not found".
func (s *Service) ask(ctx context.Context, j *importJob, m *matcher, song ImportSong) ([]source.Track, error) {
	query := song.Artist + " " + song.Title
	if found, ok := m.asked[query]; ok {
		return found, nil
	}
	online := j.onlineCtx
	// The wait between two requests; a skip ends it.
	if len(m.asked) > 0 {
		_ = sleep(online, s.Pause)
	}
	wait, tries := s.Retry, 0
	for ctx.Err() == nil && online.Err() == nil {
		// Looked up each time: the library may be turned off or removed by now.
		catalog := s.catalog(ctx)
		if catalog == nil {
			break
		}
		if !s.Online() {
			s.setOnline(j, "off")
			break
		}
		rctx, cancel := context.WithTimeout(online, searchTimeout)
		res, err := catalog.CatalogSearch(rctx, query, maxSearched)
		cancel()
		if online.Err() != nil {
			break
		}
		if err == nil {
			m.failed = 0
			s.pause(j, "")
			s.setOnline(j, "on")
			m.asked[query] = res.Tracks
			return res.Tracks, nil
		}
		code, kind := troubleOf(err)
		if kind == slow {
			tries++
		}
		if kind == broken || tries >= maxTries {
			log.Infof("import: the catalog can't answer for a song: %s", logtext.Clean(err.Error()))
			s.pause(j, "")
			m.asked[query] = nil
			if m.failed++; m.failed >= maxFailed {
				s.setOnline(j, "failed")
			}
			break
		}
		s.pause(j, code)
		d := wait
		if held, ok := source.HeldFor(err); ok {
			d = max(d, held)
		}
		_ = sleep(online, d)
		wait = min(2*wait, maxBackoff*s.Retry)
	}
	return nil, ctx.Err()
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// pause marks the job as waiting for code, or with "" as matching again.
func (s *Service) pause(j *importJob, code string) {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	if s.job != j || j.code == code || j.onlineCtx.Err() != nil {
		return
	}
	j.code, j.state = code, ImportMatching
	if code != "" {
		j.state = ImportPaused
	}
	s.publishLocked()
}

// setOnline keeps "skipped", which the user chose.
func (s *Service) setOnline(j *importJob, online string) {
	s.importMu.Lock()
	defer s.importMu.Unlock()
	if s.job != j || j.online == online || j.onlineCtx.Err() != nil {
		return
	}
	j.online = online
	s.publishLocked()
}
