package saverules

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-player/core/internal/holdoff"
	"github.com/Conava/dux-player/core/internal/library"
	"github.com/Conava/dux-player/core/internal/source"
)

// Topic carries progress: {type:"progress", done, total, waiting}, {type:"done",
// saved, failed} and {type:"failed", track, code, error}. waiting is the code
// of what holds the rest up, absent while tracks are being saved.
const Topic = "save"

const (
	// maxFailEvents bounds the failures one run reports one by one; the
	// rest only count in its done event.
	maxFailEvents = 3
	maxTracks     = 5000
	pageSize      = 500
	nameTimeout   = 20 * time.Second
	codeFailed    = "saveFailed"
	// refusedLimit is how many refused streams in a row make a library's
	// tracks wait for refusedWait.
	refusedLimit = 5
	refusedWait  = 15 * time.Minute
	codeRefused  = "streamRefused"
	// A download that breaks off is made again later, this many times.
	maxBroken  = 2
	brokenWait = time.Minute
	// An album that can't be read is asked for again this many times, each
	// four times as long after the last. After that a track picked by hand is
	// saved without its place in the album; a rule tries again after a sync.
	maxAlbumTries = 5
	codeMetered   = "metered"
	// closeTimeout is how long closing waits for a write to a share that no
	// longer answers.
	closeTimeout = 5 * time.Second
)

// Config is what a Runner needs from outside.
type Config struct {
	// DataDir holds saved.db; ConfigDir save-rules.json.
	DataDir   string
	ConfigDir string
	Libraries *library.Manager
	Publish   func(topic string, data any)
	// Metered says whether the connection is metered: rules wait then, and
	// tracks picked by hand don't. Nil is never metered.
	Metered func() bool
}

// task is work waiting to be expanded into tracks: a rule's scope, or tracks
// picked by hand, known already or not.
type task struct {
	rule   Rule
	folder string
	mount  string
	refs   []source.Ref
	tracks []source.Track
	// until is when a task that failed is tried again at the earliest.
	until time.Time
	// single looks one ref up at a time, after the tracks found so far.
	single bool
}

func (t task) library() string {
	switch {
	case t.rule.ID != "":
		return t.rule.Library
	case len(t.refs) > 0:
		return t.refs[0].Library
	}
	return ""
}

type job struct {
	track  source.Track
	folder string
	mount  string
	// rules are the ids of the rules that want it; hand says that it was picked
	// by hand, perhaps as well.
	rules []string
	hand  bool
	// broken and album count the downloads that broke off and the albums that
	// couldn't be read, one after the other.
	broken, album int
}

func (j job) key() jobKey { return jobKey{j.folder, j.track.Ref()} }

type jobKey struct {
	folder string
	ref    source.Ref
}

// Runner keeps the rules and writes the files, one track at a time.
type Runner struct {
	cfg    Config
	db     *library.DB
	client *http.Client
	stall  time.Duration
	pause  time.Duration
	poll   time.Duration
	// workDir is where files are made ready.
	workDir string
	board   *holdoff.Board
	// albums and unsettled belong to the worker. albums are those looked up to
	// complete tracks; unsettled says that files of a share that went away are
	// still to be cleared up.
	albums    map[source.Ref]source.Album
	unsettled bool

	ctx  context.Context
	stop context.CancelFunc
	work sync.WaitGroup

	rulesMu sync.Mutex
	// queueMu is held while tracks go from a task into the queue and while some
	// are taken out, so that none slips in behind a removal. It comes before mu.
	queueMu sync.Mutex
	mu      sync.Mutex
	file    ruleFile
	tasks   []task
	jobs    []job
	queued  map[jobKey]bool
	current *job
	// saving and cancel are the context of the current job.
	saving  context.Context
	cancel  context.CancelFunc
	folders map[string]folderHold
	busy    bool
	wake    chan struct{}
	// The counters of the run in progress, and whether it was reported.
	total, done, saved, failed int
	reported                   bool
	waiting                    string
	// metered is the connection at the last look at the queue.
	metered bool
	// refused counts refused streams in a row.
	refused int
}

// folderHold is a folder that takes no files until then.
type folderHold struct {
	code  string
	until time.Time
}

// Open reads the rules and opens the state database.
func Open(ctx context.Context, cfg Config) (*Runner, error) {
	db, err := library.OpenDB(ctx, filepath.Join(cfg.DataDir, "saved.db"), migrations)
	if err != nil {
		return nil, err
	}
	// What an earlier run left there is of no use.
	work := filepath.Join(cfg.DataDir, "saving")
	_ = os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o700); err != nil {
		db.Close()
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 30 * time.Second
	r := &Runner{cfg: cfg, db: db, stall: stallTimeout, pause: holdoff.Pause, poll: holdoff.Poll, queued: map[jobKey]bool{},
		workDir: work, board: holdoff.New(cfg.Libraries.StreamsWait),
		albums: map[source.Ref]source.Album{}, folders: map[string]folderHold{}, wake: make(chan struct{}, 1),
		client: &http.Client{Transport: tr, CheckRedirect: source.SameOrigin}}
	r.ctx, r.stop = context.WithCancel(context.Background())
	r.file, err = readRules(cfg.ConfigDir)
	if err != nil {
		log.Warnf("save: %v", err)
	}
	return r, nil
}

// Resume takes up what an earlier run of the app left to save. It comes before
// any other work.
func (r *Runner) Resume() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy = true
	r.work.Go(func() {
		r.settleWriting()
		r.resumePending("")
		r.run()
	})
}

// Close stops the run and waits for it, but not for long: a write to a share
// that went away can hang for minutes, and is cleared up at the next start.
func (r *Runner) Close() {
	r.mu.Lock()
	r.stop()
	r.mu.Unlock()
	ended := make(chan struct{})
	go func() { r.work.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(closeTimeout):
		log.Warnf("save: a folder doesn't answer, not waiting for it")
	}
	r.db.Close()
}

// Status is what save.status reports.
type Status struct {
	Format  string    `json:"format"`
	Rules   []Rule    `json:"rules"`
	Running *Progress `json:"running"`
}

// Progress is how far the run in progress is.
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
	// Waiting is the code of why nothing is saved right now.
	Waiting string `json:"waiting,omitempty"`
}

// Status lists the format, the rules and the run in progress.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Status{Format: r.file.format, Rules: slices.Clone(r.file.rules)}
	if s.Rules == nil {
		s.Rules = []Rule{}
	}
	if r.busy {
		s.Running = &Progress{r.done, r.total, r.waiting}
	}
	return s
}

// SetFormat chooses the file format of tracks saved from now on.
func (r *Runner) SetFormat(format string) error {
	if format != source.FormatOpus && format != source.FormatAAC {
		return errors.New("format must be opus or aac")
	}
	return r.edit(func(f *ruleFile) error {
		f.format = format
		return nil
	})
}

func (r *Runner) edit(change func(*ruleFile) error) error {
	r.rulesMu.Lock()
	defer r.rulesMu.Unlock()
	r.mu.Lock()
	f := r.file
	f.rules = slices.Clone(f.rules)
	r.mu.Unlock()
	if err := change(&f); err != nil {
		return err
	}
	if err := f.write(r.cfg.ConfigDir); err != nil {
		return err
	}
	r.mu.Lock()
	r.file = f
	r.mu.Unlock()
	return nil
}

// saver returns the library's source when it can write files.
func (r *Runner) saver(ctx context.Context, lib string) error {
	info, err := r.cfg.Libraries.Library(ctx, lib)
	if err != nil {
		return err
	}
	if !info.Enabled {
		return fmt.Errorf("library %s is turned off", info.Name)
	}
	src, err := r.cfg.Libraries.Get(lib)
	if err != nil {
		return err
	}
	if _, ok := src.(source.FormatStream); !ok {
		return fmt.Errorf("library %s can't save files", info.Name)
	}
	return nil
}

// AddRule stores a rule and runs it. A rule that is already there is
// refused.
func (r *Runner) AddRule(ctx context.Context, in Rule) (Rule, error) {
	rule := Rule{ID: newID(), Library: source.Clean(in.Library), Kind: in.Kind, ItemID: source.Clean(in.ItemID)}
	if !slices.Contains(kinds, rule.Kind) {
		return rule, fmt.Errorf("kind must be one of %v", kinds)
	}
	switch {
	case needsItem(rule.Kind) && rule.ItemID == "":
		return rule, fmt.Errorf("a %s rule needs an id", rule.Kind)
	case !needsItem(rule.Kind):
		rule.ItemID = ""
	case len(rule.ItemID) > maxItemID:
		return rule, errors.New("the id is too long")
	}
	folder, err := cleanFolder(in.Folder)
	if err != nil {
		return rule, err
	}
	rule.Folder, rule.Mount = folder, comesAndGoes(folder)
	if err := r.saver(ctx, rule.Library); err != nil {
		return rule, err
	}
	if err := checkFolder(folder, ""); err != nil {
		return rule, err
	}
	rule.Name = r.nameOf(ctx, rule)
	err = r.edit(func(f *ruleFile) error {
		if len(f.rules) >= maxRules {
			return errors.New("there are too many rules")
		}
		if slices.ContainsFunc(f.rules, rule.same) {
			return errors.New("that rule already exists")
		}
		f.rules = append(f.rules, rule)
		return nil
	})
	if err != nil {
		return rule, err
	}
	r.enqueue(task{rule: rule, folder: rule.Folder, mount: rule.Mount})
	return rule, nil
}

// RemoveRule deletes a rule and ends its work. Files it wrote stay.
func (r *Runner) RemoveRule(id string) error {
	err := r.edit(func(f *ruleFile) error {
		n := len(f.rules)
		f.rules = slices.DeleteFunc(f.rules, func(x Rule) bool { return x.ID == id })
		if len(f.rules) == n {
			return errors.New("there is no such rule")
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	r.drop(func(t task) bool { return t.rule.ID == id }, func(j *job) bool {
		j.rules = without(j.rules, id)
		return len(j.rules) == 0 && !j.hand
	})
	return nil
}

// DropLibrary forgets a removed library: its rules, what was left to save and
// the tracks recorded as saved from it. Files already written stay.
func (r *Runner) DropLibrary(ctx context.Context, lib string) error {
	err := r.edit(func(f *ruleFile) error {
		f.rules = slices.DeleteFunc(f.rules, func(x Rule) bool { return x.Library == lib })
		return nil
	})
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	for _, table := range []string{"pending", "saved", "given_up"} {
		if _, derr := r.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE library = ?", lib); err == nil {
			err = derr
		}
	}
	r.drop(func(t task) bool { return t.library() == lib }, func(j *job) bool { return j.track.Library == lib })
	r.board.Drop(lib)
	return err
}

// CancelPending ends the saving of tracks picked by hand, into folder or with
// "" into any, and says how many are no longer saved. Finished files stay, and
// so does what a rule saves.
func (r *Runner) CancelPending(ctx context.Context, folder string) (int, error) {
	if folder != "" {
		folder = filepath.Clean(folder)
	}
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	res, err := r.db.ExecContext(ctx, "DELETE FROM pending WHERE ? = '' OR folder = ?", folder, folder)
	if err != nil {
		return 0, err
	}
	in := func(f string) bool { return folder == "" || f == folder }
	r.drop(func(t task) bool { return t.rule.ID == "" && in(t.folder) }, func(j *job) bool {
		j.hand = j.hand && !in(j.folder)
		return len(j.rules) == 0 && !j.hand
	})
	n, err := res.RowsAffected()
	return int(n), err
}

// SignedIn lets rules try the tracks again that were out of the old session's
// reach.
func (r *Runner) SignedIn(lib string) {
	r.exec("DELETE FROM given_up WHERE library = ?", lib)
}

// without is list less id, as a new one: the worker reads the old one.
func without(list []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == id })
}

// drop takes work out of the queue and ends the track being saved if it is
// among it. jobs may also change who wants a job that stays.
func (r *Runner) drop(tasks func(task) bool, jobs func(*job) bool) {
	r.mu.Lock()
	r.tasks = slices.DeleteFunc(r.tasks, tasks)
	kept := r.jobs[:0]
	for _, j := range r.jobs {
		if !jobs(&j) {
			kept = append(kept, j)
			continue
		}
		delete(r.queued, j.key())
		r.board.Forget(j.track.Ref())
		r.total--
	}
	clear(r.jobs[len(kept):])
	r.jobs = kept
	if r.current != nil && jobs(r.current) {
		r.cancel()
	}
	report := r.reported
	r.mu.Unlock()
	if report {
		r.progress()
	}
	r.wakeUp()
}

func (r *Runner) wakeUp() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// SaveTracks queues tracks to be written into folder, and reports how many.
func (r *Runner) SaveTracks(ctx context.Context, refs []source.Ref, folder string) (int, error) {
	folder, err := cleanFolder(folder)
	if err != nil {
		return 0, err
	}
	refs = dedupe(refs)
	if len(refs) == 0 {
		return 0, errors.New("give at least one track")
	}
	if len(refs) > maxTracks {
		return 0, fmt.Errorf("at most %d tracks at once", maxTracks)
	}
	checked := map[string]bool{}
	for _, ref := range refs {
		if checked[ref.Library] {
			continue
		}
		if err := r.saver(ctx, ref.Library); err != nil {
			return 0, err
		}
		checked[ref.Library] = true
	}
	if err := checkFolder(folder, ""); err != nil {
		return 0, err
	}
	mount := comesAndGoes(folder)
	if err := r.addPending(ctx, folder, mount, refs); err != nil {
		return 0, err
	}
	// One library to a task, so that one that has to wait holds up no other.
	byLibrary := map[string][]source.Ref{}
	var order []string
	for _, ref := range refs {
		if byLibrary[ref.Library] == nil {
			order = append(order, ref.Library)
		}
		byLibrary[ref.Library] = append(byLibrary[ref.Library], ref)
	}
	for _, lib := range order {
		r.enqueue(task{folder: folder, mount: mount, refs: byLibrary[lib]})
	}
	return len(refs), nil
}

func dedupe(refs []source.Ref) []source.Ref {
	seen := map[source.Ref]bool{}
	out := refs[:0:0]
	for _, ref := range refs {
		if ref.Library == "" || ref.ID == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

// LibraryScanned runs the rules of a library whose sync just finished,
// unless the connection is metered, and takes up tracks picked by hand that
// couldn't be saved while the library was off or broken.
func (r *Runner) LibraryScanned(lib string) {
	r.resumePending(lib)
	if r.cfg.Metered != nil && r.cfg.Metered() {
		return
	}
	r.mu.Lock()
	var due []Rule
	for _, rule := range r.file.rules {
		if rule.Library == lib {
			due = append(due, rule)
		}
	}
	r.mu.Unlock()
	for _, rule := range due {
		r.enqueue(task{rule: rule, folder: rule.Folder, mount: rule.Mount})
	}
}

// nameOf is the item's title for the rule list; empty when the library
// doesn't answer.
func (r *Runner) nameOf(ctx context.Context, rule Rule) string {
	if !needsItem(rule.Kind) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, nameTimeout)
	defer cancel()
	name := ""
	switch rule.Kind {
	case KindPlaylist:
		if src, err := r.cfg.Libraries.Get(rule.Library); err == nil {
			if pls, ok := src.(source.Playlists); ok {
				p, _ := pls.Playlist(ctx, rule.ItemID)
				name = p.Name
			}
		}
	case KindAlbum:
		if b, err := r.cfg.Libraries.Browser(ctx, rule.Library); err == nil {
			a, _ := b.Album(ctx, rule.ItemID)
			name = a.Name
		}
	case KindArtist:
		if b, err := r.cfg.Libraries.Browser(ctx, rule.Library); err == nil {
			if albums, _ := b.Albums(ctx, rule.ItemID); len(albums) > 0 {
				name = albums[0].Artist
			}
		}
	}
	return source.Clean(name)
}

// enqueue adds a task and starts the worker when none runs.
func (r *Runner) enqueue(t task) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil {
		return
	}
	r.tasks = append(r.tasks, t)
	if r.busy {
		r.wakeUp()
		return
	}
	r.busy = true
	r.work.Go(r.run)
}

// next takes the next task to expand or job to write that needn't wait. Both
// nil and not ended means that everything left has to. With nothing left, or
// once the runner closes, it ends the run under the same lock, so work queued
// after it starts a new run with fresh counters, and returns the old run's.
func (r *Runner) next() (t *task, j *job, ended *summary) {
	r.board.Look()
	metered := r.cfg.Metered != nil && r.cfg.Metered()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.metered = metered
	if r.ctx.Err() == nil {
		if t := r.takeTask(false); t != nil {
			return t, nil, nil
		}
		for i := range r.jobs {
			if _, waits := r.waitsLocked(r.jobs[i]); waits {
				continue
			}
			j := r.jobs[i]
			r.jobs = slices.Delete(r.jobs, i, i+1)
			r.current = &j
			r.saving, r.cancel = context.WithCancel(source.WithUrgency(r.ctx, source.Download))
			return nil, &j, nil
		}
		if t := r.takeTask(true); t != nil {
			return t, nil, nil
		}
		if len(r.tasks)+len(r.jobs) > 0 {
			return nil, nil, nil
		}
	}
	ended = &summary{r.reported, r.saved, r.failed}
	r.total, r.done, r.saved, r.failed = 0, 0, 0, 0
	r.refused, r.reported, r.waiting = 0, false, ""
	r.busy = false
	return nil, nil, ended
}

func (r *Runner) takeTask(single bool) *task {
	for i, t := range r.tasks {
		if t.single == single && !r.taskWaits(t) {
			r.tasks = slices.Delete(r.tasks, i, i+1)
			return &t
		}
	}
	return nil
}

// taskWaits says whether the library of t can't be asked for its tracks now.
// One that refuses streams alone still lists them.
func (r *Runner) taskWaits(t task) bool {
	if time.Now().Before(t.until) || t.rule.ID != "" && r.metered {
		return true
	}
	code, waits := r.board.Waits(source.Ref{Library: t.library()})
	return waits && (code == source.ErrRateLimited.Code || code == source.ErrNoConnection.Code)
}

// waitsLocked says whether j has to wait, and the code of the reason.
func (r *Runner) waitsLocked(j job) (code string, waits bool) {
	if !j.hand && r.metered {
		return codeMetered, true
	}
	if h, ok := r.folders[j.folder]; ok {
		if time.Now().Before(h.until) {
			return h.code, true
		}
		delete(r.folders, j.folder)
	}
	return r.board.Waits(j.track.Ref())
}

// summary is what a finished run did.
type summary struct {
	reported      bool
	saved, failed int
}

func (r *Runner) run() {
	for {
		t, j, ended := r.next()
		switch {
		case ended != nil:
			if ended.reported && r.ctx.Err() == nil {
				r.send(map[string]any{"type": "done", "saved": ended.saved, "failed": ended.failed})
			}
			return
		case t != nil:
			r.expand(*t)
		case j != nil:
			r.write(*j)
		default:
			r.await()
		}
	}
}

// await reports why everything waits and returns once that may have changed.
func (r *Runner) await() {
	r.mu.Lock()
	why := ""
	for _, j := range r.jobs {
		if why, _ = r.waitsLocked(j); why != "" {
			break
		}
	}
	for i := 0; why == "" && i < len(r.tasks); i++ {
		if r.tasks[i].rule.ID != "" && r.metered {
			why = codeMetered
			break
		}
		why, _ = r.board.Waits(source.Ref{Library: r.tasks[i].library()})
	}
	changed := r.waiting != why
	r.waiting = why
	r.mu.Unlock()
	if changed {
		r.progress()
	}
	t := time.NewTimer(r.poll)
	defer t.Stop()
	select {
	case <-t.C:
	case <-r.wake:
	case <-r.ctx.Done():
	}
}

func (r *Runner) send(data map[string]any) {
	if r.cfg.Publish != nil {
		r.cfg.Publish(Topic, data)
	}
}

func (r *Runner) progress() {
	r.mu.Lock()
	ev := map[string]any{"type": "progress", "done": r.done, "total": r.total}
	if r.waiting != "" {
		ev["waiting"] = r.waiting
	}
	r.reported = true
	r.mu.Unlock()
	r.send(ev)
}

// expand turns a task into jobs for the tracks not saved yet.
func (r *Runner) expand(t task) {
	tracks := t.tracks
	if t.rule.ID != "" {
		var err error
		tracks, err = r.scope(r.ctx, t.rule)
		if err != nil {
			if r.ctx.Err() != nil {
				return
			}
			log.Warnf("save: %v", err)
			if r.board.Later(source.Ref{Library: t.rule.Library}, err) {
				r.again(t)
				return
			}
			r.fail(source.Track{}, err)
			return
		}
		if !r.hasRule(t.rule.ID) {
			return // removed while its tracks were listed
		}
	} else if found, ok := r.lookUp(t); ok {
		tracks = append(tracks, found...)
	} else {
		return
	}
	added := 0
	for _, track := range tracks {
		if r.take(t, track) {
			added++
		}
	}
	if added > 0 {
		r.progress()
	}
}

// take queues a track of t unless it is saved, given up or no longer wanted.
func (r *Runner) take(t task, track source.Track) bool {
	ref := track.Ref()
	if ref.Library == "" || ref.ID == "" {
		return false
	}
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	saved, err := r.isSaved(r.ctx, t.folder, ref)
	switch {
	case err != nil:
		r.fail(track, err)
		return false
	case t.rule.ID != "":
		if saved || r.isGivenUp(ref) || !r.hasRule(t.rule.ID) {
			return false
		}
	case saved:
		r.dropPending(t.folder, ref)
		return false
	case !r.describePending(t.folder, track):
		return false
	}
	j := job{track: track, folder: t.folder, mount: t.mount, hand: t.rule.ID == ""}
	if !j.hand {
		j.rules = []string{t.rule.ID}
	}
	return r.add(j)
}

// add queues j unless its track is on its way to that folder already, which
// then is for both.
func (r *Runner) add(j job) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.queued[j.key()] {
		r.queued[j.key()] = true
		r.jobs = append(r.jobs, j)
		r.total++
		return true
	}
	join := func(have *job) {
		have.hand = have.hand || j.hand
		for _, id := range j.rules {
			have.rules = append(without(have.rules, id), id)
		}
	}
	for i := range r.jobs {
		if r.jobs[i].key() == j.key() {
			join(&r.jobs[i])
		}
	}
	return false
}

func (r *Runner) again(t task) {
	t.until = time.Now().Add(r.poll)
	r.requeue(t)
}

func (r *Runner) requeue(t task) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tasks = append(r.tasks, t)
}

func (r *Runner) hasRule(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.file.rules, func(x Rule) bool { return x.ID == id })
}

// lookUp finds the tracks picked by hand that aren't known yet. False means
// that they are left for later.
func (r *Runner) lookUp(t task) ([]source.Track, bool) {
	if len(t.refs) == 0 {
		return nil, true
	}
	rest := task{folder: t.folder, mount: t.mount, refs: t.refs, single: true}
	if !t.single {
		found, err := r.cfg.Libraries.Tracks(r.ctx, t.refs)
		if err == nil {
			return found, true
		}
		// One of them is in the way, and the others are to be saved all the
		// same: they are looked up one by one, each saved before the next.
		r.requeue(rest)
		return nil, true
	}
	for !r.isPending(t.folder, t.refs[0]) { // canceled meanwhile
		if t.refs = t.refs[1:]; len(t.refs) == 0 {
			return nil, true
		}
	}
	ref := t.refs[0]
	rest.refs = t.refs[1:]
	pacer := r.cfg.Libraries.Pacer(ref.Library)
	if pacer.Wait(r.ctx, r.pause) != nil {
		return nil, false
	}
	found, err := r.cfg.Libraries.Tracks(r.ctx, []source.Ref{ref})
	pacer.Done(r.pause, err)
	switch {
	case err == nil:
	case r.ctx.Err() != nil, r.parked(ref.Library):
		return nil, false
	case r.board.Later(source.Ref{Library: ref.Library}, err):
		log.Warnf("save: %v", err)
		r.again(t)
		return nil, false
	case passes(err):
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		r.requeue(task{folder: t.folder, mount: t.mount, refs: []source.Ref{ref}, single: true, until: time.Now().Add(brokenWait)})
	default:
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		r.dropPending(t.folder, ref)
		r.fail(source.Track{Library: ref.Library, ID: ref.ID}, err)
	}
	if len(rest.refs) > 0 {
		r.requeue(rest)
	}
	return found, true
}

// parked says whether a library exists but is turned off or doesn't work. What
// was picked from it by hand stays on record until its next sync.
func (r *Runner) parked(lib string) bool {
	info, err := r.cfg.Libraries.Library(r.ctx, lib)
	if err != nil {
		return !errors.Is(err, source.ErrNotFound)
	}
	if !info.Enabled {
		return true
	}
	_, err = r.cfg.Libraries.Get(lib)
	return err != nil
}

// fail counts a failure and reports the first few.
func (r *Runner) fail(t source.Track, err error) {
	code := errCode(err)
	r.mu.Lock()
	r.failed++
	report := r.failed <= maxFailEvents
	r.mu.Unlock()
	if report {
		r.send(map[string]any{"type": "failed", "track": map[string]string{"library": t.Library, "id": t.ID, "title": t.Title},
			"code": code, "error": err.Error()})
	}
}

func errCode(err error) string {
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		return coded.ErrorCode()
	}
	return codeFailed
}

// countRefused makes the library wait when too many refused streams come in a
// row.
func (r *Runner) countRefused(j job, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil || errCode(err) != codeRefused {
		r.refused = 0
		return
	}
	if r.refused++; r.refused >= refusedLimit {
		r.refused = 0
		r.board.Hold(j.track.Library, codeRefused, refusedWait)
		log.Warnf("save: the service refuses the streams, waiting: %v", err)
	}
}

// outcome is what became of a track.
type outcome int

const (
	finished outcome = iota // saved, or failed for good
	later                   // stays in the queue
	dropped                 // ended from outside, or left for the next start
)

func (r *Runner) write(j job) {
	r.mu.Lock()
	ctx, cancel := r.saving, r.cancel
	resumed := r.waiting != ""
	r.waiting = ""
	r.mu.Unlock()
	defer cancel()
	if resumed {
		r.progress()
	}
	tried, became, err := r.save(ctx, j)
	r.mu.Lock()
	j.rules, j.hand = r.current.rules, r.current.hand
	r.current, r.saving, r.cancel = nil, nil, nil
	if became == later && ctx.Err() != nil {
		became = dropped // taken out just as it was put off
	}
	switch became {
	case later:
		j.broken, j.album = oneMore(j.broken, err, errBroken), oneMore(j.album, err, errAlbum)
		r.jobs = append(r.jobs, j)
	case dropped:
		delete(r.queued, j.key())
		r.total--
	default:
		delete(r.queued, j.key())
		r.done++
	}
	r.mu.Unlock()
	ref := j.track.Ref()
	if became == finished && j.hand {
		r.dropPending(j.folder, ref)
	}
	if source.GivenUp(err) {
		r.exec("INSERT OR IGNORE INTO given_up (library, track) VALUES (?, ?)", ref.Library, ref.ID)
	}
	if became != later {
		r.board.Forget(ref)
		r.progress()
	}
	if tried && became == finished {
		r.countRefused(j, err)
	}
}

// oneMore is the count n after another failure with err, which ends it unless
// it is a kind again.
func oneMore(n int, err, kind error) int {
	if errors.Is(err, kind) {
		return n + 1
	}
	return 0
}

// save writes one job. tried is false when the track was already saved and
// nothing was asked of the service.
func (r *Runner) save(ctx context.Context, j job) (tried bool, became outcome, err error) {
	ref := j.track.Ref()
	if r.unsettled && checkFolder(j.folder, j.mount) == nil {
		r.settleWriting()
	}
	if saved, err := r.isSaved(ctx, j.folder, ref); err == nil && saved {
		return false, finished, nil
	}
	r.mu.Lock()
	format := r.file.format
	r.mu.Unlock()
	err = r.writeTrack(ctx, j, format)
	if err == nil {
		r.mu.Lock()
		r.saved++
		r.mu.Unlock()
		return true, finished, nil
	}
	if ctx.Err() != nil {
		return true, dropped, err
	}
	if r.waitFor(j, err) {
		return true, later, err
	}
	if r.parked(ref.Library) {
		return true, dropped, err
	}
	log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, withoutPath(err))
	r.fail(j.track, withoutPath(err))
	return true, finished, err
}

// waitFor notes what j has to wait for after err, and says false when err is
// about the track itself.
func (r *Runner) waitFor(j job, err error) bool {
	var f *folderError
	if errors.As(err, &f) {
		log.Warnf("save: the folder takes no files now: %v", err)
		r.mu.Lock()
		r.folders[j.folder] = folderHold{f.code, time.Now().Add(f.wait)}
		r.mu.Unlock()
		return true
	}
	ref := j.track.Ref()
	if r.board.Later(ref, err) {
		if code, _ := r.board.Waits(ref); code != "" {
			log.Warnf("save: waiting: %v", err)
		}
		return true
	}
	if errors.Is(err, errAlbum) && j.album < maxAlbumTries {
		r.board.HoldTrack(ref, brokenWait<<(2*j.album))
		return true
	}
	if !errors.Is(err, errBroken) {
		return false
	}
	// A refusal can also meet a download on its way.
	if wait := r.cfg.Libraries.StreamsWait(ref.Library, false); wait > 0 {
		r.board.Later(ref, source.ErrBotCheck)
		return true
	}
	if j.broken < maxBroken {
		r.board.HoldTrack(ref, brokenWait)
		return true
	}
	return false
}
