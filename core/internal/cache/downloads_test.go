package cache

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// A download that stalls, breaks off or is too large to cache leaves no file.
// A stalled one frees the worker long before the whole download's timeout.
func TestADownloadThatCantBeKeptLeavesNothing(t *testing.T) {
	for _, tt := range []struct {
		name  string
		serve func(w http.ResponseWriter, r *http.Request)
		want  string
	}{
		{"stops sending", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}, transfer.ErrStalled.Error()},
		{"breaks off", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("partial"))
		}, "unexpected EOF"},
		{"too large", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.FormatInt(maxFileBytes+1, 10))
		}, "too large to cache"},
		{"refused", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }, "403"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "", nil, nil)
			srv := httptest.NewServer(http.HandlerFunc(tt.serve))
			defer srv.Close()
			e.c.stall = 50 * time.Millisecond
			src := &server{lib: source.Library{ID: e.lib}, url: srv.URL, catalog: e.cat}
			path := filepath.Join(t.TempDir(), "a")
			start := time.Now()
			_, err := e.c.download(context.Background(), src, "a", path, 0)
			require.ErrorContains(t, err, tt.want)
			assert.Less(t, time.Since(start), testenv.Wait)
			left, err := os.ReadDir(filepath.Dir(path))
			require.NoError(t, err)
			assert.Empty(t, left)
		})
	}
}

// A server that goes away holds its downloads up and loses none. A busy one
// fails no track, and one file it never gives ends alone, to be tried again
// later without the user.
func TestAnOutageFailsNoTrackAndABadFileAlone(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t, "", nil, nil)
	lib, srv := e.addPlain(t)
	// The wait doubles with each failure, of which the outage makes a dozen or so.
	e.c.board.Plain, e.c.tally.First = 2*time.Millisecond, 20*time.Microsecond
	up := srv.url
	e.cat.set(func(c *catalog) {
		c.albums["A1"] = []string{"a", "b", "c", "d"}
		srv.url = "http://127.0.0.1:1"
	})
	e.setRules(t, Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	e.c.Start()
	e.c.Sync(context.Background(), lib, all)
	ref := transfer.Ref{Library: lib, Kind: KindAlbum, ID: "A1"}
	waiting := transfer.Item{Ref: ref, State: transfer.Waiting, Code: "noConnection", Total: 4}
	hits := func() (n int) {
		e.cat.set(func(c *catalog) {
			for _, h := range c.hits {
				n += h
			}
		})
		return n
	}

	s.Step("unreachable")
	e.eventually(s.T, waiting)

	s.Step("back, but answering errors")
	e.cat.set(func(c *catalog) { c.down, srv.url = true, up })
	e.c.board.Drop(lib) // its wait is over
	require.Eventually(s, func() bool { return hits() > 8 }, testenv.Wait, time.Millisecond)
	e.eventually(s.T, waiting)

	s.Step("one that gets through doesn't end the outage for the others")
	e.cat.set(func(c *catalog) { c.spared = "b" })
	require.Eventually(s, func() bool { return len(cached(s.T, e.c)) == 1 }, testenv.Wait, time.Millisecond)
	before := hits()
	require.Eventually(s, func() bool { return hits() > before+12 }, 20*testenv.Wait, time.Millisecond)
	assert.Empty(s, e.item(s.T, lib, KindAlbum, "A1").Skipped)

	s.Step("over, one bad file is skipped alone")
	e.cat.set(func(c *catalog) { c.down, c.bad = false, map[string]bool{"a": true} })
	e.eventually(s.T, transfer.Item{Ref: ref, State: transfer.Done, Done: 3, Total: 4, Skipped: []transfer.Skip{{Code: codeFailed, Count: 1}}})

	s.Step("and tried again later")
	e.cat.set(func(c *catalog) { c.bad = nil })
	e.c.recheck(context.Background(), time.Now().Add(soon-2*time.Minute))
	assert.Len(s, cached(s.T, e.c), 3)
	e.c.recheck(context.Background(), time.Now().Add(soon))
	e.eventually(s.T, transfer.Item{Ref: ref, State: transfer.Done, Done: 4, Total: 4})
}

// A service with a gate keeps its own count of refusals: a fault on the way to
// one file doesn't hold the rest.
func TestAFaultOfOneFileHoldsNoServiceWithAGate(t *testing.T) {
	e := setup(t, "", nil, nil)
	lib := e.addOnline(t)
	e.c.poll = 5 * time.Millisecond
	e.cat.set(func(c *catalog) { c.bad = map[string]bool{"a": true} })
	e.setRules(t, Rule{Kind: KindAlbum, ID: "A1", Library: lib})
	e.c.Start()
	e.c.Sync(context.Background(), lib, all)
	require.Eventually(t, func() bool { return len(cached(t, e.c)) == 1 && e.track(t, lib, "a").State == transfer.Skipped },
		testenv.Wait, time.Millisecond)
	e.cat.set(func(c *catalog) { c.bad = nil })
	e.c.recheck(context.Background(), time.Now().Add(soon))
	require.Eventually(t, func() bool { return len(cached(t, e.c)) == 2 }, testenv.Wait, time.Millisecond)
}
