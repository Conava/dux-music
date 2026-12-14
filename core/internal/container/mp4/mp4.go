// Package mp4 reads the audio track of an MP4 file: packets, timing and a
// seek index. It handles classic files (sample tables in moov, at the front
// or after mdat) and fragmented ones (moov with mvex, then moof+mdat pairs,
// as DASH delivers them).
package mp4

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"time"
)

var (
	// ErrInvalid marks data that is not valid MP4; the message names the box.
	ErrInvalid = errors.New("invalid MP4 data")
	// ErrNoAudio is returned when the file has no audio track.
	ErrNoAudio = errors.New("mp4: no audio track")
	// ErrIndexAtEnd is returned when the index follows the media data and the
	// input can't seek to it.
	ErrIndexAtEnd = errors.New("the file's index is at its end and the stream can't seek")
	// ErrNotSeekable is returned by Seek on forward-only input.
	ErrNotSeekable = errors.New("mp4: the stream can't seek")
)

const (
	maxMoov        = 32 << 20
	maxMoof        = 16 << 20
	maxSidx        = 4 << 20
	maxSample      = 16 << 20
	maxSamples     = 20_000_000
	maxFragSamples = 1 << 16
	// Forward gaps up to this size are read through instead of seeked, which
	// saves a request on HTTP input.
	smallSkip = 64 << 10
)

// Track describes the audio track.
type Track struct {
	// Codec is "aac", "alac", "opus" or the sample entry's fourcc.
	Codec string
	// Config is the codec setup: the AudioSpecificConfig for aac, the magic
	// cookie for alac, the dOps box for opus. Callers must not modify it.
	Config     []byte
	Timescale  uint32
	SampleRate int
	Channels   int
	// Priming is the number of timescale units to drop from the start and
	// Length the playable length after that, both from the edit list.
	Priming int64
	Length  int64
}

// Packet is one coded audio sample. Time and Duration are in Track.Timescale.
type Packet struct {
	Data     []byte
	Time     int64
	Duration int64
}

// Demuxer reads packets from one audio track. It is not safe for concurrent use.
type Demuxer struct {
	src io.Reader
	rs  io.ReadSeeker
	pos int64
	// top is the offset of the next top-level box, -1 at the end of the input.
	top    int64
	peeked *header

	track Track
	id    uint32
	cl    *classic
	fr    *fragmented
}

// Open parses the index of an MP4 stream. r must be positioned at the start;
// rs is the same stream when it can seek and nil otherwise, and is used for
// all reading when set. It reads ftyp, moov and a sidx that follows moov, and
// nothing of the media data.
func Open(r io.Reader, rs io.ReadSeeker) (*Demuxer, error) {
	d := &Demuxer{rs: rs}
	switch {
	case rs != nil:
		d.src = rs
	case r != nil:
		d.src = r
	default:
		return nil, errors.New("mp4: no input")
	}
	data, err := d.readMoov()
	if err != nil {
		return nil, err
	}
	mv, err := parseMoov(data)
	if err != nil {
		return nil, err
	}
	if mv.audio == nil {
		return nil, ErrNoAudio
	}
	a := mv.audio
	d.id = a.id
	d.track = a.track
	d.track.Priming, d.track.Length = a.edit(mv.movieTS)
	if mv.fragmented {
		if err := d.initFragmented(mv); err != nil {
			return nil, err
		}
		return d, nil
	}
	d.cl = a.tables.build()
	if err := d.cl.start(); err != nil {
		return nil, err
	}
	return d, nil
}

// Track returns the audio track's description.
func (d *Demuxer) Track() Track { return d.track }

// Duration is the playable length, 0 when unknown.
func (d *Demuxer) Duration() time.Duration {
	if d.track.Timescale == 0 || d.track.Length <= 0 {
		return 0
	}
	return time.Duration(rescale(uint64(d.track.Length), d.track.Timescale, uint32(time.Second)))
}

// ReadPacket returns the next packet, or io.EOF after the last whole one.
func (d *Demuxer) ReadPacket() (Packet, error) {
	if d.cl != nil {
		return d.readClassic()
	}
	return d.readFragmented()
}

// Seek positions at the last sample (classic) or fragment (fragmented)
// starting at or before t and returns that position. Times are raw media time,
// the scale of Packet.Time, so the priming is not subtracted.
func (d *Demuxer) Seek(t time.Duration) (time.Duration, error) {
	if d.rs == nil {
		return 0, ErrNotSeekable
	}
	ts := d.track.Timescale
	units := rescale(uint64(max(t, 0)), uint32(time.Second), ts)
	var got int64
	var err error
	if d.cl != nil {
		got, err = d.seekClassic(units)
	} else {
		got, err = d.seekFragmented(units)
	}
	return time.Duration(rescale(uint64(got), ts, uint32(time.Second))), err
}

func invalid(path, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", ErrInvalid, path, fmt.Sprintf(format, args...))
}

// header is a box header read from the stream.
type header struct {
	typ    string
	start  int64
	hdrLen int64
	// end is the offset after the box, -1 when it runs to the end of the input.
	end int64
}

func (h header) payloadLen() int64 {
	if h.end < 0 {
		return -1
	}
	return h.end - h.start - h.hdrLen
}

// readHeader reads the header at d.top and moves d.top past the box.
func (d *Demuxer) readHeader() (header, error) {
	if d.peeked != nil {
		h := *d.peeked
		d.peeked = nil
		return h, nil
	}
	if d.top < 0 {
		return header{}, io.EOF
	}
	if err := d.moveTo(d.top); err != nil {
		return header{}, err
	}
	var b [16]byte
	h := header{start: d.pos, hdrLen: 8}
	if err := d.readFull(b[:8]); err != nil {
		return header{}, err
	}
	h.typ = fourcc(b[4:8])
	size := int64(be32(b[0:4]))
	switch {
	case size == 0:
		h.end = -1
	case size == 1:
		if err := d.readFull(b[8:16]); err != nil {
			return header{}, err
		}
		h.hdrLen = 16
		large := be64(b[8:16])
		if large < 16 || large > 1<<62 {
			return header{}, invalid(h.typ, "size %d", large)
		}
		h.end = h.start + int64(large)
	case size < 8:
		return header{}, invalid(h.typ, "size %d", size)
	default:
		h.end = h.start + size
	}
	d.top = h.end
	return h, nil
}

// readMoov reads top-level boxes up to and including moov.
func (d *Demuxer) readMoov() ([]byte, error) {
	for {
		h, err := d.readHeader()
		if errors.Is(err, io.EOF) {
			return nil, invalid("moov", "box not found")
		}
		if err != nil {
			return nil, err
		}
		switch h.typ {
		case "moov":
			return d.readPayload(h, maxMoov)
		case "mdat":
			if d.rs == nil {
				return nil, ErrIndexAtEnd
			}
		}
	}
}

// readPayload reads a box's payload, failing past limit bytes.
func (d *Demuxer) readPayload(h header, limit int64) ([]byte, error) {
	n := h.payloadLen()
	if n < 0 {
		data, err := io.ReadAll(io.LimitReader(d.src, limit+1))
		d.pos += int64(len(data))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > limit {
			return nil, invalid(h.typ, "larger than %d bytes", limit)
		}
		d.top = -1
		return data, nil
	}
	if n > limit {
		return nil, invalid(h.typ, "%d bytes, over the %d byte limit", n, limit)
	}
	data, err := d.readData(n)
	if errors.Is(err, io.EOF) {
		return nil, invalid(h.typ, "truncated")
	}
	return data, err
}

// readData reads exactly n bytes, io.EOF when the input ends first. It
// allocates as data arrives, so a lying size can't claim memory up front.
func (d *Demuxer) readData(n int64) ([]byte, error) {
	if n <= smallSkip {
		buf := make([]byte, n)
		if err := d.readFull(buf); err != nil {
			return nil, err
		}
		return buf, nil
	}
	var buf bytes.Buffer
	got, err := buf.ReadFrom(io.LimitReader(d.src, n))
	d.pos += got
	if err != nil {
		return nil, err
	}
	if got < n {
		return nil, io.EOF
	}
	return buf.Bytes(), nil
}

func (d *Demuxer) readFull(p []byte) error {
	n, err := io.ReadFull(d.src, p)
	d.pos += int64(n)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return io.EOF
	}
	return err
}

// moveTo positions the stream at off. Backward moves need a seeker.
func (d *Demuxer) moveTo(off int64) error {
	gap := off - d.pos
	switch {
	case gap == 0:
		return nil
	case gap > 0 && (gap <= smallSkip || d.rs == nil):
		n, err := io.CopyN(io.Discard, d.src, gap)
		d.pos += n
		return err
	case d.rs == nil:
		return invalid("mdat", "data at %d lies before the stream position %d", off, d.pos)
	}
	if _, err := d.rs.Seek(off, io.SeekStart); err != nil {
		return err
	}
	d.pos = off
	return nil
}

// readAt reads size bytes of media data at off; a short input ends the track.
func (d *Demuxer) readAt(off int64, size uint32) ([]byte, error) {
	if size > maxSample {
		return nil, invalid("mdat", "sample of %d bytes", size)
	}
	if err := d.moveTo(off); err != nil {
		return nil, err
	}
	return d.readData(int64(size))
}

func (d *Demuxer) seekPositions(off int64) {
	d.peeked = nil
	d.top = off
}
