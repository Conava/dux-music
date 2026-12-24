package playlists

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const watch = "https://music.youtube.com/watch?v="

// The playlist files Metrolist writes, old and new.
func TestParseMetrolistFiles(t *testing.T) {
	tests := []struct {
		name string
		data string
		want []Entry
	}{
		{"csv v14: artists joined by comma, the formula guard undone",
			"\"Title\",\"Artist\",\"Album\",\"URL\"\n\"'=SUM\",\"Ann, Bob\",\"Re\"\"cord\",\"" + watch + "aaaaaaaaaaa\"\n\"'quoted'\",\"'-x\",\"\",\"" + watch + "bbbbbbbbbbb\"\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "=SUM", Artist: "Ann, Bob", Album: `Re"cord`},
				{URL: watch + "bbbbbbbbbbb", Title: "'quoted'", Artist: "-x"}}},
		{"csv v13: a bare id, artists joined by semicolon",
			"Title,Artist,Album,YouTube Video ID\nSong,Ann;Bob,Record,aaaaaaaaaaa\n'-,x,,bbbbbbbbbbb\n,,,\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "Song", Artist: "Ann, Bob", Album: "Record"},
				{URL: watch + "bbbbbbbbbbb", Title: "'-", Artist: "x"}}},
		{"m3u v14: label split, unknown length",
			"#EXTM3U\n#EXTINF:213,Ann, Bob - Song - Live\n" + watch + "aaaaaaaaaaa\n#EXTINF:-1,Solo\n" + watch + "bbbbbbbbbbb\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "Song - Live", Artist: "Ann, Bob", Duration: 213},
				{URL: watch + "bbbbbbbbbbb", Title: "Solo"}}},
		{"m3u v14: title only and artist length markers",
			"#METROLIST:TITLE-ONLY\n#EXTINF:5,A - B\n" + watch + "aaaaaaaaaaa\n#METROLIST:ARTIST-LENGTH:7\n#EXTINF:5,A - 𝄞x - Song\n" + watch + "bbbbbbbbbbb\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "A - B", Duration: 5},
				{URL: watch + "bbbbbbbbbbb", Artist: "A - 𝄞x", Title: "Song", Duration: 5}}},
		{"m3u v13 library: artists joined by semicolon",
			"#EXTINF:100,Ann;Bob - Song\nhttps://youtube.com/watch?v=aaaaaaaaaaa\n",
			[]Entry{{URL: "https://youtube.com/watch?v=aaaaaaaaaaa", Title: "Song", Artist: "Ann, Bob", Duration: 100}}},
		{"m3u v13 online: ids only",
			"#EXTINF:null,Ann - One\n#YTM:aaaaaaaaaaa\n#EXTINF:7,Two\n#YTM:bbbbbbbbbbb\n#YTM:ccccccccccc\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "One", Artist: "Ann"},
				{URL: watch + "bbbbbbbbbbb", Title: "Two", Duration: 7}, {URL: watch + "ccccccccccc"}}},
		{"an id comment before the URL of the same song counts once",
			"#EXTINF:7,Two\n#YTM:aaaaaaaaaaa\n" + watch + "aaaaaaaaaaa\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "Two", Duration: 7}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.data), "/music")
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
