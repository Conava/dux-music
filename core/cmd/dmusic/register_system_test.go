package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestParseVersions(t *testing.T) {
	long := strings.Repeat("9", 200)
	cases := []struct {
		name  string
		parse func(string) string
		in    string
		want  string
	}{
		{"ffmpeg", parseFFmpegVersion, "ffmpeg version n9.1 Copyright (c) 2000-2026 the FFmpeg developers\nbuilt with gcc 15\n", "n9.1"},
		{"ffmpeg garbage", parseFFmpegVersion, "not it\n", ""},
		{"ffmpeg empty", parseFFmpegVersion, "", ""},
		{"ffmpeg long", parseFFmpegVersion, "ffmpeg version " + long + " x", ""},
		{"yt-dlp", parseFirstLine, "2026.12.06\n", "2026.12.06"},
		{"yt-dlp empty", parseFirstLine, "\n", ""},
		{"yt-dlp long", parseFirstLine, long + "\n", ""},
		{"yt-dlp control", parseFirstLine, "2026\x1b[31m.12\n", ""},
		{"pipewire", func(s string) string { return parseLinked(s, "libpipewire") }, "pipewire\nCompiled with libpipewire 1.6.11\nLinked with libpipewire 1.6.12\n", "1.6.12"},
		{"wireplumber", func(s string) string { return parseLinked(s, "libwireplumber") }, "wireplumber\nCompiled with libwireplumber 0.5.20\nLinked with libwireplumber 0.5.21\n", "0.5.21"},
		{"linked garbage", func(s string) string { return parseLinked(s, "libpipewire") }, "usage: pipewire [options]\n", ""},
		{"linked empty", func(s string) string { return parseLinked(s, "libpipewire") }, "", ""},
		{"linked long", func(s string) string { return parseLinked(s, "libpipewire") }, "Linked with libpipewire " + long + "\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.parse(c.in))
		})
	}
}

func fakeBin(t testing.TB, dir, name, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755))
}

// A component's version is read within bounds; one that can't be read keeps its status.
func TestYtDlpComponent(t *testing.T) {
	s := testenv.NewSteps(t)
	s.Run("found with its version", func(s *testing.T) {
		dir := s.TempDir()
		fakeBin(s, dir, "yt-dlp", `echo 2026.12.06`)
		s.Setenv("PATH", dir)
		assert.Equal(s, component{ID: "yt-dlp", Status: componentOK, Version: "2026.12.06"}, checkYtDlp(context.Background()))
	})
	s.Run("missing has no version", func(s *testing.T) {
		s.Setenv("PATH", s.TempDir())
		assert.Equal(s, component{ID: "yt-dlp", Status: componentMissing}, checkYtDlp(context.Background()))
	})
	s.Run("a failing read keeps the status", func(s *testing.T) {
		dir := s.TempDir()
		fakeBin(s, dir, "yt-dlp", `echo boom >&2; exit 3`)
		s.Setenv("PATH", dir)
		assert.Equal(s, component{ID: "yt-dlp", Status: componentOK}, checkYtDlp(context.Background()))
	})

	s.Step("a slow or chatty program is cut off")
	{
		s.Run("a slow program is cut off", func(s *testing.T) {
			dir := s.TempDir()
			fakeBin(s, dir, "slow", `sleep 30; echo 1.0`)
			s.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			defer func(a, b time.Duration) { versionTimeout, versionWaitDelay = a, b }(versionTimeout, versionWaitDelay)
			versionTimeout, versionWaitDelay = 100*time.Millisecond, 100*time.Millisecond
			start := time.Now()
			assert.Equal(s, "", readVersion(context.Background(), "slow", nil, parseFirstLine))
			assert.Less(s, time.Since(start), 5*time.Second)
		})
		s.Run("output past the cap is dropped", func(s *testing.T) {
			dir := s.TempDir()
			fakeBin(s, dir, "chatty", `head -c 100000 /dev/zero | tr '\0' 'a'`)
			s.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			got := readVersion(context.Background(), "chatty", nil, func(s string) string { return strconv.Itoa(len(s)) })
			assert.Equal(s, strconv.Itoa(versionMaxOut), got)
		})
	}
}
