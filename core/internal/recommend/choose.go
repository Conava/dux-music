package recommend

import (
	"cmp"
	"math"
	"math/rand/v2"
	"slices"
)

// candidate is an item that could stand on a shelf.
type candidate struct {
	item    Item
	artists []string
	// weight is the chance of an ordinary place against the others'.
	weight float64
	// relevance is set for an artist the listener hardly knows, who may also
	// take a place kept for something untried.
	relevance float64
}

// shelfPlan is how a shelf is filled.
type shelfPlan struct {
	id string
	// size and least are the most and fewest items; with fewer it doesn't show.
	size, least int
	tryOuts     int
	perArtist   int
	// ordered takes the candidates as they come instead of drawing.
	ordered bool
	// fixed shelves stand longer than a day, so artists don't rest on them.
	fixed bool
	// paged shelves have a page of their own besides Home.
	paged bool
}

// board is Home while it is filled: what all shelves together may hold.
type board struct {
	m *Model
	r *rand.Rand
	// barred artists and blocked items aren't suggested at all.
	barred  func(artist string) bool
	blocked func(Item) bool
	// resting says an artist stood on the shelf long enough for now.
	resting func(shelf, artist string) bool
	artists map[string]int
	items   map[itemKey]bool
	seeds   map[itemKey]bool
	// host says an artist may stand on the shelf being filled whatever they
	// hold elsewhere; nil is nobody.
	host func(artist string) bool
	// stale are the items of the shelf being filled that take a place only
	// after all others.
	stale map[itemKey]bool
}

func newBoard(m *Model, r *rand.Rand, barred func(string) bool, resting func(shelf, artist string) bool) *board {
	return &board{m: m, r: r, barred: barred, resting: resting, artists: map[string]int{}, items: map[itemKey]bool{}, seeds: map[itemKey]bool{}}
}

func (b *board) allowed(p shelfPlan, c candidate, on map[string]int, perArtist int) bool {
	k := c.item.key()
	if b.items[k] || b.seeds[k] || b.m.rejected[k] || b.blocked != nil && b.blocked(c.item) {
		return false
	}
	for _, a := range c.artists {
		if b.barred(a) || on[a] >= perArtist || !p.fixed && b.resting(p.id, a) {
			return false
		}
		if b.artists[a] >= homePerArtist && (b.host == nil || !b.host(a)) {
			return false
		}
	}
	return true
}

func (b *board) put(it Item, artists []string, on map[string]int) {
	b.items[it.key()] = true
	for _, a := range artists {
		b.artists[a]++
		on[a]++
	}
}

// fill adds to the items a shelf has kept from earlier in the day. No limit
// but the one per shelf gives way when candidates run out.
func (b *board) fill(p shelfPlan, kept []Item, candidates []candidate) []Item {
	out := slices.Clone(kept)
	on := map[string]int{}
	tried := 0
	for _, it := range kept {
		for _, a := range b.m.artistsOf(it) {
			on[a]++
		}
		if it.Policy == policyTryOut {
			tried++
		}
	}
	order := slices.Clone(candidates)
	if !p.ordered {
		order = b.draw(candidates)
	}
	untried := b.tryOuts(candidates)
	b.staleLast(order)
	b.staleLast(untried)
	take := func(from []candidate, n, perArtist, policy int) (taken []Item) {
		for _, c := range from {
			if len(taken) >= n {
				break
			}
			if !b.allowed(p, c, on, perArtist) {
				continue
			}
			c.item.Policy = policy
			b.put(c.item, c.artists, on)
			taken = append(taken, c.item)
		}
		return taken
	}
	fresh := take(untried, min(p.tryOuts-tried, p.size-len(out)), 1, policyTryOut)
	places := p.size - len(out) - len(fresh)
	var known []Item
	for limit := 1; limit <= max(p.perArtist, 1) && len(known) < places; limit++ {
		known = append(known, take(order, places-len(known), limit, policyRanked)...)
	}
	return append(out, spread(known, fresh)...)
}

func (b *board) staleLast(candidates []candidate) {
	if len(b.stale) == 0 {
		return
	}
	rank := func(c candidate) int {
		if b.stale[c.item.key()] {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(candidates, func(x, y candidate) int { return cmp.Compare(rank(x), rank(y)) })
}

// spread puts the items of b evenly between those of a.
func spread(a, b []Item) []Item {
	total, n := len(a)+len(b), len(b)
	out := make([]Item, 0, total)
	for i := range total {
		if (i+1)*n/total > i*n/total {
			out, b = append(out, b[0]), b[1:]
		} else {
			out, a = append(out, a[0]), a[1:]
		}
	}
	return out
}

// draw orders the candidates at random, the heavier ones more likely first.
func (b *board) draw(candidates []candidate) []candidate {
	type drawn struct {
		c  candidate
		at float64
	}
	var all []drawn
	for _, c := range candidates {
		if c.weight > 0 {
			all = append(all, drawn{c, math.Log(1-b.r.Float64()) / c.weight})
		}
	}
	slices.SortStableFunc(all, func(x, y drawn) int { return cmp.Compare(y.at, x.at) })
	out := make([]candidate, len(all))
	for i, d := range all {
		out[i] = d.c
	}
	return out
}

// tryOuts orders the artists hardly known by a success rate drawn from what
// little is known of each, so one without data sometimes comes before one that
// was ignored, and one taken up before both.
func (b *board) tryOuts(candidates []candidate) []candidate {
	rates := map[string]float64{}
	type drawn struct {
		c  candidate
		at float64
	}
	var all []drawn
	for _, c := range candidates {
		if c.relevance <= 0 || !b.m.unknown(c.artists) {
			continue
		}
		a := c.artists[0]
		rate, ok := rates[a]
		if !ok {
			taken, exposed := b.m.takenDays[a], b.m.exposedDays[a]
			rate = beta(b.r, priorDays*b.m.rate+taken, priorDays*(1-b.m.rate)+max(exposed-taken, 0))
			rates[a] = rate
		}
		all = append(all, drawn{c, rate * math.Sqrt(c.relevance) * b.m.fatigue(c.item.key())})
	}
	slices.SortStableFunc(all, func(x, y drawn) int { return cmp.Compare(y.at, x.at) })
	out := make([]candidate, len(all))
	for i, d := range all {
		out[i] = d.c
	}
	return out
}

func beta(r *rand.Rand, a, b float64) float64 {
	x, y := gamma(r, a), gamma(r, b)
	if x+y == 0 {
		return 0
	}
	return x / (x + y)
}

// gamma draws from the gamma distribution of shape a (Marsaglia and Tsang).
func gamma(r *rand.Rand, a float64) float64 {
	if a < 1 {
		return gamma(r, a+1) * math.Pow(1-r.Float64(), 1/a)
	}
	d := a - 1.0/3
	c := 1 / math.Sqrt(9*d)
	for {
		x := r.NormFloat64()
		v := 1 + c*x
		v *= v * v
		if v > 0 && math.Log(1-r.Float64()) < x*x/2+d-d*v+d*math.Log(v) {
			return d * v
		}
	}
}
