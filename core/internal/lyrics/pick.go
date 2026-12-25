package lyrics

import (
	"math"
	"slices"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
)

// The lyrics shown for a track, from what the sources answered:
//
//  1. The answers are fitted to the recording together. Of those with a sure
//     fit the best timed is shown, word timing first, then the provider order,
//     moved onto the recording.
//  2. Without a sure fit the answer to trust shows as its source times it.
//
// Loose answers may be another cut's lyrics: found only without the track's
// length, or of another length. A sure fit shows them like any other, but
// only if it holds in both halves of the song: an edit can fit up to its cut.
// Without one they show as plain text, and only when nothing else is synced.
// Lyrics from a file beside the track or from its own tags are never measured
// or moved, and go before every source's.

// recording measures answers against the track's audio.
type recording interface {
	// fit fits the answers together, one result each; nil when the audio
	// can't be read.
	fit(answers []*duxlyrics.Result) []fitResult
}

// outcome is what deciding shows: res, made from the answer from by moving it
// by moved. fit is what was measured for from, with the answers that were
// measured together with it.
type outcome struct {
	res, from *duxlyrics.Result
	moved     timing
	fit       fitResult
	with      []*duxlyrics.Result
}

// decide picks what to show from the answers found for the track and the loose
// ones. length is the track's, 0 when unknown, and rec is nil when the
// recording can't be measured.
func decide(order []duxlyrics.Provider, results, loose []*duxlyrics.Result, length time.Duration, rec recording) outcome {
	all := append(slices.Clip(results), loose...)
	fits := map[*duxlyrics.Result]fitResult{}
	show := func(res, from *duxlyrics.Result, by timing) outcome {
		o := outcome{res: res, from: from, moved: by, fit: fits[from]}
		for _, r := range all {
			if r != from && o.fit.Measured && fits[r].Measured && fits[r].Group == o.fit.Group {
				o.with = append(o.with, r)
			}
		}
		return o
	}

	// the lyrics in the track's file are shown as they are; a lyrics file
	// beside it leaves none of them among the results
	if i := slices.IndexFunc(results, func(r *duxlyrics.Result) bool { return r.Source == EmbeddedSource }); i >= 0 {
		return show(results[i], results[i], timing{})
	}

	if rec != nil && choose(order, all).Source != duxlyrics.Sidecar {
		var sure []*duxlyrics.Result
		for i, f := range rec.fit(all) {
			fits[all[i]] = f
			if f.sure() && (i < len(results) || f.whole()) {
				sure = append(sure, all[i])
			}
		}
		if len(sure) > 0 {
			r := choose(order, sure)
			by := fits[r].move()
			return show(within(moved(r, by), length.Seconds()), r, by)
		}
	}

	synced := slices.ContainsFunc(results, func(r *duxlyrics.Result) bool { return tier(answer{res: r}) >= 1 })
	if len(loose) > 0 && !synced {
		shown := slices.Clip(results)
		from := map[*duxlyrics.Result]*duxlyrics.Result{}
		for _, r := range loose {
			as := looseShown(r, length, rec != nil)
			from[as] = r
			shown = append(shown, as)
		}
		r := choose(order, shown)
		if orig, ok := from[r]; ok {
			return show(r, orig, timing{})
		}
	}
	r := trusted(order, results, length)
	return show(r, r, timing{})
}

const (
	// sameLength in seconds: lyrics that report a length this close to the
	// track's were nearly always timed for this very recording, others every
	// second time.
	sameLength = 1.2
	// otherTiming in seconds between two answers means one of them is wrong.
	otherTiming = 1.5
)

// trusted is the answer to show as its source times it, when the audio doesn't
// decide: the best timed, unless one that reports the track's length says
// otherwise.
func trusted(order []duxlyrics.Provider, results []*duxlyrics.Result, length time.Duration) *duxlyrics.Result {
	seconds := length.Seconds()
	fits := func(r *duxlyrics.Result) bool {
		return len(r.Synced) > 0 && r.DurationMS > 0 && math.Abs(float64(r.DurationMS)/1000-seconds) <= sameLength
	}
	best := choose(order, results)
	if best.Source == duxlyrics.Sidecar || length <= 0 || fits(best) {
		return best
	}
	others := slices.DeleteFunc(slices.Clone(results), func(r *duxlyrics.Result) bool { return !fits(r) })
	if len(others) == 0 {
		return best
	}
	other := choose(order, others)
	between, _, ok := relation(sungWords(best), sungWords(other))
	if ok && math.Abs(between.offAt(seconds/2)) <= otherTiming {
		return best
	}
	return other
}

// looseShown is a loose answer without a fit behind it. Where the audio can be
// measured only its text shows, as the fit may still time it. Elsewhere
// nothing ever could, so it shows as found unless its length says it is wrong.
func looseShown(r *duxlyrics.Result, length time.Duration, measurable bool) *duxlyrics.Result {
	if measurable {
		return unsynced(r)
	}
	return vetted(r, length)
}

func middleOf(r *duxlyrics.Result) float64 {
	if len(r.Synced) == 0 {
		return 0
	}
	return float64(r.Synced[0].Start+r.Synced[len(r.Synced)-1].Start) / 2
}

// within drops the lines a recording of the given length ends before: one that
// fades early still fits the lyrics of the whole song.
func within(r *duxlyrics.Result, length float64) *duxlyrics.Result {
	if length <= 0 {
		return r
	}
	out := *r
	out.Synced = slices.DeleteFunc(slices.Clone(r.Synced), func(l duxlyrics.Line) bool { return float64(l.Start) > length })
	return &out
}
