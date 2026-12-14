package engine

import (
	"bytes"
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thesyncim/gopus/container/ogg"
)

// The fixtures are 0.5 s of stereo Opus, 0.1 s of silence and then a 440 Hz
// tone, made with ffmpeg:
//
//	SRC='aevalsrc=0|0:d=0.1:s=48000[a];sine=f=440:d=0.4:r=48000,aformat=channel_layouts=stereo[b];[a][b]concat=n=2:v=0:a=1[o]'
//	ffmpeg -y -filter_complex "$SRC" -map '[o]' -c:a libopus -b:a 64k -cluster_time_limit 100 tone.webm
//	ffmpeg -y -filter_complex "$SRC" -map '[o]' -c:a libopus -b:a 64k -cluster_time_limit 100 \
//	    -reserve_index_space 200 -cues_to_front 1 tone-cues.webm
//
// tone.webm has its Cues after the clusters, tone-cues.webm before them (the
// layout YouTube serves).

// remaining counts the frames d still yields.
func remaining(t *testing.T, d decoder) int64 {
	t.Helper()
	buf := make([]float32, 1024*d.format().channels)
	var n int64
	for {
		got, err := d.read(buf)
		n += int64(got / d.format().channels)
		if err != nil {
			require.ErrorIs(t, err, io.EOF)
			return n
		}
	}
}

func openWebM(t *testing.T, url string) decoder {
	t.Helper()
	in, err := openInput(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = in.close() })
	d, err := newWebM(in)
	require.NoError(t, err)
	return d
}

func TestWebM(t *testing.T) {
	ref := openFile(t, filepath.Join("testdata", "tone.opus"))
	refStart := firstSound(t, ref)

	for _, file := range []string{"tone.webm", "tone-cues.webm"} {
		t.Run(file, func(t *testing.T) {
			path := filepath.Join("testdata", file)
			d := openWebM(t, path)
			assert.Equal(t, format{rate: 48000, channels: 2}, d.format())
			assert.InDelta(t, 0.5, float64(d.length())/48000, 0.003, "length")
			assert.InDelta(t, 0.1, float64(firstSound(t, d))/48000, 0.003, "sound starts")
			assert.Equal(t, int64(24000), remaining(t, openWebM(t, path)), "frames played after the end trim")
			assert.InDelta(t, refStart, firstSound(t, openWebM(t, path)), 48*3, "same timing as the Ogg path")

			d = openWebM(t, path)
			require.NoError(t, d.seek(int64(0.05*48000)))
			assert.InDelta(t, 0.05, float64(firstSound(t, d))/48000, 0.003, "sound after a seek")

			// Backward and forward again.
			d = openWebM(t, path)
			require.NoError(t, seekTo(d, 40000, 0))
			require.NoError(t, d.seek(0))
			assert.InDelta(t, 0.1, float64(firstSound(t, d))/48000, 0.003, "sound after seeking back")
		})
	}
}

func TestWebMSeekFarPastEnd(t *testing.T) {
	for _, frame := range []int64{1 << 50, math.MaxInt64} {
		d := openWebM(t, filepath.Join("testdata", "tone-cues.webm"))
		require.NoError(t, d.seek(frame))
		assert.Zero(t, remaining(t, d), "seek to %d", frame)
	}
}

func TestWebMOverHTTP(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "tone-cues.webm"))
	require.NoError(t, err)

	t.Run("with ranges", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
		}))
		defer srv.Close()
		d := openWebM(t, srv.URL)
		assert.InDelta(t, 0.1, float64(firstSound(t, d))/48000, 0.003)
		require.NoError(t, d.seek(int64(0.05*48000)))
		assert.InDelta(t, 0.05, float64(firstSound(t, d))/48000, 0.003, "seek back")
		require.NoError(t, d.seek(int64(0.3*48000)))
		// Block times are whole milliseconds, so a seek lands within 1 ms.
		assert.InDelta(t, 0.2*48000, remaining(t, d), 48, "frames left after seeking forward")
	})

	t.Run("without ranges", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
		}))
		defer srv.Close()
		d := openWebM(t, srv.URL)
		assert.InDelta(t, 0.1, float64(firstSound(t, d))/48000, 0.003)

		d = openWebM(t, srv.URL)
		require.NoError(t, seekTo(d, 12000, 0), "a forward seek reads on")
		assert.Equal(t, int64(12000), remaining(t, d), "frames left after reading on")
		assert.ErrorIs(t, d.seek(0), errNotSeekable)
	})
}

func TestOpusChannels(t *testing.T) {
	for _, tt := range []struct {
		family, channels uint8
		ok               bool
	}{
		{0, 1, true}, {0, 2, true}, {1, 2, true},
		{1, 3, false}, {1, 6, false}, {0, 3, false}, {2, 2, false}, {255, 1, false},
	} {
		_, err := opusChannels(&ogg.OpusHead{MappingFamily: tt.family, Channels: tt.channels})
		if tt.ok {
			assert.NoError(t, err, "family %d, %d channels", tt.family, tt.channels)
			continue
		}
		assert.ErrorIs(t, err, errUnsupportedFm, "family %d, %d channels", tt.family, tt.channels)
	}
}

func TestWebMOtherCodecNeedsMPV(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "tone.webm"))
	require.NoError(t, err)
	require.Equal(t, 1, bytes.Count(body, []byte("A_OPUS")))
	body = bytes.Replace(body, []byte("A_OPUS"), []byte("A_OPUX"), 1)
	path := filepath.Join(t.TempDir(), "other.webm")
	require.NoError(t, os.WriteFile(path, body, 0o644))

	in, err := openInput(context.Background(), path)
	require.NoError(t, err)
	defer in.close()
	_, err = newWebM(in)
	assert.ErrorIs(t, err, errNeedsMPV)
}

// Damaged files end the track with a plain error: no panic, no file name in
// the text.
func TestWebMHostile(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("testdata", "tone-cues.webm"))
	require.NoError(t, err)
	patch := func(f func(b []byte)) []byte {
		b := bytes.Clone(good)
		f(b)
		return b
	}
	head := bytes.Index(good, []byte("OpusHead"))
	cluster := bytes.Index(good, []byte{0x1F, 0x43, 0xB6, 0x75})
	require.True(t, head > 0 && cluster > head)

	for _, tt := range []struct {
		name string
		file []byte
		want error
	}{
		{"junk", bytes.Repeat([]byte("junk"), 64), errBadFile},
		{"three channels in a stereo header", patch(func(b []byte) { b[head+9] = 3 }), errBadFile},
		{"mapping table missing", patch(func(b []byte) { b[head+18] = 1 }), errBadFile},
		{"truncated", good[:cluster+200], nil},
		{"corrupt packets", patch(func(b []byte) {
			for i := cluster + 20; i < len(b)-40; i++ {
				b[i] = 0xFF
			}
		}), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "secret-name.webm")
			require.NoError(t, os.WriteFile(path, tt.file, 0o644))
			in, err := openInput(context.Background(), path)
			require.NoError(t, err)
			defer in.close()

			d, err := newWebM(in)
			if err == nil {
				buf := make([]float32, 4096)
				for err == nil {
					_, err = d.read(buf)
				}
				assert.NoError(t, d.seek(0))
				_, _ = d.read(buf)
			}
			require.Error(t, err)
			if tt.want != nil {
				assert.ErrorIs(t, err, tt.want)
			}
			assert.NotContains(t, err.Error(), "secret-name")
		})
	}
}
