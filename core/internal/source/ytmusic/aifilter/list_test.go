package aifilter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// channel makes an invented channel id: UC and 22 characters.
func channel(n int) string { return fmt.Sprintf("UC%022d", n) }

func listBody(n int) string {
	var b strings.Builder
	b.WriteString("! Invented list for tests\r\n! second comment\r\n\r\n")
	for i := 0; i < n; i++ {
		b.WriteString(channel(i) + "\r\n")
	}
	return b.String()
}

func TestParseListKeepsOnlyExactIDs(t *testing.T) {
	cases := map[string]struct {
		in      string
		want    int
		wantErr bool
	}{
		"ids and comments":        {"! c\n" + channel(1) + "\n\n" + channel(2) + "\r\n", 2, false},
		"a duplicate counts once": {channel(1) + "\n" + channel(1) + "\n", 1, false},
		"a byte order mark":       {"\ufeff! c\n" + channel(1) + "\n", 1, false},
		"an empty answer":         {"", 0, false},
		"a web page":              {"<!DOCTYPE html>\n<html>\n<body>nope</body>\n</html>\n", 0, true},
		"mostly junk":             {channel(1) + "\nhello\nworld\nfoo\n", 0, true},
		"one bad line in many":    {listBody(300) + "not an id\n", 300, false},
		"a name is no id":         {"UCshort\n" + channel(1) + "\n", 1, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			set, err := ParseList(strings.NewReader(c.in))
			if c.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, set.Len())
		})
	}
	// membership is by the whole id only
	set, err := ParseList(strings.NewReader(channel(1) + "\n" + channel(7) + "\n"))
	require.NoError(t, err)
	for id, has := range map[string]bool{channel(1): true, channel(7): true, channel(2): false, "UC": false, "": false, strings.Repeat("x", 24): false} {
		assert.Equal(t, has, set.Has(id), id)
	}
}

type listServer struct {
	*httptest.Server
	hits      atomic.Int32
	notModify atomic.Bool
	status    atomic.Int32
	body      atomic.Value
	sawETag   atomic.Value
}

func newListServer(t *testing.T, body string) *listServer {
	s := &listServer{}
	s.body.Store(body)
	s.sawETag.Store("")
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		s.sawETag.Store(r.Header.Get("If-None-Match"))
		if st := int(s.status.Load()); st != 0 {
			w.WriteHeader(st)
			return
		}
		if s.notModify.Load() && r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, s.body.Load().(string))
	}))
	t.Cleanup(s.Close)
	return s
}

type clock struct{ now atomic.Int64 }

func (c *clock) Now() time.Time          { return time.Unix(c.now.Load(), 0) }
func (c *clock) advance(d time.Duration) { c.now.Add(int64(d / time.Second)) }

func newTestList(t *testing.T, srv *listServer, clk *clock, dir string) *List {
	return closed(t, NewList(ListOptions{URL: srv.URL, Dir: dir, Client: srv.Client(), Now: clk.Now, MinIDs: 10}))
}

func TestListRefreshStoresTheListAndAsksAgainAfterADayWithTheETag(t *testing.T) {
	st := testenv.NewSteps(t)
	srv := newListServer(t, listBody(50))
	srv.notModify.Store(true)
	clk := &clock{}
	clk.now.Store(1_000_000)
	dir := t.TempDir()
	l := newTestList(t, srv, clk, dir)

	st.Step("a fresh copy is read back from disk without asking")
	require.NoError(st, l.Refresh(context.Background()))
	assert.True(st, l.Listed(channel(3)))
	assert.False(st, l.Listed(channel(99)))
	assert.EqualValues(st, 1, srv.hits.Load())

	// A new process reads the copy on disk and asks for nothing while it is fresh.
	again := newTestList(t, srv, clk, dir)
	require.NoError(st, again.Refresh(context.Background()))
	assert.True(st, again.Listed(channel(3)))
	assert.EqualValues(st, 1, srv.hits.Load())

	st.Step("after a day it asks with the ETag, and a 304 keeps the list")
	clk.advance(23 * time.Hour)
	require.NoError(st, l.Refresh(context.Background()))
	assert.EqualValues(st, 1, srv.hits.Load(), "fresh enough")

	clk.advance(2 * time.Hour)
	require.NoError(st, l.Refresh(context.Background()))
	assert.EqualValues(st, 2, srv.hits.Load())
	assert.Equal(st, `"v1"`, srv.sawETag.Load())
	assert.True(st, l.Listed(channel(3)), "a 304 keeps the list")

	require.NoError(st, l.Refresh(context.Background()))
	assert.EqualValues(st, 2, srv.hits.Load(), "a 304 counts as a refresh")
}

func TestListKeepsTheOldCopyOnAnyFailure(t *testing.T) {
	cases := map[string]struct {
		spoil    func(*listServer)
		maxBytes int
	}{
		"a server error":      {spoil: func(s *listServer) { s.status.Store(500) }},
		"a missing file":      {spoil: func(s *listServer) { s.status.Store(404) }},
		"a web page":          {spoil: func(s *listServer) { s.body.Store("<html>\n<body>\nx\n</body>\n</html>\n") }},
		"an implausible cut":  {spoil: func(s *listServer) { s.body.Store(listBody(5)) }},
		"half of the list":    {spoil: func(s *listServer) { s.body.Store(listBody(20)) }},
		"an oversized answer": {func(s *listServer) { s.body.Store(listBody(500)) }, len(listBody(60))},
		// a cap that falls on a line end would leave a list that still parses
		"cut at a line end": {func(s *listServer) { s.body.Store(listBody(70)) }, len(listBody(60)) - 1},
		"no answer at all":  {spoil: func(s *listServer) { s.Close() }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newListServer(t, listBody(50))
			clk := testClock()
			l := closed(t, NewList(ListOptions{URL: srv.URL, Dir: t.TempDir(), Client: srv.Client(), Now: clk.Now, MinIDs: 10, MaxBytes: c.maxBytes}))
			require.NoError(t, l.Refresh(context.Background()))
			c.spoil(srv)
			clk.advance(25 * time.Hour)
			require.Error(t, l.Refresh(context.Background()))
			assert.True(t, l.Listed(channel(3)), "the old copy still answers")
			assert.True(t, l.Listed(channel(49)))
			assert.False(t, l.Listed(channel(55)))
		})
	}
}

func TestListAsksOnlyWhenItShould(t *testing.T) {
	st := testenv.NewSteps(t)
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(release) })

	st.Step("asking whether a channel is listed never waits for the network")
	waiting := closed(t, NewList(ListOptions{URL: slow.URL, Dir: t.TempDir(), Client: slow.Client(), MinIDs: 10}))
	start := time.Now()
	assert.False(st, waiting.Listed(channel(1)))
	assert.Less(st, time.Since(start), 2*time.Second)

	st.Step("not on a metered connection")
	srv := newListServer(t, listBody(50))
	clk := testClock()
	var metered atomic.Bool
	metered.Store(true)
	l := closed(t, NewList(ListOptions{URL: srv.URL, Dir: t.TempDir(), Client: srv.Client(), Now: clk.Now, MinIDs: 10, Metered: metered.Load}))
	require.Error(st, l.Refresh(context.Background()))
	assert.Zero(st, srv.hits.Load())
	metered.Store(false)

	st.Step("a failed refresh is retried later, not at once")
	srv.status.Store(500)
	require.Error(st, l.Refresh(context.Background()))
	require.NoError(st, l.Refresh(context.Background()))
	assert.EqualValues(st, 1, srv.hits.Load())
	srv.status.Store(0)
	clk.advance(retryAfter(1) + time.Second)
	require.NoError(st, l.Refresh(context.Background()))
	assert.EqualValues(st, 2, srv.hits.Load())
	assert.True(st, l.Listed(channel(3)))

	st.Step("a list that can't be kept on disk still answers")
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(st, os.WriteFile(file, nil, 0o600))
	for _, dir := range []string{"", file} {
		unkept := closed(t, NewList(ListOptions{URL: srv.URL, Dir: dir, Client: srv.Client(), MinIDs: 10}))
		require.NoError(st, unkept.Refresh(context.Background()), dir)
		assert.True(st, unkept.Listed(channel(3)), dir)
	}
}

func TestListDoesNotTrustWhatADiskCopyClaims(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ids         int
		meta        string
		notModified bool
		etag        string // what is asked with
	}{
		{"a cut copy is not confirmed by a 304", 3, `{"etag":"\"v1\"","fetched":1000000}`, true, ""},
		{"a fetch time in the future is due", 50, `{"etag":"\"v1\"","fetched":4000000000}`, false, `"v1"`},
		{"junk for the fetch time is due", 50, `not json`, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newListServer(t, listBody(50))
			srv.notModify.Store(tc.notModified)
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, listFile), []byte(listBody(tc.ids)), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, metaFile), []byte(tc.meta), 0o600))
			l := newTestList(t, srv, testClock(), dir)
			require.NoError(t, l.Refresh(context.Background()))
			assert.EqualValues(t, 1, srv.hits.Load())
			assert.Equal(t, tc.etag, srv.sawETag.Load())
			assert.True(t, l.Listed(channel(40)))
		})
	}
}
