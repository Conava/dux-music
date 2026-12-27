package tagwrite

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"
)

// TagLib reports nothing when the disk fills under its rewrite: the copy is
// short and must not take the original's place.
func TestWriteThatRunsOutOfSpaceLeavesTheFile(t *testing.T) {
	for _, name := range []string{"eg.mp3", "eg.flac", "eg.ogg", "eg.m4a"} {
		for _, lost := range []int64{200, 6000} {
			t.Run(name, func(t *testing.T) {
				path := fixture(t, name)
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				real := writeTags
				t.Cleanup(func() { writeTags = real })
				writeTags = func(p string, tags map[string][]string, o taglib.WriteOption) error {
					require.NoError(t, real(p, tags, o))
					info, err := os.Stat(p)
					require.NoError(t, err)
					return os.Truncate(p, info.Size()-min(lost, info.Size()/2))
				}

				changed, err := Write(path, Mark{Favorite: true, Rating: 4}, both)
				require.Error(t, err)
				assert.False(t, changed)
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, before, after)
				left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*"))
				assert.Empty(t, left, "no temp copy is left")
			})
		}
	}
}

func TestWriteWithoutRoomIsSkipped(t *testing.T) {
	path := fixture(t, "eg.flac")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	real := freeBytes
	t.Cleanup(func() { freeBytes = real })
	freeBytes = func(string) (uint64, error) { return uint64(len(before)) + 4096, nil }

	_, err = Write(path, Mark{Favorite: true}, both)
	var se *SkipError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, CodeNoSpace, se.Code)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

// Some MP3s carry zeros or junk before their ID3 tag.
func TestWriteKeepsAnMP3WithBytesBeforeItsTag(t *testing.T) {
	for name, before := range map[string][]byte{"zeros": make([]byte, 700), "junk": []byte("junk left by a ripper")} {
		t.Run(name, func(t *testing.T) {
			path := fixture(t, "eg.mp3")
			_, err := Write(path, Mark{Rating: 2}, both)
			require.NoError(t, err)
			tagged, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "ID3", string(tagged[:3]))
			require.NoError(t, os.WriteFile(path, append(before, tagged...), 0o600))

			changed, err := Write(path, Mark{Favorite: true, Rating: 4}, both)

			require.NoError(t, err)
			assert.True(t, changed)
		})
	}
}

// What is saved to the original while its copy is tagged isn't written over.
func TestWriteLeavesAFileThatChangedMeanwhile(t *testing.T) {
	path := fixture(t, "eg.flac")
	real := writeTags
	t.Cleanup(func() { writeTags = real })
	writeTags = func(p string, tags map[string][]string, o taglib.WriteOption) error {
		require.NoError(t, os.Chtimes(path, time.Now(), time.Now().Add(time.Hour)))
		return real(p, tags, o)
	}

	_, err := Write(path, Mark{Favorite: true}, both)

	require.ErrorContains(t, err, "changed while")
}

// A format whose audio can't be told apart is judged by its size.
func TestACopyOfAnUnknownFormatMayNotShrink(t *testing.T) {
	// An extension without an audio check; TagLib still reads it by its content.
	original := filepath.Join(t.TempDir(), "eg.oma")
	data, err := os.ReadFile(fixture(t, "eg.flac"))
	require.NoError(t, err)
	grown := append(slices.Clone(data), make([]byte, 3*otherShrink)...)
	require.NoError(t, os.WriteFile(original, grown, 0o600))
	cut := filepath.Join(t.TempDir(), "eg.oma")
	require.NoError(t, os.WriteFile(cut, data, 0o600))

	require.ErrorIs(t, verify(cut, original, nil), errDamaged)
	require.NoError(t, verify(original, original, nil))
}
