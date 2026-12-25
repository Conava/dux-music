package latin

import (
	_ "embed"
	"strings"
	"sync"
)

// One syllable and the characters mostly read so on each line, from go-pinyin
// (MIT).
//
//go:embed pinyin.txt
var pinyinTable string

var readings = sync.OnceValue(func() map[rune]string {
	out := make(map[rune]string, 28000)
	for line := range strings.Lines(pinyinTable) {
		syllable, chars, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		for _, r := range chars {
			out[r] = syllable
		}
	}
	return out
})

// words that read a character other than it mostly is, for the common ones in
// songs; the table knows one reading per character
var phrases = map[string]string{
	"长长": "cháng cháng", "漫长": "màn cháng", "长夜": "cháng yè", "长发": "cháng fà", "长久": "cháng jiǔ", "天长地久": "tiān cháng dì jiǔ",
	"音乐": "yīn yuè", "音樂": "yīn yuè", "银行": "yín háng", "一行": "yī háng",
	"重新": "chóng xīn", "重来": "chóng lái", "重來": "chóng lái", "重复": "chóng fù", "重逢": "chóng féng", "重重": "chóng chóng",
	"睡觉": "shuì jiào", "睡覺": "shuì jiào", "目的": "mù dì", "的确": "dí què", "首都": "shǒu dū", "着急": "zháo jí", "睡着": "shuì zháo",
	"归还": "guī huán", "长大": "zhǎng dà", "成长": "chéng zhǎng", "頭髮": "tóu fà", "头发": "tóu fà",
	"快乐": "kuài lè", "了解": "liǎo jiě", "忘不了": "wàng bù liǎo", "受不了": "shòu bù liǎo",
}

const longestPhrase = 4

// mandarin is the Han characters in pinyin with tones; false when one has no
// reading.
func mandarin(han []rune) (string, bool) {
	var out []string
next:
	for i := 0; i < len(han); {
		for n := min(longestPhrase, len(han)-i); n > 1; n-- {
			if reading, ok := phrases[string(han[i:i+n])]; ok {
				out = append(out, reading)
				i += n
				continue next
			}
		}
		reading, ok := readings()[han[i]]
		if !ok {
			return "", false
		}
		out = append(out, reading)
		i++
	}
	return strings.Join(out, " "), true
}
