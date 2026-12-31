package local

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/container/mp4"
	"github.com/duxlabs-dev/dux-music/core/internal/container/webm"
)

// fileMeta is what readTrack and fileDetails take from a file: TagLib's
// answer, or the container packages' where TagLib can't read the file.
type fileMeta struct {
	tags  map[string][]string
	props taglib.Properties
}

func hasExt(path string, exts ...string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range exts {
		if ext == e {
			return true
		}
	}
	return false
}

func isMatroska(path string) bool { return hasExt(path, ".webm", ".weba", ".mka") }

func isMP4(path string) bool { return hasExt(path, ".m4a", ".m4b", ".mp4") }

// readMeta reads tags and properties with TagLib. TagLib can't open Matroska
// and reports no length for fragmented MP4, so those come from the demuxers.
func readMeta(path string) (fileMeta, error) {
	tags, tagErr := taglib.ReadTags(path)
	props, propErr := taglib.ReadProperties(path)
	if tagErr != nil || propErr != nil {
		if isMatroska(path) {
			return readMatroska(path)
		}
		if tagErr != nil {
			return fileMeta{}, tagErr
		}
		return fileMeta{}, propErr
	}
	if props.Length == 0 && isMP4(path) {
		props.Length = mp4Length(path)
	}
	return fileMeta{tags: tags, props: props}, nil
}

// mp4Length is the playable length of an MP4 file, 0 when it can't tell.
func mp4Length(path string) time.Duration {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	d, err := mp4.Open(f, f)
	if err != nil {
		return 0
	}
	length, err := d.ScanDuration()
	if err != nil {
		return 0
	}
	return length
}

// matroskaCodecs names the codec of a track the way TagLib names the inner
// codec of other containers.
var matroskaCodecs = map[string]string{
	"A_OPUS": "opus", "A_VORBIS": "vorbis", "A_AAC": "aac", "A_FLAC": "flac",
	"A_MPEG/L3": "mp3", "A_AC3": "ac3", "A_EAC3": "eac3",
}

// matroskaTagKeys maps Matroska tag names to the TagLib keys readTrack reads.
// The first name present wins.
var matroskaTagKeys = []struct {
	key   string
	names []string
}{
	{taglib.AlbumArtist, []string{"ALBUM_ARTIST", "ALBUMARTIST"}},
	{taglib.TrackNumber, []string{"PART_NUMBER", "TRACKNUMBER", "TRACK"}},
	{taglib.DiscNumber, []string{"DISC", "DISCNUMBER"}},
	{taglib.Date, []string{"DATE_RELEASED", "DATE_RECORDED", "DATE", "YEAR"}},
}

func readMatroska(path string) (fileMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return fileMeta{}, err
	}
	defer f.Close()
	d, err := webm.Open(f, f)
	if err != nil {
		return fileMeta{}, err
	}
	tr := d.Track()
	tags := d.Tags()
	if tags == nil {
		tags = map[string][]string{}
	}
	for _, m := range matroskaTagKeys {
		if len(tags[m.key]) > 0 {
			continue
		}
		for _, n := range m.names {
			if v := tags[n]; len(v) > 0 {
				tags[m.key] = v
				break
			}
		}
	}
	props := taglib.Properties{
		Format:     "matroska",
		InnerCodec: matroskaCodecs[tr.CodecID],
		Length:     d.Duration(),
		Channels:   uint(tr.Channels),
		SampleRate: uint(tr.SampleRate),
	}
	if info, err := f.Stat(); err == nil && props.Length > 0 {
		props.BitRate = uint(float64(info.Size()) * 8 / props.Length.Seconds() / 1000)
	}
	return fileMeta{tags: tags, props: props}, nil
}
