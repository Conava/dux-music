package latin

import "strings"

const (
	hangulFirst, hangulLast = 0xAC00, 0xD7A3
	vowels, finals          = 21, 28
)

func hangul(r rune) bool { return r >= hangulFirst && r <= hangulLast }

// the consonants by their place among a syllable's initials
const (
	initG, initKK, initN, initD, initR, initM, initB = 0, 1, 2, 3, 5, 6, 7
	initS, initSS, initSilent, initJ, initCH         = 9, 10, 11, 12, 14
	initK, initT, initP, initH                       = 15, 16, 17, 18
	vowelI                                           = 20
)

var (
	initials = strings.Split("g kk n d tt r m b pp s ss - j jj ch k t p h", " ")
	medials  = strings.Split("a ae ya yae eo e yeo ye o wa wae oe yo u wo we wi yu eu ui i", " ")
	// how each final sounds before a consonant or at the end, none first
	codas = strings.Split("- k k k n n n t l k m l l l p l m p p t t ng t t k t p t", " ")
)

// linked is what a final leaves behind and hands to a following vowel. ㅇ
// stays where it is.
var linked = map[int]struct {
	coda  string
	onset int
}{
	1: {"", initG}, 2: {"", initKK}, 3: {"k", initS}, 4: {"", initN}, 5: {"n", initJ}, 6: {"", initN},
	7: {"", initD}, 8: {"", initR}, 9: {"l", initG}, 10: {"l", initM}, 11: {"l", initB}, 12: {"l", initS},
	13: {"l", initT}, 14: {"l", initP}, 15: {"", initR}, 16: {"", initM}, 17: {"", initB}, 18: {"p", initS},
	19: {"", initS}, 20: {"", initSS}, 22: {"", initJ}, 23: {"", initCH}, 24: {"", initK}, 25: {"", initT},
	26: {"", initP}, 27: {"", initSilent},
}

// join is how a final and the next syllable's initial sound together.
func join(final, onset, vowel int) (string, string) {
	coda := strings.Trim(codas[final], "-")
	sound := strings.Trim(initials[onset], "-")
	if final == 0 {
		return coda, sound
	}
	// ㅎ, alone or after ㄴ and ㄹ
	aspirates := final == 27 || final == 6 || final == 15
	switch {
	case onset == initSilent:
		l, ok := linked[final]
		if !ok {
			return coda, ""
		}
		if vowel == vowelI && l.onset == initD {
			l.onset = initJ
		}
		if vowel == vowelI && l.onset == initT {
			l.onset = initCH
		}
		return l.coda, strings.Trim(initials[l.onset], "-")
	case aspirates && (onset == initG || onset == initD || onset == initJ || onset == initS || onset == initN):
		rest := map[int]string{6: "n", 15: "l"}[final]
		switch onset {
		case initG:
			return rest, "k"
		case initD:
			return rest, "t"
		case initJ:
			return rest, "ch"
		case initS:
			return rest, "ss"
		}
		if final == 15 {
			return "l", "l"
		}
		return "n", "n"
	case onset == initH && (coda == "k" || coda == "t" || coda == "p"):
		if final == 22 {
			return "", "ch"
		}
		return "", coda
	case coda == "n" && onset == initR, coda == "l" && (onset == initN || onset == initR):
		return "l", "l"
	case onset == initR && (coda == "m" || coda == "ng"):
		sound = "n"
	case onset == initR && (coda == "k" || coda == "t" || coda == "p"):
		sound = "n"
		fallthrough
	case onset == initN || onset == initM:
		switch coda {
		case "k":
			coda = "ng"
		case "t":
			coda = "n"
		case "p":
			coda = "m"
		}
	}
	return coda, sound
}

// korean is a word in Revised Romanization, with the sound changes between
// its syllables. An inserted ㄴ in compounds isn't in the spelling and is missed.
func korean(word []rune) string {
	var out strings.Builder
	final := 0
	for _, r := range word {
		n := int(r - hangulFirst)
		onset, vowel := n/(vowels*finals), n/finals%vowels
		coda, sound := join(final, onset, vowel)
		out.WriteString(coda + sound + medials[vowel])
		final = n % finals
	}
	out.WriteString(strings.Trim(codas[final], "-"))
	return out.String()
}
