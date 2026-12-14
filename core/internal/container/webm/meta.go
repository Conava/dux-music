package webm

import (
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const defaultTimecodeScale = 1_000_000

// seekEntry is a cluster position taken from Cues or found by walking.
type seekEntry struct {
	ticks int64 // cluster time in TimecodeScale units
	off   int64 // absolute offset of the Cluster element
}

type info struct {
	scale    uint64
	duration float64 // in TimecodeScale units, 0 when absent
	title    string
}

func parseInfo(body []byte) (info, error) {
	in := info{scale: defaultTimecodeScale}
	err := eachChild(body, func(id uint32, b []byte) error {
		switch id {
		case idTimecodeScale:
			v, err := parseUint(b)
			if err != nil {
				return err
			}
			if v == 0 {
				return invalid("TimecodeScale is 0")
			}
			in.scale = v
		case idDuration:
			f, err := parseFloat(b)
			if err != nil {
				return err
			}
			if f > 0 && !math.IsInf(f, 0) {
				in.duration = f
			}
		case idTitle:
			in.title = string(b)
		}
		return nil
	})
	return in, err
}

type trackInfo struct {
	Track
	number          uint64
	uid             uint64
	defaultDuration time.Duration
}

// parseTracks returns the first audio track, or nil when there is none.
func parseTracks(body []byte, scale uint64) (*trackInfo, error) {
	var found *trackInfo
	err := eachChild(body, func(id uint32, b []byte) error {
		if id != idTrackEntry || found != nil {
			return nil
		}
		t, isAudio, err := parseTrackEntry(b)
		if err != nil {
			return err
		}
		if isAudio {
			found = t
		}
		return nil
	})
	return found, err
}

func parseTrackEntry(body []byte) (*trackInfo, bool, error) {
	t := &trackInfo{Track: Track{SampleRate: 8000, Channels: 1}}
	var typ uint64
	err := eachChild(body, func(id uint32, b []byte) error {
		var err error
		switch id {
		case idTrackNumber:
			t.number, err = parseUint(b)
		case idTrackUID:
			t.uid, err = parseUint(b)
		case idTrackType:
			typ, err = parseUint(b)
		case idCodecID:
			t.CodecID = cleanString(string(b), 64)
		case idCodecPrivate:
			if len(b) > maxCodecPriv {
				return invalid("CodecPrivate of %d bytes", len(b))
			}
			t.CodecPrivate = append([]byte(nil), b...)
		case idCodecDelay:
			t.CodecDelay, err = nanos(b)
		case idSeekPreRoll:
			t.SeekPreRoll, err = nanos(b)
		case idDefaultDuration:
			t.defaultDuration, err = nanos(b)
		case idAudio:
			err = parseAudio(b, t)
		}
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return t, typ == 2, nil
}

func parseAudio(body []byte, t *trackInfo) error {
	return eachChild(body, func(id uint32, b []byte) error {
		switch id {
		case idSamplingFreq:
			f, err := parseFloat(b)
			if err != nil {
				return err
			}
			if f > 0 && f <= 1e7 {
				t.SampleRate = f
			}
		case idChannels:
			v, err := parseUint(b)
			if err != nil {
				return err
			}
			if v == 0 || v > 255 {
				return invalid("%d audio channels", v)
			}
			t.Channels = int(v)
		}
		return nil
	})
}

// nanos reads a nanosecond count, saturating instead of overflowing.
func nanos(b []byte) (time.Duration, error) {
	v, err := parseUint(b)
	if err != nil {
		return 0, err
	}
	return time.Duration(min(v, math.MaxInt64)), nil
}

// ticksToDuration converts TimecodeScale units to a duration, saturating.
func ticksToDuration(ticks int64, scale uint64) time.Duration {
	if ticks == 0 || scale == 0 {
		return 0
	}
	if scale > math.MaxInt64 {
		return time.Duration(math.MaxInt64)
	}
	s := int64(scale)
	switch {
	case ticks > math.MaxInt64/s:
		return time.Duration(math.MaxInt64)
	case ticks < math.MinInt64/s:
		return time.Duration(math.MinInt64)
	}
	return time.Duration(ticks * s)
}

// parseCues returns the cluster entry points of one track, ordered by time.
func parseCues(body []byte, track uint64) ([]seekEntry, error) {
	var out []seekEntry
	err := eachChild(body, func(id uint32, b []byte) error {
		if id != idCuePoint || len(out) >= maxIndexPoints {
			return nil
		}
		var ticks uint64
		var pos []uint64
		err := eachChild(b, func(id uint32, b []byte) error {
			var err error
			switch id {
			case idCueTime:
				ticks, err = parseUint(b)
			case idCueTrackPos:
				var tr, cl uint64
				var hasCluster bool
				err = eachChild(b, func(id uint32, b []byte) error {
					var err error
					switch id {
					case idCueTrack:
						tr, err = parseUint(b)
					case idCueCluster:
						cl, err = parseUint(b)
						hasCluster = true
					}
					return err
				})
				if err == nil && tr == track && hasCluster {
					pos = append(pos, cl)
				}
			}
			return err
		})
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return nil
		}
		if ticks > math.MaxInt64>>1 || pos[0] > math.MaxInt64>>1 {
			return invalid("cue point out of range")
		}
		out = append(out, seekEntry{ticks: int64(ticks), off: int64(pos[0])})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ticks < out[j].ticks })
	return out, nil
}

type tagLevel int

const (
	levelNone tagLevel = iota
	levelSegment
	levelAlbum
	levelTrack
)

// buildTags merges the tags that describe the audio track. Where a name
// occurs on several levels, the track wins over the segment, and the segment
// over the album. Targets without a TargetTypeValue count as the segment, as
// ffmpeg and most taggers write them; TargetTypeValue 50 is the album, whose
// TITLE becomes ALBUM, and 30 the track.
func buildTags(bodies [][]byte, trackUID uint64, infoTitle string) map[string][]string {
	var buckets [4]map[string][]string
	total := 0
	for _, body := range bodies {
		_ = eachChild(body, func(id uint32, b []byte) error {
			if id == idTag {
				total = addTag(&buckets, b, trackUID, total)
			}
			return nil
		})
	}
	out := map[string][]string{}
	for _, lvl := range []tagLevel{levelAlbum, levelSegment, levelTrack} {
		for k, v := range buckets[lvl] {
			out[k] = v
		}
	}
	if _, ok := out["TITLE"]; !ok {
		if t := cleanString(infoTitle, maxTagValue); t != "" {
			out["TITLE"] = []string{t}
		}
	}
	return out
}

func addTag(buckets *[4]map[string][]string, body []byte, trackUID uint64, total int) int {
	lvl := levelSegment
	var simple [][]byte
	_ = eachChild(body, func(id uint32, b []byte) error {
		switch id {
		case idTargets:
			lvl = targetLevel(b, trackUID)
		case idSimpleTag:
			simple = append(simple, b)
		}
		return nil
	})
	if lvl == levelNone {
		return total
	}
	for _, b := range simple {
		if total >= maxTagCount {
			break
		}
		var name, value string
		_ = eachChild(b, func(id uint32, b []byte) error {
			switch id {
			case idTagName:
				name = strings.ToUpper(cleanString(string(b), 256))
			case idTagString:
				value = cleanString(string(b), maxTagValue)
			}
			return nil
		})
		if name == "" || value == "" {
			continue
		}
		if lvl == levelAlbum && name == "TITLE" {
			name = "ALBUM"
		}
		if buckets[lvl] == nil {
			buckets[lvl] = map[string][]string{}
		}
		buckets[lvl][name] = append(buckets[lvl][name], value)
		total++
	}
	return total
}

func targetLevel(body []byte, trackUID uint64) tagLevel {
	var typeValue uint64
	var hasType, foreign, trackMatch, trackOther bool
	_ = eachChild(body, func(id uint32, b []byte) error {
		v, _ := parseUint(b)
		switch id {
		case idTargetType:
			typeValue, hasType = v, true
		case idTagTrackUID:
			if v != 0 && v == trackUID {
				trackMatch = true
			} else if v != 0 {
				trackOther = true
			}
		case idTagEditionUID, idTagChapterUID, idTagAttachUID:
			foreign = foreign || v != 0
		}
		return nil
	})
	switch {
	case foreign:
		return levelNone
	case trackMatch:
		return levelTrack
	case trackOther:
		return levelNone
	case !hasType:
		return levelSegment
	case typeValue == 50:
		return levelAlbum
	case typeValue == 30:
		return levelTrack
	}
	return levelNone
}

// cleanString drops control characters and invalid UTF-8, trims space and
// cuts the result to max bytes on a rune boundary.
func cleanString(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
