// Package match tells whether two tracks are the same recording, from their
// names and lengths alone.
package match

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/Conava/dux-music/core/internal/source"
)

// Verdict is how sure a comparison is.
type Verdict int

const (
	No Verdict = iota
	// Maybe is for a person to decide.
	Maybe
	Same
)

// lengthSlack is how far apart, in seconds, two copies of a recording run.
const lengthSlack = 3

// Song is a track taken apart for comparing.
type Song struct {
	// title is the folded title without additions, extra the additions that
	// aren't understood and so belong to the title, version those that name
	// another recording.
	title, extra, version string
	// artists are the credited names, the main one first.
	artists []string
	album   string
	// live says the album holds live recordings.
	live   bool
	length float64
}

var (
	// An addition at the end of a title: in brackets, or after a dash.
	bracketed = regexp.MustCompile(`^(.*\S)\s*(?:\(([^()]*)\)|\[([^\[\]]*)\]|【([^【】]*)】)\s*$`)
	dashed    = regexp.MustCompile(`^(.*\S)\s+[-–—]\s+(.+)$`)
	bareFeat  = regexp.MustCompile(`^(.*[^\s(\[])\s+(?:feat|ft|featuring)\.?\s+[^()\[\]]+$`)

	// Additions that leave the recording as it is, matched against the words of one.
	noise = regexp.MustCompile(`^(?:` +
		`(?:\d{4} )?(?:digital(?:ly)? )?remaster(?:ed)?(?: version)?(?: \d{4})?` +
		`|(?:official |offizielles )?(?:music |lyrics? )?(?:video|audio)(?: clip)?|official|lyrics|hd|hq|4k|visuali[sz]er` +
		`|(?:mono|stereo)(?: version| mix)?|(?:single|album|original) (?:version|mix)` +
		`|(?:feat|ft|featuring|with) .+` +
		`|from .*(?:soundtrack|motion picture|movie|film|series|musical).*` +
		`|bonus track|explicit` +
		`)$`)

	// Words that make an addition name another recording.
	versionWord = regexp.MustCompile(`(?:^| )(?:live|liveversion|remix(?:ed)?|mix|rmx|acoustic|unplugged|akustik(?:version)?|akustisch\w*` +
		`|instrumental\w*|demo|karaoke\w*|cover|edit(?:ed)?|sped|nightcore|slowed|reverb|extended|reprise|orchestral|dub|acapella|cappella` +
		`|clean|rework|re recorded|rerecorded|version|fassung|beschleunigt\w*|verlangsamt\w*|gekurzt\w*|neuaufnahme)(?: |$)`)

	// Spellings of one kind of version, and words that add nothing to it.
	versionNames = []struct {
		re *regexp.Regexp
		as string
	}{
		{regexp.MustCompile(`\b(?:akustik|akustisch\w*)(?:version)?\b`), "acoustic"},
		{regexp.MustCompile(`\bliveversion\b`), "live"},
		{regexp.MustCompile(`\bgekurzt\w*\b`), "edit"},
		{regexp.MustCompile(`\b(?:\d{4} )?remaster(?:ed)?(?: \d{4})?\b`), ""},
		{regexp.MustCompile(`\b(?:version|fassung)\b`), ""},
	}

	// Separators between credited artists, and between the parts of one credit
	// that may be a band's name as well as two artists.
	credits = regexp.MustCompile(`\s*(?:[;,]|\s(?:feat|ft|featuring)\.?\s)\s*`)
	parts   = regexp.MustCompile(` (?:and|und|x|vs|with) `)

	letters = strings.NewReplacer("ß", "ss", "ø", "o", "æ", "ae", "œ", "oe", "ł", "l", "đ", "d", "ı", "i",
		"’", "'", "‘", "'")
)

// fold drops case and the marks that are only decoration. Marks that make
// another letter, as in Japanese or Cyrillic, stay; ё is written е too often.
func fold(s string) string {
	var b strings.Builder
	var base rune
	for _, r := range norm.NFKD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			if unicode.In(base, unicode.Latin, unicode.Greek) || base == 'е' && r == '\u0308' {
				continue
			}
		} else {
			base = unicode.ToLower(r)
			r = base
		}
		b.WriteRune(r)
	}
	return letters.Replace(norm.NFC.String(b.String()))
}

// words are the letters and digits of folded text, one space apart.
func words(s string) string {
	s = strings.NewReplacer("&", " and ", "'", "").Replace(s)
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	}), " ")
}

// title takes a title apart.
func title(s string) (base, extra, version string) {
	s = strings.TrimSpace(fold(s))
	var extras, versions []string
	for {
		if m := bareFeat.FindStringSubmatch(s); m != nil {
			s = m[1]
			continue
		}
		rest, add, inBrackets := "", "", false
		if m := bracketed.FindStringSubmatch(s); m != nil {
			rest, add, inBrackets = m[1], m[2]+m[3]+m[4], true
		} else if m := dashed.FindStringSubmatch(s); m != nil {
			rest, add = m[1], m[2]
		} else {
			break
		}
		w := words(add)
		switch {
		case noise.MatchString(w):
		case versionWord.MatchString(w):
			for _, n := range versionNames {
				w = n.re.ReplaceAllString(w, n.as)
			}
			versions = append(versions, strings.Join(strings.Fields(w), " "))
		case inBrackets:
			extras = append(extras, w)
		default:
			// After a dash, what isn't understood is simply the title.
			return words(s), join(extras), join(versions)
		}
		s = rest
	}
	return words(s), join(extras), join(versions)
}

func join(list []string) string {
	list = slices.DeleteFunc(list, func(s string) bool { return s == "" })
	slices.Sort(list)
	return strings.Join(slices.Compact(list), "|")
}

func artists(t source.Track) []string {
	names := credits.Split(fold(t.Artist), -1)
	if len(t.Artists) > 0 {
		names = names[:0]
		for _, a := range t.Artists {
			names = append(names, fold(a.Name))
		}
	}
	var out []string
	for _, n := range names {
		n = strings.TrimPrefix(words(strings.TrimSuffix(n, " - topic")), "the ")
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

// Parse takes a track apart, once for many comparisons.
func Parse(t source.Track) Song {
	s := Song{artists: artists(t), length: t.Duration}
	s.title, s.extra, s.version = title(t.Title)
	album, albumExtra, albumVersion := title(t.Album)
	s.album = strings.Join([]string{album, albumExtra, albumVersion}, "/")
	if album == "" {
		s.album = ""
	}
	for _, w := range []string{albumVersion, albumExtra} {
		s.live = s.live || strings.Contains(" "+w+" ", " live ") || strings.Contains(w, "unplugged")
	}
	s.live = s.live || strings.HasPrefix(album, "live at ") || strings.HasPrefix(album, "live in ") || strings.HasPrefix(album, "live from ")
	return s
}

// Title is what songs that could match have in common; "" matches none.
func (s Song) Title() string { return strings.ReplaceAll(s.title, " ", "") }

// Key is equal for copies of one recording, "" for a track without a title.
func Key(t source.Track) string {
	s := Parse(t)
	if s.title == "" {
		return ""
	}
	main := ""
	if len(s.artists) > 0 {
		main = s.artists[0]
	}
	return strings.Join([]string{s.title, s.extra, s.version, main}, "\x00")
}

// Compare says whether two tracks are the same recording.
func Compare(a, b source.Track) Verdict { return Parse(a).Compare(Parse(b)) }

type credit int

const (
	otherArtist credit = iota
	partlyArtist
	sameArtist
)

func (s Song) credit(o Song) credit {
	if len(s.artists) == 0 || len(o.artists) == 0 {
		return partlyArtist
	}
	if s.artists[0] == o.artists[0] {
		return sameArtist
	}
	theirs := map[string]bool{}
	for _, name := range o.artists {
		for _, p := range parts.Split(name, -1) {
			theirs[p] = true
		}
	}
	for _, name := range s.artists {
		for _, p := range parts.Split(name, -1) {
			if theirs[p] {
				return partlyArtist
			}
		}
	}
	return otherArtist
}

// Compare says whether two songs are the same recording.
func (s Song) Compare(o Song) Verdict {
	if s.title == "" || o.title == "" || s.Title() != o.Title() {
		return No
	}
	if s.extra != o.extra && s.extra != "" && o.extra != "" {
		return No
	}
	by := s.credit(o)
	switch {
	case by == otherArtist:
		return No
	case by != sameArtist, s.title != o.title, s.extra != o.extra, s.version != o.version,
		s.album != o.album && (s.live || o.live),
		s.length <= 0, o.length <= 0, math.Abs(s.length-o.length) > lengthSlack:
		return Maybe
	}
	return Same
}

// SameRelease says whether two songs agree in title, version, main artist and
// album, which is all there is to go by when a length is missing.
func (s Song) SameRelease(o Song) bool {
	return s.title != "" && s.title == o.title && s.extra == o.extra && s.version == o.version &&
		s.credit(o) == sameArtist && len(s.artists) > 0 && s.album != "" && s.album == o.album
}
