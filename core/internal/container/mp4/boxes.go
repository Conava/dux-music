package mp4

import (
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
)

func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }
func be64(b []byte) uint64 { return binary.BigEndian.Uint64(b) }

// fourcc renders a box type, replacing bytes that are not printable ASCII.
func fourcc(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c
		if c < 0x20 || c > 0x7e {
			out[i] = '?'
		}
	}
	return string(out)
}

// rescale returns v*to/from, saturating at MaxInt64.
func rescale(v uint64, from, to uint32) int64 {
	if from == 0 {
		return 0
	}
	hi, lo := bits.Mul64(v, uint64(to))
	if hi >= uint64(from) {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, uint64(from))
	return int64(min(q, math.MaxInt64))
}

// walk calls fn for each child box of data. A child that claims more than its
// parent holds is invalid.
func walk(path string, data []byte, fn func(typ string, payload []byte) error) error {
	for len(data) > 0 {
		if len(data) < 8 {
			if !slices.ContainsFunc(data, func(c byte) bool { return c != 0 }) {
				return nil // zero padding, as old QuickTime and Nero writers leave
			}
			return invalid(path, "truncated box header")
		}
		size := uint64(be32(data))
		typ := fourcc(data[4:8])
		hdr := uint64(8)
		switch size {
		case 0:
			size = uint64(len(data))
		case 1:
			if len(data) < 16 {
				return invalid(path+"/"+typ, "truncated box header")
			}
			size = be64(data[8:])
			hdr = 16
		}
		if size < hdr || size > uint64(len(data)) {
			return invalid(path+"/"+typ, "size %d does not fit its parent (%d bytes left)", size, len(data))
		}
		if err := fn(typ, data[hdr:size]); err != nil {
			return err
		}
		data = data[size:]
	}
	return nil
}

// first returns the first child of each wanted type.
func first(path string, data []byte, want ...string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := walk(path, data, func(typ string, p []byte) error {
		if _, seen := out[typ]; !seen && slices.Contains(want, typ) {
			out[typ] = p
		}
		return nil
	})
	return out, err
}

// rd reads big-endian fields and remembers running past the end.
type rd struct {
	b   []byte
	bad bool
}

func (r *rd) take(n int) []byte {
	if len(r.b) < n {
		r.bad = true
		r.b = nil
		return make([]byte, n)
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}
func (r *rd) u8() uint8   { return r.take(1)[0] }
func (r *rd) u16() uint16 { return binary.BigEndian.Uint16(r.take(2)) }
func (r *rd) u32() uint32 { return be32(r.take(4)) }
func (r *rd) u64() uint64 { return be64(r.take(8)) }

// versioned reads the version and flags of a full box.
func (r *rd) versioned() (version uint8, flags uint32) {
	v := r.u32()
	return uint8(v >> 24), v & 0xffffff
}

// moovInfo is what Open needs from moov.
type moovInfo struct {
	movieTS    uint32
	audio      *trakInfo
	fragmented bool
	trex       trexDefaults
	// fragDuration is mehd's duration in movie timescale units, 0 when absent.
	fragDuration uint64
}

type trexDefaults struct {
	duration, size uint32
}

type trakInfo struct {
	id           uint32
	track        Track
	mdhdDuration uint64
	elst         []byte
	tables       stbl
}

func parseMoov(data []byte) (moovInfo, error) {
	var mv moovInfo
	var mvex []byte
	err := walk("moov", data, func(typ string, p []byte) error {
		switch typ {
		case "mvhd":
			r := rd{b: p}
			v, _ := r.versioned()
			if v == 1 {
				r.take(16)
			} else {
				r.take(8)
			}
			mv.movieTS = r.u32()
			if r.bad {
				return invalid("moov/mvhd", "truncated")
			}
		case "trak":
			if mv.audio != nil {
				return nil
			}
			t, err := parseTrak(p)
			mv.audio = t
			return err
		case "mvex":
			mv.fragmented = true
			mvex = p
		}
		return nil
	})
	if err != nil {
		return mv, err
	}
	if mv.audio != nil && mvex != nil {
		err = mv.parseMvex(mvex)
	}
	return mv, err
}

func (mv *moovInfo) parseMvex(data []byte) error {
	return walk("moov/mvex", data, func(typ string, p []byte) error {
		r := rd{b: p}
		switch typ {
		case "mehd":
			v, _ := r.versioned()
			if v == 1 {
				mv.fragDuration = r.u64()
			} else {
				mv.fragDuration = uint64(r.u32())
			}
		case "trex":
			r.versioned()
			if r.u32() != mv.audio.id {
				return nil
			}
			r.u32() // default sample description index
			mv.trex.duration = r.u32()
			mv.trex.size = r.u32()
		default:
			return nil
		}
		if r.bad {
			return invalid("moov/mvex/"+typ, "truncated")
		}
		return nil
	})
}

// parseTrak returns nil for a track that is not audio.
func parseTrak(data []byte) (*trakInfo, error) {
	const path = "moov/trak"
	k, err := first(path, data, "tkhd", "edts", "mdia")
	if err != nil {
		return nil, err
	}
	m, err := first(path+"/mdia", k["mdia"], "mdhd", "hdlr", "minf")
	if err != nil {
		return nil, err
	}
	hdlr := m["hdlr"]
	if len(hdlr) < 12 || string(hdlr[8:12]) != "soun" {
		return nil, nil
	}
	t := &trakInfo{}
	r := rd{b: k["tkhd"]}
	v, _ := r.versioned()
	if v == 1 {
		r.take(16)
	} else {
		r.take(8)
	}
	t.id = r.u32()
	if r.bad {
		return nil, invalid(path+"/tkhd", "truncated")
	}
	r = rd{b: m["mdhd"]}
	v, _ = r.versioned()
	if v == 1 {
		r.take(16)
		t.track.Timescale = r.u32()
		t.mdhdDuration = r.u64()
	} else {
		r.take(8)
		t.track.Timescale = r.u32()
		t.mdhdDuration = uint64(r.u32())
		if t.mdhdDuration == math.MaxUint32 {
			t.mdhdDuration = 0
		}
	}
	if r.bad || t.track.Timescale == 0 {
		return nil, invalid(path+"/mdia/mdhd", "missing or zero timescale")
	}
	if t.mdhdDuration == math.MaxUint64 {
		t.mdhdDuration = 0
	}
	if edts := k["edts"]; edts != nil {
		e, err := first(path+"/edts", edts, "elst")
		if err != nil {
			return nil, err
		}
		t.elst = e["elst"]
	}
	mi, err := first(path+"/mdia/minf", m["minf"], "stbl")
	if err != nil {
		return nil, err
	}
	if err := t.tables.parse(mi["stbl"], &t.track); err != nil {
		return nil, err
	}
	return t, nil
}

// edit returns the priming and length from the first real edit; without an
// edit list the length comes from mdhd and is 0 when that is unknown too.
func (t *trakInfo) edit(movieTS uint32) (priming, length int64) {
	length = int64(min(t.mdhdDuration, 1<<62))
	r := rd{b: t.elst}
	v, _ := r.versioned()
	n := r.u32()
	if r.bad {
		return 0, length
	}
	for range min(n, 64) {
		var dur uint64
		var mt int64
		if v == 1 {
			dur, mt = r.u64(), int64(r.u64())
		} else {
			dur, mt = uint64(r.u32()), int64(int32(r.u32()))
		}
		r.u32() // media rate
		if r.bad {
			break
		}
		if mt < 0 {
			continue
		}
		if movieTS == 0 {
			movieTS = t.track.Timescale
		}
		if dur > 0 {
			return mt, rescale(dur, movieTS, t.track.Timescale)
		}
		return mt, max(length-mt, 0)
	}
	return 0, length
}
