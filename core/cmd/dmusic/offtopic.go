package main

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/sponsorblock"
)

// offtopicSpans is player.Config.Offtopic: SponsorBlock is asked about music
// videos alone.
func offtopicSpans(isVideo func(context.Context, source.Track) bool, c *sponsorblock.Client) func(context.Context, source.Track) []player.Span {
	return func(ctx context.Context, t source.Track) []player.Span {
		if !isVideo(ctx, t) {
			return nil
		}
		segments, err := c.Segments(ctx, t.ID)
		if err != nil {
			log.Debugf("skip parts without music: %v", err)
			return nil
		}
		spans := make([]player.Span, len(segments))
		for i, s := range segments {
			spans[i] = player.Span(s)
		}
		return spans
	}
}
