package webm

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
)

// Element IDs, with their length marker bits kept as in the spec.
const (
	idEBML            = 0x1A45DFA3
	idDocType         = 0x4282
	idSegment         = 0x18538067
	idSeekHead        = 0x114D9B74
	idSeek            = 0x4DBB
	idSeekID          = 0x53AB
	idSeekPosition    = 0x53AC
	idInfo            = 0x1549A966
	idTimecodeScale   = 0x2AD7B1
	idDuration        = 0x4489
	idTitle           = 0x7BA9
	idTracks          = 0x1654AE6B
	idTrackEntry      = 0xAE
	idTrackNumber     = 0xD7
	idTrackUID        = 0x73C5
	idTrackType       = 0x83
	idCodecID         = 0x86
	idCodecPrivate    = 0x63A2
	idCodecDelay      = 0x56AA
	idSeekPreRoll     = 0x56BB
	idDefaultDuration = 0x23E383
	idAudio           = 0xE1
	idSamplingFreq    = 0xB5
	idChannels        = 0x9F
	idCues            = 0x1C53BB6B
	idCuePoint        = 0xBB
	idCueTime         = 0xB3
	idCueTrackPos     = 0xB7
	idCueTrack        = 0xF7
	idCueCluster      = 0xF1
	idCluster         = 0x1F43B675
	idTimecode        = 0xE7
	idSimpleBlock     = 0xA3
	idBlockGroup      = 0xA0
	idBlock           = 0xA1
	idBlockDuration   = 0x9B
	idDiscardPadding  = 0x75A2
	idTags            = 0x1254C367
	idTag             = 0x7373
	idTargets         = 0x63C0
	idTargetType      = 0x68CA
	idTagTrackUID     = 0x63C5
	idTagEditionUID   = 0x63C9
	idTagChapterUID   = 0x63C4
	idTagAttachUID    = 0x63C6
	idSimpleTag       = 0x67C8
	idTagName         = 0x45A3
	idTagString       = 0x4487
)

// Largest element bodies read into memory; anything bigger is refused or
// ignored before it is allocated.
const (
	maxHeaderBody  = 4 << 10
	maxSmallBody   = 64 << 10
	maxTracksBody  = 1 << 20
	maxIndexBody   = 4 << 20
	maxBlockBody   = 16 << 20
	maxCodecPriv   = 64 << 10
	maxTagValue    = 4 << 10
	maxTagCount    = 256
	maxIndexPoints = 1 << 20
	// Skips longer than this seek instead of reading through the bytes.
	seekThreshold = 64 << 10
	bufferSize    = 32 << 10
)

type header struct {
	id      uint32
	size    int64
	unknown bool
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// vintWidth is the byte length of a variable-length integer from its first
// byte, 0 when the byte is zero (a width over 8).
func vintWidth(b byte) int {
	for i := 0; i < 8; i++ {
		if b&(0x80>>i) != 0 {
			return i + 1
		}
	}
	return 0
}

// decodeSize reads a size vint from the front of b. unknown reports the
// reserved all-ones value.
func decodeSize(b []byte) (v int64, n int, unknown bool, err error) {
	if len(b) == 0 {
		return 0, 0, false, io.ErrUnexpectedEOF
	}
	n = vintWidth(b[0])
	if n == 0 {
		return 0, 0, false, invalid("size wider than 8 bytes")
	}
	if len(b) < n {
		return 0, 0, false, io.ErrUnexpectedEOF
	}
	u := uint64(b[0]) & (0xFF >> n)
	allOnes := u == 0xFF>>n
	for _, c := range b[1:n] {
		u = u<<8 | uint64(c)
		allOnes = allOnes && c == 0xFF
	}
	if allOnes {
		return -1, n, true, nil
	}
	return int64(u), n, false, nil
}

func decodeID(b []byte) (id uint32, n int, err error) {
	if len(b) == 0 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	n = vintWidth(b[0])
	if n == 0 || n > 4 {
		return 0, 0, invalid("element id wider than 4 bytes")
	}
	if len(b) < n {
		return 0, 0, io.ErrUnexpectedEOF
	}
	for _, c := range b[:n] {
		id = id<<8 | uint32(c)
	}
	return id, n, nil
}

// parseUint reads a big-endian unsigned integer of 0 to 8 bytes.
func parseUint(b []byte) (uint64, error) {
	if len(b) > 8 {
		return 0, invalid("integer of %d bytes", len(b))
	}
	var u uint64
	for _, c := range b {
		u = u<<8 | uint64(c)
	}
	return u, nil
}

func parseInt(b []byte) (int64, error) {
	if len(b) > 8 {
		return 0, invalid("integer of %d bytes", len(b))
	}
	if len(b) == 0 {
		return 0, nil
	}
	u, _ := parseUint(b)
	shift := uint(64 - 8*len(b))
	return int64(u<<shift) >> shift, nil
}

func parseFloat(b []byte) (float64, error) {
	switch len(b) {
	case 0:
		return 0, nil
	case 4:
		return float64(math.Float32frombits(uint32(mustUint(b)))), nil
	case 8:
		return math.Float64frombits(mustUint(b)), nil
	}
	return 0, invalid("float of %d bytes", len(b))
}

func mustUint(b []byte) uint64 {
	u, _ := parseUint(b)
	return u
}

// eachChild calls fn for each element in body, which must hold whole elements.
func eachChild(body []byte, fn func(id uint32, data []byte) error) error {
	for len(body) > 0 {
		id, n, err := decodeID(body)
		if err != nil {
			return childErr(err)
		}
		size, m, unknown, err := decodeSize(body[n:])
		if err != nil {
			return childErr(err)
		}
		if unknown {
			return invalid("element %#x of unknown size inside a bounded parent", id)
		}
		body = body[n+m:]
		if size > int64(len(body)) {
			return invalid("element %#x overruns its parent", id)
		}
		if err := fn(id, body[:size]); err != nil {
			return err
		}
		body = body[size:]
	}
	return nil
}

func childErr(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return invalid("element cut off inside its parent")
	}
	return err
}

// source reads the stream and tracks the absolute offset of the next byte.
type source struct {
	br  *bufio.Reader
	rs  io.ReadSeeker
	pos int64
}

func newSource(r io.Reader, rs io.ReadSeeker) *source {
	return &source{br: bufio.NewReaderSize(r, bufferSize), rs: rs}
}

// readFull fills p. It returns io.EOF when the stream ended before the first
// byte and io.ErrUnexpectedEOF when it ended inside p.
func (s *source) readFull(p []byte) error {
	n, err := io.ReadFull(s.br, p)
	s.pos += int64(n)
	return err
}

// readHeader reads an element ID and size.
func (s *source) readHeader() (header, error) {
	var buf [8]byte
	if err := s.readFull(buf[:1]); err != nil {
		return header{}, err
	}
	n := vintWidth(buf[0])
	if n == 0 || n > 4 {
		return header{}, invalid("element id wider than 4 bytes at offset %d", s.pos-1)
	}
	if err := s.readRest(buf[1:n]); err != nil {
		return header{}, err
	}
	id, _, _ := decodeID(buf[:n])

	if err := s.readFull(buf[:1]); err != nil {
		return header{}, eofInside(err)
	}
	if vintWidth(buf[0]) == 0 {
		return header{}, invalid("size wider than 8 bytes at offset %d", s.pos-1)
	}
	if err := s.readRest(buf[1:vintWidth(buf[0])]); err != nil {
		return header{}, err
	}
	size, _, unknown, err := decodeSize(buf[:vintWidth(buf[0])])
	if err != nil {
		return header{}, err
	}
	return header{id: id, size: size, unknown: unknown}, nil
}

func (s *source) readRest(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	return eofInside(s.readFull(p))
}

func eofInside(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// readBody reads size bytes. The buffer grows with the data that arrives, so
// a size claimed by a hostile header costs nothing until the bytes exist.
func (s *source) readBody(size int64) ([]byte, error) {
	if size <= maxSmallBody {
		b := make([]byte, size)
		if err := s.readFull(b); err != nil {
			return nil, eofInside(err)
		}
		return b, nil
	}
	var buf bytes.Buffer
	n, err := io.CopyN(&buf, s.br, size)
	s.pos += n
	if err != nil {
		return nil, eofInside(err)
	}
	return buf.Bytes(), nil
}

// skip moves forward n bytes, by seeking when that saves reading a lot.
func (s *source) skip(n int64) error {
	if n < 0 {
		return invalid("element ends before its own header")
	}
	if n > seekThreshold && n > int64(s.br.Buffered()) && s.rs != nil {
		return s.seekTo(s.pos + n)
	}
	for n > 0 {
		step := min(n, math.MaxInt32)
		d, err := s.br.Discard(int(step))
		s.pos += int64(d)
		if err != nil {
			return eofInside(err)
		}
		n -= step
	}
	return nil
}

// skipTo moves forward to the absolute offset off.
func (s *source) skipTo(off int64) error {
	return s.skip(off - s.pos)
}

func (s *source) seekTo(off int64) error {
	if s.rs == nil {
		return ErrNotSeekable
	}
	if _, err := s.rs.Seek(off, io.SeekStart); err != nil {
		return fmt.Errorf("webm: seek to %d: %w", off, err)
	}
	s.br.Reset(s.rs)
	s.pos = off
	return nil
}
