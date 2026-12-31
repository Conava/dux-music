package playlists

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// What Metrolist's playlist files hold beyond plain M3U: a CSV in two
// versions, "#YTM:<id>" lines and markers that say how to split a label.

// WatchURL is the link of a YouTube video, without its id.
const WatchURL = "https://music.youtube.com/watch?v="

const (
	idLine       = "#YTM:"
	titleOnly    = "#METROLIST:TITLE-ONLY"
	artistLength = "#METROLIST:ARTIST-LENGTH:"

	// The last column names the version: newer files hold links, older ones
	// bare video ids.
	csvLinks = "URL"
	csvIDs   = "YouTube Video ID"
)

// csvHeader is the last column of a Metrolist CSV header line, or "".
func csvHeader(data []byte) string {
	first, _, _ := bytes.Cut(data, []byte("\n"))
	fields, err := csv.NewReader(bytes.NewReader(first)).Read()
	if err != nil || len(fields) != 4 || !slices.Equal(fields[:3], []string{"Title", "Artist", "Album"}) {
		return ""
	}
	if fields[3] != csvLinks && fields[3] != csvIDs {
		return ""
	}
	return fields[3]
}

func parseCSV(data []byte, kind string) ([]Entry, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var out []Entry
	for header := true; ; header = false {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("the CSV file can't be read: %w", err)
		}
		if header || len(row) < 4 || row[3] == "" {
			continue
		}
		if len(out) >= maxEntries {
			return out, fmt.Errorf("more than %d entries", maxEntries)
		}
		link := row[3]
		if kind == csvIDs {
			link = WatchURL + link
		} else {
			for i := range row {
				row[i] = unguard(row[i])
			}
			link = row[3]
		}
		out = append(out, Entry{URL: source.Clean(link), Title: source.Clean(row[0]),
			Artist: source.Clean(strings.ReplaceAll(row[1], ";", ", ")), Album: source.Clean(row[2])})
	}
}

// unguard drops the quote Metrolist puts before a cell a spreadsheet would
// take for a formula.
func unguard(s string) string {
	if len(s) > 1 && s[0] == '\'' && strings.IndexByte("=+-@\t\r\n", s[1]) >= 0 {
		return s[1:]
	}
	return s
}

// label says how an #EXTINF title splits into artists and title.
type label struct {
	titleOnly bool
	// artistLen is the artists' length in UTF-16 units; 0 splits at " - ".
	artistLen int
}

func (l *label) read(line string) {
	if line == titleOnly {
		l.titleOnly = true
	}
	if v, ok := strings.CutPrefix(line, artistLength); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			l.artistLen = n
		}
	}
}

// split fills Artist and Title of a link's entry from its label.
func (l label) split(e *Entry) {
	if l.titleOnly || e.Title == "" {
		return
	}
	artist, title, ok := strings.Cut(e.Title, " - ")
	if u := utf16.Encode([]rune(e.Title)); l.artistLen > 0 && l.artistLen < len(u) {
		artist = string(utf16.Decode(u[:l.artistLen]))
		title, ok = strings.CutPrefix(string(utf16.Decode(u[l.artistLen:])), " - ")
	}
	if ok {
		e.Artist, e.Title = strings.ReplaceAll(artist, ";", ", "), title
	}
}
