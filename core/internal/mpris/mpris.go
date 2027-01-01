// Package mpris shows the player on D-Bus as org.mpris.MediaPlayer2.dmusic,
// for media keys and the shell's media widget.
package mpris

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"net/url"
	"reflect"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"github.com/duxlabs-dev/dux-music/core/internal/busprop"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	BusName     = "org.mpris.MediaPlayer2.dmusic"
	path        = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	ifaceRoot   = "org.mpris.MediaPlayer2"
	ifacePlayer = "org.mpris.MediaPlayer2.Player"
	noTrack     = dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack")
	// The speed range the players take.
	minRate, maxRate = 0.5, 2.0
	// Clients are told with Seeked when the position they count is this many
	// seconds off: less than a word of lyrics, more than the players' jitter.
	slack = 0.3
	// A cast receiver reports rarely and roughly, and clients read the position
	// again themselves when the status changes.
	roughSlack = 1.5
	// The players report the position a few times a second and it is passed on
	// every second of the song, so one this many seconds old has stalled.
	maxLead = 2.0
	// cmdTimeout outlasts a play command's wait for its stream, so a slow server fails there with its own error.
	cmdTimeout = 35 * time.Second
)

// Player is what the MPRIS controls drive.
type Player interface {
	Resume(ctx context.Context) error
	Pause(ctx context.Context) error
	Toggle(ctx context.Context) error
	Stop(ctx context.Context) error
	Next(ctx context.Context) error
	Previous(ctx context.Context) error
	Seek(ctx context.Context, pos float64, relative bool) error
	SetVolume(ctx context.Context, v float64, relative bool) error
	SetShuffle(ctx context.Context, on bool) error
	SetRepeat(ctx context.Context, mode string) error
}

type Config struct {
	Player Player
	// Cover returns a local file for the track's art, or "".
	Cover func(ctx context.Context, t source.Track) (string, error)
	// SetRate changes the playback speed, which stays a saved setting.
	SetRate func(ctx context.Context, rate float64) error
	Raise   func()
	Quit    func()
}

type Server struct {
	conn  *dbus.Conn
	props *prop.Properties
	cfg   Config
	ctx   context.Context
	cmds  chan command

	mu      sync.Mutex
	setMu   sync.Mutex
	trackID dbus.ObjectPath
	track   *source.Track
	artURL  string
	length  float64
	// player is the position as the player last said it. client is the one
	// clients are taken to count on: reset by a new track, a new
	// PlaybackStatus and Seeked, which make them read or take a position.
	player, client clock
	casting        bool
	// rate is the speed the position moves on at.
	rate float64
}

// clock is a position in seconds at a time, and whether it moves on from there.
type clock struct {
	pos    float64
	at     time.Time
	moving bool
}

func (c clock) now(rate float64) float64 {
	if !c.moving {
		return c.pos
	}
	return c.pos + time.Since(c.at).Seconds()*rate
}

// Start exports the player on conn and claims the bus name. Player
// commands run on ctx.
func Start(ctx context.Context, conn *dbus.Conn, cfg Config) (*Server, error) {
	s := &Server{conn: conn, cfg: cfg, ctx: ctx, cmds: make(chan command, 64), trackID: noTrack, rate: 1}
	slowest, fastest := 1.0, 1.0
	if cfg.SetRate != nil {
		slowest, fastest = minRate, maxRate
	}
	ro := func(v any) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitTrue} }
	rw := func(v any, cb func(*prop.Change) *dbus.Error) *prop.Prop {
		return &prop.Prop{Value: v, Writable: true, Emit: prop.EmitTrue, Callback: cb}
	}
	props, err := prop.Export(conn, path, prop.Map{
		ifaceRoot: {
			"Identity":            ro("Dux Music"),
			"DesktopEntry":        ro("dev.duxlabs.music"),
			"CanQuit":             ro(cfg.Quit != nil),
			"CanRaise":            ro(cfg.Raise != nil),
			"HasTrackList":        ro(false),
			"SupportedUriSchemes": ro([]string{}),
			"SupportedMimeTypes":  ro([]string{}),
		},
		ifacePlayer: {
			"PlaybackStatus": ro("Stopped"),
			"LoopStatus":     rw("None", s.setLoop),
			"Shuffle":        rw(false, s.setShuffle),
			"Volume":         rw(1.0, s.setVolume),
			"Metadata":       ro(map[string]dbus.Variant{"mpris:trackid": dbus.MakeVariant(noTrack)}),
			// Worked out on each read, see properties. It changes too often to signal.
			"Position":      &prop.Prop{Value: int64(0), Emit: prop.EmitFalse},
			"Rate":          rw(1.0, s.setRate),
			"MinimumRate":   ro(slowest),
			"MaximumRate":   ro(fastest),
			"CanGoNext":     ro(false),
			"CanGoPrevious": ro(false),
			// playerctl skips players with CanPlay false when it looks for metadata.
			"CanPlay":    ro(false),
			"CanPause":   ro(false),
			"CanSeek":    ro(false),
			"CanControl": ro(true),
		},
	})
	if err != nil {
		return nil, err
	}
	s.props = props
	// In place of the export prop made, see properties.
	if err := conn.Export(properties{s}, path, "org.freedesktop.DBus.Properties"); err != nil {
		return nil, err
	}
	if err := conn.Export(rootMethods{s}, path, ifaceRoot); err != nil {
		return nil, err
	}
	// Go vet wants a method named Seek to be io.Seeker's.
	if err := conn.ExportWithMap(playerMethods{s}, map[string]string{"SeekBy": "Seek"}, path, ifacePlayer); err != nil {
		return nil, err
	}
	methods := introspect.Methods(playerMethods{})
	for i := range methods {
		if methods[i].Name == "SeekBy" {
			methods[i].Name = "Seek"
		}
	}
	node := &introspect.Node{Name: string(path), Interfaces: []introspect.Interface{
		introspect.IntrospectData, prop.IntrospectData,
		{Name: ifaceRoot, Methods: introspect.Methods(rootMethods{}), Properties: props.Introspection(ifaceRoot)},
		{Name: ifacePlayer, Methods: methods, Properties: props.Introspection(ifacePlayer),
			Signals: []introspect.Signal{{Name: "Seeked", Args: []introspect.Arg{{Name: "Position", Type: "x"}}}}},
	}}
	if err := conn.Export(introspect.NewIntrospectable(node), path, "org.freedesktop.DBus.Introspectable"); err != nil {
		return nil, err
	}
	reply, err := conn.RequestName(BusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return nil, err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return nil, errors.New("another process owns " + BusName)
	}
	go s.work()
	return s, nil
}

type command struct {
	name string
	f    func(ctx context.Context) error
}

// run queues a command for the player, off the D-Bus goroutine: property
// callbacks hold the property lock, and the player may be publishing a
// status that Update needs that lock for.
func (s *Server) run(name string, f func(ctx context.Context) error) {
	select {
	case s.cmds <- command{name, f}:
	default:
		log.Warnf("mpris %s dropped: too many commands are waiting", name)
	}
}

// work sends the commands in the order they came. The next one starts once
// the last has ended, or has taken effect and only waits for its stream.
func (s *Server) work() {
	for {
		var c command
		select {
		case c = <-s.cmds:
		case <-s.ctx.Done():
			return
		}
		applied, done := make(chan struct{}, 1), make(chan struct{})
		ctx, cancel := context.WithTimeout(s.ctx, cmdTimeout)
		ctx = player.WithApplied(ctx, func() {
			select {
			case applied <- struct{}{}:
			default:
			}
		})
		go func() {
			defer close(done)
			defer cancel()
			if err := c.f(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Warnf("mpris %s failed: %v", c.name, err)
			}
		}()
		select {
		case <-applied:
		case <-done:
		}
	}
}

// Update mirrors a player status.
func (s *Server) Update(st player.Status) {
	status := playbackStatus(st.State)
	id, newTrack, pos, seeked := s.take(st)

	s.set("PlaybackStatus", status)
	s.set("LoopStatus", loopStatus(st.Repeat))
	s.set("Shuffle", st.Shuffle)
	s.set("Volume", st.Volume/100)
	s.setFrom("Rate", func() any { return s.rate })
	s.setFrom("Metadata", s.metadata)
	// Next at the end of the queue continues it.
	s.set("CanGoNext", st.Length > 0)
	s.set("CanGoPrevious", st.Length > 0)
	s.set("CanPlay", st.Length > 0)
	s.set("CanPause", st.Length > 0)
	s.set("CanSeek", st.Track != nil && st.Duration > 0 && st.Seekable)
	if seeked {
		s.seeked(pos)
	}
	if newTrack && st.Track != nil && st.Track.CoverID != "" && s.cfg.Cover != nil {
		go s.fetchCover(id, *st.Track)
	}
}

// take records a status. seeked says clients have to be told pos.
func (s *Server) take(st player.Status) (id dbus.ObjectPath, newTrack bool, pos float64, seeked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = trackID(st.Track)
	newTrack = id != s.trackID
	if newTrack {
		s.trackID, s.artURL = id, ""
	}
	// The playing track changes too: a rating, edited tags.
	s.track = st.Track
	s.length = st.Duration
	s.casting = st.Casting
	playing := st.State == player.StatePlaying
	// A song that loads, waits or stalls says it is playing too, but its
	// position has no date. A receiver's never has one, and stays at 0 until it
	// starts.
	next := clock{pos: st.Position, at: dated(st.At), moving: playing && !st.Loading && (st.At != 0 || st.Casting && st.Position > 0)}
	// A status may repeat a receiver's last report long after it.
	if st.Casting && !newTrack && next.moving == s.player.moving && next.pos == s.player.pos {
		next.at = s.player.at
	}
	pos, seeked = s.moveTo(next, playing, newTrack, rateOf(st.Speed))
	return id, newTrack, pos, seeked
}

func playbackStatus(state player.State) string {
	switch state {
	case player.StatePlaying:
		return "Playing"
	case player.StatePaused:
		return "Paused"
	}
	return "Stopped"
}

// dated is when a position stamped with unix ms was true, now for 0.
func dated(ms int64) time.Time {
	now := time.Now()
	if ms == 0 {
		return now
	}
	// Taken off now, which keeps the monotonic clock.
	return now.Add(-max(now.Sub(time.UnixMilli(ms)), 0))
}

func loopStatus(repeat string) string {
	switch repeat {
	case player.RepeatOne:
		return "Track"
	case player.RepeatAll:
		return "Playlist"
	}
	return "None"
}

// rateOf is the rate for a status speed; a status from before speed was
// reported counts as 1.
func rateOf(speed float64) float64 {
	if speed <= 0 {
		return 1
	}
	return speed
}

// UpdatePosition takes the player's periodic position event.
func (s *Server) UpdatePosition(p player.Position) {
	if pos, seeked := s.takePosition(p); seeked {
		s.seeked(pos)
	}
}

func (s *Server) takePosition(p player.Position) (pos float64, seeked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	playing := s.client.moving
	next := clock{pos: p.Position, at: dated(p.At), moving: playing && p.Playing}
	return s.moveTo(next, playing, false, rateOf(p.Speed))
}

// moveTo records the player's position and says whether clients have to be
// told it. playing is whether PlaybackStatus is Playing. Callers hold mu.
func (s *Server) moveTo(next clock, playing, newTrack bool, rate float64) (pos float64, seeked bool) {
	counted := s.client.now(s.rate)
	// A position that stands still while clients count on, as when a song
	// loads, is told once it moves.
	news := next.moving || math.Abs(next.pos-s.player.pos) > slack
	statusChanged := playing != s.client.moving
	s.player, s.rate = next, rate
	pos = s.position()
	off := math.Abs(pos - counted)
	limit := slack
	if s.casting {
		limit = roughSlack
	}
	told := newTrack || statusChanged
	switch {
	case newTrack:
	case statusChanged:
		// Clients read the position again, so only a jump is announced.
		seeked = off > roughSlack
	case news && off > limit:
		told, seeked = true, true
	}
	// What clients weren't told, they count on from where they were.
	s.client = clock{pos: counted, at: time.Now(), moving: playing}
	if told {
		s.client.pos = pos
	}
	return pos, seeked
}

// position is where the song is at this moment. Callers hold mu.
func (s *Server) position() float64 {
	pos := s.player.now(s.rate)
	// A receiver reports at its own pace, so its position has no such bound.
	if !s.casting {
		pos = min(pos, s.player.pos+maxLead)
	}
	if s.length > 0 {
		pos = min(pos, max(s.length, s.player.pos))
	}
	return pos
}

func (s *Server) positionValue() dbus.Variant {
	s.mu.Lock()
	defer s.mu.Unlock()
	return dbus.MakeVariant(int64(s.position() * 1e6))
}

func (s *Server) seeked(pos float64) {
	// A bus that is gone hears no signals.
	if err := s.conn.Emit(path, ifacePlayer+".Seeked", int64(pos*1e6)); err != nil {
		log.Debugf("mpris seeked: %v", err)
	}
}

func (s *Server) fetchCover(id dbus.ObjectPath, t source.Track) {
	ctx, cancel := context.WithTimeout(s.ctx, cmdTimeout)
	defer cancel()
	file, err := s.cfg.Cover(ctx, t)
	if err != nil || file == "" {
		if err != nil {
			log.Debugf("mpris cover: %v", err)
		}
		return
	}
	s.mu.Lock()
	if s.trackID != id {
		s.mu.Unlock()
		return
	}
	s.artURL = (&url.URL{Scheme: "file", Path: file}).String()
	s.mu.Unlock()
	s.setFrom("Metadata", s.metadata)
}

// set changes a property only when it differs, so clients see few signals.
// Update and the cover fetch call it from different goroutines; setMu makes
// the compare and the write one step.
func (s *Server) set(name string, v any) {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	s.setLocked(name, v)
}

// setFrom sets a property to what value reads from the state under mu. The
// read and the write are one step, so a value read before a newer one is
// never written after it.
func (s *Server) setFrom(name string, value func() any) {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	s.mu.Lock()
	v := value()
	s.mu.Unlock()
	s.setLocked(name, v)
}

func (s *Server) setLocked(name string, v any) {
	if cur, err := s.props.Get(ifacePlayer, name); err == nil && reflect.DeepEqual(cur.Value(), v) {
		return
	}
	// prop writes a map into the one it holds, keeping keys that are gone.
	if next, ok := v.(map[string]dbus.Variant); ok {
		held := s.props.GetMust(ifacePlayer, name).(map[string]dbus.Variant)
		maps.DeleteFunc(held, func(k string, _ dbus.Variant) bool { _, keep := next[k]; return !keep })
	}
	busprop.Set(s.props, ifacePlayer, name, v)
}

// properties serves org.freedesktop.DBus.Properties with the Position of the
// moment of the read, and with copies of the maps: prop changes them in place,
// while a reply is encoded after its lock is gone.
type properties struct{ s *Server }

func (p properties) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	p.s.setMu.Lock()
	defer p.s.setMu.Unlock()
	v, err := p.s.props.Get(iface, name)
	if err != nil {
		return v, err
	}
	if iface == ifacePlayer && name == "Position" {
		return p.s.positionValue(), nil
	}
	return copied(v), nil
}

func (p properties) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	p.s.setMu.Lock()
	defer p.s.setMu.Unlock()
	all, err := p.s.props.GetAll(iface)
	for name, v := range all {
		all[name] = copied(v)
	}
	if iface == ifacePlayer {
		all["Position"] = p.s.positionValue()
	}
	return all, err
}

func (p properties) Set(iface, name string, v dbus.Variant) *dbus.Error {
	return p.s.props.Set(iface, name, v)
}

func copied(v dbus.Variant) dbus.Variant {
	if m, ok := v.Value().(map[string]dbus.Variant); ok {
		return dbus.MakeVariant(maps.Clone(m))
	}
	return v
}

// metadata is the current track's metadata. Callers hold mu.
func (s *Server) metadata() any { return metadata(s.trackID, s.track, s.length, s.artURL) }

func trackID(t *source.Track) dbus.ObjectPath {
	if t == nil {
		return noTrack
	}
	h := fnv.New64a()
	h.Write([]byte(t.Library + "\x00" + t.ID))
	return dbus.ObjectPath(fmt.Sprintf("/dev/duxlabs/music/track/%016x", h.Sum64()))
}

func metadata(id dbus.ObjectPath, t *source.Track, length float64, art string) map[string]dbus.Variant {
	md := map[string]dbus.Variant{"mpris:trackid": dbus.MakeVariant(id)}
	if t == nil {
		return md
	}
	add := func(k string, v any, ok bool) {
		if ok {
			md[k] = dbus.MakeVariant(v)
		}
	}
	add("xesam:title", t.Title, t.Title != "")
	add("xesam:artist", []string{t.Artist}, t.Artist != "")
	add("xesam:album", t.Album, t.Album != "")
	add("xesam:albumArtist", []string{t.AlbumArtist}, t.AlbumArtist != "")
	gs := source.Genres(t.Genre)
	add("xesam:genre", gs, len(gs) > 0)
	add("xesam:trackNumber", int32(t.TrackNo), t.TrackNo > 0)
	add("xesam:discNumber", int32(t.DiscNo), t.DiscNo > 0)
	add("xesam:userRating", float64(t.Rating)/5, t.Rating > 0)
	add("mpris:length", int64(length*1e6), length > 0)
	add("mpris:artUrl", art, art != "")
	return md
}

func (s *Server) setLoop(c *prop.Change) *dbus.Error {
	mode, ok := map[string]string{"None": player.RepeatOff, "Track": player.RepeatOne, "Playlist": player.RepeatAll}[c.Value.(string)]
	if !ok {
		return prop.ErrInvalidArg
	}
	s.run("loop", func(ctx context.Context) error { return s.cfg.Player.SetRepeat(ctx, mode) })
	return nil
}

func (s *Server) setShuffle(c *prop.Change) *dbus.Error {
	on := c.Value.(bool)
	s.run("shuffle", func(ctx context.Context) error { return s.cfg.Player.SetShuffle(ctx, on) })
	return nil
}

func (s *Server) setVolume(c *prop.Change) *dbus.Error {
	v := max(c.Value.(float64), 0) * 100
	s.run("volume", func(ctx context.Context) error { return s.cfg.Player.SetVolume(ctx, v, false) })
	return nil
}

// setRate clamps a client's rate to the speed range. A write is shown until
// the player's status brings the speed in effect, which the goroutine below
// also restores when the speed doesn't change.
func (s *Server) setRate(c *prop.Change) *dbus.Error {
	v := c.Value.(float64)
	if s.cfg.SetRate == nil {
		if v != 1 {
			return prop.ErrInvalidArg
		}
		return nil
	}
	s.run("rate", func(ctx context.Context) error {
		defer s.setFrom("Rate", func() any { return s.rate })
		// MPRIS: a rate of 0 pauses.
		if v == 0 {
			return s.cfg.Player.Pause(ctx)
		}
		return s.cfg.SetRate(ctx, min(max(v, minRate), maxRate))
	})
	return nil
}

type rootMethods struct{ s *Server }

func (m rootMethods) Raise() *dbus.Error {
	if m.s.cfg.Raise != nil {
		go m.s.cfg.Raise()
	}
	return nil
}

func (m rootMethods) Quit() *dbus.Error {
	if m.s.cfg.Quit != nil {
		go m.s.cfg.Quit()
	}
	return nil
}

type playerMethods struct{ s *Server }

func (m playerMethods) Play() *dbus.Error  { m.s.run("play", m.s.cfg.Player.Resume); return nil }
func (m playerMethods) Pause() *dbus.Error { m.s.run("pause", m.s.cfg.Player.Pause); return nil }
func (m playerMethods) PlayPause() *dbus.Error {
	m.s.run("playpause", m.s.cfg.Player.Toggle)
	return nil
}
func (m playerMethods) Stop() *dbus.Error { m.s.run("stop", m.s.cfg.Player.Stop); return nil }
func (m playerMethods) Next() *dbus.Error { m.s.run("next", m.s.cfg.Player.Next); return nil }
func (m playerMethods) Previous() *dbus.Error {
	m.s.run("previous", m.s.cfg.Player.Previous)
	return nil
}

// SeekBy is MPRIS's Seek: a relative seek in microseconds.
func (m playerMethods) SeekBy(offset int64) *dbus.Error {
	m.s.run("seek", func(ctx context.Context) error { return m.s.cfg.Player.Seek(ctx, float64(offset)/1e6, true) })
	return nil
}

// SetPosition ignores a stale track id or a position past the end, as the
// spec asks.
func (m playerMethods) SetPosition(id dbus.ObjectPath, us int64) *dbus.Error {
	m.s.mu.Lock()
	ok := id == m.s.trackID && id != noTrack && us >= 0 && float64(us)/1e6 <= m.s.length
	m.s.mu.Unlock()
	if ok {
		m.s.run("setposition", func(ctx context.Context) error { return m.s.cfg.Player.Seek(ctx, float64(us)/1e6, false) })
	}
	return nil
}

func (playerMethods) OpenUri(string) *dbus.Error {
	return dbus.MakeFailedError(errors.New("opening URIs is not supported"))
}
