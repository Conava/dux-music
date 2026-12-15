package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenFolderHandsThePathOverAsItIs(t *testing.T) {
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "args")
	t.Setenv("PATH", bin)
	require.Error(t, openFolder(t.Context(), "/music"), "without xdg-open")

	script := func(code string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\nprintf '%s\\n' \"$#\" \"$1\" > "+out+"\nexit "+code+"\n"), 0o755))
	}
	dir := "/music/$(touch x); 'a' b"
	script("0")
	require.NoError(t, openFolder(t.Context(), dir))
	got, err := os.ReadFile(out)
	require.NoError(t, err)
	assert.Equal(t, "1\n"+dir, strings.TrimSpace(string(got)))
	script("3")
	require.Error(t, openFolder(t.Context(), dir))
}
