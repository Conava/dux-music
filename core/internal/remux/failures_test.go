package remux

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fullDisk takes room bytes, then refuses.
type fullDisk struct{ room int }

var errFull = errors.New("no space left")

func (d *fullDisk) Write(p []byte) (int, error) {
	if len(p) > d.room {
		return 0, errFull
	}
	d.room -= len(p)
	return len(p), nil
}

func (*fullDisk) Seek(int64, int) (int64, error) { return 0, nil }

// A copy that can't be written whole is an error, wherever it stops.
func TestAFullDiskIsReported(t *testing.T) {
	frag, webm := mp4Fixture(t, "tone-frag.m4a"), webmFixture(t, "tone.webm")
	ogg, err := toOgg(t, webm)
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		write func(*fullDisk) error
		size  int
	}{
		"m4a":     {func(d *fullDisk) error { return FMP4ToM4A(d, bytes.NewReader(frag)) }, 2000},
		"classic": {func(d *fullDisk) error { return FMP4ToM4A(d, bytes.NewReader(mp4Fixture(t, "tone.m4a"))) }, 2000},
		"ogg":     {func(d *fullDisk) error { return WebMToOgg(d, bytes.NewReader(webm)) }, len(ogg)},
	} {
		for _, room := range []int{0, 60, tc.size - 100} {
			assert.ErrorIs(t, tc.write(&fullDisk{room: room}), errFull, "%s with room for %d", name, room)
		}
	}
}

// Whether a file is fragmented is told from its boxes, which may lie.
func TestTheBoxesAheadOfTheAudio(t *testing.T) {
	free := box("free")
	classic := mp4Fixture(t, "tone-fast.m4a")
	large := append(append(u32(1), "free"...), u64(16)...)
	for _, tc := range []struct {
		name, want string
		data       []byte
	}{
		{name: "a 64-bit box before a classic file", data: append(bytes.Clone(large), classic...)},
		{name: "a box below a header", data: append(u32(4), "free"...), want: "invalid box size"},
		{name: "a 64-bit size below a header", data: append(append(u32(1), "free"...), u64(8)...), want: "invalid box size"},
		{name: "a 64-bit size cut off", data: append(u32(1), "free"...), want: "reading the MP4 file"},
		{name: "a box to the end", data: append(u32(0), "free"...), want: "reading the MP4 file"},
		{name: "nothing but boxes", data: bytes.Repeat(free, 65), want: "too many boxes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := toM4A(tc.data)
			if tc.want == "" {
				require.NoError(t, err)
				assert.Equal(t, tc.data, out)
				return
			}
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// Priming goes back only into an edit that is there, and never a long one.
func TestPrimingThatCantBeRestored(t *testing.T) {
	classic := mp4Fixture(t, "tone.m4a")
	rewritten, err := toM4A(mp4Fixture(t, "tone-frag.m4a"))
	require.NoError(t, err)
	edts := bytes.Index(classic, []byte("edts"))
	require.Positive(t, edts)
	without := bytes.Clone(classic)
	copy(without[edts:], "free")
	two := bytes.Clone(classic)
	two[bytes.Index(two, []byte("elst"))+11] = 2
	ref, err := os.Open("../container/mp4/testdata/tone.m4a")
	require.NoError(t, err)
	defer ref.Close()
	// As if the last packet had started 50 ms earlier before the move.
	last := lastPacket(t, ref) - 50*time.Millisecond
	for name, data := range map[string][]byte{
		"not an mp4":         []byte("text"),
		"no edit list":       without,
		"a rewritten file":   rewritten,
		"more than one edit": two,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.m4a")
			require.NoError(t, os.WriteFile(path, data, 0o600))
			f, err := os.OpenFile(path, os.O_RDWR, 0)
			require.NoError(t, err)
			defer f.Close()
			assert.Error(t, RestorePriming(f, last, 400*time.Millisecond))
			_, err = f.Seek(0, io.SeekStart)
			require.NoError(t, err)
			after, err := io.ReadAll(f)
			require.NoError(t, err)
			assert.Equal(t, data, after, "the file is left as it was")
		})
	}
}
