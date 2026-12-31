package transfer

import (
	"context"
	"errors"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// maxReply is how much of an answer without a file is kept to read what it
	// says.
	maxReply = 4 << 10
)

// reply is an answer that holds no file: another status than success, or a
// document where audio was asked for.
type reply struct {
	code   int
	status string
	body   []byte
}

func (e *reply) Error() string {
	if e.code == 200 {
		return "the server sent no audio file"
	}
	return "the server answered " + e.status
}

func (e *reply) HTTPStatus() int { return e.code }

// Explain words the failed download of a track with what its source knows of
// the server's answer. The download stays one that may work later.
func Explain(ctx context.Context, src source.Source, id string, err error) error {
	var r *reply
	s, ok := src.(source.StreamReplies)
	if !ok || !errors.As(err, &r) {
		return err
	}
	why := s.StreamReply(ctx, id, r.code, r.body)
	switch {
	case why == nil:
		return err
	case errors.Is(why, source.ErrNotFound):
		return why
	}
	return passing{why}
}

// passing reads as why and counts as ErrBroken too.
type passing struct{ why error }

func (p passing) Error() string   { return p.why.Error() }
func (p passing) Unwrap() []error { return []error{p.why, ErrBroken} }
