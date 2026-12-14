package engine

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixtures are 0.5 s of 44.1 kHz stereo, 0.1 s of silence and then a 440 Hz
// tone, made with ffmpeg:
//
//	SRC='aevalsrc=if(lt(t\,0.1)\,0\,0.5*sin(2*PI*440*t)):s=44100:d=0.5:c=stereo'
//	ffmpeg -f lavfi -i "$SRC" -c:a aac -b:a 128k tone.m4a
//	ffmpeg -f lavfi -i "$SRC" -c:a aac -b:a 128k -movflags +dash+global_sidx -frag_duration 100000 tone-frag.m4a
//	ffmpeg -f lavfi -i "$SRC" -c:a aac -b:a 128k -f adts tone.aac
//	ffmpeg -f lavfi -i 'aevalsrc=if(lt(t\,0.1)\,0\,0.5*sin(2*PI*440*t)):s=8000:d=0.2:c=mono' -c:a alac tone-alac.m4a
//
// tone.m4a has its index after the media data. The HE-AAC files are the MIT
// licensed testdata/he_44100.aac and testdata/hev2_44100.aac of
// github.com/gen2brain/aac (0.42 and 0.46 s of music, implicit SBR, the second
// with parametric stereo), remuxed:
//
//	ffmpeg -i he_44100.aac -c copy tone-he.m4a
//	ffmpeg -i hev2_44100.aac -c copy tone-hev2.m4a

func openMP4(t *testing.T, url string) decoder {
	t.Helper()
	in, err := openInput(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = in.close() })
	d, err := newMP4(in)
	require.NoError(t, err)
	return d
}

func openADTS(t *testing.T, url string) decoder {
	t.Helper()
	in, err := openInput(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = in.close() })
	d, err := newADTS(in)
	require.NoError(t, err)
	return d
}

func TestMP4(t *testing.T) {
	// The fragmented file has no edit list, so the encoder's 1024 frames of
	// delay stay in it.
	for _, tt := range []struct {
		file  string
		delay float64
	}{{"tone.m4a", 0}, {"tone-frag.m4a", 1024.0 / 44100}} {
		t.Run(tt.file, func(t *testing.T) {
			path := filepath.Join("testdata", tt.file)
			d := openMP4(t, path)
			assert.Equal(t, format{rate: 44100, channels: 2}, d.format())
			assert.InDelta(t, 0.5+tt.delay, float64(d.length())/44100, 0.001, "length")
			assert.Equal(t, d.length(), remaining(t, openMP4(t, path)), "frames played are the length")
			assert.InDelta(t, 0.1+tt.delay, float64(firstSound(t, d))/44100, 0.005, "sound starts")

			d = openMP4(t, path)
			require.NoError(t, d.seek(int64(0.05*44100)))
			assert.InDelta(t, 0.05+tt.delay, float64(firstSound(t, d))/44100, 0.005, "sound after a seek")

			d = openMP4(t, path)
			require.NoError(t, d.seek(15000))
			assert.Equal(t, d.length()-15000, remaining(t, d), "frames left after a seek")
			require.NoError(t, d.seek(0))
			assert.InDelta(t, 0.1+tt.delay, float64(firstSound(t, d))/44100, 0.005, "sound after seeking back")
		})
	}
}

// With implicit signalling the output rate (and with PS the channel count)
// only shows after the first access unit. 18432 and 20480 frames are the
// durations ffprobe reports for the two files.
func TestMP4HEAAC(t *testing.T) {
	for _, tt := range []struct {
		file   string
		frames int64
	}{
		{"tone-he.m4a", 18432},
		{"tone-hev2.m4a", 20480},
	} {
		t.Run(tt.file, func(t *testing.T) {
			path := filepath.Join("testdata", tt.file)
			d := openMP4(t, path)
			assert.Equal(t, format{rate: 44100, channels: 2}, d.format())
			assert.Equal(t, tt.frames, d.length())
			assert.Equal(t, tt.frames, remaining(t, openMP4(t, path)))

			d = openMP4(t, path)
			peak := 0.0
			buf := make([]float32, 4096)
			for {
				n, err := d.read(buf)
				for _, v := range buf[:n] {
					peak = math.Max(peak, math.Abs(float64(v)))
				}
				if err != nil {
					break
				}
			}
			assert.Greater(t, peak, 0.1, "decoded audio")
			assert.Less(t, peak, 1.5)

			// The pre-roll after a seek covers SBR's warm-up, so the rest
			// is the same length and the audio is as loud.
			d = openMP4(t, path)
			require.NoError(t, d.seek(9000))
			assert.Equal(t, tt.frames-9000, remaining(t, d))
		})
	}
}

// samples is everything d still plays.
func samples(t *testing.T, d decoder) []float32 {
	t.Helper()
	var all []float32
	buf := make([]float32, 4096)
	for {
		n, err := d.read(buf)
		all = append(all, buf[:n]...)
		if err != nil {
			return all
		}
	}
}

// A seek decodes ahead of its target so that the codec's history is warm:
// what follows is what playing straight through gives.
func TestMP4SeekMatchesPlayingThrough(t *testing.T) {
	const frame = 9000
	for _, file := range []string{"tone.m4a", "tone-frag.m4a", "tone-he.m4a", "tone-hev2.m4a"} {
		t.Run(file, func(t *testing.T) {
			path := filepath.Join("testdata", file)
			all := samples(t, openMP4(t, path))
			d := openMP4(t, path)
			require.NoError(t, d.seek(frame))
			got := samples(t, d)
			want := all[frame*d.format().channels:]
			require.Len(t, got, len(want))
			var worst float64
			for i := range got {
				worst = math.Max(worst, math.Abs(float64(got[i]-want[i])))
			}
			assert.Less(t, worst, 0.001)
		})
	}
}

func TestMP4SeekFarPastEnd(t *testing.T) {
	for _, frame := range []int64{1 << 50, math.MaxInt64, -5} {
		d := openMP4(t, filepath.Join("testdata", "tone-frag.m4a"))
		require.NoError(t, d.seek(frame))
		if frame < 0 {
			assert.Equal(t, d.length(), remaining(t, d))
			continue
		}
		assert.Zero(t, remaining(t, d), "seek to %d", frame)
	}
}

func TestMP4OverHTTP(t *testing.T) {
	serve := func(t *testing.T, file string, ranges bool) string {
		body, err := os.ReadFile(filepath.Join("testdata", file))
		require.NoError(t, err)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ranges {
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
				return
			}
			_, _ = w.Write(body)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}

	t.Run("with ranges", func(t *testing.T) {
		for _, file := range []string{"tone.m4a", "tone-frag.m4a"} {
			delay := map[string]float64{"tone.m4a": 0, "tone-frag.m4a": 1024.0 / 44100}[file]
			d := openMP4(t, serve(t, file, true))
			assert.InDelta(t, 0.1+delay, float64(firstSound(t, d))/44100, 0.005, file)
			require.NoError(t, d.seek(int64(0.05*44100)))
			assert.InDelta(t, 0.05+delay, float64(firstSound(t, d))/44100, 0.005, "%s seek back", file)
			require.NoError(t, d.seek(15000))
			assert.Equal(t, d.length()-15000, remaining(t, d), "%s frames left after seeking forward", file)
		}
	})

	t.Run("without ranges", func(t *testing.T) {
		url := serve(t, "tone-frag.m4a", false)
		d := openMP4(t, url)
		assert.InDelta(t, 0.1232, float64(firstSound(t, d))/44100, 0.005)

		d = openMP4(t, url)
		require.NoError(t, seekTo(d, 12000, 0), "a forward seek reads on")
		assert.Equal(t, d.length()-12000, remaining(t, d))
		assert.ErrorIs(t, d.seek(0), errNotSeekable)
	})

	t.Run("index at the end without ranges", func(t *testing.T) {
		url := serve(t, "tone.m4a", false)
		in, err := openInput(context.Background(), url)
		require.NoError(t, err)
		defer in.close()
		_, err = newMP4(in)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "can't seek")
		assert.NotContains(t, err.Error(), "127.0.0.1")
	})
}

func TestMP4OtherCodecNeedsMPV(t *testing.T) {
	in, err := openInput(context.Background(), filepath.Join("testdata", "tone-alac.m4a"))
	require.NoError(t, err)
	defer in.close()
	_, err = newMP4(in)
	assert.ErrorIs(t, err, errNeedsMPV)
}

func TestADTS(t *testing.T) {
	path := filepath.Join("testdata", "tone.aac")
	d := openADTS(t, path)
	assert.Equal(t, format{rate: 44100, channels: 2}, d.format())
	// A raw stream has no edit list: the encoder's 1024 frames of delay stay.
	assert.InDelta(t, 0.5341, float64(d.length())/44100, 0.001, "length")
	assert.Equal(t, d.length(), remaining(t, openADTS(t, path)))
	assert.InDelta(t, 0.1232, float64(firstSound(t, d))/44100, 0.005, "sound starts")

	d = openADTS(t, path)
	require.NoError(t, d.seek(15000))
	assert.Equal(t, d.length()-15000, remaining(t, d))
	require.NoError(t, d.seek(0))
	assert.InDelta(t, 0.1232, float64(firstSound(t, d))/44100, 0.005, "sound after seeking back")

	for _, frame := range []int64{1 << 50, math.MaxInt64} {
		d = openADTS(t, path)
		require.NoError(t, d.seek(frame))
		assert.Zero(t, remaining(t, d), "seek to %d", frame)
	}
}

func TestADTSOverHTTP(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "tone.aac"))
	require.NoError(t, err)
	for _, ranges := range []bool{true, false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ranges {
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
				return
			}
			_, _ = w.Write(body)
		}))
		d := openADTS(t, srv.URL)
		assert.InDelta(t, 0.1232, float64(firstSound(t, d))/44100, 0.005, "ranges %v", ranges)
		if ranges {
			require.NoError(t, d.seek(15000))
			assert.NotZero(t, remaining(t, d))
		} else {
			assert.ErrorIs(t, d.seek(0), errNotSeekable)
		}
		srv.Close()
	}
}

// Damaged files end the track with a plain error: no panic, no file name in
// the text.
func TestMP4Hostile(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("testdata", "tone-frag.m4a"))
	require.NoError(t, err)
	patch := func(f func(b []byte)) []byte {
		b := bytes.Clone(good)
		f(b)
		return b
	}
	esds := bytes.Index(good, []byte("esds"))
	mdat := bytes.Index(good, []byte("moof"))
	require.True(t, esds > 0 && mdat > 0)
	asc := bytes.Index(good[esds:], []byte{0x05, 0x80, 0x80, 0x80}) + esds + 5
	require.True(t, asc > esds)

	for _, tt := range []struct {
		name string
		file []byte
		want error
	}{
		{"junk", bytes.Repeat([]byte("junk"), 64), errBadFile},
		{"AAC main profile", patch(func(b []byte) { b[asc] = 0x08 | b[asc]&7 }), errNeedsMPV},
		{"truncated", good[:mdat+300], nil},
		{"corrupt packets", patch(func(b []byte) {
			for i := mdat + 200; i < len(b); i += 3 {
				b[i] = 0xFF
			}
		}), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "secret-name.m4a")
			require.NoError(t, os.WriteFile(path, tt.file, 0o644))
			in, err := openInput(context.Background(), path)
			require.NoError(t, err)
			defer in.close()

			d, err := newMP4(in)
			if err == nil {
				buf := make([]float32, 4096)
				for err == nil {
					_, err = d.read(buf)
				}
				assert.NoError(t, d.seek(0))
				_, _ = d.read(buf)
			}
			if tt.want == nil && err != nil {
				assert.NotErrorIs(t, err, errNeedsMPV)
			}
			if tt.want != nil {
				require.ErrorIs(t, err, tt.want)
			}
			if err != nil {
				assert.NotContains(t, err.Error(), "secret-name")
			}
		})
	}
}

func TestADTSHostile(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("testdata", "tone.aac"))
	require.NoError(t, err)
	for name, file := range map[string][]byte{
		"junk":      bytes.Repeat([]byte("junk"), 64),
		"truncated": good[:1500],
		"corrupt": func() []byte {
			b := bytes.Clone(good)
			for i := 400; i < len(b); i += 3 {
				b[i] = 0xFF
			}
			return b
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "secret-name.aac")
			require.NoError(t, os.WriteFile(path, file, 0o644))
			in, err := openInput(context.Background(), path)
			require.NoError(t, err)
			defer in.close()
			d, err := newADTS(in)
			if err == nil {
				buf := make([]float32, 4096)
				for err == nil {
					_, err = d.read(buf)
				}
				assert.NoError(t, d.seek(0))
				_, _ = d.read(buf)
			}
			if err != nil {
				assert.NotContains(t, err.Error(), "secret-name")
			}
		})
	}
}
