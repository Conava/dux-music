package latin

import (
	"strings"
	"unicode"
)

var greek = map[rune]string{
	'α': "a", 'β': "v", 'γ': "g", 'δ': "d", 'ε': "e", 'ζ': "z", 'η': "i", 'θ': "th", 'ι': "i", 'κ': "k", 'λ': "l",
	'μ': "m", 'ν': "n", 'ξ': "x", 'ο': "o", 'π': "p", 'ρ': "r", 'σ': "s", 'ς': "s", 'τ': "t", 'υ': "y", 'φ': "f",
	'χ': "ch", 'ψ': "ps", 'ω': "o",
}

// the accented letters, and those a diaeresis keeps out of a pair
var (
	greekBare  = map[rune]rune{'ά': 'α', 'έ': 'ε', 'ή': 'η', 'ί': 'ι', 'ό': 'ο', 'ύ': 'υ', 'ώ': 'ω', 'ΐ': 'ι', 'ΰ': 'υ', 'ϊ': 'ι', 'ϋ': 'υ'}
	greekApart = "ϊϋΐΰ"
)

var greekPairs = map[string]string{"ου": "ou", "αι": "ai", "ει": "ei", "οι": "oi", "υι": "yi", "γγ": "ng", "γξ": "nx", "γχ": "nch"}

func fromGreek(word []rune) (string, bool) {
	bare := func(i int) rune {
		r := unicode.ToLower(word[i])
		if b, ok := greekBare[r]; ok {
			return b
		}
		return r
	}
	var out strings.Builder
	for i := 0; i < len(word); i++ {
		r := bare(i)
		var next rune
		if i+1 < len(word) && !strings.ContainsRune(greekApart, unicode.ToLower(word[i+1])) {
			next = bare(i + 1)
		}
		// an accent on the first of two vowels keeps them apart
		first := unicode.ToLower(word[i])
		pair := string([]rune{r, next})
		latin, two := greekPairs[pair], true
		if first != r {
			latin = ""
		}
		switch {
		case latin != "":
		case next == 'υ' && first == r && (r == 'α' || r == 'ε' || r == 'η'):
			latin = greek[r] + "v"
			if i+2 < len(word) && strings.ContainsRune("θκξπσςτφχψ", bare(i+2)) || i+2 == len(word) {
				latin = greek[r] + "f"
			}
		case pair == "μπ" || pair == "ντ" || pair == "γκ":
			latin = map[string]string{"μπ": "mp", "ντ": "nt", "γκ": "ng"}[pair]
			if i == 0 {
				latin = map[string]string{"μπ": "b", "ντ": "d", "γκ": "g"}[pair]
			}
		default:
			two = false
			var ok bool
			if latin, ok = greek[r]; !ok {
				return "", false
			}
		}
		out.WriteString(titled(latin, word[i]))
		if two {
			i++
		}
	}
	return out.String(), true
}
