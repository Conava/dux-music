package engine

import (
	"errors"
	"io"
	"time"

	"github.com/gen2brain/aac"

	"github.com/duxlabs-dev/dux-music/core/internal/container/mp4"
)

// mp4Dec decodes AAC in MP4 one access unit at a time. Packet times count the
// encoder's priming, which is dropped from the output.
type mp4Dec struct {
	in  input
	dm  *mp4.Demuxer
	dec *aac.Decoder
	fmt format
	ts  int64
	// prime is the priming and total the playable length, in output frames;
	// total is 0 when unknown.
	prime, total int64
	// preRoll is the audio to decode before a seek target, in output frames.
	preRoll int64
	// want is the first output frame to play after a seek; units that end
	// before from (in raw output frames, priming included) aren't decoded.
	want, from int64
	pcm        []float32
	left       []float32
}

// Units to decode and drop after Decoder.Reset: the transform's overlap needs
// one more than it spans; SBR and PS need their envelopes and QMF history to
// settle.
const (
	preRollUnitsLC  = 2
	preRollUnitsSBR = 4
)

func newMP4(in input) (decoder, error) {
	dm, err := mp4.Open(in.r, in.seeker())
	switch {
	case errors.Is(err, mp4.ErrIndexAtEnd):
		return nil, err
	case err != nil:
		return nil, errBadFile
	}
	tr := dm.Track()
	if tr.Codec != "aac" {
		return nil, errNeedsMPV
	}
	if tr.Timescale == 0 {
		return nil, errBadFile
	}
	cfg, err := aac.ParseConfig(tr.Config)
	if err != nil {
		return nil, aacErr(err)
	}
	dec, err := aac.NewDecoder(cfg)
	if err != nil {
		return nil, aacErr(err)
	}
	d := &mp4Dec{in: in, dm: dm, dec: dec, ts: int64(tr.Timescale)}

	// Implicit SBR and PS only show in the first unit, and the output rate
	// and channels follow from them, so decode it before reporting a format.
	pkt, err := dm.ReadPacket()
	if err != nil {
		return nil, errBadFile
	}
	if d.pcm, err = dec.Decode(nil, pkt.Data); err != nil {
		return nil, errBadFile
	}
	cfg = dec.Config()
	d.fmt = outFormat(cfg)
	if !d.fmt.valid() {
		return nil, errUnsupportedFm
	}
	if len(d.pcm) == 0 || len(d.pcm)%d.fmt.channels != 0 {
		return nil, errBadFile
	}
	units := int64(preRollUnitsLC)
	if cfg.SBR || cfg.PS {
		units = preRollUnitsSBR
	}
	d.preRoll = units * int64(len(d.pcm)/d.fmt.channels)
	d.prime = d.toFrames(tr.Priming)
	d.total = d.toFrames(tr.Length)
	if err := d.place(pkt); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return d, nil
}

func outFormat(cfg aac.Config) format {
	rate := cfg.SampleRate
	if (cfg.SBR || cfg.PS) && cfg.ExtSampleRate > 0 {
		rate = cfg.ExtSampleRate
	}
	return format{rate: rate, channels: cfg.Channels}
}

func aacErr(err error) error {
	if errors.Is(err, aac.ErrUnsupported) {
		return errNeedsMPV
	}
	return errBadFile
}

func (d *mp4Dec) format() format { return d.fmt }
func (d *mp4Dec) length() int64  { return d.total }

func (d *mp4Dec) read(dst []float32) (int, error) {
	ch := d.fmt.channels
	for len(d.left) == 0 {
		pkt, err := d.dm.ReadPacket()
		if err != nil {
			if errors.Is(err, mp4.ErrInvalid) {
				return 0, errBadFile
			}
			if err = eof(err); errors.Is(err, io.EOF) {
				return 0, io.EOF
			}
			return 0, errBadFile
		}
		if pkt.Duration > 0 && d.toFrames(pkt.Time)+d.toFrames(pkt.Duration) <= d.from {
			continue
		}
		if d.pcm, err = d.dec.Decode(d.pcm[:0], pkt.Data); err != nil {
			return 0, errBadFile
		}
		if d.dec.Config().Channels != ch || len(d.pcm)%ch != 0 {
			return 0, errBadFile
		}
		if err := d.place(pkt); err != nil {
			return 0, err
		}
	}
	n := copy(dst[:len(dst)-len(dst)%ch], d.left)
	d.left = d.left[n:]
	return n, nil
}

// place sets left to the part of the decoded unit that plays: after the
// priming and the seek target, before the end of the edit list.
func (d *mp4Dec) place(pkt mp4.Packet) error {
	ch := int64(d.fmt.channels)
	start := d.toFrames(pkt.Time) - d.prime
	n := int64(len(d.pcm)) / ch
	if d.total > 0 {
		if start >= d.total {
			return io.EOF
		}
		n = min(n, d.total-start)
	}
	drop := min(max(d.want, 0)-start, n)
	d.left = d.pcm[max(drop, 0)*ch : n*ch]
	return nil
}

func (d *mp4Dec) seek(frame int64) error {
	if d.in.seeker() == nil {
		return errNotSeekable
	}
	frame = min(max(frame, 0), int64(d.fmt.rate)<<32)
	from := max(frame+d.prime-d.preRoll, 0)
	if _, err := d.dm.Seek(d.toDuration(from)); err != nil {
		if errors.Is(err, mp4.ErrNotSeekable) {
			return errNotSeekable
		}
		return errBadFile
	}
	d.from, d.want, d.left = from, frame, nil
	d.dec.Reset()
	return nil
}

// toFrames converts timescale units to output frames without overflowing on
// huge times; negative times count as 0.
func (d *mp4Dec) toFrames(t int64) int64 {
	if t <= 0 {
		return 0
	}
	rate := int64(d.fmt.rate)
	secs, rem := min(t/d.ts, 1<<40), t%d.ts
	return secs*rate + rem*rate/d.ts
}

func (d *mp4Dec) toDuration(frames int64) time.Duration {
	return framesToDuration(frames, int64(d.fmt.rate))
}

// framesToDuration converts output frames at rate to a time, clamped to
// what a time.Duration holds.
func framesToDuration(frames, rate int64) time.Duration {
	frames = min(max(frames, 0), rate<<32)
	return time.Duration(frames/rate)*time.Second + time.Duration(frames%rate)*time.Second/time.Duration(rate)
}

// adtsDec decodes a raw AAC stream (ADTS), which has no edit list: the
// encoder's delay stays in the output.
type adtsDec struct {
	r        *aac.Reader
	fmt      format
	total    int64
	seekable bool
}

// forwardOnly hides the Seek of a reader that can't seek.
type forwardOnly struct{ io.Reader }

func newADTS(in input) (decoder, error) {
	var src io.Reader = forwardOnly{in.r}
	if rs := in.seeker(); rs != nil {
		src = rs
	}
	r, err := aac.NewReader(src)
	if err != nil {
		return nil, aacErr(err)
	}
	d := &adtsDec{r: r, fmt: outFormat(r.Config()), seekable: in.seeker() != nil}
	if !d.fmt.valid() {
		return nil, errUnsupportedFm
	}
	// Counting the frames reads the whole stream, which only a local file
	// can do cheaply.
	if in.path != "" && d.seekable {
		d.total = max(r.Length(), 0)
	}
	return d, nil
}

func (d *adtsDec) format() format { return d.fmt }
func (d *adtsDec) length() int64  { return d.total }

func (d *adtsDec) read(dst []float32) (int, error) {
	n, err := d.r.Read(dst[:len(dst)-len(dst)%d.fmt.channels])
	if n > 0 {
		return n, nil
	}
	if err = eof(err); errors.Is(err, io.EOF) {
		return 0, io.EOF
	}
	return 0, errBadFile
}

func (d *adtsDec) seek(frame int64) error {
	if !d.seekable {
		return errNotSeekable
	}
	if _, err := d.r.Seek(min(max(frame, 0), int64(d.fmt.rate)<<32), io.SeekStart); err != nil {
		return errBadFile
	}
	return nil
}
