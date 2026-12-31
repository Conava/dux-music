package player

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
)

// stateVersion is bumped with a migration in loadState whenever the saved
// format changes.
const stateVersion = 2

type savedState struct {
	Version  int        `json:"version"`
	Queue    QueueState `json:"queue"`
	Position float64    `json:"position"`
	Volume   float64    `json:"volume"`
	Muted    bool       `json:"muted,omitempty"`
	// Feed marks a shuffle over whole libraries, rebuilt from the origin.
	Feed bool `json:"feed,omitempty"`
	// Continue is continuing turned on for this queue (Player.Continue).
	Continue string    `json:"continue,omitempty"`
	SavedAt  time.Time `json:"savedAt"`
	// Started says a queue was loaded at some point; a file without it is
	// from before it was kept, and counts as started.
	Started *bool `json:"started,omitempty"`
}

func loadState(path string) (savedState, error) {
	var st savedState
	data, err := os.ReadFile(path)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("player state is corrupt: %w", err)
	}
	if st.Version > stateVersion {
		return st, fmt.Errorf("player state version %d is newer than this dmusic (%d)", st.Version, stateVersion)
	}
	return st, nil
}

// writeState is a variable so tests can stand in a slow disk.
var writeState = func(path string, st savedState) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, data, 0o600)
}

// restore loads the saved queue stopped, at its saved position, so resume
// can pick up where playback was. A state file that can't be read is moved
// aside rather than overwritten.
func (p *Player) restore() {
	if p.cfg.StatePath == "" {
		return
	}
	st, err := loadState(p.cfg.StatePath)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		aside := p.cfg.StatePath + ".unreadable"
		log.Warnf("%v; moved to %s", err, aside)
		_ = os.Rename(p.cfg.StatePath, aside)
		return
	}
	p.queue.Restore(st.Queue)
	p.restoredUID = p.queue.currentUID()
	p.started = st.Started == nil || *st.Started
	p.pos, p.savedPos = max(st.Position, 0), st.Position
	if st.Volume >= 0 {
		p.volume = min(st.Volume, p.opts.VolumeMax)
	}
	p.muted = st.Muted
	p.refeed = st.Feed
	if st.Continue == ContinueRandom || st.Continue == ContinueSimilar || st.Continue == ContinueOff {
		p.contMode = st.Continue
	}
	if p.contMode == ContinueOff && p.queue.Len() == 0 {
		p.cleared = &cleared{}
	}
}

func (p *Player) markDirty() {
	if p.cfg.StatePath == "" {
		return
	}
	p.dirty = true
	if p.saveTimer == nil {
		p.saveTimer = time.After(saveDelay)
	}
}

// save hands the state to the writer, in place of an older one still waiting.
// Only the loop calls it, so it never blocks.
func (p *Player) save() {
	p.saveTimer = nil
	if !p.dirty {
		return
	}
	p.dirty = false
	p.savedPos = p.pos
	started := p.everQueued()
	st := savedState{Version: stateVersion, Started: &started, Queue: p.queue.State(), Position: p.pos, Volume: p.volume, Muted: p.muted,
		Feed: p.feed != nil || p.refeed, Continue: p.contMode, SavedAt: time.Now()}
	select {
	case <-p.saves:
	default:
	}
	p.saves <- st
}

// startWriter writes what save hands over, so a slow disk holds up no command.
// The returned channel closes once saves is closed and the last state written.
func (p *Player) startWriter() <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for st := range p.saves {
			if err := writeState(p.cfg.StatePath, st); err != nil {
				log.Warnf("save player state: %v", err)
			}
		}
	}()
	return done
}
