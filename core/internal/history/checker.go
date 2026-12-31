package history

import (
	"context"
	"errors"
	"hash/fnv"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// Each followed artist is checked about this often.
	checkEvery = 24 * time.Hour
	// checkStart keeps the checks out of the way of the daemon's start.
	checkStart = time.Minute
	// The checks of all artists are spaced over a day, within these.
	// An artist this far past its time is caught up at up to 20 an hour.
	overdue    = 12 * time.Hour
	catchUpGap = 3 * time.Minute

	minCheckGap, maxCheckGap = 30 * time.Second, time.Hour

	// Artists never read come at once, so that a new account's releases show:
	// this many of a library in a row, the others like those far behind.
	firstRound = 40
	firstGap   = 5 * time.Second
	// listEvery is how often the followed artists are read again; a follow
	// or unfollow the app hears of counts at once.
	listEvery    = 24 * time.Hour
	checkTimeout = time.Minute
	listTimeout  = 2 * time.Minute

	// Pauses of a library after failures in a row, doubling: the first and
	// the longest.
	offlineFirst, offlineMost = 5 * time.Minute, time.Hour
	failedFirst, failedMost   = 5 * time.Minute, 24 * time.Hour
	refusedFirst, refusedMost = time.Hour, 24 * time.Hour
)

// Checker looks for new releases of followed artists in the background, one
// request at a time, and stores what it finds.
type Checker struct {
	store   *Store
	sources func(ctx context.Context) ([]source.Source, error)
	resting func() bool
	wake    chan struct{}

	mu  sync.Mutex
	ops []func()

	// Run's own.
	libs map[string]*watchedLibrary
	// next is the earliest time of the next request.
	next  time.Time
	began time.Time
	// hurry says somebody waits for the next request: an account is new, or an
	// artist was followed.
	hurry bool
}

type watchedLibrary struct {
	src     source.Source
	watcher source.ReleaseWatcher
	// listed is when the followed artists were read, zero before.
	listed  time.Time
	artists []string
	// failed is when the check of an artist last failed.
	failed map[string]time.Time
	// stuck is the artist whose check timed out last.
	stuck string
	// until pauses the library after fails failures in a row.
	until   time.Time
	offline bool
	fails   int
}

// NewChecker checks the sources that are a source.ReleaseWatcher. While
// resting says so it asks nothing.
func NewChecker(s *Store, sources func(ctx context.Context) ([]source.Source, error), resting func() bool) *Checker {
	return &Checker{store: s, sources: sources, resting: resting, wake: make(chan struct{}, 1), libs: map[string]*watchedLibrary{}}
}

// Wake makes Run look again, after the libraries, the settings or the
// connection changed.
func (c *Checker) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Checker) do(op func()) {
	c.mu.Lock()
	c.ops = append(c.ops, op)
	c.mu.Unlock()
	c.Wake()
}

// Follow notes that an artist was followed or unfollowed.
func (c *Checker) Follow(library, artistID string, followed bool) {
	c.do(func() {
		if err := c.store.follow(context.Background(), library, artistID, followed); err != nil {
			log.Warnf("release check: %v", err)
		}
		l := c.libs[library]
		if l == nil || l.listed.IsZero() {
			return
		}
		l.artists = slices.DeleteFunc(l.artists, func(id string) bool { return id == artistID })
		if followed {
			l.artists = append(l.artists, artistID)
			c.hurry = true
		}
	})
}

// Now has the next request not wait for its turn.
func (c *Checker) Now() {
	c.do(func() { c.next = time.Now() })
}

// AccountChanged forgets what was read of a library's account, also when the
// account is only about to be read again.
func (c *Checker) AccountChanged(library string) {
	c.do(func() {
		delete(c.libs, library)
		if err := c.store.forgetFollowed(context.Background(), library); err != nil {
			log.Warnf("release check: %v", err)
		}
	})
}

// NetworkChanged ends the pauses that were for want of a connection.
func (c *Checker) NetworkChanged() {
	c.do(func() {
		for _, l := range c.libs {
			if l.offline {
				l.offline, l.until, l.fails = false, time.Time{}, 0
			}
		}
	})
}

// Run checks until ctx ends. With nothing to do it waits for a Wake, without
// a timer.
func (c *Checker) Run(ctx context.Context) {
	c.began = time.Now()
	for ctx.Err() == nil {
		var due <-chan time.Time
		if at := c.step(ctx); !at.IsZero() {
			due = time.After(max(time.Until(at), time.Second))
		}
		select {
		case <-ctx.Done():
		case <-c.wake:
		case <-due:
		}
	}
}

// soonest is the earlier of two times, where zero is none.
func soonest(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

// step makes at most one request and says when to look again; zero is only
// on a Wake.
func (c *Checker) step(ctx context.Context) (at time.Time) {
	c.mu.Lock()
	ops := c.ops
	c.ops = nil
	c.mu.Unlock()
	for _, op := range ops {
		op()
	}
	if c.resting() {
		return time.Time{}
	}
	libs, err := c.watched(ctx)
	if err != nil {
		log.Warnf("release check: %v", err)
		return time.Now().Add(failedFirst)
	}
	if len(libs) == 0 {
		return time.Time{}
	}
	now := time.Now()
	if c.next.IsZero() {
		c.next = c.began.Add(checkStart + rand.N(checkStart))
	}
	if c.hurry {
		c.hurry = false
		if at := c.began.Add(checkStart); at.After(now) {
			c.next = soonest(c.next, at)
		} else {
			c.next = soonest(c.next, now)
		}
	}
	if now.Before(c.next) {
		return c.next
	}

	var best struct {
		lib *watchedLibrary
		id  string
		due time.Time
		// checked is how many artists of the library have been read.
		checked int
	}
	total := 0
	for _, l := range libs {
		if now.Before(l.until) {
			at = soonest(at, l.until)
			continue
		}
		if g, ok := l.src.(source.StreamGate); ok {
			// A connection the service refuses is left alone altogether.
			if wait := g.StreamsWait(); wait > 0 {
				at = soonest(at, now.Add(min(wait, refusedMost)))
				continue
			}
		}
		if l.listed.IsZero() || now.Sub(l.listed) >= listEvery {
			c.next = time.Now().Add(minCheckGap)
			c.list(ctx, l)
			return c.next
		}
		if len(l.artists) == 0 {
			continue // no timer: read again on a Wake a day later
		}
		at = soonest(at, l.listed.Add(listEvery))
		times, err := c.store.CheckTimes(ctx, l.src.Library().ID)
		if err != nil {
			log.Warnf("release check: %v", err)
			return now.Add(failedFirst)
		}
		total += len(l.artists)
		for _, id := range l.artists {
			due := dueAt(now, id, times[id], l.failed[id])
			if best.lib == nil || due.Before(best.due) {
				best.lib, best.id, best.due, best.checked = l, id, due, len(times)
			}
		}
	}
	switch {
	case best.lib == nil:
		return at
	case best.due.After(now):
		return soonest(at, best.due)
	}
	c.check(ctx, best.lib, best.id)
	gap := checkGap(total)
	never := best.due.IsZero()
	switch {
	case never && best.checked < firstRound:
		gap = firstGap + rand.N(firstGap)
	// Behind, as after days switched off or on a computer seldom on.
	case never, now.Sub(best.due) > overdue:
		gap = min(gap, catchUpGap+rand.N(catchUpGap/3))
	}
	c.next = time.Now().Add(gap)
	return c.next
}

// watched are the libraries to check, keeping what is known of those whose
// source is still the same.
func (c *Checker) watched(ctx context.Context) ([]*watchedLibrary, error) {
	srcs, err := c.sources(ctx)
	if err != nil {
		return nil, err
	}
	var out []*watchedLibrary
	kept := map[string]*watchedLibrary{}
	for _, src := range srcs {
		w, ok := src.(source.ReleaseWatcher)
		if !ok {
			continue
		}
		if r, ok := src.(source.SignInReporter); ok && r.SignInRefused() {
			continue
		}
		id := src.Library().ID
		l := c.libs[id]
		if l == nil || l.src != src {
			l = &watchedLibrary{src: src, watcher: w, failed: map[string]time.Time{}}
			if known, err := c.store.Followed(ctx, id); err == nil && known == nil {
				c.hurry = true
			}
			until, err := c.store.rest(ctx, id)
			if err != nil {
				log.Warnf("release check: %v", err)
			}
			// No further than a pause can be, should the clock have been set back.
			if most := time.Now().Add(refusedMost); until.After(most) {
				until = most
			}
			l.until = until
		}
		kept[id] = l
		out = append(out, l)
	}
	c.libs = kept
	return out, nil
}

func (c *Checker) list(ctx context.Context, l *watchedLibrary) {
	rctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	artists, err := l.watcher.FollowedArtists(rctx)
	if err != nil {
		if ctx.Err() == nil {
			c.fail(ctx, l, err)
		}
		return
	}
	l.listed, l.artists, l.offline = time.Now(), l.artists[:0], false
	for _, a := range artists {
		if a.ID != "" && !slices.Contains(l.artists, a.ID) {
			l.artists = append(l.artists, a.ID)
		}
	}
	if err := c.store.SetFollowed(ctx, l.src.Library().ID, l.artists); err != nil {
		log.Warnf("release check: %v", err)
	} else if kept, err := c.store.Followed(ctx, l.src.Library().ID); err == nil {
		l.artists = kept
	}
	times, err := c.store.CheckTimes(ctx, l.src.Library().ID)
	if err != nil || len(l.artists) == 0 {
		return
	}
	if len(times) < firstRound && slices.ContainsFunc(l.artists, func(id string) bool { return times[id] == 0 }) {
		c.next = time.Now().Add(firstGap)
		return
	}
	// A restart keeps the distance to the last check before it.
	var last int64
	for _, at := range times {
		last = max(last, at)
	}
	if t := time.Unix(last, 0); last > 0 && t.Before(time.Now()) {
		if after := t.Add(checkGap(len(l.artists))); after.After(c.next) {
			c.next = after
		}
	}
}

func (c *Checker) check(ctx context.Context, l *watchedLibrary, artist string) {
	rctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	albums, err := l.watcher.ListedReleases(rctx, artist)
	if err == nil {
		err = c.store.SeenReleases(rctx, l.src.Library().ID, artist, albums)
	}
	switch {
	case err == nil:
		l.fails, l.offline = 0, false
		delete(l.failed, artist)
	case ctx.Err() != nil:
	case errors.Is(err, source.ErrNotFound):
		l.failed[artist] = time.Now()
	default:
		// An artist that times out twice running is put back like any other
		// failure, so the rest get their turn.
		var slow net.Error
		again := errors.As(err, &slow) && slow.Timeout() && l.stuck == artist
		l.stuck = artist
		if !c.fail(ctx, l, err) || again {
			l.failed[artist] = time.Now()
		}
	}
}

// fail is l.fail, keeping a pause the service asked for over a restart.
func (c *Checker) fail(ctx context.Context, l *watchedLibrary, err error) (connection bool) {
	connection = l.fail(err)
	if connection && !l.offline {
		if err := c.store.setRest(ctx, l.src.Library().ID, l.until); err != nil {
			log.Warnf("release check: %v", err)
		}
	}
	return connection
}

// fail pauses the library after err and says whether err was about the
// connection, and so about no artist.
func (l *watchedLibrary) fail(err error) (connection bool) {
	err = source.Unreachable(err)
	l.fails++
	held, isHeld := source.HeldFor(err)
	first, most := failedFirst, failedMost
	l.offline = false
	switch {
	case isHeld, source.ConnectionRefused(err), errors.Is(err, source.ErrRateLimited):
		first, most, connection = refusedFirst, refusedMost, true
	case errors.Is(err, source.ErrSignInRefused):
		first, most, connection = refusedMost, refusedMost, true
	case errors.Is(err, source.ErrNoConnection), errors.Is(err, context.DeadlineExceeded):
		first, most, connection = offlineFirst, offlineMost, true
		l.offline = true
	}
	wait := max(holdoff.Backoff(l.fails, first, most), min(held, refusedMost))
	l.until = time.Now().Add(wait)
	log.Debugf("release check: library %s rests %s: %v", l.src.Library().ID, wait, err)
	return connection
}

// dueAt is when an artist is to be checked: at once when it never was, else a
// day later, give or take a twentieth. The same artist and check always give the
// same time, so a restart changes nothing.
func dueAt(now time.Time, artist string, checked int64, failed time.Time) time.Time {
	var due time.Time
	// A check of the future was made with a clock that has been set back.
	if t := time.Unix(checked, 0); checked > 0 && !t.After(now) {
		h := fnv.New32a()
		h.Write([]byte(artist + " " + strconv.FormatInt(checked, 10)))
		due = t.Add(checkEvery*19/20 + time.Duration(h.Sum32()%1000)*checkEvery/10000)
	}
	if again := failed.Add(checkEvery); !failed.IsZero() && again.After(due) {
		due = again
	}
	return due
}

// checkGap is the pause after a check of n artists: between half a day and a
// whole one, shared among them.
func checkGap(n int) time.Duration {
	share := checkEvery / time.Duration(max(n, 1))
	gap := share/2 + rand.N(share/2)
	return min(max(gap, minCheckGap), maxCheckGap)
}
