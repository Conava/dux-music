package saverules

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// forget closes the runner and removes its record of what was saved, as after
// a reinstall that kept the music folder.
func (e *env) forget(t *testing.T) {
	t.Helper()
	e.r.Close()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(filepath.Join(e.dataDir, "saved.db") + suffix)
	}
	e.reopen(t)
}

// What is in the folder already is taken as saved, not written beside itself.
func TestFilesAlreadyThereAreNotWrittenAgain(t *testing.T) {
	for _, kind := range []string{"fake", "server"} {
		t.Run(kind, func(t *testing.T) {
			e := setup(t)
			ctx := context.Background()
			lib := e.lib
			if kind == "server" {
				lib = e.add(t, "server")
			}
			e.cat.set(func() {
				e.cat.originals = map[string][]byte{"a": []byte(flacHead + "a"), "b": []byte(flacHead + "bb")}
				e.cat.suffixes = map[string]string{"a": "flac", "b": "flac"}
				for _, id := range []string{"a", "b"} {
					track := e.cat.tracks[id]
					track.Duration = 1
					e.cat.tracks[id] = track
				}
			})
			save := func() {
				_, err := e.r.SaveTracks(ctx, []source.Ref{{Library: lib, ID: "a"}, {Library: lib, ID: "b"}}, e.folder)
				require.NoError(t, err)
				e.idle(t)
			}
			save()
			first := e.files(t)
			require.Len(t, first, 2)
			asked := e.hits("a")

			e.forget(t)
			save()
			assert.ElementsMatch(t, first, e.files(t))
			for _, id := range []string{"a", "b"} {
				saved, err := e.r.isSaved(ctx, e.folder, source.Ref{Library: lib, ID: id}, true)
				require.NoError(t, err)
				assert.True(t, saved, id)
			}
			if kind == "fake" {
				assert.Equal(t, asked, e.hits("a"), "a stream in the folder isn't downloaded")
			}
		})
	}
}

// A file under the song's name that is another song, or another track's, is
// left alone and the song written beside it.
func TestOnlyTheSameSongIsAdopted(t *testing.T) {
	for name, c := range map[string]struct {
		kind string
		// change makes the file there stop being the track's.
		change func(t *testing.T, e *env, first string)
	}{
		"same size, other content": {"server", func(t *testing.T, e *env, first string) {
			require.NoError(t, os.WriteFile(first, []byte(flacHead+"z"), 0o600))
		}},
		"same title, another length": {"fake", func(_ *testing.T, e *env, _ string) {
			e.cat.set(func() {
				track := e.cat.tracks["a"]
				track.Duration = 60
				e.cat.tracks["a"] = track
			})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			ctx := context.Background()
			lib := e.lib
			if c.kind == "server" {
				lib = e.add(t, "server")
			}
			e.cat.set(func() {
				e.cat.originals = map[string][]byte{"a": []byte(flacHead + "a")}
				e.cat.suffixes = map[string]string{"a": "flac"}
				track := e.cat.tracks["a"]
				track.Duration = 1
				e.cat.tracks["a"] = track
			})
			save := func() {
				_, err := e.r.SaveTracks(ctx, []source.Ref{{Library: lib, ID: "a"}}, e.folder)
				require.NoError(t, err)
				e.idle(t)
			}
			save()
			first := e.files(t)
			require.Len(t, first, 1)

			c.change(t, e, filepath.Join(e.folder, first[0]))
			e.forget(t)
			save()

			assert.Len(t, e.files(t), 2)
		})
	}
	t.Run("another track has it", func(t *testing.T) {
		e := setup(t)
		ctx := context.Background()
		lib := e.add(t, "server")
		e.cat.set(func() {
			same := []byte(flacHead + "a")
			e.cat.originals = map[string][]byte{"a": same, "b": same}
			e.cat.suffixes = map[string]string{"a": "flac", "b": "flac"}
			twin := e.cat.tracks["a"]
			twin.ID = "b"
			e.cat.tracks["b"] = twin
		})
		for _, id := range []string{"a", "b"} {
			_, err := e.r.SaveTracks(ctx, []source.Ref{{Library: lib, ID: id}}, e.folder)
			require.NoError(t, err)
			e.idle(t)
		}
		assert.Len(t, e.files(t), 2)
	})
}
