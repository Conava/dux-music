package innertube

import "strings"

// maxCount bounds a parsed count; anything larger is taken as garbage.
const maxCount = 10_000_000_000_000

// ParseCount reads the leading number of an English compact count such as
// "7.24M", "1.2B plays", "17.4K subscribers" or "1,234 views". A comma must
// group exactly three digits, so a decimal comma ("7,24M") is refused rather
// than misread. Anything else, including negative numbers and values above
// 10^13, gives 0.
func ParseCount(text string) int64 {
	s := strings.TrimSpace(text)
	var whole, frac, scale int64 = 0, 0, 1
	i, digits, grouped := 0, 0, false
	for i < len(s) {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			if digits++; digits > 14 {
				return 0
			}
			whole = whole*10 + int64(c-'0')
			i++
			continue
		case c == ',' && digits > 0 && (grouped || digits <= 3) && groupOfThree(s[i+1:]):
			grouped = true
			i++
			continue
		case c == ',' && digits > 0:
			return 0
		}
		break
	}
	if digits == 0 {
		return 0
	}
	if i < len(s) && s[i] == '.' {
		i++
		n := 0
		for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			// Digits past nine add nothing a count can show.
			if n < 9 {
				frac, scale = frac*10+int64(s[i]-'0'), scale*10
				n++
			}
		}
		if n == 0 {
			return 0
		}
	}
	mult := int64(1)
	if i < len(s) {
		switch s[i] | 0x20 {
		case 'k':
			mult = 1_000
		case 'm':
			mult = 1_000_000
		case 'b':
			mult = 1_000_000_000
		}
		// A suffix ends the word: "5min" is no "5m".
		if mult > 1 && i+1 < len(s) && isLetter(s[i+1]) {
			return 0
		}
	}
	// whole < 10^14 and mult <= 10^9 could overflow together, so compare first.
	if whole > maxCount/mult {
		return 0
	}
	v := whole*mult + frac*mult/scale
	if v > maxCount {
		return 0
	}
	return v
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// groupOfThree reports whether s starts with exactly three digits.
func groupOfThree(s string) bool {
	if len(s) < 3 {
		return false
	}
	for j := range 3 {
		if s[j] < '0' || s[j] > '9' {
			return false
		}
	}
	return len(s) == 3 || s[3] < '0' || s[3] > '9'
}
