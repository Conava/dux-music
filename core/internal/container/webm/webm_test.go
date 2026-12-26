package webm

// The fixtures in testdata are 0.5 s of stereo Opus, 0.1 s of silence and
// then a 440 Hz tone, 48 kHz. SRC is the source expression shared by all of
// them:
//
//	SRC='aevalsrc=0|0:d=0.1:s=48000[a];sine=f=440:d=0.4:r=48000,aformat=channel_layouts=stereo[b];[a][b]concat=n=2:v=0:a=1[o]'
//	ffmpeg -y -filter_complex "$SRC" -map '[o]' -c:a libopus -b:a 64k -cluster_time_limit 100 tone.webm
//	ffmpeg -y -filter_complex "$SRC" -map '[o]' -c:a libopus -b:a 64k -cluster_time_limit 100 \
//	    -reserve_index_space 200 -cues_to_front 1 tone-cues.webm
//	ffmpeg -y -filter_complex "$SRC" -map '[o]' -c:a libopus -b:a 64k -metadata title="Tone Title" \
//	    -metadata artist="Tone Artist" -metadata album="Tone Album" -metadata album_artist="Tone Album Artist" \
//	    -metadata track=3 -metadata date=2024 -metadata genre=Test tags.mka
//
// tone.webm has its Cues after the clusters, tone-cues.webm before them (the
// layout YouTube serves).

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return b
}

func openBytes(t testing.TB, b []byte) *Demuxer {
	t.Helper()
	d, err := Open(nil, bytes.NewReader(b))
	require.NoError(t, err)
	return d
}

func readAll(t testing.TB, d *Demuxer) []Packet {
	t.Helper()
	var out []Packet
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return out
		}
		require.NoError(t, err)
		out = append(out, p)
	}
}

// removeCues renames the Cues element and its SeekHead entry so the file has
// no index.
func removeCues(t testing.TB, b []byte) []byte {
	t.Helper()
	id := []byte{0x1C, 0x53, 0xBB, 0x6B}
	require.Equal(t, 2, bytes.Count(b, id), "Cues element and its SeekHead entry")
	return bytes.ReplaceAll(b, id, []byte{0x1C, 0x53, 0xBB, 0x6C})
}

func TestOpensBothCueLayouts(t *testing.T) {
	for _, name := range []string{"tone.webm", "tone-cues.webm"} {
		t.Run(name, func(t *testing.T) {
			d := openBytes(t, fixture(t, name))
			tr := d.Track()
			assert.Equal(t, "A_OPUS", tr.CodecID)
			assert.Equal(t, 48000.0, tr.SampleRate)
			assert.Equal(t, 2, tr.Channels)
			assert.Greater(t, tr.CodecDelay, time.Duration(0))
			assert.True(t, bytes.HasPrefix(tr.CodecPrivate, []byte("OpusHead")))
			assert.InDelta(t, 0.5, d.Duration().Seconds(), 0.005)

			pkts := readAll(t, d)
			require.Greater(t, len(pkts), 24)
			assert.Equal(t, time.Duration(0), pkts[0].Time)
			for i := 1; i < len(pkts); i++ {
				assert.Greater(t, pkts[i].Time, pkts[i-1].Time)
			}
			last := pkts[len(pkts)-1]
			assert.InDelta(t, 0.5, (last.Time + last.Duration).Seconds(), 0.02, "packets reach the end")
			assert.InDelta(t, 0.0135, last.DiscardPadding.Seconds(), 0.001, "end trimming of the last packet")
		})
	}
}

func TestSeekLandsOnClusterAtOrBefore(t *testing.T) {
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"cues at the end", fixture(t, "tone.webm")},
		{"cues at the front", fixture(t, "tone-cues.webm")},
		{"no cues, end layout", removeCues(t, fixture(t, "tone.webm"))},
		{"no cues, front layout", removeCues(t, fixture(t, "tone-cues.webm"))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			full := readAll(t, openBytes(t, tt.data))
			d := openBytes(t, tt.data)
			// Twice, and back to the start, to catch state left by a seek.
			for _, target := range []time.Duration{300 * time.Millisecond, 0, 300 * time.Millisecond} {
				got, err := d.Seek(target)
				require.NoError(t, err)
				assert.LessOrEqual(t, got, target)
				assert.Greater(t, got, target-100*time.Millisecond-40*time.Millisecond, "the nearest cluster, not an earlier one")

				rest := readAll(t, d)
				require.NotEmpty(t, rest)
				assert.GreaterOrEqual(t, rest[0].Time, got)
				first := 0
				for first < len(full) && full[first].Time != rest[0].Time {
					first++
				}
				assert.Equal(t, full[first:], rest, "packets continue to the end")
			}
		})
	}
}

func TestForwardOnlyStream(t *testing.T) {
	b := fixture(t, "tone-cues.webm")
	d, err := Open(bytes.NewReader(b), nil)
	require.NoError(t, err)
	_, err = d.Seek(time.Second)
	assert.ErrorIs(t, err, ErrNotSeekable)
	assert.Equal(t, readAll(t, openBytes(t, b)), readAll(t, d))
}

func TestTagsOfMatroskaFile(t *testing.T) {
	d := openBytes(t, fixture(t, "tags.mka"))
	assert.Equal(t, map[string][]string{
		"TITLE":        {"Tone Title"},
		"ARTIST":       {"Tone Artist"},
		"ALBUM":        {"Tone Album"},
		"ALBUM_ARTIST": {"Tone Album Artist"},
		"PART_NUMBER":  {"3"},
		"DATE":         {"2024"},
		"GENRE":        {"Test"},
		"ENCODER":      {"Lavc63.24.100 libopus"},
		"DURATION":     {"00:00:00.508000000"},
	}, d.Tags())
	assert.InDelta(t, 0.5, d.Duration().Seconds(), 0.005)
}

// Hand-built files.

func el(id uint32, body ...[]byte) []byte {
	n := 0
	for _, b := range body {
		n += len(b)
	}
	return append(elHeader(id, int64(n)), bytes.Join(body, nil)...)
}

func idBytes(id uint32) []byte {
	var b []byte
	for v := id; v != 0; v >>= 8 {
		b = append([]byte{byte(v)}, b...)
	}
	return b
}

func vint(v int64) []byte {
	for w := 1; w <= 8; w++ {
		if uint64(v) < 1<<(7*w)-1 {
			out := make([]byte, w)
			for i := w - 1; i >= 0; i-- {
				out[i] = byte(v)
				v >>= 8
			}
			out[0] |= 0x80 >> (w - 1)
			return out
		}
	}
	panic("vint overflow")
}

func elHeader(id uint32, size int64) []byte {
	return append(idBytes(id), vint(size)...)
}

func elUnknown(id uint32, body ...[]byte) []byte {
	h := append(idBytes(id), 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	return append(h, bytes.Join(body, nil)...)
}

func uintEl(id uint32, v uint64) []byte {
	var b []byte
	for ; v != 0; v >>= 8 {
		b = append([]byte{byte(v)}, b...)
	}
	return el(id, b)
}

func uint8El(id uint32, v uint64) []byte {
	return el(id, binary.BigEndian.AppendUint64(nil, v))
}

func floatEl(id uint32, f float64) []byte {
	return el(id, binary.BigEndian.AppendUint64(nil, math.Float64bits(f)))
}

func strEl(id uint32, s string) []byte { return el(id, []byte(s)) }

func ebmlHeader(doc string) []byte { return el(idEBML, strEl(idDocType, doc)) }

func trackEntry(number, uid, typ uint64, extra ...[]byte) []byte {
	return el(idTrackEntry, append([][]byte{
		uintEl(idTrackNumber, number), uintEl(idTrackUID, uid), uintEl(idTrackType, typ),
		strEl(idCodecID, "A_OPUS"),
		el(idAudio, floatEl(idSamplingFreq, 48000), uintEl(idChannels, 2)),
	}, extra...)...)
}

func audioTracks() []byte { return el(idTracks, trackEntry(1, 77, 2)) }

// simpleBlock is a SimpleBlock of track with a timecode relative to its cluster.
func simpleBlock(track uint64, rel int16, lacing byte, payload []byte) []byte {
	b := append(vint(int64(track)), byte(rel>>8), byte(rel), 0x80|lacing<<1)
	return el(idSimpleBlock, b, payload)
}

func cluster(ms uint64, blocks ...[]byte) []byte {
	return el(idCluster, append([][]byte{uintEl(idTimecode, ms)}, blocks...)...)
}

func tagEl(targets []byte, simple ...[2]string) []byte {
	parts := [][]byte{targets}
	for _, s := range simple {
		parts = append(parts, el(idSimpleTag, strEl(idTagName, s[0]), strEl(idTagString, s[1])))
	}
	return el(idTag, parts...)
}

type cuesAt int

const (
	noCues cuesAt = iota
	cuesFront
	cuesEnd
)

// bigFile builds n clusters of 100 ms with five 20 ms packets each and Cues
// where asked. Positions are fixed-width so the index size doesn't depend on
// them.
func bigFile(n int, at cuesAt) []byte {
	var clusters [][]byte
	for i := 0; i < n; i++ {
		var blocks [][]byte
		for j := 0; j < 5; j++ {
			blocks = append(blocks, simpleBlock(1, int16(j*20), 0, bytes.Repeat([]byte{byte(i)}, 20)))
		}
		clusters = append(clusters, cluster(uint64(i*100), blocks...))
	}
	cues := func(offsets []int64) []byte {
		var pts [][]byte
		for i := 0; i < n; i++ {
			off := int64(0)
			if offsets != nil {
				off = offsets[i]
			}
			pts = append(pts, el(idCuePoint, uint8El(idCueTime, uint64(i*100)),
				el(idCueTrackPos, uintEl(idCueTrack, 1), uint8El(idCueCluster, uint64(off)))))
		}
		return el(idCues, pts...)
	}
	info := el(idInfo, floatEl(idDuration, float64(n*100)))
	tracks := audioTracks()
	seekHead := func(cuesPos int64) []byte {
		return el(idSeekHead, el(idSeek, el(idSeekID, idBytes(idCues)), uint8El(idSeekPosition, uint64(cuesPos))))
	}
	prefix := int64(len(seekHead(0)) + len(info) + len(tracks))
	cuesLen := int64(len(cues(nil)))
	pos := prefix
	if at == cuesFront {
		pos += cuesLen
	}
	offsets := make([]int64, n)
	for i, c := range clusters {
		offsets[i] = pos
		pos += int64(len(c))
	}
	var seg [][]byte
	switch at {
	case cuesFront:
		seg = [][]byte{seekHead(prefix), info, tracks, cues(offsets)}
	case cuesEnd:
		seg = [][]byte{seekHead(pos), info, tracks}
	default:
		seg = [][]byte{el(idSeekHead), info, tracks}
	}
	seg = append(seg, clusters...)
	if at == cuesEnd {
		seg = append(seg, cues(offsets))
	}
	return append(ebmlHeader("webm"), el(idSegment, seg...)...)
}

// countingFile records what Open and Seek ask of the stream.
type countingFile struct {
	*bytes.Reader
	read  int64
	seeks int
}

func (c *countingFile) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.read += int64(n)
	return n, err
}

func (c *countingFile) Seek(off int64, whence int) (int64, error) {
	c.seeks++
	return c.Reader.Seek(off, whence)
}

func TestOpenReadsOnlyHeadAndIndex(t *testing.T) {
	for _, tt := range []struct {
		name       string
		at         cuesAt
		maxSeeks   int
		maxReadDiv int64
	}{
		{"cues at the front", cuesFront, 1, 4},
		{"cues at the end", cuesEnd, 3, 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := bigFile(3000, tt.at)
			require.Greater(t, len(data), 4*bufferSize)
			f := &countingFile{Reader: bytes.NewReader(data)}
			d, err := Open(nil, f)
			require.NoError(t, err)
			assert.LessOrEqual(t, f.seeks, tt.maxSeeks, "seeks to restore the position at most")
			assert.Less(t, f.read, int64(len(data))/tt.maxReadDiv, "bytes read at open")

			got, err := d.Seek(150 * time.Second)
			require.NoError(t, err)
			assert.Equal(t, 150*time.Second, got)
			assert.Less(t, f.read, int64(len(data))/2, "a seek through Cues reads no clusters on the way")
			p, err := d.ReadPacket()
			require.NoError(t, err)
			assert.Equal(t, bytes.Repeat([]byte{byte(1500 & 0xFF)}, 20), p.Data)
		})
	}
}

func TestLacing(t *testing.T) {
	frames := [][]byte{[]byte("aaaa"), bytes.Repeat([]byte("b"), 300), []byte("c"), bytes.Repeat([]byte("d"), 7)}
	equal := [][]byte{[]byte("xxxx"), []byte("yyyy"), []byte("zzzz")}
	xiph := append([]byte{3, 4, 255, 45, 1}, bytes.Join(frames, nil)...)
	// EBML: first size 4, then the signed differences +296, -299 (the 2-byte
	// form is offset by 8191).
	ebml := append([]byte{3, 0x84, 0x40 | byte((296+8191)>>8), byte((296 + 8191) & 0xFF), 0x40 | byte((-299+8191)>>8), byte((-299 + 8191) & 0xFF)}, bytes.Join(frames, nil)...)
	fixed := append([]byte{2}, bytes.Join(equal, nil)...)

	for _, tt := range []struct {
		name    string
		lacing  byte
		payload []byte
		want    [][]byte
	}{
		{"xiph", 1, xiph, frames},
		{"ebml", 3, ebml, frames},
		{"fixed", 2, fixed, equal},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := append(ebmlHeader("webm"), el(idSegment, audioTracks(),
				cluster(1000, simpleBlock(1, 5, tt.lacing, tt.payload)))...)
			pkts := readAll(t, openBytes(t, file))
			require.Len(t, pkts, len(tt.want))
			for i, p := range pkts {
				assert.Equal(t, tt.want[i], p.Data)
				assert.Equal(t, 1005*time.Millisecond, p.Time)
			}
		})
	}
}

// An EBML lace whose size differences add up past int64 must be refused, not
// wrap into a slice-bounds panic.
func overflowLace() []byte {
	lace := []byte{254, 0x01, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFE}
	for i := 0; i < 253; i++ {
		lace = append(lace, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFE)
	}
	return append(lace, make([]byte, 10)...)
}

func TestBrokenClustersAreInvalid(t *testing.T) {
	file := func(cluster []byte) []byte {
		return append(ebmlHeader("webm"), el(idSegment, audioTracks(), cluster)...)
	}
	for name, c := range map[string][]byte{
		"a Timecode of nine bytes": el(idCluster, el(idTimecode, make([]byte, 9))),
		"a block cut off":          el(idCluster, uintEl(idTimecode, 0), el(idSimpleBlock, []byte{0x81, 0})),
		"a group's block cut off":  el(idCluster, uintEl(idTimecode, 0), el(idBlockGroup, el(idBlock, []byte{0x81}))),
		"a block of unknown size":  el(idCluster, uintEl(idTimecode, 0), elUnknown(idSimpleBlock)),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := openBytes(t, file(c)).ReadPacket()
			assert.ErrorIs(t, err, ErrInvalid)
		})
	}
	for _, tt := range []struct {
		name    string
		lacing  byte
		payload []byte
	}{
		{"ebml overflow", 3, overflowLace()},
		{"xiph overrun", 1, append([]byte{2, 255, 255, 10}, 5)},
		{"fixed remainder", 2, []byte{2, 1, 2, 3, 4}},
		{"no frame count", 1, nil},
		{"xiph sizes cut off", 1, []byte{2, 255}},
		{"ebml sizes cut off", 3, []byte{2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := append(ebmlHeader("webm"), el(idSegment, audioTracks(),
				cluster(0, simpleBlock(1, 0, tt.lacing, tt.payload)))...)
			_, err := openBytes(t, file).ReadPacket()
			assert.ErrorIs(t, err, ErrInvalid)
		})
	}
}

func TestFailedSeekKeepsReadsFailed(t *testing.T) {
	data := bigFile(3, noCues)
	d := openBytes(t, data)
	// Corrupt the first cluster's ID so the walk finds none and Seek has a
	// stale index entry afterwards.
	d.index = []seekEntry{{ticks: 0, off: 0}}
	d.walked = true
	_, err := d.Seek(0)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = d.ReadPacket()
	assert.ErrorIs(t, err, ErrInvalid)
}

func TestBlocksAndElementKinds(t *testing.T) {
	group := el(idBlockGroup,
		el(idBlock, vint(1), []byte{0, 40, 0}, []byte("grp")),
		uintEl(idBlockDuration, 20),
		el(idDiscardPadding, binary.BigEndian.AppendUint32(nil, 13_500_000)),
		el(0xFB, []byte{0x7F}), // ReferenceBlock, skipped
	)
	other := simpleBlock(2, 0, 0, []byte("other track"))
	want := []Packet{
		{Data: []byte("one"), Time: 100 * time.Millisecond},
		{Data: []byte("grp"), Time: 140 * time.Millisecond, Duration: 20 * time.Millisecond, DiscardPadding: 13_500_000},
		{Data: []byte("two"), Time: 300 * time.Millisecond},
	}
	body := func(unknown bool) []byte {
		c1 := []byte{}
		c1 = append(c1, uintEl(idTimecode, 100)...)
		c1 = append(c1, simpleBlock(1, 0, 0, []byte("one"))...)
		c1 = append(c1, other...)
		c1 = append(c1, group...)
		c2 := append(uintEl(idTimecode, 300), simpleBlock(1, 0, 0, []byte("two"))...)
		if !unknown {
			return el(idSegment, audioTracks(), el(idCluster, c1), el(idCluster, c2))
		}
		return elUnknown(idSegment, audioTracks(), elUnknown(idCluster, c1), elUnknown(idCluster, c2))
	}
	for _, unknown := range []bool{false, true} {
		name := "known sizes"
		if unknown {
			name = "unknown sizes"
		}
		t.Run(name, func(t *testing.T) {
			d := openBytes(t, append(ebmlHeader("matroska"), body(unknown)...))
			assert.Equal(t, want, readAll(t, d))
			if unknown {
				got, err := d.Seek(250 * time.Millisecond)
				require.NoError(t, err)
				assert.Equal(t, 100*time.Millisecond, got, "walk over clusters of unknown size")
				assert.Equal(t, want, readAll(t, d))
			}
		})
	}
}

func TestTagLevels(t *testing.T) {
	album := el(idTargets, uintEl(idTargetType, 50))
	track := el(idTargets, uintEl(idTargetType, 30))
	mine := el(idTargets, uintEl(idTagTrackUID, 77))
	otherTrack := el(idTargets, uintEl(idTagTrackUID, 5))
	chapter := el(idTargets, uintEl(idTagChapterUID, 9))
	long := strings.Repeat("é", maxTagValue) // 2 bytes each
	tags := el(idTags,
		tagEl(album, [2]string{"title", "The Album"}, [2]string{"artist", "Album Artist"}, [2]string{"genre", "Album Genre"}),
		tagEl(nil, [2]string{"Genre", "Segment Genre"}, [2]string{"comment", "a\x00b\x07c\u0085d"}, [2]string{"long", long}),
		tagEl(track, [2]string{"TITLE", "Track Title"}),
		tagEl(mine, [2]string{"artist", "Track Artist"}),
		tagEl(otherTrack, [2]string{"TITLE", "Other Track"}),
		tagEl(chapter, [2]string{"TITLE", "A Chapter"}),
	)
	file := append(ebmlHeader("webm"), el(idSegment, audioTracks(), tags)...)
	got := openBytes(t, file).Tags()

	assert.Equal(t, map[string][]string{
		"ALBUM":   {"The Album"},
		"ARTIST":  {"Track Artist"},
		"GENRE":   {"Segment Genre"},
		"COMMENT": {"abcd"},
		"LONG":    {strings.Repeat("é", maxTagValue/2)},
		"TITLE":   {"Track Title"},
	}, got)
}

func TestTagCount(t *testing.T) {
	var simple [][2]string
	for i := 0; i < 400; i++ {
		simple = append(simple, [2]string{"K", "v"})
	}
	file := append(ebmlHeader("webm"), el(idSegment, audioTracks(), el(idTags, tagEl(nil, simple...)))...)
	assert.Len(t, openBytes(t, file).Tags()["K"], maxTagCount)
}

func TestRejectsBadFiles(t *testing.T) {
	video := el(idTracks, trackEntry(1, 77, 1))
	hugePrivate := el(idTracks, trackEntry(1, 77, 2, el(idCodecPrivate, make([]byte, maxCodecPriv+1))))
	for _, tt := range []struct {
		name string
		data []byte
		want error
	}{
		{"not EBML", []byte("RIFF....WAVEfmt "), ErrInvalid},
		{"empty", nil, ErrInvalid},
		{"other DocType", append(ebmlHeader("avi"), el(idSegment, audioTracks())...), ErrInvalid},
		{"size of nine bytes", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x00, 0, 0, 0, 0, 0, 0, 0, 0}, ErrInvalid},
		{"no tracks", append(ebmlHeader("webm"), el(idSegment)...), ErrInvalid},
		{"no audio track", append(ebmlHeader("webm"), el(idSegment, video)...), ErrNoAudio},
		{"oversized CodecPrivate", append(ebmlHeader("webm"), el(idSegment, hugePrivate)...), ErrInvalid},
		{"child overruns its parent", append(ebmlHeader("webm"), el(idSegment, el(idTracks, []byte{0xAE, 0x7F}))...), ErrInvalid},
		{"header only", ebmlHeader("webm"), ErrInvalid},
		{"no Segment", append(ebmlHeader("webm"), el(idTracks)...), ErrInvalid},
		{"id of five bytes", append(ebmlHeader("webm"), 0x08, 0, 0, 0, 0, 0x81, 0), ErrInvalid},
		{"Tracks of unknown size in a bounded Segment", append(ebmlHeader("webm"), el(idSegment, elUnknown(idTracks))...), ErrInvalid},
		{"TimecodeScale 0", append(ebmlHeader("webm"), el(idSegment, el(idInfo, el(idTimecodeScale, []byte{0})), audioTracks())...), ErrInvalid},
		{"integer of nine bytes", append(ebmlHeader("webm"), el(idSegment, el(idInfo, el(idTimecodeScale, make([]byte, 9))), audioTracks())...), ErrInvalid},
		{"float of five bytes", append(ebmlHeader("webm"), el(idSegment, el(idInfo, el(idDuration, make([]byte, 5))), audioTracks())...), ErrInvalid},
		{"300 channels", append(ebmlHeader("webm"), el(idSegment, el(idTracks, trackEntry(1, 77, 2, el(idAudio, uintEl(idChannels, 300)))))...), ErrInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Open(nil, bytes.NewReader(tt.data))
			assert.ErrorIs(t, err, tt.want)
		})
	}
}

func TestHostileSizesAllocateLittle(t *testing.T) {
	head := append(ebmlHeader("webm"), elHeader(idSegment, 1<<40)...)
	head = append(head, audioTracks()...)
	for _, tt := range []struct {
		name    string
		cluster []byte
		wantErr error
	}{
		{"block claims 16 MiB, stream ends", append(elHeader(idCluster, 1<<40), append(elHeader(idSimpleBlock, maxBlockBody), 1, 2, 3)...), io.EOF},
		{"block claims more than the cap", append(elHeader(idCluster, 1<<40), elHeader(idSimpleBlock, maxBlockBody+1)...), ErrInvalid},
		{"skipped element claims a petabyte", append(elHeader(idCluster, 1<<40), elHeader(0xFA, 1<<50)...), io.EOF},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := openBytes(t, append(append([]byte(nil), head...), tt.cluster...))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := d.ReadPacket()
			runtime.ReadMemStats(&after)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(2<<20))
			_, again := d.ReadPacket()
			assert.Equal(t, err, again, "the error stays")
		})
	}
}

func TestTruncatedFileEndsWithEOF(t *testing.T) {
	full := fixture(t, "tone.webm")
	want := readAll(t, openBytes(t, full))
	for cut := 0; cut < len(full); cut++ {
		d, err := Open(bytes.NewReader(full[:cut]), nil)
		if err != nil {
			continue
		}
		var got []Packet
		for {
			p, err := d.ReadPacket()
			if err != nil {
				require.ErrorIs(t, err, io.EOF, "cut at %d", cut)
				break
			}
			got = append(got, p)
		}
		require.LessOrEqual(t, len(got), len(want))
		for i := range got {
			require.Equal(t, want[i], got[i], "cut at %d, packet %d", cut, i)
		}
	}
}

func FuzzOpen(f *testing.F) {
	for _, name := range []string{"tone.webm", "tone-cues.webm", "tags.mka"} {
		f.Add(fixture(f, name))
	}
	f.Add(bigFile(4, cuesFront))
	f.Add(bigFile(4, cuesEnd))
	f.Add(bigFile(4, noCues))
	f.Add(append(ebmlHeader("webm"), el(idSegment, audioTracks(), cluster(0, simpleBlock(1, 0, 3, overflowLace())))...))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, seekable := range []bool{true, false} {
			var d *Demuxer
			var err error
			if seekable {
				d, err = Open(nil, bytes.NewReader(data))
			} else {
				d, err = Open(bytes.NewReader(data), nil)
			}
			if err != nil {
				continue
			}
			_ = d.Track()
			_ = d.Tags()
			_ = d.Duration()
			for i := 0; i < 10000; i++ {
				if _, err := d.ReadPacket(); err != nil {
					break
				}
			}
			for _, at := range []time.Duration{-time.Second, 0, 300 * time.Millisecond, math.MaxInt64} {
				if _, err := d.Seek(at); err != nil {
					continue
				}
				for i := 0; i < 10000; i++ {
					if _, err := d.ReadPacket(); err != nil {
						break
					}
				}
			}
		}
	})
}

func TestTagsAfterClustersThroughSeekHead(t *testing.T) {
	tracks := audioTracks()
	c := cluster(0, simpleBlock(1, 0, 0, []byte("pkt")))
	tags := el(idTags, tagEl(nil, [2]string{"TITLE", "Late"}))
	seekHead := func(pos int64) []byte {
		return el(idSeekHead, el(idSeek, el(idSeekID, idBytes(idTags)), uint8El(idSeekPosition, uint64(pos))))
	}
	pos := int64(len(seekHead(0)) + len(tracks) + len(c))
	file := append(ebmlHeader("webm"), el(idSegment, seekHead(pos), tracks, c, tags)...)

	d := openBytes(t, file)
	assert.Equal(t, map[string][]string{"TITLE": {"Late"}}, d.Tags())
	assert.Len(t, readAll(t, d), 1, "reading resumes at the first cluster")

	forward, err := Open(bytes.NewReader(file), nil)
	require.NoError(t, err)
	assert.Empty(t, forward.Tags(), "a forward-only stream can't reach them")
}
