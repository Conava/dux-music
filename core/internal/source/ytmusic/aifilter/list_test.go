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

	"github.com/Conava/dux-music/core/internal/testenv"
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
	t.Run("a list is parsed or refused", func(t *testing.T) {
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
	})
	t.Run("the set has exact ids only", func(t *testing.T) {
		set, err := ParseList(strings.NewReader(channel(1) + "\n" + channel(7) + "\n"))
		require.NoError(t, err)
		assert.True(t, set.Has(channel(1)))
		assert.True(t, set.Has(channel(7)))
		assert.False(t, set.Has(channel(2)))
		assert.False(t, set.Has("UC"))
		assert.False(t, set.Has(""))
		assert.False(t, set.Has(strings.Repeat("x", 24)))
	})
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
	cases := map[string]func(*listServer){
		"a server error":     func(s *listServer) { s.status.Store(500) },
		"a missing file":     func(s *listServer) { s.status.Store(404) },
		"a web page":         func(s *listServer) { s.body.Store("<html>\n<body>\nx\n</body>\n</html>\n") },
		"an implausible cut": func(s *listServer) { s.body.Store(listBody(5)) },
		"half of the list":   func(s *listServer) { s.body.Store(listBody(20)) },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			srv := newListServer(t, listBody(50))
			clk := &clock{}
			clk.now.Store(1_000_000)
			l := newTestList(t, srv, clk, t.TempDir())
			require.NoError(t, l.Refresh(context.Background()))
			spoil(srv)
			clk.advance(25 * time.Hour)
			require.Error(t, l.Refresh(context.Background()))
			assert.True(t, l.Listed(channel(3)), "the old copy still answers")
			assert.True(t, l.Listed(channel(49)))
		})
	}
}

func TestListRefusesAnOversizedAnswer(t *testing.T) {
	srv := newListServer(t, listBody(500))
	l := closed(t, NewList(ListOptions{URL: srv.URL, Dir: t.TempDir(), Client: srv.Client(), MinIDs: 10, MaxBytes: 1000}))
	require.Error(t, l.Refresh(context.Background()))
	assert.False(t, l.Listed(channel(3)))

	// a cap that falls on a line end would leave a list that still parses
	cut := closed(t, NewList(ListOptions{URL: srv.URL, Dir: t.TempDir(), Client: srv.Client(), MinIDs: 10, MaxBytes: len(listBody(40)) - 1}))
	require.Error(t, cut.Refresh(context.Background()))
	assert.False(t, cut.Listed(channel(3)))
}

func TestListWaitsOnAMeteredConnection(t *testing.T) {
	srv := newListServer(t, listBody(50))
	metered := true
	l := closed(t, NewList(ListOptions{URL: srv.URL, Dir: t.TempDir(), Client: srv.Client(), MinIDs: 10, Metered: func() bool { return metered }}))
	require.Error(t, l.Refresh(context.Background()))
	assert.EqualValues(t, 0, srv.hits.Load())
	metered = false
	require.NoError(t, l.Refresh(context.Background()))
	assert.EqualValues(t, 1, srv.hits.Load())
}

func TestListedNeverWaitsForTheNetwork(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	l := closed(t, NewList(ListOptions{URL: srv.URL, Dir: t.TempDir(), Client: srv.Client(), MinIDs: 10}))
	start := time.Now()
	assert.False(t, l.Listed(channel(1)))
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestListAFailedRefreshIsRetriedLaterNotAtOnce(t *testing.T) {
	srv := newListServer(t, listBody(50))
	srv.status.Store(500)
	clk := &clock{}
	clk.now.Store(1_000_000)
	l := newTestList(t, srv, clk, t.TempDir())
	require.Error(t, l.Refresh(context.Background()))
	require.NoError(t, l.Refresh(context.Background()), "inside the pause nothing is asked")
	assert.EqualValues(t, 1, srv.hits.Load())
	srv.status.Store(0)
	clk.advance(retryAfter(1) + time.Second)
	require.NoError(t, l.Refresh(context.Background()))
	assert.EqualValues(t, 2, srv.hits.Load())
	assert.True(t, l.Listed(channel(3)))
}

func TestListDoesNotTrustWhatADiskCopyClaims(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ids         int
		fetched     string
		notModified bool
		cutCopy     bool
	}{
		{"a cut copy is not confirmed by a 304", 3, "1000000", true, true},
		{"a fetch time in the future is due", 50, "4000000000", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newListServer(t, listBody(50))
			srv.notModify.Store(tc.notModified)
			clk := &clock{}
			clk.now.Store(1_000_000)
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, listFile), []byte(listBody(tc.ids)), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, metaFile), []byte(`{"etag":"\"v1\"","fetched":`+tc.fetched+`}`), 0o600))
			l := newTestList(t, srv, clk, dir)

			require.NoError(t, l.Refresh(context.Background()))
			assert.EqualValues(t, 1, srv.hits.Load())
			assert.True(t, l.Listed(channel(40)))
			if tc.cutCopy {
				assert.Empty(t, srv.sawETag.Load(), "without the ETag of the cut copy")
			}
		})
	}
}
