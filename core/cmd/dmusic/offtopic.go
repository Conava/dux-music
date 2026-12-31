package main

import (
	"cmp"
	"context"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/sponsorblock"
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

// introGap in seconds: a part that starts this close to the track's start, or
// to the end of the one before it, belongs to the intro.
const introGap = 5.0

// introEnd is lyrics.Config.Intro: where the parts without music at the start
// of a music video end, from what SponsorBlock already answered.
func introEnd(on func() bool, isVideo func(context.Context, source.Track) bool, c *sponsorblock.Client) func(context.Context, source.Track) float64 {
	return func(ctx context.Context, t source.Track) float64 {
		if !on() || !isVideo(ctx, t) {
			return 0
		}
		parts := c.Known(t.ID)
		slices.SortFunc(parts, func(a, b sponsorblock.Segment) int { return cmp.Compare(a.Start, b.Start) })
		end := 0.0
		for _, p := range parts {
			if p.Start <= end+introGap {
				end = max(end, p.End)
			}
		}
		return end
	}
}
