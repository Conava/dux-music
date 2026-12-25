package local

import (
	"context"
	"encoding/binary"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
)

// FileLyrics reads the lyrics stored in the track's file; nil when it has none.
func (s *Source) FileLyrics(ctx context.Context, id string) (*duxlyrics.Lyrics, error) {
	path, err := s.StreamURL(ctx, id)
	if err != nil {
		return nil, err
	}
	return readLyrics(path), nil
}

// readLyrics is the best timed lyrics among the file's tags: the ID3 SYLT
// frame, then the text tags, which may hold LRC. A file that can't be read
// has none.
func readLyrics(path string) *duxlyrics.Lyrics {
	var found []*duxlyrics.Lyrics
	if l := readSYLT(path); l != nil {
		found = append(found, l)
	}
	if meta, err := readMeta(path); err == nil {
		for _, text := range lyricTags(meta.tags) {
			if l := textLyrics(text); l != nil {
				found = append(found, l)
			}
		}
	}
	var best *duxlyrics.Lyrics
	for _, l := range found {
		if best == nil || timedness(l) > timedness(best) {
			best = l
		}
	}
	return best
}

func timedness(l *duxlyrics.Lyrics) int {
	switch {
	case slices.ContainsFunc(l.Synced, func(line duxlyrics.Line) bool { return len(line.Words) > 0 }):
		return 2
	case len(l.Synced) > 0:
		return 1
	}
	return 0
}

// lyricTags are the values of the lyrics tags, the timed ones' names first.
// TagLib calls an ID3 USLT frame with a description "LYRICS:<description>".
func lyricTags(tags map[string][]string) []string {
	var out []string
	keys := slices.Sorted(maps.Keys(tags))
	for _, want := range []string{"SYNCEDLYRICS", "LYRICS", "UNSYNCEDLYRICS", "UNSYNCED LYRICS"} {
		for _, key := range keys {
			if name, _, _ := strings.Cut(strings.ToUpper(key), ":"); name == want {
				out = append(out, tags[key]...)
			}
		}
	}
	return out
}

func textLyrics(text string) *duxlyrics.Lyrics {
	if len(text) > duxlyrics.MaxSidecarBytes {
		return nil
	}
	text = strings.ToValidUTF8(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "")
	if parsed, err := duxlyrics.ParseLRC([]byte(text)); err == nil &&
		slices.ContainsFunc(parsed.Synced, func(l duxlyrics.Line) bool { return l.Start > 0 }) {
		for i := range parsed.Synced {
			parsed.Synced[i] = cleanLine(parsed.Synced[i])
		}
		parsed.Plain = cleanText(parsed.Plain)
		return parsed
	}
	if text = cleanText(text); text == "" {
		return nil
	}
	return &duxlyrics.Lyrics{Plain: text}
}

var (
	markupTag  = regexp.MustCompile(`<[A-Za-z/!?][^<>]*>`)
	markupOpen = regexp.MustCompile(`<([A-Za-z/!?])`)
)

// cleanString drops control characters and anything that could open a tag.
func cleanString(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	return markupOpen.ReplaceAllString(markupTag.ReplaceAllString(s, ""), "$1")
}

func cleanText(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(cleanString(l))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func cleanLine(line duxlyrics.Line) duxlyrics.Line {
	if len(line.Words) == 0 {
		line.Text = strings.TrimSpace(cleanString(line.Text))
		return line
	}
	var joined strings.Builder
	for i := range line.Words {
		line.Words[i].Text = cleanString(line.Words[i].Text)
		joined.WriteString(line.Words[i].Text)
	}
	text := joined.String()
	line.Text = text
	// markup split over several words: the line keeps its text and loses the words
	if markupOpen.MatchString(text) {
		line.Text, line.Words = cleanString(text), nil
	}
	return line
}

// maxID3 is far above a tag with several large covers.
const maxID3 = 16 << 20

// readSYLT reads the synchronised lyrics frame of a leading ID3v2 tag, which
// TagLib's tag map leaves out.
func readSYLT(path string) *duxlyrics.Lyrics {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	head := make([]byte, 10)
	if _, err := io.ReadFull(f, head); err != nil || string(head[:3]) != "ID3" {
		return nil
	}
	version, flags, size := head[3], head[5], synchsafeInt(head[6:10])
	if version < 2 || version > 4 || size > maxID3 {
		return nil
	}
	tag, err := io.ReadAll(io.LimitReader(f, int64(size)))
	if err != nil {
		return nil
	}
	if version < 4 && flags&0x80 != 0 {
		tag = resync(tag)
	}
	if version > 2 && flags&0x40 != 0 && len(tag) >= 4 {
		skip := synchsafeInt(tag[:4])
		if version == 3 {
			skip = int(binary.BigEndian.Uint32(tag)) + 4
		}
		if skip < 0 || skip > len(tag) {
			return nil
		}
		tag = tag[skip:]
	}
	idLen, headLen, want := 4, 10, "SYLT"
	if version == 2 {
		idLen, headLen, want = 3, 6, "SLT"
	}
	for len(tag) >= headLen && tag[0] != 0 {
		var n int
		switch version {
		case 2:
			n = int(tag[3])<<16 | int(tag[4])<<8 | int(tag[5])
		case 3:
			n = int(binary.BigEndian.Uint32(tag[4:]))
		case 4:
			n = synchsafeInt(tag[4:8])
		}
		if n <= 0 || n > len(tag)-headLen {
			return nil
		}
		id, body := string(tag[:idLen]), tag[headLen:headLen+n]
		var format byte
		if version > 2 {
			format = tag[9]
		}
		tag = tag[headLen+n:]
		if id != want {
			continue
		}
		// compressed and encrypted frames are left alone
		if version == 3 && format&0xc0 != 0 || version == 4 && format&0x0c != 0 {
			continue
		}
		if version == 4 {
			if format&0x01 != 0 && len(body) >= 4 {
				body = body[4:]
			}
			if format&0x02 != 0 || flags&0x80 != 0 {
				body = resync(body)
			}
		}
		if l := parseSYLT(body); l != nil {
			return l
		}
	}
	return nil
}

func synchsafeInt(b []byte) int {
	return int(b[0]&0x7f)<<21 | int(b[1]&0x7f)<<14 | int(b[2]&0x7f)<<7 | int(b[3]&0x7f)
}

// resync undoes ID3 unsynchronisation, which puts a zero after every 0xff.
func resync(b []byte) []byte {
	return []byte(strings.ReplaceAll(string(b), "\xff\x00", "\xff"))
}

type syltText struct {
	text string
	at   duxlyrics.Seconds
}

// parseSYLT reads a frame timed in milliseconds; the other clock, MPEG
// frames, is all but unused.
func parseSYLT(body []byte) *duxlyrics.Lyrics {
	const header, milliseconds, lastLyricsType = 6, 2, 2
	if len(body) < header || body[0] > 3 || body[4] != milliseconds || body[5] > lastLyricsType {
		return nil
	}
	encoding := body[0]
	_, rest, ok := terminated(encoding, body[header:])
	var entries []syltText
	total := 0
	for ok {
		var text string
		if text, rest, ok = terminated(encoding, rest); !ok || len(rest) < 4 {
			break
		}
		total += len(text)
		if len(entries) >= duxlyrics.MaxWords || total > duxlyrics.MaxSidecarBytes {
			return nil
		}
		entries = append(entries, syltText{text, duxlyrics.Seconds(float64(binary.BigEndian.Uint32(rest)) / 1000)})
		rest = rest[4:]
	}
	return syltLyrics(entries)
}

// terminated splits off the next string of the frame.
func terminated(encoding byte, b []byte) (string, []byte, bool) {
	// 1 is UTF-16 with a byte order mark, 2 UTF-16BE
	if encoding != 1 && encoding != 2 {
		for i, c := range b {
			if c != 0 {
				continue
			}
			text := string(b[:i])
			if encoding == 0 { // Latin-1
				runes := make([]rune, i)
				for j, c := range b[:i] {
					runes[j] = rune(c)
				}
				text = string(runes)
			}
			return strings.ToValidUTF8(text, ""), b[i+1:], true
		}
		return "", nil, false
	}
	var order binary.ByteOrder = binary.BigEndian
	var units []uint16
	for i := 0; i+1 < len(b); i += 2 {
		u := order.Uint16(b[i:])
		switch {
		case u == 0:
			return string(utf16.Decode(units)), b[i+2:], true
		case len(units) == 0 && u == 0xfffe:
			order = binary.LittleEndian
		case len(units) == 0 && u == 0xfeff:
		default:
			units = append(units, u)
		}
	}
	return "", nil, false
}

// syltLyrics makes lines of the entries. Where only some entries begin with a
// newline, they are words or syllables and the newline starts a line;
// otherwise every entry is a line.
func syltLyrics(entries []syltText) *duxlyrics.Lyrics {
	starts := 0
	for i, e := range entries {
		if i > 0 && strings.HasPrefix(e.text, "\n") {
			starts++
		}
	}
	byWord := starts > 0 && starts < len(entries)-1
	var lines []duxlyrics.Line
	for i, e := range entries {
		text := strings.ReplaceAll(strings.Trim(e.text, "\r\n"), "\n", " ")
		if !byWord || i == 0 || strings.HasPrefix(e.text, "\n") {
			lines = append(lines, duxlyrics.Line{Start: e.at})
		}
		line := &lines[len(lines)-1]
		if byWord {
			line.Words = append(line.Words, duxlyrics.Word{Start: e.at, Text: text})
		} else {
			line.Text = text
		}
	}
	if len(lines) == 0 || len(lines) > duxlyrics.MaxLines {
		return nil
	}
	plain := make([]string, len(lines))
	for i := range lines {
		if words := lines[i].Words; len(words) > 0 {
			words[0].Text = strings.TrimLeft(words[0].Text, " ")
			words[len(words)-1].Text = strings.TrimRight(words[len(words)-1].Text, " ")
		}
		lines[i] = cleanLine(lines[i])
		plain[i] = lines[i].Text
	}
	text := strings.TrimSpace(strings.Join(plain, "\n"))
	if text == "" {
		return nil
	}
	if !slices.ContainsFunc(entries, func(e syltText) bool { return e.at > 0 }) {
		return &duxlyrics.Lyrics{Plain: text}
	}
	slices.SortStableFunc(lines, func(a, b duxlyrics.Line) int { return int((a.Start - b.Start) * 1000) })
	return &duxlyrics.Lyrics{Synced: lines, Plain: text}
}
