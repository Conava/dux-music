package saverules

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestComponentIsSafeInsideAFolder(t *testing.T) {
	for _, tc := range []struct {
		name, in, fallback, want string
	}{
		{"plain", "Song", "x", "Song"},
		{"slash", "AC/DC", "x", "AC_DC"},
		{"backslash", `a\b`, "x", "a_b"},
		{"control", "a\x00b\nc\x7f", "x", "a_b_c_"},
		{"leading dots", "..hidden", "x", "hidden"},
		{"only dots", "..", "x", "x"},
		{"space then dots", " ..", "x", "x"},
		{"dots between spaces", " .. ", "x", "x"},
		{"dot space dot", ". .", "x", "x"},
		{"single dot", ".", "x", "x"},
		{"parent path", "../../etc", "x", "_.._etc"},
		{"empty", "  ", "x", "x"},
		{"trailing space", "name  ", "x", "name"},
		{"capped on a rune boundary", "a" + strings.Repeat("ä", 300), "x", "a" + strings.Repeat("ä", 99)},
		{"refused by SMB and FAT", `Who? What: "A*B" <C|D>`, "x", "Who_ What_ _A_B_ _C_D_"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := component(tc.in, tc.fallback, 200)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "/")
		})
	}
}

func TestTargetNamesFollowTheTrack(t *testing.T) {
	for _, tc := range []struct {
		name string
		tr   source.Track
		want string
	}{
		{"full", source.Track{Title: "Song", Artist: "Band", Album: "Record", TrackNo: 3}, "Band/Record/03 Song.opus"},
		{"album artist wins", source.Track{Title: "Song", Artist: "Band feat. X", AlbumArtist: "Band", Album: "Record", TrackNo: 12}, "Band/Record/12 Song.opus"},
		{"dots at the end", source.Track{Title: "Wait...", Artist: "R.E.M.", Album: "Where? . ", TrackNo: 1}, "R.E.M_/Where__/01 Wait....opus"},
		{"a long name cut before a dot", source.Track{Title: "S", Artist: strings.Repeat("a", 199) + ".b"}, strings.Repeat("a", 199) + "_/Singles/S.opus"},
		{"no album", source.Track{Title: "Song", Artist: "Band"}, "Band/Singles/Song.opus"},
		{"no artist", source.Track{Title: "Song", Album: "Record", TrackNo: 1}, "Unknown artist/Record/01 Song.opus"},
		{"no title", source.Track{ID: "abc", Artist: "Band", Album: "Record"}, "Band/Record/abc.opus"},
		{"hostile", source.Track{Title: "../../x", Artist: "/etc", Album: "..", TrackNo: 1}, "_etc/Singles/01 .._.._x.opus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, filepath.FromSlash(tc.want), filepath.Join(targetParts(tc.tr, ".opus")...))
		})
	}
}
