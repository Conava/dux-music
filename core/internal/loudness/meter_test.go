package loudness

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// fakeFFmpeg puts an ffmpeg on PATH that acts by the name of its input and
// logs its arguments to the returned file.
func fakeFFmpeg(t *testing.T) (log string) {
	dir := t.TempDir()
	log = filepath.Join(dir, "args")
	script := `#!/bin/sh
echo "$@" >> ` + log + `
while [ "$1" != -i ]; do shift; done
case "$2" in
*broken*) echo audio; exit 1 ;;
*mute*) exit 0 ;;
*hang*) exec sleep 60 ;;
esac
echo audio
printf 'silence_start: 0\nsilence_end: 1 | silence_duration: 1\n    I:         -23.0 LUFS\n' >&2
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestMeasure(t *testing.T) {
	log := fakeFFmpeg(t)
	for name, background := range map[string]bool{"in front": false, "in the background": true} {
		t.Run(name, func(t *testing.T) {
			m := Find(background)
			require.True(t, m.Available())
			r, err := m.Measure(t.Context(), "/music/a.flac")
			require.NoError(t, err)
			assert.Equal(t, Result{Gain: 5, Silence: Silence{Start: 1}}, r)
			args, err := os.ReadFile(log)
			require.NoError(t, err)
			assert.Contains(t, string(args), "-protocol_whitelist file -i /music/a.flac", "only local files are opened")
		})
	}
	m := Find(false)
	for name, tc := range map[string]struct{ path, want string }{
		"ffmpeg fails":            {"broken.flac", "ffmpeg: exit status 1"},
		"ffmpeg prints no result": {"mute.flac", "no loudness summary"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := m.Measure(t.Context(), tc.path)
			assert.ErrorContains(t, err, tc.want)
		})
	}
	t.Run("given up on", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error)
		go func() {
			_, err := m.Measure(ctx, "hang.flac")
			done <- err
		}()
		require.Eventually(t, func() bool {
			args, _ := os.ReadFile(log)
			return strings.Contains(string(args), "hang.flac")
		}, testenv.Wait, testenv.Wait/1000)
		cancel()
		assert.ErrorIs(t, <-done, context.Canceled)
		// The one slot is taken: waiting for it ends with the context too.
		m.slot <- struct{}{}
		defer func() { <-m.slot }()
		_, err := m.Measure(ctx, "a.flac")
		assert.ErrorIs(t, err, context.Canceled)
		assert.ErrorIs(t, m.Decode(ctx, "a.flac", 8000, nil), context.Canceled)
	})
	t.Run("not installed", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		m := Find(true)
		assert.False(t, m.Available())
		_, err := m.Measure(t.Context(), "a.flac")
		assert.ErrorContains(t, err, "not installed")
		assert.ErrorContains(t, m.Decode(t.Context(), "a.flac", 8000, nil), "not installed")
	})
}

func TestDecode(t *testing.T) {
	fakeFFmpeg(t)
	m := Find(false)
	all := func(r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	}
	for _, tt := range []struct {
		name, path string
		read       func(io.Reader) error
		want       string
	}{
		{name: "the whole file", path: "a.flac", read: all},
		{name: "a reader that has seen enough", path: "a.flac", read: func(r io.Reader) error {
			_, err := io.ReadFull(r, make([]byte, 2))
			return err
		}},
		{name: "a fragment is not a file", path: "broken.flac", read: all, want: "ffmpeg: exit status 1"},
		{name: "the reader fails", path: "a.flac", read: func(io.Reader) error { return errors.New("no room") }, want: "no room"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := m.Decode(t.Context(), tt.path, 16000, tt.read)
			if tt.want == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tt.want)
			}
		})
	}
}

// The loop measures what is pending while measuring is wanted, sleeps when
// there is nothing left and wakes when more is wanted.
func TestLoop(t *testing.T) {
	fakeFFmpeg(t)
	var mu sync.Mutex
	var pending []Job
	var asked []bool
	var saved []string
	var saveErr, listErr error
	stopped := true
	var running sync.WaitGroup
	l := &Loop{Meter: Find(false),
		Pending: func(_ context.Context, silence bool) ([]Job, error) {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, silence)
			jobs := pending
			pending = nil
			return jobs, listErr
		},
		Save: func(_ context.Context, j Job, r Result, err error) error {
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				saved = append(saved, j.ID+" failed")
			} else {
				saved = append(saved, j.ID)
			}
			return saveErr
		},
		Spawn: func(f func()) bool {
			if stopped {
				return false
			}
			running.Add(1)
			go func() { defer running.Done(); f() }()
			return true
		},
	}
	s := testenv.NewSteps(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	state := func() ([]bool, []string) {
		running.Wait()
		mu.Lock()
		defer mu.Unlock()
		return append([]bool(nil), asked...), append([]string(nil), saved...)
	}
	queue := func(ids ...string) {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range ids {
			pending = append(pending, Job{ID: id, Path: id + ".flac"})
		}
	}
	wake := func(loudness, silence bool, lists int) {
		l.Meter.SetWanted(loudness, silence)
		require.Eventually(s, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(asked) >= lists
		}, testenv.Wait, testenv.Wait/1000)
	}

	s.Step("an owner that has stopped runs nothing")
	l.Meter.SetWanted(true, false)
	l.Start(ctx)
	asks, _ := state()
	assert.Empty(s, asks)

	s.Step("nothing runs while measuring isn't wanted")
	stopped = false
	l.Meter.SetWanted(false, false)
	queue("a", "broken")
	l.Start(ctx)
	asks, _ = state()
	assert.Empty(s, asks)

	s.Step("wanting it wakes the loop, a failed file is stored as such")
	wake(true, false, 2)
	asks, got := state()
	assert.Equal(s, []bool{false, false}, asks)
	assert.Equal(s, []string{"a", "broken failed"}, got)

	s.Step("wanting more wakes it again")
	queue("b")
	wake(true, true, 4)
	asks, got = state()
	assert.Equal(s, []bool{false, false, true, true}, asks)
	assert.Equal(s, []string{"a", "broken failed", "b"}, got)

	s.Step("a result that can't be stored ends the run")
	queue("c", "d")
	saveErr = errors.New("disk full")
	l.Start(ctx)
	_, got = state()
	assert.Equal(s, []string{"a", "broken failed", "b", "c"}, got)

	s.Step("so does a list that can't be read")
	listErr = errors.New("no database")
	l.Start(ctx)
	asks, _ = state()
	assert.Len(s, asks, 6)

	s.Step("an ended context starts nothing")
	cancel()
	l.Start(ctx)
	asks, _ = state()
	assert.Len(s, asks, 6)
}
