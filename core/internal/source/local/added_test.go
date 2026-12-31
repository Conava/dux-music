package local

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.senan.xyz/taglib"

	"github.com/duxlabs-dev/dux-music/core/internal/tagwrite"
)

// A song was added when it was first stored: rewriting its file later, by a
// tag editor or by writing a rating into it, leaves that date.
func TestASongKeepsTheDateItWasAddedOn(t *testing.T) {
	then := time.Now().Add(-30 * 24 * time.Hour).Truncate(time.Second)
	for name, rewrite := range map[string]func(*testing.T, string){
		"retagged": func(t *testing.T, path string) {
			require.NoError(t, taglib.WriteTags(path, tags("Renamed", "Ann", "Other Album", "1"), 0))
		},
		"a rating written into it": func(t *testing.T, path string) {
			wrote, err := tagwrite.Write(path, tagwrite.Mark{Rating: 5}, tagwrite.Fields{Rating: true})
			require.NoError(t, err)
			require.True(t, wrote)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			path := filepath.Join(root, "A/one.wav")
			writeWAV(t, path, tags("One", "Ann", "Ex", "1"))
			require.NoError(t, os.Chtimes(path, then, then))
			s, _ := newLibrary(t, root, nil)
			dates := func() map[string]int64 {
				_, err := s.Scan(ctx, nil)
				require.NoError(t, err)
				artists, err := s.Artists(ctx)
				require.NoError(t, err)
				albums, err := s.Albums(ctx, artists[0].ID)
				require.NoError(t, err)
				out := map[string]int64{}
				for _, a := range albums {
					album, err := s.Album(ctx, a.ID)
					require.NoError(t, err)
					assert.Equal(t, then.Unix(), album.Added, "album %s", album.Name)
					for _, tr := range album.Tracks {
						out[filepath.Base(tr.Title)] = tr.Added
					}
				}
				return out
			}
			require.Equal(t, map[string]int64{"One": then.Unix()}, dates())

			rewrite(t, path)
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Greater(t, info.ModTime().Unix(), then.Unix())
			after := dates()
			require.Len(t, after, 1)
			for _, at := range after {
				assert.Equal(t, then.Unix(), at)
			}
		})
	}
}

func TestANewFileHasItsOwnDate(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	then := time.Now().Add(-30 * 24 * time.Hour).Truncate(time.Second)
	old, fresh := filepath.Join(root, "A/one.wav"), filepath.Join(root, "A/two.wav")
	writeWAV(t, old, tags("One", "Ann", "Ex", "1"))
	require.NoError(t, os.Chtimes(old, then, then))
	s, store := newLibrary(t, root, nil)
	_, err := s.Scan(ctx, nil)
	require.NoError(t, err)

	writeWAV(t, fresh, tags("Two", "Ann", "Ex", "2"))
	_, err = s.Scan(ctx, nil)
	require.NoError(t, err)
	recent, err := store.Recent(ctx, 10)
	require.NoError(t, err)
	require.Len(t, recent, 2)
	require.NotNil(t, recent[0].Track)
	assert.Equal(t, "Two", recent[0].Track.Title)
	assert.Greater(t, recent[0].Track.Added, then.Unix())
	assert.Equal(t, then.Unix(), recent[1].Track.Added)
}
