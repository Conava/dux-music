package local

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"
)

// mp3Audio is a few silent MPEG frames.
func mp3Audio() []byte {
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x64})
	return bytes.Repeat(frame, 8)
}

func synchsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

type syltEntry struct {
	text string
	ms   uint32
}

// syltBody is the body of a SYLT frame in the given text encoding (0 Latin-1,
// 1 UTF-16 with a byte order mark, 2 UTF-16BE, 3 UTF-8).
func syltBody(encoding byte, entries []syltEntry) []byte {
	str := func(s string) []byte {
		switch encoding {
		case 0:
			var out []byte
			for _, r := range s {
				out = append(out, byte(r))
			}
			return append(out, 0)
		case 1, 2:
			var order binary.AppendByteOrder = binary.BigEndian
			var out []byte
			if encoding == 1 {
				order, out = binary.LittleEndian, []byte{0xff, 0xfe}
			}
			for _, u := range utf16.Encode([]rune(s)) {
				out = order.AppendUint16(out, u)
			}
			return append(out, 0, 0)
		}
		return append([]byte(s), 0)
	}
	body := []byte{encoding, 'e', 'n', 'g', 2, 1}
	body = append(body, str("")...)
	for _, e := range entries {
		body = append(body, str(e.text)...)
		body = binary.BigEndian.AppendUint32(body, e.ms)
	}
	return body
}

// id3Frame is one frame of an ID3v2 tag of the given version.
func id3Frame(version byte, id string, format byte, body []byte) []byte {
	if version == 2 {
		n := len(body)
		return append([]byte{id[0], id[1], id[2], byte(n >> 16), byte(n >> 8), byte(n)}, body...)
	}
	size := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	if version == 4 {
		size = synchsafe(len(body))
	}
	return slices.Concat([]byte(id), size, []byte{0, format}, body)
}

// id3File is an mp3 with a leading ID3v2 tag.
func id3File(version, flags byte, tag ...[]byte) []byte {
	all := slices.Concat(tag...)
	if flags&0x80 != 0 {
		all = bytes.ReplaceAll(all, []byte{0xff}, []byte{0xff, 0})
	}
	return slices.Concat([]byte{'I', 'D', '3', version, 0, flags}, synchsafe(len(all)), all, mp3Audio())
}

func line(start float64, text string) duxlyrics.Line {
	return duxlyrics.Line{Start: duxlyrics.Seconds(start), Text: text}
}

func TestFileLyrics(t *testing.T) {
	lrc := "[00:01.00]one\n[00:02.50]two"
	timed := []duxlyrics.Line{line(1, "one"), line(2.5, "two")}
	entries := []syltEntry{{"one", 1000}, {"two é", 2500}}
	latin := []duxlyrics.Line{line(1, "one"), line(2.5, "two é")}
	wide := []syltEntry{{"one", 1000}, {"two ☂", 2500}}
	umbrella := []duxlyrics.Line{line(1, "one"), line(2.5, "two ☂")}
	words := []syltEntry{{"Hel", 1000}, {"lo ", 1200}, {"you", 1500}, {"\nbye", 3000}}

	tagged := func(tags map[string][]string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if filepath.Ext(path) == ".mp3" {
				require.NoError(t, os.WriteFile(path, mp3Audio(), 0o644))
			} else {
				ffmpegMake(t, "-f", "lavfi", "-i", "sine=duration=0.2", path)
			}
			require.NoError(t, taglib.WriteTags(path, tags, 0))
		}
	}
	raw := func(data []byte) func(*testing.T, string) {
		return func(t *testing.T, path string) { require.NoError(t, os.WriteFile(path, data, 0o644)) }
	}
	sylt := func(version byte, body []byte) func(*testing.T, string) {
		return raw(id3File(version, 0, id3Frame(version, "SYLT", 0, body)))
	}
	cut := syltBody(3, entries)

	for _, c := range []struct {
		name, ext string
		write     func(*testing.T, string)
		synced    []duxlyrics.Line
		plain     string // both empty: no lyrics
	}{
		{"plain text in an mp3 USLT frame", "mp3", tagged(map[string][]string{"LYRICS": {"first\r\n\r\nsecond"}}), nil, "first\n\nsecond"},
		{"LRC inside an mp3 USLT frame is timed", "mp3", tagged(map[string][]string{"LYRICS": {lrc}}), timed, "one\ntwo"},
		{"Vorbis LYRICS", "flac", tagged(map[string][]string{"LYRICS": {"first"}}), nil, "first"},
		{"Vorbis UNSYNCEDLYRICS", "ogg", tagged(map[string][]string{"UNSYNCEDLYRICS": {"first"}}), nil, "first"},
		{"Vorbis SYNCEDLYRICS goes before plain", "flac", tagged(map[string][]string{"LYRICS": {"first"}, "SYNCEDLYRICS": {lrc}}), timed, "one\ntwo"},
		{"MP4 lyrics", "m4a", tagged(map[string][]string{"LYRICS": {lrc}}), timed, "one\ntwo"},
		{"control characters and markup go", "flac", tagged(map[string][]string{"LYRICS": {"a\x07b\tc <b>bold</b> 1<2"}}), nil, "ab c bold 1<2"},
		{"brackets that are no stamps stay", "mp3", tagged(map[string][]string{"LYRICS": {"[Chorus: all]\nla"}}), nil, "[Chorus: all]\nla"},
		{"oversized lyrics are left out", "flac", tagged(map[string][]string{"LYRICS": {strings.Repeat("a", duxlyrics.MaxSidecarBytes+1)}}), nil, ""},
		{"no lyrics tag", "flac", tagged(map[string][]string{"TITLE": {"x"}}), nil, ""},

		{"SYLT v2.2 in Latin-1", "mp3", raw(id3File(2, 0, id3Frame(2, "SLT", 0, syltBody(0, entries)))), latin, "one\ntwo é"},
		{"SYLT v2.3 UTF-16", "mp3", sylt(3, syltBody(1, wide)), umbrella, "one\ntwo ☂"},
		{"SYLT v2.4 UTF-16BE", "mp3", sylt(4, syltBody(2, wide)), umbrella, "one\ntwo ☂"},
		{"SYLT v2.4 UTF-8", "mp3", sylt(4, syltBody(3, wide)), umbrella, "one\ntwo ☂"},
		{"an unsynchronised tag", "mp3", raw(id3File(3, 0x80, id3Frame(3, "SYLT", 0, syltBody(1, wide)))), umbrella, "one\ntwo ☂"},
		{"an extended header in v2.3", "mp3", raw(id3File(3, 0x40, []byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0}, id3Frame(3, "SYLT", 0, cut))), latin, "one\ntwo é"},
		{"an extended header in v2.4", "mp3", raw(id3File(4, 0x40, []byte{0, 0, 0, 6, 1, 0}, id3Frame(4, "SYLT", 0, cut))), latin, "one\ntwo é"},
		{"other and compressed frames are passed over", "mp3", raw(id3File(4, 0, id3Frame(4, "TIT2", 0, []byte{3, 'x'}),
			id3Frame(4, "SYLT", 0x08, syltBody(3, []syltEntry{{"packed", 1}})), id3Frame(4, "SYLT", 0x03, slices.Concat([]byte{0, 0, 0, 0}, cut)))), latin, "one\ntwo é"},
		{"syllables with newlines make word-timed lines", "mp3", sylt(4, syltBody(3, words)), []duxlyrics.Line{
			{Start: 1, Text: "Hello you", Words: []duxlyrics.Word{{Start: 1, Text: "Hel"}, {Start: 1.2, Text: "lo "}, {Start: 1.5, Text: "you"}}},
			{Start: 3, Text: "bye", Words: []duxlyrics.Word{{Start: 3, Text: "bye"}}},
		}, "Hello you\nbye"},
		{"a frame cut short keeps the whole entries", "mp3", sylt(4, cut[:len(cut)-2]), []duxlyrics.Line{line(1, "one")}, "one"},
		{"stamps that are all zero are no timing", "mp3", sylt(4, syltBody(3, []syltEntry{{"one", 0}, {"two", 0}})), nil, "one\ntwo"},
		{"a header alone", "mp3", sylt(4, []byte{3, 'e'}), nil, ""},
		{"stamps in MPEG frames", "mp3", sylt(4, []byte{3, 'e', 'n', 'g', 1, 1, 0}), nil, ""},
		{"only empty entries", "mp3", sylt(4, syltBody(3, []syltEntry{{"", 100}})), nil, ""},

		{"an empty file", "mp3", raw(nil), nil, ""},
		{"a broken flac", "flac", raw([]byte("fLaC\x84\xff\xff\xff")), nil, ""},
		{"a tag larger than any", "mp3", raw(append([]byte{'I', 'D', '3', 4, 0, 0, 0x7f, 0x7f, 0x7f, 0x7f}, "SYLT\x7f\x7f\x7f\x7f\x00\x00"...)), nil, ""},
		{"a frame longer than its tag", "mp3", raw([]byte("ID3\x04\x00\x00\x00\x00\x00\x10SYLT\xff\xff\xff\xff\x00\x00abc")), nil, ""},
		{"a missing file", "mp3", func(*testing.T, string) {}, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a."+c.ext)
			c.write(t, path)
			got := readLyrics(path)
			if c.synced == nil && c.plain == "" {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, c.synced, got.Synced)
			assert.Equal(t, c.plain, got.Plain)
		})
	}
}
