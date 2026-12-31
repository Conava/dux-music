// Package remux rewrites the containers YouTube serves into the ones other
// players and tag editors read: WebM/Opus becomes Ogg Opus and fragmented
// MP4/AAC becomes a classic M4A with its index in front. Nothing is decoded or
// re-encoded.
package remux

import (
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"time"

	"github.com/thesyncim/gopus/container/ogg"

	"github.com/duxlabs-dev/dux-music/core/internal/container/webm"
)

const (
	opusRate = 48000
	// pageSamples is the audio a data page holds, about a second.
	pageSamples = opusRate
	// maxPageSegments and maxPacket keep a packet on one Ogg page.
	maxPageSegments = 255
	maxPacket       = 255*255 - 1
	// shortSlack is how much shorter than the container states the output may
	// be before the input counts as cut off.
	shortSlack = 100 * time.Millisecond
	opusVendor = "dmusic"
)

// ErrNotOpus is returned when the WebM file holds another codec.
var ErrNotOpus = errors.New("remux: the WebM audio isn't Opus")

// WebMToOgg copies the Opus packets of a WebM file into an Ogg Opus stream
// with its original timing, pre-skip and end trimming. The OpusTags packet
// carries a vendor string and no tags.
func WebMToOgg(dst io.Writer, src io.ReadSeeker) error {
	dm, err := webm.Open(src, src)
	if err != nil {
		return fmt.Errorf("remux: reading the WebM file: %w", err)
	}
	tr := dm.Track()
	if tr.CodecID != "A_OPUS" {
		return ErrNotOpus
	}
	head, err := ogg.ParseOpusHead(tr.CodecPrivate)
	if err != nil {
		return fmt.Errorf("remux: the WebM Opus header is invalid: %w", err)
	}
	if tr.CodecDelay > 0 {
		head.PreSkip = uint16(min(samples48k(tr.CodecDelay), 1<<16-1))
	}
	w := &pageWriter{dst: dst, serial: rand.Uint32()}
	if err := w.header(head); err != nil {
		return err
	}

	var total, discard int64
	for {
		p, err := dm.ReadPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("remux: reading the WebM audio: %w", err)
		}
		n, ok := packetSamples(p.Data)
		if !ok || len(p.Data) > maxPacket {
			return fmt.Errorf("remux: the WebM file holds an invalid Opus packet at %v", p.Time)
		}
		if err := w.add(p.Data, int64(n)); err != nil {
			return err
		}
		total += int64(n)
		discard = samples48k(p.DiscardPadding)
	}
	if total == 0 {
		return errors.New("remux: the WebM file holds no audio")
	}
	// The container's own length leaves out the pre-skip; output shorter than
	// it means the input ended early.
	playable := total - int64(head.PreSkip) - discard
	if want := dm.Duration(); want > 0 && playable < samples48k(want-shortSlack) {
		return fmt.Errorf("remux: the WebM file ends at %v of %v", sampleDur(playable), want)
	}
	return w.finish(discard)
}

func samples48k(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64(d/time.Second*opusRate) + int64(d%time.Second)*opusRate/int64(time.Second)
}

func sampleDur(n int64) time.Duration {
	return time.Duration(n) * time.Second / opusRate
}

// opusFrame is the frame length in 48 kHz samples by TOC configuration
// (RFC 6716, 3.1).
var opusFrame = [32]int{
	480, 960, 1920, 2880, 480, 960, 1920, 2880, 480, 960, 1920, 2880,
	480, 960, 480, 960,
	120, 240, 480, 960, 120, 240, 480, 960, 120, 240, 480, 960, 120, 240, 480, 960,
}

// packetSamples returns how many 48 kHz samples a packet decodes to.
func packetSamples(p []byte) (int, bool) {
	if len(p) == 0 {
		return 0, false
	}
	frames := 1
	switch p[0] & 3 {
	case 1, 2:
		frames = 2
	case 3:
		if len(p) < 2 {
			return 0, false
		}
		frames = int(p[1] & 63)
	}
	n := opusFrame[p[0]>>3] * frames
	return n, n > 0 && n <= 5760
}

// pageWriter writes Ogg pages: the two header packets on a page each, then
// data pages that hold about a second of packets.
type pageWriter struct {
	dst    io.Writer
	serial uint32
	seq    uint32
	// granule counts the samples of the packets on pages written so far.
	granule  int64
	pending  []byte
	segments []byte
	pSamples int64
}

func (w *pageWriter) header(head *ogg.OpusHead) error {
	for i, data := range [][]byte{head.Encode(), (&ogg.OpusTags{Vendor: opusVendor}).Encode()} {
		flags := byte(0)
		if i == 0 {
			flags = ogg.PageFlagBOS
		}
		if err := w.page(flags, 0, ogg.BuildSegmentTable(len(data)), data); err != nil {
			return err
		}
	}
	return nil
}

func (w *pageWriter) page(flags byte, granule int64, segments, payload []byte) error {
	pg := ogg.Page{HeaderType: flags, GranulePos: uint64(granule), SerialNumber: w.serial,
		PageSequence: w.seq, Segments: segments, Payload: payload}
	w.seq++
	_, err := w.dst.Write(pg.Encode())
	return err
}

// add queues a packet of n samples, writing the pending page first when the
// packet would not fit or the page holds enough audio.
func (w *pageWriter) add(data []byte, n int64) error {
	seg := ogg.BuildSegmentTable(len(data))
	if len(w.segments)+len(seg) > maxPageSegments || w.pSamples >= pageSamples {
		if err := w.flush(0, 0); err != nil {
			return err
		}
	}
	w.pending = append(w.pending, data...)
	w.segments = append(w.segments, seg...)
	w.pSamples += n
	return nil
}

// flush writes the pending packets as one page; trim cuts samples off its
// granule, which never drops below the previous page's.
func (w *pageWriter) flush(flags byte, trim int64) error {
	next := w.granule + w.pSamples
	err := w.page(flags, max(next-trim, w.granule), w.segments, w.pending)
	w.granule = next
	w.pending, w.segments, w.pSamples = w.pending[:0], w.segments[:0], 0
	return err
}

// finish writes the last page, its granule cut by the end padding.
func (w *pageWriter) finish(discard int64) error {
	return w.flush(ogg.PageFlagEOS, discard)
}
