package remux

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/container/mp4"
)

// maxPriming is more than any AAC encoder puts before the audio.
const maxPriming = 250 * time.Millisecond

var errNoEdit = errors.New("remux: the MP4 file has no edit to set")

// RestorePriming marks the encoder's delay again in an M4A whose timestamps
// were moved to start at 0, which plays it as silence. last is where the last
// packet started before that, length how long the original plays.
func RestorePriming(f io.ReadWriteSeeker, last, length time.Duration) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	d, err := mp4.Open(f, f)
	if err != nil {
		return err
	}
	ts := d.Track().Timescale
	if ts == 0 {
		return errNoEdit
	}
	if _, err := d.Seek(max(d.Duration()-time.Second, 0)); err != nil {
		return err
	}
	var end time.Duration
	for {
		p, err := d.ReadPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		end = time.Duration(float64(p.Time) / float64(ts) * float64(time.Second))
	}
	priming := units(end-last, ts)
	if priming <= 0 {
		return nil
	}
	if end-last > maxPriming {
		return errNoEdit
	}
	return setEdit(f, priming, length)
}

func units(d time.Duration, ts uint32) int64 {
	return int64(math.Round(d.Seconds() * float64(ts)))
}

// setEdit rewrites the first track's only edit in place.
func setEdit(f io.ReadWriteSeeker, start int64, length time.Duration) error {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	moov, moovEnd, err := findBox(f, 0, size, "moov")
	if err != nil {
		return err
	}
	mvhd, _, err := findBox(f, moov, moovEnd, "mvhd")
	if err != nil {
		return err
	}
	at, end := moov, moovEnd
	for _, typ := range []string{"trak", "edts", "elst"} {
		if at, end, err = findBox(f, at, end, typ); err != nil {
			return err
		}
	}
	var head [16]byte
	if err := readAt(f, mvhd, head[:]); err != nil {
		return err
	}
	ts := binary.BigEndian.Uint32(head[12:])
	if err := readAt(f, at, head[:8]); err != nil {
		return err
	}
	dur := units(length, ts)
	if head[0] != 0 || binary.BigEndian.Uint32(head[4:8]) != 1 || end-at < 20 || dur <= 0 || dur > math.MaxUint32 {
		return errNoEdit
	}
	if _, err := f.Seek(at+8, io.SeekStart); err != nil {
		return err
	}
	_, err = f.Write(append(u32(uint32(dur)), u32(uint32(start))...))
	return err
}

func readAt(f io.ReadSeeker, off int64, p []byte) error {
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return err
	}
	_, err := io.ReadFull(f, p)
	return err
}

// findBox is where the content of the first typ box between from and to
// starts and ends.
func findBox(f io.ReadSeeker, from, to int64, typ string) (start, end int64, err error) {
	for range maxTopBoxes {
		if from+8 > to {
			break
		}
		var h [16]byte
		if err := readAt(f, from, h[:8]); err != nil {
			return 0, 0, err
		}
		size, head := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		if size == 1 {
			if err := readAt(f, from+8, h[8:]); err != nil {
				return 0, 0, err
			}
			size, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		if size < head || size > to-from {
			break
		}
		if string(h[4:8]) == typ {
			return from + head, from + size, nil
		}
		from += size
	}
	return 0, 0, errNoEdit
}
