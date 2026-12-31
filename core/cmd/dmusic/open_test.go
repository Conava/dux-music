package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// What open is given: files, folders and playlist files, or one web link, and a
// folder handed to the file manager.
func TestOpenTargets(t *testing.T) {
	s := testenv.NewSteps(t)
	dir := s.TempDir()
	for _, f := range []string{"a.flac", "b.mp3", "Sub/c.opus", "notes.txt"} {
		require.NoError(s, os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755))
		require.NoError(s, os.WriteFile(filepath.Join(dir, f), nil, 0o644))
	}
	require.NoError(s, os.WriteFile(filepath.Join(dir, "mix.m3u8"), []byte("#EXTM3U\nb.mp3\nSub/c.opus\nhttp://radio/stream\ngone.flac\n"), 0o644))
	paths, skipped := openTargets([]string{
		"file://" + filepath.Join(dir, "a%2Eflac"), filepath.Join(dir, "mix.m3u8"), filepath.Join(dir, "Sub"),
		filepath.Join(dir, "notes.txt"), "https://example.com/x.mp3",
	})
	assert.Equal(s, []string{filepath.Join(dir, "a.flac"), filepath.Join(dir, "b.mp3"), filepath.Join(dir, "Sub/c.opus"), filepath.Join(dir, "Sub")}, paths)
	assert.Equal(s, 4, skipped, "the stream and missing entry of the playlist, the text file, the https URI")

	s.Step("a web link and what to do with it")
	{
		const link = "https://youtu.be/dQw4w9WgXcQ"
		for _, tt := range []struct {
			args          []string
			play, queue   bool
			action, fails string
		}{
			{args: []string{link}, action: "open"},
			{args: []string{link}, play: true, action: "play"},
			{args: []string{link}, queue: true, action: "queue"},
			{args: []string{"HTTP://youtube.com/watch?v=dQw4w9WgXcQ"}, action: "open"},
			{args: []string{"/music/a.flac"}},
			{args: []string{"file:///music/a.flac"}},
			{args: nil},
			{args: []string{link}, play: true, queue: true, fails: "not both"},
			{args: []string{link, link}, fails: "one link"},
			{args: []string{"/music/a.flac"}, queue: true, fails: "need a link"},
		} {
			action, err := linkAction(tt.args, tt.play, tt.queue)
			if tt.fails != "" {
				assert.ErrorContains(s, err, tt.fails, tt.args)
				continue
			}
			assert.NoError(s, err, tt.args)
			assert.Equal(s, tt.action, action, tt.args)
		}
	}

	s.Step("a folder handed to xdg-open as it is")
	{
		bin, out := s.TempDir(), filepath.Join(s.TempDir(), "args")
		s.Setenv("PATH", bin)
		require.Error(s, openFolder(s.Context(), "/music"), "without xdg-open")

		script := func(code string) {
			s.Helper()
			require.NoError(s, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\nprintf '%s\\n' \"$#\" \"$1\" > "+out+"\nexit "+code+"\n"), 0o755))
		}
		dir := "/music/$(touch x); 'a' b"
		script("0")
		require.NoError(s, openFolder(s.Context(), dir))
		got, err := os.ReadFile(out)
		require.NoError(s, err)
		assert.Equal(s, "1\n"+dir, strings.TrimSpace(string(got)))
		script("3")
		require.Error(s, openFolder(s.Context(), dir))
	}
}
