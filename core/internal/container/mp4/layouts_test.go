package mp4

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// desc is one MPEG-4 descriptor.
func desc(tag byte, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	return append([]byte{tag, byte(len(body))}, body...)
}

// esds wraps a decoder config of object type oti; flags add the ES
// descriptor's optional fields.
func esds(oti, flags byte, asc []byte) []byte {
	var optional []byte
	if flags&0x80 != 0 {
		optional = append(optional, 0, 2)
	}
	if flags&0x40 != 0 {
		optional = append(optional, 3, 'u', 'r', 'l')
	}
	if flags&0x20 != 0 {
		optional = append(optional, 0, 3)
	}
	cfg := append([]byte{oti}, make([]byte, 12)...)
	if asc != nil {
		cfg = append(append(cfg, desc(0x06, []byte{2})...), desc(0x05, asc)...)
	}
	return box("esds", u32s(0), desc(0x03, []byte{0, 1, flags}, optional, desc(0x06, []byte{2}), desc(0x04, cfg)))
}

// audioEntry is a sample entry of the given QuickTime version at rate Hz.
func audioEntry(typ string, version, rate int, sub ...[]byte) []byte {
	e := []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, byte(version), 0, 0, 0, 0, 0, 0, 0, 2, 0, 16, 0, 0, 0, 0}
	e = binary.BigEndian.AppendUint32(e, uint32(rate)<<16)
	e = append(e, make([]byte, map[int]int{1: 16, 2: 36}[version])...)
	return box(typ, append([][]byte{e}, sub...)...)
}

// movie describes a one-track file; zero values give a plain classic one.
type movie struct {
	version byte // of mvhd, tkhd and mdhd
	entry   []byte
	edits   [][2]int64 // segment duration and media time
	mvex    []byte
	// classic sample tables are added when samples is set.
	samples int
	scale   uint32
}

func (m movie) moov(mediaAt uint32) []byte {
	entry := m.entry
	if entry == nil {
		entry = audioEntry("mp4a", 0, 44100, esds(0x40, 0, []byte{0x12, 0x10}))
	}
	if m.scale == 0 && m.version != 9 {
		m.scale = 44100
	}
	long := m.version == 1
	num := func(v uint64) []byte {
		if long {
			return u64(v)
		}
		return u32s(uint32(v))
	}
	head := u32s(uint32(m.version) << 24)
	mvhd := box("mvhd", head, num(0), num(0), u32s(m.scale))
	tkhd := box("tkhd", head, num(0), num(0), u32s(1), make([]byte, 72))
	total := uint64(m.samples * 1024)
	mdhd := box("mdhd", head, num(0), num(0), u32s(m.scale), num(total), u32s(0))
	tables := [][]byte{box("stsd", u32s(0, 1), entry)}
	if m.samples > 0 {
		n := uint32(m.samples)
		sizes := make([]uint32, m.samples)
		for i := range sizes {
			sizes[i] = 10
		}
		tables = append(tables, box("stts", u32s(0, 1, n, 1024)), box("stsc", u32s(0, 1, 1, n, 1)),
			box("stsz", u32s(0, 0, n), u32s(sizes...)), box("stco", u32s(0, 1, mediaAt)))
	}
	var edts []byte
	if m.edits != nil {
		list := u32s(uint32(m.version)<<24, uint32(len(m.edits)))
		for _, e := range m.edits {
			list = append(append(append(list, num(uint64(e[0]))...), num(uint64(e[1]))...), u32s(0x10000)...)
		}
		edts = box("edts", box("elst", list))
	}
	hdlr := box("hdlr", u32s(0, 0), []byte("soun"), make([]byte, 13))
	trak := box("trak", tkhd, edts, box("mdia", mdhd, hdlr, box("minf", box("stbl", tables...))))
	video := box("trak", box("mdia", box("hdlr", u32s(0, 0), []byte("vide"), make([]byte, 13))))
	return box("moov", mvhd, video, trak, m.mvex)
}

// file is ftyp, moov and the classic samples in an mdat.
func (m movie) file() []byte {
	moov := m.moov(uint32(len(ftyp) + len(m.moov(0)) + 8))
	media := make([]byte, m.samples*10)
	for i := range media {
		media[i] = byte(i)
	}
	return bytes.Join([][]byte{ftyp, moov, box("mdat", media)}, nil)
}

func TestEveryWayOfWritingATrackReadsTheSame(t *testing.T) {
	asc := []byte{0x12, 0x10}
	aac := func(flags byte) []byte { return esds(0x40, flags, asc) }
	for _, tt := range []struct {
		name  string
		movie movie
		codec string
		rate  int
		// priming and length are in samples.
		priming, length int64
	}{
		{name: "plain", movie: movie{}, codec: "aac", length: 4096},
		{name: "64-bit times", movie: movie{version: 1}, codec: "aac", length: 4096},
		{name: "every optional ES field", movie: movie{entry: audioEntry("mp4a", 0, 44100, aac(0xe0))}, codec: "aac", length: 4096},
		{name: "QuickTime version 1 with the config in wave", movie: movie{entry: audioEntry("mp4a", 1, 44100, box("wave", aac(0)))}, codec: "aac", length: 4096},
		{name: "QuickTime version 2", movie: movie{entry: audioEntry("mp4a", 2, 44100, aac(0))}, codec: "aac", length: 4096},
		{name: "no rate in the entry", movie: movie{entry: audioEntry("mp4a", 0, 0, aac(0))}, codec: "aac", length: 4096},
		{name: "another MPEG-4 codec", movie: movie{entry: audioEntry("mp4a", 0, 44100, esds(0x6b, 0, asc))}, codec: "mp4a", length: 4096},
		{name: "no codec setup", movie: movie{entry: audioEntry("mp4a", 0, 44100)}, codec: "mp4a", length: 4096},
		{name: "a setup that isn't one", movie: movie{entry: audioEntry("mp4a", 0, 44100, box("esds", u32s(0), []byte{9, 9}))}, codec: "mp4a", length: 4096},
		{name: "Opus", movie: movie{entry: audioEntry("Opus", 0, 48000, box("dOps", []byte{0, 2}))}, codec: "opus", rate: 48000, length: 4096},
		{name: "an edit list", movie: movie{edits: [][2]int64{{100, -1}, {2000, 1024}}}, codec: "aac", priming: 1024, length: 2000},
		{name: "a 64-bit edit list", movie: movie{version: 1, edits: [][2]int64{{0, 1024}}}, codec: "aac", priming: 1024, length: 3072},
		{name: "only an empty edit", movie: movie{edits: [][2]int64{{100, -1}}}, codec: "aac", length: 4096},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.movie
			m.samples = 4
			d := open(t, m.file(), true)
			tr := d.Track()
			assert.Equal(t, tt.codec, tr.Codec)
			if tt.rate == 0 {
				tt.rate = 44100
			}
			assert.Equal(t, tt.rate, tr.SampleRate)
			assert.Equal(t, 2, tr.Channels)
			if tt.codec == "aac" {
				assert.Equal(t, asc, tr.Config)
			}
			assert.Equal(t, tt.priming, tr.Priming)
			assert.Equal(t, tt.length, tr.Length)
			pk := readAll(t, d)
			require.Len(t, pk, 4)
			assert.Equal(t, byte(30), pk[3].Data[0])
			got, err := d.Seek(50 * time.Millisecond)
			require.NoError(t, err)
			assert.Equal(t, time.Duration(2048)*time.Second/44100, got)
		})
	}
}

func TestBrokenDescriptionsAreRefused(t *testing.T) {
	good := movie{samples: 4}.file()
	cut := func(typ string, keep int) []byte {
		m := movie{samples: 4}.moov(0)
		at := bytes.Index(m, []byte(typ)) - 4
		size := int(binary.BigEndian.Uint32(m[at:]))
		short := box(typ, m[at+8:at+8+keep])
		// Only the box itself shrinks; a free box keeps the parents' sizes.
		pad := box("free", make([]byte, size-len(short)-8))
		out := append(append(append(bytes.Clone(m[:at]), short...), pad...), m[at+size:]...)
		return append(bytes.Clone(ftyp), out...)
	}
	entry := func(e []byte) []byte { return movie{entry: e, samples: 4}.file() }
	for name, data := range map[string][]byte{
		"no sample entry":                append(bytes.Clone(ftyp), movie{entry: []byte{}}.moov(0)...),
		"short sample entry":             entry(box("mp4a", make([]byte, 12))),
		"aac without its config":         entry(audioEntry("mp4a", 0, 44100, esds(0x40, 0, nil))),
		"short movie header":             cut("mvhd", 4),
		"short track header":             cut("tkhd", 8),
		"short media header":             cut("mdhd", 4),
		"no timescale":                   movie{version: 9, samples: 4}.file(),
		"a sample description too short": cut("stsd", 4),
		"short mehd":                     movie{mvex: box("mvex", box("mehd", []byte{1, 0, 0, 0}))}.file(),
		"short trex":                     movie{mvex: box("mvex", box("trex", u32s(0, 1)))}.file(),
		"cut inside moov":                good[:len(ftyp)+40],
		"moov that never ends":           append(bytes.Clone(ftyp), append(u32s(0), append([]byte("moov"), make([]byte, 33<<20)...)...)...),
		"no moov":                        ftyp,
		"a 64-bit size cut off":          append(bytes.Clone(ftyp), append(u32s(1), "moov"...)...),
		"a size below a header":          append(bytes.Clone(ftyp), append(u32s(4), "free"...)...),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := openBytes(data, true)
			assert.ErrorIs(t, err, ErrInvalid)
		})
	}
}

// Fragments may give their sample sizes, times and places in several ways.
func TestEveryWayOfWritingFragmentsReadsTheSame(t *testing.T) {
	trex := box("trex", u32s(0, 1, 1, 0, 0, 0))
	mvex := func(mehd ...[]byte) []byte {
		return box("mvex", append(mehd, box("trex", u32s(0, 7, 1, 0, 0, 0)), trex)...)
	}
	media := []byte("aaaaaaaaaabbbbbbbbbb")
	// build puts two one-sample fragments after moov; traf makes the i-th
	// one's boxes for media that starts at byte offset at of the file.
	build := func(extra []byte, traf func(i int, moofAt, at uint32) []byte, index func(size int) []byte) []byte {
		head := append(bytes.Clone(ftyp), movie{mvex: extra}.moov(0)...)
		frag := func(i int, start uint32) []byte {
			moof := func(at uint32) []byte { return box("moof", box("traf", traf(i, start, at))) }
			return append(moof(start+uint32(len(moof(0))+8)), box("mdat", media[i*10:(i+1)*10])...)
		}
		var sidx []byte
		if index != nil {
			sidx = index(len(frag(0, 0)))
		}
		out := append(head, sidx...)
		for i := range 2 {
			out = append(out, frag(i, uint32(len(out)))...)
		}
		return out
	}
	tfdt := func(i int) []byte { return box("tfdt", u32s(0, uint32(i*1024))) }
	plain := func(i int, moofAt, at uint32) []byte {
		return append(box("tfhd", u32s(0x20000|0x18, 1, 1024, 10)), append(tfdt(i), box("trun", u32s(1, 1, at-moofAt))...)...)
	}
	for _, tt := range []struct {
		name   string
		data   []byte
		length time.Duration
	}{
		{name: "defaults from tfhd", data: build(mvex(), plain, nil)},
		{name: "a length in mehd", data: build(mvex(box("mehd", u32s(0, 2048))), plain, nil), length: 2048},
		{name: "a 64-bit length in mehd", data: build(mvex(box("mehd", u32s(1<<24), u64(2048))), plain, nil), length: 2048},
		{name: "a base offset, a description index and no tfdt", data: build(mvex(), func(_ int, _, at uint32) []byte {
			return append(box("tfhd", u32s(0x1b, 1), u64(uint64(at)), u32s(1, 1024, 10)), box("trun", u32s(0, 1))...)
		}, nil)},
		{name: "every field per sample", data: build(mvex(), func(i int, moofAt, at uint32) []byte {
			return append(box("tfhd", u32s(0x20000, 1)), append(box("tfdt", u32s(1<<24), u64(uint64(i*1024))),
				box("trun", u32s(0xf05, 1, at-moofAt, 0, 1024, 10, 0, 0))...)...)
		}, nil)},
		{name: "a 64-bit index", length: 2048, data: build(mvex(), plain, func(size int) []byte {
			return box("sidx", u32s(1<<24, 1, 44100), u64(0), u64(0), u32s(2), u32s(uint32(size), 1024, 0, uint32(size), 1024, 0))
		})},
		{name: "an index of another track is ignored", data: build(mvex(), plain, func(int) []byte {
			return box("sidx", u32s(0, 7, 44100, 0, 0, 0))
		})},
		{name: "an index of indexes is ignored", data: build(mvex(), plain, func(int) []byte {
			return box("sidx", u32s(0, 1, 44100, 0, 0, 1, 1<<31|100, 1024, 0))
		})},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, seekable := range []bool{true, false} {
				d := open(t, tt.data, seekable)
				assert.Equal(t, time.Duration(int64(tt.length))*time.Second/44100, d.Duration())
				pk := readAll(t, d)
				require.Len(t, pk, 2, "seekable %v", seekable)
				assert.Equal(t, []byte("bbbbbbbbbb"), pk[1].Data)
				assert.Equal(t, int64(1024), pk[1].Time)
				assert.Equal(t, int64(1024), pk[1].Duration)
				if !seekable {
					continue
				}
				_, err := d.Seek(30 * time.Millisecond)
				require.NoError(t, err)
				p, err := d.ReadPacket()
				require.NoError(t, err)
				assert.Equal(t, pk[1], p)
				_, err = d.ReadPacket()
				assert.ErrorIs(t, err, io.EOF)
			}
		})
	}
}
