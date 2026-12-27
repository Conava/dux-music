package lyrics

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
)

// The answers for a song are fitted to its recording together. How they sit
// against each other is known from the words they share, so only where the
// whole group sits is left to find: the shift, and the stretch of a recording
// that runs at another speed, that lay all their starts on the attacks of the
// vocals and their lines where the vocals are loud. One source alone often fits
// a beat or a bar beside the right place; several that place their words
// independently rarely share the wrong one.
const (
	// fitReach in frames: how far the group can be off, 20 s.
	fitReach = 1000
	// fitStretches steps of fitStretchStep each way are tried, 1.6 %: a source
	// timed against another speed drifts by seconds over a song.
	fitStretches   = 16
	fitStretchStep = 0.001
	// fitPulse in frames is how close to a start an attack counts.
	fitPulse = 3
	// fitEarly in seconds: on vocals with known starts the best whole-frame
	// shift sits 20 to 40 ms before the start, whatever the attack.
	fitEarly = 0.03
	// levelWeight is what the level counts against the attacks.
	levelWeight = 0.5
	// fitMargin is how far the best place must score above every place more
	// than fitApart frames away to be sure, and fitDoubt how much more of it
	// each half that fits elsewhere asks for, up to fitAgainst.
	fitMargin, fitDoubt = 0.6, 0.2
	fitAgainst          = 1.5
	fitApart            = 25
	// A move of less than nearMove seconds is told from the source's own timing
	// by each quarter of the song: nearSure or more in every one makes it sure
	// at nearMargin even with a half against it by up to nearAgainst. Below
	// nearStay in one the source's timing stays, unless the move gains the song
	// nearGain or more.
	nearMove             = 1.0
	nearSure, nearMargin = 1.0, 1.0
	nearAgainst          = 2.5
	nearStay, nearGain   = -0.5, 1.5
	// introSlack in seconds: a part without music at the start explains a
	// recording that is longer than the sources' version by this much more or
	// less than the part lasts.
	introSlack = 3.0
	// introReach in frames: how far from the part's end the shift is looked
	// for. Further off, another beat can win.
	introReach = 25
	// longestReach in frames bounds the search of a longer recording, 2 min.
	longestReach = 6000
	// halfReach in frames: how far each half of the song looks for a place of
	// its own that fits it better, 45 s.
	halfReach = 2250
	// halvesUnknown is fitResult.Against when a half has too few words to tell,
	// and the most Gain can be.
	halvesUnknown = 99.0
	// fitMinStarts: fewer starts fit anywhere.
	fitMinStarts = 30
	// minRelated is how many starts an answer needs to take part at all.
	minRelated = 12

	// What is likely before listening, scored in standard deviations of the
	// match: most sources sit within offSpread seconds of the recording, a
	// share of offStrays are off by anything around offFar. Of those that
	// report the track's length hardly any are. A recording can be off from all
	// its sources, as with a longer intro, so that never costs more than offMost.
	offSpread, offFar        = 0.6, 6.0
	offStrays, offStraysSame = 0.15, 0.04
	offWeight                = 0.6
	offMost, offMostSame     = 2.4, 3.5
	// A stretch none of the sources has costs stretchCost, and
	// stretchCostStep more per step.
	stretchCost, stretchCostStep = 2.5, 0.04
)

// timing moves lyrics onto a recording: seconds at the start of the track and
// seconds per second after it.
type timing struct {
	Shift   float64 `json:"shift"`
	Stretch float64 `json:"stretch"`
}

func (t timing) at(second float64) float64 { return second + t.offAt(second) }

// offAt is how many seconds t moves what sits at second.
func (t timing) offAt(second float64) float64 { return t.Shift + t.Stretch*second }

// fitResult is what an answer's timing needs to land on the recording, and how
// clearly that beats every other place. The zero value wasn't measured.
type fitResult struct {
	timing
	Measured bool    `json:"measured"`
	Margin   float64 `json:"margin"`
	// Against is how much better the half of the song that fits this place
	// worst fits elsewhere on its own, 0 or less when neither does.
	Against float64 `json:"against"`
	// Near says the source has the answer less than nearMove from this place,
	// and Backed how much better this place fits than the source's own in the
	// quarter of the song that asks for it least.
	Near   bool    `json:"near"`
	Backed float64 `json:"backed"`
	// Gain is how much better this place scores than the source's own.
	Gain float64 `json:"gain"`
	// Hinted says a part of the recording without music placed it, not the
	// margin.
	Hinted bool `json:"hinted,omitempty"`
	// Group is the same for answers that were measured together.
	Group int `json:"group"`
}

// whole says both halves of the song fit this place best.
func (f fitResult) whole() bool { return f.Measured && (f.Against <= 0 || f.Hinted) }

func (f fitResult) sure() bool {
	if !f.Measured {
		return false
	}
	return f.Hinted || f.Against <= fitAgainst && f.Margin >= fitMargin+fitDoubt*max(0, f.Against) ||
		f.Near && f.Backed >= nearSure && f.Margin >= nearMargin && f.Against <= nearAgainst
}

// move is what to do with a sure answer: where the song doesn't ask for the
// move throughout, the source's own timing is as good.
func (f fitResult) move() timing {
	if f.Near && f.Backed < nearStay && f.Gain < nearGain {
		return timing{}
	}
	return f.timing
}

// member is one timing of a group; from maps the group's clock to its own.
type member struct {
	starts []float64
	lines  []span
	from   timing
	// length is the track's in seconds as the source has it, 0 when unknown.
	length float64
}

// span is when a line is sung, in seconds.
type span struct{ from, to float64 }

// fitTogether fits the answers to a recording, one result per
// answer. Answers that share too few words with the others are fitted apart.
// intro is where a part of the recording without music at its start ends, 0
// when none is known. It is nil when ctx ends first.
func fitTogether(ctx context.Context, answers []*duxlyrics.Result, rec heard, intro float64) []fitResult {
	out := make([]fitResult, len(answers))
	// Sources that copy each other count once.
	var starts [][]float64
	var words [][]sungWord
	var lines [][]span
	var lengths []float64
	copyOf := make([]int, len(answers))
	for i, r := range answers {
		copyOf[i] = -1
		s := startsOf(r)
		if len(s) < minRelated {
			continue
		}
		copyOf[i] = slices.IndexFunc(starts, func(o []float64) bool { return sameStarts(s, o) })
		if copyOf[i] < 0 {
			copyOf[i] = len(starts)
			starts, words, lines = append(starts, s), append(words, sungWords(r)), append(lines, sungLines(r))
			lengths = append(lengths, float64(r.DurationMS)/1000)
		}
	}
	for n, g := range groups(words) {
		var members []member
		count := 0
		for _, j := range g.members {
			members = append(members, member{starts[j], lines[j], g.from[j], lengths[j]})
			count += len(starts[j])
		}
		if count < fitMinStarts {
			continue
		}
		found, gain := fitGroup(ctx, members, rec, fitReach)
		if (!found.sure() || !found.whole()) && ctx.Err() == nil {
			timed := 0 // answers of the group, copies too, that report a length
			for i, j := range copyOf {
				if answers[i].DurationMS > 0 && slices.Contains(g.members, j) {
					timed++
				}
			}
			if longer, ok := fitLonger(ctx, members, rec, intro, timed); ok {
				found = longer
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		found.Group = n
		for i, j := range copyOf {
			if at := slices.Index(g.members, j); at >= 0 {
				out[i] = found
				from := members[at].from
				out[i].timing = found.after(from.inverse())
				middle := float64(len(rec.attacks)) * fitHop / FitRate / 2
				if out[i].Near = math.Abs(found.offAt(middle)-from.offAt(middle)) < nearMove; out[i].Near {
					out[i].Backed = backing(members, rec.attacks, found.timing, from)
					out[i].Gain = gain(from.offAt(middle))
				}
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return out
}

// fitLonger places a group on a recording that is longer than the version its
// answers were timed for, so the shift can be further than usual.
func fitLonger(ctx context.Context, members []member, rec heard, intro float64, timed int) (fitResult, bool) {
	const seconds = float64(fitHop) / FitRate
	var by []float64
	for _, m := range members {
		if m.length > 0 {
			by = append(by, float64(len(rec.attacks))*seconds-m.length)
		}
	}
	if len(by) == 0 {
		return fitResult{}, false
	}
	longer := median(by)
	if longer <= maxLengthGap {
		return fitResult{}, false
	}
	if reach := min(longestReach, int((longer+introSlack)/seconds)); reach > fitReach {
		if found, _ := fitGroup(ctx, members, rec, reach); found.sure() && found.whole() {
			return found, true
		}
	}
	// one source alone could report the length of something else
	if intro <= 0 || math.Abs(longer-intro) > introSlack || timed < 2 {
		return fitResult{}, false
	}
	return fitIntro(members, rec, intro), true
}

// fitIntro places a group where the part without music ends. Its answers
// share the recording's length up to that part, which says more than the
// vocals can under loud drums: those only pick the frame close by.
func fitIntro(members []member, rec heard, intro float64) fitResult {
	const seconds = float64(fitHop) / FitRate
	middle := float64(len(rec.attacks)) * seconds / 2
	offs := make([]float64, len(members))
	for i, m := range members {
		offs[i] = m.from.offAt(middle)
	}
	place := timing{Shift: median(offs) + intro}
	scores := matchAttacks(members, rec.attacks, place, 0, math.Inf(1), introReach)
	best := introReach
	for i, v := range scores {
		if v > scores[best] {
			best = i
		}
	}
	place.Shift += float64(best-introReach)*seconds + fitEarly
	return fitResult{timing: place, Measured: true, Hinted: true}
}

func startsOf(r *duxlyrics.Result) []float64 {
	if tier(answer{res: r}) == 2 {
		return wordStarts(r)
	}
	return lineStarts(r)
}

func sameStarts(a, b []float64) bool {
	const slack = 0.05
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i]-b[i]) > slack {
			return false
		}
	}
	return true
}

// after is t applied to what first gives.
func (t timing) after(first timing) timing {
	return timing{
		Shift:   first.Shift + t.Shift + t.Stretch*first.Shift,
		Stretch: (1+first.Stretch)*(1+t.Stretch) - 1,
	}
}

func (t timing) inverse() timing {
	return timing{Shift: -t.Shift / (1 + t.Stretch), Stretch: 1/(1+t.Stretch) - 1}
}

// fitGroup finds where a group sits on the recording, on the group's clock,
// and by how much that beats every other place. The function it returns tells
// how much better it scores than the group shifted by the given seconds. It
// looks reach frames to each side and
// stops short when ctx ends, and what it returns then means nothing.
func fitGroup(ctx context.Context, members []member, rec heard, reach int) (fitResult, func(shift float64) float64) {
	const seconds = float64(fitHop) / FitRate
	middle := float64(len(rec.attacks)) * seconds / 2
	// Where the group is likely to sit, and where the search goes from, is up
	// to the members that don't say they are for a track of another length.
	var near, others []late
	for _, m := range members {
		apart := math.Abs(m.length - 2*middle)
		l := late{m.from.offAt(middle), m.length > 0 && apart <= sameLength}
		if m.length > 0 && apart > maxLengthGap {
			others = append(others, l)
		} else {
			near = append(near, l)
		}
	}
	if len(near) == 0 {
		near = others
	}
	shifts := make([]float64, len(near))
	for i, l := range near {
		shifts[i] = l.by
	}
	around := median(shifts)
	likely := likelyShifts(near, around, reach)
	for i, v := range matchLevel(members, rec.level, timing{Shift: around}, 0, math.Inf(1), reach) {
		likely[i] += levelWeight * v
	}
	matches := make([][]float64, 0, 2*fitStretches+1)
	for s := -fitStretches; s <= fitStretches; s++ {
		if ctx.Err() != nil {
			return fitResult{}, nil
		}
		by := stretchedBy(float64(s)*fitStretchStep, middle, around)
		matches = append(matches, matchAttacks(members, rec.attacks, by, 0, math.Inf(1), reach))
	}
	centre, spread := spreadOf(matches[fitStretches])
	best, bestAt, stretch := math.Inf(-1), 0, 0.0
	tops := make([]float64, 2*reach+1) // the best score at each shift
	for i := range tops {
		tops[i] = math.Inf(-1)
	}
	for s, row := range matches {
		by := float64(s-fitStretches) * fitStretchStep
		cost := stretchPenalty(members, by)
		for i, v := range row {
			score := (v-centre)/spread + likely[i] - cost
			tops[i] = max(tops[i], score)
			if score > best {
				best, bestAt, stretch = score, i, by
			}
		}
	}
	place := stretchedBy(stretch, middle, around)
	place.Shift += float64(bestAt-reach) * seconds
	out := fitResult{timing: place, Measured: true, Margin: best - bestAway(tops, bestAt), Against: halvesAgainst(members, rec, place)}
	out.Shift += fitEarly
	const slack = 8 // frames
	return out, func(shift float64) float64 {
		at := int(math.Round((shift-around-fitEarly)/seconds)) + reach
		own := math.Inf(-1)
		for i := max(0, at-slack); i <= min(len(tops)-1, at+slack); i++ {
			own = max(own, tops[i])
		}
		return min(best-own, halvesUnknown)
	}
}

// late is how late a member is on the group's clock, and whether it reports the
// track's length.
type late struct {
	by   float64
	same bool
}

// stretchedBy moves the middle by shift and stretches around it.
func stretchedBy(stretch, middle, shift float64) timing {
	return timing{shift - stretch*middle, stretch}
}

// bestAway is the best score more than fitApart frames from at.
func bestAway(scores []float64, at int) float64 {
	best := math.Inf(-1)
	for i, v := range scores {
		if i < at-fitApart || i > at+fitApart {
			best = max(best, v)
		}
	}
	return best
}

// halvesAgainst lets each half of the words look for a place on its own.
// Lyrics of another cut fit up to where a verse is missing and not after it.
func halvesAgainst(members []member, rec heard, place timing) float64 {
	const seconds = float64(fitHop) / FitRate
	length := float64(len(rec.attacks)) * seconds
	var sung []float64
	for _, m := range members {
		to := place.after(m.from.inverse())
		for _, start := range m.starts {
			if at := to.at(start); at >= 0 && at < length {
				sung = append(sung, at)
			}
		}
	}
	if len(sung) < fitMinStarts {
		return halvesUnknown
	}
	worst := math.Inf(-1)
	half := median(sung)
	for _, part := range []span{{0, half}, {half, length}} {
		scores := matchAttacks(members, rec.attacks, place, part.from, part.to, halfReach)
		centre, spread := spreadOf(scores)
		level := matchLevel(members, rec.level, place, part.from, part.to, halfReach)
		here := math.Inf(-1)
		for i := range scores {
			scores[i] = (scores[i]-centre)/spread + levelWeight*level[i]
			if i >= halfReach-fitPulse && i <= halfReach+fitPulse {
				here = max(here, scores[i])
			}
		}
		worst = max(worst, bestAway(scores, halfReach)-here)
	}
	return worst
}

// backing is how much better place fits than own, both on the group's clock, in
// the quarter of the words where that is least, in standard deviations.
func backing(members []member, attacks []float64, place, own timing) float64 {
	const (
		seconds   = float64(fitHop) / FitRate
		wide, few = 60, 5 // steps of few frames to each side the deviation is taken over
	)
	type start struct{ at, own, weight float64 }
	var starts []start
	for _, m := range members {
		weight := 1 / math.Sqrt(float64(len(m.starts)))
		back := m.from.inverse()
		for _, s := range m.starts {
			at := back.at(s)
			starts = append(starts, start{place.at(at) - fitEarly, own.at(at) - fitEarly, weight})
		}
	}
	slices.SortFunc(starts, func(a, b start) int { return cmp.Compare(a.at, b.at) })
	hit := func(second float64, frames int) float64 {
		sum := 0.0
		first := int(math.Floor(second/seconds)) + frames
		for i := max(0, first); i < min(len(attacks), first+fitPulse); i++ {
			sum += attacks[i]
		}
		return sum
	}
	least := math.Inf(1)
	for q := range 4 {
		part := starts[q*len(starts)/4 : (q+1)*len(starts)/4]
		around := make([]float64, 0, 2*wide+1)
		for s := -wide; s <= wide; s++ {
			sum := 0.0
			for _, p := range part {
				sum += p.weight * hit(p.at, s*few)
			}
			around = append(around, sum)
		}
		best := func(slack int, of func(start) float64) float64 {
			most := math.Inf(-1)
			for s := -slack; s <= slack; s++ {
				sum := 0.0
				for _, p := range part {
					sum += p.weight * hit(of(p), s)
				}
				most = max(most, sum)
			}
			return most
		}
		_, spread := spreadOf(around)
		here := best(1, func(p start) float64 { return p.at })
		there := best(2, func(p start) float64 { return p.own })
		least = min(least, (here-there)/spread)
	}
	return least
}

// matchAttacks is how well the members' starts, laid on the recording by place,
// meet the attacks at each shift from there. Only starts that place puts
// between from and to count, and each member the same, however many words it has.
func matchAttacks(members []member, attacks []float64, place timing, from, to float64, reach int) []float64 {
	const seconds = float64(fitHop) / FitRate
	weights := make([]float64, len(attacks))
	var frames []int
	for _, m := range members {
		lay := place.after(m.from.inverse())
		weight := 1 / math.Sqrt(float64(len(m.starts)))
		next := 0 // starts can share frames, which count once
		for _, start := range m.starts {
			at := lay.at(start)
			if at < from || at >= to {
				continue
			}
			frame := int(math.Floor(at / seconds))
			for i := max(frame, next, 0); i < min(frame+fitPulse, len(attacks)); i++ {
				if weights[i] == 0 {
					frames = append(frames, i)
				}
				weights[i] += weight
				next = i + 1
			}
		}
	}
	out := make([]float64, 2*reach+1)
	for _, f := range frames {
		weight := weights[f]
		for s := max(0, reach-f); s < min(len(out), len(attacks)-f+reach); s++ {
			out[s] += weight * attacks[f+s-reach]
		}
	}
	return out
}

// matchLevel is the same for the members' lines and the level, in standard
// deviations over all shifts.
func matchLevel(members []member, level []float64, place timing, from, to float64, reach int) []float64 {
	const seconds = float64(fitCoarse*fitHop) / FitRate
	sung := make([]float64, len(level))
	for _, m := range members {
		lay := place.after(m.from.inverse())
		for _, l := range m.lines {
			if at := lay.at(l.from); at < from || at >= to {
				continue
			}
			for i := max(0, int(lay.at(l.from)/seconds)); i < min(len(sung), int(lay.at(l.to)/seconds)); i++ {
				sung[i]++
			}
		}
	}
	average := mean(level)
	coarse := make([]float64, 2*(reach/fitCoarse)+1)
	for s := range coarse {
		by := s - reach/fitCoarse
		for i := max(0, -by); i < min(len(sung), len(level)-by); i++ {
			coarse[s] += sung[i] * (level[i+by] - average)
		}
	}
	centre, spread := spreadOf(coarse)
	out := make([]float64, 2*reach+1)
	for i := range out {
		out[i] = (coarse[min(len(coarse)-1, (i+fitCoarse/2)/fitCoarse)] - centre) / spread
	}
	return out
}

func mean(values []float64) float64 {
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(max(1, len(values)))
}

func spreadOf(values []float64) (centre, spread float64) {
	average := mean(values)
	for _, v := range values {
		spread += (v - average) * (v - average) / float64(len(values))
	}
	return median(values), math.Sqrt(spread) + 1e-9
}

// likelyShifts scores each shift from around by how far off it says every
// member is.
func likelyShifts(members []late, around float64, reach int) []float64 {
	const seconds = float64(fitHop) / FitRate
	out := make([]float64, 2*reach+1)
	most := offMost
	for _, m := range members {
		strays := offStrays
		if m.same {
			strays, most = offStraysSame, offMostSame
		}
		for i := range out {
			off := around + float64(i-reach)*seconds + fitEarly - m.by
			out[i] += offWeight * math.Log((1-strays)*math.Exp(-off*off/(2*offSpread*offSpread))+strays*math.Exp(-math.Abs(off)/offFar))
		}
	}
	least := slices.Max(out) - most
	for i := range out {
		out[i] = max(out[i], least)
	}
	return out
}

func stretchPenalty(members []member, stretch float64) float64 {
	steps := math.Inf(1)
	for _, m := range members {
		steps = min(steps, math.Abs(stretch-m.from.Stretch)/fitStretchStep)
	}
	return min(stretchCost*steps, stretchCost+stretchCostStep*steps)
}

// sungWord is a word and when it starts, NaN where the source doesn't say: a
// line-timed source only times the first word of a line.
type sungWord struct {
	text string
	at   float64
}

func sungWords(r *duxlyrics.Result) []sungWord {
	var out []sungWord
	byWord := tier(answer{res: r}) == 2
	for _, line := range r.Synced {
		if !byWord {
			at := float64(line.Start)
			for text := range strings.FieldsSeq(line.Text) {
				if text = folded(text); text != "" {
					out = append(out, sungWord{text, at})
					at = math.NaN()
				}
			}
			continue
		}
		// syllables of one word come apart, without a space between them
		text, at := "", math.NaN()
		for i, w := range line.Words {
			if text == "" {
				at = float64(w.Start)
			}
			text += folded(w.Text)
			if text != "" && (i == len(line.Words)-1 || strings.HasSuffix(w.Text, " ")) {
				out = append(out, sungWord{text, at})
				text = ""
			}
		}
	}
	return out
}

// sungLines is when each line is sung. Where the source doesn't say when one
// ends it is taken from how many words it has.
func sungLines(r *duxlyrics.Result) []span {
	const perWord, least = 0.35, 0.4
	var out []span
	for _, line := range r.Synced {
		if folded(line.Text) == "" {
			continue
		}
		from := float64(line.Start)
		to := from + least + perWord*float64(len(strings.Fields(line.Text)))
		if n := len(line.Words); n > 0 && line.Words[n-1].End > line.Start {
			to = float64(line.Words[n-1].End)
		}
		if n := len(out); n > 0 {
			out[n-1].to = min(out[n-1].to, max(from, out[n-1].from))
		}
		out = append(out, span{from, to})
	}
	return out
}

// group is answers that time the same song: from maps the group's clock to
// each member's.
type group struct {
	members []int
	from    map[int]timing
}

// groups puts answers that keep to one shift and stretch against each other
// together, around the one that does so with the most others.
func groups(words [][]sungWord) []group {
	type link struct {
		to    timing
		words int
	}
	links := make([]map[int]link, len(words))
	for i := range words {
		links[i] = map[int]link{i: {}}
	}
	for i := range words {
		for j := i + 1; j < len(words); j++ {
			if t, n, ok := relation(words[i], words[j]); ok {
				links[i][j], links[j][i] = link{t, n}, link{t.inverse(), n}
			}
		}
	}
	var out []group
	for left := indexes(len(words)); len(left) > 0; {
		centre, most := 0, -1
		for _, i := range left {
			shared := 0
			for _, j := range left {
				if l, ok := links[i][j]; ok {
					shared += maxShared + l.words
				}
			}
			if shared > most {
				centre, most = i, shared
			}
		}
		g := group{from: map[int]timing{}}
		for _, j := range left {
			if l, ok := links[centre][j]; ok {
				g.members = append(g.members, j)
				g.from[j] = l.to
			}
		}
		left = slices.DeleteFunc(left, func(j int) bool { return slices.Contains(g.members, j) })
		out = append(out, g)
	}
	return out
}

func indexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

const (
	// maxShared bounds the words compared per answer; the table is their square.
	maxShared = 2500
	// minShared words with a time on both sides relate two answers.
	minShared = 8
	// relatedShare of them must keep to one line, within relatedSlack seconds,
	// and relatedHalf of those in either half.
	relatedShare, relatedHalf, relatedSlack = 0.5, 0.4, 0.6
	// relatedSample is how many of them the search for that line looks at.
	relatedSample = 200
	// relatedStretch is the most two sources' clocks are thought to differ.
	relatedStretch = 0.02
)

// relation maps a's clock to b's, from the words they share, with how many
// keep to it.
func relation(a, b []sungWord) (timing, int, bool) {
	type pair struct{ at, late float64 }
	var pairs []pair
	for _, m := range sharedWords(a, b) {
		if from, to := a[m[0]].at, b[m[1]].at; !math.IsNaN(from) && !math.IsNaN(to) {
			pairs = append(pairs, pair{from, to - from})
		}
	}
	if len(pairs) < minShared {
		return timing{}, 0, false
	}
	near := func(t timing, p pair) bool {
		return math.Abs(p.late-t.Shift-t.Stretch*p.at) < relatedSlack
	}
	// A repeated chorus pairs some words wrongly, so the line most of them lie
	// on is searched for, then fitted to those.
	step := max(1, len(pairs)/relatedSample)
	var best timing
	least := math.Inf(1)
	for stretch := -relatedStretch; stretch <= relatedStretch+1e-9; stretch += fitStretchStep {
		var rest []float64
		for i := 0; i < len(pairs); i += step {
			rest = append(rest, pairs[i].late-stretch*pairs[i].at)
		}
		slices.Sort(rest)
		// the middle of the densest stretch of width 2*relatedSlack
		from, count, at := 0, 0, 0.0
		for to := range rest {
			for rest[to]-rest[from] > 2*relatedSlack {
				from++
			}
			if n := to - from + 1; n > count {
				count, at = n, rest[from+n/2]
			}
		}
		cost := 0.3 * math.Abs(stretch)
		for _, v := range rest {
			cost += min(math.Abs(v-at), relatedSlack) / float64(len(rest))
		}
		if cost < least {
			least, best = cost, timing{at, stretch}
		}
	}
	for range 5 {
		var n, x, y, xx, xy float64
		for _, p := range pairs {
			if near(best, p) {
				n, x, y, xx, xy = n+1, x+p.at, y+p.late, xx+p.at*p.at, xy+p.at*p.late
			}
		}
		spread := n*xx - x*x
		if n < minShared || spread <= 0 {
			break
		}
		stretch := (n*xy - x*y) / spread
		best = timing{(y - stretch*x) / n, stretch}
	}
	kept := 0
	for _, half := range [][]pair{pairs[:len(pairs)/2], pairs[len(pairs)/2:]} {
		in := 0
		for _, p := range half {
			if near(best, p) {
				in++
			}
		}
		// another cut keeps to the line up to where it lacks a verse
		if float64(in) < relatedHalf*float64(len(half)) {
			return timing{}, 0, false
		}
		kept += in
	}
	return best, kept, float64(kept) >= relatedShare*float64(len(pairs)) && math.Abs(best.Stretch) <= 2*relatedStretch
}

// sharedWords pairs the words of a and b in order, as many as fit. A word
// alone among others is left out, as it is often a "the" of another line.
func sharedWords(a, b []sungWord) [][2]int {
	a, b = a[:min(len(a), maxShared)], b[:min(len(b), maxShared)]
	width := len(b) + 1
	table := make([]uint16, (len(a)+1)*width)
	for i := len(a) - 1; i >= 0; i-- {
		row, below := table[i*width:(i+1)*width], table[(i+1)*width:(i+2)*width]
		for j := len(b) - 1; j >= 0; j-- {
			if a[i].text == b[j].text {
				row[j] = below[j+1] + 1
			} else {
				row[j] = max(below[j], row[j+1])
			}
		}
	}
	var all [][2]int
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i].text == b[j].text:
			all = append(all, [2]int{i, j})
			i, j = i+1, j+1
		case table[(i+1)*width+j] >= table[i*width+j+1]:
			i++
		default:
			j++
		}
	}
	follows := func(k int) bool {
		return k > 0 && k < len(all) && all[k][0] == all[k-1][0]+1 && all[k][1] == all[k-1][1]+1
	}
	var out [][2]int
	for k := range all {
		if follows(k) || follows(k+1) {
			out = append(out, all[k])
		}
	}
	return out
}
