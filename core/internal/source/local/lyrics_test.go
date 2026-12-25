package local

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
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

// syltBody is the body of a SYLT frame in the given text encoding (1 UTF-16, 3 UTF-8).
func syltBody(encoding byte, entries []syltEntry) []byte {
	str := func(s string) []byte {
		if encoding != 1 {
			return append([]byte(s), 0)
		}
		out := []byte{0xff, 0xfe}
		for _, u := range utf16.Encode([]rune(s)) {
			out = binary.LittleEndian.AppendUint16(out, u)
		}
		return append(out, 0, 0)
	}
	body := []byte{encoding, 'e', 'n', 'g', 2, 1}
	body = append(body, str("")...)
	for _, e := range entries {
		body = append(body, str(e.text)...)
		body = binary.BigEndian.AppendUint32(body, e.ms)
	}
	return body
}

// writeSYLT writes an mp3 with a leading ID3v2 tag of the given version
// holding one SYLT frame.
func writeSYLT(t *testing.T, path string, version byte, body []byte) {
	t.Helper()
	size := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	if version == 4 {
		size = synchsafe(len(body))
	}
	frame := append(append([]byte("SYLT"), size...), 0, 0)
	frame = append(frame, body...)
	tag := append([]byte{'I', 'D', '3', version, 0, 0}, synchsafe(len(frame))...)
	require.NoError(t, os.WriteFile(path, append(append(tag, frame...), mp3Audio()...), 0o644))
}

func line(start float64, text string) duxlyrics.Line {
	return duxlyrics.Line{Start: duxlyrics.Seconds(start), Text: text}
}

func TestFileLyricsFromTags(t *testing.T) {
	lrc := "[00:01.00]one\n[00:02.50]two"
	timed := []duxlyrics.Line{line(1, "one"), line(2.5, "two")}
	for _, c := range []struct {
		name, ext string
		tags      map[string][]string
		synced    []duxlyrics.Line
		plain     string
	}{
		{"plain text in an mp3 USLT frame", "mp3", map[string][]string{"LYRICS": {"first\r\n\r\nsecond"}}, nil, "first\n\nsecond"},
		{"LRC inside an mp3 USLT frame is timed", "mp3", map[string][]string{"LYRICS": {lrc}}, timed, "one\ntwo"},
		{"Vorbis LYRICS", "flac", map[string][]string{"LYRICS": {"first"}}, nil, "first"},
		{"Vorbis UNSYNCEDLYRICS", "ogg", map[string][]string{"UNSYNCEDLYRICS": {"first"}}, nil, "first"},
		{"Vorbis SYNCEDLYRICS goes before plain", "flac", map[string][]string{"LYRICS": {"first"}, "SYNCEDLYRICS": {lrc}}, timed, "one\ntwo"},
		{"MP4 lyrics", "m4a", map[string][]string{"LYRICS": {lrc}}, timed, "one\ntwo"},
		{"control characters and markup go", "flac", map[string][]string{"LYRICS": {"a\x07b\tc <b>bold</b> 1<2"}}, nil, "ab c bold 1<2"},
		{"brackets that are no stamps stay", "mp3", map[string][]string{"LYRICS": {"[Chorus: all]\nla"}}, nil, "[Chorus: all]\nla"},
		{"oversized lyrics are left out", "flac", map[string][]string{"LYRICS": {strings.Repeat("a", duxlyrics.MaxSidecarBytes+1)}}, nil, ""},
		{"no lyrics tag", "flac", map[string][]string{"TITLE": {"x"}}, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a."+c.ext)
			switch c.ext {
			case "mp3":
				require.NoError(t, os.WriteFile(path, mp3Audio(), 0o644))
			default:
				ffmpegMake(t, "-f", "lavfi", "-i", "sine=duration=0.2", path)
			}
			require.NoError(t, taglib.WriteTags(path, c.tags, 0))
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

func TestFileLyricsFromSYLT(t *testing.T) {
	lines := []syltEntry{{"one", 1000}, {"two ☂", 2500}}
	timed := []duxlyrics.Line{line(1, "one"), line(2.5, "two ☂")}
	words := []syltEntry{{"Hel", 1000}, {"lo ", 1200}, {"you", 1500}, {"\nbye", 3000}}
	for _, c := range []struct {
		name    string
		version byte
		body    []byte
		want    []duxlyrics.Line
	}{
		{"v2.3 UTF-16", 3, syltBody(1, lines), timed},
		{"v2.4 UTF-8", 4, syltBody(3, lines), timed},
		{"syllables with newlines make word-timed lines", 4, syltBody(3, words), []duxlyrics.Line{
			{Start: 1, Text: "Hello you", Words: []duxlyrics.Word{{Start: 1, Text: "Hel"}, {Start: 1.2, Text: "lo "}, {Start: 1.5, Text: "you"}}},
			{Start: 3, Text: "bye", Words: []duxlyrics.Word{{Start: 3, Text: "bye"}}},
		}},
		{"a frame cut short keeps the whole entries", 4, syltBody(3, lines)[:len(syltBody(3, lines))-2], []duxlyrics.Line{line(1, "one")}},
		{"a header alone", 4, []byte{3, 'e'}, nil},
		{"stamps that are all zero are no timing", 4, syltBody(3, []syltEntry{{"one", 0}, {"two", 0}}), []duxlyrics.Line{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.mp3")
			writeSYLT(t, path, c.version, c.body)
			got := readLyrics(path)
			if c.want == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			if len(c.want) == 0 {
				assert.Empty(t, got.Synced)
				assert.Equal(t, "one\ntwo", got.Plain)
				return
			}
			assert.Equal(t, c.want, got.Synced)
		})
	}
}

func TestFileLyricsOfBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"empty.mp3":   nil,
		"junk.flac":   []byte("fLaC\x84\xff\xff\xff"),
		"huge.mp3":    append([]byte{'I', 'D', '3', 4, 0, 0, 0x7f, 0x7f, 0x7f, 0x7f}, "SYLT\x7f\x7f\x7f\x7f\x00\x00"...),
		"junk.mp3":    []byte("ID3\x04\x00\x00\x00\x00\x00\x10SYLT\xff\xff\xff\xff\x00\x00abc"),
		"missing.mp3": nil,
	} {
		path := filepath.Join(dir, name)
		if name != "missing.mp3" {
			require.NoError(t, os.WriteFile(path, data, 0o644))
		}
		assert.Nil(t, readLyrics(path), name)
	}
}
