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
	"github.com/Conava/dux-player/core/internal/transfer"
)

// Topic carries progress: {type:"progress", done, total, waiting}, {type:"done",
// saved, failed, skipped} and {type:"failed", track, code, error}. waiting is
// the code of what holds the rest up, absent while tracks are being saved;
// skipped counts the tracks that need an account, absent without one.
const Topic = "save"

// TopicState carries a transfer.Event: the items and tracks saved by hand that
// changed, at most twice a second.
const TopicState = "saveState"

const (
	// maxFailEvents bounds the failures one run reports one by one; the
	// rest only count in its done event.
	maxFailEvents = 3
	maxTracks     = 5000
	pageSize      = 500
	nameTimeout   = 20 * time.Second
	codeFailed    = "saveFailed"
	// progressEvery is the least time between two progress events.
	progressEvery = 250 * time.Millisecond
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
	// maxAwayRule is how many tries at a server that is away keep a run open for
	// a rule; recheck goes on with it.
	maxAwayRule = 6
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
	// OpenFolder shows a folder in the file manager.
	OpenFolder func(ctx context.Context, dir string) error
}

// task is work waiting to be expanded into tracks: a rule's scope, an item
// picked by hand, or tracks picked by hand, known already or not.
type task struct {
	rule   Rule
	item   int64
	ref    transfer.Ref
	folder string
	mount  string
	refs   []source.Ref
	tracks []source.Track
	// until is when a task that failed is tried again at the earliest.
	until time.Time
	// why is the code of what put it off.
	why string
	// tries counts the failed attempts to list an item.
	tries int
	// single looks one ref up at a time, after the tracks found so far.
	single bool
}

func (t task) library() string {
	switch {
	case t.rule.ID != "":
		return t.rule.Library
	case t.item != 0:
		return t.ref.Library
	case len(t.refs) > 0:
		return t.refs[0].Library
	}
	return ""
}

// id names the task of a rule or an item, nil for picked tracks.
func (t task) id() any {
	switch {
	case t.item != 0:
		return t.item
	case t.rule.ID != "":
		return t.rule.ID
	}
	return nil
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
	every  time.Duration
	// workDir is where files are made ready.
	workDir string
	board   *holdoff.Board
	tally   holdoff.Tally
	// albums, unsettled and listing belong to the worker. albums are those
	// looked up to complete tracks; unsettled says that files of a share that
	// went away are still to be cleared up.
	albums    map[source.Ref]source.Album
	unsettled bool
	// listing is set while the worker does other work before a listing's turn;
	// see listTurn.
	listing bool

	notify transfer.Notifier
	// looking is held while files are looked for.
	looking chan struct{}
	lookFor time.Duration
	deleted func(path string) bool
	// mountAt is comesAndGoes.
	mountAt func(folder string) string
	// rechecked has when each rule of a library that never syncs ran last; only
	// recheckLoop uses it.
	rechecked   map[string]time.Time
	recheckTick time.Duration
	// sendMu keeps a progress event from following the done of its run.
	sendMu sync.Mutex

	ctx  context.Context
	stop context.CancelFunc
	work sync.WaitGroup

	rulesMu sync.Mutex
	// itemMu makes one save of two requests for an item. It comes before
	// queueMu.
	itemMu sync.Mutex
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
	// expanding are the tasks under way, by id.
	expanding map[any]bool
	// failing are the rules whose tracks couldn't be listed, by id.
	failing map[string]failure
	busy    bool
	wake    chan struct{}
	// The counters of the run in progress, and whether it was reported.
	total, done, saved, failed, skipped int
	reported                            bool
	waiting                             string
	// told is when the last progress event went out, and tell sends the next.
	told time.Time
	tell *time.Timer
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
	r := &Runner{cfg: cfg, db: db, stall: stallTimeout, pause: holdoff.Pause, poll: holdoff.Poll, every: progressEvery,
		looking: make(chan struct{}, 1), lookFor: lookTimeout, deleted: deleted, mountAt: comesAndGoes,
		rechecked: map[string]time.Time{}, failing: map[string]failure{}, expanding: map[any]bool{}, recheckTick: recheckTick, queued: map[jobKey]bool{},
		workDir: work, board: holdoff.New(cfg.Libraries.StreamsWait),
		albums: map[source.Ref]source.Album{}, folders: map[string]folderHold{}, wake: make(chan struct{}, 1),
		client: &http.Client{Transport: tr, CheckRedirect: source.SameOrigin}}
	r.ctx, r.stop = context.WithCancel(context.Background())
	r.notify.Every, r.notify.Report = transfer.Every, r.report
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
		r.resumeItems("")
		r.run()
	})
	r.work.Go(r.recheckLoop)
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
	r.notify.Close()
	r.db.Close()
}

// Status is what save.status reports.
type Status struct {
	Format   string    `json:"format"`
	Location Location  `json:"location"`
	Rules    []Rule    `json:"rules"`
	Running  *Progress `json:"running"`
	// Items are those being saved now.
	Items []transfer.Item `json:"items"`
}

// Progress is how far the run in progress is.
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
	// Waiting is the code of why nothing is saved right now.
	Waiting string `json:"waiting,omitempty"`
}

// Status lists the settings, the rules, the run in progress and the items being
// saved.
func (r *Runner) Status() Status {
	s := r.status()
	s.Items = []transfer.Item{}
	rows, err := r.items(r.ctx, "active")
	if err != nil {
		log.Warnf("save: %v", err)
	}
	refs := make([]transfer.Ref, len(rows))
	for i, row := range rows {
		refs[i] = row.ref
	}
	if len(refs) == 0 {
		return s
	}
	st, err := r.State(r.ctx, refs, nil, false)
	if err != nil {
		log.Warnf("save: %v", err)
	}
	s.Items = st.Items
	return s
}

func (r *Runner) status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Status{Format: r.file.format, Location: r.file.location(), Rules: slices.Clone(r.file.rules)}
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
	if !source.CanSave(src) {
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
	r.mu.Lock()
	delete(r.failing, id)
	r.mu.Unlock()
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
	for _, table := range []string{"items", "pending", "saved", "given_up", "skipped"} {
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
	stopped, err := r.items(ctx, "active AND (?1 = '' OR folder = ?1)", folder)
	if err != nil {
		return 0, err
	}
	refs := make([]transfer.Ref, len(stopped))
	for i, row := range stopped {
		refs[i] = row.ref
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM items WHERE active AND (?1 = '' OR folder = ?1)", folder); err != nil {
		return 0, err
	}
	defer r.notify.Stale(refs)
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
	r.exec("DELETE FROM skipped WHERE library = ?", lib)
}

// without is list less id, as a new one: the worker reads the old one.
func without(list []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == id })
}

// drop takes work out of the queue and ends the track being saved if it is
// among it. jobs may also change who wants a job that stays.
func (r *Runner) drop(tasks func(task) bool, jobs func(*job) bool) {
	r.mu.Lock()
	r.tasks = slices.DeleteFunc(r.tasks, func(t task) bool {
		if !tasks(t) {
			return false
		}
		r.tally.Forget(t.id())
		for _, ref := range t.refs {
			r.tally.Forget(ref)
		}
		return true
	})
	kept := r.jobs[:0]
	for _, j := range r.jobs {
		if !jobs(&j) {
			kept = append(kept, j)
			continue
		}
		delete(r.queued, j.key())
		r.board.Forget(j.track.Ref())
		r.tally.Forget(j.track.Ref())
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

// SaveTracks queues tracks to be written into folder, or with "" into the fixed
// one, and reports how many.
func (r *Runner) SaveTracks(ctx context.Context, refs []source.Ref, folder string) (int, error) {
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
	folder, mount, err := r.target(folder)
	if err != nil {
		return 0, err
	}
	if err := r.addPending(ctx, folder, mount, refs); err != nil {
		return 0, err
	}
	r.notify.Touch(nil, refs...)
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
	r.resumeItems(lib)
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
// doesn't answer or its catalog would have to be asked, which the first run
// does.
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

// nameRule keeps the name a rule's item turned out to have.
func (r *Runner) nameRule(rule Rule, name string) {
	if rule.Name != "" || name == "" {
		return
	}
	err := r.edit(func(f *ruleFile) error {
		for i := range f.rules {
			if f.rules[i].ID == rule.ID {
				f.rules[i].Name = name
			}
		}
		return nil
	})
	if err != nil {
		log.Warnf("save: %v", err)
	}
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
		if j := r.takeJob(""); j != nil {
			return nil, j, nil
		}
		if t := r.takeTask(true); t != nil {
			return t, nil, nil
		}
		if len(r.tasks)+len(r.jobs) > 0 {
			return nil, nil, nil
		}
	}
	ended = &summary{r.reported, r.saved, r.failed, r.skipped}
	r.total, r.done, r.saved, r.failed, r.skipped = 0, 0, 0, 0, 0
	r.refused, r.reported, r.waiting = 0, false, ""
	r.busy = false
	return nil, nil, ended
}

// takeJob makes the first job that needn't wait the current one, of any library
// but one.
func (r *Runner) takeJob(but string) *job {
	for i, j := range r.jobs {
		if _, waits := r.waitsLocked(j); waits || j.track.Library == but {
			continue
		}
		r.jobs = slices.Delete(r.jobs, i, i+1)
		r.current = &j
		r.saving, r.cancel = context.WithCancel(source.WithUrgency(r.ctx, source.Download))
		return &j
	}
	return nil
}

// listTurn runs one read of a listing in its turn, and saves what there is of
// other libraries until that comes: a long list takes many turns.
func (r *Runner) listTurn(ctx context.Context, lib string, read func() error) error {
	if !r.listing {
		r.listing = true
		for r.ctx.Err() == nil && r.cfg.Libraries.TurnIn(lib) > 0 && r.workBut(lib) {
		}
		r.listing = false
	}
	return r.turn(ctx, lib, read)
}

// workBut does one task or job of another library than lib, false without one.
func (r *Runner) workBut(lib string) bool {
	r.board.Look()
	metered := r.cfg.Metered != nil && r.cfg.Metered()
	r.mu.Lock()
	r.metered = metered
	for i, t := range r.tasks {
		if t.library() != lib && !r.taskWaits(t) {
			r.tasks = slices.Delete(r.tasks, i, i+1)
			r.mu.Unlock()
			r.expand(t)
			return true
		}
	}
	j := r.takeJob(lib)
	r.mu.Unlock()
	if j == nil {
		return false
	}
	r.write(*j)
	return true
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
	reported               bool
	saved, failed, skipped int
}

func (r *Runner) run() {
	for {
		t, j, ended := r.next()
		switch {
		case ended != nil:
			if ended.reported && r.ctx.Err() == nil {
				ev := map[string]any{"type": "done", "saved": ended.saved, "failed": ended.failed}
				if ended.skipped > 0 {
					ev["skipped"] = ended.skipped
				}
				r.sendMu.Lock()
				r.send(ev)
				r.sendMu.Unlock()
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
		if why, _ = r.board.Waits(source.Ref{Library: r.tasks[i].library()}); why == "" && time.Now().Before(r.tasks[i].until) {
			why = r.tasks[i].why
		}
	}
	changed := r.waiting != why
	r.waiting = why
	r.mu.Unlock()
	if changed {
		r.progress()
		r.touchWaiting()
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

// progress reports how far the run is, at most once per every.
func (r *Runner) progress() {
	r.mu.Lock()
	r.reported = true
	wait := time.Until(r.told.Add(r.every))
	if r.tell != nil || wait > 0 {
		if r.tell == nil {
			r.tell = time.AfterFunc(wait, r.sendProgress)
		}
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	r.sendProgress()
}

func (r *Runner) sendProgress() {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	r.mu.Lock()
	r.tell = nil
	if !r.reported || r.ctx.Err() != nil {
		r.mu.Unlock()
		return // the run is over
	}
	r.told = time.Now()
	ev := map[string]any{"type": "progress", "done": r.done, "total": r.total}
	if r.waiting != "" {
		ev["waiting"] = r.waiting
	}
	r.mu.Unlock()
	r.send(ev)
}

// expand turns a task into jobs for the tracks not saved yet.
func (r *Runner) expand(t task) {
	tracks := t.tracks
	if id := t.id(); id != nil {
		r.mu.Lock()
		r.expanding[id] = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			delete(r.expanding, id)
			r.mu.Unlock()
		}()
	}
	if t.item != 0 {
		r.expandItem(t)
		return
	}
	if t.rule.ID != "" {
		list, err := r.scope(r.ctx, t.rule)
		err = source.Unreachable(err)
		tracks = list.Tracks
		if err != nil {
			if r.ctx.Err() != nil {
				return
			}
			log.Warnf("save: %v", err)
			v, away := r.away(t.rule.Library, t.id(), err)
			switch {
			case !r.hasRule(t.rule.ID):
				r.tally.Forget(t.id())
				return
			case away && !v.Out && v.Count < maxAwayRule:
				r.putOff(t, v)
				return
			case away && !v.Out:
				// It runs again later and is no reason to keep the run open.
				r.tally.Forget(t.id())
				r.ruleFailed(t.rule.ID, false)
				return
			case away:
				r.tally.Forget(t.id())
				err = keepsFailing(err)
			case r.board.Later(source.Ref{Library: t.rule.Library}, err):
				r.again(t)
				return
			}
			if r.hasRule(t.rule.ID) && r.ruleFailed(t.rule.ID, true) {
				r.fail(source.Track{}, err)
			}
			return
		}
		if !r.hasRule(t.rule.ID) {
			return // removed while its tracks were listed
		}
		r.mu.Lock()
		delete(r.failing, t.rule.ID)
		r.mu.Unlock()
		r.tally.Forget(t.id())
		r.nameRule(t.rule, list.Name)
	} else if found, ok := r.lookUp(t); ok {
		tracks = append(tracks, found...)
	} else {
		return
	}
	r.takeAll(t, tracks)
}

func (r *Runner) takeAll(t task, tracks []source.Track) {
	var added []source.Ref
	for _, track := range tracks {
		if r.take(t, track) {
			added = append(added, track.Ref())
		}
	}
	if len(added) > 0 {
		r.progress()
		r.notify.Touch(nil, added...)
	}
}

// take queues a track of t unless it is saved, given up or no longer wanted.
func (r *Runner) take(t task, track source.Track) bool {
	ref := track.Ref()
	if ref.Library == "" || ref.ID == "" {
		return false
	}
	saved, err := r.isSaved(r.ctx, t.folder, ref, t.rule.ID == "")
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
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

// away counts err when it is a server that can't be reached, and holds the
// library. ok is false for any other err, and for a service with a gate, which
// tells itself whether it is there.
func (r *Runner) away(lib string, key any, err error) (v holdoff.Verdict, ok bool) {
	if !errors.Is(err, source.ErrNoConnection) || r.cfg.Libraries.Gated(lib) {
		return v, false
	}
	r.board.Later(source.Ref{Library: lib}, err)
	return r.tally.Failed(lib, key, func() bool { return r.cfg.Libraries.Answers(r.ctx, lib) }), true
}

// putOff queues a task whose server was away for later.
func (r *Runner) putOff(t task, v holdoff.Verdict) {
	t.until, t.why = time.Now().Add(v.Wait), source.ErrNoConnection.Code
	r.requeue(t)
}

var errKeepsFailing = source.CodeError{Code: codeFailed, Message: "the server keeps failing with it"}

// keepsFailing is err of one track or list on a server that works otherwise.
func keepsFailing(err error) error { return fmt.Errorf("%w: %v", errKeepsFailing, err) }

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
	var found []source.Track
	err := r.listTurn(r.ctx, ref.Library, func() error {
		var err error
		found, err = r.cfg.Libraries.Tracks(r.ctx, []source.Ref{ref})
		return source.Unreachable(err)
	})
	switch {
	case err == nil:
		r.tally.Forget(ref)
	case r.ctx.Err() != nil, r.parked(ref.Library):
		return nil, false
	case r.cfg.Libraries.Gated(ref.Library) && r.board.Later(source.Ref{Library: ref.Library}, err):
		log.Warnf("save: %v", err)
		r.again(t)
		return nil, false
	case errors.Is(err, source.ErrNoConnection):
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		v, _ := r.away(ref.Library, ref, err)
		if !v.Out {
			r.putOff(task{folder: t.folder, mount: t.mount, refs: []source.Ref{ref}, single: true}, v)
			break
		}
		r.leaveOut(t.folder, ref, keepsFailing(err))
	case r.board.Later(source.Ref{Library: ref.Library}, err):
		log.Warnf("save: %v", err)
		r.again(t)
		return nil, false
	case passes(err):
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		r.requeue(task{folder: t.folder, mount: t.mount, refs: []source.Ref{ref}, single: true, until: time.Now().Add(brokenWait)})
	default:
		log.Warnf("save: %s:%s: %v", ref.Library, ref.ID, err)
		r.leaveOut(t.folder, ref, err)
	}
	if len(rest.refs) > 0 {
		r.requeue(rest)
	}
	return found, true
}

// leaveOut ends the wait for a picked track that can't be looked up.
func (r *Runner) leaveOut(folder string, ref source.Ref, err error) {
	r.tally.Forget(ref)
	r.skip(ref, errCode(err))
	r.dropPending(folder, ref)
	r.fail(source.Track{Library: ref.Library, ID: ref.ID}, err)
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

// fail counts a failure and reports the first few. A track that needs an
// account is left out and no failure.
func (r *Runner) fail(t source.Track, err error) {
	code := errCode(err)
	r.mu.Lock()
	if source.NeedsAccount(err) {
		r.skipped++
		r.mu.Unlock()
		return
	}
	r.failed++
	report := r.failed <= maxFailEvents
	r.mu.Unlock()
	if report {
		r.send(map[string]any{"type": "failed", "track": map[string]string{"library": t.Library, "id": t.ID, "title": t.Title},
			"code": code, "error": err.Error()})
	}
}

func errCode(err error) string {
	switch {
	case errors.Is(err, source.ErrNotFound):
		return library.CodeNotFound
	case errors.Is(err, source.ErrSignInRefused):
		return library.CodeSignInExpired
	}
	return source.CodeOf(err, codeFailed)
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
	ref := j.track.Ref()
	if resumed {
		r.progress()
		r.touchWaiting()
	}
	r.touch(ref)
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
	switch {
	case became != finished:
	case err != nil:
		r.skip(ref, errCode(err))
	default:
		r.exec("DELETE FROM skipped WHERE library = ? AND track = ?", ref.Library, ref.ID)
	}
	if became == finished && j.hand {
		r.dropPending(j.folder, ref)
	} else {
		r.touch(ref)
	}
	if source.GivenUp(err) || source.NeedsAccount(err) {
		r.exec("INSERT OR IGNORE INTO given_up (library, track) VALUES (?, ?)", ref.Library, ref.ID)
	}
	if became != later {
		r.board.Forget(ref)
		r.tally.Forget(ref)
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
	if saved, err := r.isSaved(ctx, j.folder, ref, j.hand); err == nil && saved {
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
		r.tally.Won(ref.Library)
		return true, finished, nil
	}
	if ctx.Err() != nil {
		return true, dropped, err
	}
	if v, away := r.away(ref.Library, ref, err); away {
		if !v.Out {
			log.Warnf("save: waiting: %v", err)
			r.board.HoldTrack(ref, source.ErrNoConnection.Code, v.Wait)
			return true, later, err
		}
		err = keepsFailing(err)
	} else if r.waitFor(j, err) {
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
	if errors.Is(err, source.ErrSignInRefused) && !errors.Is(err, errAlbum) {
		r.board.Hold(ref.Library, library.CodeSignInExpired, brokenWait)
		return true
	}
	if r.board.Later(ref, err) {
		if code, _ := r.board.Waits(ref); code != "" {
			log.Warnf("save: waiting: %v", err)
		}
		return true
	}
	if errors.Is(err, errAlbum) && j.album < maxAlbumTries {
		r.board.HoldTrack(ref, "", brokenWait<<(2*j.album))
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
		r.board.HoldTrack(ref, "", brokenWait)
		return true
	}
	return false
}
