// Package player drives mpv over its JSON IPC socket. The daemon owns the
// queue; mpv only ever holds the current track and the one after it, which
// is enough for gapless playback and prefetching.
package player

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	TopicStatus = "player"
	// TopicBackend carries the backend that plays from now on.
	TopicBackend  = "playerBackend"
	TopicPosition = "position"
	TopicQueue    = "queue"
	TopicError    = "playerError"
	// TopicPlayed is a play that counts: half the track or 4 minutes heard.
	// Not in the default subscription; history and scrobbling follow it.
	TopicPlayed = "played"
	// TopicLoaded carries a Loaded once a playing stream has loaded.
	TopicLoaded = "playerLoaded"
	// TopicAudioDevices carries mpv's audio-device-list on every change.
	TopicAudioDevices = "mpvAudioDevices"
	// CodeNeedsMPV is the code of a TopicError for a track in a format only
	// mpv plays, while the built-in player plays.
	CodeNeedsMPV = "needsMpv"
	// CodeNoOutput is the code of a TopicError when the output fails.
	CodeNoOutput = "noOutput"
	// CodeOutputGone is the code of a TopicError for a pause on disconnect.
	CodeOutputGone = "outputGone"
	// CodeTrackFailed is the code of a TopicError for a track that failed
	// while the queue moves on.
	CodeTrackFailed = "trackFailed"
	// CodeNoRadio is the code of a TopicError for a radio that brought nothing
	// to play after its first track.
	CodeNoRadio = "noRadio"

	maxRestarts   = 3
	restartWindow = time.Minute

	saveDelay = 2 * time.Second
	// resolveTimeout bounds a stream lookup ahead of time, which may wait on a
	// server; DueTimeout bounds one for a track that is due, where a source may
	// try several ways after each other.
	resolveTimeout = time.Minute
	DueTimeout     = 150 * time.Second
	// While playing, the saved position may lag this far behind.
	positionSaveEvery = 15.0
)

// playReplyAfter is how long a play command waits for its stream before it
// answers that the track is loading; a failure after that is published.
const playReplyAfter = 20 * time.Second

// seekLost is how long a seek may go without its seek event before it counts
// as lost: mpv sends none for a seek in a stream it can't seek. A variable so
// tests can shorten it.
var seekLost = 5 * time.Second

// stoppedSeekEnd is the share of a track's length a seek while stopped can
// reach, so play doesn't end the track at once. The seekbar caps at the same.
const stoppedSeekEnd = 0.99

type State string

const (
	StatePlaying State = "playing"
	StatePaused  State = "paused"
	StateStopped State = "stopped"
)

// Stream is what mpv opens for a track. GainDB is a measured loudness
// correction, used only when the file has no ReplayGain tags; GuessDB is an
// estimate to play at while there is none, which is never stored; Silence is
// the file's measured leading and trailing silence.
type Stream struct {
	URL     string
	GainDB  *float64
	GuessDB *float64
	Silence loudness.Silence
	// Copy is set when the audio is another library's copy of the song: gain,
	// silence and format are that copy's.
	Copy *source.Track
	// gone marks an entry that keeps the playing track's gain and silence but
	// can't be opened any more.
	gone bool
}

// errNoSound is a start that found neither mpv nor a sound server.
var errNoSound = errors.New("playback needs mpv or a sound server")

// Resolver turns a track into what mpv should open.
type Resolver interface {
	Stream(ctx context.Context, ref source.Ref) (Stream, error)
}

// track is the track whose audio the stream is.
func (s Stream) track(own source.Track) source.Track {
	if s.Copy != nil {
		return *s.Copy
	}
	return own
}

// CopyTeller is optional on a Resolver: it hears of a copy that couldn't be
// played. Neither method may block.
type CopyTeller interface {
	// CopyFailed: it is gone or can't be decoded.
	CopyFailed(ref source.Ref)
	// CopyBroke: its server didn't deliver it, which may pass.
	CopyBroke(ref source.Ref)
}

// CopyBatcher is optional on a CopyFinder: it finds the answers for many songs
// at once, so a search through a long queue doesn't ask for each.
type CopyBatcher interface {
	StandInsAhead(tracks []source.Track)
}

// ErrNoCopy is a stream lookup of a song whose own library can't play it and
// none of whose copies can be opened.
var ErrNoCopy = errors.New("no copy of the song can be opened")

// CopyFinder is optional on a Resolver: it knows the songs another library's
// copy plays while their own can't, which are then neither skipped nor held.
// It must not ask a service.
type CopyFinder interface {
	StandsIn(t source.Track) bool
}

// Prober is optional on a Resolver: it measures, in the background, the
// loudness of a track that has no gain at all, and calls done with it.
type Prober interface {
	// ctx ends when the track is no longer current or next.
	Probe(ctx context.Context, ref source.Ref, done func(gain float64))
}

// Availability is optional on a Resolver: the queue passes over the tracks
// it says to skip (library offline, file gone). Neither method may block.
type Availability interface {
	Skip(ref source.Ref) bool
	// Failed is told that mpv couldn't open ref. It checks the track's
	// library and calls recheck once the answer is in; false when there is
	// nothing to check.
	Failed(ref source.Ref, recheck func()) bool
}

// StreamHolder is optional on a Resolver: it knows the libraries whose service
// gives no streams for now. The queue plays on with other libraries meanwhile.
// No method may block or ask the service.
type StreamHolder interface {
	// StreamFailed is told why a track that was due couldn't start, and says
	// whether its library is held now.
	StreamFailed(ref source.Ref, err error) bool
	// StreamWorked is told that one could; true when its service gave it.
	StreamWorked(ref source.Ref) bool
	Held(ref source.Ref) bool
	// CanAsk says that looking ref up again can tell that the hold is over.
	CanAsk(ref source.Ref) bool
	// Stamp changes whenever Held or Availability.Skip may answer differently.
	Stamp() uint64
}

// DueTeller is optional on a Resolver: it hears which tracks play now or start
// within dueAhead, each time that changes. It must not block.
type DueTeller interface {
	StreamsDue(refs []source.Ref)
}

// FailureTeller is optional on a Resolver: it knows why mpv couldn't open a
// track it had resolved. It must not block.
type FailureTeller interface {
	StreamFailure(ref source.Ref) error
}

type Config struct {
	// Blocked, when set, says which entries never come up by themselves. It
	// must not block; BlocksChanged tells when it answers differently.
	Blocked   func(Item) bool
	Binary    string
	Socket    string
	ExtraArgs []string
	// Backend BackendBuiltin plays with the built-in engine even when mpv
	// is installed; otherwise mpv plays when it is on PATH and starts.
	Backend string
	// OnBackend is told on the loop which backend plays from now on; it
	// must not block.
	OnBackend func(backend string)
	Resolver  Resolver
	Publish   func(topic string, data any)
	// Continue returns tracks to play when the queue runs out and
	// continuing is on; mode is ContinueRandom or ContinueSimilar. seeds are
	// the session's tracks, newest last. Tracks in queued are already in the
	// queue and should not come back. It also says why it chose each of them.
	Continue func(ctx context.Context, mode string, seeds []source.Track, queued map[source.Ref]bool) ([]source.Track, map[source.Ref]Why, error)
	// Offtopic returns the parts of a track without music, none for what is no
	// music video. It may wait on a server and is called off the loop.
	Offtopic func(ctx context.Context, t source.Track) []Span
	// Refeed rebuilds the feed of a restored queue that was a shuffle over
	// whole libraries (PlayFeed), from its origin.
	Refeed func(ctx context.Context, origin Origin) (Feed, error)
	// StatePath is where the queue, position, volume and modes are saved;
	// empty disables saving.
	StatePath string
	Options   Options
	// System is the default output's volume, for VolumeSystem; nil when
	// the system has no mixer we can drive.
	System SystemVolume
}

// Options are the playback settings the player applies to mpv.
type Options struct {
	VolumeMax float64
	// Gapless is mpv's gapless-audio: weak, yes or no.
	Gapless string
	// ReplayGain is mpv's replaygain: track, album or no.
	ReplayGain string
	// Speed is mpv's speed.
	Speed float64
	// PreservePitch is mpv's audio-pitch-correction: at another speed the
	// pitch stays.
	PreservePitch bool
	// Crossfade is how many seconds each track blends into the next; 0 is
	// off. Consecutive tracks of one album always play gapless.
	Crossfade float64
	// AutoContinue is what plays when the queue runs out.
	AutoContinue string
	// IdleExit ends mpv after this long with nothing playing; 0 keeps it.
	IdleExit time.Duration
	// VolumeTarget is what volume and mute act on: VolumeApp (mpv) or
	// VolumeSystem (the default output; mpv stays at 100).
	VolumeTarget string
	// SkipSilence plays a track from the end of its leading silence up to
	// the start of its trailing silence.
	SkipSilence bool
	// SkipOfftopic leaves out the parts of a music video without music.
	SkipOfftopic bool
	// FadePause fades out before pausing and in after resuming.
	FadePause bool
	// HTTPProxy is the proxy mpv fetches streams through; "" leaves it to the
	// environment.
	HTTPProxy string
}

// previousThreshold is how many seconds a track plays before Previous
// restarts it instead of going back. The UI predicts Previous with the same value.
const previousThreshold = 3

const (
	BackendMPV     = "mpv"
	BackendBuiltin = "builtin"
)

const (
	VolumeApp    = "app"
	VolumeSystem = "system"
)

const (
	ContinueOff     = "off"
	ContinueRandom  = "random"
	ContinueSimilar = "similar"
)

func DefaultOptions() Options {
	return Options{VolumeMax: 100, Gapless: "weak", ReplayGain: "track", Speed: 1, PreservePitch: true, AutoContinue: ContinueOff, VolumeTarget: VolumeApp}
}

// Sleep is the sleep timer: Mode off, timer (stop at At, unix seconds),
// endOfTrack (stop when the current track ends) or afterEntry (stop when
// the queue entry with UID Entry ends).
type Sleep struct {
	Mode  string `json:"mode"`
	At    int64  `json:"at,omitempty"`
	Entry uint64 `json:"entry,omitempty"`
}

const (
	SleepOff        = "off"
	SleepTimer      = "timer"
	SleepEndOfTrack = "endOfTrack"
	SleepAfterEntry = "afterEntry"
)

type Status struct {
	State    State         `json:"state"`
	Position float64       `json:"position"`
	Duration float64       `json:"duration"`
	Volume   float64       `json:"volume"`
	Muted    bool          `json:"muted"`
	Sleep    Sleep         `json:"sleep"`
	Index    int           `json:"index"`
	Length   int           `json:"length"`
	Track    *source.Track `json:"track"`
	// PlaysFrom is the library the current track's audio comes from, which may
	// hold another copy of the song; empty while unknown or casting.
	PlaysFrom string `json:"playsFrom,omitempty"`
	// Loading is set while the current track's stream is still looked up;
	// State already says playing or paused.
	Loading bool `json:"loading"`
	// Waiting says that Loading is the wait for the next track; Track has ended.
	Waiting bool   `json:"-"`
	Shuffle bool   `json:"shuffle"`
	Repeat  string `json:"repeat"`
	// Continuing says the queue is extended endlessly when it runs out: by
	// the autoContinue setting, or turned on for this queue (Continue).
	Continuing bool `json:"continuing"`
	// Fresh says no queue was ever loaded: nothing was played or staged, so
	// a queue that is empty now was never cleared.
	Fresh bool `json:"fresh"`
	// Ended says the queue played out to its end and nothing plays now.
	Ended bool `json:"ended"`
	// Casting says a remote (a cast device) plays the queue instead of mpv.
	Casting bool `json:"casting"`
	// VolumeTarget is what Volume and Muted are: VolumeApp or VolumeSystem.
	// SystemVolume says the system target is available.
	VolumeTarget string `json:"volumeTarget"`
	SystemVolume bool   `json:"systemVolume"`
	// Backend plays the audio: BackendMPV or BackendBuiltin, which can't
	// crossfade or change the speed. Seekable says the current track can
	// seek.
	Backend      string `json:"backend"`
	CanCrossfade bool   `json:"canCrossfade"`
	// CanRoute is false on the built-in player: the equalizer and several
	// outputs are PipeWire sinks that only mpv can reach.
	CanRoute         bool `json:"canRoute"`
	CanChangeSpeed   bool `json:"canChangeSpeed"`
	CanPreservePitch bool `json:"canPreservePitch"`
	// Speed is what playback runs at: 1 on the built-in player.
	Speed float64 `json:"speed"`
	// VolumeMax is the top of the volume range: 100, or 130 with boost.
	VolumeMax float64 `json:"volumeMax"`
	Seekable  bool    `json:"seekable"`
	// CanFade is false on an mpv that can't fade.
	CanFade bool   `json:"canFade"`
	Error   string `json:"error,omitempty"`
	// At is when Position was true, in unix ms like Position.At, while the
	// last time-pos still is the position; 0 when not known, and a client
	// takes the time it received the status.
	At int64 `json:"at,omitempty"`
}

// Played is a TopicPlayed event.
type Played struct {
	Track    source.Track `json:"track"`
	PlayedAt int64        `json:"playedAt"`
}

// Position is a TopicPosition event. At is when Position was true, in unix
// ms (the clock of JavaScript's Date.now()); while Playing, the position
// moves on at Speed seconds per second from there.
type Position struct {
	Position float64 `json:"position"`
	Duration float64 `json:"duration"`
	Playing  bool    `json:"playing"`
	Speed    float64 `json:"speed"`
	At       int64   `json:"at"`
}

type QueueSnapshot struct {
	Index   int    `json:"index"`
	Items   []Item `json:"items"`
	Origin  Origin `json:"origin"`
	Shuffle bool   `json:"shuffle"`
	Repeat  string `json:"repeat"`
	// Blocked, when set, says which items never come up by themselves.
	Blocked func(Item) bool `json:"-"`
}

// Upcoming lists the next n tracks that play after the one at index, in play
// order, without the blocked ones.
func (q QueueSnapshot) Upcoming(index, n int) []source.Track {
	if index < 0 || index >= len(q.Items) || q.Repeat == RepeatOne {
		return nil
	}
	var out []source.Track
	for i := 1; i < len(q.Items) && len(out) < n; i++ {
		j := index + i
		if j >= len(q.Items) {
			if q.Repeat != RepeatAll {
				break
			}
			j %= len(q.Items)
		}
		if q.Blocked != nil && q.Blocked(q.Items[j]) {
			continue
		}
		out = append(out, q.Items[j].Track)
	}
	return out
}

type Player struct {
	cfg  Config
	ops  chan func()
	done chan struct{}

	// Owned by the loop goroutine.
	queue     *Queue
	proc      *process
	procErr   error
	curEntry  int64
	nextEntry int64
	nextUID   uint64
	// endedInto is the entry mpv moves to after the current file ended; a
	// start-file for it is followed even once the queue dropped that entry.
	endedInto int64
	active    bool

	// Skipping silence: the current file started at startAt and ends at
	// endAt (0: its end); the prefetched one starts at nextStart.
	startAt, endAt, nextStart float64

	// loaded is false until mpv has opened the current file; seeks before
	// that fail in mpv, so they wait in pendingSeek. Once loaded,
	// pendingSeek is the position asked for, shown until it lands: until
	// the seek event, mpv still reports the old position.
	loaded      bool
	pendingSeek float64
	// sentSeek is the one seek sent and waiting for its seek event (-1:
	// none). Both backends merge seeks queued before one runs into a single
	// event, so a second seek waits in pendingSeek until the first lands.
	sentSeek float64
	sentAt   time.Time
	paused   bool
	// hushes counts the wishes to be quiet (hush).
	hushes atomic.Uint64
	// woken is what hushes was when something was last asked to play.
	woken     uint64
	pos       float64
	timePos   posStamp // the last time-pos and when it arrived, for Status.At
	dur       float64
	volume    float64
	lastPos   float64
	restarts  []time.Time
	published Status
	opts      Options
	dirty     bool
	saveTimer <-chan time.Time
	savedPos  float64
	// feed tops up a shuffle over whole libraries or brings a radio; feeding is
	// set while a refill runs.
	feed    Feed
	feeding bool
	// feedDropped is every library removed while this queue played; a refill
	// or continue already running may still bring their tracks.
	feedDropped map[string]bool
	// queueGen changes with every new queue, so background work for an older
	// one (refs still resolving) knows to stop.
	queueGen uint64
	// refeed is a restored feed queue whose feed Config.Refeed rebuilds.
	refeed bool
	// started: a queue was loaded at some point; kept in the state file so
	// an emptied queue is told from one that never existed
	started bool
	// contMode is how this queue continues, overriding autoContinue;
	// ContinueOff stops it. contTried is the last item a continue already
	// found nothing after, while the libraries were as in contStamp.
	contMode  string
	contTried uint64
	contStamp uint64
	// goOn says that the next track to arrive is to play: Next was asked for at
	// the end of the queue, or playback ran out while more may come. A wish to
	// be quiet, a pick and playback going on by itself take it back.
	goOn bool
	more moreTimer
	// continues is how many continues are being fetched: a Next starts another.
	continues int
	// checking are the libraries being checked after a failure. Their tracks
	// are passed over until then.
	checking map[string]bool
	// cleared is set while Clear keeps continuing off for this queue.
	cleared *cleared
	// session is every track that has been in the queue since the last new
	// play, newest last; sessionUID is the newest queue item already in it.
	session    []source.Track
	sessionUID uint64
	// ended is set when the queue played out to its end.
	ended  bool
	runCtx context.Context
	// remote, when set, plays instead of mpv. castVolume is its volume, -1
	// until it is known; volume stays the app's own, which mpv plays at.
	remote     Remote
	castVolume float64
	// audioDevice is mpv's audio-device; audioEnv is extra environment for
	// mpv (PIPEWIRE_PROPS), which only a restart applies.
	audioDevice string
	audioEnv    []string
	// devices is set when mpv may list audio devices (see pipewireReachable).
	devices bool
	muted   bool
	// sysVolume and sysMuted are the system output's, for VolumeSystem.
	sysVolume  float64
	sysMuted   bool
	sleep      Sleep
	sleepTimer <-chan time.Time
	offtopic   offtopic
	// warmed is what is known about the next item.
	warmed offtopic
	// heard is how much of the current track was listened to; counted is
	// set once it made a play (TopicPlayed).
	heard     float64
	heardPos  float64
	counted   bool
	startedAt time.Time
	// playUID is the queue item heard and counted belong to.
	playUID uint64
	// listen is the record of it, listens how many there were, turn how the
	// next change of track is told, and restoredUID the item a restart brought
	// back.
	listen      listening
	listens     uint64
	turn        turn
	restoredUID uint64
	// reloading is the item being loaded again, whose listen goes on.
	reloading uint64
	// castSeek is where the player sent the receiver, until it reports there.
	castSeek    float64
	castSeeking bool
	// xf is the crossfade being lined up or playing (output.go).
	xf *fade
	// streams are the resolved URLs of the current and next items; resolving
	// may wait on a server, so it runs off the loop (resolving, loading).
	streams    map[uint64]Stream
	probes     map[uint64]context.CancelFunc
	replyAfter time.Duration
	// calledFor is the queue entry during which lastCall asked for the next.
	calledFor uint64
	// dueNext is the next entry that was named as due.
	dueNext uint64
	// askedDuring is the entry during which askHeld last ran; refused is the one
	// that was refused when it should have started.
	askedDuring, refused uint64
	refusedHeard         bool
	// refusals is why each held library was refused.
	refusals map[string]error
	ahead    dueLookup
	// before is whether a track was loaded, and paused, when the remote took
	// over.
	before struct{ held, paused bool }
	// chosen is the item the user asked for, which plays also while blocked.
	chosen uint64
	// picked is the item the next load is for if the user chose it; toldHeld
	// are the libraries whose hold was reported.
	picked   uint64
	toldHeld map[string]bool
	// fails is the run of tracks that failed (failed.go); openedAt is when the
	// current file was opened.
	fails    failRun
	openedAt time.Time
	// toldPassed says that a track passed over since something played gave the
	// reason; toldAge is the same for the whole queue. passPause is kept between
	// two such lookups, and passWait is what the next load waits.
	toldPassed, toldAge bool
	passPause, passWait time.Duration
	resolving           map[uint64]bool
	// outdated marks a lookup under way whose result no longer holds.
	outdated map[uint64]bool
	loading  *load
	// cueing says Cue's track is not loaded yet and nobody asked to play it:
	// a failure stops there, without an error and without moving the queue.
	cueing         bool
	publishedQueue QueueSnapshot
	idleTimer      <-chan time.Time
	// deviceList is mpv's last audio-device-list, kept while mpv is down.
	deviceList json.RawMessage
	// backend is what plays (Backend*); noSeek is set while the current
	// track can't seek.
	backend   string
	onBuiltin atomic.Bool
	noSeek    bool
	// forcedEntry is the mpv entry that was loaded as seekable against what
	// its stream can do; clients still see it as not seekable.
	forcedEntry int64
	// mpvArgs are the options mpv was started with after the base ones; a
	// crossfade starts its second mpv with them too.
	mpvArgs     []string
	scriptProbe scriptProbe
	// holds says whether a process has a connection from a gone address.
	holds func(pid int, gone func(netip.Addr) bool) bool
	// arrived counts the bytes a process's connections have taken in.
	arrived func(pid int) uint64
	stall   stallWatch
	cut     cutOff
	// start starts an mpv process (startProcess).
	start func(ctx context.Context, binary, socket string, extra, env []string) (*process, error)
	// retiring are backends that are still ending (retire).
	retiring sync.WaitGroup
	// saves holds the latest state the writer hasn't written yet.
	saves chan savedState
	// gain is the fallback the open file plays with (0: none) and nextGain
	// the lined-up one's; gainWritten is set once it was changed while open.
	gain, nextGain float64
	gainWritten    bool
	glide          *glide
	glideTick      <-chan time.Time
	// rampDir is a pause fade under way (-1 out, 1 in) at rampDB; sleepDB is
	// the sleep timer's fade over sleepSpan up to sleepEnd (ramp.go).
	rampDir         int
	rampDB, sleepDB float64
	rampTick        <-chan time.Time
	sleepTick       <-chan time.Time
	sleepEnd        time.Time
	sleepSpan       time.Duration
	noGain          bool
	// toldLoaded is the last TopicLoaded.
	toldLoaded toldLoaded
	loadedTick <-chan time.Time
}

func New(cfg Config) *Player {
	if cfg.Binary == "" {
		cfg.Binary = "mpv"
	}
	if cfg.Publish == nil {
		cfg.Publish = func(string, any) {}
	}
	if cfg.Options == (Options{}) {
		cfg.Options = DefaultOptions()
	}
	queue := newQueue(cfg.Resolver)
	queue.blocked = cfg.Blocked
	return &Player{
		cfg:         cfg,
		ops:         make(chan func()),
		done:        make(chan struct{}),
		queue:       queue,
		volume:      defaultVolume,
		pendingSeek: -1,
		sentSeek:    -1,
		opts:        cfg.Options,
		sleep:       Sleep{Mode: SleepOff},
		streams:     map[uint64]Stream{},
		probes:      map[uint64]context.CancelFunc{},
		resolving:   map[uint64]bool{},
		outdated:    map[uint64]bool{},
		toldHeld:    map[string]bool{},
		refusals:    map[string]error{},
		checking:    map[string]bool{},
		passPause:   holdoff.Pause,
		replyAfter:  playReplyAfter,
		start:       startProcess,
		holds:       link.Holds,
		arrived:     link.Received,
		stall:       stallWatch{told: map[string]bool{}},
		saves:       make(chan savedState, 1),
	}
}

// Run serves commands until ctx ends. mpv starts with the first command
// that needs it and ends after Options.IdleExit with nothing playing. A
// missing mpv does not stop the loop; commands report it and retry.
func (p *Player) Run(ctx context.Context) {
	defer close(p.done)
	p.runCtx = ctx
	p.setBackend(p.preferred())
	p.restore()
	p.noteSession()
	written := p.startWriter()
	for {
		p.armIdle()
		var notify <-chan struct{}
		var exited <-chan struct{}
		if p.proc != nil {
			notify = p.proc.conn.notify
			exited = p.proc.exited
		}
		p.armStall()
		p.armMore()
		p.armGiveUp()
		fadeNotify, fadeExited := p.fadeChans()
		select {
		case <-ctx.Done():
			p.endListen(EndQuit)
			p.dirty = p.cfg.StatePath != ""
			p.save()
			p.dropProc()
			p.retiring.Wait()
			close(p.saves)
			<-written
			return
		case <-p.idleTimer:
			p.idleTimer = nil
			if p.idle() {
				log.Infof("%s idle for %s; stopping it until the next play", p.backendName(), p.opts.IdleExit)
				p.dropProc()
			}
		case <-fadeNotify:
			p.onFadeEvents()
		case <-fadeExited:
			p.endFade()
		case <-p.stall.tick:
			p.stall.tick = nil
			p.drainEvents()
			p.checkStall(ctx)
		case <-p.more.tick:
			p.askAgain()
		case <-p.fails.tick:
			p.giveUp(ctx)
		case <-p.glideTick:
			p.glideTick = nil
			p.drainEvents()
			p.stepGlide(ctx)
		case <-p.rampTick:
			p.rampTick = nil
			p.drainEvents()
			p.stepRamp(ctx)
		case <-p.sleepTick:
			p.sleepTick = nil
			p.stepSleepFade(ctx)
		case <-p.loadedTick:
			p.loadedTick = nil
			p.drainEvents()
			p.stepLoaded(ctx)
		case <-p.saveTimer:
			p.save()
		case <-p.sleepTimer:
			p.sleepTimer = nil
			p.sleep = Sleep{Mode: SleepOff}
			if err := p.silence(ctx, false); err != nil {
				log.Warnf("sleep timer: %v", err)
			}
			p.endSleepFade(ctx)
			p.publishStatus()
		case op := <-p.ops:
			p.drainEvents()
			op()
		case <-notify:
			p.drainEvents()
		case <-exited:
			p.onCrash(ctx)
		}
	}
}

// idle is mpv with nothing to do: stopped, finished or with no queue.
func (p *Player) idle() bool {
	return p.proc != nil && !p.active && p.loading == nil && !p.waiting() && p.xf == nil && p.remote == nil
}

func (p *Player) armIdle() {
	switch {
	case !p.idle() || p.opts.IdleExit <= 0:
		p.idleTimer = nil
	case p.idleTimer == nil:
		p.idleTimer = time.After(p.opts.IdleExit)
	}
}

func (p *Player) drainEvents() {
	if p.proc == nil {
		return
	}
	for _, m := range p.proc.conn.takeEvents() {
		p.handle(m)
	}
}

// doPlay is do for commands that may load a track: when fn leaves the
// current track loading (errLoading), it waits off the loop for the result.
func (p *Player) doPlay(ctx context.Context, fn func(ctx context.Context) error) error {
	var l *load
	err := p.do(ctx, func(ctx context.Context) error {
		err := fn(ctx)
		if errors.Is(err, errLoading) {
			l, err = p.loading, nil
			l.waited = true
		}
		return err
	})
	if err != nil || l == nil {
		return err
	}
	Applied(ctx)
	select {
	case err := <-l.done:
		return err
	case <-ctx.Done():
		if l.settled.Swap(true) {
			return <-l.done
		}
		return ctx.Err()
	case <-time.After(p.replyAfter):
		if l.settled.Swap(true) {
			return <-l.done
		}
		return nil
	case <-p.done:
		return errors.New("player stopped")
	}
}

type appliedKey struct{}

// WithApplied has fn called once a command given ctx has taken effect and
// only waits for its track's stream, so commands sent after it needn't wait
// as well.
func WithApplied(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, appliedKey{}, fn)
}

// Applied runs the function WithApplied put on ctx, if any.
func Applied(ctx context.Context) {
	if fn, ok := ctx.Value(appliedKey{}).(func()); ok {
		fn()
	}
}

// do runs fn on the loop goroutine and waits for it.
func (p *Player) do(ctx context.Context, fn func(ctx context.Context) error) error {
	errCh := make(chan error, 1)
	op := func() { errCh <- fn(ctx) }
	select {
	case p.ops <- op:
	case <-p.done:
		return errors.New("player stopped")
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-errCh:
		return err
	case <-p.done:
		return errors.New("player stopped")
	}
}
