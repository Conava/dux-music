// Package lyrics finds lyrics for the playing track through dux-go/lyrics:
// sidecar files next to local tracks, the track's own server when it serves
// lyrics, then the configured providers.
package lyrics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/lyrics/latin"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// Topic carries the current track's lyrics. It is not in the default
	// subscription: lyrics are looked up only while a client subscribes.
	Topic = "lyrics"
	// TopicProviders carries the provider list after a change.
	TopicProviders = "lyricsProviders"

	serverPrefix = "server:"
	// ServerSource is Result.source for lyrics from the track's own server.
	ServerSource = "server"
)

// Libraries is the part of the library manager lyrics need.
type Libraries interface {
	Get(id string) (source.Source, error)
	Tracks(ctx context.Context, refs []source.Ref) ([]source.Track, error)
}

// Event is the Topic payload. Result is the dux-go Result JSON unchanged.
type Event struct {
	Library string            `json:"library"`
	ID      string            `json:"id"`
	State   string            `json:"state"` // idle, loading, ready, error
	Result  *duxlyrics.Result `json:"result"`
	Error   string            `json:"error,omitempty"`
	// Chosen says the user picked these lyrics for this track.
	Chosen bool `json:"chosen,omitempty"`
	// Offset is the user's timing nudge in seconds, later when positive; Result already has it.
	Offset float64 `json:"offset,omitempty"`
	// Latin is the reading in Latin letters of each synced line, or of each
	// line of the trimmed plain text when nothing is synced; "" for a line
	// without one, and absent when no line has one.
	Latin []string `json:"latin,omitempty"`
}

type Config struct {
	CacheDir, ConfigDir, DataDir, Version string
	Libraries                             Libraries
	Publish                               func(topic string, data any)
	HasSubscriber                         func(topic string) bool
	// Enabled is the lyrics setting; nil is on.
	Enabled func() bool
	// Online says whether the providers may be asked, besides the lyrics file
	// and the track's own server; nil is yes.
	Online func() bool
	// AudioTiming says whether word timing is fitted to the audio; nil is off.
	AudioTiming func() bool
	// Intro is where a part without music at the start of the track ends, in
	// seconds, as far as that is known already; 0 or nil when none is.
	Intro func(ctx context.Context, t source.Track) float64
	// HasCopy says whether a server track still has a copy on this device;
	// known is false when that can't be told.
	HasCopy func(ctx context.Context, ref source.Ref) (has, known bool)
	// AudioFile finds a track's audio on this device.
	AudioFile func(ctx context.Context, ref source.Ref) (string, bool)
	// Decode reads a file as stereo floats at FitRate.
	Decode func(ctx context.Context, path string, read func(io.Reader) error) error
}

type Service struct {
	cfg       Config
	client    *duxlyrics.Client
	providers *providerStore

	mu      sync.Mutex
	track   *source.Track
	shown   string // key of the track the last event belongs to
	last    Event
	cancel  context.CancelFunc
	baseCtx context.Context // the context of work

	wasOn      bool
	wasFitting bool
	wasOnline  bool
	next       *source.Track
	warm       []warmed // newest last
	era        int      // counts the calls of forget
	warming    string   // key of the track being prefetched
	warmCancel context.CancelFunc
	decided    []decision           // newest last
	running    map[*pickRun]bool    // the picks a track change may cancel
	picking    map[string]int       // by track, how many picks are running
	arrived    map[string]bool      // tracks whose audio came during one
	unheard    map[string]time.Time // by fit, when the audio couldn't be read

	offsetMu sync.Mutex // one nudge reads and writes the file at a time

	work *lifecycle.Group
}

// decision is what the last automatic pick for a track weighed: the answers
// the user can pick from, and what it made of them.
type decision struct {
	key     string
	choices []Choice
	auto    *Auto
	// measurable says the track's audio was there for it.
	measurable bool
}

// maxDecided keeps the decisions of the current track and the prefetched ones.
const maxDecided = 2 * maxWarmed

func (s *Service) noteDecision(d decision) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decided = slices.DeleteFunc(s.decided, func(o decision) bool { return o.key == d.key })
	s.decided = append(s.decided, d)
	if len(s.decided) > maxDecided {
		s.decided = slices.Delete(s.decided, 0, 1)
	}
}

func (s *Service) lastDecision(k string) (decision, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.decided, func(d decision) bool { return d.key == k }); i >= 0 {
		return s.decided[i], true
	}
	return decision{}, false
}

// maxWarmed keeps the next track's result while the track after it is
// prefetched: the queue can report the new next before the player changes.
const maxWarmed = 3

// warmed is a prefetched result. Its cache entries wait in dir until the
// track plays, so a track that never does leaves nothing behind.
type warmed struct {
	key string
	res *duxlyrics.Result
	dir string
	// era is Service.era from when the search began: remember drops what was
	// found under settings that have changed since.
	era int
}

func New(ctx context.Context, cfg Config) *Service {
	work := lifecycle.Under(ctx)
	s := &Service{cfg: cfg, baseCtx: work.Context(), work: work, providers: openProviders(filepath.Join(cfg.ConfigDir, providersFile))}
	s.client = s.newClient(s.cacheDir())
	s.wasOn, s.wasFitting, s.wasOnline = s.enabled(), s.fitting(), s.mayAsk()
	s.work.Go(func() { s.refreshKept(); s.client.Prune() })
	s.work.Go(func() { pruneFits(filepath.Join(cfg.CacheDir, "lyrics-fit")) })
	if err := os.RemoveAll(s.aheadDir()); err != nil {
		log.Warnf("lyrics: %v", err)
	}
	return s
}

// closeWait bounds Close: the cache walks and the prune don't stop when
// cancelled, and shutdown must not wait for a whole walk.
const closeWait = 3 * time.Second

// Close cancels the lookups and waits up to closeWait for the service's
// goroutines. A dux-go lookup that was already running isn't cancelled and
// may still write its cache entry after Close returns, but sends nothing more.
func (s *Service) Close() {
	if !s.work.Close(closeWait) {
		log.Infof("lyrics: stopped waiting for background work after %s", closeWait)
	}
}

// endsWithService keeps lookups made with ctx from sending once the service
// closed. dux-go detaches its requests from ctx's cancellation but not from its
// values, so each connection a request is given is closed before it is written.
func (s *Service) endsWithService(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(c httptrace.GotConnInfo) {
		if s.baseCtx.Err() != nil {
			_ = c.Conn.Close()
		}
	}})
}

func (s *Service) newClient(dir string) *duxlyrics.Client {
	return duxlyrics.New(duxlyrics.Options{
		CacheDir:  dir,
		UserAgent: "dmusic/" + s.cfg.Version + " (+https://github.com/duxlabs-dev/dux-music)",
		Resolve:   s.resolve,
	})
}

// fitMaxAge is how long a measured shift is kept: about as long as the lyrics
// cache keeps the lyrics it was measured for.
const fitMaxAge = 90 * 24 * time.Hour

func pruneFits(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warnf("lyrics: can't read the measured shifts: %v", err)
		}
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > fitMaxAge {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				log.Warnf("lyrics: can't remove an old measured shift: %v", err)
			}
		}
	}
}

func (s *Service) keptDir() string  { return filepath.Join(s.cfg.CacheDir, "lyrics-kept") }
func (s *Service) cacheDir() string { return filepath.Join(s.cfg.CacheDir, "lyrics") }
func (s *Service) aheadDir() string { return filepath.Join(s.cfg.CacheDir, "lyrics-next") }

func (s *Service) enabled() bool { return s.cfg.Enabled == nil || s.cfg.Enabled() }

func (s *Service) mayAsk() bool { return s.cfg.Online == nil || s.cfg.Online() }

// order is the enabled sources by priority, the only way to the providers.
func (s *Service) order() []duxlyrics.Provider {
	order := s.providers.enabled()
	if s.mayAsk() {
		return order
	}
	return slices.DeleteFunc(order, func(p duxlyrics.Provider) bool { return p != ServerSource })
}

func (s *Service) fitting() bool { return s.cfg.AudioTiming != nil && s.cfg.AudioTiming() }

func hashed(k string) string {
	sum := sha256.Sum256([]byte(k))
	return hex.EncodeToString(sum[:])
}

func key(t *source.Track) string {
	if t == nil {
		return ""
	}
	return t.Library + ":" + t.ID
}

// TrackChanged is called with the playing track (nil when none). Lyrics are
// fetched only while someone subscribes to Topic.
func (s *Service) TrackChanged(t *source.Track) {
	s.mu.Lock()
	if key(t) == key(s.track) {
		s.mu.Unlock()
		return
	}
	s.track = t
	// Reading and fitting audio takes a core for seconds; only what plays or
	// comes next is worth it.
	for run := range s.running {
		if run.key != key(t) && run.key != key(s.next) {
			run.cancel()
		}
	}
	s.mu.Unlock()
	if s.cfg.HasSubscriber(Topic) {
		s.refresh()
	}
}

func found(r *duxlyrics.Result) bool { return r != nil && r.Found }

// NetworkChanged looks again for the lyrics that weren't found, as a lookup
// without the network can't tell that from a song without any. A source that
// did answer "none" is answered from dux-go's cache and not asked again.
func (s *Service) NetworkChanged() {
	s.work.Go(func() {
		if !s.enabled() || !Online() {
			return
		}
		s.mu.Lock()
		// The folders of prefetched entries stay: they hold the answers there were.
		s.warm = slices.DeleteFunc(s.warm, func(w warmed) bool { return !found(w.res) })
		s.decided = slices.DeleteFunc(s.decided, func(d decision) bool { return len(d.choices) == 0 })
		missed := s.track != nil && !s.last.Chosen && !found(s.last.Result)
		watched := s.cfg.HasSubscriber(Topic)
		if missed && !watched {
			s.shown = "" // the next subscriber looks it up
		}
		s.mu.Unlock()
		if missed && watched {
			s.lookUp(true)
		}
		s.prefetch()
	})
}

// Subscribed runs after any subscribe: a new lyrics subscriber gets the
// current state, fetching it if nobody was watching when the track changed.
func (s *Service) Subscribed() {
	if !s.cfg.HasSubscriber(Topic) {
		return
	}
	s.mu.Lock()
	// An idle result for a track is what lyrics being off left behind.
	stale := s.shown != key(s.track) || s.last.State == "error" || (s.last.State == "idle" && s.track != nil)
	last := s.last
	s.mu.Unlock()
	if stale {
		s.refresh()
		return
	}
	s.publish(last)
	s.prefetch()
}

func (s *Service) refresh() { s.lookUp(false) }

// lookUp finds the current track's lyrics and shows them. A quiet one is a
// second look, which leaves what is shown until it has an answer.
func (s *Service) lookUp(quiet bool) {
	s.mu.Lock()
	ahead := s.track
	s.mu.Unlock()
	// reads the file, so before the lock is taken for good
	own := ahead != nil && s.enabled() && s.superseded(s.baseCtx, *ahead)
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	t := s.track
	s.shown = key(t)
	if t == nil || !s.enabled() {
		ev := Event{State: "idle"}
		s.last = ev
		s.mu.Unlock()
		s.publish(ev)
		return
	}
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.cancel = cancel
	if res, raw := s.chosen(key(t)); res != nil {
		ev := Event{Library: t.Library, ID: t.ID, State: "ready", Result: res, Chosen: true}
		s.last = ev
		s.mu.Unlock()
		s.publish(ev)
		s.work.Go(func() {
			defer cancel()
			if !raw {
				s.completeChoice(ctx, *t, res.Source)
			}
			s.prefetch()
		})
		return
	}
	if w := s.warmedLocked(key(t)); w != nil {
		ev := Event{Library: t.Library, ID: t.ID, State: "ready", Result: w.res}
		s.last = ev
		dir := w.dir
		w.dir = ""
		s.mu.Unlock()
		cancel()
		s.publish(ev)
		s.adopt(dir)
		s.prefetch()
		return
	}
	if m, ok := s.matchedFor(*t); ok && (!own || t != ahead) {
		ev := Event{Library: t.Library, ID: t.ID, State: "ready", Result: m.Result}
		s.last = ev
		s.mu.Unlock()
		s.publish(ev)
		s.noteDecision(m.decision(key(t)))
		s.work.Go(func() {
			defer cancel()
			// the sources may have better by now, but only the audio can tell
			if s.recording(ctx, *t) != nil {
				s.repick(ctx, *t)
			}
			s.prefetch()
		})
		return
	}
	ev := Event{Library: t.Library, ID: t.ID, State: "loading"}
	if !quiet {
		s.last = ev
	}
	s.beginLocked(key(t))
	era := s.era
	s.mu.Unlock()
	if !quiet {
		s.publish(ev)
	}

	s.work.Go(func() {
		defer cancel()
		res, err := s.Lookup(ctx, *t)
		if err != nil {
			s.endPick(key(t))
			if ctx.Err() != nil {
				return
			}
			log.Infof("lyrics for %q: %v", t.Title, err)
			s.show(ctx, t, Event{Library: t.Library, ID: t.ID, State: "error", Error: err.Error()})
			return
		}
		s.show(ctx, t, Event{Library: t.Library, ID: t.ID, State: "ready", Result: res})
		// Shown first so the view isn't held up; the slower sources may still improve it.
		s.settle(ctx, s.client, *t, func(best *duxlyrics.Result) {
			s.remember(warmed{key: key(t), res: best, era: era})
			s.reshowAs(*t, best)
		})
		s.prefetch()
	})
}

// publish sends ev with the track's timing nudge applied. Results are kept
// without it, so a nudge never compounds and the caches stay valid.
func (s *Service) publish(ev Event) {
	if ev.Result != nil && ev.ID != "" {
		if ev.Offset = s.offset(ev.Library+":"+ev.ID, ev); ev.Offset != 0 {
			ev.Result = moved(ev.Result, timing{Shift: ev.Offset})
		}
	}
	if ev.Result != nil {
		ev.Latin = readings(ev.Result)
	}
	s.cfg.Publish(Topic, ev)
}

func readings(r *duxlyrics.Result) []string {
	lines := strings.Split(strings.TrimSpace(r.Plain), "\n")
	if len(r.Synced) > 0 {
		lines = make([]string, len(r.Synced))
		for i, l := range r.Synced {
			lines[i] = l.Text
		}
	}
	return latin.Lines(lines)
}

// show publishes ev unless the view moved on from t.
func (s *Service) show(ctx context.Context, t *source.Track, ev Event) {
	s.mu.Lock()
	if s.shown != key(t) || ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.last = ev
	s.mu.Unlock()
	s.publish(ev)
}

// retimed says b shows other lyrics than a, or the same at another time.
func retimed(a, b *duxlyrics.Result) bool {
	const slack = 0.05 // seconds nobody sees
	apart := func(a, b duxlyrics.Line) bool { return math.Abs(float64(a.Start-b.Start)) > slack }
	if a.Source != b.Source || len(a.Synced) != len(b.Synced) || tier(answer{res: a}) != tier(answer{res: b}) {
		return true
	}
	last := len(a.Synced) - 1
	return last >= 0 && (apart(a.Synced[0], b.Synced[0]) || apart(a.Synced[last], b.Synced[last]))
}

// NextChanged is called with the track that plays after the current one.
func (s *Service) NextChanged(t *source.Track) {
	s.mu.Lock()
	if key(t) == key(s.next) {
		s.mu.Unlock()
		return
	}
	s.next = t
	s.mu.Unlock()
	s.prefetch()
}

// prefetch finds the next track's lyrics ahead of a skip, only while someone
// watches lyrics.
func (s *Service) prefetch() {
	if !s.cfg.HasSubscriber(Topic) || !s.enabled() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.next
	k := key(t)
	if t == nil || k == key(s.track) || k == s.warming || s.warmedLocked(k) != nil || s.isChosen(k) {
		return
	}
	if s.warmCancel != nil {
		s.warmCancel()
	}
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.warming, s.warmCancel = k, cancel
	era := s.era
	s.work.Go(func() {
		defer cancel()
		if m, ok := s.matchedFor(*t); ok && !s.superseded(ctx, *t) {
			s.noteDecision(m.decision(k))
			s.remember(warmed{key: k, res: m.Result, era: era})
		} else {
			dir := filepath.Join(s.aheadDir(), hashed(k))
			found := false
			s.mu.Lock()
			s.beginLocked(k)
			s.mu.Unlock()
			s.settle(ctx, s.newClient(dir), *t, func(best *duxlyrics.Result) {
				found = true
				s.remember(warmed{key: k, res: best, dir: dir, era: era})
			})
			if !found {
				discard(dir)
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.warming == k {
			s.warming = ""
		}
	})
}

// beginLocked says k's lyrics are being picked, until settle or endPick ends it.
func (s *Service) beginLocked(k string) {
	if s.picking == nil {
		s.picking, s.arrived = map[string]int{}, map[string]bool{}
	}
	s.picking[k]++
}

func (s *Service) endPick(k string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endLocked(k)
}

func (s *Service) endLocked(k string) {
	if s.picking[k]--; s.picking[k] <= 0 {
		delete(s.picking, k)
		delete(s.arrived, k)
	}
}

// pickRun is one running pick of a track's lyrics.
type pickRun struct {
	key    string
	cancel context.CancelFunc
}

// cancellable is ctx for a pick of k's lyrics, which also ends once another
// track plays and k isn't next. done ends it.
func (s *Service) cancellable(ctx context.Context, k string) (_ context.Context, done func()) {
	ctx, cancel := context.WithCancel(ctx)
	run := &pickRun{k, cancel}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running = map[*pickRun]bool{}
	}
	s.running[run] = true
	return ctx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.running, run)
	}
}

// settle picks t's lyrics and hands them to use, unless nothing was found or
// ctx ended, and ends the pick the caller began. Audio that arrives before use
// is done is heard by another pick, so that is never missed and the pick
// without it isn't shown first.
func (s *Service) settle(ctx context.Context, client *duxlyrics.Client, t source.Track, use func(*duxlyrics.Result)) {
	k := key(&t)
	ctx, done := s.cancellable(ctx, k)
	defer done()
	// again says another pick would hear more, else ends this one if last.
	again := func(d decision, last bool) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.arrived[k] && !d.measurable && ctx.Err() == nil {
			delete(s.arrived, k)
			return true
		}
		if last {
			s.endLocked(k)
		}
		return false
	}
	for {
		best, d := s.weigh(ctx, client, t)
		if again(d, false) {
			continue
		}
		if best != nil && ctx.Err() == nil {
			use(best)
		}
		if !again(d, true) {
			return
		}
	}
}

// Buffered follows a track's audio arriving on this device, for the next track
// or the playing one. Its lyrics are often picked by then, without hearing it.
func (s *Service) Buffered(ctx context.Context, t source.Track) {
	if s.enabled() && s.fitting() && !s.isChosen(key(&t)) {
		s.repick(ctx, t)
	}
}

// repick picks the playing or a prefetched track's lyrics again once its audio
// is here, unless they were picked by it or are being picked right now.
func (s *Service) repick(ctx context.Context, t source.Track) {
	k := key(&t)
	if d, ok := s.lastDecision(k); ok && d.measurable {
		return
	}
	s.mu.Lock()
	if s.picking[k] > 0 {
		s.arrived[k] = true
		s.mu.Unlock()
		return
	}
	w := s.warmedLocked(k)
	client := s.client
	if w != nil && w.dir != "" {
		client = s.newClient(w.dir)
	}
	if w == nil && s.shown != k {
		s.mu.Unlock()
		return
	}
	s.beginLocked(k)
	era := s.era
	s.mu.Unlock()
	s.settle(ctx, client, t, func(best *duxlyrics.Result) {
		s.mu.Lock()
		w := s.warmedLocked(k)
		if w != nil {
			w.res = best
		}
		s.mu.Unlock()
		if w == nil {
			s.remember(warmed{key: k, res: best, era: era})
		}
		s.reshowAs(t, best)
	})
}

// reshowAs shows best for t if t is on screen with other lyrics or timing,
// but never over what the user chose.
func (s *Service) reshowAs(t source.Track, best *duxlyrics.Result) {
	k := key(&t)
	chosen := s.isChosen(k)
	s.mu.Lock()
	if chosen || s.shown != k || s.last.Chosen || s.last.Result != nil && !retimed(s.last.Result, best) {
		s.mu.Unlock()
		return
	}
	ev := Event{Library: t.Library, ID: t.ID, State: "ready", Result: best}
	s.last = ev
	s.mu.Unlock()
	s.publish(ev)
}

func (s *Service) warmedLocked(k string) *warmed {
	for i := range s.warm {
		if s.warm[i].key == k {
			return &s.warm[i]
		}
	}
	return nil
}

func (s *Service) remember(w warmed) {
	s.mu.Lock()
	if w.era != s.era {
		s.mu.Unlock()
		discard(w.dir)
		return
	}
	var dropped []string
	s.warm = slices.DeleteFunc(s.warm, func(old warmed) bool {
		if old.key != w.key {
			return false
		}
		if old.dir != w.dir {
			dropped = append(dropped, old.dir)
		}
		return true
	})
	s.warm = append(s.warm, w)
	if len(s.warm) > maxWarmed {
		dropped = append(dropped, s.warm[0].dir)
		s.warm = slices.Delete(s.warm, 0, 1)
	}
	s.mu.Unlock()
	for _, dir := range dropped {
		discard(dir)
	}
}

func discard(dir string) {
	if dir == "" {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Warnf("lyrics: %v", err)
	}
}

// adopt moves a prefetched track's cache entries into the real cache: it was played.
func (s *Service) adopt(dir string) {
	if dir == "" {
		return
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		to := filepath.Join(s.cacheDir(), rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		return os.Rename(path, to)
	})
	if err != nil {
		log.Warnf("lyrics: keeping prefetched lyrics: %v", err)
	}
	discard(dir)
}

// forget drops what was found under the old settings.
func (s *Service) forget() {
	s.mu.Lock()
	if s.warmCancel != nil {
		s.warmCancel()
	}
	old := s.warm
	s.warm, s.warming, s.decided = nil, "", nil
	s.era++
	s.mu.Unlock()
	for _, w := range old {
		discard(w.dir)
	}
}

// SettingsChanged follows the lyrics setting.
func (s *Service) SettingsChanged() {
	on, fitting, online := s.enabled(), s.fitting(), s.mayAsk()
	s.mu.Lock()
	switched := s.wasOn != on
	changed := switched || s.wasFitting != fitting || s.wasOnline != online
	s.wasOn, s.wasFitting, s.wasOnline = on, fitting, online
	s.mu.Unlock()
	if switched {
		s.refreshKept()
	}
	if !changed {
		return
	}
	s.forget()
	if s.cfg.HasSubscriber(Topic) {
		s.refresh()
	}
}

// The timing nudge: maxNudge bounds it and nudgeStep is what it rounds to, in seconds.
const (
	maxNudge  = 20.0
	nudgeStep = 0.5
)

func (s *Service) offsetPath(k string) string {
	return filepath.Join(s.cfg.DataDir, "lyrics-offset", hashed(k)+".json")
}

// storedOffset is a track's timing nudge and the lyrics it was tuned against,
// told apart by source, timing tier and whether they were chosen by hand, as
// Automatic may have moved the same lyrics. An older file doesn't say.
type storedOffset struct {
	Offset float64 `json:"offset"`
	Source string  `json:"source"`
	Tier   int     `json:"tier"`
	Chosen *bool   `json:"chosen,omitempty"`
}

func offsetFor(v float64, ev Event) storedOffset {
	return storedOffset{Offset: v, Source: string(ev.Result.Source), Tier: tier(answer{res: ev.Result}), Chosen: &ev.Chosen}
}

func (o storedOffset) holdsFor(ev Event) bool {
	now := offsetFor(o.Offset, ev)
	return o.Source == now.Source && o.Tier == now.Tier && (o.Chosen == nil || *o.Chosen == ev.Chosen)
}

// offset is the timing nudge the user gave a track for what ev shows, within maxNudge;
// 0 without one, when the file is bad or when it was set for other lyrics.
func (s *Service) offset(k string, ev Event) float64 {
	s.offsetMu.Lock()
	defer s.offsetMu.Unlock()
	return s.offsetLocked(k, ev)
}

func (s *Service) offsetLocked(k string, ev Event) float64 {
	path := s.offsetPath(k)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	if err != nil {
		log.Warnf("lyrics: %v", err)
		return 0
	}
	var o storedOffset
	if err := json.Unmarshal(data, &o.Offset); err == nil {
		// An older file holds a bare number: it belongs to what is shown now.
		o = offsetFor(o.Offset, ev)
		if err := writeOffset(path, o); err != nil {
			log.Warnf("lyrics: %v", err)
		}
	} else if err := json.Unmarshal(data, &o); err != nil {
		log.Warnf("lyrics: %s is unreadable, ignoring it", path)
		return 0
	}
	if !o.holdsFor(ev) {
		return 0
	}
	return max(-maxNudge, min(maxNudge, o.Offset))
}

func writeOffset(path string, o storedOffset) error {
	data, err := json.Marshal(o)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = atomicfile.WriteFile(path, data, 0o600)
	}
	return err
}

// SetOffset sets the playing track's lyrics timing to seconds, later when
// positive, or moves it by seconds when relative, and returns the new offset.
// The offset holds for the lyrics shown now and is ignored once others show.
func (s *Service) SetOffset(seconds float64, relative bool) (float64, error) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0, errors.New("the offset must be a number of seconds")
	}
	if !s.enabled() {
		return 0, errOff
	}
	s.mu.Lock()
	k := key(s.track)
	last := s.last
	s.mu.Unlock()
	if k == "" {
		return 0, errors.New("nothing is playing")
	}
	if last.Library+":"+last.ID != k || last.Result == nil {
		return 0, errors.New("no lyrics are shown")
	}
	s.offsetMu.Lock()
	v, err := s.storeOffset(k, last, seconds, relative)
	s.offsetMu.Unlock()
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	last = s.last
	s.mu.Unlock()
	if last.Library+":"+last.ID == k && s.cfg.HasSubscriber(Topic) {
		s.publish(last)
	}
	return v, nil
}

func (s *Service) storeOffset(k string, ev Event, v float64, relative bool) (float64, error) {
	path := s.offsetPath(k)
	if relative {
		v += s.offsetLocked(k, ev)
	}
	v = max(-maxNudge, min(maxNudge, math.Round(v/nudgeStep)*nudgeStep))
	if v == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
		return 0, nil
	}
	return v, writeOffset(path, offsetFor(v, ev))
}

func (s *Service) reshow(k string) {
	s.mu.Lock()
	s.warm = slices.DeleteFunc(s.warm, func(w warmed) bool { return w.key == k })
	current := key(s.track) == k
	s.mu.Unlock()
	if current && s.cfg.HasSubscriber(Topic) {
		s.refresh()
	}
}

// Get looks up the lyrics of any track.
func (s *Service) Get(ctx context.Context, ref source.Ref) (*duxlyrics.Result, error) {
	t, err := s.trackOf(ctx, ref)
	if err != nil {
		return nil, err
	}
	if m, ok := s.matchedFor(t); ok && !s.superseded(ctx, t) {
		return m.Result, nil
	}
	return s.Lookup(ctx, t)
}

var errOff = errors.New("lyrics are turned off")

func (s *Service) trackOf(ctx context.Context, ref source.Ref) (source.Track, error) {
	if !s.enabled() {
		return source.Track{}, errOff
	}
	tracks, err := s.cfg.Libraries.Tracks(ctx, []source.Ref{ref})
	if err != nil {
		return source.Track{}, err
	}
	if len(tracks) == 0 {
		return source.Track{}, source.ErrNotFound
	}
	return tracks[0], nil
}

// syncGrace is how long a synced server result waits for a provider that
// might have word sync, as dux-go waits within one lookup.
const syncGrace = 2 * time.Second

// Lookup asks sidecars, the cache, the track's server and the providers.
// The server is asked apart from the providers: within one dux-go lookup
// its plain text won once the others took longer than dux-go's sync grace,
// so slower synced lyrics never showed.
func (s *Service) Lookup(ctx context.Context, t source.Track) (*duxlyrics.Result, error) {
	ctx = s.endsWithService(ctx)
	order := s.order()
	req, serverID := s.request(ctx, t, order)
	if res := s.fileLyrics(ctx, t, req.FileURL); res != nil {
		return res, nil
	}
	ask := func(look func() (*duxlyrics.Result, error)) chan answer {
		out := make(chan answer, 1)
		ran := s.work.Go(func() {
			res, err := look()
			out <- answer{res, err}
		})
		if !ran {
			out <- answer{err: context.Canceled}
		}
		return out
	}
	var server chan answer
	if serverID != "" {
		sreq := req
		sreq.Providers = []duxlyrics.Provider{serverID}
		sreq.CacheOnly = false
		server = ask(func() (*duxlyrics.Result, error) { return s.client.Lookup(ctx, sreq) })
	}
	providers := ask(func() (*duxlyrics.Result, error) {
		res, loose, err := find(ctx, s.client, req, t.Album, false)
		return firstShown(res, loose, req.Duration, s.recording(ctx, t) != nil), err
	})
	if server == nil {
		a := <-providers
		return a.res, a.err
	}
	srv := <-server
	if srv.err == nil && srv.res.Found {
		srv.res.Source = ServerSource
	}
	var prov answer
	switch tier(srv) {
	case 2:
		return srv.res, nil
	case 1:
		select {
		case prov = <-providers:
		case <-time.After(syncGrace):
			return srv.res, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	default:
		prov = <-providers
	}
	return pick(order, srv, prov)
}

// firstShown is what the first show takes of find's answers.
func firstShown(res, loose *duxlyrics.Result, length time.Duration, measurable bool) *duxlyrics.Result {
	if loose == nil {
		return res
	}
	if as := looseShown(loose, length, measurable); tier(answer{res: as}) > tier(answer{res: res}) {
		return as
	}
	return res
}

// request is the lookup for t, and the provider id of its server's lyrics
// when it has them and they are on.
func (s *Service) request(ctx context.Context, t source.Track, order []duxlyrics.Provider) (duxlyrics.Request, duxlyrics.Provider) {
	// The album is left out (attempts adds it for albumProvider): tags often
	// name a single or a compilation, and providers then return a different
	// cut's lyrics or none.
	req := duxlyrics.Request{
		Title: t.Title, Artist: t.Artist,
		Duration:  time.Duration(t.Duration * float64(time.Second)),
		Providers: slices.DeleteFunc(slices.Clone(order), func(p duxlyrics.Provider) bool { return p == ServerSource }),
		CacheOnly: !Online(),
	}
	src, err := s.cfg.Libraries.Get(t.Library)
	if err != nil {
		return req, ""
	}
	if _, remote := src.(source.Pinger); !remote {
		// Only local sources: a server's stream URL carries its token.
		if path, err := src.StreamURL(ctx, t.ID); err == nil && filepath.IsAbs(path) {
			req.FileURL = (&url.URL{Scheme: "file", Path: path}).String()
		}
	}
	if _, ok := src.(source.ServerLyrics); ok && slices.Contains(order, ServerSource) {
		return req, duxlyrics.Provider(serverPrefix + t.Library + ":" + t.ID)
	}
	return req, ""
}

// Best asks every enabled source on its own, so a fast one can't cut a slow
// one off, and each answer lands in the cache. It waits for the slowest, so
// it runs beside what is on screen. Nil when no source could answer.
func (s *Service) Best(ctx context.Context, t source.Track) *duxlyrics.Result {
	return s.best(ctx, s.client, t)
}

func (s *Service) best(ctx context.Context, client *duxlyrics.Client, t source.Track) *duxlyrics.Result {
	res, _ := s.weigh(ctx, client, t)
	return res
}

// weigh is best with the decision it made, which it keeps so a later menu
// open, or a track that found nothing, asks no source again.
func (s *Service) weigh(ctx context.Context, client *duxlyrics.Client, t source.Track) (*duxlyrics.Result, decision) {
	rec := s.recording(ctx, t)
	results, loose := s.gather(ctx, client, t)
	d := decision{key: key(&t), measurable: rec != nil}
	if len(results)+len(loose) == 0 {
		return nil, d
	}
	o := decide(s.order(), results, loose, time.Duration(t.Duration*float64(time.Second)), rec)
	res := o.res
	d.choices, d.auto = choicesOf(results, loose), autoOf(o)
	if ctx.Err() == nil {
		res, d = s.settled(t, res, d)
		s.noteDecision(d)
	}
	return res, d
}

// trackFits measures t's answers against its local copy and keeps the fits.
type trackFits struct {
	ctx context.Context
	s   *Service
	t   source.Track
}

// recording is nil when fitting is off or there is no copy of the audio.
func (s *Service) recording(ctx context.Context, t source.Track) recording {
	if !s.fitting() || s.cfg.AudioFile == nil || s.cfg.Decode == nil {
		return nil
	}
	if _, ok := s.cfg.AudioFile(ctx, t.Ref()); !ok {
		return nil
	}
	return trackFits{ctx, s, t}
}

func (f trackFits) fit(answers []*duxlyrics.Result) []fitResult {
	if !slices.ContainsFunc(answers, func(r *duxlyrics.Result) bool { return len(startsOf(r)) >= minRelated }) {
		return nil
	}
	intro := 0.0
	if f.s.cfg.Intro != nil {
		intro = f.s.cfg.Intro(f.ctx, f.t)
	}
	name := fitName(f.t, answers, intro)
	var known []fitResult
	if f.s.readFit(name, &known) && len(known) == len(answers) {
		return known
	}
	f.s.mu.Lock()
	failed, tried := f.s.unheard[hashed(name)]
	f.s.mu.Unlock()
	if tried && time.Since(failed) < unheardAge {
		return nil
	}
	found, ok := f.s.listenTo(f.ctx, f.t)
	if !ok {
		if f.ctx.Err() == nil {
			f.s.mu.Lock()
			if f.s.unheard == nil {
				f.s.unheard = map[string]time.Time{}
			}
			f.s.unheard[hashed(name)] = time.Now()
			f.s.mu.Unlock()
		}
		return nil
	}
	fits := fitTogether(f.ctx, answers, found, intro)
	if fits == nil {
		return nil
	}
	for i, r := range answers {
		log.Debugf("lyrics: %q from %s fits the audio at %+.2f s, stretched %+.1f %%, margin %.2f",
			f.t.Title, r.Source, fits[i].offAt(middleOf(r)), 100*fits[i].Stretch, fits[i].Margin)
	}
	f.s.writeFit(name, fits)
	return fits
}

// unheardAge is how long audio that couldn't be read isn't tried again.
const unheardAge = 24 * time.Hour

// fitVersion changes with every change to how a fit is measured, so fits
// stored by an older version are measured again instead of read.
const fitVersion = 9

// fitName names the fits of a track's answers in the cache. Every start is
// part of it, as a source that changes its timing can move the others' fits,
// and so is the intro, which can become known after a first measurement.
func fitName(t source.Track, answers []*duxlyrics.Result, intro float64) string {
	name := fmt.Sprintf("v%d/%s", fitVersion, key(&t))
	if intro > 0 {
		name += fmt.Sprintf("/intro:%.2f", intro)
	}
	for _, r := range answers {
		name += fmt.Sprintf("/%s:%.2f", r.Source, startsOf(r))
	}
	return name
}

func (s *Service) fitPath(name string) string {
	return filepath.Join(s.cfg.CacheDir, "lyrics-fit", hashed(name)+".json")
}

func (s *Service) writeFit(name string, kept any) {
	path := s.fitPath(name)
	data, err := json.Marshal(kept)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = atomicfile.WriteFile(path, data, 0o600)
	}
	if err != nil {
		log.Warnf("lyrics: %v", err)
	}
}

// listenTo decodes the track's local copy, when there is one.
func (s *Service) listenTo(ctx context.Context, t source.Track) (heard, bool) {
	file, ok := s.cfg.AudioFile(ctx, t.Ref())
	if !ok {
		return heard{}, false
	}
	var found heard
	err := s.cfg.Decode(ctx, file, func(in io.Reader) error {
		var err error
		found, err = listen(in)
		return err
	})
	if err != nil {
		log.Debugf("lyrics: fitting %q to its audio: %v", t.Title, err)
		return heard{}, false
	}
	return found, true
}

// cacheEntry is where dux-go's cache keeps a provider's answer to req, under
// its cache folder. It doesn't say which files a lookup used, so this follows
// its naming, and TestCacheEntriesAreNamedAsDuxGoNamesThem holds it to that.
func cacheEntry(provider duxlyrics.Provider, req duxlyrics.Request) string {
	fold := func(v string) string { return strings.Join(strings.Fields(strings.ToLower(v)), " ") }
	seconds := max(0, int(req.Duration.Round(time.Second)/time.Second))
	name := hashed(fmt.Sprintf("lyrics/v7\n%s\n%s\n%s\n%d", fold(req.Artist), fold(req.Title), fold(req.Album), seconds))
	if provider != duxlyrics.LRCLIB {
		name = hashed(string(provider) + "\n" + name)
	}
	return filepath.Join(name[:2], name+".json")
}

// keep links the track's cache entries into its folder in keptDir, so
// refreshKept can protect them from the 90-day prune of the lyrics cache.
func (s *Service) keep(ctx context.Context, t source.Track) {
	if !s.enabled() {
		return
	}
	ref := t.Ref()
	dir := filepath.Join(s.keptDir(), hashed(ref.Library+":"+ref.ID))
	req, serverID := s.request(ctx, t, s.order())
	ids := slices.Clone(req.Providers)
	if serverID != "" {
		ids = append(ids, serverID)
	}
	for _, id := range ids {
		for _, r := range attempts(req, t.Album) {
			rel := cacheEntry(id, r)
			path := filepath.Join(s.cacheDir(), rel)
			if _, err := os.Stat(path); err != nil {
				continue
			}
			to := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err == nil {
				_ = os.Remove(to)
				_ = os.Link(path, to)
			}
		}
	}
	if _, err := os.Stat(dir); err == nil {
		data, _ := json.Marshal(ref)
		_ = os.WriteFile(filepath.Join(dir, keptRef), data, 0o600)
	}
}

// keptRef names the file in a kept folder that says which track it belongs to.
const keptRef = "track"

// refreshKept touches the cache entry of every kept track (restoring it from
// keptDir when missing) so the prune, which goes by modification time, spares it.
// Folders of tracks no longer on this device, and all of them while lyrics
// are off, are removed.
func (s *Service) refreshKept() {
	now := time.Now()
	folders, _ := os.ReadDir(s.keptDir())
	for _, f := range folders {
		dir := filepath.Join(s.keptDir(), f.Name())
		var ref source.Ref
		data, err := os.ReadFile(filepath.Join(dir, keptRef))
		if err == nil {
			err = json.Unmarshal(data, &ref)
		}
		if err != nil || !s.enabled() {
			_ = os.RemoveAll(dir)
			continue
		}
		if s.cfg.HasCopy != nil {
			if has, known := s.cfg.HasCopy(s.baseCtx, ref); known && !has {
				_ = os.RemoveAll(dir)
				continue
			}
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() == keptRef {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			to := filepath.Join(s.cacheDir(), rel)
			if _, err := os.Stat(to); err != nil {
				if os.MkdirAll(filepath.Dir(to), 0o755) == nil {
					_ = os.Link(path, to)
				}
			}
			_ = os.Chtimes(to, now, now)
			_ = os.Chtimes(path, now, now)
			return nil
		})
	}
}

// Stored follows a track kept on this device: its lyrics are fetched to keep,
// and the track on screen can now be fitted. Others are fitted when they play,
// so a large download doesn't decode every track.
func (s *Service) Stored(ctx context.Context, t source.Track) {
	// Last, when the lookups below have written their entries.
	defer s.keep(ctx, t)
	if !s.enabled() || s.isChosen(key(&t)) {
		return
	}
	s.mu.Lock()
	onScreen := s.shown == key(&t)
	s.mu.Unlock()
	if onScreen {
		s.repick(ctx, t)
	} else {
		s.gather(ctx, s.client, t)
	}
}

// gather asks every source on its own. Loose answers, found only without the
// track's length, come apart from the others.
func (s *Service) gather(ctx context.Context, client *duxlyrics.Client, t source.Track) (results, loose []*duxlyrics.Result) {
	ctx = s.endsWithService(ctx)
	order := s.order()
	req, serverID := s.request(ctx, t, order)
	ids := slices.Clone(req.Providers)
	if serverID != "" {
		ids = append(ids, serverID)
	}
	if len(req.Providers) == 0 && req.FileURL != "" {
		// each provider's lookup reads the lyrics file too; without one nothing would
		ids = append(ids, duxlyrics.Sidecar)
	}
	results = make([]*duxlyrics.Result, len(ids))
	loose = make([]*duxlyrics.Result, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			one := req
			one.Providers = []duxlyrics.Provider{id}
			if id == duxlyrics.Sidecar {
				one.Providers = []duxlyrics.Provider{}
			}
			if id == serverID {
				one.FileURL = ""
				one.CacheOnly = false
			}
			var res *duxlyrics.Result
			var err error
			if id == serverID || id == duxlyrics.Sidecar {
				res, err = client.Lookup(ctx, one)
			} else {
				res, loose[i], err = find(ctx, client, one, t.Album, true)
			}
			if err != nil {
				log.Debugf("lyrics for %q from %s: %v", t.Title, id, err)
				return
			}
			if id == serverID && res.Found {
				res.Source = ServerSource
			}
			results[i] = res
		}()
	}
	wg.Wait()
	if res := s.fileLyrics(ctx, t, req.FileURL); res != nil {
		results = append([]*duxlyrics.Result{res}, results...)
		loose = append([]*duxlyrics.Result{nil}, loose...)
	}
	isNil := func(r *duxlyrics.Result) bool { return r == nil }
	return slices.DeleteFunc(results, isNil), slices.DeleteFunc(loose, isNil)
}

// pick keeps the better synced of the server's and the providers' answers;
// between equals the one earlier in order wins.
func pick(order []duxlyrics.Provider, srv, prov answer) (*duxlyrics.Result, error) {
	ts, tp := tier(srv), tier(prov)
	switch {
	case ts > tp:
		return srv.res, nil
	case tp > ts:
		return prov.res, nil
	case ts >= 0 && slices.Index(order, ServerSource) < rank(order, prov.res.Source):
		return srv.res, nil
	case prov.err != nil && srv.err == nil:
		return srv.res, nil
	}
	return prov.res, prov.err
}

// resolve turns "server:<library>:<track>" into a Source asking that server;
// the track id rides in the provider id because a Fetcher only sees artist
// and title.
// Dux-go keeps a rate bucket per provider id, so each server track
// looked up leaks a small entry; an opaque-id Request field upstream fixes it.
func (s *Service) resolve(id duxlyrics.Provider) (duxlyrics.Source, bool) {
	rest, ok := strings.CutPrefix(string(id), serverPrefix)
	if !ok {
		return duxlyrics.Source{}, false
	}
	lib, track, ok := strings.Cut(rest, ":")
	if !ok {
		return duxlyrics.Source{}, false
	}
	src, err := s.cfg.Libraries.Get(lib)
	if err != nil {
		return duxlyrics.Source{}, false
	}
	sl, ok := src.(source.ServerLyrics)
	if !ok {
		return duxlyrics.Source{}, false
	}
	return duxlyrics.Source{
		Attribution: duxlyrics.Attribution{Name: src.Library().Name},
		Fetch: func(ctx context.Context, _ duxlyrics.Request) (*duxlyrics.Lyrics, error) {
			// Cancelled rather than left to the closed connection: the
			// server's client takes that one for a dead network.
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(s.baseCtx, cancel)()
			if s.baseCtx.Err() != nil {
				return nil, s.baseCtx.Err()
			}
			l, err := sl.Lyrics(ctx, track)
			if err == nil && l == nil {
				l = &duxlyrics.Lyrics{}
			}
			return l, err
		},
	}, true
}

// Online is a cheap guess: some interface is up with a routable address.
// Offline, lookups use the cache only instead of waiting out timeouts. A
// variable so tests don't depend on the machine's network.
var Online = func() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return true
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.IsGlobalUnicast() {
				return true
			}
		}
	}
	return false
}

var errUnknownProvider = errors.New("unknown lyrics provider")
