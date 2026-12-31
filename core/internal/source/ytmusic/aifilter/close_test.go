package aifilter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestClosingACheckerStopsItsWorkAndKeepsTheVerdicts(t *testing.T) {
	s := testenv.NewSteps(t)
	srv := newLabelServer(t, "aaaaaaaaaaA")
	srv.hang = "hangingtrck"
	dir := filepath.Join(t.TempDir(), "aifilter")
	c := NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: dir, Workers: 2, Timeout: time.Minute})

	s.Step("a verdict is in, one check hangs and others wait for a worker")
	c.Check(t.Context(), []string{"aaaaaaaaaaA"}, 0)
	answered := make(chan map[string]State)
	go func() {
		answered <- c.Check(context.Background(), []string{"hangingtrck", "queuedtrck1", "queuedtrck2"}, 0)
	}()
	require.Eventually(s, func() bool { return srv.count("hangingtrck") == 1 }, testenv.Wait, time.Millisecond)
	c.Prefetch(ids(30))
	assert.NoFileExists(s, filepath.Join(dir, labelledFile), "not written after every answer")

	s.Step("Close cancels them, releases who waits and writes once")
	start := time.Now()
	c.Close()
	assert.Less(s, time.Since(start), closeWait)
	select {
	case got := <-answered:
		assert.Equal(s, Unknown, got["hangingtrck"])
	case <-time.After(testenv.Wait):
		require.Fail(s, "a caller still waits")
	}
	assert.FileExists(s, filepath.Join(dir, labelledFile))

	s.Step("a closed checker asks and writes nothing more")
	require.NoError(s, os.RemoveAll(dir))
	before := srv.requests()
	got := c.Check(t.Context(), []string{"latertrack1"}, 0)
	c.Prefetch([]string{"latertrack2"})
	c.Open()
	c.NoteTrack("aaaaaaaaaaA", "UCsomeartist", "")
	c.Flush()
	c.Close()
	assert.Equal(s, Unknown, got["latertrack1"])
	assert.Equal(s, before, srv.requests())
	assert.NoDirExists(s, dir)
}

func TestOnlyChangedFilesAreWritten(t *testing.T) {
	s := testenv.NewSteps(t)
	srv := newLabelServer(t, "aaaaaaaaaaA")
	dir := t.TempDir()
	c := NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: dir})
	t.Cleanup(c.Close)
	written := func() (names []string) {
		entries, err := os.ReadDir(dir)
		require.NoError(s, err)
		for _, e := range entries {
			names = append(names, e.Name())
			require.NoError(s, os.Remove(filepath.Join(dir, e.Name())))
		}
		return names
	}

	s.Step("a labelled track changes the labelled list only")
	c.Check(t.Context(), []string{"aaaaaaaaaaA"}, 0)
	c.Flush()
	assert.Equal(s, []string{labelledFile}, written())

	s.Step("a clean track changes the clean list only")
	c.Check(t.Context(), []string{"bbbbbbbbbbB"}, 0)
	c.Flush()
	assert.Equal(s, []string{cleanFile}, written())

	s.Step("evidence about an artist changes the evidence only")
	c.NoteTrack("aaaaaaaaaaA", "UCsomeartist", "")
	c.Flush()
	assert.Equal(s, []string{evidenceFile}, written())

	s.Step("a failed write is tried again")
	require.NoError(s, os.Remove(dir))
	require.NoError(s, os.WriteFile(dir, nil, 0o600))
	c.Check(t.Context(), []string{"ddddddddddD"}, 0)
	c.Flush()
	require.NoError(s, os.Remove(dir))
	require.NoError(s, os.Mkdir(dir, 0o700))
	c.Flush()
	assert.Equal(s, []string{cleanFile}, written())

	s.Step("nothing new writes nothing")
	c.Flush()
	assert.Empty(s, written())

	s.Step("rows noted again while browsing add nothing")
	c.NoteTrack("bbbbbbbbbbB", "UCsomeartist", "")
	c.Flush()
	written()
	c.NoteTrack("aaaaaaaaaaA", "UCsomeartist", "")
	c.NoteTrack("bbbbbbbbbbB", "UCsomeartist", "")
	c.Flush()
	assert.Empty(s, written())

	s.Step("reading the files back is no change")
	c.Check(t.Context(), []string{"ccccccccccC"}, 0)
	c.NoteTrack("aaaaaaaaaaA", "UCsomeartist", "")
	c.Close()
	again := NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: dir})
	written()
	require.NoError(s, os.WriteFile(filepath.Join(dir, labelledFile), []byte("aaaaaaaaaaA\n"), 0o600))
	require.NoError(s, os.WriteFile(filepath.Join(dir, evidenceFile), []byte("AUCsomeartist aaaaaaaaaaA L 4000000000\n"), 0o600))
	assert.Equal(s, AI, again.Known("aaaaaaaaaaA"))
	require.NoError(s, os.Remove(filepath.Join(dir, labelledFile)))
	require.NoError(s, os.Remove(filepath.Join(dir, evidenceFile)))
	again.Close()
	assert.Empty(s, written())
}

func TestClosingAListEndsItsDownload(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	dir := filepath.Join(t.TempDir(), "aifilter")
	l := NewList(ListOptions{URL: srv.URL, Dir: dir, Client: srv.Client(), MinIDs: 1})
	l.Warm()
	require.Eventually(t, func() bool { return asked.Load() == 1 }, testenv.Wait, time.Millisecond)

	start := time.Now()
	l.Close()
	assert.Less(t, time.Since(start), closeWait)
	assert.False(t, l.Listed(channel(1)))
	assert.Equal(t, int32(1), asked.Load())
	assert.NoDirExists(t, dir)

	unread := NewList(ListOptions{URL: srv.URL, Dir: dir, Client: srv.Client()})
	unread.Close()
	start = time.Now()
	assert.False(t, unread.Listed(channel(1)))
	assert.Less(t, time.Since(start), listLoadWait, "a closed list doesn't make anyone wait")
}

// requests is how many the label service got, the HEADs included.
func (s *labelServer) requests() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, hits := range s.hits {
		n += hits
	}
	return n
}
