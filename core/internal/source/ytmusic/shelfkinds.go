package ytmusic

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

// A shelf's title is translated and may name a changing subject, so its kind
// is read from the English title. Other languages learn it from the same feed
// asked for in English.

const (
	kindArtist = "artist"

	maxShelfKinds = 300
	// referenceWait is how long a finished feed waits for the English one.
	referenceWait    = 2 * time.Second
	referenceTimeout = 30 * time.Second
	// A feed changes within minutes, so a title the English one lacked is
	// asked for again, and a failed read backs off only briefly.
	unmatchedRetry = 30 * time.Minute
	failureRetry   = 5 * time.Minute
	// maxDailyReferenceReads bounds what changing subjects can cause.
	maxDailyReferenceReads = 8
)

type kindPattern struct {
	kind string
	re   *regexp.Regexp
}

var kindPatterns = []kindPattern{
	{"because", regexp.MustCompile(`(?i)^because you (listened|like|liked)\b`)},
	{"similar", regexp.MustCompile(`(?i)^similar to\b`)},
	{"more-from", regexp.MustCompile(`(?i)^more from\b`)},
}

// knownKinds are the titles the service repeats, which stay themselves even
// when the title links a channel. The UI knows these values.
var knownKinds = map[string]bool{
	"quick-picks": true, "listen-again": true, "keep-listening": true, "song-mixes": true,
	"your-daily-discover": true, "trending-songs-for-you": true, "albums-for-you": true,
	"forgotten-favorites": true, "long-listens": true, "covers-and-remixes": true,
	"from-the-community": true, "recaps": true, "today-s-biggest-hits": true, "throwback": true,
	"listen-together": true, "music-videos-for-you": true, "live-performances": true,
}

// shelfMeta is what a shelf's kind depends on besides its title and strapline.
type shelfMeta struct {
	browseID string
	// artist says the title links an artist's channel.
	artist bool
	// items are the ids the shelf lists, the same in every language.
	items []string
}

type homeFeed struct {
	shelves []source.Shelf
	metas   []shelfMeta
}

func serviceKind(browseID string) string {
	if strings.HasPrefix(browseID, "FEmusic_") && len(browseID) <= 128 {
		return browseID
	}
	return ""
}

// englishName is what an English header says about the kind, and whether the
// strapline alone says it.
func englishName(strapline, title string) (name string, byStrapline bool) {
	for _, p := range kindPatterns {
		if p.re.MatchString(strapline) {
			return p.kind, true
		}
	}
	for _, p := range kindPatterns {
		if p.re.MatchString(title) {
			return p.kind, false
		}
	}
	if title == "" {
		return "", false
	}
	slug := shelfSlug(title)
	if slug == "forgotten-favourites" {
		slug = "forgotten-favorites"
	}
	if len(slug) > 128 {
		return "", false
	}
	return slug, false
}

func isPatternKind(name string) bool {
	return slices.ContainsFunc(kindPatterns, func(p kindPattern) bool { return p.kind == name })
}

// kindFor turns the name of a shelf's header into its kind.
func kindFor(name string, m shelfMeta) string {
	if m.artist && !isPatternKind(name) && !knownKinds[name] {
		return kindArtist
	}
	return name
}

// shelfKinds remembers what localized headers mean, by their hash. A discovery
// is built anew for another account or language.
type shelfKinds struct {
	mu sync.Mutex
	// headers is the English name by strapline and title, straplines the
	// pattern a strapline states whatever the title under it.
	headers, straplines map[string]string
	// retryAt is when a title that stayed unmatched may cause a read again,
	// failedUntil when any title may after a failed one.
	retryAt     map[string]time.Time
	failedUntil time.Time
	reads       []time.Time
	reading     bool
	// pending are the headers the read under way may explain.
	pending map[string]bool

	// path is the file this is kept in, "" for none; account and lang say
	// whose it is. loaded is closed once it was read, nil before that began.
	path, account, lang string
	loaded              chan struct{}
	// readOnly leaves a newer version's file alone; unsaved says reads or
	// pauses are not in the file yet.
	readOnly, unsaved bool
}

// hashed keeps the keys short and header texts out of the file.
func hashed(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

func headerKey(sh source.Shelf) string { return hashed(sh.Strapline + "\n" + sh.Title) }

// lookup is what a header means; without that, pending says a read under way
// may tell and unread that none has tried. A shelf without a title has neither.
func (k *shelfKinds) lookup(sh source.Shelf) (name string, ok, pending, unread bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if name, ok = k.straplines[hashed(sh.Strapline)]; ok {
		return name, true, false, false
	}
	key := headerKey(sh)
	if name, ok = k.headers[key]; ok {
		return name, true, false, false
	}
	if sh.Title == "" {
		return "", false, false, false
	}
	// a read that went through pauses what it couldn't match
	_, tried := k.retryAt[key]
	pending = k.pending[key]
	return "", false, pending, !pending && !tried
}

// unknown are the headers of f nothing has explained yet.
func (k *shelfKinds) unknown(f homeFeed) []string {
	var keys []string
	for i, sh := range f.shelves {
		if serviceKind(f.metas[i].browseID) != "" || sh.Title == "" && sh.Strapline == "" {
			continue
		}
		if _, ok, _, _ := k.lookup(sh); !ok {
			keys = append(keys, headerKey(sh))
		}
	}
	return keys
}

// await marks headers as looked at by the read under way.
func (k *shelfKinds) await(keys []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.awaitLocked(keys)
}

func (k *shelfKinds) awaitLocked(keys []string) {
	if k.pending == nil {
		k.pending = map[string]bool{}
	}
	for _, key := range keys {
		k.pending[key] = true
	}
}

// claim starts a read when one of the unknown headers is due and the day has
// one left.
func (k *shelfKinds) claim(unknown []string, now time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	due := slices.ContainsFunc(unknown, func(key string) bool { return !now.Before(k.retryAt[key]) })
	k.reads = slices.DeleteFunc(k.reads, func(at time.Time) bool { return now.Sub(at) >= 24*time.Hour })
	if !due || k.reading || now.Before(k.failedUntil) || len(k.reads) >= maxDailyReferenceReads {
		return false
	}
	k.reading, k.unsaved, k.reads = true, true, append(k.reads, now)
	k.awaitLocked(unknown)
	return true
}

// release ends a claimed read; unmatched are the headers it couldn't explain.
func (k *shelfKinds) release(unmatched []string, failed bool, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.reading, k.pending = false, nil
	if failed {
		k.failedUntil = now.Add(failureRetry)
		return
	}
	for _, key := range unmatched {
		remember(&k.retryAt, key, now.Add(unmatchedRetry))
	}
}

func remember[T any](m *map[string]T, key string, v T) {
	if *m == nil || len(*m) >= maxShelfKinds {
		*m = map[string]T{}
	}
	(*m)[key] = v
}

// learn matches the shelves of a feed to the English ones: by browse id, then
// by shared items, the position deciding between equals.
func (k *shelfKinds) learn(local homeFeed, english []englishShelf) (taught bool) {
	type pair struct{ l, e, shared, apart int }
	var byID, byItems []pair
	for l, m := range local.metas {
		ids := map[string]bool{}
		for _, id := range m.items {
			ids[id] = true
		}
		for e, ref := range english {
			p := pair{l: l, e: e, apart: max(l-e, e-l)}
			if m.browseID != "" && m.browseID == ref.browseID {
				byID = append(byID, p)
				continue
			}
			for _, id := range ref.items {
				if ids[id] {
					p.shared++
				}
			}
			// One song in common happens between any two shelves.
			smaller := min(len(m.items), len(ref.items))
			if p.shared > 0 && p.shared >= min(2, smaller) && p.shared*3 >= smaller {
				byItems = append(byItems, p)
			}
		}
	}
	best := func(a, b pair) int { return cmp.Or(cmp.Compare(b.shared, a.shared), cmp.Compare(a.apart, b.apart)) }
	slices.SortStableFunc(byID, best)
	slices.SortStableFunc(byItems, best)
	matched, taken := map[int]bool{}, map[int]bool{}
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, p := range append(byID, byItems...) {
		if matched[p.l] || taken[p.e] {
			continue
		}
		matched[p.l], taken[p.e] = true, true
		name, byStrapline := englishName(english[p.e].strapline, english[p.e].title)
		sh, m := local.shelves[p.l], local.metas[p.l]
		// a service page's browse id is its kind already
		if name == "" || serviceKind(m.browseID) != "" {
			continue
		}
		key, kind := headerKey(sh), kindFor(name, m)
		if k.headers[key] != kind {
			remember(&k.headers, key, kind)
			taught = true
		}
		if key := hashed(sh.Strapline); byStrapline && sh.Strapline != "" && k.straplines[key] != name {
			remember(&k.straplines, key, name)
			taught = true
		}
	}
	return taught
}

// withKinds is a copy of the shelves with their kinds, as far as they are
// known. live marks the pending ones, for an answer that isn't kept.
func (d *discovery) withKinds(f homeFeed, live bool) []source.Shelf {
	out := slices.Clone(f.shelves)
	english := d.c.English()
	for i, sh := range out {
		m := f.metas[i]
		if kind := serviceKind(m.browseID); kind != "" {
			out[i].Kind = kind
			continue
		}
		var name string
		if english {
			name, _ = englishName(sh.Strapline, sh.Title)
		} else {
			var pending, unread bool
			name, _, pending, unread = d.kinds.lookup(sh)
			out[i].KindPending, out[i].KindUnknown = live && pending, live && unread
		}
		if name != "" {
			out[i].Kind = kindFor(name, m)
		}
	}
	return out
}

type englishShelf struct {
	title, strapline, browseID string
	items                      []string
}

// englishHome reads the account's home feed in English: the same browses as
// the feed itself.
func (d *discovery) englishHome(ctx context.Context) ([]englishShelf, error) {
	n, err := d.c.BrowseEnglish(ctx, homeBrowse, "")
	if err != nil {
		return nil, err
	}
	var out []englishShelf
	add := func(contents innertube.Node) {
		for _, sec := range readSections(contents) {
			sh := englishShelf{title: sec.title, strapline: sec.strapline, browseID: sec.browseID}
			for _, item := range sec.items {
				if it, ok := parseShelfItem(item); ok {
					sh.items = append(sh.items, itemID(it))
				}
			}
			out = append(out, sh)
		}
	}
	add(n.First("sectionListRenderer").Get("contents"))
	ctx = innertube.AsVisitor(ctx, n)
	for range homePages {
		token := n.First("nextContinuationData").Get("continuation").Str()
		if token == "" {
			break
		}
		if n, err = d.c.ContinueEnglish(ctx, token); err != nil {
			log.Warnf("youtube music: couldn't read all of the English home feed: %v", err)
			break
		}
		add(n.First("sectionListContinuation").Get("contents"))
	}
	return out, nil
}

// referenceRead is the English feed being read alongside a localized one.
type referenceRead struct {
	d    *discovery
	feed chan homeFeed
	done chan struct{}
	stop context.CancelFunc
}

// need starts the read when f has a header nobody has explained yet.
func (r *referenceRead) need(ctx context.Context, f homeFeed) {
	d := r.d
	// before the file is read, neither the names nor the day's count are known
	if r.feed != nil || d.c.English() || !d.kinds.ready() || !d.kinds.claim(d.kinds.unknown(f), d.now()) {
		return
	}
	// behind everything else, so the feed itself isn't held up
	ctx, detach := d.work.Detach(source.WithPriority(ctx, source.PriorityPrefetch))
	ctx, cancel := context.WithTimeout(ctx, referenceTimeout)
	stop := func() { cancel(); detach() }
	feed, done := make(chan homeFeed, 1), make(chan struct{})
	if !d.work.Go(func() { d.readReference(ctx, stop, feed, done) }) {
		d.kinds.release(nil, false, d.now())
		stop()
		return
	}
	r.feed, r.done, r.stop = feed, done, stop
}

func (d *discovery) readReference(ctx context.Context, stop context.CancelFunc, feed <-chan homeFeed, done chan<- struct{}) {
	// the answer doesn't wait for the disk
	finished := sync.OnceFunc(func() { close(done) })
	defer finished()
	defer stop()
	english, err := d.englishHome(ctx)
	local, ok := <-feed
	var unmatched []string
	taught := false
	if ok && err == nil {
		taught = d.kinds.learn(local, english)
		unmatched = d.kinds.unknown(local)
	}
	if ok && err != nil {
		log.Warnf("youtube music: couldn't read the English home feed: %v", err)
	}
	d.kinds.release(unmatched, ok && err != nil, d.now())
	finished()
	if taught {
		d.kinds.save()
	}
}

// finish hands over the whole feed and gives the read a moment to end; a
// later one is used by the next answer.
func (r *referenceRead) finish(ctx context.Context, f homeFeed) {
	if r.feed == nil {
		return
	}
	r.d.kinds.await(r.d.kinds.unknown(f))
	r.feed <- f
	timer := time.NewTimer(r.d.refGrace)
	defer timer.Stop()
	select {
	case <-r.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	r.feed = nil
}

// abort ends a read whose feed never came.
func (r *referenceRead) abort() {
	if r.feed != nil {
		r.stop()
		close(r.feed)
	}
}
