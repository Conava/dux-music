package tagwrite

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.senan.xyz/taglib"
)

// TagLib reports no failed write, so what it wrote is compared with the
// original before it takes its place.

var errDamaged = errors.New("the copy came out damaged")

// otherShrink is how much smaller a format without an audio check may get:
// more than the marks written here ever take.
const otherShrink = 4 << 10

func verify(copyPath, original string, written map[string][]string) error {
	was, err := taglib.ReadProperties(original)
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(original), err)
	}
	now, err := taglib.ReadProperties(copyPath)
	if err != nil {
		return fmt.Errorf("%w: %w", errDamaged, err)
	}
	if d := now.Length - was.Length; d > time.Second || d < -time.Second {
		return fmt.Errorf("%w: it plays %s, the original %s", errDamaged, now.Length, was.Length)
	}
	got, err := taglib.ReadTags(copyPath)
	if err != nil {
		return fmt.Errorf("%w: %w", errDamaged, err)
	}
	for k, v := range written {
		if !slices.Equal(got[k], v) {
			return fmt.Errorf("%w: %s doesn't read back", errDamaged, k)
		}
	}
	// An original that is cut off already is no reason to leave it unwritten.
	want, known, wasErr := audioSum(original)
	sum, _, err := audioSum(copyPath)
	switch {
	case wasErr != nil:
	case err != nil:
		return fmt.Errorf("%w: %w", errDamaged, err)
	case known && !bytes.Equal(sum, want):
		return fmt.Errorf("%w: its audio differs", errDamaged)
	case known:
		return nil
	}
	a, err := os.Stat(original)
	if err != nil {
		return err
	}
	b, err := os.Stat(copyPath)
	if err != nil {
		return err
	}
	if b.Size() < a.Size()-otherShrink {
		return fmt.Errorf("%w: %d bytes of %d", errDamaged, b.Size(), a.Size())
	}
	return nil
}

// audioSum hashes the part of a file that writing tags leaves as it is. known
// is false for a format, or a layout, it can't tell that part of.
func audioSum(path string) (sum []byte, known bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	a := audio{f: f, size: info.Size()}
	h := sha256.New()
	switch strings.ToLower(filepath.Ext(path)) {
	case ".flac":
		known, err = a.flac(h)
	case ".mp3":
		known, err = a.mpeg(h)
	case ".wav":
		known, err = a.chunks(h, "data", binary.LittleEndian)
	case ".aif", ".aiff":
		known, err = a.chunks(h, "SSND", binary.BigEndian)
	case ".m4a", ".m4b", ".mp4":
		known, err = a.atoms(h)
	case ".ogg", ".oga", ".opus":
		known, err = a.pages(h)
	}
	if err != nil || !known {
		return nil, false, err
	}
	return h.Sum(nil), true, nil
}

type audio struct {
	f    *os.File
	size int64
}

func (a audio) read(at int64, n int) []byte {
	b := make([]byte, n)
	if _, err := a.f.ReadAt(b, at); err != nil {
		return nil
	}
	return b
}

func (a audio) add(w io.Writer, from, n int64) error {
	if from < 0 || n < 0 || from+n > a.size {
		return io.ErrUnexpectedEOF
	}
	_, err := io.Copy(w, io.NewSectionReader(a.f, from, n))
	return err
}

// id3Within is how far in an ID3v2 tag is looked for, behind bytes that
// don't belong there.
const id3Within = 64 << 10

// firstID3 is where the ID3v2 tags start, 0 when there is none.
func (a audio) firstID3() int64 {
	head := make([]byte, min(a.size, id3Within))
	if _, err := a.f.ReadAt(head, 0); err != nil {
		return 0
	}
	for at := 0; at+10 <= len(head); at++ {
		if h := head[at : at+10]; string(h[:3]) == "ID3" && h[3] >= 2 && h[3] <= 4 && h[4] != 0xff && h[6]|h[7]|h[8]|h[9] < 0x80 {
			return int64(at)
		}
	}
	return 0
}

// afterID3 is the offset behind the ID3v2 tags at the start.
func (a audio) afterID3() int64 {
	at := a.firstID3()
	for {
		h := a.read(at, 10)
		if h == nil || string(h[:3]) != "ID3" {
			return at
		}
		n := int64(h[6]&0x7f)<<21 | int64(h[7]&0x7f)<<14 | int64(h[8]&0x7f)<<7 | int64(h[9]&0x7f)
		if h[5]&0x10 != 0 {
			n += 10 // a footer
		}
		at += 10 + n
	}
}

// beforeTags is the offset of the ID3v1 and APE tags at the end.
func (a audio) beforeTags() int64 {
	end := a.size
	if t := a.read(end-128, 3); string(t) == "TAG" {
		end -= 128
	}
	if t := a.read(end-32, 32); t != nil && string(t[:8]) == "APETAGEX" {
		n := int64(binary.LittleEndian.Uint32(t[12:16]))
		if binary.LittleEndian.Uint32(t[20:24])&(1<<31) != 0 {
			n += 32 // a header
		}
		if n <= end {
			end -= n
		}
	}
	return end
}

func (a audio) mpeg(w io.Writer) (bool, error) {
	at, end := a.afterID3(), a.beforeTags()
	// Padding left outside the tag may go.
	for b := a.read(at, 1); at < end && b != nil && b[0] == 0; b = a.read(at, 1) {
		at++
	}
	if at >= end {
		return false, nil
	}
	return true, a.add(w, at, end-at)
}

func (a audio) flac(w io.Writer) (bool, error) {
	at := a.afterID3()
	if string(a.read(at, 4)) != "fLaC" {
		return false, nil
	}
	at += 4
	for {
		h := a.read(at, 4)
		if h == nil {
			return false, io.ErrUnexpectedEOF
		}
		at += 4 + (int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3]))
		if h[0]&0x80 != 0 {
			break
		}
	}
	end := a.size
	if string(a.read(end-128, 3)) == "TAG" {
		end -= 128
	}
	return true, a.add(w, at, end-at)
}

// chunks hashes the sample chunk of a RIFF or AIFF file.
func (a audio) chunks(w io.Writer, id string, order binary.ByteOrder) (bool, error) {
	for at := int64(12); at+8 <= a.size; {
		h := a.read(at, 8)
		if h == nil {
			break
		}
		n := int64(order.Uint32(h[4:]))
		if n > a.size-at-8 {
			return false, io.ErrUnexpectedEOF
		}
		if string(h[:4]) == id {
			return true, a.add(w, at+8, n)
		}
		at += 8 + n + n&1
	}
	return false, nil
}

// atoms hashes the mdat atoms of an MP4 file.
func (a audio) atoms(w io.Writer) (bool, error) {
	found := false
	for at := int64(0); at+8 <= a.size; {
		h := a.read(at, 8)
		if h == nil {
			break
		}
		n, head := int64(binary.BigEndian.Uint32(h)), int64(8)
		switch n {
		case 0:
			n = a.size - at
		case 1:
			long := a.read(at+8, 8)
			if long == nil {
				return false, io.ErrUnexpectedEOF
			}
			n, head = int64(binary.BigEndian.Uint64(long)), 16
		}
		if n < head {
			break
		}
		if n > a.size-at {
			return false, io.ErrUnexpectedEOF
		}
		if string(h[4:]) == "mdat" {
			if err := a.add(w, at+head, n-head); err != nil {
				return false, err
			}
			found = true
		}
		at += n
	}
	return found, nil
}

// pages hashes the Ogg pages that hold samples. The header pages, which the
// tags are in, have no position (0, or -1 while a packet goes on), and pages
// behind them are only renumbered.
func (a audio) pages(w io.Writer) (bool, error) {
	found := false
	for at := int64(0); at < a.size; {
		h := a.read(at, 27)
		if h == nil || string(h[:4]) != "OggS" {
			return false, io.ErrUnexpectedEOF
		}
		segments := a.read(at+27, int(h[26]))
		if segments == nil && h[26] > 0 {
			return false, io.ErrUnexpectedEOF
		}
		body := int64(0)
		for _, s := range segments {
			body += int64(s)
		}
		at += 27 + int64(h[26])
		if body > a.size-at {
			return false, io.ErrUnexpectedEOF
		}
		if pos := binary.LittleEndian.Uint64(h[6:14]); pos != 0 && pos != ^uint64(0) {
			if err := a.add(w, at, body); err != nil {
				return false, err
			}
			found = true
		}
		at += body
	}
	return found, nil
}
