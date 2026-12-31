package saverules

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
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
	// HasSubscriber says whether anyone listens to a topic; nil is someone.
	HasSubscriber func(topic string) bool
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
	lk := link.New(link.Tuned(func(tr *http.Transport) { tr.ResponseHeaderTimeout = 30 * time.Second }))
	r := &Runner{cfg: cfg, db: db, stall: transfer.StallTimeout, pause: holdoff.Pause, poll: holdoff.Poll, every: progressEvery,
		looking: make(chan struct{}, 1), lookFor: lookTimeout, deleted: deleted, mountAt: comesAndGoes,
		rechecked: map[string]time.Time{}, failing: map[string]failure{}, expanding: map[any]bool{}, recheckTick: holdoff.RecheckTick, queued: map[jobKey]bool{},
		workDir: work, board: holdoff.New(cfg.Libraries.StreamsWait),
		albums: map[source.Ref]source.Album{}, folders: map[string]folderHold{}, wake: make(chan struct{}, 1),
		client: &http.Client{Transport: lk, CheckRedirect: source.SameOrigin}}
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
	if lk, ok := r.client.Transport.(*link.Link); ok {
		lk.Close()
	}
	r.db.Close()
}

const (
	finished outcome = iota // saved, or failed for good
	later                   // stays in the queue
	dropped                 // ended from outside, or left for the next start
)
