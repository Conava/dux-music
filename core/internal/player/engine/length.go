package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/mewkiz/flac/frame"

	"github.com/duxlabs-dev/dux-music/core/internal/container/mp4"
	"github.com/duxlabs-dev/dux-music/core/internal/container/webm"
)

const (
	// lengthTail is how much of a file's end Length reads, and lengthSlack how
	// much of that may be missing: codecs pad and drop a few packets.
	lengthTail  = time.Second
	lengthSlack = lengthTail / 10
	// maxFlacTail holds the last frame of any FLAC file in use.
	maxFlacTail = 1 << 20
)

var errCutShort = errors.New("the file ends before its audio does")

// Length is how long the file at path plays. It reads the audio at the end as
// well: the length in a header says nothing about a file that was cut short.
func Length(ctx context.Context, path string) (time.Duration, error) {
	in, err := openInput(ctx, path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.close() }()
	var length time.Duration
	err = safely(func() error {
		length, err = checkedLength(in)
		return err
	})
	return length, err
}

func checkedLength(in input) (time.Duration, error) {
	dec, err := newDecoder(in)
	if errors.Is(err, errNeedsMPV) {
		return packetLength(in)
	}
	if err != nil {
		return 0, err
	}
	rate := int64(dec.format().rate)
	if d, ok := dec.(*flacDec); ok {
		n, err := flacEnd(in, d)
		return framesToDuration(n, rate), err
	}
	total := dec.length()
	from := max(total-rate*int64(lengthTail)/int64(time.Second), 0)
	if err := dec.seek(from); err != nil {
		return 0, err
	}
	want := total - from
	buf := make([]float32, 4096*dec.format().channels)
	var got int64
	for got < want {
		n, err := dec.read(buf)
		got += int64(n / dec.format().channels)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if total == 0 || framesToDuration(want-got, rate) > lengthSlack {
		return 0, errCutShort
	}
	return framesToDuration(total, rate), nil
}

// flacEnd is the sample after the last whole frame. Seeking there would decode
// the whole file when it has no seek table.
func flacEnd(in input, d *flacDec) (int64, error) {
	rs := in.seeker()
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	tail := make([]byte, min(size, maxFlacTail))
	if _, err := rs.Seek(size-int64(len(tail)), io.SeekStart); err != nil {
		return 0, err
	}
	if _, err := io.ReadFull(rs, tail); err != nil {
		return 0, err
	}
	for i := len(tail) - 2; i >= 0; i-- {
		if tail[i] != 0xFF || tail[i+1]&0xFE != 0xF8 {
			continue
		}
		fr, err := frame.New(bytes.NewReader(tail[i:]))
		if err != nil {
			continue
		}
		if fr.BitsPerSample == 0 {
			fr.BitsPerSample = d.s.Info.BitsPerSample
		}
		if fr.Parse() != nil {
			continue
		}
		first := fr.Num
		if fr.HasFixedBlockSize {
			first *= uint64(d.s.Info.BlockSizeMax)
		}
		if end := first + uint64(fr.BlockSize); end >= d.s.Info.NSamples {
			return int64(end), nil
		}
		break
	}
	return 0, errCutShort
}

// packetLength is the length of a codec the engine can't decode, from its
// packets.
func packetLength(in input) (time.Duration, error) {
	rs := in.seeker()
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	head := make([]byte, 64)
	if _, err := io.ReadFull(rs, head); err != nil {
		return 0, errBadFile
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	var length, end time.Duration
	switch sniff(head) {
	case "mp4":
		dm, err := mp4.Open(rs, rs)
		if err != nil {
			return 0, err
		}
		if length, err = dm.ScanDuration(); err != nil {
			return 0, err
		}
		if _, err := dm.Seek(max(length-lengthTail, 0)); err != nil {
			return 0, err
		}
		for {
			p, err := dm.ReadPacket()
			if err != nil {
				break
			}
			end = framesToDuration(p.Time+p.Duration, int64(dm.Track().Timescale))
		}
	case "webm":
		dm, err := webm.Open(rs, rs)
		if err != nil {
			return 0, err
		}
		length = dm.Duration()
		if _, err := dm.Seek(max(length-lengthTail, 0)); err != nil {
			return 0, err
		}
		for {
			p, err := dm.ReadPacket()
			if err != nil {
				break
			}
			end = p.Time + p.Duration
		}
	default:
		return 0, errNeedsMPV
	}
	if length <= 0 || end < length-lengthSlack {
		return 0, errCutShort
	}
	return length, nil
}
