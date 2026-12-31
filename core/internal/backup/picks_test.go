package backup

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Which library a song plays from comes back with the libraries.
func TestPicksGoWithTheLibraries(t *testing.T) {
	pick := func(song, from string) library.Pick {
		return library.Pick{Library: libID, ID: song, PickLibrary: libID, PickID: from}
	}
	open := func(d Dirs) *library.Store {
		s, err := library.Open(ctx, d.libraryDB())
		require.NoError(t, err)
		return s
	}
	set := func(d Dirs, picks ...library.Pick) {
		setLibrary(t, d, server("https://music.example"), "")
		s := open(d)
		defer s.Close()
		require.NoError(t, s.RestorePicks(ctx, picks, false))
		for _, p := range picks {
			got, ok := s.Pick(ctx, source.Ref{Library: p.Library, ID: p.ID})
			require.True(t, ok)
			require.Equal(t, p.PickID, got.ID)
		}
	}
	old := newDirs(t)
	set(old, pick("one", "a"), pick("two", "b"))
	file := create(t, old)

	for mode, want := range map[string][]library.Pick{
		Replace: {pick("one", "a"), pick("two", "b")},
		Add:     {pick("one", "mine"), pick("three", "c"), pick("two", "b")},
	} {
		t.Run(mode, func(t *testing.T) {
			d := newDirs(t)
			set(d, pick("one", "mine"), pick("three", "c"))
			restore(t, d, file, map[string]string{"libraries": mode})
			s := open(d)
			defer s.Close()
			got, err := s.Picks(ctx)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
	t.Run("a library that isn't there", func(t *testing.T) {
		s := open(newDirs(t))
		defer s.Close()
		require.NoError(t, s.AddLibrary(ctx, server("https://music.example")))
		gone := library.Pick{Library: libID, ID: "one", PickLibrary: "gone", PickID: "a"}
		require.NoError(t, s.RestorePicks(ctx, []library.Pick{gone, pick("two", "b")}, true))
		got, err := s.Picks(ctx)
		require.NoError(t, err)
		assert.Equal(t, []library.Pick{pick("two", "b")}, got)
	})
}
