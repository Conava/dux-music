package mp4

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixtures are 0.5 s of stereo 44.1 kHz audio, 0.1 s of silence and then a
// 440 Hz tone, made with ffmpeg (SRC below) in testdata/:
//
//	SRC='aevalsrc=if(lt(t\,0.1)\,0\,0.5*sin(2*PI*440*t)):s=44100:d=0.5:c=stereo'
//	ffmpeg -f lavfi -i "$SRC" -c:a aac -b:a 128k tone.m4a
//	ffmpeg -f lavfi -i "$SRC" -c:a aac -b:a 128k -movflags +faststart tone-fast.m4a
//	ffmpeg -f lavfi -i "$SRC" -c:a aac -b:a 128k -movflags +dash+global_sidx -frag_duration 100000 tone-frag.m4a
//	ffmpeg -f lavfi -i "$SRC" -c:a aac -b:a 128k -movflags +frag_keyframe+empty_moov+default_base_moof -frag_duration 100000 tone-frag-nosidx.m4a
//	ffmpeg -f lavfi -i "$SRC" -c:a alac alac.m4a
var aacFixtures = []string{"tone.m4a", "tone-fast.m4a", "tone-frag.m4a", "tone-frag-nosidx.m4a"}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return b
}

// open opens a fixture with a seeker, or forward-only when seekable is false.
func open(t *testing.T, data []byte, seekable bool) *Demuxer {
	t.Helper()
	d, err := openBytes(data, seekable)
	require.NoError(t, err)
	return d
}

func openBytes(data []byte, seekable bool) (*Demuxer, error) {
	if seekable {
		r := bytes.NewReader(data)
		return Open(r, r)
	}
	return Open(io.MultiReader(bytes.NewReader(data)), nil)
}

func readAll(t *testing.T, d *Demuxer) []Packet {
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

func TestAACFixturesOpenAndDeliverEveryPacket(t *testing.T) {
	var reference [][]byte
	for _, name := range aacFixtures {
		t.Run(name, func(t *testing.T) {
			data := fixture(t, name)
			for _, seekable := range []bool{true, false} {
				if !seekable && name == "tone.m4a" {
					continue
				}
				d := open(t, data, seekable)
				tr := d.Track()
				assert.Equal(t, "aac", tr.Codec)
				assert.GreaterOrEqual(t, len(tr.Config), 2)
				assert.Equal(t, 44100, tr.SampleRate)
				assert.Equal(t, 2, tr.Channels)
				assert.Equal(t, uint32(44100), tr.Timescale)
				if name != "tone-frag-nosidx.m4a" { // nothing in the file says how long it is
					assert.InDelta(t, 0.5, d.Duration().Seconds(), 0.025)
				}
				if name == "tone.m4a" || name == "tone-fast.m4a" {
					assert.Equal(t, int64(1024), tr.Priming)
				}

				pk := readAll(t, d)
				require.NotEmpty(t, pk)
				var next int64
				var payload [][]byte
				for _, p := range pk {
					assert.Equal(t, next, p.Time)
					require.Positive(t, p.Duration)
					next = p.Time + p.Duration
					payload = append(payload, p.Data)
				}
				assert.InDelta(t, 0.5, float64(next)/44100, 0.06)
				// Every layout carries the same encoded frames.
				if reference == nil {
					reference = payload
				}
				assert.Equal(t, reference, payload, "seekable=%v", seekable)
			}
		})
	}
}

// mediaTime converts 44.1 kHz timescale units to a duration.
func mediaTime(units int64) time.Duration { return time.Duration(units) * time.Second / 44100 }

func TestSeekLandsAtOrBeforeAndPacketsContinue(t *testing.T) {
	const target = 300 * time.Millisecond
	for _, name := range aacFixtures {
		t.Run(name, func(t *testing.T) {
			data := fixture(t, name)
			all := readAll(t, open(t, data, true))

			d := open(t, data, true)
			got, err := d.Seek(target)
			require.NoError(t, err)
			assert.LessOrEqual(t, got, target)
			assert.Greater(t, got, target-150*time.Millisecond, "lands within a fragment of the target")
			rest := readAll(t, d)
			require.NotEmpty(t, rest)
			assert.Equal(t, got, mediaTime(rest[0].Time))
			assert.Equal(t, all[len(all)-len(rest):], rest)

			// Seeking back to the start replays everything.
			got, err = d.Seek(0)
			require.NoError(t, err)
			assert.Zero(t, got)
			assert.Equal(t, all, readAll(t, d))

			// Past the end lands on the last unit.
			got, err = d.Seek(1 << 40)
			require.NoError(t, err)
			rest = readAll(t, d)
			require.NotEmpty(t, rest)
			assert.Equal(t, got, mediaTime(rest[0].Time))
			assert.Equal(t, all[len(all)-1], rest[len(rest)-1])

			if name != "tone.m4a" {
				_, err = open(t, data, false).Seek(target)
				assert.ErrorIs(t, err, ErrNotSeekable)
			}
		})
	}
}

func TestIndexAtEndNeedsASeeker(t *testing.T) {
	_, err := openBytes(fixture(t, "tone.m4a"), false)
	assert.ErrorIs(t, err, ErrIndexAtEnd)
}

func TestALACIsReportedAsALAC(t *testing.T) {
	d := open(t, fixture(t, "alac.m4a"), true)
	assert.Equal(t, "alac", d.Track().Codec)
	assert.NotEmpty(t, d.Track().Config)
	assert.NotEmpty(t, readAll(t, d))
}

// countingReader records how far into the file reads reach.
type countingReader struct {
	*bytes.Reader
	maxRead int64
	seeks   int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	pos, _ := c.Reader.Seek(0, io.SeekCurrent)
	c.maxRead = max(c.maxRead, pos)
	return n, err
}

func (c *countingReader) Seek(off int64, whence int) (int64, error) {
	if !(off == 0 && whence == io.SeekCurrent) {
		c.seeks++
	}
	return c.Reader.Seek(off, whence)
}

func TestOpeningAFragmentedFileDoesNotVisitItsFragments(t *testing.T) {
	data := fixture(t, "tone-frag.m4a")
	firstMoof := int64(bytes.Index(data, []byte("moof")) - 4)
	cr := &countingReader{Reader: bytes.NewReader(data)}
	d, err := Open(cr, cr)
	require.NoError(t, err)
	assert.LessOrEqual(t, cr.maxRead, firstMoof)

	// A seek through the sidx goes straight to one fragment.
	cr.seeks = 0
	_, err = d.Seek(300 * time.Millisecond)
	require.NoError(t, err)
	_, err = d.ReadPacket()
	require.NoError(t, err)
	assert.LessOrEqual(t, cr.seeks, 3)
}

// box builds a box from its type and parts.
func box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(out, typ...), body...)
}

func u32s(v ...uint32) []byte {
	var out []byte
	for _, x := range v {
		out = binary.BigEndian.AppendUint32(out, x)
	}
	return out
}

var ftyp = box("ftyp", []byte("M4A \x00\x00\x00\x00"))

// moovBox builds a moov with one 44.1 kHz audio track around the sample
// tables. mdhdDuration is the track's stated length, extra goes after the
// track (mvex) and tail after the last box inside moov.
func moovBox(mdhdDuration uint32, extra, tail []byte, tables ...[]byte) []byte {
	entry := append(make([]byte, 6), 0, 1)
	entry = append(entry, make([]byte, 8)...)
	entry = append(entry, 0, 2, 0, 16, 0, 0, 0, 0, 0xac, 0x44, 0, 0)
	stsd := box("stsd", u32s(0, 1), box("fLaC", entry))
	stbl := box("stbl", append([][]byte{stsd}, tables...)...)
	mdhd := box("mdhd", u32s(0, 0, 0, 44100, mdhdDuration), []byte{0, 0, 0, 0})
	hdlr := box("hdlr", u32s(0, 0), []byte("soun"), make([]byte, 13))
	tkhd := box("tkhd", u32s(0, 0, 0, 1), make([]byte, 72))
	trak := box("trak", tkhd, box("mdia", mdhd, hdlr, box("minf", stbl)))
	return box("moov", trak, extra, tail)
}

// classicFile builds a one-track file around the given sample tables.
func classicFile(tables ...[]byte) []byte {
	return append(bytes.Clone(ftyp), moovBox(44100, nil, nil, tables...)...)
}

// fragFile builds a fragmented file of one moof with one 20-byte-sample run
// described by trun (flags, count and the rest of its fields), after sidx.
func fragFile(sidx []byte, tfdt []byte, trun ...uint32) []byte {
	mvex := box("mvex", box("trex", u32s(0, 1, 1, 0, 0, 0)))
	head := append(bytes.Clone(ftyp), moovBox(0, mvex, nil)...)
	head = append(head, sidx...)
	moof := func(offset uint32) []byte {
		fields := append([]uint32{trun[0], trun[1]}, trun[2:]...)
		if trun[0]&1 != 0 {
			fields = append([]uint32{trun[0], trun[1], offset}, trun[2:]...)
		}
		return box("moof", box("mfhd", u32s(0, 1)), box("traf", box("tfhd", u32s(0x20000, 1)), tfdt, box("trun", u32s(fields...))))
	}
	m := moof(0)
	m = moof(uint32(len(m) + 8))
	return append(append(head, m...), box("mdat", make([]byte, 20))...)
}

func TestHostileInputIsRejectedWithoutPanicking(t *testing.T) {
	stts := box("stts", u32s(0, 1, 4, 1024))
	stscOK := box("stsc", u32s(0, 1, 1, 4, 1))
	stsz := box("stsz", u32s(0, 100, 4), u32s(10, 10, 10, 10))
	stco := box("stco", u32s(0, 1), u32s(1000))
	good := classicFile(stts, stscOK, stsz, stco)
	_, err := openBytes(good, true)
	require.NoError(t, err, "the builder makes a valid file")

	tests := map[string][]byte{
		"stsc first chunk 0":     classicFile(stts, box("stsc", u32s(0, 1, 0, 4, 1)), stsz, stco),
		"stsc decreasing":        classicFile(stts, box("stsc", u32s(0, 3, 1, 2, 1, 3, 2, 1, 2, 2, 1)), stsz, stco),
		"stsc no samples":        classicFile(stts, box("stsc", u32s(0, 1, 1, 0, 1)), stsz, stco),
		"stsz count too large":   classicFile(stts, stscOK, box("stsz", u32s(0, 100, 1<<30)), stco),
		"stsz table too short":   classicFile(stts, stscOK, box("stsz", u32s(0, 0, 1<<20), u32s(1)), stco),
		"stts count too large":   classicFile(box("stts", u32s(0, 1<<30)), stscOK, stsz, stco),
		"stco count too large":   classicFile(stts, stscOK, stsz, box("stco", u32s(0, 1<<30))),
		"box larger than parent": box("moov", box("trak", append(u32s(1<<30), "free"...))),
		"64-bit size too small":  append(u32s(1), append([]byte("moov"), make([]byte, 8)...)...),
		"moov claims 4 GiB":      append(u32s(0xffffffff), "moov"...),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := openBytes(data, true)
			assert.ErrorIs(t, err, ErrInvalid)
			assert.NotPanics(t, func() { _, _ = openBytes(data, false) })
		})
	}
}

func TestChunkOffsetPastTheEndEndsTheTrack(t *testing.T) {
	stts := box("stts", u32s(0, 1, 4, 1024))
	stsc := box("stsc", u32s(0, 1, 1, 4, 1))
	stsz := box("stsz", u32s(0, 100, 4), u32s(10, 10, 10, 10))
	file := classicFile(stts, stsc, stsz, box("stco", u32s(0, 1), u32s(1<<20)))
	d := open(t, file, true)
	_, err := d.ReadPacket()
	assert.ErrorIs(t, err, io.EOF)
}

func TestNoAudioTrack(t *testing.T) {
	_, err := openBytes(append(box("ftyp", []byte("M4A \x00\x00\x00\x00")), box("moov")...), true)
	assert.ErrorIs(t, err, ErrNoAudio)
}

func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// sidxBox builds a version 0 sidx for track 1 whose count field says count
// and which holds refs of (size, duration) pairs.
func sidxBox(firstOffset, count uint32, refs ...uint32) []byte {
	var body []byte
	for i := 0; i+1 < len(refs); i += 2 {
		body = append(body, u32s(refs[i], refs[i+1], 0x90000000)...)
	}
	return box("sidx", u32s(0, 1, 44100, 0, firstOffset, count), body)
}

func TestMalformedFragments(t *testing.T) {
	tfdt := box("tfdt", u32s(0, 0))
	const run = 0x301 // data offset, duration and size per sample
	tests := []struct {
		name    string
		data    []byte
		wantErr error // what reading ends with
		packets int
	}{
		{"valid", fragFile(nil, tfdt, run, 2, 1024, 10, 1024, 10), io.EOF, 2},
		{"count over the cap without fields", fragFile(nil, tfdt, 1, 1<<20), ErrInvalid, 0},
		{"count beyond its entries", fragFile(nil, tfdt, run, 1000, 1024, 10), ErrInvalid, 0},
		{"sample over the limit", fragFile(nil, tfdt, run, 1, 1024, 1<<30), ErrInvalid, 0},
		{"sample beyond the data", fragFile(nil, tfdt, run, 1, 1024, 1000), io.EOF, 0},
		{"tfdt truncated", fragFile(nil, box("tfdt", u32s(0)), run, 1, 1024, 10), ErrInvalid, 0},
		{"tfdt time out of range", fragFile(nil, box("tfdt", u32s(1<<24), u64(1<<63)), run, 1, 1024, 10), ErrInvalid, 0},
		{"sidx claims more references than it holds", fragFile(sidxBox(0, 100), tfdt, run, 2, 1024, 10, 1024, 10), io.EOF, 2},
		{"sidx offset beyond the file", fragFile(sidxBox(1<<30, 1, 100, 1024), tfdt, run, 2, 1024, 10, 1024, 10), io.EOF, 0},
		{"moof over its limit", append(append(bytes.Clone(ftyp), moovBox(0, box("mvex", box("trex", u32s(0, 1, 1, 0, 0, 0))), nil)...), append(u32s(32<<20), "moof"...)...), ErrInvalid, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, seekable := range []bool{true, false} {
				d, err := openBytes(tt.data, seekable)
				require.NoError(t, err)
				n := 0
				for {
					_, err = d.ReadPacket()
					if err != nil {
						break
					}
					n++
				}
				assert.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, tt.packets, n)
			}
		})
	}
}

func TestPackedSampleTablesRead(t *testing.T) {
	stts := box("stts", u32s(0, 1, 4, 1024))
	stsc := box("stsc", u32s(0, 1, 1, 4, 1))
	tests := []struct {
		name  string
		sizes []byte
		want  []int
	}{
		{"stz2 8 bit", box("stz2", u32s(0), []byte{0, 0, 0, 8}, u32s(4), []byte{10, 20, 30, 40}), []int{10, 20, 30, 40}},
		{"stz2 4 bit", box("stz2", u32s(0), []byte{0, 0, 0, 4}, u32s(4), []byte{0x12, 0x34}), []int{1, 2, 3, 4}},
		{"stz2 16 bit", box("stz2", u32s(0), []byte{0, 0, 0, 16}, u32s(4), []byte{0, 5, 0, 6, 0, 7, 1, 0}), []int{5, 6, 7, 256}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			build := func(off uint64) []byte {
				return classicFile(stts, stsc, tt.sizes, box("co64", u32s(0, 1), u64(off)))
			}
			total := 0
			for _, n := range tt.want {
				total += n
			}
			media := make([]byte, total)
			for i := range media {
				media[i] = byte(i + 1)
			}
			file := append(build(uint64(len(build(0))+8)), box("mdat", media)...)
			pk := readAll(t, open(t, file, true))
			require.Len(t, pk, len(tt.want))
			var got []byte
			for i, p := range pk {
				assert.Len(t, p.Data, tt.want[i])
				assert.Equal(t, int64(i)*1024, p.Time)
				got = append(got, p.Data...)
			}
			assert.Equal(t, media, got)
		})
	}
}

func TestZeroPaddingInsideMoov(t *testing.T) {
	stts := box("stts", u32s(0, 1, 4, 1024))
	stsc := box("stsc", u32s(0, 1, 1, 4, 1))
	stsz := box("stsz", u32s(0, 100, 4), u32s(10, 10, 10, 10))
	stco := box("stco", u32s(0, 1), u32s(1000))
	file := func(tail []byte) []byte {
		return append(bytes.Clone(ftyp), moovBox(44100, nil, tail, stts, stsc, stsz, stco)...)
	}
	_, err := openBytes(file([]byte{0, 0, 0, 0}), true)
	assert.NoError(t, err)
	_, err = openBytes(file([]byte{0, 0, 0, 1}), true)
	assert.ErrorIs(t, err, ErrInvalid)
}

func TestScanDurationMeasuresFilesWithoutALength(t *testing.T) {
	data := fixture(t, "tone-frag-nosidx.m4a")
	want := open(t, fixture(t, "tone-frag.m4a"), true).Duration()
	all := readAll(t, open(t, data, true))

	d := open(t, data, true)
	require.Zero(t, d.Duration())
	got, err := d.ScanDuration()
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.Equal(t, got, d.Duration())
	assert.Equal(t, all, readAll(t, d), "reading after the scan starts at the beginning")

	// Mid-stream the scan keeps the place.
	d = open(t, data, true)
	for range 7 {
		_, err = d.ReadPacket()
		require.NoError(t, err)
	}
	_, err = d.ScanDuration()
	require.NoError(t, err)
	assert.Equal(t, all[7:], readAll(t, d))

	_, err = open(t, data, false).ScanDuration()
	assert.ErrorIs(t, err, ErrNotSeekable)

	d = open(t, fixture(t, "tone-fast.m4a"), true)
	got, err = d.ScanDuration()
	require.NoError(t, err)
	assert.Equal(t, d.Duration(), got)
}

func FuzzOpen(f *testing.F) {
	for _, name := range append(aacFixtures, "alac.m4a") {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, seekable := range []bool{true, false} {
			d, err := openBytes(data, seekable)
			if err != nil {
				continue
			}
			for range 2000 {
				if _, err := d.ReadPacket(); err != nil {
					break
				}
			}
			if seekable {
				_, _ = d.Seek(time.Second)
				_, _ = d.ReadPacket()
			}
		}
	})
}
