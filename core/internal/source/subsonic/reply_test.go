package subsonic

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

const (
	navidromeGone = `{"subsonic-response":{"status":"failed","version":"1.16.1","type":"navidrome","serverVersion":"0.64.2 (10114574)","openSubsonic":true,"error":{"code":0,"message":"Internal Server Error: open /music/Artist/Song.mp3: no such file or directory"}}}`
	xmlGone       = `<?xml version="1.0" encoding="UTF-8"?><subsonic-response status="failed" version="1.16.1"><error code="0" message="open /music/a.mp3: no such file or directory"/></subsonic-response>`
	listed        = `"indexes":{"lastModified":1,"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}`
	notFoundIndex = `{"subsonic-response":{"status":"failed","version":"1.16.1","error":{"code":70,"message":"Library not found or empty"}}}`
)

func TestWhatAnAnswerInPlaceOfAStreamMeans(t *testing.T) {
	ok := func(payload string) string { return fmt.Sprintf(okEnvelope, ","+payload) }
	for name, c := range map[string]struct {
		reply, indexes string
		want           error
	}{
		"the file is gone":              {navidromeGone, ok(listed), source.ErrFileMissing},
		"the file is gone, said in XML": {xmlGone, ok(listed), source.ErrFileMissing},
		"the library is not found":      {navidromeGone, notFoundIndex, source.ErrNoMusic},
		"the library is empty, in XML":  {xmlGone, ok(`"indexes":{"lastModified":1}`), source.ErrNoMusic},
		"the song is unknown":           {`{"subsonic-response":{"status":"failed","error":{"code":70,"message":"data not found"}}}`, ok(listed), source.ErrNotFound},
		"an unknown song in no library": {`<subsonic-response status="failed"><error code="70" message="x"/></subsonic-response>`, notFoundIndex, source.ErrNoMusic},
		"another server error":          {`{"subsonic-response":{"status":"failed","error":{"code":0,"message":"transcoder broke"}}}`, ok(listed), nil},
		"a proxy's page":                {"<!DOCTYPE html><title>Bad gateway</title>", ok(listed), nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, "demo", map[string]string{"ping": strings.Replace(okEnvelope, "%s", "", 1), "getIndexes": c.indexes})
			err := newSource(t, f, "demo").StreamReply(context.Background(), "s1", 200, []byte(c.reply))
			if c.want == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, c.want)
			assert.NotContains(t, err.Error(), "/music", "the server's words stay in the log")
		})
	}
}

// An unchanged catalog is answered without its index, which says nothing about
// whether the music is back.
func TestOnlyAWholeIndexBringsAnEmptiedServerBack(t *testing.T) {
	const bare = `"indexes":{"lastModified":1}`
	bodies := map[string]string{"ping": strings.Replace(okEnvelope, "%s", "", 1), "getIndexes": reply(bare)}
	f := newFake(t, "demo", bodies)
	s := newSource(t, f, "demo")
	stream := func() error { return s.StreamReply(context.Background(), "s1", 200, []byte(navidromeGone)) }
	assert.ErrorIs(t, stream(), source.ErrNoMusic)

	_, _, err := s.CatalogChanged(context.Background(), "1")
	assert.ErrorIs(t, err, source.ErrNoMusic)
	assert.True(t, s.Empty())
	assert.Empty(t, f.query("getIndexes").Get("ifModifiedSince"))

	bodies["getIndexes"] = reply(listed)
	_, _, err = s.CatalogChanged(context.Background(), "1")
	assert.NoError(t, err)
	assert.False(t, s.Empty())
	assert.ErrorIs(t, stream(), source.ErrFileMissing, "the answer kept from before is dropped")
}

// Songs that fail together share one question, and none waits for it longer
// than its own caller allows.
func TestFailedStreamsShareOneQuestionAndKeepTheirOwnTime(t *testing.T) {
	var asked atomic.Int32
	answer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		<-answer
		_, _ = io.WriteString(w, notFoundIndex)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "demo", "demo", AuthToken, "", srv.Client())
	require.NoError(t, err)
	s := &Source{lib: source.Library{ID: "nd"}, client: c}
	stream := func(ctx context.Context) error { return s.StreamReply(ctx, "s1", 200, []byte(navidromeGone)) }
	first := make(chan error, 1)
	go func() { first <- stream(context.Background()) }()
	require.Eventually(t, func() bool { return asked.Load() == 1 }, testenv.Wait, time.Millisecond)

	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	assert.ErrorIs(t, stream(short), source.ErrFileMissing)
	assert.Less(t, time.Since(start), 2*time.Second)

	close(answer)
	assert.ErrorIs(t, <-first, source.ErrNoMusic)
	assert.Equal(t, int32(1), asked.Load())
}

// An index listed meanwhile overtakes a question that is still on its way.
func TestAnOvertakenQuestionSaysNothing(t *testing.T) {
	var asked atomic.Int32
	answer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		<-answer
		_, _ = io.WriteString(w, notFoundIndex)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "demo", "demo", AuthToken, "", srv.Client())
	require.NoError(t, err)
	s := &Source{lib: source.Library{ID: "nd"}, client: c}
	first := make(chan error, 1)
	go func() { first <- s.StreamReply(context.Background(), "s1", 200, []byte(navidromeGone)) }()
	require.Eventually(t, func() bool { return asked.Load() == 1 }, testenv.Wait, time.Millisecond)

	s.refilled()
	close(answer)

	assert.ErrorIs(t, <-first, source.ErrFileMissing)
	assert.False(t, s.Empty())
}
