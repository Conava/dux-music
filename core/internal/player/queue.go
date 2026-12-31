package player

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Item is one queue entry. UID stays the same while the item is moved, so an
// mpv playlist entry can be matched back to it after edits.
type Item struct {
	UID   uint64       `json:"uid"`
	Track source.Track `json:"track"`
	// Added marks an item the user put in by hand (play next, add to queue).
	Added bool `json:"added,omitempty"`
	// Auto marks an item auto-continue appended; never set together with Added.
	Auto bool `json:"auto,omitempty"`
	// Next marks an item put in with Play next that hasn't been played past.
	Next bool `json:"next,omitempty"`
	// Why says why auto-continue chose it; only with Auto.
	Why *Why `json:"why,omitempty"`
	// Origin is where the user queued it from, nil when nothing said. Its
	// listens are recorded with it in place of the queue's.
	Origin *Origin `json:"origin,omitempty"`
	// Heard marks an auto item a second of which was heard, and Told one that
	// was told as turned down: neither is turned down (again).
	Heard bool `json:"heard,omitempty"`
	Told  bool `json:"told,omitempty"`
	// behind marks an item the user put after the end of the played list,
	// which may still be filling up.
	behind bool
}

// Why is how auto-continue came to a track.
type Why struct {
	// Mode is ContinueSimilar or ContinueRandom.
	Mode string `json:"mode"`
	// Seed and Signal are of a similar pick: the session track that brought it
	// in most and what linked the two (similar.Why).
	Seed   source.Ref `json:"seed,omitzero"`
	Signal string     `json:"signal,omitempty"`
	// Policy numbers the ranking that chose; 0 is the source's own order.
	Policy int `json:"policy,omitempty"`
}

// Origin says what the queue was started from, for "Continue listening".
// Kind is track, album, playlist, library, favorites or adhoc. Modified turns
// true once the user edits the queue (play next, reorder, remove).
type Origin struct {
	Kind     string `json:"kind"`
	Library  string `json:"library,omitempty"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	Modified bool   `json:"modified"`
	// Albums says the queue is made of albums: shuffle then orders the albums
	// and keeps each one's tracks in order, where a list of tracks is mixed
	// track by track.
	Albums bool `json:"albums,omitempty"`
	// Shelf is the id of the shelf or page the queue was started from. It
	// is only recorded: nothing tells queues apart by it.
	Shelf string `json:"shelf,omitempty"`
}

const (
	RepeatOff = "off"
	RepeatAll = "all"
	RepeatOne = "one"
)

// Queue is the play order. cur is -1 when nothing is selected. While
// shuffled, orig keeps the unshuffled order as UIDs so shuffle off can
// restore it.
type Queue struct {
	items   []Item
	cur     int
	nextUID uint64
	origin  Origin
	shuffle bool
	repeat  string
	orig    []uint64
	// removed keeps what Insert gives an item that is put back, by track.
	removed map[source.Ref]removedItem
	// skip, when set, says which items can't play now; Peek passes them.
	skip func(Item) bool
	// held, when set, says which items are out of reach for now: Peek passes
	// them too as long as another one can play.
	held func(Item) bool
	// blocked, when set, says which items never come up by themselves.
	blocked func(Item) bool
	// failed are the items that couldn't be played since something was heard.
	failed map[uint64]bool
	// stoodIn is the item last brought forward past held ones, cameNext the
	// current one if it was marked Next when it got there.
	stoodIn, cameNext uint64
	// ahead, when set, hears which tracks a search is about to ask about.
	ahead func([]source.Track)
	// version changes with the queue, stamp with what skip and held answer.
	version uint64
	stamp   func() uint64
	// last is the result of the last Peek and what it was made for.
	last struct {
		version, stamp uint64
		index          int
		ok             bool
	}
}

// removedItem is an item taken out, with rejected set when the removal itself
// told it as turned down.
type removedItem struct {
	Item
	rejected bool
}

func NewQueue() *Queue { return &Queue{cur: -1, repeat: RepeatOff} }

func newQueue(r Resolver) *Queue {
	q := NewQueue()
	stands := func(source.Track) bool { return false }
	if c, ok := r.(CopyFinder); ok {
		stands = c.StandsIn
	}
	if b, ok := r.(CopyBatcher); ok {
		q.ahead = b.StandInsAhead
	}
	// The copy is asked first: Skip tells the user what it passes over.
	if a, ok := r.(Availability); ok {
		q.skip = func(it Item) bool { return !stands(it.Track) && a.Skip(it.Track.Ref()) }
	}
	if h, ok := r.(StreamHolder); ok {
		q.held = func(it Item) bool { return !stands(it.Track) && h.Held(it.Track.Ref()) }
		q.stamp = h.Stamp
	}
	return q
}

func (q *Queue) wrap(tracks []source.Track) []Item {
	out := make([]Item, len(tracks))
	for i, t := range tracks {
		q.nextUID++
		out[i] = Item{UID: q.nextUID, Track: t}
	}
	return out
}

// Replace swaps the whole queue, selects start and shuffles around it when
// shuffle is on.
func (q *Queue) Replace(tracks []source.Track, start int, origin Origin) {
	q.version++
	q.items = q.wrap(tracks)
	q.cur = -1
	if start >= 0 && start < len(q.items) {
		q.cur = start
	}
	q.origin = origin
	q.orig = nil
	q.removed = nil
	if q.shuffle {
		q.reshuffle(origin.Albums)
	}
}

func insertAt[T any](s []T, at int, v ...T) []T {
	return append(s[:at], append(v, s[at:]...)...)
}

func (q *Queue) origIndex(uid uint64) int {
	for i, u := range q.orig {
		if u == uid {
			return i
		}
	}
	return -1
}

// Add appends tracks the user picked (marked Added), or inserts them after
// the current item when next is set, behind the run of earlier Play next
// items that directly follows it. An empty queue selects the first added item.
func (q *Queue) Add(tracks []source.Track, next bool) {
	q.add(tracks, next, true)
}

func (q *Queue) add(tracks []source.Track, next, byHand bool) {
	next = next && q.cur >= 0
	if next {
		q.putNext(q.takeNext())
	}
	at, oat := len(q.items), len(q.orig)
	if next {
		at = q.cur + 1
		for at < len(q.items) && q.items[at].Next {
			at++
		}
		if q.orig != nil {
			oat = q.origIndex(q.items[q.cur].UID) + 1
			for oat < len(q.orig) && q.isNext(q.orig[oat]) {
				oat++
			}
		}
	}
	q.insert(tracks, at, oat, next, byHand)
	if byHand && !next {
		for i := range q.items[at:] {
			q.items[at+i].behind = true
		}
	}
}

// Insert puts tracks the user picked at index at, clamped to the queue; the
// current item stays current. While shuffled they also go ahead of the item
// at that index in the unshuffled order.
func (q *Queue) Insert(tracks []source.Track, at int) {
	at = min(max(at, 0), len(q.items))
	oat := len(q.orig)
	if at < len(q.items) {
		if i := q.origIndex(q.items[at].UID); i >= 0 {
			oat = i
		}
	}
	// At the very end it is behind the list, as with Add, and so it is among
	// others that are.
	behind := at == len(q.items) || q.items[at].behind
	q.insert(tracks, at, oat, false, true)
	for i := at; i < at+len(tracks); i++ {
		ref := q.items[i].Track.Ref()
		if was, ok := q.removed[ref]; ok {
			it := &q.items[i]
			it.behind, it.Origin, it.Added, it.Auto, it.Why, it.Heard, it.Told = was.behind, was.Origin, was.Added, was.Auto, was.Why, was.Heard, was.Told
			delete(q.removed, ref)
		} else {
			q.items[i].behind = behind
		}
	}
}

// noteRemoved remembers where an item stood that is about to go.
func (q *Queue) noteRemoved(it Item) {
	if q.removed == nil {
		q.removed = map[source.Ref]removedItem{}
	}
	q.removed[it.Track.Ref()] = removedItem{Item: it}
}

// queuedFrom sets the origin of the items added after uid last.
func (q *Queue) queuedFrom(last uint64, from *Origin) {
	if from == nil {
		return
	}
	for i := range q.items {
		if q.items[i].UID > last {
			q.items[i].Origin = from
		}
	}
}

// insert puts tracks at items index at and, while shuffled, at orig index oat.
func (q *Queue) insert(tracks []source.Track, at, oat int, next, byHand bool) {
	q.version++
	items := q.wrap(tracks)
	for i := range items {
		items[i].Added = byHand
		items[i].Next = next
	}
	if q.orig != nil {
		uids := make([]uint64, len(items))
		for i, it := range items {
			uids[i] = it.UID
		}
		q.orig = insertAt(q.orig, oat, uids...)
	}
	q.items = insertAt(q.items, at, items...)
	if q.cur >= at {
		q.cur += len(items)
	}
	if q.cur < 0 && len(q.items) > 0 {
		q.cur = 0
	}
	q.origin.Modified = q.origin.Modified || len(q.items) > len(items)
}

// takeNext takes out the Play next items that are still to come, in order, and
// putNext puts them right after the current item.
func (q *Queue) takeNext() []Item {
	var run []Item
	kept := make([]Item, 0, len(q.items))
	for i, it := range q.items {
		if i > q.cur && it.Next {
			run = append(run, it)
		} else {
			kept = append(kept, it)
		}
	}
	q.items = kept
	return run
}

func (q *Queue) putNext(run []Item) { q.items = insertAt(q.items, q.cur+1, run...) }

func (q *Queue) isNext(uid uint64) bool {
	return slices.ContainsFunc(q.items, func(it Item) bool { return it.UID == uid && it.Next })
}

// Grow puts tracks of the list being played that weren't there yet in place:
// before ahead of the current item, after at the end but for what the user
// added there meanwhile. While shuffled they land at random places after the
// current item and keep their list place in the unshuffled order, past the
// Play next run. Not an edit, and not added by hand.
func (q *Queue) Grow(before, after []source.Track) {
	q.version++
	if q.orig != nil {
		pre, post := q.wrap(before), q.wrap(after)
		uids := func(items []Item) []uint64 {
			out := make([]uint64, len(items))
			for i, it := range items {
				out[i] = it.UID
			}
			return out
		}
		end := q.listEnd()
		mine := uids(q.items[end:])
		list := slices.DeleteFunc(slices.Clone(q.orig), func(u uint64) bool { return slices.Contains(mine, u) })
		q.orig = slices.Concat(uids(pre), list, uids(post), mine)
		// Past the Play next run, which stays right after the current item.
		first := q.cur + 1
		for first < len(q.items) && q.items[first].Next {
			first++
		}
		if q.origin.Albums {
			q.growAlbums(append(pre, post...), first, end)
		} else {
			q.mixIn(append(pre, post...), first, max(end, first))
		}
		if q.cur < 0 && len(q.items) > 0 {
			q.cur = 0
		}
		return
	}
	modified := q.origin.Modified
	items := q.wrap(before)
	q.items = insertAt(q.items, 0, items...)
	if q.cur >= 0 {
		q.cur += len(items)
	}
	q.insert(after, q.listEnd(), len(q.orig), false, false)
	q.origin.Modified = modified
}

// mixIn spreads items at random places within items[first:end] in one pass,
// keeping the order of what is there.
func (q *Queue) mixIn(items []Item, first, end int) {
	rand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	old := q.items[first:end]
	out := append(make([]Item, 0, len(q.items)+len(items)), q.items[:first]...)
	for len(old)+len(items) > 0 {
		if rand.IntN(len(old)+len(items)) < len(items) {
			out, items = append(out, items[0]), items[1:]
		} else {
			out, old = append(out, old[0]), old[1:]
		}
	}
	q.items = append(out, q.items[end:]...)
}

// listEnd is where the played list ends: the tracks the user put behind it
// come after.
func (q *Queue) listEnd() int {
	end := len(q.items)
	for end > q.cur+1 && q.items[end-1].behind {
		end--
	}
	return end
}

// Extend appends tracks the way a growing shuffle does: not an edit, so the
// origin stays unmodified.
func (q *Queue) Extend(tracks []source.Track) {
	modified := q.origin.Modified
	q.add(tracks, false, false)
	q.origin.Modified = modified
}

// ExtendAuto is Extend for tracks auto-continue picked, marked Auto.
func (q *Queue) ExtendAuto(tracks []source.Track, why map[source.Ref]Why) {
	n := len(q.items)
	q.Extend(tracks)
	for i := n; i < len(q.items); i++ {
		q.items[i].Auto = true
		if w, ok := why[q.items[i].Track.Ref()]; ok {
			q.items[i].Why = &w
		}
	}
}

// mark changes the item with uid, if it is still there.
func (q *Queue) mark(uid uint64, change func(*Item)) {
	for i := range q.items {
		if q.items[i].UID == uid {
			change(&q.items[i])
			return
		}
	}
}

// Remove drops item i and reports whether it was the current one. The
// following item then becomes current; past the end, the last one.
func (q *Queue) Remove(i int) (bool, error) {
	q.version++
	if i < 0 || i >= len(q.items) {
		return false, fmt.Errorf("queue index %d out of range", i)
	}
	if oi := q.origIndex(q.items[i].UID); oi >= 0 {
		q.orig = append(q.orig[:oi], q.orig[oi+1:]...)
	}
	q.noteRemoved(q.items[i])
	q.items = append(q.items[:i], q.items[i+1:]...)
	wasCurrent := i == q.cur
	switch {
	case i < q.cur:
		q.cur--
	case wasCurrent && q.cur >= len(q.items):
		q.cur = len(q.items) - 1
	}
	q.origin.Modified = true
	return wasCurrent, nil
}

// DropLibrary removes every item of library lib. When the current item goes,
// the first remaining item after it becomes current; with none after it the
// last remaining item is selected and noneAfter says so.
func (q *Queue) DropLibrary(lib string) (removed, currentDropped, noneAfter bool) {
	q.version++
	var kept []Item
	cur := -1
	for i, it := range q.items {
		if it.Track.Library == lib {
			if i == q.cur {
				currentDropped = true
				cur = len(kept)
			}
			removed = true
			continue
		}
		if i == q.cur {
			cur = len(kept)
		}
		kept = append(kept, it)
	}
	if !removed {
		return false, false, false
	}
	q.items, q.cur = kept, cur
	if q.orig != nil {
		have := make(map[uint64]bool, len(kept))
		for _, it := range kept {
			have[it.UID] = true
		}
		orig := q.orig[:0]
		for _, uid := range q.orig {
			if have[uid] {
				orig = append(orig, uid)
			}
		}
		q.orig = orig
	}
	if currentDropped && q.cur >= len(kept) {
		q.cur, noneAfter = len(kept)-1, true
	}
	q.origin.Modified = true
	return removed, currentDropped, noneAfter
}

// Move puts item from at position to and keeps the current item selected.
func (q *Queue) Move(from, to int) error {
	q.version++
	n := len(q.items)
	if from < 0 || from >= n || to < 0 || to >= n {
		return fmt.Errorf("queue move %d→%d out of range", from, to)
	}
	if from == to {
		return nil
	}
	curUID := q.currentUID()
	it := q.items[from]
	q.items = append(q.items[:from], q.items[from+1:]...)
	it.behind = to > 0 && q.items[to-1].behind || to < len(q.items) && q.items[to].behind
	q.items = insertAt(q.items, to, it)
	q.selectUID(curUID)
	if it.Next && !q.inNextRun(it.UID) {
		q.mark(it.UID, func(it *Item) { it.Next = false })
	}
	q.origin.Modified = true
	return nil
}

// inNextRun says that only Play next items lie between it and the current one.
func (q *Queue) inNextRun(uid uint64) bool {
	for i := q.cur + 1; i < len(q.items) && q.items[i].Next; i++ {
		if q.items[i].UID == uid {
			return true
		}
	}
	return false
}

func (q *Queue) currentUID() uint64 {
	if it, ok := q.Current(); ok {
		return it.UID
	}
	return 0
}

func (q *Queue) selectUID(uid uint64) {
	for i, x := range q.items {
		if x.UID == uid {
			q.setCur(i)
			return
		}
	}
}

// setCur selects item i; it and everything before it no longer count as
// Play next.
func (q *Queue) setCur(i int) {
	q.version++
	q.cur = i
	switch it := q.items[i]; {
	case it.Next:
		q.cameNext = it.UID
	case it.UID != q.cameNext:
		q.cameNext = 0
	}
	for j := range q.items[:i+1] {
		q.items[j].Next = false
	}
}

// KeepOnly drops every item but uid, which stays current.
func (q *Queue) KeepOnly(uid uint64) {
	q.version++
	for _, it := range q.items {
		if it.UID == uid {
			for _, other := range q.items {
				if other.UID != uid {
					q.noteRemoved(other)
				}
			}
			q.items, q.cur = []Item{it}, 0
			if q.orig != nil {
				q.orig = []uint64{uid}
			}
			q.origin.Modified = true
			return
		}
	}
}

func (q *Queue) Clear() {
	q.version++
	q.items = nil
	q.orig = nil
	q.removed = nil
	q.cur = -1
	q.origin = Origin{}
}

func (q *Queue) Jump(i int) error {
	if i < 0 || i >= len(q.items) {
		return fmt.Errorf("queue index %d out of range", i)
	}
	q.setCur(i)
	return nil
}

// undoJump returns a function that puts the current index and the Play next
// flags back as they are now, for a jump that is refused after it moved.
func (q *Queue) undoJump() func() {
	cur := q.cur
	var next []uint64
	for _, it := range q.items {
		if it.Next {
			next = append(next, it.UID)
		}
	}
	return func() {
		q.version++
		q.cur = cur
		for i := range q.items {
			q.items[i].Next = slices.Contains(next, q.items[i].UID)
		}
	}
}

func (q *Queue) Current() (Item, bool) {
	if q.cur < 0 || q.cur >= len(q.items) {
		return Item{}, false
	}
	return q.items[q.cur], true
}

// Peek is the item that plays after the current one, passing over items
// that can't play; with repeat all the first item follows the last.
func (q *Queue) Peek() (Item, bool) {
	if j := q.after(); j >= 0 {
		return q.items[j], true
	}
	return Item{}, false
}

// Upcoming is Peek for callers that ask all the time: it goes through the
// queue again only after something changed.
func (q *Queue) Upcoming() (Item, bool) {
	if j := q.upcoming(); j >= 0 {
		return q.items[j], true
	}
	return Item{}, false
}

func (q *Queue) upcoming() int {
	if q.stamp != nil && q.last.ok && q.last.version == q.version && q.last.stamp == q.stamp() {
		return q.last.index
	}
	return q.after()
}

// stamped is the stamp now, 0 without one.
func (q *Queue) stamped() uint64 {
	if q.stamp == nil {
		return 0
	}
	return q.stamp()
}

func (q *Queue) after() int {
	if q.stamp != nil {
		// Read first: a change during the scan makes it count as outdated.
		q.last.version, q.last.stamp, q.last.ok = q.version, q.stamp(), true
	}
	j := q.find(true)
	if j < 0 && q.held != nil {
		j = q.find(false)
	}
	q.last.index = j
	return j
}

// find is the index of the next item that can play, or -1; reachable leaves
// out those that are held.
func (q *Queue) find(reachable bool) int {
	if q.cur < 0 {
		return -1
	}
	for i := 1; i <= len(q.items); i++ {
		j := q.cur + i
		if j >= len(q.items) {
			if q.repeat != RepeatAll {
				break
			}
			j %= len(q.items)
		}
		q.tellAhead(i, j, 1)
		if !q.failed[q.items[j].UID] && !q.passed(j, reachable) {
			return j
		}
	}
	return -1
}

// fail has the queue pass over uid until forgetFailed.
func (q *Queue) fail(uid uint64) {
	q.version++
	if q.failed == nil {
		q.failed = map[uint64]bool{}
	}
	q.failed[uid] = true
}

func (q *Queue) forgetFailed() {
	q.version++
	q.failed = nil
}

// aheadBatch is how many tracks a search names at once.
const aheadBatch = 500

// tellAhead names the next batch once a search has passed over its first item:
// i counts the items looked at, j is the one looked at now.
func (q *Queue) tellAhead(i, j, step int) {
	if q.ahead == nil || i < 2 || (i-2)%aheadBatch != 0 {
		return
	}
	n := len(q.items)
	tracks := make([]source.Track, 0, min(aheadBatch, n))
	for k := range min(aheadBatch, n) {
		at := j + k*step
		if q.repeat == RepeatAll && step > 0 {
			at %= n
		}
		if at < 0 || at >= n {
			break
		}
		tracks = append(tracks, q.items[at].Track)
	}
	q.ahead(tracks)
}

func (q *Queue) passed(j int, reachable bool) bool {
	it := q.items[j]
	return q.cantPlay(it) || reachable && q.held != nil && q.held(it)
}

// cantPlay says that it doesn't come up by itself.
func (q *Queue) cantPlay(it Item) bool {
	return q.skip != nil && q.skip(it) || q.blocked != nil && q.blocked(it)
}

// PassesOver says whether Peek skips the item with uid on its way from the
// current one.
func (q *Queue) PassesOver(uid uint64) bool {
	if q.cur < 0 || q.skip == nil && q.blocked == nil && len(q.failed) == 0 {
		return false
	}
	to := q.upcoming()
	for i := 1; i <= len(q.items); i++ {
		j := q.cur + i
		if j >= len(q.items) {
			if q.repeat != RepeatAll {
				return false
			}
			j %= len(q.items)
		}
		if j == to {
			return false
		}
		if q.items[j].UID == uid {
			// A held one stays to come.
			return q.failed[uid] || q.cantPlay(q.items[j])
		}
	}
	return false
}

// PassHeld moves past a current item that is held to one within reach; false
// when there is none after it. The current item stays to come.
func (q *Queue) PassHeld() bool {
	j := q.find(true)
	if j < 0 || j == q.cur {
		return false
	}
	q.moveOn(j, true)
	return true
}

// moveOn selects item j as the one playing now. Held items on the way to it are
// not left behind: j moves to right before the first of them. unplayed says
// that the current one is such an item too. It reports a move.
func (q *Queue) moveOn(j int, unplayed bool) bool {
	k := q.firstPassed(j, unplayed)
	if j == q.cur {
		q.stoodIn = q.items[j].UID // it repeats in place of all others
	}
	if k < 0 {
		q.setCur(j)
		return false
	}
	if k == q.cur && q.items[k].UID == q.cameNext {
		q.items[k].Next = true
	}
	it := q.items[j]
	q.items = slices.Delete(q.items, j, j+1)
	if j < k {
		k--
	}
	q.items = slices.Insert(q.items, k, it)
	q.stoodIn = it.UID
	q.setCur(k)
	return true
}

// firstPassed is the first item on the way to j that may still play, or -1. It
// doesn't ask held: a hold can end between lining an item up and its start.
func (q *Queue) firstPassed(j int, unplayed bool) int {
	if q.held == nil || q.cur < 0 || j < q.cur && q.repeat != RepeatAll {
		return -1
	}
	n := len(q.items)
	first := 1
	if unplayed {
		first = 0
	}
	for i := first; i < (j-q.cur+n)%n; i++ {
		k := (q.cur + i) % n
		if !q.failed[q.items[k].UID] && !q.cantPlay(q.items[k]) {
			return k
		}
	}
	return -1
}

// heldBack is the held item that would play next were it not held.
func (q *Queue) heldBack() (Item, bool) {
	j := q.find(false)
	if j < 0 || q.held == nil || !q.held(q.items[j]) {
		return Item{}, false
	}
	return q.items[j], true
}

// Back moves to the closest earlier item that can play; false when there
// is none.
func (q *Queue) Back() bool {
	q.version++
	for _, reachable := range []bool{true, false} {
		for j := q.cur - 1; j >= 0; j-- {
			q.tellAhead(q.cur-j, j, -1)
			if !q.passed(j, reachable) {
				q.cur = j
				return true
			}
		}
	}
	return false
}

// Advance moves to the item Peek returns; false at the end of the queue.
func (q *Queue) Advance() bool {
	j := q.after()
	if j < 0 {
		return false
	}
	q.moveOn(j, false)
	return true
}

// advanceTo is Advance to the item with uid, which the backend went on to by
// itself. It reports a change of order.
func (q *Queue) advanceTo(uid uint64) bool {
	j := slices.IndexFunc(q.items, func(it Item) bool { return it.UID == uid })
	return j >= 0 && q.moveOn(j, false)
}

// Mark sets the favorite and/or rating of every entry of ref; false when the
// queue doesn't hold it or nothing changed.
func (q *Queue) Mark(ref source.Ref, favorite *bool, rating *int) bool {
	changed := false
	for i := range q.items {
		t := &q.items[i].Track
		if t.Library != ref.Library || t.ID != ref.ID {
			continue
		}
		if favorite != nil && t.Favorite != *favorite {
			t.Favorite, changed = *favorite, true
		}
		if rating != nil && t.Rating != *rating {
			t.Rating, changed = *rating, true
		}
	}
	return changed
}

func (q *Queue) Index() int { return q.cur }

// Has says whether the entry with this UID is still in the queue.
func (q *Queue) Has(uid uint64) bool {
	return slices.ContainsFunc(q.items, func(it Item) bool { return it.UID == uid })
}

func (q *Queue) Len() int { return len(q.items) }

func (q *Queue) Items() []Item { return append([]Item{}, q.items...) }

func (q *Queue) Origin() Origin { return q.origin }

func (q *Queue) Shuffle() bool { return q.shuffle }

func (q *Queue) Repeat() string { return q.repeat }

func (q *Queue) SetRepeat(mode string) error {
	q.version++
	switch mode {
	case RepeatOff, RepeatAll, RepeatOne:
		q.repeat = mode
		return nil
	}
	return fmt.Errorf("repeat mode %q is not off, all or one", mode)
}

// SetShuffle reorders the queue. The current item stays current; turning
// shuffle off restores the order the queue had before, edits included.
func (q *Queue) SetShuffle(on bool) {
	q.version++
	if q.orig != nil {
		q.unshuffle()
	}
	q.shuffle = on
	if on {
		q.reshuffle(q.origin.Albums)
	}
}

func (q *Queue) unshuffle() {
	run := q.takeNext()
	byUID := make(map[uint64]Item, len(q.items))
	for _, it := range q.items {
		byUID[it.UID] = it
	}
	curUID := q.currentUID()
	items := make([]Item, 0, len(q.items))
	for _, uid := range q.orig {
		if it, ok := byUID[uid]; ok {
			items = append(items, it)
		}
	}
	q.items = items
	q.orig = nil
	q.selectUID(curUID)
	q.putNext(run)
}

// reshuffle shuffles everything but keeps the current item first, or its album
// with byAlbum, and the Play next items right after it.
func (q *Queue) reshuffle(byAlbum bool) {
	q.orig = make([]uint64, len(q.items))
	for i, it := range q.items {
		q.orig[i] = it.UID
	}
	curUID := q.currentUID()
	run := q.takeNext()
	defer func() { q.putNext(run) }()
	if byAlbum {
		q.shuffleAlbums(curUID)
		return
	}
	rand.Shuffle(len(q.items), func(i, j int) { q.items[i], q.items[j] = q.items[j], q.items[i] })
	if len(q.items) == 0 {
		return
	}
	q.cur = 0
	if curUID == 0 {
		return
	}
	if i := slices.IndexFunc(q.items, func(it Item) bool { return it.UID == curUID }); i >= 0 {
		q.items[0], q.items[i] = q.items[i], q.items[0]
	}
}

// albumKey names the album an item shuffles with: untagged tracks share a
// made-up album, which is no reason to keep them together, so each is its own.
func albumKey(it Item) string {
	if it.Track.AlbumID == "" || it.Track.Album == source.UnknownAlbum {
		return fmt.Sprint(it.UID)
	}
	return it.Track.Library + "\x00" + it.Track.AlbumID
}

func trackOrder(a, b Item) int {
	return cmp.Or(cmp.Compare(a.Track.DiscNo, b.Track.DiscNo), cmp.Compare(a.Track.TrackNo, b.Track.TrackNo))
}

// growAlbums puts tracks of a shuffled list of albums in place: one whose
// album is in the queue joins it at its track's place, an album not yet
// there lands whole between two albums within items[first:end], at random.
func (q *Queue) growAlbums(fresh []Item, first, end int) {
	var order []string
	groups := map[string][]Item{}
	for _, it := range fresh {
		k := albumKey(it)
		if groups[k] == nil {
			order = append(order, k)
		}
		groups[k] = append(groups[k], it)
	}
	// insertRun says where it put the run: never into the Play next items.
	insertRun := func(at int, run []Item) int {
		if at > q.cur {
			at = max(at, first)
		}
		q.items = insertAt(q.items, at, run...)
		if at <= q.cur {
			q.cur += len(run)
			first += len(run)
		}
		if at <= end {
			end += len(run)
		}
		return at
	}
	for _, k := range order {
		run := groups[k]
		slices.SortStableFunc(run, trackOrder)
		var members []int
		for i, it := range q.items {
			if albumKey(it) == k && !it.Added && !it.Next {
				members = append(members, i)
			}
		}
		if len(members) == 0 {
			var bounds []int
			for p := first; p <= min(end, len(q.items)); p++ {
				if p == 0 || p == len(q.items) || albumKey(q.items[p-1]) != albumKey(q.items[p]) {
					bounds = append(bounds, p)
				}
			}
			at := end
			if len(bounds) > 0 {
				at = bounds[rand.IntN(len(bounds))]
			}
			insertRun(at, run)
			continue
		}
		for _, it := range run {
			at := members[len(members)-1] + 1
			for _, i := range members {
				if trackOrder(it, q.items[i]) < 0 {
					at = i
					break
				}
			}
			at = insertRun(at, []Item{it})
			for j := range members {
				if members[j] >= at {
					members[j]++
				}
			}
			members = append(members, at)
			slices.Sort(members)
		}
	}
}

// shuffleAlbums orders whole albums randomly, the current item's album
// first, with the current item staying current where it is in its album.
func (q *Queue) shuffleAlbums(curUID uint64) {
	at := map[string]int{}
	var albums [][]Item
	for _, it := range q.items {
		key := albumKey(it)
		i, ok := at[key]
		if !ok {
			i = len(albums)
			at[key] = i
			albums = append(albums, nil)
		}
		albums[i] = append(albums[i], it)
	}
	rand.Shuffle(len(albums), func(i, j int) { albums[i], albums[j] = albums[j], albums[i] })
	q.items = q.items[:0]
	for _, album := range albums {
		slices.SortStableFunc(album, trackOrder)
		if slices.ContainsFunc(album, func(it Item) bool { return it.UID == curUID }) {
			q.items = append(album, q.items...)
		} else {
			q.items = append(q.items, album...)
		}
	}
	q.cur = min(0, len(q.items)-1)
	if curUID != 0 {
		q.selectUID(curUID)
	}
}

// QueueState is the queue as it is saved and restored.
type QueueState struct {
	Items   []Item    `json:"items"`
	Index   int       `json:"index"`
	Origin  Origin    `json:"origin"`
	Shuffle shuffleOn `json:"shuffle"`
	Repeat  string    `json:"repeat"`
	Orig    []uint64  `json:"unshuffled,omitempty"`
}

// shuffleOn reads a saved shuffle: a bool, or the mode of state version 1,
// where "tracks" and "albums" were the two ways of on.
type shuffleOn bool

func (s *shuffleOn) UnmarshalJSON(b []byte) error {
	var mode string
	if json.Unmarshal(b, &mode) == nil {
		*s = shuffleOn(mode != "" && mode != "off")
		return nil
	}
	return json.Unmarshal(b, (*bool)(s))
}

func (q *Queue) State() QueueState {
	return QueueState{Items: q.Items(), Index: q.cur, Origin: q.origin, Shuffle: shuffleOn(q.shuffle), Repeat: q.repeat,
		Orig: append([]uint64(nil), q.orig...)}
}

// Restore loads a saved queue. Bad modes and indexes fall back to defaults.
func (q *Queue) Restore(s QueueState) {
	q.version++
	q.items = append([]Item{}, s.Items...)
	q.nextUID = 0
	for _, it := range q.items {
		q.nextUID = max(q.nextUID, it.UID)
	}
	q.cur = -1
	if s.Index >= 0 && s.Index < len(q.items) {
		q.cur = s.Index
	}
	q.origin = s.Origin
	q.shuffle, q.repeat, q.orig = bool(s.Shuffle), RepeatOff, nil
	_ = q.SetRepeat(s.Repeat)
	if !q.shuffle {
		return
	}
	if len(s.Orig) == len(q.items) {
		q.orig = append([]uint64{}, s.Orig...)
		return
	}
	q.orig = make([]uint64, len(q.items))
	for i, it := range q.items {
		q.orig[i] = it.UID
	}
}
