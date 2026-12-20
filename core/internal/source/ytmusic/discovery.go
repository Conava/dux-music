package ytmusic

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	discoveryTTL     = 10 * time.Minute
	discoveryEntries = 200
	// radioPages bounds the continuation walk of a radio queue.
	radioPages         = 4
	defaultRadioTracks = 50

	// radioPrefix turns a video id into its automix playlist, params
	// asks for the radio ("wAEB") the web app uses.
	radioPrefix = "RDAMVM"
	radioParams = "wAEB"

	videoPodcast = "MUSIC_VIDEO_TYPE_PODCAST_EPISODE"
)

var (
	_ source.Recommendations = (*discovery)(nil)
	_ source.Explorer        = (*discovery)(nil)
	_ source.Radio           = (*discovery)(nil)
	_ source.SimilarTracks   = (*discovery)(nil)

	catalogIDPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	browseParamsPattern = regexp.MustCompile(`^[A-Za-z0-9%_=.-]{1,1000}$`)
)

// discovery answers the live catalog capabilities of a YouTube Music
// library: search, artist pages, recommendations, Explore and radio. Nothing
// it reads is stored. It is embedded in Source, which sets library.
type discovery struct {
	c        *innertube.Client
	remember func([]source.Track)
	// library stamps every result, so IPC and the UI can address them.
	library string

	now   func() time.Time
	mu    sync.Mutex
	cache map[string]discoveryCached
	home  homeShelves
	// catRef is the ids of the moods and genres, read once.
	catRef *categoryReference
	// exploring is the explore read in progress, if any.
	exploring *exploreFlight
	// songReads are the artist songs lists being read, by artist id.
	songReads map[string]*songsRead
}

type discoveryCached struct {
	val any
	at  time.Time
}

func newDiscovery(c *innertube.Client, remember func([]source.Track)) *discovery {
	return &discovery{c: c, remember: remember, now: time.Now, cache: map[string]discoveryCached{}}
}

// cachedLoad returns the value stored under key while it is fresh, else the
// result of load, stored when it succeeds. Callers must not modify what
// they get back. Concurrent misses may load twice.
func cachedLoad[T any](d *discovery, key string, load func() (T, error)) (T, error) {
	d.mu.Lock()
	e, ok := d.cache[key]
	d.mu.Unlock()
	if v, isT := e.val.(T); ok && isT && d.now().Sub(e.at) < discoveryTTL {
		return v, nil
	}
	v, err := load()
	if err != nil {
		var zero T
		return zero, err
	}
	d.store(key, v)
	return v, nil
}

func (d *discovery) store(key string, v any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	for k, e := range d.cache {
		if now.Sub(e.at) >= discoveryTTL {
			delete(d.cache, k)
		}
	}
	for len(d.cache) >= discoveryEntries {
		oldest, first := "", true
		var at time.Time
		for k, e := range d.cache {
			if first || e.at.Before(at) {
				oldest, at, first = k, e.at, false
			}
		}
		delete(d.cache, oldest)
	}
	d.cache[key] = discoveryCached{val: v, at: now}
}

func (d *discovery) fresh(key string) (any, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.cache[key]
	return e.val, ok && d.now().Sub(e.at) < discoveryTTL
}

// Radio returns the radio of a track, the seed first, up to n tracks
// (default 50, at most source.MaxRadioTracks).
func (d *discovery) Radio(ctx context.Context, seedID string, n int) ([]source.Track, error) {
	if !catalogID(seedID) {
		return nil, errors.New("invalid track id")
	}
	if n <= 0 {
		n = defaultRadioTracks
	}
	n = min(n, source.MaxRadioTracks)
	page, err := d.c.Next(ctx, seedID, radioPrefix+seedID, radioParams)
	if err != nil {
		return nil, err
	}
	var out []source.Track
	seen := map[string]bool{}
	for i := 0; ; i++ {
		panel := page.First("playlistPanelRenderer")
		if !panel.Has() {
			panel = page.First("playlistPanelContinuation")
		}
		for _, el := range panel.Get("contents").Arr() {
			lt, ok := innertube.TrackFromPlaylistPanel(el)
			if !ok || isPodcastRow(el) {
				continue
			}
			if t := d.track(lt); d.validTrack(t, lt.Greyed) && !seen[t.ID] {
				seen[t.ID] = true
				out = append(out, t)
			}
		}
		token := panel.First("nextRadioContinuationData").Get("continuation").Str()
		if len(out) >= n || token == "" || i >= radioPages {
			break
		}
		next, err := d.c.Post(ctx, "next", map[string]any{"continuation": token, "isAudioOnly": true}, innertube.AuthOptional)
		if err != nil {
			break
		}
		page = next
	}
	if len(out) == 0 {
		return nil, errors.New("no radio for this track")
	}
	for i, t := range out {
		if t.ID == seedID && i > 0 {
			out = append([]source.Track{t}, append(out[:i:i], out[i+1:]...)...)
			break
		}
	}
	out = out[:min(n, len(out))]
	d.keep(out)
	return out, nil
}

// SimilarTracks is the radio of seed without the seed itself.
func (d *discovery) SimilarTracks(ctx context.Context, seed source.Track, n int) ([]source.Track, error) {
	if n <= 0 {
		return nil, nil
	}
	n = min(n, source.MaxSimilarTracks)
	tracks, err := d.Radio(ctx, seed.ID, n+1)
	if err != nil {
		return nil, err
	}
	out := make([]source.Track, 0, len(tracks))
	for _, t := range tracks {
		if t.ID != seed.ID && len(out) < n {
			out = append(out, t)
		}
	}
	return out, nil
}

func (d *discovery) keep(tracks []source.Track) {
	if d.remember != nil && len(tracks) > 0 {
		d.remember(tracks)
	}
}

func (d *discovery) track(lt innertube.ListTrack) source.Track {
	t := lt.Track
	t.Library = d.library
	t.Favorite = lt.LikeStatus == "LIKE"
	return t
}

// validTrack drops tracks without a usable id or title and rows the
// service shows greyed out.
func (d *discovery) validTrack(t source.Track, greyed bool) bool {
	return !greyed && catalogID(t.ID) && t.Title != ""
}

func (d *discovery) album(a source.Album) source.Album {
	a.Library = d.library
	return a
}

func (d *discovery) artist(a source.Artist) source.Artist {
	a.Library = d.library
	return a
}

func (d *discovery) playlist(p source.Playlist) source.Playlist {
	p.Library = d.library
	return p
}

func catalogID(id string) bool { return catalogIDPattern.MatchString(id) }

func musicVideoTypeOf(n innertube.Node) string { return n.First("musicVideoType").Str() }

func isPodcastRow(n innertube.Node) bool {
	return musicVideoTypeOf(n) == videoPodcast
}

// shelfSlug lower-cases a title into letters and digits joined by dashes.
func shelfSlug(s string) string {
	var b strings.Builder
	dash := true
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	if out := strings.TrimSuffix(b.String(), "-"); out != "" {
		return out
	}
	return "shelf"
}
