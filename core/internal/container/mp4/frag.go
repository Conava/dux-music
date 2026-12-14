package mp4

import (
	"errors"
	"io"
	"sort"
	"time"
)

type fragSample struct {
	off  int64
	size uint32
	dur  uint32
}

// fragRef locates one fragment: the offset of its moof and its start time.
type fragRef struct {
	off  int64
	time int64
}

// fragment is the audio of one moof.
type fragment struct {
	start, dur int64
	hasStart   bool
	samples    []fragSample
}

// fragmented is the read state of a fragmented track.
type fragmented struct {
	defaults trexDefaults
	// refs lists the fragments known so far, from sidx or from walking moof
	// boxes; complete says no more exist. A walk continues at walkTo with
	// walkTime as the start time of a fragment without tfdt.
	refs     []fragRef
	complete bool
	walkTo   int64
	walkTime int64
	// samples is the current fragment, next the one to return, at time. end is
	// where the fragment ends, which is where one without tfdt starts.
	samples []fragSample
	next    int
	time    int64
	end     int64
}

// initFragmented reads the sidx that follows moov, if there is one, and
// leaves the stream at the first fragment. A box other than sidx is only
// peeked at, so opening never touches a moof.
func (d *Demuxer) initFragmented(mv moovInfo) error {
	f := &fragmented{defaults: mv.trex}
	d.fr = f
	h, err := d.readHeader()
	switch {
	case errors.Is(err, io.EOF):
		f.complete = true
		f.walkTo = -1
	case err != nil:
		return err
	case h.typ == "sidx":
		f.walkTo = h.end
		p, err := d.readPayload(h, maxSidx)
		if err != nil {
			return err
		}
		if refs, total, ok := d.parseSidx(p, h.end); ok && len(refs) > 0 {
			f.refs, f.complete = refs, true
			if d.track.Length == 0 {
				d.track.Length = total
			}
			d.top = refs[0].off
		}
	default:
		f.walkTo = h.start
		d.peeked = &h
	}
	if d.track.Length == 0 && mv.fragDuration > 0 {
		movieTS := mv.movieTS
		if movieTS == 0 {
			movieTS = d.track.Timescale
		}
		d.track.Length = rescale(mv.fragDuration, movieTS, d.track.Timescale)
	}
	return nil
}

// parseSidx turns a sidx box into fragment references and the total duration,
// both in the track's timescale. It declines an index for another track or
// one that points to further indexes.
func (d *Demuxer) parseSidx(p []byte, end int64) ([]fragRef, int64, bool) {
	r := rd{b: p}
	v, _ := r.versioned()
	if r.u32() != d.id {
		return nil, 0, false
	}
	ts := r.u32()
	var earliest, firstOff uint64
	if v == 1 {
		earliest, firstOff = r.u64(), r.u64()
	} else {
		earliest, firstOff = uint64(r.u32()), uint64(r.u32())
	}
	r.u16()
	n := int(r.u16())
	if r.bad || ts == 0 || n*12 > len(r.b) || firstOff > 1<<62 || earliest > 1<<62 {
		return nil, 0, false
	}
	refs := make([]fragRef, 0, n)
	off := end + int64(firstOff)
	t := earliest
	for range n {
		size, dur := r.u32(), r.u32()
		r.u32() // starts with SAP
		if size>>31 != 0 {
			return nil, 0, false
		}
		refs = append(refs, fragRef{off: off, time: rescale(t, ts, d.track.Timescale)})
		off += int64(size)
		t += uint64(dur)
	}
	return refs, rescale(t-earliest, ts, d.track.Timescale), true
}

func (d *Demuxer) readFragmented() (Packet, error) {
	f := d.fr
	for f.next >= len(f.samples) {
		if err := d.loadFragment(); err != nil {
			return Packet{}, err
		}
	}
	s := f.samples[f.next]
	data, err := d.readAt(s.off, s.size)
	if err != nil {
		return Packet{}, err
	}
	f.next++
	p := Packet{Data: data, Time: f.time, Duration: int64(s.dur)}
	f.time += int64(s.dur)
	return p, nil
}

// nextMoof returns the next fragment of the track, io.EOF at the end.
func (d *Demuxer) nextMoof(runTime int64) (fragment, int64, error) {
	for {
		h, err := d.readHeader()
		if err != nil {
			return fragment{}, 0, err
		}
		if h.typ != "moof" {
			continue
		}
		p, err := d.readPayload(h, maxMoof)
		if err != nil {
			return fragment{}, 0, err
		}
		frag, err := d.parseMoof(p, h.start, runTime)
		if err != nil {
			return frag, h.start, err
		}
		if len(frag.samples) > 0 {
			return frag, h.start, d.passMdat()
		}
	}
}

// passMdat reads up to the mdat that follows a moof, so that top lies behind
// the media data when its samples have been read, without seeking back on a
// forward-only stream.
func (d *Demuxer) passMdat() error {
	for {
		h, err := d.readHeader()
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return err
		case h.typ == "mdat":
			return nil
		case h.typ == "moof":
			d.top = h.start
			return nil
		}
	}
}

func (d *Demuxer) loadFragment() error {
	f := d.fr
	frag, _, err := d.nextMoof(f.end)
	if err != nil {
		return err
	}
	f.samples, f.next, f.time, f.end = frag.samples, 0, frag.start, frag.start+frag.dur
	return nil
}

func (d *Demuxer) seekFragmented(t int64) (int64, error) {
	f := d.fr
	f.samples, f.next = nil, 0
	ref, ok, err := d.findFragment(max(t, 0))
	if err != nil {
		return 0, err
	}
	if !ok {
		d.seekPositions(-1)
		return 0, nil
	}
	d.seekPositions(ref.off)
	f.end = ref.time
	return ref.time, nil
}

// findFragment returns the last fragment starting at or before t, or the
// first one when t is earlier. Without a sidx it walks the moof boxes, only
// as far as t needs.
func (d *Demuxer) findFragment(t int64) (fragRef, bool, error) {
	f := d.fr
	for {
		i := sort.Search(len(f.refs), func(i int) bool { return f.refs[i].time > t }) - 1
		switch {
		case i >= 0 && (i+1 < len(f.refs) || f.complete):
			return f.refs[i], true, nil
		case i < 0 && len(f.refs) > 0:
			return f.refs[0], true, nil
		case f.complete:
			return fragRef{}, false, nil
		}
		if err := d.walkOne(); err != nil {
			return fragRef{}, false, err
		}
	}
}

// walkOne reads the next moof of the track into refs.
func (d *Demuxer) walkOne() error {
	f := d.fr
	d.seekPositions(f.walkTo)
	frag, off, err := d.nextMoof(f.walkTime)
	switch {
	case errors.Is(err, io.EOF):
		f.complete = true
	case err != nil:
		return err
	default:
		f.refs = append(f.refs, fragRef{off: off, time: frag.start})
		f.walkTime = frag.start + frag.dur
		f.walkTo = d.top
	}
	return nil
}

// maxWalk bounds how many fragments ScanDuration reads.
const maxWalk = 1 << 16

// ScanDuration returns the length of a file that doesn't state one, such as a
// fragmented file without sidx or mehd, by reading its moof boxes through the
// seeker: the last fragment's start plus its duration. It reads at most
// maxWalk fragments, then reports ErrInvalid, and leaves the read position
// where it was.
func (d *Demuxer) ScanDuration() (time.Duration, error) {
	if dur := d.Duration(); dur > 0 || d.fr == nil {
		return dur, nil
	}
	if d.rs == nil {
		return 0, ErrNotSeekable
	}
	f := d.fr
	saved, peeked, top := *f, d.peeked, d.top
	// A peeked header was read before the walk moved the stream; reading it
	// again from its place keeps the position consistent on every path.
	rewind := func() {
		d.peeked, d.top = nil, top
		if peeked != nil {
			d.top = peeked.start
		}
	}
	walked, err := d.walkAll()
	if err != nil {
		*f = saved
		rewind()
		return 0, err
	}
	*f = saved
	f.refs, f.complete, f.walkTo, f.walkTime = walked.refs, true, walked.walkTo, walked.walkTime
	rewind()
	d.track.Length = max(walked.walkTime-d.track.Priming, 0)
	return d.Duration(), nil
}

// walkAll walks the remaining fragments and returns the resulting state.
func (d *Demuxer) walkAll() (fragmented, error) {
	f := d.fr
	for !f.complete {
		if len(f.refs) >= maxWalk {
			return fragmented{}, invalid("moof", "more than %d fragments", maxWalk)
		}
		if err := d.walkOne(); err != nil {
			return fragmented{}, err
		}
	}
	return *f, nil
}

// parseMoof collects the samples of the track from a moof payload; runTime is
// the start time when no tfdt gives one.
func (d *Demuxer) parseMoof(p []byte, moofStart, runTime int64) (fragment, error) {
	frag := fragment{start: runTime}
	err := walk("moof", p, func(typ string, traf []byte) error {
		if typ != "traf" {
			return nil
		}
		return d.parseTraf(traf, moofStart, &frag)
	})
	return frag, err
}

func (d *Demuxer) parseTraf(data []byte, moofStart int64, frag *fragment) error {
	const path = "moof/traf"
	defaults := d.fr.defaults
	base, next := moofStart, moofStart
	mine := false
	return walk(path, data, func(typ string, p []byte) error {
		r := rd{b: p}
		switch typ {
		case "tfhd":
			_, flags := r.versioned()
			if mine = r.u32() == d.id; !mine {
				return nil
			}
			if flags&0x1 != 0 {
				b := r.u64()
				if b > 1<<62 {
					return invalid(path+"/tfhd", "base data offset %d", b)
				}
				base = int64(b)
			}
			if flags&0x2 != 0 {
				r.u32() // sample description index
			}
			if flags&0x8 != 0 {
				defaults.duration = r.u32()
			}
			if flags&0x10 != 0 {
				defaults.size = r.u32()
			}
			next = base
		case "tfdt":
			if !mine || frag.hasStart {
				return nil
			}
			v, _ := r.versioned()
			var t uint64
			if v == 1 {
				t = r.u64()
			} else {
				t = uint64(r.u32())
			}
			if t > 1<<62 {
				return invalid(path+"/tfdt", "time %d", t)
			}
			frag.start, frag.hasStart = int64(t), true
		case "trun":
			if !mine {
				return nil
			}
			if err := parseTrun(&r, defaults, base, &next, frag); err != nil {
				return err
			}
		default:
			return nil
		}
		if r.bad {
			return invalid(path+"/"+typ, "truncated")
		}
		return nil
	})
}

func parseTrun(r *rd, defaults trexDefaults, base int64, next *int64, frag *fragment) error {
	const path = "moof/traf/trun"
	_, flags := r.versioned()
	count := r.u32()
	if flags&0x1 != 0 {
		*next = base + int64(int32(r.u32()))
	}
	if flags&0x4 != 0 {
		r.u32() // first sample flags
	}
	per := 0
	for _, bit := range [...]uint32{0x100, 0x200, 0x400, 0x800} {
		if flags&bit != 0 {
			per += 4
		}
	}
	if r.bad || int64(count) > int64(maxFragSamples-len(frag.samples)) || uint64(count)*uint64(per) > uint64(len(r.b)) {
		return invalid(path, "sample count %d", count)
	}
	for range count {
		s := fragSample{off: *next, size: defaults.size, dur: defaults.duration}
		if flags&0x100 != 0 {
			s.dur = r.u32()
		}
		if flags&0x200 != 0 {
			s.size = r.u32()
		}
		if flags&0x400 != 0 {
			r.u32() // sample flags
		}
		if flags&0x800 != 0 {
			r.u32() // composition offset
		}
		if s.size > maxSample {
			return invalid(path, "sample of %d bytes", s.size)
		}
		*next += int64(s.size)
		frag.dur += int64(s.dur)
		frag.samples = append(frag.samples, s)
	}
	return nil
}
