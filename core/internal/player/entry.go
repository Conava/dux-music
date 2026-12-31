package player

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

type entryKey struct{}

// WithEntry tells a Resolver which song a stream is for. It may then give
// another library's copy of it.
func WithEntry(ctx context.Context, t source.Track) context.Context {
	return context.WithValue(ctx, entryKey{}, t)
}

// EntryOf is the song ctx was given with WithEntry.
func EntryOf(ctx context.Context) (source.Track, bool) {
	t, ok := ctx.Value(entryKey{}).(source.Track)
	return t, ok
}
