package aifilter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
)

// State is what is known of a track's AI label.
type State int

const (
	// Unknown is a track that was not asked about, or whose answer didn't come.
	Unknown State = iota
	Clean
	// AI is a track YouTube Music labels as made with AI.
	AI
)

const (
	clientName    = "ANDROID_MUSIC"
	clientVersion = "9.49.51"
	userAgent     = "com.google.android.apps.youtube.music/" + clientVersion + " (Linux; U; Android 14) gzip"

	// The answer to a masked request is a few hundred bytes; a full one is megabytes.
	maxBody     = 64 << 10
	requestTime = 5 * time.Second
	// maxConcurrent is how many tracks are asked at once; one connection
	// carries them all (HTTP/2).
	maxConcurrent = 24
	maxPerCheck   = 200

	// markerHost and markerPath are the document the AI label links to. The
	// visible text and icon are generic, so only the link tells it apart.
	markerHost = "support.google.com"
	markerPath = "/youtube/answer/15447836"

	// A clean verdict is kept for weeks: a track's label rarely changes, and
	// asking again costs a request.
	negativeTTL  = 21 * 24 * time.Hour
	negativeMax  = 30000
	failedTTL    = 5 * time.Minute
	failedMax    = 2048
	labelledMax  = 20000
	labelledFile = "labelled.txt"
	cleanFile    = "clean.txt"
	// The files are rewritten whole, so changes are gathered for a while.
	saveDelay = 30 * time.Second
	// closeWait bounds Close.
	closeWait     = 3 * time.Second
	backoffFirst  = 30 * time.Second
	backoffCeil   = 10 * time.Minute
	flightTimeout = 30 * time.Second
	// defaultLatency is the guess of an answer's time before one has come.
	defaultLatency = 500 * time.Millisecond
	slowPause      = 30 * time.Second
	// idleKeep is how long the service's connection stays open unused.
	idleKeep = 10 * time.Second

	// fieldsMask keeps the badge links and the video id of an answer; without
	// it the answer is megabytes.
	fieldsMask = "playerOverlays/playerOverlayRenderer/subtitleBadges/musicInlineBadgeRenderer/onTap/elementsCommand/" +
		"showActionSheetCommand/listOption/type/componentType/model/musicInfoPanelDetailsModel/" +
		"infoPanelDetailsViewModel/bodyText/commandRuns/onTap/innertubeCommand/urlEndpoint/url," +
		"currentVideoEndpoint/watchEndpoint/videoId"
)

var (
	videoPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

	badgeURLPath = []string{"playerOverlays", "playerOverlayRenderer", "subtitleBadges", "musicInlineBadgeRenderer", "onTap",
		"elementsCommand", "showActionSheetCommand", "listOption", "type", "componentType", "model", "musicInfoPanelDetailsModel",
		"infoPanelDetailsViewModel", "bodyText", "commandRuns", "onTap", "innertubeCommand", "urlEndpoint", "url"}
	videoIDPath = []string{"currentVideoEndpoint", "watchEndpoint", "videoId"}
	overlayPath = []string{"playerOverlays", "playerOverlayRenderer"}
)

// walk visits the strings at path below v; arrays on the way are walked
// through.
func walk(v any, keys []string, visit func(string)) {
	switch x := v.(type) {
	case []any:
		for _, el := range x {
			walk(el, keys, visit)
		}
	case map[string]any:
		if len(keys) > 0 {
			walk(x[keys[0]], keys[1:], visit)
		}
	case string:
		if len(keys) == 0 {
			visit(x)
		}
	}
}

func hasObject(v any, keys []string) bool {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return false
		}
		v = m[k]
	}
	_, ok := v.(map[string]any)
	return ok
}

// isLabelLink says whether a link opens the document about AI-made content.
func isLabelLink(raw string) bool {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Hostname(), markerHost) {
		return false
	}
	return strings.TrimSuffix(u.Path, "/") == markerPath
}

// ParseLabel reads the answer of the next endpoint for the video id. A track
// without the label is Clean only when the answer is about this video and has
// its player overlay; any other answer is an error and Unknown.
func ParseLabel(body []byte, id string) (State, error) {
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return Unknown, errors.New("the answer isn't JSON")
	}
	var got []string
	walk(doc, videoIDPath, func(s string) { got = append(got, s) })
	if len(got) != 1 || got[0] != id {
		return Unknown, errors.New("the answer is about another video")
	}
	if !hasObject(doc, overlayPath) {
		return Unknown, errors.New("the answer has no player overlay")
	}
	state := Clean
	walk(doc, badgeURLPath, func(s string) {
		if isLabelLink(s) {
			state = AI
		}
	})
	return state, nil
}

// CheckerOptions configure a Checker.
type CheckerOptions struct {
	// Client sends the requests; it must carry no session.
	Client *http.Client
	// Base is the address of YouTube Music.
	Base string
	// Lang and Region are the language and country the request names.
	Lang, Region string
	// Dir keeps the verdicts, "" keeps nothing.
	Dir     string
	Now     func() time.Time
	Timeout time.Duration
	// MaxLabelled bounds the labelled tracks kept, 0 is the default.
	MaxLabelled int
	// Workers is how many tracks are asked at once, 0 is the default.
	Workers int
	// Metered says whether the connection is metered; Open asks nothing then.
	Metered func() bool
	// Allowed says whether anything may be asked at all; nil means yes.
	Allowed func() bool
}

type flight struct {
	id    string
	prio  Priority
	done  chan struct{}
	state State
	// waiters count the callers waiting; cancelled says the flight was
	// dropped for want of them, so a new caller starts a fresh one.
	waiters   int
	cancelled bool
	queued    bool
	ctx       context.Context
	cancel    context.CancelFunc
}

// Checker asks YouTube Music whether tracks carry its AI label, and keeps the
// answers on disk: labelled tracks for good (bounded), clean ones for weeks.
type Checker struct {
	opt  CheckerOptions
	load sync.Once
	// work runs the requests; it is closed under mu.
	work *lifecycle.Group
	// saving orders the writes of the verdicts, and guards sealed, which
	// says that Close has written the last of them.
	saving sync.Mutex
	sealed bool

	mu       sync.Mutex
	labelled map[string]bool
	order    []string
	clean    map[string]time.Time
	failed   map[string]time.Time
	flights  map[string]*flight
	// evid is the evidence about artists and albums by subject ("A"+channel,
	// "B"+album); owner is whose a track is, until its verdict comes.
	evid     map[string]*evidence
	evidN    int
	owner    map[string][]string
	queue    [priorities][]*flight
	running  int
	latency  time.Duration
	fails    int
	struckAt time.Time
	// lastOK is when the last good answer came.
	lastOK   time.Time
	pausedTo time.Time
	// usedAt is when the service last answered; opening is set while Open runs.
	usedAt  time.Time
	opening bool
	// slowTo is set when a whole budget passed without one answer: nothing
	// waits until it ends or an answer comes.
	slowTo time.Time
	// dirty says which files have changes to write.
	dirty    verdictFiles
	saveTick *time.Timer
}

type verdictFiles struct{ labelled, clean, evidence bool }

// NewChecker returns a checker that has read nothing yet.
func NewChecker(o CheckerOptions) *Checker {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Timeout <= 0 {
		o.Timeout = requestTime
	}
	if o.MaxLabelled <= 0 {
		o.MaxLabelled = labelledMax
	}
	if o.Workers <= 0 {
		o.Workers = maxConcurrent
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: o.Timeout}
	}
	if o.Lang == "" {
		o.Lang = "en"
	}
	if o.Region == "" {
		o.Region = "US"
	}
	return &Checker{opt: o, work: lifecycle.New(), labelled: map[string]bool{},
		clean: map[string]time.Time{}, failed: map[string]time.Time{}, flights: map[string]*flight{},
		evid: map[string]*evidence{}, owner: map[string][]string{}}
}

func (c *Checker) ensureLoaded() {
	c.load.Do(func() {
		if c.opt.Dir == "" {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if data, err := readCapped(filepath.Join(c.opt.Dir, labelledFile), labelledMax*16); err == nil {
			for _, line := range strings.Fields(string(data)) {
				if videoPattern.MatchString(line) {
					c.addLabelledLocked(line)
				}
			}
		}
		if data, err := readCapped(filepath.Join(c.opt.Dir, cleanFile), negativeMax*32); err == nil {
			now := c.opt.Now()
			for _, line := range strings.Split(string(data), "\n") {
				id, stamp, ok := strings.Cut(line, " ")
				unix, err := strconv.ParseInt(stamp, 10, 64)
				if until := time.Unix(unix, 0); ok && err == nil && videoPattern.MatchString(id) && now.Before(until) && len(c.clean) < negativeMax {
					c.clean[id] = until
					if latest := now.Add(negativeTTL); until.After(latest) {
						c.clean[id] = latest
					}
				}
			}
		}
		c.loadEvidenceLocked()
		// What was just read needs no writing.
		c.dirty = verdictFiles{}
	})
}

func (c *Checker) addLabelledLocked(id string) bool {
	if c.labelled[id] {
		return false
	}
	c.labelled[id] = true
	c.order = append(c.order, id)
	for len(c.order) > c.opt.MaxLabelled {
		delete(c.labelled, c.order[0])
		c.order = c.order[1:]
	}
	return true
}

func (c *Checker) allowed() bool { return c.opt.Allowed == nil || c.opt.Allowed() }

// Metered says whether the connection is metered.
func (c *Checker) Metered() bool { return c.opt.Metered != nil && c.opt.Metered() }

// Known is what is known of a track without asking.
func (c *Checker) Known(id string) State {
	c.ensureLoaded()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.knownLocked(id)
}

func (c *Checker) knownLocked(id string) State {
	if c.labelled[id] {
		return AI
	}
	if until, ok := c.clean[id]; ok && c.opt.Now().Before(until) {
		return Clean
	}
	return Unknown
}

// Priority orders the checks that wait for a worker.
type Priority int

const (
	// Search is a search the user waits for.
	Search Priority = iota
	// Display is a page or shelf about to be shown.
	Display
	// Background is read-ahead and prefetching: it takes what is left.
	Background
	priorities
)

// slots is how many checks of a priority may run at once. A class below
// Search leaves workers free for the ones above, so a search never waits for
// work that could have waited.
func (c *Checker) slots(p Priority) int {
	switch p {
	case Display:
		return max(1, c.opt.Workers*3/4)
	case Background:
		return max(1, c.opt.Workers/2)
	}
	return c.opt.Workers
}

// Check asks about every track whose state isn't known, for a page about to
// be shown, and returns the state of each valid id; a track whose answer
// didn't come is Unknown. See CheckAt.
func (c *Checker) Check(ctx context.Context, ids []string, budget time.Duration) map[string]State {
	return c.CheckAt(ctx, ids, budget, Display)
}

// CheckAt is Check at a priority. Tracks asked for at the same time by
// several callers cost one request.
//
// It waits for the answers at most budget (0 is until they are all in), and
// not at all for a track that can't be answered within it: one far back in the
// queue, or any while the service is backing off or has answered nothing for a
// whole budget. The requests still running then go on and store their
// verdicts for later answers. When ctx ends, the requests nobody else waits
// for are dropped.
func (c *Checker) CheckAt(ctx context.Context, ids []string, budget time.Duration, prio Priority) map[string]State {
	c.ensureLoaded()
	out := map[string]State{}
	pending := map[string]*flight{}
	var unwaited []*flight
	for _, id := range ids {
		if _, seen := out[id]; seen || !videoPattern.MatchString(id) || len(out) >= maxPerCheck {
			continue
		}
		out[id] = Unknown
		f, hopeless := c.join(id, prio, budget)
		switch {
		case f == nil:
			out[id] = c.Known(id)
		case hopeless:
			unwaited = append(unwaited, f)
		default:
			pending[id] = f
		}
	}
	c.release(unwaited, false)
	c.mu.Lock()
	slow := c.opt.Now().Before(c.slowTo)
	c.mu.Unlock()
	if slow {
		c.release(flightsOf(pending), false)
		return out
	}
	var expired <-chan time.Time
	if budget > 0 {
		t := time.NewTimer(budget)
		defer t.Stop()
		expired = t.C
	}
	cancelled, timedOut := false, false
wait:
	for id, f := range pending {
		select {
		case <-f.done:
			out[id] = f.state
		case <-ctx.Done():
			cancelled = true
			break wait
		case <-expired:
			timedOut = true
			break wait
		}
	}
	answered := 0
	for id, f := range pending {
		select {
		case <-f.done:
			out[id] = f.state
			if f.state != Unknown {
				answered++
			}
		default:
		}
	}
	if timedOut && answered == 0 && len(pending) > 0 {
		c.mu.Lock()
		c.slowTo = c.opt.Now().Add(slowPause)
		c.mu.Unlock()
	}
	c.release(flightsOf(pending), cancelled)
	return out
}

func flightsOf(m map[string]*flight) []*flight {
	out := make([]*flight, 0, len(m))
	for _, f := range m {
		out = append(out, f)
	}
	return out
}

// Open starts the connection to the service when a search begins, so the
// handshake isn't part of the first check's wait. It does nothing for a
// connection used in the last few seconds, while the service is backing off,
// or on a metered connection, and never follows a redirect.
func (c *Checker) Open() {
	c.mu.Lock()
	now := c.opt.Now()
	if !c.allowed() || c.opening || c.closedLocked() || now.Before(c.pausedTo) || now.Sub(c.usedAt) < idleKeep {
		c.mu.Unlock()
		return
	}
	c.opening = true
	c.mu.Unlock()
	c.work.Go(func() {
		defer func() {
			c.mu.Lock()
			c.opening = false
			c.mu.Unlock()
		}()
		if c.Metered() {
			return
		}
		ctx, cancel := context.WithTimeout(c.work.Context(), c.opt.Timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, strings.TrimRight(c.opt.Base, "/")+"/", nil)
		if err != nil {
			return
		}
		req.Header.Set("User-Agent", userAgent)
		client := *c.opt.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		resp.Body.Close()
		c.touch()
	})
}

func (c *Checker) closedLocked() bool { return c.work.Context().Err() != nil }

func (c *Checker) touch() {
	c.mu.Lock()
	c.usedAt = c.opt.Now()
	c.mu.Unlock()
}

// Prefetch queues the checks of the tracks whose state isn't known behind
// everything else and returns at once; the verdicts are there for the next
// answer.
func (c *Checker) Prefetch(ids []string) {
	c.ensureLoaded()
	var started []*flight
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] || !videoPattern.MatchString(id) || len(seen) >= maxPerCheck {
			continue
		}
		seen[id] = true
		if f, _ := c.join(id, Background, 0); f != nil {
			started = append(started, f)
		}
	}
	c.release(started, false)
}

// release drops callers' interest; a flight nobody waits for is cancelled
// when its caller was.
func (c *Checker) release(flights []*flight, cancel bool) {
	if len(flights) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range flights {
		f.waiters--
		if cancel && f.waiters == 0 {
			f.cancelled = true
			f.cancel()
		}
	}
}

// join returns the flight asking about id, starting one when nothing is
// known, nothing is waiting out a pause and no other asks; nil when there is
// nothing to wait for. A queued flight asked for at a higher priority moves up.
// hopeless says the answer can't come within budget (0 is no limit).
func (c *Checker) join(id string, prio Priority, budget time.Duration) (f *flight, hopeless bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.knownLocked(id) != Unknown {
		return nil, false
	}
	now := c.opt.Now()
	if f, ok := c.flights[id]; ok && !f.cancelled {
		f.waiters++
		if f.queued && prio < f.prio {
			c.dequeueLocked(f)
			f.prio = prio
			c.queue[prio] = append(c.queue[prio], f)
			c.pumpLocked()
		}
		return f, c.hopelessLocked(f, budget)
	}
	if c.closedLocked() || now.Before(c.pausedTo) || now.Before(c.failed[id]) || !c.allowed() {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(c.work.Context(), flightTimeout)
	f = &flight{id: id, prio: prio, done: make(chan struct{}), waiters: 1, cancel: cancel, ctx: ctx, queued: true}
	c.flights[id] = f
	c.queue[prio] = append(c.queue[prio], f)
	c.pumpLocked()
	return f, c.hopelessLocked(f, budget)
}

// hopelessLocked says whether f can't be answered within budget: the checks
// ahead of it, at its priority or above, fill the workers for longer.
func (c *Checker) hopelessLocked(f *flight, budget time.Duration) bool {
	if budget <= 0 || !f.queued {
		return false
	}
	ahead := 0
	for p := Search; p <= f.prio; p++ {
		for _, q := range c.queue[p] {
			if q == f {
				break
			}
			ahead++
		}
	}
	free := max(0, c.slots(f.prio)-c.running)
	rounds := float64(max(0, ahead+1-free)) / float64(c.slots(f.prio))
	lat := c.latency
	if lat == 0 {
		lat = defaultLatency
	}
	return time.Duration((1+rounds)*float64(lat)) > budget*3/2
}

func (c *Checker) dequeueLocked(f *flight) {
	q := c.queue[f.prio]
	if i := slices.Index(q, f); i >= 0 {
		c.queue[f.prio] = slices.Delete(q, i, i+1)
	}
}

// Close ends the checks, waiting ones included, waits for the requests in
// flight and writes the verdicts a last time. A closed checker asks and writes
// nothing more.
func (c *Checker) Close() {
	c.mu.Lock()
	if c.saveTick != nil {
		c.saveTick.Stop()
		c.saveTick = nil
	}
	for p := range c.queue {
		for _, f := range c.queue[p] {
			f.cancel()
			if c.flights[f.id] == f {
				delete(c.flights, f.id)
			}
			close(f.done)
		}
		c.queue[p] = nil
	}
	// Under mu, so no check is queued or started after.
	c.work.Cancel()
	c.mu.Unlock()
	if !c.work.Close(closeWait) {
		log.Warnf("AI labels: a check didn't end in time")
	}
	c.saving.Lock()
	defer c.saving.Unlock()
	if !c.sealed {
		c.writeLocked()
		c.sealed = true
	}
}

// pumpLocked starts queued checks while workers are free, the highest
// priority first.
func (c *Checker) pumpLocked() {
	for p := Search; p < priorities; p++ {
		for len(c.queue[p]) > 0 && c.running < c.slots(p) {
			f := c.queue[p][0]
			c.queue[p] = c.queue[p][1:]
			f.queued = false
			c.running++
			c.work.Go(func() { c.run(f) })
		}
	}
}

func (c *Checker) run(f *flight) {
	started := c.opt.Now()
	state, err := Unknown, error(context.Canceled)
	c.mu.Lock()
	paused := started.Before(c.pausedTo)
	c.mu.Unlock()
	if f.ctx.Err() == nil && !paused {
		state, err = c.ask(f.ctx, f.id)
		c.record(f.id, state, err, started)
	}
	f.state = state
	f.cancel()
	c.mu.Lock()
	c.running--
	if c.flights[f.id] == f {
		delete(c.flights, f.id)
	}
	if err == nil {
		took := c.opt.Now().Sub(started)
		if c.latency == 0 {
			c.latency = took
		} else {
			c.latency = (c.latency*7 + took) / 8
		}
	}
	c.pumpLocked()
	c.mu.Unlock()
	close(f.done)
}

// transportError is a failure that says the service or the network isn't
// answering. limited is a 429: the service asked for quiet.
type transportError struct {
	error
	limited bool
}

func (c *Checker) ask(ctx context.Context, id string) (State, error) {
	ctx, cancel := context.WithTimeout(ctx, c.opt.Timeout)
	defer cancel()
	payload, _ := json.Marshal(map[string]any{
		"videoId": id,
		"context": map[string]any{"client": map[string]any{
			"clientName": clientName, "clientVersion": clientVersion, "hl": c.opt.Lang, "gl": c.opt.Region,
		}},
	})
	u := strings.TrimRight(c.opt.Base, "/") + "/youtubei/v1/next?prettyPrint=false&fields=" + fieldsMask
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return Unknown, errors.New("couldn't build the request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.opt.Client.Do(req)
	if err == nil {
		c.touch()
	}
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if errors.Is(err, context.Canceled) {
			return Unknown, context.Canceled
		}
		return Unknown, transportError{error: fmt.Errorf("couldn't reach YouTube Music: %w", err)}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return Unknown, transportError{fmt.Errorf("YouTube Music answered with status %d", resp.StatusCode), true}
	case resp.StatusCode >= 500:
		return Unknown, transportError{error: fmt.Errorf("YouTube Music answered with status %d", resp.StatusCode)}
	case resp.StatusCode != http.StatusOK:
		return Unknown, fmt.Errorf("YouTube Music answered with status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	switch {
	case errors.Is(err, context.Canceled):
		return Unknown, context.Canceled
	case err != nil:
		return Unknown, transportError{error: fmt.Errorf("couldn't read the answer: %w", err)}
	case len(data) > maxBody:
		return Unknown, errors.New("the answer is larger than a masked one")
	}
	return ParseLabel(data, id)
}

func (c *Checker) record(id string, state State, err error, started time.Time) {
	if errors.Is(err, context.Canceled) {
		return
	}
	c.mu.Lock()
	now := c.opt.Now()
	switch err {
	case nil:
		c.fails = 0
		c.lastOK = now
		c.slowTo = time.Time{}
		delete(c.failed, id)
		c.settleLocked(id, state == AI, now.Add(negativeTTL))
		if state == AI {
			c.addLabelledLocked(id)
			break
		}
		if len(c.clean) >= negativeMax {
			for k, until := range c.clean {
				if !now.Before(until) {
					delete(c.clean, k)
				}
			}
		}
		if len(c.clean) >= negativeMax {
			clear(c.clean)
		}
		c.clean[id] = now.Add(negativeTTL)
		c.dirty.clean = true
		c.scheduleSaveLocked()
	default:
		if len(c.failed) >= failedMax {
			clear(c.failed)
		}
		c.failed[id] = now.Add(failedTTL)
		var te transportError
		// Requests that left before the pause began are one outage, one strike.
		// A timeout or a server error with answers coming in meanwhile is that
		// track's own trouble; a 429 is the service's request to stop.
		if errors.As(err, &te) && started.After(c.struckAt) && (te.limited || !c.lastOK.After(started)) {
			c.fails++
			c.struckAt = now
			c.pausedTo = now.Add(min(backoffFirst<<min(c.fails-1, 5), backoffCeil))
			log.Debugf("AI labels: %v, waiting until %s", err, c.pausedTo.Format(time.TimeOnly))
		}
	}
	if state == AI && err == nil {
		c.dirty.labelled = true
		c.scheduleSaveLocked()
	}
	c.mu.Unlock()
}

// scheduleSaveLocked writes what changed after a while, not after every
// answer.
func (c *Checker) scheduleSaveLocked() {
	if c.opt.Dir == "" || c.saveTick != nil || c.closedLocked() {
		return
	}
	c.saveTick = time.AfterFunc(saveDelay, func() {
		c.mu.Lock()
		c.saveTick = nil
		c.mu.Unlock()
		c.Flush()
	})
}

// Flush writes the changed verdicts now.
func (c *Checker) Flush() {
	c.saving.Lock()
	defer c.saving.Unlock()
	if !c.sealed {
		c.writeLocked()
	}
}

// writeLocked writes the changed files; the caller holds saving.
func (c *Checker) writeLocked() {
	if c.opt.Dir == "" {
		return
	}
	c.mu.Lock()
	changed := c.dirty
	c.dirty = verdictFiles{}
	data := map[string][]byte{}
	if changed.labelled {
		data[labelledFile] = []byte(strings.Join(c.order, "\n") + "\n")
	}
	if changed.clean {
		var clean strings.Builder
		now := c.opt.Now()
		for id, until := range c.clean {
			if now.Before(until) {
				clean.WriteString(id + " " + strconv.FormatInt(until.Unix(), 10) + "\n")
			}
		}
		data[cleanFile] = []byte(clean.String())
	}
	if changed.evidence {
		data[evidenceFile] = c.evidenceTextLocked()
	}
	c.mu.Unlock()
	for name, content := range data {
		if err := atomicfile.WriteFile(filepath.Join(c.opt.Dir, name), content, 0o600); err != nil {
			log.Warnf("AI labels: couldn't keep the verdicts: %v", err)
			c.mu.Lock()
			switch name {
			case labelledFile:
				c.dirty.labelled = true
			case cleanFile:
				c.dirty.clean = true
			case evidenceFile:
				c.dirty.evidence = true
			}
			c.mu.Unlock()
		}
	}
}
