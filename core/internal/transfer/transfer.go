// Package transfer is what the copies on this device and the files saved to
// folders both tell the UI: how far an item is, and what became of a track.
package transfer

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// States of an Item and a Track. They are part of the IPC protocol.
const (
	// Idle is an item nobody asked for, or one that was given up.
	Idle = "idle"
	// Pending is a track that is queued; an item is Active then.
	Pending = "pending"
	Active  = "active"
	// Waiting is an item none of whose tracks can go on now.
	Waiting = "waiting"
	// Done is an item with nothing left to do, whatever was left out.
	Done = "done"
	// Skipped is a track that was left out.
	Skipped = "skipped"
	// Failed is an item whose tracks couldn't be listed.
	Failed = "failed"
)

// Kinds of items.
var Kinds = []string{source.ItemTrack, source.ItemAlbum, source.ItemPlaylist, source.ItemArtist}

const maxID = 512

// Ref names an item. Library is empty for a playlist of this device.
type Ref struct {
	Library string `json:"library"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
}

// Check refuses a Ref that can name nothing.
func (r Ref) Check() error {
	switch {
	case !slices.Contains(Kinds, r.Kind):
		return fmt.Errorf("kind must be one of %v", Kinds)
	case r.ID == "" || r.ID != source.Clean(r.ID) || len(r.ID) > maxID:
		return errors.New("give the item's id")
	case r.Library != source.Clean(r.Library):
		return errors.New("give the item's source")
	}
	return nil
}

// Skip counts the tracks of an item left out for one reason.
type Skip struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

// Item is how far an album, a playlist, an artist or a track is. Total is 0
// while its tracks are being listed.
type Item struct {
	Ref
	Name  string `json:"name,omitempty"`
	State string `json:"state"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	// Code is why the item waits or failed. With Done it says that the folder of
	// its files isn't there now.
	Code string `json:"code,omitempty"`
	// Skipped are the tracks left out, which Done doesn't count.
	Skipped []Skip `json:"skipped,omitempty"`
	// Folder holds the files of a saved item, and Missing counts those that
	// have been deleted there since.
	Folder  string `json:"folder,omitempty"`
	Missing int    `json:"missing,omitempty"`
	// Limited says that the service lists only a part of the item's tracks.
	Limited bool `json:"limited,omitempty"`
}

// Add counts one track of the item. The first that can go on makes the item
// Active, and until then a waiting one gives the reason.
func (i *Item) Add(t Track) {
	switch {
	case t.State == Done:
		i.Done++
	case t.State == Skipped:
		i.skip(t.Code)
	case t.State == Active, t.State == Pending && t.Code == "":
		i.State, i.Code = Active, ""
	case t.State == Pending && i.State != Active && i.Code == "":
		i.State, i.Code = Waiting, t.Code
	}
}

// Settle ends the count: with nothing under way the item is Done.
func (i *Item) Settle() {
	if i.State == Idle {
		i.State = Done
	}
}

func (i *Item) skip(code string) {
	for n := range i.Skipped {
		if i.Skipped[n].Code == code {
			i.Skipped[n].Count++
			return
		}
	}
	i.Skipped = append(i.Skipped, Skip{code, 1})
}

// Track is what became of one track.
type Track struct {
	source.Ref
	State string `json:"state"`
	// Code is why the track was left out, or waits while it is pending. With Done
	// it says that the folder of its file isn't there now.
	Code string `json:"code,omitempty"`
	// By are the kinds of what keeps a copy: track, album, playlist and so on.
	By []string `json:"by,omitempty"`
	// Folder is where the file was saved to.
	Folder string `json:"folder,omitempty"`
}

// State answers a question about items and tracks, in the order asked.
type State struct {
	Items  []Item  `json:"items"`
	Tracks []Track `json:"tracks"`
}

// Event carries the items and tracks that changed. Stale says that more tracks
// changed than it names, so that what is known of any has to be asked again.
type Event struct {
	State
	Stale bool `json:"stale,omitempty"`
}

// MaxTracks is how many tracks one event names; a bigger change only says that
// what is known of tracks is stale.
const MaxTracks = 200

// Every is the least time between two events.
const Every = 500 * time.Millisecond

// Notifier gathers what changed and reports it at most once per Every. Nothing
// runs while nothing changes.
type Notifier struct {
	Every time.Duration
	// Report is called on a goroutine of its own, never twice at a time. stale
	// says that more tracks changed than tracks names.
	Report func(items []Ref, tracks []source.Ref, stale bool)

	mu     sync.Mutex
	items  map[Ref]bool
	tracks map[source.Ref]bool
	stale  bool
	timer  *time.Timer
	last   time.Time
	closed bool
	work   sync.WaitGroup
}

// Touch notes that items and tracks changed. It doesn't block.
func (n *Notifier) Touch(items []Ref, tracks ...source.Ref) {
	if len(items)+len(tracks) > 0 {
		n.touch(items, tracks, false)
	}
}

// Stale notes that items and any number of tracks changed.
func (n *Notifier) Stale(items []Ref) { n.touch(items, nil, true) }

func (n *Notifier) touch(items []Ref, tracks []source.Ref, stale bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	if n.items == nil {
		n.items, n.tracks = map[Ref]bool{}, map[source.Ref]bool{}
	}
	n.stale = n.stale || stale
	for _, it := range items {
		n.items[it] = true
	}
	for _, t := range tracks {
		if n.tracks[t] = true; len(n.tracks) > MaxTracks {
			n.stale = true
			clear(n.tracks)
		}
	}
	if n.timer == nil {
		n.work.Add(1)
		n.timer = time.AfterFunc(max(0, time.Until(n.last.Add(n.Every))), n.fire)
	}
}

func (n *Notifier) fire() {
	defer n.work.Done()
	n.mu.Lock()
	items, tracks := make([]Ref, 0, len(n.items)), make([]source.Ref, 0, len(n.tracks))
	for it := range n.items {
		items = append(items, it)
	}
	for t := range n.tracks {
		tracks = append(tracks, t)
	}
	stale := n.stale
	n.items, n.tracks, n.stale = nil, nil, false
	n.mu.Unlock()
	if stale {
		tracks = nil
	}
	n.Report(items, tracks, stale)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.last, n.timer = time.Now(), nil
	if !n.closed && (len(n.items)+len(n.tracks) > 0 || n.stale) {
		n.work.Add(1)
		n.timer = time.AfterFunc(n.Every, n.fire)
	}
}

// Close drops what isn't reported yet and waits for a report on its way.
func (n *Notifier) Close() {
	n.mu.Lock()
	n.closed = true
	if n.timer != nil && n.timer.Stop() {
		n.work.Done()
	}
	n.mu.Unlock()
	n.work.Wait()
}
