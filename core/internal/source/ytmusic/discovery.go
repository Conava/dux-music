package ytmusic

import (
	"cmp"
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	discoveryTTL     = 10 * time.Minute
	discoveryEntries = 200
	// radioPages bounds the continuation walk of a radio queue.
	radioPages         = 4
	defaultRadioTracks = 50
	// radioPool is how many tracks are read for each one a radio plays, and
	// radioFirstWeight how much likelier its first is drawn than its last.
	radioPool        = 2
	radioFirstWeight = 3.0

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

	errClosed = errors.New("the YouTube Music source is closed")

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
	// work runs what outlives the request that started it; Source.Close ends it.
	work *lifecycle.Group
	// keepVideos leaves music videos in radios; unset, their songs play.
	keepVideos atomic.Bool

	now func() time.Time
	// random is uniform in [0, 1).
	random func() float64

	mu    sync.Mutex
	cache map[string]discoveryCached
	home  homeShelves
	// kinds is what localized shelf headers mean, and refGrace how long a
	// feed waits to learn it.
	kinds    shelfKinds
	refGrace time.Duration
	// loadWait is how long a first feed waits for the kept kinds.
	loadWait time.Duration
	// catRef is the ids of the moods and genres, read once.
	catRef *categoryReference
	// refreshed is when a key was last asked for again.
	refreshed map[string]time.Time
	// reads are the refreshable reads running, by key.
	reads map[string]*readFlight
	// exploring is the explore read in progress, if any.
	exploring *exploreFlight
	// pagesGen counts the times kept album and playlist pages were dropped, so
	// a read that began before cannot store its result after.
	pagesGen uint64
	// prefetched are the first pages of playlists a prefetch read, by id.
	prefetched map[string]discoveryCached
	// songReads are the artist songs lists being read, by artist id.
	songReads map[string]*songsRead
	// pictures keeps the artists' picture addresses, nil keeps none; picturable
	// says whether a cover may be fetched from one.
	pictures   source.PictureStore
	picturable func(url string) bool
	noteMu     sync.Mutex
	noted      map[string]seenPicture
	// hide takes AI-generated music out of what the service suggests.
	hide *hider
	// ahead is the next page of a track search, read in advance.
	ahead pageAhead
}

type discoveryCached struct {
	val any
	at  time.Time
}

// refreshGap is how long what was just asked for again stays, so that clicks
// can't hammer the service.
const refreshGap = 30 * time.Second

// claim says it is time to ask for key again, and counts this as asking.
func (d *discovery) claim(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.claimLocked(key)
}

func (d *discovery) claimLocked(key string) bool {
	now := d.now()
	if at, ok := d.refreshed[key]; ok && now.Sub(at) < refreshGap {
		return false
	}
	if d.refreshed == nil {
		d.refreshed = map[string]time.Time{}
	}
	d.refreshed[key] = now
	return true
}

// readFlight is a read a refresh can wait for; anew says it asks past what is
// kept.
type readFlight struct {
	done chan struct{}
	anew bool
	val  any
	err  error
}

// refreshable is cachedLoad for what a refresh asks for again. What is kept
// stays until a new read succeeds. A refresh gets no answer older than itself
// from a read already running, and shares one that asks anew.
func refreshable[T any](ctx context.Context, d *discovery, key string, load func() (T, error)) (T, error) {
	var zero T
	wants := source.IsRefresh(ctx)
	for {
		d.mu.Lock()
		f := d.reads[key]
		if wants && f != nil {
			d.mu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return zero, ctx.Err()
			}
			if !f.anew || errors.Is(f.err, context.Canceled) && ctx.Err() == nil {
				continue
			}
			v, _ := f.val.(T)
			return v, f.err
		}
		anew := wants && d.claimLocked(key)
		e, ok := d.cache[key]
		if v, isT := e.val.(T); !anew && ok && isT && d.now().Sub(e.at) < discoveryTTL {
			d.mu.Unlock()
			return v, nil
		}
		f = &readFlight{done: make(chan struct{}), anew: anew}
		if d.reads == nil {
			d.reads = map[string]*readFlight{}
		}
		d.reads[key] = f
		d.mu.Unlock()
		return runRead(d, key, f, load)
	}
}

// runRead reads for a flight and always ends it, so a panic leaves no caller
// waiting.
func runRead[T any](d *discovery, key string, f *readFlight, load func() (T, error)) (T, error) {
	defer func() {
		d.mu.Lock()
		if d.reads[key] == f {
			delete(d.reads, key)
		}
		d.mu.Unlock()
		close(f.done)
	}()
	v, err := load()
	if err == nil {
		d.store(key, v)
	}
	f.val, f.err = v, err
	return v, err
}

func newDiscovery(c *innertube.Client, remember func([]source.Track)) *discovery {
	work := lifecycle.New()
	return &discovery{c: c, remember: remember, now: time.Now, random: rand.Float64, refGrace: referenceWait, loadWait: kindsLoadWait, cache: map[string]discoveryCached{}, work: work, home: homeShelves{work: work}}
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
	d.storeLocked(key, v)
}

func (d *discovery) storeLocked(key string, v any) {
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

// Keys of kept album and playlist pages.
const (
	albumKeyPrefix    = "album|"
	playlistKeyPrefix = "playlist|"

	// What kept pages may hold, albums and playlists each. A list longer than
	// the track limit is kept alone, so the read that just finished answers the
	// next request, and leaves first.
	maxKeptAlbums         = 30
	maxKeptAlbumTracks    = 1000
	maxKeptPlaylists      = 20
	maxKeptPlaylistTracks = 5000
)

// dropPages forgets every kept album and playlist page, after a like or an
// edit changed what they show.
func (d *discovery) dropPages() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pagesGen++
	clear(d.prefetched)
	for k := range d.cache {
		if strings.HasPrefix(k, albumKeyPrefix) || strings.HasPrefix(k, playlistKeyPrefix) {
			delete(d.cache, k)
		}
	}
}

// keptPage is cachedLoad for album and playlist pages: a result that began
// before dropPages is returned but not kept.
func keptPage[T any](d *discovery, key string, load func() (T, error)) (T, error) {
	if v, ok := d.fresh(key); ok {
		if t, isT := v.(T); isT {
			return t, nil
		}
	}
	gen := d.pagesGeneration()
	v, err := load()
	if err != nil {
		var zero T
		return zero, err
	}
	d.storePage(key, v, gen)
	return v, nil
}

// pagesGeneration is read before a page, then given to storePage.
func (d *discovery) pagesGeneration() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pagesGen
}

// storePage keeps v unless the pages were dropped since gen was read.
func (d *discovery) storePage(key string, v any, gen uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pagesGen != gen {
		return
	}
	prefix, maxEntries, maxTracks := albumKeyPrefix, maxKeptAlbums, maxKeptAlbumTracks
	if strings.HasPrefix(key, playlistKeyPrefix) {
		prefix, maxEntries, maxTracks = playlistKeyPrefix, maxKeptPlaylists, maxKeptPlaylistTracks
	}
	n := pageTracks(v)
	// Pages are kept apart from the rest of the cache, so hovering over many
	// of them can't push its other entries out, nor a long list fill it.
	for {
		entries, tracks, oldest := 0, 0, ""
		var at time.Time
		oversize := false
		for k, e := range d.cache {
			if !strings.HasPrefix(k, prefix) || k == key {
				continue
			}
			entries++
			size := pageTracks(e.val)
			tracks += size
			// a list over the limit stays only until the next page is kept
			big := size > maxTracks
			if oldest == "" || (big && !oversize) || (big == oversize && e.at.Before(at)) {
				oldest, at, oversize = k, e.at, big
			}
		}
		if oldest == "" || (entries < maxEntries && tracks+n <= maxTracks) {
			break
		}
		delete(d.cache, oldest)
	}
	d.storeLocked(key, v)
}

const (
	prefetchedTTL      = time.Minute
	maxPrefetchedLists = 10
)

// storePrefetched keeps the first page of a playlist for a minute, in a small
// store of its own, unless the pages were dropped since gen was read.
func (d *discovery) storePrefetched(id string, p source.Playlist, gen uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pagesGen != gen {
		return
	}
	now := d.now()
	if d.prefetched == nil {
		d.prefetched = map[string]discoveryCached{}
	}
	for k, e := range d.prefetched {
		if now.Sub(e.at) >= prefetchedTTL {
			delete(d.prefetched, k)
		}
	}
	for len(d.prefetched) >= maxPrefetchedLists {
		oldest, at := "", time.Time{}
		for k, e := range d.prefetched {
			if oldest == "" || e.at.Before(at) {
				oldest, at = k, e.at
			}
		}
		delete(d.prefetched, oldest)
	}
	d.prefetched[id] = discoveryCached{val: p, at: now}
}

// prefetchedPlaylist is the first page a prefetch read of id, if it is fresh,
// with a track list of its own.
func (d *discovery) prefetchedPlaylist(id string) (source.Playlist, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.prefetched[id]
	if !ok || d.now().Sub(e.at) >= prefetchedTTL {
		return source.Playlist{}, false
	}
	return withOwnTracks(e.val.(source.Playlist)), true
}

// pageTracks is how many tracks a kept album or playlist holds.
func pageTracks(v any) int {
	switch p := v.(type) {
	case source.Playlist:
		return len(p.Tracks)
	case source.Album:
		return len(p.Tracks)
	}
	return 0
}

func (d *discovery) fresh(key string) (any, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.cache[key]
	return e.val, ok && d.now().Sub(e.at) < discoveryTTL
}

// SetPreferSongs implements source.SongRadio.
func (d *discovery) SetPreferSongs(on bool) { d.keepVideos.Store(!on) }

// songFor is the song to play for a radio row that is a music video, when
// the service names one with enough to show and play it.
func (d *discovery) songFor(el innertube.Node, lt innertube.ListTrack) innertube.ListTrack {
	if d.keepVideos.Load() {
		return lt
	}
	song, ok := innertube.SongCounterpart(el)
	if !ok || !checkVideoID(song.Track.ID) || !d.validTrack(d.track(song), song.Greyed) ||
		song.Track.Title == "" || song.Track.Artist == "" || song.Track.Duration <= 0 {
		return lt
	}
	if lt.LikeStatus == "LIKE" {
		song.LikeStatus = lt.LikeStatus
	}
	return song
}

// Radio returns the radio of a track, the seed first, up to n tracks
// (default 50, at most source.MaxRadioTracks).
func (d *discovery) Radio(ctx context.Context, seedID string, n int) ([]source.Track, error) {
	if n <= 0 {
		n = defaultRadioTracks
	}
	pool, err := d.radio(ctx, seedID, radioPool*n, d.hide.radioPage(ctx, seedID))
	if err != nil {
		return nil, err
	}
	out := d.mix(pool, seedID, n)
	d.keep(out)
	return out, nil
}

// mix draws n tracks of a radio at random, the seed first and the early ones
// more often: the service answers a seed with much the same tracks every time.
func (d *discovery) mix(pool []source.Track, seedID string, n int) []source.Track {
	type drawn struct {
		track source.Track
		key   float64
	}
	draws := make([]drawn, len(pool))
	for i, t := range pool {
		weight := radioFirstWeight - (radioFirstWeight-1)*float64(i)/float64(len(pool))
		draws[i] = drawn{t, -math.Log(1-d.random()) / weight}
		if t.ID == seedID {
			draws[i].key = -1
		}
	}
	slices.SortStableFunc(draws, func(a, b drawn) int { return cmp.Compare(a.key, b.key) })
	out := make([]source.Track, min(n, len(draws)))
	for i := range out {
		out[i] = draws[i].track
	}
	return out
}

// radio reads the radio's pages until it has n tracks that keep passes: a
// page that loses tracks to the filter is followed by the next.
func (d *discovery) radio(ctx context.Context, seedID string, n int, keep func([]source.Track) []source.Track) ([]source.Track, error) {
	if !catalogID(seedID) {
		return nil, errors.New("invalid track id")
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
		var got []source.Track
		for _, el := range panel.Get("contents").Arr() {
			lt, ok := innertube.TrackFromPlaylistPanel(el)
			if !ok || isPodcastRow(el) {
				continue
			}
			// The seed is what was asked for. Elsewhere a row is left out when
			// either form of its song is in already.
			ids := innertube.PanelIDs(el)
			if lt.Track.ID != seedID {
				if slices.ContainsFunc(ids, func(id string) bool { return seen[id] }) {
					continue
				}
				lt = d.songFor(el, lt)
			}
			if t := d.track(lt); d.validTrack(t, lt.Greyed) && !seen[t.ID] {
				for _, id := range append(ids, t.ID) {
					seen[id] = true
				}
				got = append(got, t)
			}
		}
		if keep != nil {
			got = keep(got)
		}
		out = append(out, got...)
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
	return out[:min(n, len(out))], nil
}

// SimilarTracks is the radio of seed without the seed itself.
func (d *discovery) SimilarTracks(ctx context.Context, seed source.Track, n int) ([]source.Track, error) {
	if n <= 0 {
		return nil, nil
	}
	n = min(n, source.MaxSimilarTracks)
	// Only what is known is left out here: the caller picks a few of these
	// and checks just those (LeaveOutAI).
	tracks, err := d.radio(ctx, seed.ID, n+1, d.hide.cheapPage(ctx, seed.ID))
	if err != nil {
		return nil, err
	}
	d.keep(tracks)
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
	t.Disliked = lt.LikeStatus == "DISLIKE"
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
	d.noteArtist(a.ID, a.CoverID, avatarPicture)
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
