package source

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// NameKey is an artist's name or a title as libraries may spell it differently:
// without case, Latin accents, apostrophes, invisible characters and the dot of
// an abbreviation, and with one kind of hyphen. Anything less certain stays:
// a wrong merge is worse than a name listed twice.
//
// nameKey in quickshell/Services/Recommend.js is the same; testdata/names.json
// holds both to it.
func NameKey(name string) string {
	// NFKD would turn the acute accent, typed for an apostrophe, into a space.
	name = strings.ReplaceAll(name, "\u00b4", "'")
	decomposed := name
	if !ascii(name) {
		decomposed = norm.NFKD.String(name)
	}
	var b strings.Builder
	b.Grow(len(decomposed))
	var base rune
	for _, r := range decomposed {
		if r < utf8.RuneSelf {
			if r != '\'' && r != '`' {
				b.WriteRune(unicode.ToLower(r))
				base = r
			}
			continue
		}
		switch {
		// The variation selectors only say whether a sign shows as an emoji.
		case r >= 0xfe00 && r <= 0xfe0f, unicode.Is(unicode.Cf, r), strings.ContainsRune("\u2018\u2019\u201b\u02bc\u2032", r):
			continue
		case r >= 0x300 && r <= 0x36f:
			// An accent of a Latin letter; on others it makes another letter.
			if base < 0x300 {
				continue
			}
		case unicode.Is(unicode.Pd, r), r == '\u2212':
			base, r = '-', '-'
		case r == 'ς':
			base, r = r, 'σ'
		default:
			base = r
		}
		b.WriteRune(unicode.ToLower(r))
	}
	words := strings.Fields(b.String())
	if len(words) == 0 {
		return strings.Join(strings.Fields(strings.ToLower(decomposed)), " ")
	}
	for i, w := range words {
		words[i] = undotted(w)
	}
	return strings.Join(words, " ")
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

var titles = []string{"dr", "mr", "mrs", "ms", "st", "jr", "sr"}

// undotted drops the last dot of a title, an initial or initials ("m.i.a."),
// not of a word the dot may be part of ("fun.").
func undotted(word string) string {
	stem, ok := strings.CutSuffix(word, ".")
	if !ok || strings.HasSuffix(stem, ".") {
		return word
	}
	first, size := utf8.DecodeRuneInString(stem)
	if strings.Contains(stem, ".") || size == len(stem) && unicode.ToUpper(first) != first || slices.Contains(titles, stem) {
		return stem
	}
	return word
}
