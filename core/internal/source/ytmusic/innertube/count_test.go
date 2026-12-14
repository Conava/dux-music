package innertube

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseCount(t *testing.T) {
	for _, c := range []struct {
		text string
		want int64
	}{
		{"7.24M", 7_240_000},
		{"1.2B plays", 1_200_000_000},
		{"17.4K subscribers", 17_400},
		{"865 plays", 865},
		{"1,234 views", 1234},
		{"2,345,678 plays", 2_345_678},
		{"3.5k", 3500},
		{"9.999999M", 9_999_999},
		{" 12M ", 12_000_000},
		{"10000B", 10_000_000_000_000},
		{"", 0},
		{"plays", 0},
		{"-5", 0},
		{"+5", 0},
		{".5M", 0},
		{"9999999B", 0},
		{"10000.1B", 0},
		{"99999999999999999999999999 plays", 0},
		{"7,24M", 0},
		{"1,23 views", 0},
		{"1,2345 views", 0},
		{"1. plays", 0},
		{"1.5", 1},
		{"5min", 0},
		{"5 min", 5},
		{"5M plays", 5_000_000},
		{"5Mplays", 0},
		{"1234,567", 0},
		{"12,345,678", 12_345_678},
	} {
		assert.Equal(t, c.want, ParseCount(c.text), "%q", c.text)
	}
}

func FuzzParseCount(f *testing.F) {
	for _, s := range []string{"7.24M", "1,234 views", "-5", "9999999B", "1.000000000000000000001K"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if v := ParseCount(s); v < 0 || v > maxCount {
			t.Fatalf("ParseCount(%q) = %d", s, v)
		}
	})
}
