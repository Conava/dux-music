package local

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

var audioExts = map[string]bool{
	".flac": true, ".mp3": true, ".ogg": true, ".oga": true, ".opus": true, ".m4a": true, ".mp4": true,
	".aac": true, ".wav": true, ".aif": true, ".aiff": true, ".wv": true, ".ape": true, ".mpc": true,
	".m4b": true, ".webm": true, ".weba": true, ".mka": true,
}

func IsAudio(path string) bool { return audioExts[strings.ToLower(filepath.Ext(path))] }

func hashID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:8])
}

func first(tags map[string][]string, key string) string {
	if v := tags[key]; len(v) > 0 {
		return source.Clean(v[0])
	}
	return ""
}

// leadingInt reads "3", "3/12" and "2024-05-01" as 3, 3 and 2024.
func leadingInt(s string) int {
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if end == 0 {
		return 0
	}
	if end > 0 {
		s = s[:end]
	}
	n, _ := strconv.Atoi(s)
	return n
}

// pictureNo counts from 1 to the front cover among a file's pictures, else to
// the first; 0 without any.
func pictureNo(images []taglib.ImageDesc) int {
	if len(images) == 0 {
		return 0
	}
	return max(slices.IndexFunc(images, func(d taglib.ImageDesc) bool { return d.Type == "Front Cover" }), 0) + 1
}

// readTrack reads tags, duration and ReplayGain values. Files without tags
// still index, named after the file.
func readTrack(path string) (library.IndexedTrack, error) {
	meta, err := readMeta(path)
	if err != nil {
		return library.IndexedTrack{}, err
	}
	tags, props := meta.tags, meta.props
	it := library.IndexedTrack{Path: path, PictureNo: pictureNo(props.Images)}
	t := source.Track{
		Title:       first(tags, taglib.Title),
		Artist:      first(tags, taglib.Artist),
		Album:       first(tags, taglib.Album),
		AlbumArtist: first(tags, taglib.AlbumArtist),
		TrackNo:     leadingInt(first(tags, taglib.TrackNumber)),
		DiscNo:      leadingInt(first(tags, taglib.DiscNumber)),
		Year:        leadingInt(first(tags, taglib.Date)),
		Genre:       strings.Join(cleanAll(tags[taglib.Genre]), "; "),
		Duration:    props.Length.Seconds(),
		Composer:    strings.Join(cleanAll(tags[taglib.Composer]), ", "),
		Format:      formatOf(path),
		Bitrate:     int(props.BitRate),
	}
	it.RGTrack = parseGain(first(tags, "REPLAYGAIN_TRACK_GAIN"))
	it.RGAlbum = parseGain(first(tags, "REPLAYGAIN_ALBUM_GAIN"))
	if t.Title == "" {
		t.Title = source.Clean(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	}
	// A multi-value artist tag shows all its values.
	if v := cleanAll(tags[taglib.Artist]); len(v) > 1 {
		t.Artist = strings.Join(v, ", ")
	}
	if v := cleanAll(tags[taglib.AlbumArtist]); len(v) > 1 {
		t.AlbumArtist = strings.Join(v, ", ")
	}
	if t.Artist == "" {
		t.Artist = strings.Join(cleanAll(tags["ARTISTS"]), ", ")
	}
	if t.Artist == "" {
		t.Artist = "Unknown Artist"
	}
	if t.AlbumArtist == "" {
		t.AlbumArtist = t.Artist
	}
	it.AlbumTagged = t.Album != ""
	if !it.AlbumTagged {
		t.Album = folderAlbum(filepath.Dir(path))
	}
	it.Compilation = leadingInt(first(tags, "COMPILATION")) == 1
	it.ReleaseType = source.ReleaseTypeOf(cleanAll(append(slices.Clone(tags["RELEASETYPE"]), tags["MUSICBRAINZ_ALBUMTYPE"]...)))
	t.OriginalYear = leadingInt(cmp.Or(first(tags, "ORIGINALDATE"), first(tags, "ORIGINALYEAR")))
	t.DiscTitle = cmp.Or(first(tags, "DISCSUBTITLE"), first(tags, "SETSUBTITLE"))
	t.Artists = artistRefs(tags, "ARTISTS", taglib.Artist, t.Artist)
	it.AlbumArtists = artistRefs(tags, "ALBUMARTISTS", taglib.AlbumArtist, t.AlbumArtist)
	it.AlbumArtistTagged = len(cleanAll(tags[taglib.AlbumArtist])) > 0 || len(cleanAll(tags["ALBUMARTISTS"])) > 0
	if !it.AlbumArtistTagged {
		it.AlbumArtists = t.Artists
	}
	t.ArtistID = it.AlbumArtists[0].ID
	if it.AlbumArtistTagged {
		t.AlbumID = albumID(t.AlbumArtist, t.Album, filepath.Dir(path), !it.AlbumTagged)
	} else {
		// Until groupFolder picks the album, an id no grouped album has: its
		// row, cover and artists must not land on a tagged album of that name.
		t.AlbumID = hashID("", filepath.Dir(path), strings.ToLower(t.Album))
	}
	it.Track = t
	return it, nil
}

// albumID is hash(artist, album), lower case: the display string, so albums
// keep their ids (history, playlists) whatever the separators are. Albums
// named after their folder, and Various Artists albums, have the folder in
// the id too, so two of them with the same name stay apart.
func albumID(artist, album, dir string, byFolder bool) string {
	if byFolder {
		return hashID(strings.ToLower(artist), strings.ToLower(album), dir)
	}
	return hashID(strings.ToLower(artist), strings.ToLower(album))
}

// folderAlbum names the album of files without an album tag.
func folderAlbum(dir string) string {
	if name := source.Clean(filepath.Base(dir)); name != "" && name != "." && name != "/" {
		return name
	}
	return source.UnknownAlbum
}

// variousArtists is the album artist of a folder's album whose tracks share
// no artist, or that is tagged as a compilation.
const variousArtists = "Various Artists"

// groupFolder makes the albums of a folder's tracks without an album artist
// tag: one per album title, or one named after the folder for untagged files.
func groupFolder(dir string, tracks []library.FolderTrack) []library.AlbumGroup {
	byTitle := map[string]int{}
	var groups []library.AlbumGroup
	for _, t := range tracks {
		if t.AlbumArtistTagged {
			continue
		}
		key := "\x00"
		if t.AlbumTagged {
			key = strings.ToLower(t.Album)
		}
		i, ok := byTitle[key]
		if !ok {
			i = len(groups)
			byTitle[key] = i
			groups = append(groups, library.AlbumGroup{Name: t.Album})
		}
		groups[i].Tracks = append(groups[i].Tracks, t)
	}
	for i := range groups {
		g := &groups[i]
		byFolder := !g.Tracks[0].AlbumTagged
		if !byFolder {
			g.Name = mostCommon(g.Tracks, func(t library.FolderTrack) string { return t.Album })
		} else {
			g.Name = folderAlbum(dir)
		}
		artist, refs := groupArtist(g.Tracks)
		if artist == "" {
			artist, refs, byFolder = variousArtists, []source.ArtistRef{{ID: artistID(variousArtists), Name: variousArtists}}, true
		}
		g.Artist, g.Artists = artist, refs
		g.ID = albumID(artist, g.Name, dir, byFolder)
	}
	return groups
}

// groupArtist is the album artist of tracks grouped into one album and its
// artist refs; "" when it is Various Artists.
func groupArtist(tracks []library.FolderTrack) (string, []source.ArtistRef) {
	if slices.ContainsFunc(tracks, func(t library.FolderTrack) bool { return t.Compilation }) {
		return "", nil
	}
	first := strings.ToLower(tracks[0].Artist)
	same := !slices.ContainsFunc(tracks, func(t library.FolderTrack) bool { return strings.ToLower(t.Artist) != first })
	if same {
		return tracks[0].Artist, tracks[0].Artists
	}
	for _, ref := range tracks[0].Artists {
		everywhere := !slices.ContainsFunc(tracks, func(t library.FolderTrack) bool {
			return !slices.ContainsFunc(t.Artists, func(r source.ArtistRef) bool { return r.ID == ref.ID })
		})
		if everywhere {
			return ref.Name, []source.ArtistRef{ref}
		}
	}
	if name := leadingArtist(tracks); name != "" {
		for _, t := range tracks {
			for _, r := range t.Artists {
				if strings.EqualFold(r.Name, name) {
					return name, []source.ArtistRef{r}
				}
			}
		}
		return name, []source.ArtistRef{{ID: artistID(name), Name: name}}
	}
	return "", nil
}

// guestSeparators join a lead artist and a guest in one artist string.
var guestSeparators = []string{" feat.", " feat ", " ft.", " ft ", " featuring ", " with ", " & ", ", ", " x "}

// leadingArtist is the longest name every track's artist is, or starts
// with before a guest separator ("Daft Robots" for "Daft Robots feat. X"
// and "Daft Robots"); "" when there is none.
func leadingArtist(tracks []library.FolderTrack) string {
	var candidates []string
	for _, t := range tracks {
		candidates = append(candidates, t.Artist)
		lower := asciiLower(t.Artist)
		for _, sep := range guestSeparators {
			for at := 0; ; {
				i := strings.Index(lower[at:], sep)
				if i < 0 {
					break
				}
				candidates = append(candidates, t.Artist[:at+i])
				at += i + len(sep)
			}
		}
	}
	best := ""
	for _, c := range candidates {
		if len(c) <= len(best) || c == "" {
			continue
		}
		name := strings.ToLower(c)
		leads := !slices.ContainsFunc(tracks, func(t library.FolderTrack) bool {
			a := strings.ToLower(t.Artist)
			return a != name && !slices.ContainsFunc(guestSeparators, func(sep string) bool { return strings.HasPrefix(a, name+sep) })
		})
		if leads {
			best = c
		}
	}
	return best
}

// asciiLower lower-cases A-Z only, so its byte offsets index the original:
// strings.ToLower changes the length of some letters (Ⱥ, İ).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// mostCommon is the value most tracks have, the first track's on a tie.
func mostCommon(tracks []library.FolderTrack, value func(library.FolderTrack) string) string {
	counts := map[string]int{}
	best := value(tracks[0])
	for _, t := range tracks {
		v := value(t)
		counts[v]++
		if counts[v] > counts[best] {
			best = v
		}
	}
	return best
}

func artistID(name string) string { return hashID(strings.ToLower(name)) }

// artistRefs reads a list tag (ARTISTS), else the artist tag's values, else
// the display name; a name is never split. Never empty: display is set.
func artistRefs(tags map[string][]string, listKey, key, display string) []source.ArtistRef {
	names := cleanAll(tags[listKey])
	if len(names) == 0 {
		names = cleanAll(tags[key])
	}
	if len(names) == 0 {
		names = []string{display}
	}
	out := make([]source.ArtistRef, len(names))
	for i, n := range names {
		out[i] = source.ArtistRef{ID: artistID(n), Name: n}
	}
	return out
}

func cleanAll(values []string) []string {
	var out []string
	for _, v := range values {
		if v = source.Clean(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// parseGain reads "-6.48 dB"; nil when absent or not a sane gain.
func parseGain(s string) *float64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "dB"))
	g, err := strconv.ParseFloat(s, 64)
	if err != nil || g < -60 || g > 60 {
		return nil
	}
	return &g
}
