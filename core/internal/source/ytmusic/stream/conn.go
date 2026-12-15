package stream

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-player/core/internal/atomicfile"
	"github.com/Conava/dux-player/core/internal/source"
	"github.com/Conava/dux-player/core/internal/source/ytmusic/link"
)

// Conn is this machine's connection to the service and how the service treats
// it. It outlives the Resolvers that use it, so saving a library again, which
// builds a new one, forgets no refusal.
type Conn struct {
	Link    *link.Link
	refusal refusal
	signed  signedRuns
	now     func() time.Time
	// state is the file of the pauses; saving orders its writes.
	state  string
	saving sync.Mutex

	mu sync.Mutex
	// network ends when the network changes, and the URLs and visitor
	// sessions made on it with it: they work only from its address.
	network context.Context
	leave   context.CancelCauseFunc
}

var errLeft = errors.New("the network changed")

// NewConn returns the connection that l carries. Its pauses outlast a restart
// in the file state, unless that is "".
func NewConn(l *link.Link, state string) *Conn {
	c := &Conn{Link: l, now: time.Now, state: state, signed: signedRuns{slot: make(chan struct{}, 1), gap: signedGap, sleep: sleepCtx}}
	c.refusal.now = func() time.Time { return c.now() }
	c.network, c.leave = context.WithCancelCause(context.Background())
	c.load()
	l.OnChange(c.moved)
	return c
}

// moved starts over on a new network. What runs on the old one is cut off
// first, so that it can't bring a refusal back.
func (c *Conn) moved() {
	c.mu.Lock()
	leave := c.leave
	c.network, c.leave = context.WithCancelCause(context.Background())
	c.mu.Unlock()
	leave(errLeft)
	c.refusal.reset()
	c.save()
}

// pauses is the content of the state file. It names no track and no account.
type pauses struct {
	// DownloadStarted is when the last signed run for a download did.
	DownloadStarted time.Time  `json:"downloadStarted,omitzero"`
	Playback        savedPause `json:"playback,omitzero"`
	Downloads       savedPause `json:"downloads,omitzero"`
}

type savedPause struct {
	Until time.Time `json:"until"`
	// Code says why when it was the connection, else "".
	Code string `json:"code,omitempty"`
}

func (c *Conn) load() {
	if c.state == "" {
		return
	}
	data, err := os.ReadFile(c.state)
	var p pauses
	if err != nil || json.Unmarshal(data, &p) != nil {
		return
	}
	now := c.now()
	restore := func(s savedPause) pause {
		if !now.Before(s.Until) {
			return pause{}
		}
		out := pause{err: errors.New("yt-dlp failed"), until: s.Until}
		// The clock may have been set back since.
		if latest := now.Add(refusalPeriod); s.Until.After(latest) {
			out.until = latest
		}
		for _, code := range []source.CodeError{source.ErrBotCheck, source.ErrTooManyRequests} {
			if s.Code == code.Code {
				out.err = &refused{code: code, reason: code.Message}
			}
		}
		return out
	}
	c.refusal.play, c.refusal.load = restore(p.Playback), restore(p.Downloads)
	if c.signed.lastDownload = p.DownloadStarted; c.signed.lastDownload.After(now) {
		c.signed.lastDownload = now
	}
}

func (c *Conn) save() {
	if c.state == "" {
		return
	}
	c.saving.Lock()
	defer c.saving.Unlock()
	store := func(p pause) savedPause {
		if !c.now().Before(p.until) {
			return savedPause{}
		}
		s := savedPause{Until: p.until}
		var said *refused
		if errors.As(p.err, &said) {
			s.Code = said.code.Code
		}
		return s
	}
	var out pauses
	c.refusal.mu.Lock()
	out.Playback, out.Downloads = store(c.refusal.play), store(c.refusal.load)
	c.refusal.mu.Unlock()
	c.signed.mu.Lock()
	out.DownloadStarted = c.signed.lastDownload
	c.signed.mu.Unlock()
	data, err := json.Marshal(out)
	if err == nil {
		err = atomicfile.WriteFile(c.state, data, 0o600)
	}
	if err != nil {
		log.Warnf("youtube music: the pauses aren't kept for the next start")
	}
}

func (c *Conn) current() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.network
}
