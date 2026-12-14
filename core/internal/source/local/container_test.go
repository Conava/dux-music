package local

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestMatroskaFilesIndexWithTheirTags(t *testing.T) {
	root := t.TempDir()
	tagArgs := []string{"-metadata", "title=Tone", "-metadata", "artist=Tone Artist", "-metadata", "album=Tone Album",
		"-metadata", "track=3", "-metadata", "genre=Test"}
	for _, name := range []string{"a.mka", "b.webm"} {
		args := append([]string{"-f", "lavfi", "-i", sine, "-c:a", "libopus"}, tagArgs...)
		ffmpegMake(t, append(args, filepath.Join(root, name))...)
	}
	s, store := newLibrary(t, root, nil)
	stats, err := s.Scan(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, 2, stats.Updated)
	assert.Zero(t, stats.Failed)

	for _, name := range []string{"a.mka", "b.webm"} {
		tr, err := store.Track(context.Background(), "lib1", hashID(filepath.Join(root, name)))
		require.NoError(t, err, name)
		assert.Equal(t, "Tone", tr.Title, name)
		assert.Equal(t, "Tone Artist", tr.Artist, name)
		assert.Equal(t, "Tone Album", tr.Album, name)
		assert.Equal(t, 3, tr.TrackNo, name)
		assert.Equal(t, "Test", tr.Genre, name)
		assert.InDelta(t, 1.0, tr.Duration, 0.02, name)
	}
}

func TestWebMWithoutAudioIsNotIndexed(t *testing.T) {
	root := t.TempDir()
	ffmpegMake(t, "-f", "lavfi", "-i", "color=c=black:s=64x64:d=1", "-c:v", "libvpx", filepath.Join(root, "v.webm"))
	s, _ := newLibrary(t, root, nil)
	stats, err := s.Scan(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Failed)
	assert.Zero(t, stats.Updated)
}

func TestFragmentedM4AGetsItsDuration(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "frag.m4a")
	ffmpegMake(t, "-f", "lavfi", "-i", sine, "-c:a", "aac", "-movflags", "frag_keyframe+empty_moov+default_base_moof", path)
	it, err := readTrack(path)
	require.NoError(t, err)
	assert.InDelta(t, 1.0, it.Track.Duration, 0.05)
}

func TestMatroskaDetails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.webm")
	ffmpegMake(t, "-f", "lavfi", "-i", sine, "-ac", "2", "-c:a", "libopus", "-metadata", "title=Tone", path)
	d, err := fileDetails(path)
	require.NoError(t, err)
	assert.Equal(t, "opus", d.Codec)
	assert.Equal(t, 48000, d.SampleRate)
	assert.Equal(t, 2, d.Channels)
	assert.Equal(t, "WEBM", d.Format)
	assert.Equal(t, []string{"Tone"}, d.Tags["TITLE"])
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, info.Size(), d.Size)
}
