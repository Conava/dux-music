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

	"github.com/Conava/dux-player/core/internal/library"
	"github.com/Conava/dux-player/core/internal/source"
)

// Topic carries progress: {type:"progress", done, total}, {type:"done",
// saved, failed} and {type:"failed", track, code, error}.
const Topic = "save"

const (
	// maxFailEvents bounds the failures one run reports one by one; the
	// rest only count in its done event.
	maxFailEvents = 3
	maxTracks     = 5000
	pageSize      = 500
	nameTimeout   = 20 * time.Second
	codeFailed    = "saveFailed"
	// trackPause spaces the tracks of a run out, so thousands of requests
	// in a row don't look like a bot to the service.
	trackPause = 4 * time.Second
	// refusedLimit is how many refused streams in a row end a run.
	refusedLimit = 5
	codeRefused  = "streamRefused"
)

// Config is what a Runner needs from outside.
type Config struct {
	// DataDir holds saved.db; ConfigDir save-rules.json.
	DataDir   string
	ConfigDir string
	Libraries *library.Manager
	Publish   func(topic string, data any)
	// Metered says whether the connection is metered; runs after a sync
	// wait for another sync then. Nil is never metered.
	Metered func() bool
}

// task is work waiting to be expanded into tracks: a rule's scope, or tracks
// picked by hand.
type task struct {
	rule   Rule
	folder string
	refs   []source.Ref
}

type job struct {
	track  source.Track
	folder string
}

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

	ctx  context.Context
	stop context.CancelFunc
	work sync.WaitGroup

	rulesMu sync.Mutex
	mu      sync.Mutex
	file    ruleFile
	tasks   []task
	jobs    []job
	queued  map[jobKey]bool
	busy    bool
	// The counters of the run in progress.
	total, done, saved, failed int
	// refused counts refused streams in a row; stopped is set when they
	// ended the run.
	refused int
	stopped bool
}

// Open reads the rules and opens the state database.
func Open(ctx context.Context, cfg Config) (*Runner, error) {
	db, err := library.OpenDB(ctx, filepath.Join(cfg.DataDir, "saved.db"), migrations)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 30 * time.Second
	r := &Runner{cfg: cfg, db: db, stall: stallTimeout, pause: trackPause, queued: map[jobKey]bool{},
		client: &http.Client{Transport: tr, CheckRedirect: source.SameOrigin}}
	r.ctx, r.stop = context.WithCancel(context.Background())
	r.file, err = readRules(cfg.ConfigDir)
	if err != nil {
		log.Warnf("save: %v", err)
	}
	return r, nil
}

// Close stops the run and waits for it.
func (r *Runner) Close() {
	r.stop()
	r.work.Wait()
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
		s.Running = &Progress{r.done, r.total}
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
	rule.Folder = folder
	if err := r.saver(ctx, rule.Library); err != nil {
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
	r.enqueue(task{rule: rule, folder: rule.Folder})
	return rule, nil
}

// RemoveRule deletes a rule. Files it wrote stay.
func (r *Runner) RemoveRule(id string) error {
	return r.edit(func(f *ruleFile) error {
		n := len(f.rules)
		f.rules = slices.DeleteFunc(f.rules, func(x Rule) bool { return x.ID == id })
		if len(f.rules) == n {
			return errors.New("there is no such rule")
		}
		return nil
	})
}

// DropLibrary forgets a removed library: its rules and the tracks recorded
// as saved from it. Files already written stay.
func (r *Runner) DropLibrary(ctx context.Context, lib string) error {
	err := r.edit(func(f *ruleFile) error {
		f.rules = slices.DeleteFunc(f.rules, func(x Rule) bool { return x.Library == lib })
		return nil
	})
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "DELETE FROM saved WHERE library = ?", lib)
	return err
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
	r.enqueue(task{folder: folder, refs: refs})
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
// unless the connection is metered.
func (r *Runner) LibraryScanned(lib string) {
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
		r.enqueue(task{rule: rule, folder: rule.Folder})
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
		return
	}
	r.busy = true
	r.work.Go(r.run)
}

// next takes the next task to expand or job to write. With neither, or once
// the runner closes, it ends the run under the same lock, so work queued
// after it starts a new run with fresh counters, and returns the old run's.
func (r *Runner) next() (t *task, j *job, ended *summary) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() == nil {
		if len(r.tasks) > 0 {
			t = &r.tasks[0]
			r.tasks = r.tasks[1:]
			return t, nil, nil
		}
		if len(r.jobs) > 0 {
			j = &r.jobs[0]
			r.jobs = r.jobs[1:]
			return nil, j, nil
		}
	}
	ended = &summary{r.total, r.saved, r.failed, r.stopped}
	r.total, r.done, r.saved, r.failed = 0, 0, 0, 0
	r.refused, r.stopped = 0, false
	r.busy = false
	return nil, nil, ended
}

// summary is what a finished run did.
type summary struct {
	total, saved, failed int
	stopped              bool
}

func (r *Runner) run() {
	for {
		t, j, ended := r.next()
		switch {
		case ended != nil:
			if ended.total > 0 && r.ctx.Err() == nil {
				ev := map[string]any{"type": "done", "saved": ended.saved, "failed": ended.failed}
				if ended.stopped {
					ev["stopped"] = codeRefused
				}
				r.publish(ev)
			}
			return
		case t != nil:
			r.expand(*t)
		default:
			r.write(*j)
		}
	}
}

func (r *Runner) publish(data map[string]any) {
	if r.cfg.Publish != nil {
		r.cfg.Publish(Topic, data)
	}
}

func (r *Runner) progress() {
	r.mu.Lock()
	done, total := r.done, r.total
	r.mu.Unlock()
	r.publish(map[string]any{"type": "progress", "done": done, "total": total})
}

// expand turns a task into jobs for the tracks not saved yet.
func (r *Runner) expand(t task) {
	var tracks []source.Track
	var err error
	if t.rule.ID != "" {
		tracks, err = r.scope(r.ctx, t.rule)
	} else {
		tracks, err = r.cfg.Libraries.Tracks(r.ctx, t.refs)
	}
	if err != nil {
		log.Warnf("save: %v", err)
		r.fail(source.Track{}, err)
		return
	}
	added := 0
	for _, track := range tracks {
		ref := track.Ref()
		if ref.Library == "" || ref.ID == "" {
			continue
		}
		saved, err := r.isSaved(r.ctx, t.folder, ref)
		if err != nil {
			r.fail(track, err)
			continue
		}
		key := jobKey{t.folder, ref}
		r.mu.Lock()
		skip := saved || r.queued[key]
		if !skip {
			r.queued[key] = true
			r.jobs = append(r.jobs, job{track, t.folder})
			r.total++
			added++
		}
		r.mu.Unlock()
	}
	if added > 0 {
		r.progress()
	}
}

// fail counts a failure and reports the first few.
func (r *Runner) fail(t source.Track, err error) {
	code := errCode(err)
	r.mu.Lock()
	r.failed++
	report := r.failed <= maxFailEvents
	r.mu.Unlock()
	if report {
		r.publish(map[string]any{"type": "failed", "track": map[string]string{"library": t.Library, "id": t.ID, "title": t.Title},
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

// afterTrack counts refused streams, ends the run when too many come in a
// row, and otherwise waits before the next track.
func (r *Runner) afterTrack(err error) {
	r.mu.Lock()
	if err != nil && errCode(err) == codeRefused {
		r.refused++
	} else {
		r.refused = 0
	}
	if r.refused >= refusedLimit && !r.stopped {
		r.stopped = true
		log.Warnf("save: the service refused %d streams in a row, stopping", r.refused)
		for _, j := range r.jobs {
			delete(r.queued, jobKey{j.folder, j.track.Ref()})
		}
		r.jobs, r.tasks = nil, nil
	}
	more := len(r.jobs) > 0
	r.mu.Unlock()
	if !more || r.pause <= 0 {
		return
	}
	select {
	case <-time.After(r.pause):
	case <-r.ctx.Done():
	}
}

func (r *Runner) write(j job) {
	tried, err := r.save(j)
	r.mu.Lock()
	delete(r.queued, jobKey{j.folder, j.track.Ref()})
	r.done++
	r.mu.Unlock()
	r.progress()
	if tried {
		r.afterTrack(err)
	}
}

// save writes one job. tried is false when the track was already saved and
// nothing was asked of the service.
func (r *Runner) save(j job) (tried bool, err error) {
	ref := j.track.Ref()
	if saved, err := r.isSaved(r.ctx, j.folder, ref); err != nil || saved {
		return false, nil
	}
	r.mu.Lock()
	format := r.file.format
	r.mu.Unlock()
	path, err := r.writeTrack(r.ctx, j.folder, format, j.track)
	if err == nil {
		if err = r.record(r.ctx, j.folder, ref, path, format); err != nil {
			_ = os.Remove(path)
		}
	}
	if err != nil {
		if r.ctx.Err() == nil {
			log.Warnf("save: %s:%s: %v", j.track.Library, j.track.ID, err)
			r.fail(j.track, err)
		}
		return true, err
	}
	r.mu.Lock()
	r.saved++
	r.mu.Unlock()
	return true, nil
}
