// Package cast plays the queue on Chromecast, DLNA and Sonos devices through
// the shared cast-helper (protocol 3 or newer, 9 for DLNA and Sonos). The helper runs as `cast-helper attach` only
// while something needs it: the device list on screen or a cast of ours.
package cast

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// Topic carries Status; it is in the default subscription.
	Topic = "cast"
	// TopicDevices carries the device list. Discovery runs while a client
	// subscribes to it, so the UI subscribes while its device list shows.
	TopicDevices = "castDevices"

	clientID   = "dplayer" // legacy: a cast started before the rename stays ours
	clientName = "Dux Music"
	// minProtocol has edit: queue changes reach a playing cast at once.
	minProtocol = 3

	// The cast gets this many queue entries from the current one on, and
	// the next window once it plays the last of them. Art is looked up for
	// the first few only (server covers are downloads).
	maxItems = 200
	artItems = 5

	// The receiver counts as having played the stop entry out when it was
	// this close to the end of it.
	runOutSlack  = 5.0
	readyTimeout = 5 * time.Second
	// A helper that exits while the device list shows is restarted after this.
	watchEvery = 3 * time.Second
	// closeWait bounds how long the helper may take to pass on the last
	// commands before it is killed.
	closeWait = 2 * time.Second
	// settleWait bounds how long reports from before a jump or a seek are
	// held back.
	settleWait = 5 * time.Second
)

var (
	ErrNotInstalled = errors.New("cast-helper is not installed")
	ErrUpdate       = errors.New("cast-helper is too old for Dux Music; update cast-helper")
)

var errClosed = errors.New("casting has ended")

// errInsecure is ErrorInfo code insecureServer: a server track's stream URL
// carries the library's credentials and the receiver fetches it itself, so
// plain http is cast only from a server on the home network.
const (
	errInsecure = "insecureServer"
	// errPrivate is a server reached with a certificate or headers the
	// receiver doesn't have.
	errPrivate = "privateServer"
	// errHelperStopped is cast-helper ending by itself during our cast.
	errHelperStopped = "helperStopped"
)

type Player interface {
	SetRemote(ctx context.Context, r player.Remote, resume bool) error
	RemoteUpdate(ctx context.Context, uid uint64, pos float64, paused bool, volume float64) error
	// RemoteRanOut: the receiver stopped after the stop entry uid. The player
	// ends the cast through Remote.Stop when a stop rule really ends there,
	// else it does nothing.
	RemoteRanOut(ctx context.Context, uid uint64) error
	// RemoteFailed: the device picked never played. paused is for a cast that
	// had played elsewhere (played).
	RemoteFailed(ctx context.Context, played, paused bool) error
}

type Libraries interface {
	Get(id string) (source.Source, error)
	Stream(ctx context.Context, ref source.Ref) (player.Stream, error)
}

type Config struct {
	Ctx           context.Context
	Player        Player
	Libraries     Libraries
	Publish       func(topic string, data any)
	HasSubscriber func(topic string) bool
	// Find locates cast-helper; FindHelper when nil.
	Find func() string
	// MarkPath is a file that is there from the first cast until Close, for
	// EndLeftover. Empty keeps none.
	MarkPath string
}

// Status is what the UI shows: whether casting is possible, and the cast
// session, ours or another client's (the shell's Cast plugin).
type Status struct {
	Available    bool         `json:"available"`
	UpdateNeeded bool         `json:"updateNeeded"`
	Version      string       `json:"version,omitempty"`
	Casting      bool         `json:"casting"`
	Session      *SessionInfo `json:"session"`
	Error        *ErrorInfo   `json:"error,omitempty"`
}

type SessionInfo struct {
	Device    string  `json:"device"`
	Name      string  `json:"name"`
	Phase     string  `json:"phase"`
	Title     string  `json:"title,omitempty"`
	Position  float64 `json:"position"`
	Duration  float64 `json:"duration"`
	Paused    bool    `json:"paused"`
	Volume    float64 `json:"volume"`
	CanVolume bool    `json:"canVolume"`
	Owner     *owner  `json:"owner,omitempty"`
}

// ErrorInfo is the helper's error code; clients word it themselves.
type ErrorInfo struct {
	Code    string   `json:"code"`
	Detail  string   `json:"detail,omitempty"`
	Missing []string `json:"missing,omitempty"`
	// Device is the one that couldn't be connected to.
	Device string `json:"device,omitempty"`
}

type Bridge struct {
	cfg        Config
	watchEvery time.Duration

	// leftover is held while an earlier run's cast is ended, which Close waits for.
	leftover sync.Mutex

	mu       sync.Mutex
	proc     *proc
	closed   bool
	ready    chan struct{}
	protocol int
	// final: the queue handed to Load ends at a stop rule.
	final bool
	// sentRepeat is what the receiver was last told to repeat, playing the
	// entry it is to be on.
	sentRepeat  string
	playing     uint64
	version     string
	devices     []Device
	sess        *session
	discovering bool
	lastErr     *ErrorInfo
	// Our cast. started is set once the helper shows a session on our device;
	// sent is the queue uids in the cast's order, at the receiver's index in
	// it; gen discards stale queue builds.
	casting bool
	started bool
	// leaving: another device was picked and the helper still ends the cast on
	// the one before. The queue goes out once it has.
	leaving bool
	// heard: the device picked has played. A pause before that is kept in
	// pausing and sent then, as a device starts playing by itself.
	heard, pausing bool
	// played: a device of this cast has played; wasPaused: the last one was
	// paused as another was picked.
	played, wasPaused bool
	// asked is the index of a jump the receiver hasn't reported yet, seekTo
	// where a seek sent on the first play should land; zero times for neither.
	asked                 int
	seekTo                float64
	askedUntil, seekUntil time.Time
	// repause: the queue being sent anew was paused and stays so.
	repause bool
	device  string
	// kind is that device's protocol, "" until the helper listed it.
	kind        string
	sent        []uint64
	gen         int
	pendingSeek float64
	// reread sends the queue anew, the playing entry too.
	reread bool
	items  []player.Item
	at     int
	// lookup ends the queue build in progress, nil when none is; wanted is the
	// entry it starts at.
	lookup context.CancelFunc
	wanted uint64
	// due is the next entry once it starts within a minute (NextDue), else 0.
	due      uint64
	tickStop chan struct{}
	// disk says the queue on the receiver holds something served from here.
	disk bool
	// loop is the player's repeat all: the receiver starts over after its
	// last item, so the whole queue is sent when it fits.
	loop bool
	// one is the player's repeat one.
	one bool
}

func New(cfg Config) *Bridge {
	if cfg.Find == nil {
		cfg.Find = FindHelper
	}
	return &Bridge{cfg: cfg, pendingSeek: -1, watchEvery: watchEvery}
}

// endLocked ends our cast and the stream lookups made for it.
func (b *Bridge) endLocked() {
	b.casting, b.started, b.leaving, b.heard, b.pausing, b.repause = false, false, false, false, false, false
	b.played, b.wasPaused = false, false
	b.askedUntil, b.seekUntil = time.Time{}, time.Time{}
	b.cancelLookupLocked()
}

func (b *Bridge) cancelLookupLocked() {
	if b.lookup != nil {
		b.lookup()
		b.lookup = nil
	}
}

// replacedLocked says whether another entry than uid is being looked up to
// play instead of what the receiver still plays.
func (b *Bridge) replacedLocked(uid uint64) bool { return b.lookup != nil && b.wanted != uid }

// ensure starts the attach if none runs. Called with mu held.
func (b *Bridge) ensure() error {
	if b.proc != nil {
		return nil
	}
	if b.closed {
		return errClosed
	}
	bin := b.cfg.Find()
	if bin == "" {
		return ErrNotInstalled
	}
	p, err := startHelper(b.cfg.Ctx, bin, b.onEvent)
	if err != nil {
		return err
	}
	b.proc, b.ready, b.protocol = p, make(chan struct{}), 0
	_ = p.send(map[string]any{"cmd": "hello", "client": clientID, "name": clientName})
	_ = p.send(map[string]any{"cmd": "check"})
	return nil
}

// readyLocked releases what waits for the helper's first check or its exit.
func (b *Bridge) readyLocked() {
	select {
	case <-b.ready:
	default:
		close(b.ready)
	}
}

// releaseIfIdle ends the attach once nothing needs it. Called with mu held.
func (b *Bridge) releaseIfIdle() {
	if b.proc != nil && !b.discovering && !b.casting {
		b.proc.close()
		b.proc = nil
	}
}

func (b *Bridge) send(cmd map[string]any) {
	if b.proc == nil {
		return
	}
	if err := b.proc.send(cmd); err != nil {
		log.Warnf("cast %v: %v", cmd["cmd"], err)
	}
}

func (s *session) position(now time.Time) float64 {
	pos := s.Position
	if s.PlayerState == "PLAYING" && !s.Paused && s.PositionAt > 0 {
		pos += now.Sub(time.UnixMilli(s.PositionAt)).Seconds() * max(s.Rate, 1)
	}
	if s.Duration > 0 {
		pos = min(pos, s.Duration)
	}
	return max(pos, 0)
}

func (s *session) mine() bool { return s.Owner != nil && s.Owner.ID == clientID }

func (b *Bridge) onEvent(p *proc, ev event) {
	b.mu.Lock()
	if p != b.proc {
		b.mu.Unlock()
		return
	}
	// From before the cast can end below.
	heard, played := b.heard, b.played
	detach := false
	var ranOut uint64
	ended, errLog := "", ""
	var update func()
	var devices []Device
	publishDevices := false
	switch ev.Event {
	case "check":
		b.protocol, b.version = max(ev.Protocol, 1), ev.Version
		b.readyLocked()
		if b.protocol >= minProtocol && b.discovering {
			b.send(map[string]any{"cmd": "discover", "on": true})
		}
	case "state":
		prev := b.sess
		b.devices, b.sess = castable(ev.Devices), ev.Session
		if b.discovering {
			devices, publishDevices = append([]Device{}, b.devices...), true
		}
		detach, ranOut, update = b.followLocked(prev)
		ended = "the session ended or another client took it over"
	case "error":
		if b.leaving {
			b.mu.Unlock()
			return // about the device left
		}
		detail := logtext.Clean(ev.Detail)
		b.lastErr = &ErrorInfo{Code: ev.Code, Detail: detail, Missing: ev.Missing}
		if b.casting && (b.sess == nil || b.sess.Phase == "starting" || b.sess.Phase == "authorizing") {
			b.lastErr.Device = b.device
		}
		errLog = fmt.Sprintf("cast helper error %q: %s", ev.Code, detail)
		switch {
		case b.casting && !b.started:
			b.endLocked()
			detach = true
			ended = "the receiver refused with " + ev.Code
		case ev.Code == "loadFailed":
			// No state follows a stop entry that fails to load.
			ranOut = b.stopEntryLocked(b.sess)
		}
	case "exit":
		// discovering stays set: the helper comes back while the device
		// list is still on screen.
		b.proc, b.sess = nil, nil
		if b.discovering {
			time.AfterFunc(b.watchEvery, b.reviveDiscovery)
		}
		b.readyLocked()
		if b.casting {
			b.lastErr = &ErrorInfo{Code: errHelperStopped, Detail: "cast-helper exited during the cast"}
			b.endLocked()
			detach = true
			ended = "cast-helper exited"
		}
	default:
		b.mu.Unlock()
		return
	}
	if detach {
		b.releaseIfIdle()
	}
	b.retick()
	b.mu.Unlock()
	if errLog != "" {
		log.Warn(errLog)
	}
	// The player follows the receiver first: it only accepts a run-out on
	// its current entry.
	if update != nil {
		update()
	}
	if ranOut != 0 {
		if err := b.cfg.Player.RemoteRanOut(b.cfg.Ctx, ranOut); err != nil {
			log.Warnf("cast run-out: %v", err)
		}
	}
	if detach {
		log.Infof("cast ended: %s", ended)
		var err error
		if heard {
			err = b.cfg.Player.SetRemote(b.cfg.Ctx, nil, false)
		} else {
			// Nobody listening to a speaker expects this computer to start.
			err = b.cfg.Player.RemoteFailed(b.cfg.Ctx, played, true)
		}
		if err != nil {
			log.Warnf("cast ended: %v", err)
		}
	}
	if publishDevices {
		b.cfg.Publish(TopicDevices, devices)
	}
	b.cfg.Publish(Topic, b.Status())
}

// followLocked matches our cast to the helper's session: it ends when the
// session is gone or another client took it over, else the player follows
// its track, position, pause and volume. While a stop rule cuts the queue,
// it also tells whether the receiver stopped after the stop entry (ranOut
// is that entry's uid, else 0); prev is the session before this one.
func (b *Bridge) followLocked(prev *session) (detach bool, ranOut uint64, update func()) {
	if !b.casting {
		return false, 0, nil
	}
	s := b.sess
	if b.leaving {
		if s != nil && s.mine() {
			return false, 0, nil
		}
		b.leaving = false
		b.queueLocked(max(slices.IndexFunc(b.items, func(it player.Item) bool { return it.UID == b.wanted }), 0), max(b.pendingSeek, 0))
		return false, 0, nil
	}
	if !b.started {
		if s == nil || s.Device != b.device {
			return false, 0, nil
		}
		b.started = true
	}
	if s == nil {
		// Stopped on the TV and played out look the same; only the
		// position tells them apart.
		ranOut = b.judgeLocked(prev, "gone")
	}
	if s == nil || (s.Owner != nil && !s.mine()) {
		b.endLocked()
		return true, ranOut, nil
	}
	b.castToLocked(s.Device)
	answered := false
	if !b.askedUntil.IsZero() {
		if s.Index != b.asked && time.Now().Before(b.askedUntil) {
			return false, 0, nil // from before the jump
		}
		answered, b.askedUntil = s.Index == b.asked, time.Time{}
	}
	if s.Index != b.at && s.Index >= 0 && s.Index < len(b.sent) && !answered {
		// The receiver moved on by itself: a position wanted is the other song's.
		b.seekUntil = time.Time{}
		if !b.heard && b.at >= 0 {
			b.pendingSeek = 0
		}
	}
	if b.pendingSeek > 1 && s.Phase == "casting" && s.PlayerState == "PLAYING" {
		b.send(map[string]any{"cmd": "seek", "position": b.pendingSeek})
		b.seekTo, b.seekUntil = b.pendingSeek, time.Now().Add(settleWait)
		b.pendingSeek = -1
	}
	if s.Phase == "casting" && (s.PlayerState == "PLAYING" || s.PlayerState == "PAUSED") {
		if b.pausing && s.PlayerState == "PLAYING" {
			b.send(map[string]any{"cmd": "pause"})
			s.Paused = true
		}
		b.heard, b.played, b.pausing = true, true, false
	}
	update = b.updateLocked()
	if s.Index != b.at {
		b.at = s.Index
		if s.Index >= 0 && s.Index < len(b.sent) && !b.replacedLocked(b.sent[s.Index]) {
			b.playing = b.sent[s.Index]
			if b.repeats() != b.sentRepeat {
				b.repeatLocked()
			}
		}
		b.refillLocked()
	}
	if s.PlayerState == "IDLE" && prev != nil && prev.Index == s.Index {
		ranOut = b.judgeLocked(prev, "idle")
	}
	if ranOut == 0 && s.Index >= 0 && s.Index < len(s.Queue) && s.Queue[s.Index].Status == "failed" {
		// The stop entry can't be prepared: nothing will play it.
		ranOut = b.stopEntryLocked(s)
	}
	return false, ranOut, update
}

// stopEntryLocked is the uid of the entry s is on when it is the stop entry
// of the cut queue, else 0: the one entry the receiver has nothing after.
func (b *Bridge) stopEntryLocked(s *session) uint64 {
	if !b.casting || !b.final || s == nil || len(b.items) == 0 || s.Index < 0 || s.Index != len(b.sent)-1 ||
		b.sent[s.Index] != b.items[len(b.items)-1].UID {
		return 0
	}
	return b.sent[s.Index]
}

// judgeLocked decides from the session before (prev) whether the receiver
// stopped after the stop entry because it ended: prev played it, within
// runOutSlack of its end. It returns the entry's uid then, else 0, and logs
// the numbers.
func (b *Bridge) judgeLocked(prev *session, what string) uint64 {
	uid := b.stopEntryLocked(prev)
	if uid == 0 || prev.Phase != "casting" || (prev.PlayerState != "PLAYING" && prev.PlayerState != "BUFFERING") ||
		prev.Index >= len(prev.Queue) || prev.Queue[prev.Index].Status != "ready" {
		// An entry still preparing never played: its state is the old item's.
		return 0
	}
	pos, lib := prev.position(time.Now()), b.items[len(b.items)-1].Track.Duration
	near := (prev.Duration > 0 && pos >= prev.Duration-runOutSlack) || (lib > 0 && pos >= lib-runOutSlack)
	log.Infof("cast: receiver %s at %.0f s of %.0f s (library %.0f s): stop entry played out: %t", what, pos, prev.Duration, lib, near)
	if !near {
		return 0
	}
	return uid
}

// refillLocked runs when the receiver starts the last item of the window:
// the queue goes on from that item, which an edit doesn't interrupt.
func (b *Bridge) refillLocked() {
	if b.at < 0 || b.at != len(b.sent)-1 || b.replacedLocked(b.sent[b.at]) {
		return
	}
	i := slices.IndexFunc(b.items, func(it player.Item) bool { return it.UID == b.sent[b.at] })
	if i < 0 || i+1 >= len(b.items) {
		return
	}
	b.queueLocked(i, -1)
}

// queueLocked sends the window from items[i]: an edit of the running
// queue where the helper has it, else a new queue starting at start.
func (b *Bridge) queueLocked(i int, start float64) {
	b.gen++
	if b.leaving {
		b.wanted = b.items[i].UID
		if start >= 0 {
			b.pendingSeek = start
		}
		return
	}
	cmd := "queue"
	if len(b.sent) > 0 && !b.reread {
		cmd = "edit"
		if b.sentRepeat != b.repeats() {
			b.repeatLocked()
		}
	} else {
		b.pendingSeek = start
		if s := b.sess; b.reread && b.heard && s != nil && (s.Paused || s.PlayerState == "PAUSED") {
			b.repause = true
		}
		b.reread = false
	}
	// An edit keeps the playing entry only when its source string is the same
	// as the helper holds, and a server can make a new URL per lookup.
	var keep string
	if s := b.sess; cmd == "edit" && s != nil && s.Index >= 0 && s.Index < len(b.sent) && s.Index < len(s.Queue) &&
		b.sent[s.Index] == b.items[i].UID {
		keep = s.Queue[s.Index].Source
	}
	// The lookups for what played before this go with it.
	b.cancelLookupLocked()
	ctx, cancel := context.WithCancel(b.cfg.Ctx)
	b.lookup, b.wanted = cancel, b.items[i].UID
	due := b.wanted
	if keep != "" {
		due = b.due
	}
	go b.sendQueue(ctx, b.gen, cmd, slices.Clone(b.windowLocked(i)), b.wanted, due, keep, b.loops())
}

// windowLocked is what the receiver gets from items[i]: the next maxItems,
// or with repeat all the whole queue when it fits, so looping it starts over
// at the queue's first track.
func (b *Bridge) windowLocked(i int) []player.Item {
	if b.loops() && len(b.items) <= maxItems {
		return b.items
	}
	return b.items[i:min(len(b.items), i+maxItems)]
}

// loops says whether the receiver starts over after its last item: repeat
// all, unless the queue was cut at a stop rule.
func (b *Bridge) loops() bool { return b.loop && !b.final }

// repeats is what the receiver plays again when it ends: the song ("item"),
// the queue ("show") or nothing. The stop entry of a cut queue plays once.
func (b *Bridge) repeats() string {
	switch {
	case b.one && (!b.final || len(b.items) == 0 || b.playing != b.items[len(b.items)-1].UID):
		return "item"
	case b.loops():
		return "show"
	}
	return ""
}

// repeatLocked tells a running cast what to repeat.
func (b *Bridge) repeatLocked() {
	b.sentRepeat = b.repeats()
	b.send(map[string]any{"cmd": "repeat", "repeat": b.sentRepeat})
}

// SetRepeatOne mirrors repeat one to the receiver.
func (b *Bridge) SetRepeatOne(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.one == on {
		return
	}
	b.one = on
	if b.casting && len(b.sent) > 0 && b.repeats() != b.sentRepeat {
		b.repeatLocked()
	}
}

// SetLoop mirrors repeat all to the receiver.
func (b *Bridge) SetLoop(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loop == on {
		return
	}
	b.loop = on
	if !b.casting || len(b.sent) == 0 {
		return
	}
	b.repeatLocked()
	if i := slices.IndexFunc(b.items, func(it player.Item) bool { return b.at >= 0 && b.at < len(b.sent) && it.UID == b.sent[b.at] }); i >= 0 {
		b.queueLocked(i, -1)
	}
}

// updateLocked captures what the player should follow; the returned func
// calls the player, which must happen without mu.
func (b *Bridge) updateLocked() func() {
	s := b.sess
	if s == nil || !b.askedUntil.IsZero() && s.Index != b.asked && time.Now().Before(b.askedUntil) {
		return nil
	}
	var uid uint64
	if s.Index >= 0 && s.Index < len(b.sent) {
		uid = b.sent[s.Index]
	}
	if b.replacedLocked(uid) {
		return nil // the player has moved on from what still plays
	}
	pos, paused := s.position(time.Now()), b.pausing || s.Paused || s.PlayerState == "PAUSED"
	// Until the device plays and has sought there, the song stays where it is
	// to be.
	switch {
	case !b.heard:
		if b.pendingSeek < 0 {
			return nil
		}
		pos = b.pendingSeek
	case b.seekUntil.IsZero():
	case pos > b.seekTo-1 && pos < b.seekTo+10 || time.Now().After(b.seekUntil):
		b.seekUntil = time.Time{}
	default:
		pos = b.seekTo
	}
	vol := -1.0
	if s.CanVolume {
		vol = s.Volume * 100
	}
	return func() {
		if err := b.cfg.Player.RemoteUpdate(b.cfg.Ctx, uid, pos, paused, vol); err != nil {
			log.Debugf("cast follow: %v", err)
		}
	}
}

// Play casts the queue to a device from the current track and position,
// or takes a running or connecting cast there.
func (b *Bridge) Play(ctx context.Context, deviceID string) error {
	if deviceID == "" {
		return errors.New("device is required")
	}
	if err := b.answering(ctx); err != nil {
		return err
	}
	b.mu.Lock()
	if b.proc == nil {
		b.mu.Unlock()
		return errors.New("cast-helper exited before it answered")
	}
	if b.protocol < minProtocol {
		b.releaseIfIdle()
		b.mu.Unlock()
		return ErrUpdate
	}
	if b.casting {
		b.repickLocked(deviceID)
		b.retick()
		b.mu.Unlock()
		b.cfg.Publish(Topic, b.Status())
		return nil
	}
	b.casting, b.started, b.sent, b.lastErr, b.at = true, false, nil, nil, -1
	b.castToLocked(deviceID)
	b.mark()
	b.mu.Unlock()
	if err := b.cfg.Player.SetRemote(ctx, b, false); err != nil {
		b.mu.Lock()
		b.endLocked()
		b.releaseIfIdle()
		b.mu.Unlock()
		return err
	}
	b.cfg.Publish(Topic, b.Status())
	return nil
}

// answering starts the helper if none runs and waits for its first check, which
// follows the state it sends at the start.
func (b *Bridge) answering(ctx context.Context) error {
	b.mu.Lock()
	if err := b.ensure(); err != nil {
		b.mu.Unlock()
		return err
	}
	ready := b.ready
	b.mu.Unlock()
	select {
	case <-ready:
		return nil
	case <-time.After(readyTimeout):
		return errors.New("cast-helper didn't answer")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *Bridge) mark() {
	if b.cfg.MarkPath == "" {
		return
	}
	if err := os.WriteFile(b.cfg.MarkPath, nil, 0o600); err != nil {
		log.Warnf("cast: %v", err)
	}
}

func (b *Bridge) unmark() {
	if b.cfg.MarkPath == "" {
		return
	}
	if err := os.Remove(b.cfg.MarkPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warnf("cast: %v", err)
	}
}

// EndLeftover stops the cast of a daemon that ended without Close, as after a
// crash. The device would play on beside this computer, and nothing here could
// stop it. The helper isn't started unless there was a cast.
func (b *Bridge) EndLeftover(ctx context.Context) error {
	if b.cfg.MarkPath == "" {
		return nil
	}
	if _, err := os.Stat(b.cfg.MarkPath); err != nil {
		return nil //nolint:nilerr // no cast ran
	}
	b.leftover.Lock()
	defer b.leftover.Unlock()
	if err := b.answering(ctx); err != nil {
		return err
	}
	b.mu.Lock()
	if b.casting {
		b.mu.Unlock()
		return nil // it replaces the old one
	}
	p := b.proc
	if b.sess != nil && b.sess.mine() {
		log.Infof("cast: stopping the one an earlier run left on %s", b.sess.Name)
		b.send(map[string]any{"cmd": "stop"})
	}
	b.releaseIfIdle()
	released := p != nil && b.proc == nil
	b.mu.Unlock()
	// The mark goes once the stop is passed on: a daemon that ends before that
	// leaves it to the next one.
	if released && !p.ended(closeWait) {
		p.kill()
		return errors.New("cast-helper didn't end by itself")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.casting {
		b.unmark()
	}
	return nil
}

// Close ends our cast and the helper for good. It returns once the helper has
// passed the stop on.
func (b *Bridge) Close() {
	b.leftover.Lock()
	defer b.leftover.Unlock()
	b.mu.Lock()
	p := b.proc
	if b.casting {
		b.endLocked()
		b.send(map[string]any{"cmd": "stop"})
	}
	b.closed, b.discovering, b.proc = true, false, nil
	b.retick()
	b.mu.Unlock()
	if p != nil {
		p.close()
		if !p.ended(closeWait) {
			log.Warnf("cast-helper didn't end by itself")
			p.kill()
			p.ended(closeWait / 4)
		}
	}
	b.unmark()
}

// repickLocked takes our cast to another device, whatever state it is in. The
// helper's own "move" isn't used: it does nothing while a device is still
// looked up, and reports the end of the session in between.
func (b *Bridge) repickLocked(device string) {
	if device == b.device {
		return
	}
	b.castToLocked(device)
	b.lastErr = nil
	if s := b.sess; b.heard && s != nil {
		b.wasPaused = s.Paused || s.PlayerState == "PAUSED"
	}
	if len(b.sent) == 0 {
		return // nothing went out yet: what is being prepared goes to this one
	}
	if s := b.sess; b.started && s != nil && s.Phase == "casting" && b.at >= 0 && b.at < len(b.sent) && !b.replacedLocked(b.sent[b.at]) {
		b.wanted = b.sent[b.at]
		if b.pendingSeek <= 1 {
			b.pendingSeek = s.position(time.Now())
			if !b.seekUntil.IsZero() {
				b.pendingSeek = b.seekTo
			}
		}
	}
	b.gen++
	b.cancelLookupLocked()
	b.askedUntil, b.seekUntil = time.Time{}, time.Time{}
	b.started, b.leaving, b.heard, b.sent, b.at = false, true, false, nil, -1
	b.send(map[string]any{"cmd": "stop"})
}

// retick runs the position ticker exactly while our cast plays. Called
// with mu held after anything that changes the session or the cast.
func (b *Bridge) retick() {
	s := b.sess
	on := b.casting && b.started && s != nil && s.PlayerState == "PLAYING" && !s.Paused
	switch {
	case on && b.tickStop == nil:
		b.tickStop = make(chan struct{})
		go b.tick(b.tickStop)
	case !on && b.tickStop != nil:
		close(b.tickStop)
		b.tickStop = nil
	}
}

// tick moves the player's position on while the cast plays: the receiver
// reports it only on changes.
func (b *Bridge) tick(stop <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-b.cfg.Ctx.Done():
			return
		case <-stop:
			return
		case <-t.C:
		}
		b.mu.Lock()
		update := b.updateLocked()
		b.mu.Unlock()
		if update != nil {
			update()
		}
	}
}

// StopCast ends our cast and plays on locally from its position; resume
// keeps it playing when it was.
func (b *Bridge) StopCast(ctx context.Context, resume bool) error {
	b.mu.Lock()
	if !b.casting {
		b.mu.Unlock()
		return nil
	}
	// Before the device played, its state says nothing about the song.
	unheard := resume && !b.heard
	played, wasPaused := b.played, b.wasPaused
	resume = resume && !b.pausing && b.sess != nil && !b.sess.Paused && b.sess.PlayerState != "PAUSED"
	b.endLocked()
	b.send(map[string]any{"cmd": "stop"})
	b.releaseIfIdle()
	b.retick()
	b.mu.Unlock()
	var err error
	if unheard {
		err = b.cfg.Player.RemoteFailed(ctx, played, wasPaused)
	} else {
		err = b.cfg.Player.SetRemote(ctx, nil, resume)
	}
	b.cfg.Publish(Topic, b.Status())
	return err
}

// The helper lists AirPlay devices, which nothing can be cast to.
func castable(devices []Device) []Device {
	return slices.DeleteFunc(slices.Clone(devices), func(d Device) bool { return d.Protocol == "airplay" })
}

// Devices is the last device list the helper reported, the castable ones.
func (b *Bridge) Devices() []Device {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Device{}, b.devices...)
}

func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := Status{Casting: b.casting, Version: b.version, Error: b.lastErr}
	st.UpdateNeeded = b.protocol > 0 && b.protocol < minProtocol
	st.Available = !st.UpdateNeeded && b.cfg.Find() != ""
	if s := b.sess; s != nil && (!b.casting || s.Device == b.device) {
		st.Session = &SessionInfo{Device: s.Device, Name: s.Name, Phase: s.Phase, Title: s.Title,
			Position: s.position(time.Now()), Duration: s.Duration, Paused: s.Paused || s.PlayerState == "PAUSED",
			Volume: s.Volume, CanVolume: s.CanVolume, Owner: s.Owner}
	}
	return st
}

// Subscribed runs after every subscription change: discovery runs while a
// client subscribes to TopicDevices, and new subscribers get the status.
func (b *Bridge) Subscribed() {
	b.cfg.Publish(Topic, b.Status())
	watching := b.cfg.HasSubscriber(TopicDevices)
	if watching {
		b.cfg.Publish(TopicDevices, b.Devices())
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case !watching && b.discovering:
		b.discovering = false
		b.send(map[string]any{"cmd": "discover", "on": false})
		b.releaseIfIdle()
	case watching && !b.discovering:
		if err := b.ensure(); err != nil {
			return
		}
		b.discovering = true
		if b.protocol >= minProtocol {
			b.send(map[string]any{"cmd": "discover", "on": true})
		}
	}
}

// reviveDiscovery restarts a helper that exited while the device list shows;
// its "check" turns discovery back on.
func (b *Bridge) reviveDiscovery() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.discovering && b.proc == nil && b.cfg.HasSubscriber(TopicDevices) {
		_ = b.ensure()
	}
}

// Load, SetPaused, Seek, SetVolume and Stop make the bridge the player's
// Remote while casting. They run on the player loop and never wait.

// Load with start < 0 is a queue edit while items[index] plays on. final
// says items end at a stop rule: the receiver ends there and doesn't loop.
func (b *Bridge) Load(items []player.Item, index int, start float64, final bool) {
	if index < 0 || index >= len(items) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items, b.final, b.playing = items, final, items[index].UID
	window := b.windowLocked(index)
	if start < 0 {
		have := b.sent
		if len(window) == 0 || window[0].UID == items[index].UID {
			have = b.sent[min(max(b.at, 0), len(b.sent)):]
		}
		if len(have) > 0 && slices.Equal(uids(window), have) && b.sentRepeat == b.repeats() {
			return
		}
		b.queueLocked(index, b.pendingSeek)
		return
	}
	// A pick or skip before the device plays moves where that is.
	b.seekUntil = time.Time{}
	if !b.heard {
		b.pendingSeek = start
	}
	if i := slices.Index(b.sent, items[index].UID); i >= 0 && start < 1 && b.lookup == nil && !b.reread {
		if b.repeats() != b.sentRepeat {
			b.repeatLocked()
		}
		b.send(map[string]any{"cmd": "jump", "index": i})
		b.asked, b.askedUntil = i, time.Now().Add(settleWait)
		return
	}
	b.queueLocked(index, start)
}

// Reread makes the next Load send the queue anew, after the playing song's
// stream became another.
func (b *Bridge) Reread() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reread = true
}

// NextDue names the entry that starts within a minute, 0 for none. One the
// receiver doesn't have, as its stream couldn't be looked up ahead, is looked
// up again now.
func (b *Bridge) NextDue(uid uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.due = uid
	if uid == 0 || !b.casting || b.at < 0 || b.at >= len(b.sent) {
		return
	}
	cur := b.sent[b.at]
	if b.sent[(b.at+1)%len(b.sent)] == uid || b.replacedLocked(cur) {
		return
	}
	if i := slices.IndexFunc(b.items, func(it player.Item) bool { return it.UID == cur }); i >= 0 {
		b.queueLocked(i, -1)
	}
}

func uids(items []player.Item) []uint64 {
	out := make([]uint64, len(items))
	for i, it := range items {
		out[i] = it.UID
	}
	return out
}

// streamDue resolves the track that is due, which gets more time than the
// others.
func (b *Bridge) streamDue(ctx context.Context, t source.Track) (player.Stream, error) {
	ctx, cancel := context.WithTimeout(source.WithUrgency(ctx, source.Due), player.DueTimeout)
	defer cancel()
	return b.cfg.Libraries.Stream(player.WithEntry(ctx, t), t.Ref())
}

// sendQueue resolves what the receiver opens: files as paths, server tracks
// as stream URLs. Those carry credentials (never log them) and the receiver
// fetches them itself, so a server on plain http isn't cast at all. due is the
// entry whose stream is due, and lookups ends once this queue is not wanted
// any more.
func (b *Bridge) sendQueue(lookups context.Context, gen int, cmd string, window []player.Item, current, due uint64, keep string, loop bool) {
	lookups = source.ForReceiver(lookups)
	var dueStream player.Stream
	var dueErr error
	if i := slices.IndexFunc(window, func(it player.Item) bool { return it.UID == due }); i >= 0 {
		dueStream, dueErr = b.streamDue(lookups, window[i].Track)
	}
	ctx, cancel := context.WithTimeout(lookups, 30*time.Second)
	defer cancel()
	var items []map[string]any
	var sent []uint64
	insecure, private, disk := false, false, false
	for i, it := range window {
		if lookups.Err() != nil {
			return
		}
		t := it.Track
		st := player.Stream{URL: keep}
		if keep == "" || it.UID != current {
			err := dueErr
			if st = dueStream; it.UID != due {
				st, err = b.cfg.Libraries.Stream(player.WithEntry(source.WithUrgency(ctx, source.Queued), t), t.Ref())
			}
			if err != nil {
				private = private || errors.Is(err, source.ErrNotForReceiver)
				log.Infof("cast: skipping %q: %s", t.Title, logtext.Clean(err.Error()))
				continue
			}
		}
		item := map[string]any{"title": t.Title, "artist": t.Artist, "album": t.Album}
		switch {
		case filepath.IsAbs(st.URL):
			item["path"] = st.URL
			disk = true
		case source.ReceiverGets(st.URL):
			item["url"] = st.URL
			disk = disk || onThisComputer(st.URL)
		default:
			insecure = true
			log.Infof("cast: skipping %q: its server is public and not reached over https", t.Title)
			continue
		}
		if i < artItems {
			if art := b.cover(ctx, t); art != "" {
				item["art"] = art
			}
		}
		items = append(items, item)
		sent = append(sent, it.UID)
	}
	b.mu.Lock()
	if gen != b.gen || !b.casting {
		b.mu.Unlock()
		return
	}
	b.cancelLookupLocked()
	if keep != "" && b.at >= 0 && b.at < len(b.sent) && b.sent[b.at] != current {
		// The receiver went on meanwhile; this edit would take it back.
		b.refillLocked()
		b.mu.Unlock()
		return
	}
	if private {
		b.lastErr = &ErrorInfo{Code: errPrivate, Detail: "another device can't open this server's streams"}
	}
	if insecure {
		b.lastErr = &ErrorInfo{Code: errInsecure, Detail: "server tracks from a public server are cast only over https"}
	}
	if len(items) == 0 {
		// Nothing the receiver may open: the cast ends before it starts.
		heard, played := b.heard, b.played
		b.endLocked()
		b.releaseIfIdle()
		b.retick()
		b.mu.Unlock()
		log.Warnf("cast ended: the receiver can open none of the %d tracks", len(window))
		var err error
		if heard {
			err = b.cfg.Player.SetRemote(b.cfg.Ctx, nil, false)
		} else {
			err = b.cfg.Player.RemoteFailed(b.cfg.Ctx, played, true)
		}
		if err != nil {
			log.Warnf("cast ended: %v", err)
		}
		b.cfg.Publish(Topic, b.Status())
		return
	}
	index := max(slices.Index(sent, current), 0)
	b.sent, b.at = sent, index
	b.askedUntil = time.Time{}
	if sent[index] != current {
		// The receiver starts on another song than the one asked for.
		b.playing = sent[index]
		if !b.heard || cmd == "queue" {
			b.pendingSeek = 0
		}
	}
	diskChanged := b.disk != disk
	b.disk = disk
	if cmd == "edit" {
		b.send(map[string]any{"cmd": "edit", "items": items, "index": index})
		if b.repeats() != b.sentRepeat {
			b.repeatLocked()
		}
	} else {
		if b.repause {
			// A device starts playing by itself.
			b.heard, b.pausing, b.repause = false, true, false
		}
		queue := map[string]any{"cmd": "queue", "device": b.device, "items": items, "index": index, "loop": loop}
		b.sentRepeat = ""
		if loop {
			b.sentRepeat = "show"
		}
		if b.repeats() == "item" {
			b.sentRepeat, queue["repeat"] = "item", "item"
		}
		b.send(queue)
	}
	b.mu.Unlock()
	if insecure || private || diskChanged {
		b.cfg.Publish(Topic, b.Status())
	}
}

// FedFromHere says the cast plays through this computer, so it has to stay
// awake. A Chromecast fetches server tracks itself, DLNA and Sonos devices get
// everything from cast-helper.
func (b *Bridge) FedFromHere() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.casting && (b.disk || b.kind == "dlna" || b.kind == "sonos")
}

// castToLocked makes id the device of the cast. Its protocol is kept, since the
// device can leave the list while it plays; a TV with several has an id that
// doesn't name the one used.
func (b *Bridge) castToLocked(id string) {
	if id != b.device {
		b.device, b.kind = id, ""
	}
	if i := slices.IndexFunc(b.devices, func(d Device) bool { return d.ID == id }); i >= 0 {
		b.kind = b.devices[i].Protocol
	} else if b.kind == "" {
		b.kind, _, _ = strings.Cut(id, ":")
	}
}

// onThisComputer is a stream the app itself serves. cast-helper passes it on.
func onThisComputer(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return u.Hostname() == "localhost" || err == nil && ip.IsLoopback()
}

func (b *Bridge) cover(ctx context.Context, t source.Track) string {
	if t.CoverID == "" {
		return ""
	}
	src, err := b.cfg.Libraries.Get(t.Library)
	if err != nil {
		return ""
	}
	c, ok := src.(source.CoverArt)
	if !ok {
		return ""
	}
	path, err := c.Cover(ctx, t.CoverID, 600)
	if err != nil {
		return ""
	}
	return path
}

func (b *Bridge) SetPaused(paused bool) {
	cmd := "resume"
	if paused {
		cmd = "pause"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.casting && !b.heard {
		b.pausing = paused
		b.wasPaused = b.wasPaused && paused
		return
	}
	b.send(map[string]any{"cmd": cmd})
}

func (b *Bridge) Seek(pos float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seekUntil = time.Time{}
	// A released helper drops a seek sent before the device plays.
	if b.leaving || b.casting && !b.heard {
		b.pendingSeek = pos
		return
	}
	b.pendingSeek = -1
	b.send(map[string]any{"cmd": "seek", "position": pos})
}

func (b *Bridge) SetVolume(level float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.send(map[string]any{"cmd": "volume", "level": min(max(level/100, 0), 1)})
}

// Stop is the player's stop (or a cleared queue) while casting: the cast
// ends and the player is local again.
func (b *Bridge) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.casting {
		return
	}
	b.endLocked()
	b.send(map[string]any{"cmd": "stop"})
	b.releaseIfIdle()
	b.retick()
	go func() { b.cfg.Publish(Topic, b.Status()) }()
}
