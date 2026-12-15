package source

import "context"

// Urgency says how soon the player needs the stream it asks for. A source
// under a block spends its few allowed requests on what plays.
type Urgency int

const (
	// Background is what nobody waits for and nothing keeps: buffering ahead,
	// loudness and details. It is what a plain context means.
	Background Urgency = iota
	// Download is a track the user wants as a file, on this device or in a
	// folder. It can take its time.
	Download
	// Queued is the next track, asked for well before it plays.
	Queued
	// Due is the track to play now, or the next one shortly before it starts.
	Due
)

type urgencyKey struct{}

// WithUrgency marks the stream lookups made with ctx.
func WithUrgency(ctx context.Context, u Urgency) context.Context {
	return context.WithValue(ctx, urgencyKey{}, u)
}

// UrgencyOf is the urgency ctx was marked with.
func UrgencyOf(ctx context.Context) Urgency {
	u, _ := ctx.Value(urgencyKey{}).(Urgency)
	return u
}
