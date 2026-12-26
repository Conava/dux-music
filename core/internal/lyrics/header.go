package lyrics

import (
	"slices"
	"strings"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
)

// withoutHeader is res without the line or two naming the song that LyricsPlus
// puts before some lyrics. Only the title with the artist counts: a title or a
// name alone may well be what is sung first.
func withoutHeader(res *duxlyrics.Result, title, artist string) *duxlyrics.Result {
	if res == nil || !res.Found || res.Source != duxlyrics.LyricsPlus || folded(bare(title)) == "" || folded(bare(artist)) == "" {
		return res
	}
	plain := strings.Split(res.Plain, "\n")
	synced := headerLines(len(res.Synced), func(i int) string { return res.Synced[i].Text }, title, artist)
	text := headerLines(len(plain), func(i int) string { return plain[i] }, title, artist)
	if synced == 0 && text == 0 {
		return res
	}
	// a copy: dux-go's lookups can share a result
	out := *res
	out.Synced = slices.Clone(res.Synced[synced:])
	out.Plain = strings.Join(plain[text:], "\n")
	return &out
}

// headerLines is how many of the first lines are a header: "title - artist"
// either way round, or the two on a line each. Never every line there is.
func headerLines(n int, line func(int) string, title, artist string) int {
	is := func(text, name string) bool { return folded(bare(text)) == folded(bare(name)) }
	both := func(a, b string) bool { return is(a, title) && is(b, artist) || is(a, artist) && is(b, title) }
	if n > 1 {
		first := line(0)
		for i := 0; ; {
			j := strings.Index(first[i:], " - ")
			if j < 0 {
				break
			}
			i += j
			if both(first[:i], first[i+3:]) {
				return 1
			}
			i += 3
		}
	}
	// a song named after its band may start by singing that name twice
	if n > 2 && !is(title, artist) && both(line(0), line(1)) {
		return 2
	}
	return 0
}

// bare is name without bracketed additions at its end, such as a remaster's
// year or the artist's name in another script.
func bare(name string) string {
	name = strings.TrimSpace(name)
	for {
		open := strings.LastIndexAny(name, "([")
		if open <= 0 || !strings.HasSuffix(name, ")") && !strings.HasSuffix(name, "]") {
			return name
		}
		name = strings.TrimSpace(name[:open])
	}
}
