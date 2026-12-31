package local

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// ffmpegMake runs ffmpeg with the given arguments and skips the test without it.
func ffmpegMake(t *testing.T, args ...string) {
	t.Helper()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	out, err := exec.Command(bin, append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))
}

const sine = "sine=frequency=440:duration=1:sample_rate=48000"

// The files TagLib can't read all of are read by the demuxers.
func TestMatroskaAndFragmentedMP4(t *testing.T) {
	st := testenv.NewSteps(t)
	root := t.TempDir()
	tagArgs := []string{"-metadata", "title=Tone", "-metadata", "artist=Tone Artist", "-metadata", "album=Tone Album",
		"-metadata", "track=3", "-metadata", "genre=Test"}
	webm := filepath.Join(root, "b.webm")
	for _, path := range []string{filepath.Join(root, "a.mka"), webm} {
		args := append([]string{"-f", "lavfi", "-i", sine, "-ac", "2", "-c:a", "libopus"}, tagArgs...)
		ffmpegMake(t, append(args, path)...)
	}
	ffmpegMake(t, "-f", "lavfi", "-i", "color=c=black:s=64x64:d=1", "-c:v", "libvpx", filepath.Join(root, "v.webm"))
	frag := filepath.Join(t.TempDir(), "frag.m4a")
	ffmpegMake(t, "-f", "lavfi", "-i", sine, "-c:a", "aac", "-movflags", "frag_keyframe+empty_moov+default_base_moof", frag)

	st.Step("audio is indexed with its tags, a video without audio is not")
	s, store := newLibrary(t, root, nil)
	stats, err := s.Scan(context.Background(), nil)
	require.NoError(st, err)
	assert.Equal(st, 2, stats.Updated)
	assert.Equal(st, 1, stats.Failed)
	for _, name := range []string{"a.mka", "b.webm"} {
		tr, err := store.Track(context.Background(), "lib1", hashID(filepath.Join(root, name)))
		require.NoError(st, err, name)
		assert.Equal(st, []any{"Tone", "Tone Artist", "Tone Album", 3, "Test"}, []any{tr.Title, tr.Artist, tr.Album, tr.TrackNo, tr.Genre}, name)
		assert.InDelta(st, 1.0, tr.Duration, 0.02, name)
	}

	st.Step("details of a Matroska file")
	d, err := fileDetails(webm)
	require.NoError(st, err)
	assert.Equal(st, []any{"opus", 48000, 2, "WEBM"}, []any{d.Codec, d.SampleRate, d.Channels, d.Format})
	assert.Equal(st, []string{"Tone"}, d.Tags["TITLE"])
	info, err := os.Stat(webm)
	require.NoError(st, err)
	assert.Equal(st, info.Size(), d.Size)

	st.Step("a fragmented MP4 gets its duration")
	it, err := readTrack(frag)
	require.NoError(st, err)
	assert.InDelta(st, 1.0, it.Track.Duration, 0.05)
}
