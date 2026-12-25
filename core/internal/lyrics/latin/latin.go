// Package latin writes lyrics in Latin letters, on this device and only for
// scripts whose reading follows from the text: Korean, Mandarin Chinese,
// Cyrillic and Greek. Japanese needs a dictionary to read its kanji, and
// scripts that leave out vowels or spaces would come out wrong.
package latin

import (
	"strings"
	"unicode"
)

// Lines is the reading of each line, "" for a line that has or gets none; nil
// when no line gets one. The lines are one song's, as its language is told
// from all of them.
func Lines(lines []string) []string {
	song := songOf(lines)
	out := make([]string, len(lines))
	found := false
	for i, line := range lines {
		out[i] = song.read(line)
		found = found || out[i] != ""
	}
	if !found {
		return nil
	}
	return out
}

// song is what the whole text says about how to read a line of it.
type song struct {
	cyrillic alphabet
	mandarin bool
}

const (
	// japaneseShare of kana among kana and Han characters makes the Han
	// Japanese. Japanese text has far more; a Chinese song may have a stray の.
	japaneseShare = 0.1
	// cantoneseMarks written Cantonese characters make a song Cantonese.
	cantoneseMarks = 2
)

func songOf(lines []string) song {
	kana, han, cantonese := 0, 0, 0
	var cyrillic strings.Builder
	for _, line := range lines {
		for _, r := range line {
			switch {
			case unicode.In(r, unicode.Hiragana, unicode.Katakana):
				kana++
			case unicode.Is(unicode.Han, r):
				han++
				if strings.ContainsRune("嘅咗哋唔喺冇嚟啲嘢佢", r) {
					cantonese++
				}
			case unicode.Is(unicode.Cyrillic, r):
				cyrillic.WriteRune(unicode.ToLower(r))
			}
		}
		cyrillic.WriteByte(' ')
	}
	japanese := kana > 0 && float64(kana) >= japaneseShare*float64(kana+han)
	return song{cyrillic: cyrillicOf(cyrillic.String()), mandarin: !japanese && cantonese < cantoneseMarks}
}

// read is line in Latin letters, "" when it has nothing to read or a letter
// that can't be read.
func (s song) read(line string) string {
	runes := []rune(line)
	var out strings.Builder
	read := false
	for i := 0; i < len(runes); {
		r := runes[i]
		var script *unicode.RangeTable
		var write func([]rune) (string, bool)
		switch {
		case hangul(r):
			n := run(runes[i:], hangul)
			out.WriteString(korean(runes[i : i+n]))
			i, read = i+n, true
			continue
		case unicode.Is(unicode.Han, r) && s.mandarin:
			n := run(runes[i:], func(r rune) bool { return unicode.Is(unicode.Han, r) })
			text, ok := mandarin(runes[i : i+n])
			if !ok {
				return ""
			}
			spaced(&out, text)
			i, read = i+n, true
			continue
		case unicode.Is(unicode.Cyrillic, r) && s.cyrillic.letters != nil:
			script, write = unicode.Cyrillic, s.fromCyrillic
		case unicode.Is(unicode.Greek, r):
			script, write = unicode.Greek, fromGreek
		case unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) && !unicode.Is(unicode.Common, r):
			return ""
		default:
			if p, ok := punctuation[r]; ok {
				out.WriteString(p)
			} else {
				// Latin right after a Chinese syllable stays apart from it
				if i > 0 && unicode.Is(unicode.Han, runes[i-1]) && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
					out.WriteByte(' ')
				}
				out.WriteRune(r)
			}
			i++
			continue
		}
		n := run(runes[i:], func(r rune) bool { return unicode.Is(script, r) || unicode.Is(unicode.Mn, r) })
		// an apostrophe between Cyrillic letters is part of the word, as in Ukrainian
		for script == unicode.Cyrillic && i+n+1 < len(runes) && apostrophe(runes[i+n]) && unicode.Is(script, runes[i+n+1]) {
			n++
			n += run(runes[i+n:], func(r rune) bool { return unicode.Is(script, r) || unicode.Is(unicode.Mn, r) })
		}
		text, ok := write(runes[i : i+n])
		if !ok {
			return ""
		}
		out.WriteString(text)
		i, read = i+n, true
	}
	if !read {
		return ""
	}
	return strings.TrimSpace(out.String())
}

var punctuation = map[rune]string{'，': ", ", '、': ", ", '。': ". ", '！': "! ", '？': "? ", '：': ": ", '；': "; ", '（': " (", '）': ") ", '　': " "}

func run(runes []rune, in func(rune) bool) int {
	n := 1
	for n < len(runes) && in(runes[n]) {
		n++
	}
	return n
}

func apostrophe(r rune) bool { return r == '\'' || r == '’' }

// spaced writes text with a space before it unless one is there.
func spaced(out *strings.Builder, text string) {
	if s := out.String(); s != "" && !strings.HasSuffix(s, " ") && !strings.HasSuffix(s, "(") {
		out.WriteByte(' ')
	}
	out.WriteString(text)
}

// titled is latin with a capital where the letter it stands for has one.
func titled(latin string, source rune) string {
	if latin == "" || !unicode.IsUpper(source) {
		return latin
	}
	r := []rune(latin)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
