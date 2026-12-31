package remux

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/container/ogg"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/container/webm"
)

func webmFixture(t *testing.T, name string) []byte {
	t.Helper()
	for _, dir := range []string{"../container/webm/testdata", "testdata"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return b
		}
	}
	t.Fatalf("fixture %s not found", name)
	return nil
}

func toOgg(t *testing.T, data []byte) ([]byte, error) {
	t.Helper()
	var out bytes.Buffer
	err := WebMToOgg(&out, bytes.NewReader(data))
	return out.Bytes(), err
}

// pages parses every page, which checks its CRC.
func pages(t *testing.T, data []byte) []*ogg.Page {
	t.Helper()
	var out []*ogg.Page
	for len(data) > 0 {
		p, n, err := ogg.ParsePage(data)
		require.NoError(t, err, "page %d", len(out))
		out = append(out, p)
		data = data[n:]
	}
	return out
}

func TestWebMToOggKeepsLengthAndAudio(t *testing.T) {
	src := webmFixture(t, "tone.webm")
	out, err := toOgg(t, src)
	require.NoError(t, err)

	ps := pages(t, out)
	require.GreaterOrEqual(t, len(ps), 3)
	assert.True(t, ps[0].IsBOS())
	assert.True(t, ps[len(ps)-1].IsEOS())
	assert.Equal(t, "OpusHead", string(ps[0].Payload[:8]))
	assert.Equal(t, "OpusTags", string(ps[1].Payload[:8]))
	prev := uint64(0)
	for i, p := range ps {
		assert.Equal(t, ps[0].SerialNumber, p.SerialNumber)
		assert.Equal(t, uint32(i), p.PageSequence)
		assert.GreaterOrEqual(t, p.GranulePos, prev)
		prev = p.GranulePos
	}

	dm, err := webm.Open(bytes.NewReader(src), bytes.NewReader(src))
	require.NoError(t, err)
	head, err := ogg.ParseOpusHead(ps[0].Payload)
	require.NoError(t, err)
	assert.Equal(t, uint16(samples48k(dm.Track().CodecDelay)), head.PreSkip)
	playable := int64(ps[len(ps)-1].GranulePos) - int64(head.PreSkip)
	assert.InDelta(t, dm.Duration().Seconds(), sampleDur(playable).Seconds(), 0.02, "length within a frame")

	// Every packet comes back unchanged and decodes.
	var want [][]byte
	for {
		p, err := dm.ReadPacket()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		want = append(want, p.Data)
	}
	r, err := ogg.NewReader(bytes.NewReader(out))
	require.NoError(t, err)
	dec, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(opusRate, int(head.Channels)))
	require.NoError(t, err)
	pcm := make([]float32, 5760*int(head.Channels))
	var decoded int
	for i := 0; ; i++ {
		pk, _, err := r.ReadPacket()
		if err == io.EOF {
			require.Len(t, want, i)
			break
		}
		require.NoError(t, err)
		assert.Equal(t, want[i], pk)
		n, err := dec.Decode(pk, pcm)
		require.NoError(t, err)
		decoded += n
	}
	assert.InDelta(t, int(ps[len(ps)-1].GranulePos), decoded, 960)
}

func TestWebMToOggIsReadByOtherTools(t *testing.T) {
	out, err := toOgg(t, webmFixture(t, "tone.webm"))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "tone.opus")
	require.NoError(t, os.WriteFile(path, out, 0o600))

	props, err := taglib.ReadProperties(path)
	require.NoError(t, err)
	assert.InDelta(t, 0.5, props.Length.Seconds(), 0.03)
	assert.Equal(t, uint(2), props.Channels)

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	got, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "null", "-").CombinedOutput()
	require.NoError(t, err, string(got))
	assert.Empty(t, strings.TrimSpace(string(got)), "ffmpeg reports no errors")
	probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	require.NoError(t, err)
	secs, err := strconv.ParseFloat(strings.TrimSpace(string(probe)), 64)
	require.NoError(t, err)
	assert.InDelta(t, 0.5, secs, 0.03)
}

func TestPageWriterSplitsAboutEverySecond(t *testing.T) {
	packet := []byte{0xfc, 1, 2, 3, 4} // CELT fullband, 20 ms
	n, ok := packetSamples(packet)
	require.True(t, ok)
	require.Equal(t, 960, n)

	var buf bytes.Buffer
	w := &pageWriter{dst: &buf, serial: 7}
	head := ogg.DefaultOpusHead(opusRate, 2)
	require.NoError(t, w.header(head))
	const count = 120 // 2.4 s
	for range count {
		require.NoError(t, w.add(packet, int64(n)))
	}
	require.NoError(t, w.finish(500))

	ps := pages(t, buf.Bytes())
	require.Len(t, ps, 2+3)
	var granules []uint64
	for _, p := range ps[2:] {
		granules = append(granules, p.GranulePos)
	}
	assert.Equal(t, []uint64{50 * 960, 100 * 960, count*960 - 500}, granules)
	assert.True(t, ps[4].IsEOS())
	assert.False(t, ps[3].IsEOS())
}

func TestPageWriterTrimNeverGoesBelowThePreviousPage(t *testing.T) {
	var buf bytes.Buffer
	w := &pageWriter{dst: &buf}
	require.NoError(t, w.header(ogg.DefaultOpusHead(opusRate, 2)))
	for range 51 {
		require.NoError(t, w.add([]byte{0xfc, 0}, 960))
	}
	require.NoError(t, w.finish(5000))
	ps := pages(t, buf.Bytes())
	require.Len(t, ps, 4)
	assert.Equal(t, ps[2].GranulePos, ps[3].GranulePos)
}

func TestWebMToOggRejectsBadInput(t *testing.T) {
	good := webmFixture(t, "tone.webm")
	damaged := bytes.Clone(good)
	cluster := bytes.Index(damaged, []byte{0x1f, 0x43, 0xb6, 0x75})
	require.Positive(t, cluster)
	for i := cluster; i < cluster+16; i++ {
		damaged[i] = 0xff
	}
	tests := []struct {
		name string
		data []byte
		is   error
	}{
		{"empty", nil, nil},
		{"text", []byte("not a webm file at all"), nil},
		{"head only", good[:20], nil},
		{"cut in the first cluster", good[:len(good)/2], nil},
		{"cut after the head", good[:len(good)/4], nil},
		{"damaged cluster header", damaged, nil},
		{"damaged Opus header", bytes.Replace(good, []byte("OpusHead"), []byte("OpusHeax"), 1), nil},
		{"no audio after the head", good[:cluster], nil},
		{"vorbis audio", webmFixture(t, "tone-vorbis.webm"), ErrNotOpus},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := toOgg(t, tc.data)
			require.Error(t, err)
			if tc.is != nil {
				assert.ErrorIs(t, err, tc.is)
			}
			assert.NotContains(t, err.Error(), "panic")
		})
	}
}

func TestPacketSamplesRejectsBadPackets(t *testing.T) {
	n, ok := packetSamples([]byte{0x01})
	assert.True(t, ok)
	assert.Equal(t, 960, n, "two frames of 10 ms")
	for name, p := range map[string][]byte{
		"empty":            nil,
		"code 3, no count": {0x03},
		"code 3, 0 frames": {0x03, 0},
		"over 120 ms":      {0x1b, 3}, // 60 ms, 3 frames: config 3 is 60 ms SILK
	} {
		_, ok := packetSamples(p)
		assert.False(t, ok, name)
	}
}
