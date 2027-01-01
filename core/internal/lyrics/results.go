package lyrics

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
)

// albumProvider answers without an API key only what it has cached, which for
// some songs is the lookup with the album.
var albumProvider = duxlyrics.BetterLyrics

// attempts are the lookups for req in turn: as asked, then albumProvider with
// the album, then without the length so a single edit still finds the album
// cut's lyrics, then the cache entries stored while lookups still carried the
// album; tracks kept for offline use rely on them.
func attempts(req duxlyrics.Request, album string) []duxlyrics.Request {
	out := []duxlyrics.Request{req}
	if album != "" && slices.Contains(req.Providers, albumProvider) {
		full := req
		full.Album, full.Providers = album, []duxlyrics.Provider{albumProvider}
		out = append(out, full)
	}
	if req.Duration > 0 {
		short := req
		short.Duration = 0
		out = append(out, short)
	}
	if album != "" {
		old := req
		old.Album, old.CacheOnly = album, true
		out = append(out, old)
	}
	return out
}

// find tries the attempts until one has synced lyrics and keeps the best
// answer; with synced lyrics at hand nothing more is asked with the album.
// With words, line timing is asked again without the length, as KuGou
// drops a cut whose length is off yet may time its words. After a failed first
// lookup only the cache is asked, so a flaky network isn't waited out again.
// A better answer found only without the length, and not reporting a length
// that fits, comes back apart as loose: it may be another cut's lyrics.
// Answers of another version of the song, by their length or their last line,
// come back as loose too.
func find(ctx context.Context, client *duxlyrics.Client, req duxlyrics.Request, album string, words bool) (*duxlyrics.Result, *duxlyrics.Result, error) {
	var best, other, version answer
	for i, r := range attempts(req, album) {
		if i > 0 && best.err != nil && !r.CacheOnly {
			continue
		}
		if r.Album != "" && !r.CacheOnly && tier(best) >= 1 {
			continue
		}
		res, err := client.Lookup(ctx, r)
		res = withoutHeader(res, req.Title, req.Artist)
		a := answer{vetted(res, req.Duration), err}
		if whole := (answer{res, err}); a.res != res && tier(whole) > tier(version) {
			version = whole
		}
		switch {
		case i > 0 && r.Duration == 0 && req.Duration > 0 && !lengthChecked(a.res):
			other = a
		case i == 0 || tier(a) > tier(best):
			best = a
		}
		retry := words && i == 0 && req.Duration > 0 && tier(best) == 1
		if max(tier(best), tier(other)) >= 1 && !retry || ctx.Err() != nil {
			break
		}
	}
	if tier(version) > max(tier(best), tier(other)) {
		other = version
		if tier(best) == 0 {
			// only the text of the same lyrics: it would list the source twice
			best.res = &duxlyrics.Result{}
		}
	}
	if tier(other) > tier(best) {
		return best.res, other.res, best.err
	}
	return best.res, nil, best.err
}

const (
	// maxLengthGap in seconds: lyrics that report a length this far from the
	// track's are another version's. Cuts of one song differ by a second or two.
	maxLengthGap = 8.0
	// endSlack in seconds: a sung line starting later than this after the
	// track's end belongs to a longer version.
	endSlack = 3.0
)

// vetted is res, or only its text when it can't be for a track of the given
// length: it reports another length, or sings past the track's end. A lyrics
// file of the user's own is what they want.
func vetted(res *duxlyrics.Result, length time.Duration) *duxlyrics.Result {
	if res == nil || !res.Found || length <= 0 || res.Source == duxlyrics.Sidecar {
		return res
	}
	seconds := length.Seconds()
	if res.DurationMS > 0 && math.Abs(float64(res.DurationMS)/1000-seconds) > maxLengthGap {
		return unsynced(res)
	}
	for _, line := range slices.Backward(res.Synced) {
		if folded(line.Text) == "" {
			continue
		}
		if float64(line.Start) > seconds+endSlack {
			return unsynced(res)
		}
		break
	}
	return res
}

// lengthChecked says res reports its length and, having passed vetted, it fits
// the track's: such an answer counts as found with the length.
func lengthChecked(res *duxlyrics.Result) bool {
	return res != nil && res.Found && res.DurationMS > 0 && len(res.Synced) > 0
}

// unsynced is r as plain text, for lyrics whose timing can't be trusted.
func unsynced(r *duxlyrics.Result) *duxlyrics.Result {
	out := *r
	if out.Plain == "" {
		texts := make([]string, 0, len(r.Synced))
		for _, line := range r.Synced {
			texts = append(texts, line.Text)
		}
		out.Plain = strings.Join(texts, "\n")
	}
	out.Synced, out.Voices = nil, nil
	out.Found = out.Found && (out.Plain != "" || out.Instrumental)
	return &out
}

type answer struct {
	res *duxlyrics.Result
	err error
}

// tier ranks a result as dux-go does: word sync 2, line sync (or
// instrumental) 1, plain 0, nothing -1.
func tier(a answer) int {
	switch {
	case a.err != nil || a.res == nil || !a.res.Found:
		return -1
	case slices.ContainsFunc(a.res.Synced, func(l duxlyrics.Line) bool { return len(l.Words) > 0 }):
		return 2
	case len(a.res.Synced) > 0 || a.res.Instrumental:
		return 1
	}
	return 0
}

// rank is p's place in order; a sidecar file comes before everything.
func rank(order []duxlyrics.Provider, p duxlyrics.Provider) int {
	if p == duxlyrics.Sidecar {
		return -1
	}
	if i := slices.Index(order, p); i >= 0 {
		return i
	}
	return len(order)
}

// choose picks the result with the best timing; between equals the one
// earlier in order wins.
func choose(order []duxlyrics.Provider, results []*duxlyrics.Result) *duxlyrics.Result {
	best := results[0]
	for _, r := range results[1:] {
		ours, theirs := tier(answer{res: best}), tier(answer{res: r})
		if theirs > ours || theirs == ours && theirs >= 0 && rank(order, r.Source) < rank(order, best.Source) {
			best = r
		}
	}
	return best
}

func median(values []float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

func folded(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

// moved is r with its timing on t: a copy, as a result can be shared with
// dux-go's lookups, unless nothing moves.
func moved(r *duxlyrics.Result, t timing) *duxlyrics.Result {
	if t == (timing{}) {
		return r
	}
	out := *r
	move := func(at duxlyrics.Seconds) duxlyrics.Seconds {
		return duxlyrics.Seconds(max(0, t.at(float64(at))))
	}
	out.Synced = slices.Clone(r.Synced)
	for i := range out.Synced {
		line := &out.Synced[i]
		line.Start = move(line.Start)
		if line.End > 0 {
			line.End = move(line.End)
		}
		line.Words = slices.Clone(line.Words)
		for j := range line.Words {
			word := &line.Words[j]
			word.Start = move(word.Start)
			if word.End > 0 {
				word.End = move(word.End)
			}
		}
	}
	return &out
}
