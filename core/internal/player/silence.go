package player

import (
	"context"
	"time"
)

// hush takes back every start under way, for a wish to be quiet: a track that
// is still loading and commands given before (Given) load paused. It says
// whether anything played or was about to.
func (p *Player) hush() bool {
	p.hushes.Add(1)
	was := p.goOn || (p.active || p.loading != nil) && !p.halted()
	p.goOn = false
	p.forgetSkip()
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

// mayStart says whether a command that starts something still does, or was
// followed by a wish to be quiet that nothing has ended since.
func (p *Player) mayStart(ctx context.Context) bool {
	given, ok := ctx.Value(givenKey{}).(uint64)
	if ok && max(given, p.woken) != p.hushes.Load() {
		return false
	}
	p.wake()
	return true
}

// wake ends the quiet asked for so far, also for commands given before it.
// Someone is there to hear what is still looked for.
func (p *Player) wake() {
	p.woken = p.hushes.Load()
	p.fails.since, p.fails.tick = time.Time{}, nil
}
