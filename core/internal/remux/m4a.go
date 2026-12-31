package remux

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/container/mp4"
)

// ErrNotAAC is returned when the fragmented MP4 holds another codec.
var ErrNotAAC = errors.New("remux: the MP4 audio isn't AAC")

const (
	// maxSamples bounds the sample table kept in memory, about 26 hours of
	// AAC at 44.1 kHz.
	maxSamples = 4_000_000
	// maxTopBoxes bounds the boxes looked at to tell a fragmented file from a
	// classic one.
	maxTopBoxes = 64
)

// FMP4ToM4A rewrites fragmented MP4/AAC (DASH, as YouTube serves it) as a
// classic M4A whose index precedes the media data, which tag editors and
// players expect. It reads src twice, once for the sample table and once for
// the data, and keeps only the table in memory. A file that isn't fragmented
// is copied as it is.
func FMP4ToM4A(dst io.WriteSeeker, src io.ReadSeeker) error {
	frag, err := isFragmented(src)
	if err != nil {
		return err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	d, err := mp4.Open(src, src)
	if err != nil {
		return fmt.Errorf("remux: reading the MP4 file: %w", err)
	}
	if !frag {
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return err
		}
		_, err := io.Copy(dst, src)
		return err
	}
	tr := d.Track()
	switch {
	case tr.Codec != "aac":
		return ErrNotAAC
	case tr.Timescale == 0 || len(tr.Config) < 2 || len(tr.Config) > 64:
		return errors.New("remux: the MP4 audio setup is invalid")
	}
	want, err := d.ScanDuration()
	if err != nil {
		return fmt.Errorf("remux: measuring the MP4 file: %w", err)
	}
	table, err := readTable(d, tr)
	if err != nil {
		return err
	}
	if got := table.playableDur(tr); want > 0 && got < want-shortSlack {
		return fmt.Errorf("remux: the MP4 file ends at %v of %v", got, want)
	}
	if _, err := d.Seek(0); err != nil {
		return fmt.Errorf("remux: rewinding the MP4 file: %w", err)
	}
	return table.write(dst, d, tr)
}

// isFragmented says whether a moof box comes before the media data.
func isFragmented(src io.ReadSeeker) (bool, error) {
	var off int64
	for range maxTopBoxes {
		if _, err := src.Seek(off, io.SeekStart); err != nil {
			return false, err
		}
		var h [16]byte
		if _, err := io.ReadFull(src, h[:8]); err != nil {
			return false, nil
		}
		size := int64(binary.BigEndian.Uint32(h[:4]))
		switch string(h[4:8]) {
		case "moof":
			return true, nil
		case "mdat":
			return false, nil
		}
		switch {
		case size == 0:
			return false, nil
		case size == 1:
			if _, err := io.ReadFull(src, h[8:16]); err != nil {
				return false, nil
			}
			large := binary.BigEndian.Uint64(h[8:16])
			if large < 16 || large > math.MaxInt64/2 {
				return false, errors.New("remux: the MP4 file has an invalid box size")
			}
			size = int64(large)
		case size < 8:
			return false, errors.New("remux: the MP4 file has an invalid box size")
		}
		off += size
	}
	return false, errors.New("remux: the MP4 file has too many boxes before its audio")
}

// sampleTable is what the moov box describes: every sample's size and
// duration, in the track's timescale.
type sampleTable struct {
	sizes []uint32
	durs  []uint32
	bytes int64
	media int64
	// peak is the highest bit rate over a sample, in bits per second.
	peak, maxSize uint32
}

func readTable(d *mp4.Demuxer, tr mp4.Track) (*sampleTable, error) {
	t := &sampleTable{}
	for {
		p, err := d.ReadPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("remux: reading the MP4 audio: %w", err)
		}
		if len(t.sizes) >= maxSamples {
			return nil, fmt.Errorf("remux: the MP4 file has more than %d samples", maxSamples)
		}
		if p.Duration < 0 || p.Duration > math.MaxUint32 {
			return nil, errors.New("remux: the MP4 file has an invalid sample duration")
		}
		size := uint32(len(p.Data))
		t.sizes = append(t.sizes, size)
		t.durs = append(t.durs, uint32(p.Duration))
		t.bytes += int64(size)
		t.media += p.Duration
		t.maxSize = max(t.maxSize, size)
		if p.Duration > 0 {
			t.peak = max(t.peak, uint32(min(int64(size)*8*int64(tr.Timescale)/p.Duration, math.MaxUint32)))
		}
	}
	if len(t.sizes) == 0 {
		return nil, errors.New("remux: the MP4 file holds no audio")
	}
	if t.media > math.MaxUint32 {
		return nil, errors.New("remux: the MP4 audio is too long")
	}
	return t, nil
}

// playable is the length after the priming, in timescale units.
func (t *sampleTable) playable(tr mp4.Track) int64 {
	return max(t.media-tr.Priming, 0)
}

func (t *sampleTable) playableDur(tr mp4.Track) time.Duration {
	return time.Duration(t.playable(tr)) * time.Second / time.Duration(tr.Timescale)
}

// write emits ftyp, moov and mdat, with the samples read again from d.
func (t *sampleTable) write(dst io.Writer, d *mp4.Demuxer, tr mp4.Track) error {
	ftyp := box("ftyp", []byte("M4A "), u32(0), []byte("M4A "), []byte("mp42"), []byte("isom"), u32(0))
	mdatHdr := int64(8)
	if t.bytes+8 > math.MaxUint32 {
		mdatHdr = 16
	}
	var moov []byte
	for co64 := false; ; {
		moov = t.moov(tr, 0, co64)
		dataStart := int64(len(ftyp)+len(moov)) + mdatHdr
		moov = t.moov(tr, dataStart, co64)
		if co64 || dataStart+t.bytes <= math.MaxUint32 {
			break
		}
		co64 = true
	}

	mdat := slices.Concat(u32(uint32(t.bytes+8)), []byte("mdat"))
	if mdatHdr == 16 {
		mdat = slices.Concat(u32(1), []byte("mdat"), u64(uint64(t.bytes+16)))
	}
	w := bufio.NewWriterSize(dst, 64<<10)
	if _, err := w.Write(slices.Concat(ftyp, moov, mdat)); err != nil {
		return err
	}
	for i, size := range t.sizes {
		p, err := d.ReadPacket()
		if err != nil || len(p.Data) != int(size) {
			return fmt.Errorf("remux: the MP4 file changed while it was read (sample %d)", i)
		}
		if _, err := w.Write(p.Data); err != nil {
			return err
		}
	}
	return w.Flush()
}

// moov builds the movie box with chunk offsets counted from dataStart.
func (t *sampleTable) moov(tr mp4.Track, dataStart int64, co64 bool) []byte {
	ts := tr.Timescale
	playable := uint32(t.playable(tr))
	matrix := slices.Concat(u32(0x10000), make([]byte, 12), u32(0x10000), make([]byte, 12), u32(0x40000000))

	mvhd := box("mvhd", u32(0), u32(0), u32(0), u32(ts), u32(playable), u32(0x10000), []byte{1, 0}, make([]byte, 10), matrix, make([]byte, 24), u32(2))
	tkhd := box("tkhd", u32(3), u32(0), u32(0), u32(1), u32(0), u32(playable), make([]byte, 8), []byte{0, 0, 0, 0, 1, 0, 0, 0}, matrix, u32(0), u32(0))
	var edts []byte
	if tr.Priming > 0 {
		elst := box("elst", u32(0), u32(1), u32(playable), u32(uint32(tr.Priming)), u32(0x10000))
		edts = box("edts", elst)
	}
	mdhd := box("mdhd", u32(0), u32(0), u32(0), u32(ts), u32(uint32(t.media)), []byte{0x55, 0xc4, 0, 0})
	hdlr := box("hdlr", u32(0), u32(0), []byte("soun"), make([]byte, 12), []byte("SoundHandler\x00"))
	smhd := box("smhd", u32(0), u32(0))
	dinf := box("dinf", box("dref", u32(0), u32(1), box("url ", u32(1))))
	stbl := box("stbl", t.stsd(tr), t.stts(), t.stsc(ts), t.stsz(), t.chunkOffsets(ts, dataStart, co64))
	minf := box("minf", smhd, dinf, stbl)
	trak := box("trak", tkhd, edts, box("mdia", mdhd, hdlr, minf))
	return box("moov", mvhd, trak)
}

func (t *sampleTable) stsd(tr mp4.Track) []byte {
	rate := uint32(0)
	if tr.SampleRate > 0 && tr.SampleRate < 1<<16 {
		rate = uint32(tr.SampleRate) << 16
	}
	esds := box("esds", u32(0), esDescriptor(tr.Config, t.maxSize, t.peak, t.avgBitrate(tr.Timescale)))
	mp4a := box("mp4a", make([]byte, 6), u16(1), make([]byte, 8), u16(uint16(tr.Channels)), u16(16), u32(0), u32(rate), esds)
	return box("stsd", u32(0), u32(1), mp4a)
}

func (t *sampleTable) avgBitrate(timescale uint32) uint32 {
	if t.media == 0 {
		return 0
	}
	return uint32(min(t.bytes*8*int64(timescale)/t.media, math.MaxUint32))
}

// esDescriptor builds the ES_Descriptor of an MPEG-4 audio track around its
// AudioSpecificConfig.
func esDescriptor(asc []byte, bufSize, maxRate, avgRate uint32) []byte {
	dsi := descriptor(0x05, asc)
	cfg := descriptor(0x04, []byte{0x40, 0x15}, u24(bufSize), u32(maxRate), u32(avgRate), dsi)
	sl := descriptor(0x06, []byte{2})
	return descriptor(0x03, u16(1), []byte{0}, cfg, sl)
}

// descriptor writes a tag and its length in the four-byte form.
func descriptor(tag byte, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	n := len(body)
	out := []byte{tag, 0x80 | byte(n>>21&0x7f), 0x80 | byte(n>>14&0x7f), 0x80 | byte(n>>7&0x7f), byte(n & 0x7f)}
	return append(out, body...)
}

func (t *sampleTable) stts() []byte {
	var runs []byte
	var n uint32
	for i := 0; i < len(t.durs); {
		j := i
		for j < len(t.durs) && t.durs[j] == t.durs[i] {
			j++
		}
		runs = append(runs, u32(uint32(j-i))...)
		runs = append(runs, u32(t.durs[i])...)
		n++
		i = j
	}
	return box("stts", u32(0), u32(n), runs)
}

// chunks splits the samples into runs of about a second.
func (t *sampleTable) chunks(timescale uint32) []int {
	var out []int
	var count int
	var dur uint64
	for _, d := range t.durs {
		count++
		dur += uint64(d)
		if dur >= uint64(timescale) {
			out = append(out, count)
			count, dur = 0, 0
		}
	}
	if count > 0 {
		out = append(out, count)
	}
	return out
}

func (t *sampleTable) stsc(timescale uint32) []byte {
	var runs []byte
	var n uint32
	prev := -1
	for i, c := range t.chunks(timescale) {
		if c == prev {
			continue
		}
		runs = append(runs, u32(uint32(i+1))...)
		runs = append(runs, u32(uint32(c))...)
		runs = append(runs, u32(1)...)
		n++
		prev = c
	}
	return box("stsc", u32(0), u32(n), runs)
}

func (t *sampleTable) stsz() []byte {
	b := make([]byte, 0, 4*len(t.sizes))
	for _, s := range t.sizes {
		b = binary.BigEndian.AppendUint32(b, s)
	}
	return box("stsz", u32(0), u32(0), u32(uint32(len(t.sizes))), b)
}

func (t *sampleTable) chunkOffsets(timescale uint32, dataStart int64, co64 bool) []byte {
	chunks := t.chunks(timescale)
	var b []byte
	off := dataStart
	i := 0
	for _, c := range chunks {
		if co64 {
			b = binary.BigEndian.AppendUint64(b, uint64(off))
		} else {
			b = binary.BigEndian.AppendUint32(b, uint32(off))
		}
		for range c {
			off += int64(t.sizes[i])
			i++
		}
	}
	typ := "stco"
	if co64 {
		typ = "co64"
	}
	return box(typ, u32(0), u32(uint32(len(chunks))), b)
}

func box(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	b := make([]byte, 0, n)
	b = binary.BigEndian.AppendUint32(b, uint32(n))
	b = append(b, typ...)
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func u16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }
func u24(v uint32) []byte { return []byte{byte(v >> 16), byte(v >> 8), byte(v)} }
