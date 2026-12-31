package engine

import (
	"errors"
	"io"
	"math"
	"time"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/container/ogg"

	"github.com/duxlabs-dev/dux-music/core/internal/container/webm"
)

// webmDec decodes Opus in WebM or Matroska at 48 kHz, mono or stereo. Packet
// times count the pre-skip, which is dropped from the output.
type webmDec struct {
	in   input
	dm   *webm.Demuxer
	dec  *gopus.Decoder
	ch   int
	gain float32
	pre  int64
	// preRoll is the audio to decode before a seek target, in frames.
	preRoll int64
	frames  int64
	// at is the output frame of the first sample of left (or of the next
	// packet); output before want is dropped, packets that end before from
	// (in packet time) aren't decoded.
	at, want, from int64
	out            []float32
	left           []float32
}

// defaultPreRoll is used when the file doesn't state SeekPreRoll (RFC 7845, 4.6).
const defaultPreRoll = 80 * time.Millisecond

func newWebM(in input) (decoder, error) {
	dm, err := webm.Open(in.r, in.seeker())
	if err != nil {
		return nil, errBadFile
	}
	tr := dm.Track()
	if tr.CodecID != "A_OPUS" {
		return nil, errNeedsMPV
	}
	head, err := ogg.ParseOpusHead(tr.CodecPrivate)
	if err != nil {
		return nil, errBadFile
	}
	ch, err := opusChannels(head)
	if err != nil {
		return nil, err
	}
	cfg := gopus.DefaultDecoderConfig(opusRate, ch)
	dec, err := gopus.NewDecoder(cfg)
	if err != nil {
		return nil, errUnsupportedFm
	}

	pre := int64(head.PreSkip)
	if tr.CodecDelay > 0 {
		pre = durFrames(tr.CodecDelay)
	}
	preRoll := tr.SeekPreRoll
	if preRoll <= 0 {
		preRoll = defaultPreRoll
	}
	// Duration already leaves out CodecDelay; a file without one still
	// counts the header's pre-skip.
	// It can exceed what plays by the last packet's DiscardPadding, which is
	// only known once that packet is read.
	frames := durFrames(dm.Duration())
	if frames > 0 && tr.CodecDelay <= 0 {
		frames = max(frames-pre, 0)
	}
	return &webmDec{in: in, dm: dm, dec: dec, ch: ch, pre: pre, at: -pre, frames: frames,
		preRoll: durFrames(preRoll),
		gain:    float32(math.Pow(10, float64(head.OutputGain)/256/20)),
		out:     make([]float32, cfg.MaxPacketSamples*ch)}, nil
}

func (d *webmDec) format() format { return format{rate: opusRate, channels: d.ch} }
func (d *webmDec) length() int64  { return d.frames }

func (d *webmDec) read(dst []float32) (int, error) {
	for len(d.left) == 0 {
		pkt, err := d.dm.ReadPacket()
		if err != nil {
			if errors.Is(err, webm.ErrInvalid) {
				return 0, errBadFile
			}
			if err = eof(err); errors.Is(err, io.EOF) {
				return 0, io.EOF
			}
			return 0, errBadFile
		}
		start := durFrames(pkt.Time)
		if pkt.Duration > 0 && start+durFrames(pkt.Duration) <= d.from {
			continue
		}
		n, err := d.dec.Decode(pkt.Data, d.out)
		if err != nil {
			return 0, errBadFile
		}
		d.at = start - d.pre
		n -= int(min(durFrames(pkt.DiscardPadding), int64(n)))
		buf := d.out[:n*d.ch]
		if drop := d.want - d.at; drop > 0 {
			drop = min(drop, int64(n))
			buf = buf[drop*int64(d.ch):]
		}
		d.left = buf
	}
	n := copy(dst[:len(dst)-len(dst)%d.ch], d.left)
	for i := range dst[:n] {
		dst[i] *= d.gain
	}
	d.left = d.left[n:]
	return n, nil
}

func (d *webmDec) seek(frame int64) error {
	if d.in.seeker() == nil {
		return errNotSeekable
	}
	frame = min(max(frame, 0), maxSeekFrames)
	from := max(frame+d.pre-d.preRoll, 0)
	if _, err := d.dm.Seek(framesDur(from)); err != nil {
		return errBadFile
	}
	d.from = from
	d.dec.Reset()
	d.left, d.want, d.at = nil, frame, -d.pre
	return nil
}

// durFrames converts to 48 kHz frames without overflowing on huge times;
// negative durations count as 0.
func durFrames(t time.Duration) int64 {
	if t <= 0 {
		return 0
	}
	return int64(t/time.Second)*opusRate + (int64(t%time.Second)*opusRate+int64(time.Second)/2)/int64(time.Second)
}

// maxSeekFrames keeps a seek's time inside time.Duration (about 190 years).
const maxSeekFrames = 1 << 48

func framesDur(n int64) time.Duration {
	n = min(max(n, 0), maxSeekFrames+opusRate)
	return time.Duration(n/opusRate)*time.Second + time.Duration(n%opusRate)*time.Second/opusRate
}

// opusChannels accepts mono and stereo in mapping family 0 or 1.
func opusChannels(h *ogg.OpusHead) (int, error) {
	if h.MappingFamily != ogg.MappingFamilyRTP && h.MappingFamily != ogg.MappingFamilyVorbis || h.Channels > 2 {
		return 0, errUnsupportedFm
	}
	return int(h.Channels), nil
}
