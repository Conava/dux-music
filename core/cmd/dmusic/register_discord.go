package main

import (
	"cmp"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/discord"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/template"
)

const (
	// discordSeekDrift is how far playback may stray from the start and end times Discord shows before the card is
	// sent again.
	discordSeekDrift = 2 * time.Second
	coverLookupWait  = 20 * time.Second
	// A failed lookup is made again after coverRetryWait, doubling to
	// coverRetryMax. A lookup itself sits out a busy MusicBrainz.
	coverRetryWait = 5 * time.Second
	coverRetryMax  = 30 * time.Second
	// maxKnownCovers bounds the found covers remembered.
	maxKnownCovers = 500
	// topicDiscordCover says a cover was found that a preview may lack.
	topicDiscordCover = "discordCover"
)

// discordCover is a public cover URL for t, "" when there is none: from a host everybody's covers are on, else
// from its library's server if the settings say so, else looked up online once the artists feature started.
func discordCover(ctx context.Context, d *daemon, t source.Track, fromServer bool) (string, error) {
	// nil when the library is gone
	src, _ := d.Libraries.Get(t.Library)
	if url, done, err := coverFromSource(ctx, src, t, fromServer); done {
		return url, err
	}
	svc := artistService.Load()
	// MusicBrainz hears nothing before the question is answered
	if svc == nil || !d.Settings.Get().Allows(settings.DiscordCover) {
		return "", nil
	}
	// the card or its preview waits for this one
	return svc.CoverURL(source.WithPriority(ctx, source.PriorityForeground), albumArtist(t), t.Album)
}

// coverFromSource is the cover src itself has for the card; done is false when it is to be looked up online.
func coverFromSource(ctx context.Context, src source.Source, t source.Track, fromServer bool) (url string, done bool, err error) {
	if shared, ok := src.(source.SharedHostCover); ok {
		url, err = shared.PublicCoverURL(ctx, t)
		return url, fromServer || url != "" || err != nil, err
	}
	if !fromServer {
		return "", false, nil
	}
	if pc, ok := src.(source.PublicCover); ok {
		url, err = pc.PublicCoverURL(ctx, t)
	}
	return url, true, err
}

func albumArtist(t source.Track) string { return cmp.Or(t.AlbumArtist, t.Artist) }

// albumKey names what a found cover belongs to, "" for a track without an album.
func albumKey(t source.Track, fromServer bool) string {
	if fromServer {
		if t.AlbumID == "" {
			return ""
		}
		return "server\x00" + t.Library + "\x00" + t.AlbumID
	}
	if t.Album == "" {
		return ""
	}
	// a library's own host may have it, see coverFromSource
	return t.Library + "\x00" + strings.ToLower(albumArtist(t)+"\x00"+t.Album)
}

// presence mirrors the playing track to Discord while the setting is on.
type presence struct {
	mu     sync.Mutex
	client *discord.Client
	closed bool
	last   player.Status
	start  time.Time        // start time of the card Discord shows; zero when none
	length time.Duration    // the track's length on that card; zero when unknown
	text   discord.Activity // the templates, in the fields they fill
	cover  bool
	// fromServer takes covers from the track's library instead of the online lookup
	fromServer bool

	// present says whether a Discord is there to show a cover; nil means yes. It runs without mu.
	present func() bool
	// lookup finds a public cover URL; it runs without mu.
	lookup   func(ctx context.Context, t source.Track, fromServer bool) (string, error)
	image    string // cover URL for imageFor
	imageFor string // cover key the image belongs to; set once its lookup ended
	looking  string // cover key being looked up
	// unlook calls that lookup off.
	unlook context.CancelFunc
	// known are the covers found, by album key.
	known map[string]string
	// found tells the windows that a cover was found.
	found func()

	// libraryName reads a library's name; it runs without mu.
	libraryName func(id string) string
	library     string // name of the last status' library
	// nameID and name cache libraryName; only status() touches them, on the bus goroutine
	nameID, name string
}

// apply creates or closes the client to match the settings and resends the card when its templates changed.
func (p *presence) apply(s settings.Settings) {
	p.mu.Lock()
	var old *discord.Client
	text := discord.Activity{Details: s.DiscordDetails, State: s.DiscordState, LargeText: s.DiscordLargeText,
		Status: statusType(s.DiscordStatus)}
	changed := text != p.text || s.DiscordCover != p.cover || s.DiscordCoverServer != p.fromServer
	p.text, p.cover, p.fromServer = text, s.DiscordCover, s.DiscordCoverServer
	on := s.Allows(settings.Discord)
	switch {
	case on && p.client == nil && !p.closed:
		p.client = discord.New()
		p.show(p.last.Position, trackLength(p.last))
	case !on && p.client != nil:
		old, p.client, p.start = p.client, nil, time.Time{}
		p.dropLookup()
	case changed && !p.start.IsZero():
		p.send()
	}
	p.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (p *presence) status(st player.Status) {
	if st.Track != nil && st.Track.Library != p.nameID && p.libraryName != nil {
		p.nameID, p.name = st.Track.Library, p.libraryName(st.Track.Library)
	}
	p.mu.Lock()
	prev := p.last
	p.last, p.library = st, p.name
	if playing(prev) != playing(st) || playing(st) && (!sameTrack(prev, st) || st.Duration > 0 && drifted(trackLength(st), p.length)) {
		p.show(st.Position, trackLength(st))
	}
	p.mu.Unlock()
}

func statusType(s string) discord.StatusType {
	switch s {
	case "details":
		return discord.StatusDetails
	case "state":
		return discord.StatusState
	}
	return discord.StatusName
}

// trackLength is the playing track's length; the player's figure is the more precise once the file is open.
func trackLength(st player.Status) time.Duration {
	secs := st.Duration
	if secs <= 0 && st.Track != nil {
		secs = st.Track.Duration
	}
	return max(0, time.Duration(secs*float64(time.Second)))
}

func drifted(a, b time.Duration) bool { return a-b >= discordSeekDrift || b-a >= discordSeekDrift }

func playing(st player.Status) bool { return st.State == player.StatePlaying && st.Track != nil }

func sameTrack(a, b player.Status) bool {
	return a.Track != nil && b.Track != nil && a.Track.Library == b.Track.Library && a.Track.ID == b.Track.ID
}

func trackKey(st player.Status) string {
	if st.Track == nil {
		return ""
	}
	return st.Track.Library + "\x00" + st.Track.ID
}

// coverKey names the cover the card wants: the playing track's, from where the settings say. Callers hold mu.
func (p *presence) coverKey() string {
	if p.fromServer {
		return trackKey(p.last) + "\x00server"
	}
	return trackKey(p.last)
}

// position resends the card when a seek moved the implied start time or the track's length became known.
func (p *presence) position(pos player.Position) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == nil || !pos.Playing || pos.Speed != 1 || p.start.IsZero() {
		return
	}
	start := time.UnixMilli(pos.At).Add(-time.Duration(pos.Position * float64(time.Second)))
	length := p.length
	if pos.Duration > 0 {
		length = time.Duration(pos.Duration * float64(time.Second))
	}
	if !drifted(start.Sub(p.start), 0) && !drifted(length, p.length) {
		return
	}
	p.show(pos.Position, length)
}

// show sends or clears the card for the last status. Callers hold mu.
func (p *presence) show(position float64, length time.Duration) {
	if p.client == nil {
		return
	}
	if !playing(p.last) {
		p.client.Clear()
		p.start = time.Time{}
		p.dropLookup()
		return
	}
	p.start = time.Now().Add(-time.Duration(position * float64(time.Second)))
	p.length = length
	p.send()
}

// send sends the card with the current start time and starts a cover lookup the card lacks. Callers hold mu.
func (p *presence) send() {
	t := p.last.Track
	var end time.Time
	if p.length > 0 {
		end = p.start.Add(p.length)
	}
	fields := template.TrackFields(*t)
	if p.library != "" {
		fields["library"] = p.library
	}
	key := p.coverKey()
	if p.looking != key {
		p.dropLookup()
	}
	if url := p.known[albumKey(*t, p.fromServer)]; url != "" && (p.imageFor != key || p.image == "") {
		p.image, p.imageFor = url, key
	}
	p.client.Set(discord.Activity{
		Details:   template.Format(p.text.Details, fields),
		State:     template.Format(p.text.State, fields),
		LargeText: template.Format(p.text.LargeText, fields),
		Image:     p.shownImage(),
		Start:     p.start,
		End:       end,
		Status:    p.text.Status,
	})
	if !p.cover || p.lookup == nil || p.imageFor == key || p.looking == key {
		return
	}
	p.looking = key
	ctx, cancel := context.WithCancel(context.Background())
	p.unlook = cancel
	go p.findCover(ctx, key, *t, p.fromServer)
}

// dropLookup calls off the cover lookup under way, whose song no longer plays. Callers hold mu.
func (p *presence) dropLookup() {
	if p.unlook != nil {
		p.unlook()
		p.unlook = nil
	}
	p.looking = ""
}

// findCover looks the cover up, again after a failure (MusicBrainz is often busy) for as long as the track plays.
func (p *presence) findCover(wanted context.Context, key string, t source.Track, fromServer bool) {
	// no Discord, nobody to show a cover to: the next card asks again
	if p.present != nil && !p.present() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.looking == key {
			p.looking = ""
		}
		return
	}
	var url string
	for pause, logged := coverRetryWait, false; ; pause = min(2*pause, coverRetryMax) {
		var err error
		ctx, cancel := context.WithTimeout(wanted, coverLookupWait)
		url, err = p.lookup(ctx, t, fromServer)
		cancel()
		// Called off: looking may name a newer lookup by now.
		if wanted.Err() != nil {
			if err == nil {
				p.remember(t, fromServer, url)
			}
			return
		}
		if err == nil {
			break
		}
		if !logged {
			logged = true
			log.Infof("discord presence: cover lookup: %v", err)
		}
		select {
		case <-wanted.Done():
			return
		case <-time.After(pause):
		}
		if !p.stillLooking(key) {
			return
		}
	}
	p.remember(t, fromServer, url)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.looking == key {
		p.looking = ""
	}
	// remember may have put it on the card already
	if p.coverKey() != key || p.imageFor == key {
		return
	}
	p.image, p.imageFor = url, key
	if p.client != nil && !p.start.IsZero() {
		p.send()
	}
}

// remember keeps a found cover for the rest of its album, shows it on a card that lacks it and tells the windows.
func (p *presence) remember(t source.Track, fromServer bool, url string) {
	album := albumKey(t, fromServer)
	if url == "" || album == "" {
		return
	}
	p.mu.Lock()
	if p.known[album] == url {
		p.mu.Unlock()
		return
	}
	if p.known == nil || len(p.known) >= maxKnownCovers {
		p.known = map[string]string{}
	}
	p.known[album] = url
	if p.client != nil && !p.start.IsZero() && p.shownImage() == "" && albumKey(*p.last.Track, p.fromServer) == album {
		p.send()
	}
	p.mu.Unlock()
	if p.found != nil {
		p.found()
	}
}

// stillLooking reports whether the card still lacks the cover of key. If not, the next send may start a new lookup.
func (p *presence) stillLooking(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.looking != key {
		return false
	}
	if p.client != nil && p.cover && playing(p.last) && p.coverKey() == key {
		return true
	}
	p.looking = ""
	return false
}

// shownImage is the cover the card shows, "" for the logo. Callers hold mu.
func (p *presence) shownImage() string {
	if !p.cover || p.imageFor != p.coverKey() {
		return ""
	}
	return p.image
}

func (p *presence) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.apply(settings.Settings{})
}

func init() {
	addFeatureFunc(func() feature {
		p := &presence{}
		card := p
		return feature{
			register: func(r *ipc.Registry, d *daemon) {
				r.Topics(topicDiscordCover)
				r.Group("discord", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
					ctx, cancel := context.WithTimeout(ctx, coverLookupWait)
					defer cancel()
					p := req.Params
					fromServer, _ := ipc.Bool(p, "fromServer")
					t := source.Track{Library: ipc.Str(p, "library"), AlbumID: ipc.Str(p, "albumId"), CoverID: ipc.Str(p, "coverId"),
						AlbumArtist: ipc.Str(p, "albumArtist"), Artist: ipc.Str(p, "artist"), Album: ipc.Str(p, "album")}
					url, err := discordCover(ctx, d, t, fromServer)
					if err != nil {
						w.RespondError(req.ID, err.Error())
						return
					}
					card.remember(t, fromServer, url)
					reply := map[string]string{"image": url, "file": ""}
					if svc := artistService.Load(); url != "" && svc != nil {
						if reply["file"], err = svc.Picture(ctx, url); err != nil {
							log.Debugf("discord cover preview: %v", err)
						}
					}
					w.Respond(req.ID, reply)
				}, ipc.MethodSpec{Name: "discord.cover", Desc: "The public cover URL the Discord card would show for an album and a local copy of it, empty for the logo",
					Params: []ipc.ParamSpec{ipc.Opt("albumArtist", ""), ipc.Opt("artist", ""), ipc.Req("album", ""),
						ipc.Opt("fromServer", "true|false: ask the track's source instead of MusicBrainz"),
						ipc.Opt("library", "the track's source; YouTube Music's own covers are always used"), ipc.Opt("albumId", ""), ipc.Opt("coverId", "")}, Read: true})
			},
			start: func(d *daemon) error {
				p.lookup = func(ctx context.Context, t source.Track, fromServer bool) (string, error) {
					return discordCover(ctx, d, t, fromServer)
				}
				p.present = discord.Running
				p.found = func() { d.Bus.Publish(topicDiscordCover, map[string]any{}) }
				p.libraryName = func(id string) string {
					ctx, cancel := context.WithTimeout(d.Ctx, time.Second)
					defer cancel()
					lib, err := d.Libraries.Library(ctx, id)
					if err != nil {
						return ""
					}
					return lib.Name
				}
				p.apply(d.Settings.Get())
				d.Bus.On(d.Ctx, func(topic string, data any) {
					switch v := data.(type) {
					case player.Status:
						p.status(v)
					case player.Position:
						p.position(v)
					default:
						if topic == ipc.TopicSettings {
							p.apply(d.Settings.Get())
						}
					}
				}, ipc.TopicSettings, player.TopicStatus, player.TopicPosition)
				return nil
			},
			stop: p.close,
		}
	})
}
