package remux

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/aac"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/container/mp4"
)

func mp4Fixture(t *testing.T, name string) []byte {
	t.Helper()
	for _, dir := range []string{"../container/mp4/testdata", "testdata"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return b
		}
	}
	t.Fatalf("fixture %s not found", name)
	return nil
}

// memFile is an in-memory io.WriteSeeker.
type memFile struct{ bytes.Buffer }

func (*memFile) Seek(int64, int) (int64, error) { return 0, nil }

func toM4A(data []byte) ([]byte, error) {
	var out memFile
	err := FMP4ToM4A(&out, bytes.NewReader(data))
	return out.Bytes(), err
}

func openMP4(t *testing.T, data []byte) *mp4.Demuxer {
	t.Helper()
	r := bytes.NewReader(data)
	d, err := mp4.Open(r, r)
	require.NoError(t, err)
	return d
}

func packets(t *testing.T, d *mp4.Demuxer) []mp4.Packet {
	t.Helper()
	var out []mp4.Packet
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return out
		}
		require.NoError(t, err)
		out = append(out, p)
	}
}

func topBoxes(t *testing.T, data []byte) []string {
	t.Helper()
	var out []string
	for off := 0; off < len(data); {
		size := int(binary.BigEndian.Uint32(data[off:]))
		require.GreaterOrEqual(t, size, 8)
		out = append(out, string(data[off+4:off+8]))
		off += size
	}
	return out
}

func TestFMP4ToM4AWritesAFaststartFileWithTheSameAudio(t *testing.T) {
	for _, name := range []string{"tone-frag.m4a", "tone-frag-nosidx.m4a"} {
		t.Run(name, func(t *testing.T) {
			src := mp4Fixture(t, name)
			out, err := toM4A(src)
			require.NoError(t, err)
			assert.Equal(t, []string{"ftyp", "moov", "mdat"}, topBoxes(t, out))
			assert.Equal(t, "M4A ", string(out[8:12]))

			in, got := openMP4(t, src), openMP4(t, out)
			want := packets(t, in)
			assert.Equal(t, in.Track().Config, got.Track().Config)
			assert.Equal(t, in.Track().SampleRate, got.Track().SampleRate)
			assert.Equal(t, in.Track().Channels, got.Track().Channels)
			assert.Equal(t, in.Track().Timescale, got.Track().Timescale)
			assert.Equal(t, want, packets(t, got))
			assert.InDelta(t, 0.5, got.Duration().Seconds(), 0.025)
		})
	}
}

func TestFMP4ToM4AIsReadByOtherToolsAndSeeks(t *testing.T) {
	src := mp4Fixture(t, "tone-frag.m4a")
	out, err := toM4A(src)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "tone.m4a")
	require.NoError(t, os.WriteFile(path, out, 0o600))

	props, err := taglib.ReadProperties(path)
	require.NoError(t, err)
	assert.Equal(t, "mp4", props.Format)
	assert.Equal(t, "aac", props.InnerCodec)
	assert.InDelta(t, 0.5, props.Length.Seconds(), 0.03)
	assert.Equal(t, uint(44100), props.SampleRate)

	// Playing from the start and after a seek gives the source's samples.
	d := openMP4(t, out)
	cfg, err := aac.ParseConfig(d.Track().Config)
	require.NoError(t, err)
	dec, err := aac.NewDecoder(cfg)
	require.NoError(t, err)
	frames := 0
	for _, p := range packets(t, d) {
		pcm, err := dec.Decode(nil, p.Data)
		require.NoError(t, err)
		frames += len(pcm)
	}
	assert.Positive(t, frames)

	byTime := map[int64][]byte{}
	for _, p := range packets(t, openMP4(t, src)) {
		byTime[p.Time] = p.Data
	}
	got, err := d.Seek(300 * time.Millisecond)
	require.NoError(t, err)
	assert.InDelta(t, 0.3, got.Seconds(), 0.025, "lands on the sample at or before the target")
	p, err := d.ReadPacket()
	require.NoError(t, err)
	assert.Equal(t, byTime[p.Time], p.Data)

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	// Floats, because integer output is rounded differently on ARM.
	pcm := func(file string) []byte {
		b, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-c:a", "pcm_f32le", "-f", "f32le", "-").Output()
		require.NoError(t, err)
		return b
	}
	srcPath := filepath.Join(t.TempDir(), "src.m4a")
	require.NoError(t, os.WriteFile(srcPath, src, 0o600))
	// The source's last sample runs past the stated length; ffmpeg trims it
	// from the rewritten file only.
	have, full := pcm(path), pcm(srcPath)
	assert.True(t, bytes.HasPrefix(full, have), "ffmpeg decodes the same audio")
	assert.Less(t, len(full)-len(have), 1024*2*4)
	probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	require.NoError(t, err)
	secs, err := strconv.ParseFloat(strings.TrimSpace(string(probe)), 64)
	require.NoError(t, err)
	assert.InDelta(t, 0.5, secs, 0.03)
}

func TestFMP4ToM4ACopiesClassicFilesAsTheyAre(t *testing.T) {
	for _, name := range []string{"tone.m4a", "tone-fast.m4a"} {
		src := mp4Fixture(t, name)
		out, err := toM4A(src)
		require.NoError(t, err)
		assert.Equal(t, src, out, name)
	}
}

func TestFMP4ToM4ARejectsBadInput(t *testing.T) {
	good := mp4Fixture(t, "tone-frag.m4a")
	tests := []struct {
		name string
		data []byte
		is   error
	}{
		{"empty", nil, nil},
		{"text", []byte("this is not an mp4 file"), nil},
		{"cut in the head", good[:60], nil},
		{"cut in the media", good[:len(good)*2/3], nil},
		{"no codec setup", bytes.Replace(good, []byte("esds"), []byte("free"), 1), nil},
		{"fragmented ALAC", mp4Fixture(t, "tone-frag-alac.m4a"), ErrNotAAC},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := toM4A(tc.data)
			require.Error(t, err)
			if tc.is != nil {
				assert.ErrorIs(t, err, tc.is)
			}
		})
	}
}

// A moov with 64-bit offsets and an edit list is read back by the demuxer.
func TestMoovWithLargeOffsetsAndPrimingReadsBack(t *testing.T) {
	src := mp4Fixture(t, "tone-frag.m4a")
	in := openMP4(t, src)
	tr := in.Track()
	tr.Priming = 1024
	want := packets(t, in)
	tab := &sampleTable{}
	var data []byte
	for _, p := range want {
		tab.sizes = append(tab.sizes, uint32(len(p.Data)))
		tab.durs = append(tab.durs, uint32(p.Duration))
		tab.bytes += int64(len(p.Data))
		tab.media += p.Duration
		tab.maxSize = max(tab.maxSize, uint32(len(p.Data)))
		data = append(data, p.Data...)
	}
	ftyp := box("ftyp", []byte("M4A "), u32(0), []byte("M4A "))
	start := int64(len(ftyp) + len(tab.moov(tr, 0, true)) + 8)
	file := append(append(ftyp, tab.moov(tr, start, true)...), box("mdat", data)...)

	assert.Contains(t, string(file), "co64")
	d := openMP4(t, file)
	assert.Equal(t, int64(1024), d.Track().Priming)
	assert.Equal(t, tab.media-1024, d.Track().Length)
	assert.Equal(t, want, packets(t, d))
}

func TestESDescriptorCarriesTheConfig(t *testing.T) {
	asc := []byte{0x12, 0x10}
	d := esDescriptor(asc, 100, 200, 150)
	assert.True(t, bytes.Contains(d, append([]byte{0x05, 0x80, 0x80, 0x80, 0x02}, asc...)))
	assert.Equal(t, byte(0x03), d[0])
}
