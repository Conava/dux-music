package playlists

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/unicode"

	"github.com/Conava/dux-music/core/internal/source"
)

// The files of other services: Spotify's account data and CSV lists. They
// name songs instead of pointing at them, so each one is matched afterwards.

const (
	maxImportBytes = 50 << 20
	maxImportLists = 200
	likedSongs     = "Liked songs"
)

// ImportSong is one song as a file names it.
type ImportSong struct {
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album,omitempty"`
	URL      string  `json:"-"`
	Duration float64 `json:"duration,omitempty"`
}

// ImportList is one playlist of a file.
type ImportList struct {
	Name  string
	Songs []ImportSong
}

var (
	errTooLarge = fmt.Errorf("the file is larger than %d MB", maxImportBytes>>20)
	errDamaged  = errors.New("the file is damaged")

	spotifyFile = regexp.MustCompile(`^(?:Playlist\d*|YourLibrary)\.json$`)
)

// importer collects the lists of a file, in its order.
type importer struct {
	lists  []ImportList
	byName map[string]int
}

func (i *importer) add(list string, s ImportSong) error {
	s.Title, s.Artist, s.Album, s.URL = source.Clean(s.Title), source.Clean(s.Artist), source.Clean(s.Album), source.Clean(s.URL)
	if s.Title == "" {
		return nil
	}
	if list = source.Clean(list); list == "" {
		list = likedSongs
	}
	at, ok := i.byName[list]
	if !ok {
		if len(i.lists) >= maxImportLists {
			return fmt.Errorf("more than %d playlists", maxImportLists)
		}
		at = len(i.lists)
		if i.byName == nil {
			i.byName = map[string]int{}
		}
		i.byName[list] = at
		i.lists = append(i.lists, ImportList{Name: list})
	}
	if len(i.lists[at].Songs) >= MaxItems {
		return fmt.Errorf("a playlist holds more than %d songs", MaxItems)
	}
	i.lists[at].Songs = append(i.lists[at].Songs, s)
	return nil
}

func (i *importer) result() ([]ImportList, error) {
	if len(i.lists) == 0 {
		return nil, errors.New("the file holds no songs")
	}
	return i.lists, nil
}

// ReadImport reads another service's export. It returns no lists and no error
// for a file that Import reads: M3U, PLS and Metrolist's.
func ReadImport(file string) ([]ImportList, error) {
	if !filepath.IsAbs(file) {
		return nil, errors.New("the path of the file must be absolute")
	}
	zipped, err := isZip(file)
	if err != nil {
		return nil, err
	}
	if zipped {
		return readArchive(file)
	}
	ext := strings.ToLower(filepath.Ext(file))
	f, err := OpenRegular(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxImportBytes+1))
	if err != nil {
		return nil, err
	}
	// Only the kinds read here have the higher limit; Import has its own.
	if len(data) > maxImportBytes {
		return nil, errTooLarge
	}
	if data, err = decode(data); err != nil {
		return nil, errDamaged
	}
	var out importer
	if ext == ".json" || bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		if err := out.spotify(data); err != nil {
			return nil, err
		}
		return out.result()
	}
	if csvHeader(data) != "" {
		return nil, nil
	}
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	known, err := out.csv(data, name)
	switch {
	case err != nil:
		return nil, err
	case known:
		return out.result()
	case ext == ".csv" || ext == ".tsv":
		return nil, errors.New("the file has no title and artist columns")
	}
	return nil, nil
}

// decode gives the text as UTF-8, from what a byte order mark says it is.
func decode(data []byte) ([]byte, error) {
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		return unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(data)
	}
	return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), nil
}

// readArchive reads the Spotify files of a zip into memory; the other entries
// are left alone, and no entry's path is used for anything.
func readArchive(file string) ([]ImportList, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, errDamaged
	}
	defer z.Close()
	var found []*zip.File
	for _, f := range z.File {
		if spotifyFile.MatchString(path.Base(f.Name)) {
			found = append(found, f)
		}
	}
	// Another app's backup.
	if len(found) == 0 {
		return nil, nil
	}
	// Playlists first, liked songs last, whatever order the zip has.
	slices.SortFunc(found, func(a, b *zip.File) int { return strings.Compare(path.Base(a.Name), path.Base(b.Name)) })
	var out importer
	left := int64(maxImportBytes)
	for _, f := range found {
		r, err := f.Open()
		if err != nil {
			return nil, errDamaged
		}
		// The size an entry declares proves nothing.
		data, err := io.ReadAll(io.LimitReader(r, left+1))
		r.Close()
		switch {
		case int64(len(data)) > left:
			return nil, errTooLarge
		case err != nil:
			return nil, errDamaged
		}
		left -= int64(len(data))
		if data, err = decode(data); err != nil {
			return nil, errDamaged
		}
		if err := out.spotify(data); err != nil {
			return nil, err
		}
	}
	return out.result()
}

type spotifySong struct {
	TrackName  string `json:"trackName"`
	ArtistName string `json:"artistName"`
	AlbumName  string `json:"albumName"`
	URI        string `json:"uri"`
}

func (s spotifySong) song() ImportSong {
	out := ImportSong{Title: s.TrackName, Artist: s.ArtistName, Album: s.AlbumName}
	// A local file in a playlist is only described by its address:
	// spotify:local:artist:album:title:seconds
	if f := strings.Split(s.URI, ":"); out.Title == "" && len(f) == 6 && f[1] == "local" {
		for i := 2; i < 5; i++ {
			f[i], _ = url.QueryUnescape(f[i])
		}
		out.Artist, out.Album, out.Title = f[2], f[3], f[4]
		out.Duration = seconds(f[5], false)
	}
	return out
}

// spotify reads a Playlist*.json or YourLibrary.json.
func (i *importer) spotify(data []byte) error {
	var doc struct {
		Playlists []struct {
			Name  string `json:"name"`
			Items []struct {
				Track      *spotifySong `json:"track"`
				LocalTrack *spotifySong `json:"localTrack"`
			} `json:"items"`
		} `json:"playlists"`
		Tracks []struct {
			Artist string `json:"artist"`
			Album  string `json:"album"`
			Track  string `json:"track"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return errDamaged
	}
	for _, p := range doc.Playlists {
		name := p.Name
		if source.Clean(name) == "" {
			name = "Playlist"
		}
		for _, it := range p.Items {
			s := it.Track
			if s == nil {
				s = it.LocalTrack
			}
			if s == nil {
				continue
			}
			if err := i.add(name, s.song()); err != nil {
				return err
			}
		}
	}
	for _, t := range doc.Tracks {
		if err := i.add(likedSongs, ImportSong{Title: t.Track, Artist: t.Artist, Album: t.Album}); err != nil {
			return err
		}
	}
	return nil
}

// Column names, lower case, of the lists that are known and of any that says
// what it holds. The first of a kind wins.
var columns = map[string][]string{
	"title":    {"track name", "title", "song", "song name", "track title", "trackname", "track", "titel", "name"},
	"artist":   {"artist name(s)", "artist name", "artist", "artists", "interpret", "künstler"},
	"album":    {"album name", "album"},
	"duration": {"duration (ms)", "duration_ms", "duration", "length", "track duration", "dauer"},
	"list":     {"playlist name", "playlist"},
	"type":     {"type"},
	"url":      {"url", "link", "track url"},
}

// header says which column holds what; ok with a title and an artist.
func header(row []string) (at map[string]int, ok bool) {
	names := map[string]int{}
	for i, h := range row {
		h = strings.ToLower(strings.TrimSpace(h))
		if _, taken := names[h]; !taken {
			names[h] = i
		}
	}
	at = map[string]int{}
	for kind, known := range columns {
		for _, n := range known {
			if i, found := names[n]; found {
				at[kind] = i
				break
			}
		}
	}
	_, title := at["title"]
	_, artist := at["artist"]
	return at, title && artist
}

// csv reads a list with a header line; known is false for a file without one.
func (i *importer) csv(data []byte, name string) (known bool, err error) {
	first, _, _ := bytes.Cut(data, []byte("\n"))
	var comma rune
	var at map[string]int
	for _, c := range []rune{',', ';', '\t'} {
		r := csv.NewReader(bytes.NewReader(first))
		r.Comma, r.LazyQuotes = c, true
		if row, err := r.Read(); err == nil {
			if found, ok := header(row); ok && len(found) > len(at) {
				comma, at = c, found
			}
		}
	}
	if at == nil {
		return false, nil
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma, r.LazyQuotes, r.FieldsPerRecord, r.ReuseRecord = comma, true, -1, true
	names, err := r.Read()
	if err != nil {
		return true, errDamaged
	}
	names = slices.Clone(names)
	// The column's name says so when lengths are in milliseconds.
	ms := false
	if n, ok := at["duration"]; ok {
		ms = strings.Contains(strings.ToLower(names[n]), "ms")
	}
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return true, nil
		}
		if err != nil {
			return true, errDamaged
		}
		cell := func(kind string) string {
			if n, ok := at[kind]; ok && n < len(row) {
				return unguard(row[n])
			}
			return ""
		}
		// A library export lists followed artists and saved albums as rows too.
		if k := strings.ToLower(cell("type")); k == "artist" || k == "album" {
			continue
		}
		list := cell("list")
		if list == "" {
			list = name
		}
		s := ImportSong{Title: cell("title"), Artist: cell("artist"), Album: cell("album"), URL: cell("url"),
			Duration: seconds(cell("duration"), ms)}
		if err := i.add(list, s); err != nil {
			return true, err
		}
	}
}

// seconds reads a length: milliseconds, seconds or m:ss. 0 is unknown.
func seconds(s string, ms bool) float64 {
	total := 0.0
	for _, part := range strings.Split(strings.TrimSpace(s), ":") {
		n, err := strconv.ParseFloat(part, 64)
		// NaN fails both comparisons.
		if err != nil || !(n >= 0 && n < 1e9) {
			return 0
		}
		total = total*60 + n
	}
	// No song runs for three hours, so a number that large is milliseconds.
	if ms || total > 10_000 {
		total /= 1000
	}
	return total
}
