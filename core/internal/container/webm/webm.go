// Package webm reads the audio of WebM and Matroska files and streams: the
// codec parameters, tags, duration, a seek index and the packets themselves.
//
// It reads the file's head and index when opened and walks forward only
// while packets are read, so it works on a plain HTTP body as well as a file.
package webm

import (
	"errors"
	"io"
	"math"
	"sort"
	"time"
)

var (
	// ErrInvalid marks a file that is not valid WebM or Matroska.
	ErrInvalid = errors.New("webm: invalid file")
	// ErrNoAudio means the file has no audio track.
	ErrNoAudio = errors.New("webm: no audio track")
	// ErrNotSeekable means the stream was opened without a seeker.
	ErrNotSeekable = errors.New("webm: stream can't seek")
)

// Track describes the first audio track.
type Track struct {
	CodecID      string // A_OPUS, A_AAC, A_VORBIS, ...
	CodecPrivate []byte
	SampleRate   float64
	Channels     int
	// CodecDelay is the decoder delay the first samples carry (Opus pre-skip).
	CodecDelay time.Duration
	// SeekPreRoll is how much audio a decoder must run before a seek target
	// to produce correct output.
	SeekPreRoll time.Duration
}

// Packet is one coded frame of the audio track.
type Packet struct {
	Data []byte
	// Time is the presentation time, including any codec delay.
	Time time.Duration
	// Duration is the block's duration when the file states or implies it.
	Duration time.Duration
	// DiscardPadding is the time to cut from the end of the decoded packet
	// (Opus end trimming).
	DiscardPadding time.Duration
}

// Demuxer reads packets of the first audio track.
type Demuxer struct {
	src      *source
	segStart int64
	info     info
	track    *trackInfo
	tags     map[string][]string

	// first is the offset of the first Cluster; index lists clusters by time.
	first  int64
	index  []seekEntry
	walked bool

	clusterTime int64 // current cluster's Timecode, TimecodeScale units
	queue       []Packet
	err         error // sticky read error
}

// Open reads the head of a WebM or Matroska file up to its first Cluster. rs
// is nil for a forward-only stream; otherwise it must be the same stream as r
// and is used for all reading. With rs, Cues and Tags that follow the
// clusters are fetched through the SeekHead.
func Open(r io.Reader, rs io.ReadSeeker) (*Demuxer, error) {
	if rs != nil {
		r = rs
	}
	if r == nil {
		return nil, invalid("no reader")
	}
	d := &Demuxer{src: newSource(r, rs), first: -1}
	if err := d.open(); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Demuxer) open() error {
	s := d.src
	if err := d.readEBMLHeader(); err != nil {
		return err
	}
	h, err := s.readHeader()
	if err != nil {
		return headErr(err, "segment")
	}
	if h.id != idSegment {
		return invalid("expected a Segment, found element %#x", h.id)
	}
	d.segStart = s.pos
	d.info.scale = defaultTimecodeScale

	var infoBody, tracksBody, cuesBody []byte
	var tagBodies [][]byte
	tagBytes := 0
	seeks := map[uint32]int64{}
	var resume int64

head:
	for {
		start := s.pos
		h, err := s.readHeader()
		switch {
		case isEOF(err):
			break head
		case err != nil:
			return err
		}
		if h.id == idCluster {
			d.first = start
			resume = s.pos
			break head
		}
		if h.unknown {
			return invalid("element %#x of unknown size", h.id)
		}
		var limit int64
		switch h.id {
		case idSeekHead, idInfo:
			limit = maxSmallBody
		case idTracks:
			limit = maxTracksBody
		case idCues, idTags:
			limit = maxIndexBody
		}
		if limit == 0 || h.size > limit {
			if err := s.skip(h.size); err != nil {
				if isEOF(err) {
					break head
				}
				return err
			}
			continue
		}
		body, err := s.readBody(h.size)
		if err != nil {
			if isEOF(err) {
				break head
			}
			return err
		}
		switch h.id {
		case idSeekHead:
			parseSeekHead(body, d.segStart, seeks)
		case idInfo:
			infoBody = body
		case idTracks:
			tracksBody = body
		case idCues:
			if cuesBody == nil {
				cuesBody = body
			}
		case idTags:
			if tagBytes += len(body); tagBytes <= maxIndexBody {
				tagBodies = append(tagBodies, body)
			}
		}
	}

	if d.src.rs != nil && d.first >= 0 {
		if cuesBody == nil {
			cuesBody = d.fetch(seeks[idCues], idCues)
		}
		if len(tagBodies) == 0 {
			if b := d.fetch(seeks[idTags], idTags); b != nil {
				tagBodies = append(tagBodies, b)
			}
		}
		if err := s.seekTo(resume); err != nil {
			return err
		}
	}

	if tracksBody == nil {
		return invalid("no Tracks element")
	}
	if infoBody != nil {
		if d.info, err = parseInfo(infoBody); err != nil {
			return err
		}
	}
	if d.track, err = parseTracks(tracksBody, d.info.scale); err != nil {
		return err
	}
	if d.track == nil {
		return ErrNoAudio
	}
	if cuesBody != nil {
		// A broken index only costs the fast seek; the walk replaces it.
		if idx, err := parseCues(cuesBody, d.track.number); err == nil {
			for i := range idx {
				idx[i].off += d.segStart
			}
			d.index = idx
			d.walked = len(idx) > 0
		}
	}
	d.tags = buildTags(tagBodies, d.track.uid, d.info.title)
	return nil
}

func isEOF(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func headErr(err error, what string) error {
	if isEOF(err) {
		return invalid("file ends before the %s", what)
	}
	return err
}

func (d *Demuxer) readEBMLHeader() error {
	s := d.src
	h, err := s.readHeader()
	if err != nil {
		return headErr(err, "EBML header")
	}
	if h.id != idEBML || h.unknown || h.size > maxHeaderBody {
		return invalid("not an EBML file")
	}
	body, err := s.readBody(h.size)
	if err != nil {
		return headErr(err, "EBML header")
	}
	var doc string
	if err := eachChild(body, func(id uint32, b []byte) error {
		if id == idDocType {
			doc = string(b)
		}
		return nil
	}); err != nil {
		return err
	}
	if doc != "webm" && doc != "matroska" {
		return invalid("DocType %q", cleanString(doc, 32))
	}
	return nil
}

func parseSeekHead(body []byte, segStart int64, out map[uint32]int64) {
	_ = eachChild(body, func(id uint32, b []byte) error {
		if id != idSeek {
			return nil
		}
		var target uint32
		var pos uint64
		_ = eachChild(b, func(id uint32, b []byte) error {
			switch id {
			case idSeekID:
				if len(b) > 0 && len(b) <= 4 {
					target = uint32(mustUint(b))
				}
			case idSeekPosition:
				pos, _ = parseUint(b)
			}
			return nil
		})
		if target != 0 && pos <= math.MaxInt64>>1 {
			out[target] = segStart + int64(pos)
		}
		return nil
	})
}

// fetch reads the element want found at the absolute offset off, nil when
// it is missing, unusable or too big. Metadata is optional, so failures are
// not errors.
func (d *Demuxer) fetch(off int64, want uint32) []byte {
	if off <= d.first || d.first < 0 {
		return nil
	}
	if d.src.seekTo(off) != nil {
		return nil
	}
	h, err := d.src.readHeader()
	if err != nil || h.id != want || h.unknown || h.size > maxIndexBody {
		return nil
	}
	b, err := d.src.readBody(h.size)
	if err != nil {
		return nil
	}
	return b
}

// Track returns the first audio track.
func (d *Demuxer) Track() Track {
	t := d.track.Track
	t.CodecPrivate = append([]byte(nil), t.CodecPrivate...)
	return t
}

// Duration is the length of the audio, 0 when the file doesn't say. For Opus
// it leaves out the decoder delay that the timestamps include.
func (d *Demuxer) Duration() time.Duration {
	if d.info.duration <= 0 {
		return 0
	}
	ns := d.info.duration * float64(d.info.scale)
	if ns >= math.MaxInt64 {
		return 0
	}
	dur := time.Duration(ns)
	if d.track.CodecID == "A_OPUS" && dur > d.track.CodecDelay {
		dur -= d.track.CodecDelay
	}
	return dur
}

// Tags returns the file's tags by upper-case name. See buildTags for how the
// levels merge.
func (d *Demuxer) Tags() map[string][]string {
	out := make(map[string][]string, len(d.tags))
	for k, v := range d.tags {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// ReadPacket returns the next packet of the audio track and io.EOF at the
// end. A file cut off inside a block ends with io.EOF after the last whole
// one.
func (d *Demuxer) ReadPacket() (Packet, error) {
	for {
		if len(d.queue) > 0 {
			p := d.queue[0]
			d.queue = d.queue[1:]
			return p, nil
		}
		if d.err != nil {
			return Packet{}, d.err
		}
		if err := d.step(); err != nil {
			if isEOF(err) {
				err = io.EOF
			}
			d.err = err
		}
	}
}

// step reads one element. The stream is read as a flat list of elements: a
// Cluster is entered rather than skipped, so clusters of unknown size end at
// the next Cluster or other top-level element without any bookkeeping.
func (d *Demuxer) step() error {
	s := d.src
	h, err := s.readHeader()
	if err != nil {
		return err
	}
	switch h.id {
	case idCluster:
		d.clusterTime = 0
		return nil
	case idTimecode, idSimpleBlock, idBlockGroup:
	default:
		return d.skipElement(h)
	}
	limit := int64(maxBlockBody)
	switch h.id {
	case idTimecode:
		limit = 8
	case idBlockGroup:
		limit += maxSmallBody
	}
	if h.unknown || h.size > limit {
		return invalid("element %#x of %d bytes", h.id, h.size)
	}
	body, err := s.readBody(h.size)
	if err != nil {
		return err
	}
	switch h.id {
	case idTimecode:
		u, err := parseUint(body)
		if err != nil {
			return err
		}
		d.clusterTime = int64(min(u, math.MaxInt64>>1))
		return nil
	case idSimpleBlock:
		return d.addBlock(body, 0, 0)
	}
	return d.readBlockGroup(body)
}

func (d *Demuxer) skipElement(h header) error {
	if h.unknown {
		return invalid("element %#x of unknown size", h.id)
	}
	return d.src.skip(h.size)
}

func (d *Demuxer) readBlockGroup(body []byte) error {
	var block []byte
	var dur, pad time.Duration
	err := eachChild(body, func(id uint32, b []byte) error {
		switch id {
		case idBlock:
			block = b
		case idBlockDuration:
			v, err := parseUint(b)
			if err != nil {
				return err
			}
			dur = ticksToDuration(int64(min(v, math.MaxInt64>>1)), d.info.scale)
		case idDiscardPadding:
			v, err := parseInt(b)
			if err != nil {
				return err
			}
			pad = time.Duration(v)
		}
		return nil
	})
	if err != nil || block == nil {
		return err
	}
	return d.addBlock(block, dur, pad)
}

// addBlock splits a Block or SimpleBlock into packets and queues those of
// the audio track.
func (d *Demuxer) addBlock(b []byte, dur, pad time.Duration) error {
	track, n, _, err := decodeSize(b)
	if err != nil {
		return childErr(err)
	}
	if len(b) < n+3 {
		return invalid("block cut off")
	}
	if uint64(track) != d.track.number {
		return nil
	}
	rel := int64(int16(uint16(b[n])<<8 | uint16(b[n+1])))
	flags := b[n+2]
	frames, err := splitFrames(b[n+3:], (flags>>1)&3)
	if err != nil {
		return err
	}

	base := d.clusterTime + rel
	each := d.track.defaultDuration
	if dur > 0 {
		each = dur / time.Duration(len(frames))
	}
	start := ticksToDuration(base, d.info.scale)
	for i, f := range frames {
		p := Packet{Data: f, Time: start + time.Duration(i)*each, Duration: each}
		if i == len(frames)-1 {
			p.DiscardPadding = pad
		}
		d.queue = append(d.queue, p)
	}
	return nil
}

// splitFrames cuts a block's payload into frames by its lacing mode: 0 none,
// 1 Xiph (sizes as runs of 255), 3 EBML (first size as a vint, then signed
// differences), 2 fixed (equal sizes). The last frame takes what is left in
// the Xiph and EBML modes.
func splitFrames(b []byte, lacing byte) ([][]byte, error) {
	if lacing == 0 {
		return [][]byte{b[:len(b):len(b)]}, nil
	}
	if len(b) < 1 {
		return nil, invalid("laced block without a frame count")
	}
	count := int(b[0]) + 1
	b = b[1:]
	sizes := make([]int64, count)
	var used int64

	switch lacing {
	case 2:
		if len(b)%count != 0 {
			return nil, invalid("fixed lacing: %d bytes in %d frames", len(b), count)
		}
		for i := range sizes {
			sizes[i] = int64(len(b) / count)
		}
	case 1:
		for i := 0; i < count-1; i++ {
			var sz int64
			for {
				if len(b) == 0 {
					return nil, invalid("Xiph lacing sizes cut off")
				}
				c := b[0]
				b = b[1:]
				sz += int64(c)
				if c != 255 {
					break
				}
			}
			sizes[i] = sz
			used += sz
			if used > int64(len(b)) {
				return nil, invalid("lacing: frames overrun the block")
			}
		}
	case 3:
		prev := int64(0)
		for i := 0; i < count-1; i++ {
			v, n, _, err := decodeSize(b)
			if err != nil {
				return nil, invalid("EBML lacing sizes cut off")
			}
			if i == 0 {
				prev = v
			} else {
				prev += v - (int64(1)<<(7*n-1) - 1)
			}
			if prev < 0 || prev > int64(len(b)) {
				return nil, invalid("EBML lacing: frame size out of range")
			}
			b = b[n:]
			sizes[i] = prev
			used += prev
			if used > int64(len(b)) {
				return nil, invalid("lacing: frames overrun the block")
			}
		}
	}
	if lacing != 2 {
		if used > int64(len(b)) {
			return nil, invalid("lacing: frames overrun the block")
		}
		sizes[count-1] = int64(len(b)) - used
	}

	frames := make([][]byte, count)
	var off int64
	for i, sz := range sizes {
		frames[i] = b[off : off+sz : off+sz]
		off += sz
	}
	return frames, nil
}

// Seek positions the demuxer at the last cluster starting at or before t and
// returns that cluster's time. The next ReadPacket returns its first packet.
// Without Cues it walks the cluster headers once.
func (d *Demuxer) Seek(t time.Duration) (got time.Duration, err error) {
	if d.src.rs == nil {
		return 0, ErrNotSeekable
	}
	if !d.walked {
		if err := d.walk(); err != nil {
			return 0, err
		}
	}
	if len(d.index) == 0 {
		return 0, invalid("no clusters to seek to")
	}
	ticks := int64(0)
	if t > 0 {
		ticks = int64(t) / int64(min(d.info.scale, math.MaxInt64))
	}
	i := sort.Search(len(d.index), func(i int) bool { return d.index[i].ticks > ticks }) - 1
	if i < 0 {
		i = 0
	}
	d.queue, d.err = nil, nil
	// A failed seek leaves the reader at an arbitrary offset, so reads fail
	// until the next successful Seek.
	defer func() {
		if err != nil {
			d.err = err
		}
	}()
	if err := d.src.seekTo(d.index[i].off); err != nil {
		return 0, err
	}
	h, err := d.src.readHeader()
	if err != nil {
		return 0, headErr(err, "cluster")
	}
	if h.id != idCluster {
		return 0, invalid("index points at element %#x, not a Cluster", h.id)
	}
	if err := d.readClusterTime(); err != nil {
		return 0, headErr(err, "cluster time")
	}
	return ticksToDuration(d.clusterTime, d.info.scale), nil
}

// readClusterTime reads up to the Timecode of the cluster just entered and
// leaves the reader behind it.
func (d *Demuxer) readClusterTime() error {
	for {
		h, err := d.src.readHeader()
		if err != nil {
			return err
		}
		switch h.id {
		case idTimecode:
			if h.unknown || h.size > 8 {
				return invalid("Timecode of %d bytes", h.size)
			}
			b, err := d.src.readBody(h.size)
			if err != nil {
				return err
			}
			u, _ := parseUint(b)
			d.clusterTime = int64(min(u, math.MaxInt64>>1))
			return nil
		case idSimpleBlock, idBlockGroup, idCluster:
			return invalid("cluster without a Timecode")
		}
		if err := d.skipElement(h); err != nil {
			return err
		}
	}
}

// walk builds the cluster index by reading each cluster's header and
// skipping its body.
func (d *Demuxer) walk() error {
	if d.first < 0 {
		d.walked = true
		return nil
	}
	s := d.src
	if err := s.seekTo(d.first); err != nil {
		return err
	}
	var index []seekEntry
	for len(index) < maxIndexPoints {
		start := s.pos
		h, err := s.readHeader()
		if isEOF(err) {
			break
		}
		if err != nil {
			return err
		}
		if h.id != idCluster {
			if err := d.skipElement(h); err != nil {
				return walkErr(err)
			}
			continue
		}
		bodyStart := s.pos
		if err := d.readClusterTime(); err != nil {
			if isEOF(err) {
				break
			}
			return err
		}
		index = append(index, seekEntry{ticks: d.clusterTime, off: start})
		if h.unknown {
			continue
		}
		if err := s.skipTo(bodyStart + h.size); err != nil {
			return walkErr(err)
		}
	}
	sort.SliceStable(index, func(i, j int) bool { return index[i].ticks < index[j].ticks })
	d.index = index
	d.walked = true
	return nil
}

// walkErr ends the walk quietly at a truncated file.
func walkErr(err error) error {
	if isEOF(err) {
		return nil
	}
	return err
}
