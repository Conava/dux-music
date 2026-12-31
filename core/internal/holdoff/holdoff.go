// Package holdoff keeps downloads waiting while their service takes none. A
// download that has to wait stays in its queue; one that fails for good
// doesn't come here.
package holdoff

import (
	"errors"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Poll is how often a queue in which everything waits looks again. Looking
// asks nothing of a service.
const Poll = 5 * time.Second

const (
	// RecheckEvery is how stale what a rule covers may get in a library that
	// never syncs.
	RecheckEvery = 12 * time.Hour
	// RecheckTick is how often that is looked at, which asks nothing of a
	// service, and how soon a list that couldn't be read is read again, at first.
	RecheckTick = 15 * time.Minute
)

const (
	minWait = time.Second
	// plainWait is the wait when nothing says how long: the service couldn't be
	// reached, or its gate has opened again already.
	plainWait = time.Minute
	// missingRow is how many songs in a row without a file on their server make
	// their library wait for missingWait.
	missingRow  = 5
	missingWait = 15 * time.Minute
)

// Gate says how long the service of a library refuses streams still; see
// source.StreamGate.
type Gate func(library string) time.Duration

// Board holds what waits: whole libraries, and single tracks. It is safe for
// concurrent use.
type Board struct {
	// Plain is the wait when nothing says how long.
	Plain time.Duration

	gate Gate
	now  func() time.Time

	mu        sync.Mutex
	libraries map[string]entry
	tracks    map[source.Ref]entry
	// open are the gates that let downloads through at the last Look.
	open map[string]bool
	// missing are the songs of each library in a row that had no file.
	missing map[string]map[string]bool
}

type entry struct {
	code string
	// until is when the wait is over. A gated one is over when the gate says
	// so, which a play or another network can bring about early.
	until time.Time
	gated bool
	// missing is a hold for a row of songs without a file.
	missing bool
}

// New returns an empty Board.
func New(gate Gate) *Board {
	return &Board{Plain: plainWait, gate: gate, now: time.Now, libraries: map[string]entry{}, tracks: map[source.Ref]entry{}, open: map[string]bool{}, missing: map[string]map[string]bool{}}
}

// Later notes that ref failed with err, and says whether it can still be
// fetched later: err is then not about the track.
func (b *Board) Later(ref source.Ref, err error) bool {
	held, isHeld := source.HeldFor(err)
	refused := source.ConnectionRefused(err)
	var gate time.Duration
	if refused {
		gate = b.gate(ref.Library)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	switch {
	case refused:
		e := entry{code: refusedCode(err), until: now.Add(b.Plain)}
		if gate > 0 {
			e.until, e.gated = now.Add(gate), true
			delete(b.open, ref.Library)
		}
		b.libraries[ref.Library] = e
	case isHeld:
		b.libraries[ref.Library] = entry{code: source.ErrRateLimited.Code, until: now.Add(max(held, minWait))}
	case errors.Is(err, source.ErrNoConnection):
		b.libraries[ref.Library] = entry{code: source.ErrNoConnection.Code, until: now.Add(b.Plain)}
	case errors.Is(err, source.ErrNoMusic):
		b.libraries[ref.Library] = entry{code: source.ErrNoMusic.Code, until: now.Add(b.Plain)}
	default:
		return false
	}
	return true
}

// Tried notes how a download of ref ended, nil being a success. A drive that
// isn't there fails for every song, so a row of missing files holds the library.
func (b *Board) Tried(ref source.Ref, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case err == nil:
		b.served(ref.Library)
	case errors.Is(err, source.ErrFileMissing):
		row := b.missing[ref.Library]
		if row == nil {
			row = map[string]bool{}
			b.missing[ref.Library] = row
		}
		if row[ref.ID] = true; len(row) >= missingRow {
			delete(b.missing, ref.Library)
			b.libraries[ref.Library] = entry{until: b.now().Add(missingWait), missing: true}
		}
	}
}

// Served ends what a row of missing files set up: the library gave a song.
func (b *Board) Served(library string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.served(library)
}

func (b *Board) served(library string) {
	delete(b.missing, library)
	if b.libraries[library].missing {
		delete(b.libraries, library)
	}
}

// MissingHeld says whether a row of missing files holds the library.
func (b *Board) MissingHeld(library string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.libraries[library]
	return ok && e.missing && b.holds(e, library)
}

// Away counts err, which key met, when it is a server that can't be reached,
// and holds its library; up asks whether the server answers at all. ok is false
// for any other err, and for a gated service, which tells itself whether it is
// there.
func (b *Board) Away(t *Tally, library string, key any, err error, gated bool, up func() bool) (v Verdict, ok bool) {
	if gated || !errors.Is(err, source.ErrNoConnection) {
		return v, false
	}
	b.Later(source.Ref{Library: library}, err)
	return t.Failed(library, key, up), true
}

func refusedCode(err error) string {
	if errors.Is(err, source.ErrTooManyRequests) {
		return source.ErrTooManyRequests.Code
	}
	return source.ErrBotCheck.Code
}

// Hold makes a whole library wait for d, for a reason named by code.
func (b *Board) Hold(library, code string, d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.libraries[library] = entry{code: code, until: b.now().Add(d)}
}

// HoldTrack makes a single track wait for d, for a reason named by code, ""
// for none worth telling.
func (b *Board) HoldTrack(ref source.Ref, code string, d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tracks[ref] = entry{code: code, until: b.now().Add(d)}
}

// Look asks the gates of the libraries that have something waiting, once each,
// for the calls of Waits that follow.
func (b *Board) Look() {
	b.mu.Lock()
	ask := map[string]bool{}
	for lib, e := range b.libraries {
		if e.gated {
			ask[lib] = true
		}
	}
	b.mu.Unlock()
	for lib := range ask {
		ask[lib] = b.gate(lib) <= 0
	}
	b.mu.Lock()
	b.open = ask
	b.mu.Unlock()
}

// Forget drops what is known of a track that left the queue.
func (b *Board) Forget(ref source.Ref) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.tracks, ref)
}

// Waits says whether ref has to wait, and the code of the reason; "" is only
// its turn that hasn't come. It goes by the last Look.
func (b *Board) Waits(ref source.Ref) (code string, waits bool) {
	return b.WaitsFor(ref, false)
}

// WaitsFor is Waits for a download the user may have started by hand, which a
// row of missing files doesn't hold.
func (b *Board) WaitsFor(ref source.Ref, hand bool) (code string, waits bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e, ok := b.libraries[ref.Library]; ok && (!hand || !e.missing) {
		if b.holds(e, ref.Library) {
			return e.code, true
		}
		delete(b.libraries, ref.Library)
	}
	if e, ok := b.tracks[ref]; ok && b.holds(e, ref.Library) {
		return e.code, true
	}
	return "", false
}

func (b *Board) holds(e entry, library string) bool {
	if e.gated {
		return !b.open[library]
	}
	return b.now().Before(e.until)
}

// Drop forgets a removed library.
func (b *Board) Drop(library string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.libraries, library)
	delete(b.missing, library)
	for ref := range b.tracks {
		if ref.Library == library {
			delete(b.tracks, ref)
		}
	}
}
