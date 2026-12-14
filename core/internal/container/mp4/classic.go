package mp4

import "io"

type sttsRun struct{ count, delta uint32 }
type stscRun struct{ first, perChunk uint32 }

// stbl holds the sample tables of a classic track.
//
// Sizes and chunk offsets stay in their packed form, so a table never takes
// more memory than the box it came from.
type stbl struct {
	stts []sttsRun
	stsc []stscRun
	// sizes holds count entries of sizeField bits (4, 8, 16 or 32); with
	// sizeField 0 every sample is uni bytes.
	sizes     []byte
	sizeField uint8
	uni       uint32
	count     uint32
	// chunks holds nChunks offsets, 8 bytes each when wide and 4 otherwise.
	chunks  []byte
	wide    bool
	nChunks int
}

// parse reads the sample description into tr and keeps the tables.
func (s *stbl) parse(data []byte, tr *Track) error {
	const path = "moov/trak/mdia/minf/stbl"
	k, err := first(path, data, "stsd", "stts", "stsc", "stsz", "stz2", "stco", "co64")
	if err != nil {
		return err
	}
	if err := parseStsd(k["stsd"], tr); err != nil {
		return err
	}
	if s.stts, err = parseStts(k["stts"]); err != nil {
		return err
	}
	if s.stsc, err = parseStsc(k["stsc"]); err != nil {
		return err
	}
	if k["stz2"] != nil && k["stsz"] == nil {
		err = s.parseStz2(k["stz2"])
	} else {
		err = s.parseStsz(k["stsz"])
	}
	if err != nil {
		return err
	}
	return s.parseChunks(k["stco"], k["co64"])
}

// tableCount reads a table's entry count and checks the rest of the box can hold
// that many entries of the given size before anything is allocated.
func tableCount(path string, r *rd, entry int) (int, error) {
	n := r.u32()
	if r.bad || uint64(n)*uint64(entry) > uint64(len(r.b)) {
		return 0, invalid(path, "entry count %d does not fit the box", n)
	}
	return int(n), nil
}

func parseStts(p []byte) ([]sttsRun, error) {
	if p == nil {
		return nil, nil
	}
	r := rd{b: p}
	r.versioned()
	n, err := tableCount("stbl/stts", &r, 8)
	if err != nil {
		return nil, err
	}
	out := make([]sttsRun, n)
	for i := range out {
		out[i] = sttsRun{r.u32(), r.u32()}
	}
	return out, nil
}

func parseStsc(p []byte) ([]stscRun, error) {
	if p == nil {
		return nil, nil
	}
	r := rd{b: p}
	r.versioned()
	n, err := tableCount("stbl/stsc", &r, 12)
	if err != nil {
		return nil, err
	}
	out := make([]stscRun, n)
	for i := range out {
		out[i] = stscRun{r.u32(), r.u32()}
		r.u32() // sample description index
		switch {
		case out[i].perChunk == 0:
			return nil, invalid("stbl/stsc", "entry %d has no samples per chunk", i)
		case i == 0 && out[i].first != 1:
			return nil, invalid("stbl/stsc", "first chunk is %d, not 1", out[i].first)
		case i > 0 && out[i].first <= out[i-1].first:
			return nil, invalid("stbl/stsc", "entry %d does not follow the one before", i)
		}
	}
	return out, nil
}

func (s *stbl) parseStsz(p []byte) error {
	if p == nil {
		return nil
	}
	r := rd{b: p}
	r.versioned()
	s.uni = r.u32()
	s.count = r.u32()
	if r.bad || s.count > maxSamples {
		return invalid("stbl/stsz", "sample count %d", s.count)
	}
	if s.uni != 0 {
		return nil
	}
	if uint64(s.count)*4 > uint64(len(r.b)) {
		return invalid("stbl/stsz", "sample count %d does not fit the box", s.count)
	}
	s.sizes, s.sizeField = r.b[:4*s.count], 32
	return nil
}

func (s *stbl) parseStz2(p []byte) error {
	r := rd{b: p}
	r.versioned()
	r.take(3)
	field := r.u8()
	s.count = r.u32()
	if r.bad || s.count > maxSamples || (field != 4 && field != 8 && field != 16) {
		return invalid("stbl/stz2", "field size %d, sample count %d", field, s.count)
	}
	n := (uint64(s.count)*uint64(field) + 7) / 8
	if n > uint64(len(r.b)) {
		return invalid("stbl/stz2", "sample count %d does not fit the box", s.count)
	}
	s.sizes, s.sizeField = r.b[:n], field
	return nil
}

func (s *stbl) parseChunks(stco, co64 []byte) error {
	s.wide = stco == nil
	p := stco
	if s.wide {
		p = co64
	}
	if p == nil {
		return nil
	}
	r := rd{b: p}
	r.versioned()
	size := 4
	if s.wide {
		size = 8
	}
	n, err := tableCount("stbl/stco", &r, size)
	if err != nil {
		return err
	}
	s.chunks, s.nChunks = r.b[:n*size], n
	for i := range n {
		if s.chunk(i) > 1<<62 || s.chunk(i) < 0 {
			return invalid("stbl/stco", "chunk offset %d", s.chunk(i))
		}
	}
	return nil
}

func (s *stbl) chunk(i int) int64 {
	if s.wide {
		return int64(be64(s.chunks[8*i:]))
	}
	return int64(be32(s.chunks[4*i:]))
}

func (s *stbl) size(i int) uint32 {
	switch s.sizeField {
	case 4:
		b := s.sizes[i/2]
		if i%2 == 0 {
			return uint32(b >> 4)
		}
		return uint32(b & 15)
	case 8:
		return uint32(s.sizes[i])
	case 16:
		return uint32(s.sizes[2*i])<<8 | uint32(s.sizes[2*i+1])
	case 32:
		return be32(s.sizes[4*i:])
	}
	return s.uni
}

// classic is the sample table of a non-fragmented track.
type classic struct {
	stbl
	n   int
	cur cursor
}

// cursor is the read position inside the tables.
type cursor struct {
	sample   int
	time     int64
	sttsIdx  int
	sttsUsed uint32
	chunk    int
	chunkEnd int
	stscIdx  int
	off      int64
}

// build trims the tables to the samples all of them describe.
func (s *stbl) build() *classic {
	c := &classic{stbl: *s, n: int(s.count)}
	var timed int64
	for _, r := range s.stts {
		timed += int64(r.count)
	}
	c.n = int(min(int64(c.n), timed, c.covered()))
	return c
}

// covered is the number of samples the chunk tables place.
func (c *classic) covered() int64 {
	var total int64
	for k, r := range c.stsc {
		first, last := int64(r.first), int64(c.nChunks)
		if k+1 < len(c.stsc) {
			last = min(last, int64(c.stsc[k+1].first)-1)
		}
		if first <= last {
			total += (last - first + 1) * int64(r.perChunk)
		}
	}
	return total
}

func (c *classic) start() error {
	cur, err := c.cursorAt(0)
	c.cur = cur
	return err
}

// cursorAt places the cursor on sample i (c.n for the end).
func (c *classic) cursorAt(i int) (cursor, error) {
	cur := cursor{sample: i}
	if i >= c.n {
		cur.sample = c.n
		return cur, nil
	}
	var base, tm int64
	for k, r := range c.stts {
		if int64(i) < base+int64(r.count) {
			cur.sttsIdx, cur.sttsUsed = k, uint32(int64(i)-base)
			cur.time = tm + int64(cur.sttsUsed)*int64(r.delta)
			break
		}
		base += int64(r.count)
		tm += int64(r.count) * int64(r.delta)
	}
	var acc int64
	for k, r := range c.stsc {
		first, last := int64(r.first), int64(c.nChunks)
		if k+1 < len(c.stsc) {
			last = min(last, int64(c.stsc[k+1].first)-1)
		}
		if first > last {
			continue
		}
		per := int64(r.perChunk)
		cnt := (last - first + 1) * per
		if int64(i) >= acc+cnt {
			acc += cnt
			continue
		}
		j := (int64(i) - acc) / per
		chunkStart := acc + j*per
		cur.chunk = int(first - 1 + j)
		cur.chunkEnd = int(chunkStart + per)
		cur.stscIdx = k
		cur.off = c.chunk(cur.chunk)
		for s := int(chunkStart); s < i; s++ {
			cur.off += int64(c.size(s))
		}
		return cur, nil
	}
	return cur, invalid("stbl/stsc", "sample %d has no chunk", i)
}

// advance moves past the sample the cursor is on.
func (c *classic) advance() {
	cur := &c.cur
	cur.time += int64(c.stts[cur.sttsIdx].delta)
	cur.sttsUsed++
	for cur.sttsIdx < len(c.stts) && cur.sttsUsed >= c.stts[cur.sttsIdx].count {
		cur.sttsIdx++
		cur.sttsUsed = 0
	}
	cur.off += int64(c.size(cur.sample))
	cur.sample++
	if cur.sample != cur.chunkEnd || cur.sample >= c.n {
		return
	}
	cur.chunk++
	cur.off = c.chunk(cur.chunk)
	for cur.stscIdx+1 < len(c.stsc) && int64(c.stsc[cur.stscIdx+1].first) <= int64(cur.chunk+1) {
		cur.stscIdx++
	}
	cur.chunkEnd = cur.sample + int(c.stsc[cur.stscIdx].perChunk)
}

// sampleAt finds the last sample whose time is at or before t.
func (c *classic) sampleAt(t int64) int {
	var base, tm int64
	found := 0
	for _, r := range c.stts {
		if r.count == 0 {
			continue
		}
		if t < tm {
			break
		}
		k := int64(r.count) - 1
		if r.delta > 0 {
			k = min(k, (t-tm)/int64(r.delta))
		}
		found = int(min(base+k, int64(c.n)-1))
		if k < int64(r.count)-1 {
			break
		}
		base += int64(r.count)
		tm += int64(r.count) * int64(r.delta)
	}
	return max(found, 0)
}

func (d *Demuxer) readClassic() (Packet, error) {
	c := d.cl
	if c.cur.sample >= c.n {
		return Packet{}, io.EOF
	}
	data, err := d.readAt(c.cur.off, c.size(c.cur.sample))
	if err != nil {
		return Packet{}, err
	}
	p := Packet{Data: data, Time: c.cur.time, Duration: int64(c.stts[c.cur.sttsIdx].delta)}
	c.advance()
	return p, nil
}

func (d *Demuxer) seekClassic(t int64) (int64, error) {
	c := d.cl
	if c.n == 0 {
		return 0, nil
	}
	cur, err := c.cursorAt(c.sampleAt(t))
	if err != nil {
		return 0, err
	}
	c.cur = cur
	return cur.time, nil
}
