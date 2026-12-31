package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/tagwrite"
)

type fakeFiles map[string]string

func (f fakeFiles) TrackFile(_ context.Context, id string) (tagwrite.Item, error) {
	return tagwrite.Item{Path: f[id]}, nil
}

func (fakeFiles) MarkedFiles(context.Context) ([]tagwrite.Item, error) { return nil, nil }

func TestLocalTrackFileIsTheIndexedRegularFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.flac")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	files := fakeFiles{"ok": file, "gone": filepath.Join(dir, "x.flac"), "dir": dir, "rel": "a.flac", "none": ""}

	got, err := localTrackFile(t.Context(), files, "ok")
	require.NoError(t, err)
	assert.Equal(t, file, got)
	for _, id := range []string{"gone", "dir", "rel", "none"} {
		_, err := localTrackFile(t.Context(), files, id)
		assert.Error(t, err, id)
	}
}
