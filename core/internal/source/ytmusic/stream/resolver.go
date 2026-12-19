// Package stream turns a YouTube video id into audio a player can read.
//
// The Resolver asks the player endpoint as yt-dlp's visionos client does (no
// player script, no PO token) and falls back to a yt-dlp binary. The Proxy
// serves a resolved file on loopback with plain Range semantics, because
// googlevideo refuses a Range header and wants the range in the query. The
// extraction follows Prune's prune-resolve crate (MIT).
package stream

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/link"
)

// Prefer is the codec a caller would like; the other one is used when the
// video offers only that.
type Prefer int

// Codec preferences.
const (
	PreferOpus Prefer = iota
	PreferAAC
)

func (p Prefer) String() string {
	if p == PreferAAC {
		return "aac"
	}
	return "opus"
}

// ErrUnavailable is a video that is removed, private or blocked in the
// region: no other way of asking will help.
var ErrUnavailable error = source.ErrTrackUnavailable

const (
	youtubeOrigin = "https://www.youtube.com"
	playerPath    = "/youtubei/v1/player?prettyPrint=false"

	// The visionos client of yt-dlp.
	clientName      = "VISIONOS"
	clientVersion   = "1.02"
	clientID        = "101"
	clientUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 15_7_3) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15"

	playerTimeout = 15 * time.Second
	// resolveTimeout leaves room for yt-dlp without and then with the session.
	resolveTimeout = 150 * time.Second
	maxPlayerBody  = 8 << 20
	maxCacheItems  = 256

	// Cached URLs are handed out until this long before they expire.
	expiryMargin = time.Minute
	// googlevideo URLs last about six hours; used when nothing says.
	defaultLifetime = 5 * time.Hour
)

var videoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// Format is one audio file of a video.
type Format struct {
	URL        string
	Itag       int
	Container  string // "webm" or "m4a"
	Codec      string // "opus" or "aac"
	Bitrate    int    // bits per second
	SampleRate int
	Length     int64 // bytes
	Duration   float64
	LoudnessDB *float64 // above YouTube's target, -14 LUFS
	Expires    time.Time
	UserAgent  string // the upstream wants the client's own
	signed     bool   // made with the library's session
}

// Options configure a Resolver.
type Options struct {
	// Base replaces the YouTube origin in tests and the harness.
	Base string
	// Conn is the connection to use; nil makes one of its own.
	Conn *Conn
	// YtDlp is the path of a yt-dlp binary, empty when none is installed.
	YtDlp string
	// JSRuntime is the path of a deno binary, empty when none is installed.
	// yt-dlp needs one to play with a signed-in session.
	JSRuntime string
	// Session returns the library's YouTube cookies as a Cookie header, or ""
	// when the library is anonymous. It is asked only for a track the player
	// refuses for its age, and while the service refuses the connection, and
	// only for one that is due to play. The cookies go to yt-dlp alone.
	Session func() string
	// Rotated gets session cookies that a yt-dlp run got new values for, as a Cookie header.
	Rotated func(header string)
}

// lane separates what may be made with the session: such a URL and such an
// extraction stay with the callers they were made for.
type lane int

const (
	shared   lane = iota // made without the session, for everyone
	playing              // for tracks that are due
	download             // for age-restricted tracks wanted as files
)

// laneOf is the lane of a caller's own extractions.
func laneOf(u source.Urgency) lane {
	switch u {
	case source.Due:
		return playing
	case source.Download:
		return download
	}
	return shared
}

type cacheKey struct {
	id     string
	prefer Prefer
	lane   lane
}

// flight is an extraction its callers share. It is cancelled once the last
// of them has left.
type flight struct {
	done    chan struct{}
	f       Format
	err     error
	waiting int
	cancel  context.CancelCauseFunc
}

type cachedFormat struct {
	f       Format
	network context.Context
}

// Resolver finds the audio URL of a video.
type Resolver struct {
	origin  string   // where sw.js_data and the player endpoint live
	base    *url.URL // set when Base is, the only upstream host then
	conn    *Conn
	http    *http.Client
	ytdlp   string
	deno    string
	session func() string
	rotated func(header string)
	visitor visitorStore

	// recovery is held while one extraction tries the ways around a fresh
	// refusal; the others wait for what it finds.
	recovery chan struct{}

	ytdlpTimeout time.Duration
	probeMin     int64

	// ctx ends with Close, and work with the extractions after it.
	ctx  context.Context
	stop context.CancelFunc
	work sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	cache   map[cacheKey]cachedFormat
	flights map[cacheKey]*flight
	// gated are videos known to be age-restricted, so that a download whose
	// turn hasn't come asks the player once only.
	gated map[string]*gatedVideo
}

type gatedVideo struct {
	gate error
	// failures counts the signed runs for a download that failed for a reason
	// other than the connection.
	failures int
}

// maxDownloadFailures is when a download is given up.
const maxDownloadFailures = 2

// New builds a Resolver.
func New(o Options) *Resolver {
	removeStaleCookieDirs()
	r := &Resolver{
		origin:       youtubeOrigin,
		ytdlp:        o.YtDlp,
		deno:         o.JSRuntime,
		session:      o.Session,
		rotated:      o.Rotated,
		ytdlpTimeout: ytdlpTimeout,
		probeMin:     probeMinLength,
		cache:        map[cacheKey]cachedFormat{},
		flights:      map[cacheKey]*flight{},
		gated:        map[string]*gatedVideo{},
		recovery:     make(chan struct{}, 1),
		conn:         o.Conn,
	}
	r.ctx, r.stop = context.WithCancel(context.Background())
	if r.conn == nil {
		r.conn = NewConn(link.New(), "")
	}
	r.http = &http.Client{Transport: r.conn.Link, CheckRedirect: r.checkRedirect}
	if o.Base != "" {
		r.origin = strings.TrimRight(o.Base, "/")
		if u, err := url.Parse(r.origin); err == nil && u.Host != "" {
			r.base = u
		} else {
			r.base = &url.URL{} // refuses every upstream
		}
	}
	return r
}

// allowedUpstream says whether media URLs may be fetched from raw: a
// googlevideo host over https, or the Base host when Base is set. URLs come
// from a response or yt-dlp and are hostile until checked.
func (r *Resolver) allowedUpstream(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" {
		return false
	}
	if r.base != nil {
		return u.Scheme == r.base.Scheme && u.Host == r.base.Host
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	return host == "googlevideo.com" || strings.HasSuffix(host, ".googlevideo.com")
}

// maxRedirects bounds the hops of one upstream request.
const maxRedirects = 5

// checkRedirect lets a request follow a redirect only to a host it could
// have started at: the media hosts or the origin that serves the player.
func (r *Resolver) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("too many redirects")
	}
	u := req.URL
	if r.allowedUpstream(u.String()) {
		return nil
	}
	if o, err := url.Parse(r.origin); err == nil && u.User == nil && u.Scheme == o.Scheme && u.Host == o.Host {
		return nil
	}
	return errors.New("redirect to a host that isn't allowed")
}

// closeWait bounds Close. A run that is cancelled takes ytdlpWaitDelay at most.
const closeWait = ytdlpWaitDelay + 2*time.Second

// Close cancels the extractions and waits for them, so that no yt-dlp run and
// no cookie file outlives it.
func (r *Resolver) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.stop()
	done := make(chan struct{})
	go func() {
		r.work.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(closeWait):
		log.Warnf("youtube music: a stream lookup didn't end in time")
	}
}

var errClosed = errors.New("the stream resolver is closed")

// Resolve returns a playable format of the video. Concurrent calls for the
// same video share one extraction and the result is reused until shortly
// before it expires. While the service refuses the connection only a call
// marked source.Due is worked on. An extraction that may use the session, and
// the URL it made with it, are for the calls of its own lane alone.
func (r *Resolver) Resolve(ctx context.Context, videoID string, prefer Prefer) (Format, error) {
	if !videoIDPattern.MatchString(videoID) {
		return Format{}, errors.New("not a video id")
	}
	for {
		f, again, err := r.resolve(ctx, videoID, prefer)
		if !again {
			return f, err
		}
	}
}

// cachedLocked is the URL a caller may have from an earlier extraction.
func (r *Resolver) cachedLocked(id string, prefer Prefer, urgency source.Urgency) (Format, bool) {
	lanes := []lane{shared}
	switch urgency {
	case source.Due, source.Queued:
		lanes = append(lanes, playing)
	case source.Download:
		lanes = append(lanes, download)
	}
	network := r.conn.current()
	for _, l := range lanes {
		c, ok := r.cache[cacheKey{id, prefer, l}]
		if ok && c.network == network && c.f.Expires.Sub(r.conn.now()) > expiryMargin {
			return c.f, true
		}
	}
	return Format{}, false
}

// resolve answers from the cache or an extraction; again says that the one
// that ran was not for this caller and it has to look once more.
func (r *Resolver) resolve(ctx context.Context, id string, prefer Prefer) (f Format, again bool, err error) {
	r.conn.Link.Check()
	urgency := source.UrgencyOf(ctx)
	own := laneOf(urgency)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return Format{}, false, errClosed
	}
	if f, ok := r.cachedLocked(id, prefer, urgency); ok {
		r.mu.Unlock()
		return f, false, nil
	}
	if err := r.conn.refusal.current(); err != nil && urgency != source.Due {
		r.mu.Unlock()
		return Format{}, false, err
	}
	if fl, ok := r.flights[cacheKey{id, prefer, playing}]; ok && own != playing {
		// It may leave a URL for everyone. Waiting doesn't keep it going.
		r.mu.Unlock()
		select {
		case <-fl.done:
			return Format{}, true, nil
		case <-ctx.Done():
			return Format{}, false, ctx.Err()
		}
	}
	key := cacheKey{id, prefer, own}
	fl, ok := r.flights[key]
	if !ok && own != shared {
		if common, running := r.flights[cacheKey{id, prefer, shared}]; running {
			key.lane, fl, ok = shared, common, true
		}
	}
	if !ok {
		fl = r.startLocked(key, urgency)
	}
	fl.waiting++
	r.mu.Unlock()
	select {
	case <-fl.done:
		// The shared one stops where its own may go on.
		if key.lane != own && (source.ConnectionRefused(fl.err) || isHeld(fl.err) || errors.Is(fl.err, source.ErrAgeRestricted)) {
			return Format{}, true, nil
		}
		return fl.f, false, fl.err
	case <-ctx.Done():
		r.mu.Lock()
		if fl.waiting--; fl.waiting == 0 {
			fl.cancel(context.Cause(ctx))
			if r.flights[key] == fl {
				delete(r.flights, key)
			}
		}
		r.mu.Unlock()
		return Format{}, false, ctx.Err()
	}
}

func (r *Resolver) startLocked(key cacheKey, urgency source.Urgency) *flight {
	ctx, stop := context.WithTimeout(source.WithUrgency(r.ctx, urgency), resolveTimeout)
	fl := &flight{done: make(chan struct{})}
	ctx, fl.cancel = context.WithCancelCause(ctx)
	r.flights[key] = fl
	r.work.Go(func() {
		defer stop()
		r.extract(ctx, key, fl)
	})
	return fl
}

// maxGated bounds what is remembered of age-restricted videos.
const maxGated = 5000

func (r *Resolver) noteGate(id string, gate error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.gated) >= maxGated {
		clear(r.gated)
	}
	if r.gated[id] == nil {
		r.gated[id] = &gatedVideo{gate: gate}
	}
}

func (r *Resolver) knownGate(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v := r.gated[id]; v != nil {
		return v.gate
	}
	return nil
}

// giveUp counts a failed download run and says whether it was one too many.
func (r *Resolver) giveUp(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.gated[id]
	if v == nil {
		return false
	}
	if v.failures++; v.failures < maxDownloadFailures {
		return false
	}
	v.failures = 0
	return true
}

// Loudness is the loudness YouTube reported for a video already resolved,
// in dB above its target; it asks nothing upstream.
func (r *Resolver) Loudness(videoID string) (float64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range []Prefer{PreferOpus, PreferAAC} {
		for _, l := range []lane{shared, playing} {
			if c, ok := r.cache[cacheKey{videoID, p, l}]; ok && c.f.LoudnessDB != nil {
				return *c.f.LoudnessDB, true
			}
		}
	}
	return 0, false
}

// forget drops the cached URL of a video if it still is stale.
func (r *Resolver) forget(videoID string, prefer Prefer, stale string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range []lane{shared, playing, download} {
		if key := (cacheKey{videoID, prefer, l}); r.cache[key].f.URL == stale {
			delete(r.cache, key)
		}
	}
}

// maxMoves bounds how often one extraction starts over on a new network.
const maxMoves = 3

// extract runs on its own context: the callers sharing it come and go, and
// the first one leaving must not fail the others.
func (r *Resolver) extract(ctx context.Context, key cacheKey, fl *flight) {
	defer fl.cancel(nil)
	defer r.conn.Link.Watch()()
	var f Format
	var err error
	var network context.Context
	for range maxMoves {
		network = r.conn.current()
		run, cancel := context.WithCancelCause(source.WithUrgency(network, source.UrgencyOf(ctx)))
		unhook := context.AfterFunc(ctx, func() { cancel(context.Cause(ctx)) })
		f, err = r.extractFormat(run, key.id, key.prefer)
		unhook()
		cancel(nil)
		if network.Err() == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil && errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		err = fmt.Errorf("%w (%w)", source.ErrTimedOut, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.flights[key] == fl {
		delete(r.flights, key)
	}
	if err == nil && network.Err() == nil {
		if len(r.cache) >= maxCacheItems {
			r.evictLocked()
		}
		if !f.signed {
			key.lane = shared
		}
		r.cache[key] = cachedFormat{f, network}
	}
	fl.f, fl.err = f, err
	close(fl.done)
}

func (r *Resolver) evictLocked() {
	network := r.conn.current()
	for k, c := range r.cache {
		if c.network != network || c.f.Expires.Sub(r.conn.now()) <= expiryMargin {
			delete(r.cache, k)
		}
	}
	for k := range r.cache {
		if len(r.cache) < maxCacheItems {
			return
		}
		delete(r.cache, k)
	}
}

func (r *Resolver) extractFormat(ctx context.Context, id string, prefer Prefer) (Format, error) {
	if why := r.conn.refusal.current(); why != nil {
		return r.duringRefusal(ctx, id, prefer, why)
	}
	if source.UrgencyOf(ctx) == source.Download {
		if gate := r.knownGate(id); gate != nil {
			return r.ageGated(ctx, id, prefer, gate)
		}
	}
	f, vd, err := r.native(ctx, id, prefer, 2)
	done := func() {}
	if source.ConnectionRefused(err) && !isHeld(err) {
		select {
		case r.recovery <- struct{}{}:
			done = sync.OnceFunc(func() { <-r.recovery })
			defer done()
		case <-ctx.Done():
			return Format{}, ctx.Err()
		}
		if why := r.conn.refusal.current(); why != nil {
			done()
			return r.duringRefusal(ctx, id, prefer, why)
		}
		// A 429 counts requests, whoever sends them.
		if vd != "" && errors.Is(err, source.ErrBotCheck) {
			f, _, err = r.native(ctx, id, prefer, 1)
		}
	}
	var netErr *networkError
	switch {
	case err == nil:
		return f, nil
	case ctx.Err() != nil:
		return Format{}, ctx.Err()
	case errors.Is(err, source.ErrAgeRestricted):
		r.noteGate(id, err)
		return r.ageGated(ctx, id, prefer, err)
	case errors.Is(err, ErrUnavailable), errors.As(err, &netErr):
		return Format{}, err
	}
	var yerr error
	if r.ytdlp != "" {
		if f, yerr = r.viaYtDlp(ctx, id, prefer); yerr == nil {
			return f, nil
		}
		if ctx.Err() != nil || errors.Is(yerr, ErrUnavailable) {
			return Format{}, cmp.Or(ctx.Err(), yerr)
		}
	}
	code := source.ErrStreamRefused
	var said *refused
	if errors.As(err, &said) || errors.As(yerr, &said) {
		code = said.code
	} else if yerr == nil {
		code = source.ErrNeedsYtDlp
	}
	why := fmt.Errorf("%w (%w)", code, err)
	if yerr != nil {
		why = fmt.Errorf("%w (%w; yt-dlp: %w)", code, err, yerr)
	}
	if said == nil {
		return Format{}, why
	}
	if !r.conn.refusal.begin(ctx, why) {
		return Format{}, ctx.Err()
	}
	log.Warnf("youtube music: only the playing track asks for a while: %v", why)
	done()
	if source.UrgencyOf(ctx) != source.Due {
		return Format{}, why
	}
	return r.aroundRefusal(ctx, id, prefer, why)
}

// duringRefusal resolves a due track while the connection is refused: one
// request to the player now and then, so a service that answers again is
// noticed, and otherwise the session.
func (r *Resolver) duringRefusal(ctx context.Context, id string, prefer Prefer, why error) (Format, error) {
	if source.UrgencyOf(ctx) != source.Due {
		return Format{}, why
	}
	if r.conn.refusal.mayAsk() {
		f, _, err := r.native(ctx, id, prefer, 1)
		var netErr *networkError
		switch {
		case err == nil:
			r.conn.refusal.end()
			return f, nil
		case ctx.Err() != nil:
			return Format{}, ctx.Err()
		case errors.Is(err, ErrUnavailable), errors.As(err, &netErr):
			return Format{}, err
		case errors.Is(err, source.ErrAgeRestricted):
			if _, missing := r.signedSetup(); errors.Is(missing, errNoSession) {
				return Format{}, err
			}
		}
	}
	return r.aroundRefusal(ctx, id, prefer, why)
}

// isHeld is a request that wasn't sent because of an earlier 429.
func isHeld(err error) bool {
	var held *link.HeldError
	return errors.As(err, &held)
}

// networkError is a transport failure with the request URL stripped, which
// can carry tokens.
type networkError struct{ err error }

func (e *networkError) Error() string { return e.err.Error() }
func (e *networkError) Unwrap() error { return e.err }

// do sends req and returns the response, or an error free of the URL.
func (r *Resolver) do(req *http.Request) (*http.Response, error) {
	resp, err := r.http.Do(req)
	if err == nil {
		return resp, nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var nerr net.Error
	switch {
	case errors.Is(err, context.Canceled), isHeld(err):
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &nerr) && nerr.Timeout():
		err = fmt.Errorf("%w (%w)", source.ErrTimedOut, err)
	default:
		err = fmt.Errorf("%w (%w)", source.ErrNoConnection, err)
	}
	return nil, &networkError{err}
}

// Failures of the native path that rotate the visitor session and try once
// more.
var (
	errBlocked  = errors.New("the player refused this session")
	errRejected = errors.New("the media URL was refused")
)

// native asks the player endpoint, then checks that the URL plays to the end.
// It makes up to attempts tries, each with a new visitor session, unless the
// service refuses the connection: then the visitor is dropped and not replaced,
// and the one used is returned.
func (r *Resolver) native(ctx context.Context, id string, prefer Prefer, attempts int) (Format, string, error) {
	var last error
	var vd string
	for range attempts {
		var err error
		if vd, err = r.visitor.get(ctx, r); err != nil {
			return Format{}, "", err
		}
		f, err := r.nativeOnce(ctx, id, prefer, vd)
		if err == nil {
			return f, vd, nil
		}
		if source.ConnectionRefused(err) && !isHeld(err) {
			r.visitor.forgo(vd, r.conn.now())
			return Format{}, vd, err
		}
		if !errors.Is(err, errBlocked) && !errors.Is(err, errRejected) {
			return Format{}, vd, err
		}
		r.visitor.rotate(vd)
		last = err
	}
	return Format{}, vd, last
}

func (r *Resolver) nativeOnce(ctx context.Context, id string, prefer Prefer, visitor string) (Format, error) {
	body, err := r.playerRequest(ctx, id, visitor)
	if err != nil {
		return Format{}, err
	}
	info, err := parsePlayer(body, id, time.Now())
	if err != nil {
		return Format{}, err
	}
	af, err := info.pick(prefer)
	if err != nil {
		return Format{}, err
	}
	f := af.format()
	if !r.allowedUpstream(f.URL) {
		return Format{}, errors.New("the media URL points to an unexpected host")
	}
	if err := r.probe(ctx, f); err != nil {
		return Format{}, err
	}
	return f, nil
}

func (r *Resolver) playerRequest(ctx context.Context, id, visitor string) ([]byte, error) {
	payload, err := json.Marshal(map[string]any{
		"context": map[string]any{"client": map[string]any{
			"clientName":       clientName,
			"clientVersion":    clientVersion,
			"deviceMake":       "Apple",
			"deviceModel":      "RealityDevice17,1",
			"userAgent":        clientUserAgent,
			"osName":           "visionOS",
			"osVersion":        "26.5.23O471",
			"hl":               "en",
			"timeZone":         "UTC",
			"utcOffsetMinutes": 0,
		}},
		"videoId":         id,
		"playbackContext": map[string]any{"contentPlaybackContext": map[string]any{"html5Preference": "HTML5_PREF_WANTS"}},
		"contentCheckOk":  true,
		"racyCheckOk":     true,
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, playerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.origin+playerPath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range map[string]string{
		"Content-Type":             "application/json",
		"X-YouTube-Client-Name":    clientID,
		"X-YouTube-Client-Version": clientVersion,
		"Origin":                   youtubeOrigin,
		"User-Agent":               clientUserAgent,
	} {
		req.Header.Set(k, v)
	}
	if visitor != "" {
		req.Header.Set("X-Goog-Visitor-Id", visitor)
	}
	resp, err := r.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := source.ReadCapped(resp.Body, maxPlayerBody)
	if err != nil {
		return nil, &networkError{err}
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, tooManyRequests(resp)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the player answered %d", resp.StatusCode)
	}
	return body, nil
}

// probeMinLength: shorter files can't tell a capped session, which serves the
// first MiB and refuses the rest.
const probeMinLength = 1_200_000

// probe fetches the last byte of the file. A session without a PO token gets
// URLs that fail past the first MiB; this finds out before playback does.
// Trouble other than a refusal passes: the player will see it soon enough.
func (r *Resolver) probe(ctx context.Context, f Format) error {
	if f.Length < r.probeMin {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rangeURL(f.URL, f.Length-1, f.Length-1), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", f.UserAgent)
	resp, err := r.http.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("%w (%d)", errRejected, resp.StatusCode)
	}
	return nil
}

const probeTimeout = 8 * time.Second

// rangeURL asks googlevideo for bytes lo to hi; it takes the range in the
// query because a Range header gets a 403.
func rangeURL(raw string, lo, hi int64) string {
	sep := "&"
	if !strings.Contains(raw, "?") {
		sep = "?"
	}
	return raw + sep + "range=" + strconv.FormatInt(lo, 10) + "-" + strconv.FormatInt(hi, 10)
}
