package saverules

import (
	"bytes"
	"errors"
	"slices"
	"strings"
)

// sniffLen is how much of a file tells its type.
const sniffLen = 512

// fileTypes are the types of audio files a server may name, by what their
// content starts with; the first is the one to use when the server's word
// doesn't fit.
var fileTypes = []struct {
	starts func(head []byte) bool
	types  []string
}{
	{magic("fLaC"), []string{"flac", "fla"}},
	{magic("OggS"), []string{"ogg", "opus", "oga", "spx", "ogx"}},
	// An ID3 tag can come before any of these.
	{magic("ID3"), []string{"mp3", "aac", "flac", "tta", "mpc", "ape", "wv"}},
	{func(b []byte) bool { return len(b) > 8 && bytes.HasPrefix(b[4:], []byte("ftyp")) }, []string{"m4a", "mp4", "m4b", "aac", "alac"}},
	{func(b []byte) bool {
		return bytes.HasPrefix(b, []byte("RIFF")) && len(b) > 12 && string(b[8:12]) == "WAVE"
	}, []string{"wav"}},
	{func(b []byte) bool { return bytes.HasPrefix(b, []byte("FORM")) }, []string{"aiff", "aif", "aifc"}},
	{magic("\x1a\x45\xdf\xa3"), []string{"mka", "webm", "mkv"}},
	{magic("wvPk"), []string{"wv"}},
	{magic("MAC "), []string{"ape"}},
	{magic("TTA"), []string{"tta"}},
	{magic("MP+"), []string{"mpc"}},
	{magic("MPCK"), []string{"mpc"}},
	{magic("DSD "), []string{"dsf"}},
	{magic("FRM8"), []string{"dff"}},
	{magic("\x30\x26\xb2\x75"), []string{"wma", "asf"}},
	// The sync word of MPEG audio, and of AAC without a container.
	{func(b []byte) bool { return len(b) > 1 && b[0] == 0xff && b[1]&0xf6 == 0xf0 }, []string{"aac"}},
	{func(b []byte) bool { return len(b) > 1 && b[0] == 0xff && b[1]&0xe0 == 0xe0 }, []string{"mp3", "mp2", "mp1"}},
}

func magic(s string) func([]byte) bool {
	return func(b []byte) bool { return bytes.HasPrefix(b, []byte(s)) }
}

var errNoAudio = errors.New("the server sent no audio file")

// fileType is the extension for a file that starts with head. The server's
// suffix, which can be a path's or a list, counts only when it names an audio
// type and the content doesn't say otherwise.
func fileType(head []byte, suffix string) (string, error) {
	first, _, _ := strings.Cut(suffix, ",")
	said := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(first), "."))
	known := false
	for _, t := range fileTypes {
		if t.starts(head) {
			if slices.Contains(t.types, said) {
				return "." + said, nil
			}
			return "." + t.types[0], nil
		}
		known = known || slices.Contains(t.types, said)
	}
	// An error can come as text with the status of success.
	if text := bytes.TrimSpace(bytes.TrimPrefix(head, []byte{0xef, 0xbb, 0xbf})); !known || len(text) == 0 || text[0] == '<' || text[0] == '{' {
		return "", errNoAudio
	}
	return "." + said, nil
}
