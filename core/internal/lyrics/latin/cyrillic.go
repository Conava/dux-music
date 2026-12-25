package latin

import (
	"maps"
	"strings"
	"unicode"
)

var russian = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "zh", 'з': "z", 'и': "i", 'й': "y",
	'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f",
	'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
}

// what each language writes differently from Russian
var (
	ukrainian  = map[rune]string{'г': "h", 'ґ': "g", 'и': "y", 'і': "i", 'ї': "yi", 'є': "ye", '\'': ""}
	belarusian = map[rune]string{'г': "h", 'ў': "w", 'і': "i"}
	serbian    = map[rune]string{'ђ': "đ", 'ј': "j", 'љ': "lj", 'њ': "nj", 'ћ': "ć", 'џ': "dž", 'ж': "ž", 'ч': "č", 'ш': "š", 'ц': "c", 'х': "h"}
	bulgarian  = map[rune]string{'х': "h", 'щ': "sht", 'ъ': "a"}
)

type alphabet struct {
	letters map[rune]string // nil for an alphabet that isn't known
	russian bool
}

// cyrillicOf is the alphabet of a song with the given lower-case Cyrillic
// words, told by the letters only one language has; nil for one that isn't
// known, as reading it as Russian would be wrong.
func cyrillicOf(text string) alphabet {
	own := map[rune]string{}
	switch {
	case strings.ContainsRune(text, 'ў'):
		own = belarusian
	case strings.ContainsAny(text, "ђјљњћџ"):
		own = serbian
	case strings.ContainsAny(text, "іїєґ"):
		own = ukrainian
	case bulgarianYer(text):
		own = bulgarian
	}
	letters := maps.Clone(russian)
	maps.Copy(letters, own)
	for _, r := range text {
		if _, ok := letters[r]; r != ' ' && !ok && !unicode.Is(unicode.Mn, r) {
			return alphabet{}
		}
	}
	return alphabet{letters, len(own) == 0}
}

// bulgarianYer says ъ stands as a vowel, before a consonant or alone, which
// only Bulgarian does.
func bulgarianYer(text string) bool {
	runes := []rune(text)
	for i, r := range runes {
		if r == 'ъ' && (i+1 == len(runes) || !strings.ContainsRune("еёюя", runes[i+1])) {
			return true
		}
	}
	return false
}

func (s song) fromCyrillic(word []rune) (string, bool) {
	var out strings.Builder
	before := ' '
	for _, r := range word {
		lower := unicode.ToLower(r)
		if unicode.Is(unicode.Mn, r) { // a stress mark
			continue
		}
		if apostrophe(r) {
			continue
		}
		latin, ok := s.cyrillic.letters[lower]
		if !ok {
			return "", false
		}
		// Russian е says ye at the start of a word, after a vowel and after ъ and ь
		if s.cyrillic.russian && lower == 'е' && (before == ' ' || strings.ContainsRune("аеёиоуыэюяъь", before)) {
			latin = "ye"
		}
		out.WriteString(titled(latin, r))
		before = lower
	}
	return out.String(), true
}
