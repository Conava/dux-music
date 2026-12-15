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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Conava/dux-player/core/internal/source"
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
var ErrUnavailable = errors.New("the video is unavailable")

const (
	youtubeOrigin = "https://www.youtube.com"
	playerPath    = "/youtubei/v1/player?prettyPrint=false"

	// The visionos client of yt-dlp.
	clientName      = "VISIONOS"
	clientVersion   = "1.02"
	clientID        = "101"
	clientUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 15_7_3) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15"

	playerTimeout  = 15 * time.Second
	resolveTimeout = 90 * time.Second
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
}

// Options configure a Resolver.
type Options struct {
	// Base replaces the YouTube origin in tests and the harness.
	Base string
	HTTP *http.Client
	// YtDlp is the path of a yt-dlp binary, empty when none is installed.
	YtDlp string
	// JSRuntime is the path of a deno binary, empty when none is installed.
	// yt-dlp needs one to play with a signed-in session.
	JSRuntime string
	// Session returns the library's YouTube cookies as a Cookie header, or ""
	// when the library is anonymous. It is asked only for a track the player
	// refuses for its age, and the cookies go to yt-dlp alone.
	Session func() string
}

type cacheKey struct {
	id     string
	prefer Prefer
}

type flight struct {
	done chan struct{}
	f    Format
	err  error
}

// Resolver finds the audio URL of a video.
type Resolver struct {
	origin  string   // where sw.js_data and the player endpoint live
	base    *url.URL // set when Base is, the only upstream host then
	http    *http.Client
	ytdlp   string
	deno    string
	session func() string
	visitor visitorStore

	ytdlpTimeout time.Duration
	probeMin     int64

	mu      sync.Mutex
	cache   map[cacheKey]Format
	flights map[cacheKey]*flight
}

// New builds a Resolver.
func New(o Options) *Resolver {
	removeStaleCookieDirs()
	r := &Resolver{
		origin:       youtubeOrigin,
		ytdlp:        o.YtDlp,
		deno:         o.JSRuntime,
		session:      o.Session,
		ytdlpTimeout: ytdlpTimeout,
		probeMin:     probeMinLength,
		cache:        map[cacheKey]Format{},
		flights:      map[cacheKey]*flight{},
	}
	hc := http.Client{}
	if o.HTTP != nil {
		hc = *o.HTTP
	}
	hc.CheckRedirect = r.checkRedirect
	r.http = &hc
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

// Resolve returns a playable format of the video. Concurrent calls for the
// same video share one extraction and the result is reused until shortly
// before it expires.
func (r *Resolver) Resolve(ctx context.Context, videoID string, prefer Prefer) (Format, error) {
	if !videoIDPattern.MatchString(videoID) {
		return Format{}, errors.New("not a video id")
	}
	key := cacheKey{videoID, prefer}
	r.mu.Lock()
	if f, ok := r.cache[key]; ok && time.Until(f.Expires) > expiryMargin {
		r.mu.Unlock()
		return f, nil
	}
	fl, running := r.flights[key]
	if !running {
		fl = &flight{done: make(chan struct{})}
		r.flights[key] = fl
		go r.extract(key, fl)
	}
	r.mu.Unlock()
	select {
	case <-fl.done:
		return fl.f, fl.err
	case <-ctx.Done():
		return Format{}, ctx.Err()
	}
}

// Loudness is the loudness YouTube reported for a video already resolved,
// in dB above its target; it asks nothing upstream.
func (r *Resolver) Loudness(videoID string) (float64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range []Prefer{PreferOpus, PreferAAC} {
		if f, ok := r.cache[cacheKey{videoID, p}]; ok && f.LoudnessDB != nil {
			return *f.LoudnessDB, true
		}
	}
	return 0, false
}

// refresh forgets the cached URL of a video and resolves it again.
func (r *Resolver) refresh(ctx context.Context, videoID string, prefer Prefer) (Format, error) {
	r.mu.Lock()
	delete(r.cache, cacheKey{videoID, prefer})
	r.mu.Unlock()
	return r.Resolve(ctx, videoID, prefer)
}

// extract runs on its own context: the callers sharing it come and go, and
// the first one leaving must not fail the others.
func (r *Resolver) extract(key cacheKey, fl *flight) {
	ctx, cancel := context.WithTimeout(context.Background(), resolveTimeout)
	defer cancel()
	f, err := r.extractFormat(ctx, key.id, key.prefer)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.flights, key)
	if err == nil {
		if len(r.cache) >= maxCacheItems {
			r.evictLocked()
		}
		r.cache[key] = f
	}
	fl.f, fl.err = f, err
	close(fl.done)
}

func (r *Resolver) evictLocked() {
	for k, f := range r.cache {
		if time.Until(f.Expires) <= expiryMargin {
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
	f, err := r.native(ctx, id, prefer)
	if err == nil {
		return f, nil
	}
	if errors.Is(err, source.ErrAgeRestricted) {
		return r.viaYtDlpSigned(ctx, id, prefer, err)
	}
	var netErr *networkError
	if ctx.Err() != nil || errors.Is(err, ErrUnavailable) || errors.As(err, &netErr) {
		return Format{}, err
	}
	if r.ytdlp == "" {
		return Format{}, fmt.Errorf("%w (%w)", source.ErrNeedsYtDlp, err)
	}
	f, yerr := r.viaYtDlp(ctx, id, prefer)
	if yerr == nil {
		return f, nil
	}
	if ctx.Err() != nil || errors.Is(yerr, ErrUnavailable) {
		return Format{}, yerr
	}
	return Format{}, fmt.Errorf("%w (%w; yt-dlp: %w)", source.ErrStreamRefused, err, yerr)
}

// networkError is a transport failure with the request URL stripped, which
// can carry tokens.
type networkError struct{ err error }

func (e *networkError) Error() string { return "network: " + e.err.Error() }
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
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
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
func (r *Resolver) native(ctx context.Context, id string, prefer Prefer) (Format, error) {
	var last error
	for range 2 {
		vd, err := r.visitor.get(ctx, r)
		if err != nil {
			return Format{}, err
		}
		f, err := r.nativeOnce(ctx, id, prefer, vd)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, errBlocked) && !errors.Is(err, errRejected) {
			return Format{}, err
		}
		r.visitor.rotate(vd)
		last = err
	}
	return Format{}, last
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
		"X-Goog-Visitor-Id":        visitor,
		"User-Agent":               clientUserAgent,
	} {
		req.Header.Set(k, v)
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
		return nil, fmt.Errorf("%w: the player answered 429", errBlocked)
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
