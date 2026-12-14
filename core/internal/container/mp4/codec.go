package mp4

import "slices"

// parseStsd reads the first audio sample entry into tr.
func parseStsd(p []byte, tr *Track) error {
	const path = "stbl/stsd"
	r := rd{b: p}
	r.versioned()
	if r.u32() == 0 || r.bad {
		return invalid(path, "no sample entry")
	}
	var entry []byte
	var typ string
	err := walk(path, r.b, func(t string, payload []byte) error {
		if entry == nil {
			typ, entry = t, payload
		}
		return nil
	})
	if err != nil {
		return err
	}
	// AudioSampleEntry: 6 reserved bytes, data reference index, then the sound
	// description. Version 1 and 2 (QuickTime) add 16 and 36 bytes.
	e := rd{b: entry}
	e.take(8)
	version := e.u16()
	e.take(6)
	tr.Channels = int(e.u16())
	e.take(6)
	tr.SampleRate = int(e.u32() >> 16)
	switch version {
	case 1:
		e.take(16)
	case 2:
		e.take(36)
	}
	if e.bad {
		return invalid(path+"/"+typ, "truncated sample entry")
	}
	if tr.SampleRate == 0 {
		tr.SampleRate = int(tr.Timescale)
	}
	tr.Codec = typ
	sub, err := first(path+"/"+typ, e.b, "esds", "wave", "alac", "dOps")
	if err != nil {
		return err
	}
	switch typ {
	case "mp4a":
		return parseMp4a(sub, tr)
	case "alac":
		tr.Codec = "alac"
		tr.Config = slices.Clone(sub["alac"])
	case "Opus":
		tr.Codec = "opus"
		tr.Config = slices.Clone(sub["dOps"])
	}
	return nil
}

func parseMp4a(sub map[string][]byte, tr *Track) error {
	esds := sub["esds"]
	if esds == nil && sub["wave"] != nil {
		w, err := first("stbl/stsd/mp4a/wave", sub["wave"], "esds")
		if err != nil {
			return err
		}
		esds = w["esds"]
	}
	if esds == nil {
		return nil
	}
	oti, asc := parseESDS(esds)
	if oti != 0x40 && oti != 0x67 {
		return nil
	}
	if len(asc) < 2 {
		return invalid("stbl/stsd/mp4a/esds", "no AudioSpecificConfig")
	}
	tr.Codec = "aac"
	tr.Config = slices.Clone(asc)
	return nil
}

// descriptor reads one MPEG-4 descriptor header and returns its tag, body and
// the rest of the data.
func descriptor(b []byte) (tag byte, body, rest []byte, ok bool) {
	if len(b) < 2 {
		return 0, nil, nil, false
	}
	tag = b[0]
	n, i := 0, 1
	for ; i < len(b) && i < 5; i++ {
		n = n<<7 | int(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			i++
			break
		}
	}
	if i > len(b) || n > len(b)-i {
		return 0, nil, nil, false
	}
	return tag, b[i : i+n], b[i+n:], true
}

// parseESDS returns the object type and the decoder config of an esds box.
func parseESDS(p []byte) (oti byte, asc []byte) {
	if len(p) < 4 {
		return 0, nil
	}
	tag, es, _, ok := descriptor(p[4:])
	if !ok || tag != 0x03 || len(es) < 3 {
		return 0, nil
	}
	flags := es[2]
	es = es[3:]
	if flags&0x80 != 0 {
		es = es[min(2, len(es)):]
	}
	if flags&0x40 != 0 && len(es) > 0 {
		es = es[min(1+int(es[0]), len(es)):]
	}
	if flags&0x20 != 0 {
		es = es[min(2, len(es)):]
	}
	for len(es) > 0 {
		var body []byte
		tag, body, es, ok = descriptor(es)
		if !ok {
			return 0, nil
		}
		if tag != 0x04 || len(body) < 13 {
			continue
		}
		oti = body[0]
		inner := body[13:]
		for len(inner) > 0 {
			t, b, rest, ok := descriptor(inner)
			if !ok {
				break
			}
			if t == 0x05 {
				return oti, b
			}
			inner = rest
		}
		return oti, nil
	}
	return 0, nil
}
