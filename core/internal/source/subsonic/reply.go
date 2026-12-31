package subsonic

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"regexp"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

var _ source.StreamReplies = (*Source)(nil)

// askedFor is how long the answer to whether there is any music holds, so that
// a row of failed tracks asks once.
const askedFor = 10 * time.Second

// askTimeout ends the shared question, which no caller's ctx does.
const askTimeout = 10 * time.Second

// fileGone is how servers say that a song's file or its drive isn't there.
var fileGone = regexp.MustCompile(`(?i)no such file|file does ?n[o']t exist|file not found|cannot find the (file|path)|could not find (a part of the path|file)|stale file handle|transport endpoint is not connected`)

// replyError is the error in a response envelope, JSON or XML, nil without one.
func replyError(body []byte) *APIError {
	if _, err := decode("stream", body, nil); err != nil {
		var e *APIError
		if errors.As(err, &e) {
			return e
		}
	}
	var x struct {
		XMLName xml.Name `xml:"subsonic-response"`
		Error   *struct {
			Code    int    `xml:"code,attr"`
			Message string `xml:"message,attr"`
		} `xml:"error"`
	}
	if xml.NewDecoder(bytes.NewReader(body)).Decode(&x) != nil || x.Error == nil {
		return nil
	}
	return &APIError{Code: num(x.Error.Code), Message: x.Error.Message}
}

// StreamReply implements source.StreamReplies.
func (s *Source) StreamReply(ctx context.Context, id string, _ int, body []byte) error {
	e := replyError(body)
	if e == nil {
		return nil
	}
	log.Warnf("%s: no stream for %s: %s", s.lib.Name, logtext.Clean(id), logtext.Clean(e.Error()))
	gone := fileGone.MatchString(e.Message)
	if !gone && e.Code != 70 {
		return nil
	}
	if err := s.unlessNoMusic(ctx); err != nil {
		return err
	}
	if !gone {
		return source.ErrNotFound
	}
	return source.ErrFileMissing
}

// question is a getIndexes on its way, whose answer is in once done closes.
type question struct {
	done chan struct{}
	none bool
}

// noMusic asks the server whether it lists anything, and keeps the answer for
// askedFor. Callers meanwhile wait for the same one, each only as long as its
// own ctx.
func (s *Source) noMusic(ctx context.Context) bool {
	s.askMu.Lock()
	if time.Since(s.askedAt) < askedFor {
		defer s.askMu.Unlock()
		return s.askedNone
	}
	q := s.asking
	if q == nil {
		q = &question{done: make(chan struct{})}
		s.asking = q
		go s.ask(context.WithoutCancel(ctx), q)
	}
	s.askMu.Unlock()
	select {
	case <-q.done:
		return q.none
	case <-ctx.Done():
		return false
	}
}

func (s *Source) ask(ctx context.Context, q *question) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	_, listed, err := s.client.Indexes(ctx, "")
	s.askMu.Lock()
	defer s.askMu.Unlock()
	defer close(q.done)
	q.none = apiCode(err) == 70 || err == nil && !listed
	// An error is no answer to keep, and one overtaken by refilled is stale.
	if s.asking != q {
		q.none = false
		return
	}
	s.asking = nil
	if err == nil || apiCode(err) == 70 {
		s.askedAt, s.askedNone = time.Now(), q.none
	}
}

// unlessNoMusic is the error for a server without its music, asked where an
// answer could mean that: a failed stream, or playlists with no tracks, which
// is how such a server lists every one.
func (s *Source) unlessNoMusic(ctx context.Context) error {
	if !s.noMusic(ctx) {
		return nil
	}
	return s.noteEmptied()
}

// noteEmptied is nil for a library the app has no songs of: that one is empty,
// and nothing is wrong with it.
func (s *Source) noteEmptied() error {
	if s.stored != nil && !s.stored() {
		s.music.Back()
		return nil
	}
	return s.music.Gone()
}

// refilled drops what was found out about a server without its music.
func (s *Source) refilled() {
	s.music.Back()
	s.askMu.Lock()
	s.askedAt, s.asking = time.Time{}, nil
	s.askMu.Unlock()
}

// Empty implements source.Emptiable.
func (s *Source) Empty() bool { return s.music.Empty() }
