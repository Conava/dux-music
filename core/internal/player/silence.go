package player

import "context"

// hush takes back every start under way, for a wish to be quiet: a track that
// is still loading and commands given before (Given) load paused. It says
// whether anything played or was about to.
func (p *Player) hush() bool {
	p.hushes.Add(1)
	was := p.goOn || (p.active || p.loading != nil) && !p.halted()
	p.goOn = false
	if p.loading != nil {
		p.loading.play = false
	}
	return was
}

// silence pauses whatever plays or is about to, for the user, the sleep timer
// and an output that went away. fade allows the short fade before it.
func (p *Player) silence(ctx context.Context, fade bool) error {
	p.hush()
	defer p.publishStatus()
	switch {
	case !p.active && p.loading == nil:
		return nil
	case fade:
		return p.softPause(ctx)
	}
	p.settle(ctx)
	return p.trySetProp(ctx, "pause", true)
}

type givenKey struct{}

// Given marks ctx with the moment a command was given. A play whose tracks take
// a while to fetch then starts paused when quiet was asked for since.
func (p *Player) Given(ctx context.Context) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, givenKey{}, p.hushes.Load())
}

func (p *Player) hushedSince(ctx context.Context) bool {
	n, ok := ctx.Value(givenKey{}).(uint64)
	return ok && n != p.hushes.Load()
}
