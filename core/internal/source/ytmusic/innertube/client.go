package innertube

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// clientVersion is the WEB_REMIX version the API accepts; it needs no
	// refresh while the endpoint keeps answering.
	clientVersion = "1.20261208.11.00"
	userAgent     = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

	// Rate limit per client: sustained rate, burst, requests in flight.
	rateLimit   = 4
	rateBurst   = 3
	maxInFlight = 2

	maxRetryAfter = 60 * time.Second
	// maxReportWait bounds the wait a refused play report asks for.
	maxReportWait = 24 * time.Hour
	// cookieNotifyEvery spaces OnCookies calls apart.
	cookieNotifyEvery = time.Minute
)

// Errors a call can return. None of them carries a cookie, header or URL.
var (
	ErrSignedOut   = errors.New("the YouTube Music session is signed out")
	ErrRateLimited = source.ErrRateLimited
)

// HTTPError is a reply with an unexpected status.
type HTTPError struct{ Status int }

func (e HTTPError) Error() string {
	return "YouTube Music answered with status " + strconv.Itoa(e.Status)
}

// Temporary says that the same request can work later.
func (e HTTPError) Temporary() bool { return e.Status >= http.StatusInternalServerError }

// Auth says how a call uses the session.
type Auth int

const (
	// AuthNever sends no session, even on a signed-in client.
	AuthNever Auth = iota
	// AuthOptional signs the call when the client has cookies.
	AuthOptional
	// AuthRequired fails with ErrSignedOut without cookies or when the reply says logged out.
	AuthRequired
)

// Account is the signed-in account's display names.
type Account struct{ Name, Handle string }

// Options configures a Client.
type Options struct {
	// Cookies is a Cookie header or cookies.txt text; empty is anonymous.
	Cookies string
	// Lang is the interface language (hl), e.g. "en".
	Lang string
	// Identity is the account of the session requests act as.
	Identity Identity
	// Base replaces https://music.youtube.com for tests and the harness.
	Base string
	// OnCookies gets the full header after Set-Cookie changed the jar, at
	// most once a minute (a held-back change follows at the minute or at Flush),
	// and never unchanged. Calls never overlap.
	OnCookies func(header string)
	HTTP      *http.Client
	// Transport carries the requests when HTTP is nil; nil is Go's default.
	Transport http.RoundTripper
	UserAgent string
	// Rate is the requests a second the client keeps to; 0 is the rate the
	// service takes.
	Rate float64
}

// BaseFromEnv is the address DMUSIC_YTMUSIC_BASE points the client at, or "".
// Only a loopback address is accepted, as the base receives the session's
// cookies; anything else is ignored with a warning.
func BaseFromEnv() string {
	v := strings.TrimSpace(os.Getenv("DMUSIC_YTMUSIC_BASE"))
	if v == "" {
		return ""
	}
	if !loopbackBase(v) {
		log.Warnf("ytmusic: ignoring DMUSIC_YTMUSIC_BASE, its host isn't a loopback address")
		return ""
	}
	return v
}

func loopbackBase(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Client talks to InnerTube as the web app does. It is safe for concurrent use.
type Client struct {
	opts    Options
	base    string
	http    *http.Client
	lim     *limiter
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) error
	maxBody int

	mu         sync.Mutex
	jar        Cookies
	signed     bool
	dirty      bool
	lastNotify time.Time
	// gen numbers the jars taken for OnCookies; held times a change the minute limit holds back.
	gen  uint64
	held *time.Timer

	// reportMu orders the OnCookies calls; reported is the last gen given.
	reportMu sync.Mutex
	reported uint64
}

// New builds a client. It fails when Cookies is set but not a usable session.
func New(o Options) (*Client, error) {
	c := &Client{
		opts:    o,
		base:    origin,
		http:    o.HTTP,
		lim:     newLimiter(),
		now:     time.Now,
		sleep:   sleepCtx,
		maxBody: source.MaxBody,
	}
	if o.Base != "" {
		c.base = strings.TrimRight(o.Base, "/")
	}
	if o.Rate > 0 {
		c.lim.rate = o.Rate
	}
	if c.http == nil {
		c.http = &http.Client{Transport: o.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if c.opts.UserAgent == "" {
		c.opts.UserAgent = userAgent
	}
	if c.opts.Lang == "" {
		c.opts.Lang = "en"
	}
	if strings.TrimSpace(o.Cookies) != "" {
		jar, err := ParseCookies(o.Cookies)
		if err != nil {
			return nil, err
		}
		c.jar, c.signed = jar, true
	}
	return c, nil
}

// SignedIn says whether the client carries a session.
func (c *Client) SignedIn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.signed
}

// BrowseBody is the request body of Browse, for callers that need Post with AuthRequired.
func BrowseBody(browseID, params string) map[string]any {
	b := map[string]any{"browseId": browseID}
	if params != "" {
		b["params"] = params
	}
	return b
}

// Browse loads a page by browse id.
func (c *Client) Browse(ctx context.Context, browseID, params string) (Node, error) {
	return c.Post(ctx, "browse", BrowseBody(browseID, params), AuthOptional)
}

// English says the client asks in English already.
func (c *Client) English() bool { return c.opts.Lang == "en" }

// BrowseEnglish is Browse with hl=en, for pages read for their English titles.
func (c *Client) BrowseEnglish(ctx context.Context, browseID, params string) (Node, error) {
	return c.post(ctx, "browse", BrowseBody(browseID, params), AuthOptional, "en")
}

// ContinueEnglish is Continue with hl=en.
func (c *Client) ContinueEnglish(ctx context.Context, token string) (Node, error) {
	return c.post(ctx, "browse", map[string]any{"continuation": token}, AuthOptional, "en")
}

// Continue loads the next part of a list from its continuation token.
func (c *Client) Continue(ctx context.Context, token string) (Node, error) {
	return c.Post(ctx, "browse", map[string]any{"continuation": token}, AuthOptional)
}

type visitorKey struct{}

// AsVisitor makes the unsigned requests under ctx as the visitor page was
// served to: the anonymous home feed continues for no one else.
func AsVisitor(ctx context.Context, page Node) context.Context {
	return context.WithValue(ctx, visitorKey{}, page.Get("responseContext", "visitorData").Str())
}

// BrowseAnon loads a public page without the session, so the account's history stays untouched.
func (c *Client) BrowseAnon(ctx context.Context, browseID, params string) (Node, error) {
	return c.post(ctx, "browse", BrowseBody(browseID, params), AuthNever, c.opts.Lang)
}

// ContinueAnon is Continue without the session.
func (c *Client) ContinueAnon(ctx context.Context, token string) (Node, error) {
	return c.post(ctx, "browse", map[string]any{"continuation": token}, AuthNever, c.opts.Lang)
}

// BrowseAnonEnglish is BrowseAnon with hl=en, for pages read only for numbers
// ("1.2B plays") that other languages spell as words the parser doesn't know.
func (c *Client) BrowseAnonEnglish(ctx context.Context, browseID, params string) (Node, error) {
	return c.post(ctx, "browse", BrowseBody(browseID, params), AuthNever, "en")
}

// ContinueAnonEnglish is ContinueAnon with hl=en.
func (c *Client) ContinueAnonEnglish(ctx context.Context, token string) (Node, error) {
	return c.post(ctx, "browse", map[string]any{"continuation": token}, AuthNever, "en")
}

// Search runs a catalog search without the session, as a signed-in search
// would be written to the account's search history. params selects a result
// kind (songs, albums, ...).
func (c *Client) Search(ctx context.Context, query, params string) (Node, error) {
	b := map[string]any{"query": query}
	if params != "" {
		b["params"] = params
	}
	return c.Post(ctx, "search", b, AuthNever)
}

// Queue describes videos in one request, each as a row of a watch queue.
func (c *Client) Queue(ctx context.Context, videoIDs []string) (Node, error) {
	return c.Post(ctx, "music/get_queue", map[string]any{"videoIds": videoIDs}, AuthNever)
}

// Durations reads the length in seconds of videos in one request; a video the
// service doesn't answer for is left out of the result.
func (c *Client) Durations(ctx context.Context, videoIDs []string) (map[string]float64, error) {
	n, err := c.Queue(ctx, videoIDs)
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for _, r := range n.Find("playlistPanelVideoRenderer") {
		if d := Duration(r.Get("lengthText").Runs()); d > 0 {
			out[r.Get("videoId").Str()] = d
		}
	}
	return out, nil
}

// Next loads the watch queue of a video and/or playlist (up next, radio, track details).
func (c *Client) Next(ctx context.Context, videoID, playlistID, params string) (Node, error) {
	b := map[string]any{
		"isAudioOnly":                   true,
		"enablePersistentPlaylistPanel": true,
		"tunerSettingValue":             "AUTOMIX_SETTING_NORMAL",
	}
	if videoID != "" {
		b["videoId"] = videoID
	}
	if playlistID != "" {
		b["playlistId"] = playlistID
	}
	if params != "" {
		b["params"] = params
	}
	return c.Post(ctx, "next", b, AuthOptional)
}

// Account reads the signed-in account's name; ErrSignedOut when the session is dead.
func (c *Client) Account(ctx context.Context) (Account, error) {
	n, err := c.Post(ctx, "account/account_menu", map[string]any{}, AuthRequired)
	if err != nil {
		return Account{}, err
	}
	h := n.First("activeAccountHeaderRenderer")
	name := source.Clean(h.Get("accountName").Runs())
	if name == "" {
		return Account{}, ErrSignedOut
	}
	return Account{Name: name, Handle: source.Clean(h.Get("channelHandle").Runs())}, nil
}

// SignedOnce sends one signed request and never a second one. It asks in
// English, whatever the system's language: the caller reads the reply's texts.
// retryAfter is the wait a refusal (429 or 403) asked for.
func (c *Client) SignedOnce(ctx context.Context, endpoint string, body map[string]any) (n Node, retryAfter time.Duration, err error) {
	if !c.SignedIn() {
		return Node{}, 0, ErrSignedOut
	}
	id := c.opts.Identity
	payload, err := json.Marshal(c.withContext(body, true, "en", id))
	if err != nil {
		return Node{}, 0, errors.New("couldn't build the request")
	}
	n, retryAfter, err = c.once(link.Once(ctx), endpoint, payload, true, AuthOptional, id)
	if err == nil && !loggedInReply(n) {
		err = ErrSignedOut
	}
	return n, retryAfter, err
}

// Ping sends one signed GET to address, as the web app tells the service what
// plays. No error quotes the address.
func (c *Client) Ping(ctx context.Context, address string) (retry time.Duration, err error) {
	if !c.SignedIn() {
		return 0, ErrSignedOut
	}
	release, err := c.lim.acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(link.Once(ctx), source.CallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, errors.New("couldn't build the request")
	}
	id := c.opts.Identity
	c.mu.Lock()
	jar := c.jar.clone()
	c.mu.Unlock()
	h := req.Header
	h.Set("User-Agent", c.opts.UserAgent)
	h.Set("Origin", origin)
	h.Set("X-Origin", origin)
	h.Set("Referer", origin+"/")
	h.Set("Cookie", jar.Header()+"; "+consentCookie)
	h.Set("Authorization", jar.authorization(c.now().Unix()))
	h.Set("X-Goog-AuthUser", strconv.Itoa(id.AuthUser))
	if id.PageID != "" {
		h.Set("X-Goog-PageId", id.PageID)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrRateLimited) {
			return 0, ErrRateLimited
		}
		return 0, errors.New("couldn't reach YouTube")
	}
	defer resp.Body.Close()
	c.absorbCookies(resp)
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return askedWait(resp.Header.Get("Retry-After")), ErrRateLimited
	case resp.StatusCode == http.StatusForbidden:
		return askedWait(resp.Header.Get("Retry-After")), HTTPError{Status: resp.StatusCode}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return 0, HTTPError{Status: resp.StatusCode}
	}
	return 0, nil
}

// Post sends one InnerTube request and decodes the reply. A 429 is retried once after
// Retry-After (at most a minute).
func (c *Client) Post(ctx context.Context, endpoint string, body map[string]any, auth Auth) (Node, error) {
	return c.post(ctx, endpoint, body, auth, c.opts.Lang)
}

func (c *Client) post(ctx context.Context, endpoint string, body map[string]any, auth Auth, lang string) (Node, error) {
	return c.postAs(ctx, endpoint, body, auth, lang, c.opts.Identity)
}

// postAs is post acting as id instead of the client's own account.
func (c *Client) postAs(ctx context.Context, endpoint string, body map[string]any, auth Auth, lang string, id Identity) (Node, error) {
	signed := false
	if auth != AuthNever {
		signed = c.SignedIn()
	}
	if auth == AuthRequired && !signed {
		return Node{}, ErrSignedOut
	}
	payload, err := json.Marshal(c.withContext(body, signed, lang, id))
	if err != nil {
		return Node{}, errors.New("couldn't build the request")
	}
	for attempt := 0; ; attempt++ {
		n, retryAfter, err := c.once(ctx, endpoint, payload, signed, auth, id)
		if err == nil || !errors.Is(err, ErrRateLimited) {
			return n, err
		}
		if attempt == 1 {
			return Node{}, err
		}
		// A browse retries soon, however long the service asks to wait.
		retryAfter = min(max(retryAfter, time.Second), maxRetryAfter)
		// a wait the caller's deadline would cut short only hides the reason
		if until, ok := ctx.Deadline(); ok && time.Until(until) < retryAfter {
			return Node{}, err
		}
		if serr := c.sleep(ctx, retryAfter); serr != nil {
			return Node{}, serr
		}
	}
}

func (c *Client) withContext(body map[string]any, signed bool, lang string, id Identity) map[string]any {
	out := make(map[string]any, len(body)+1)
	for k, v := range body {
		out[k] = v
	}
	user := map[string]any{"lockedSafetyMode": false}
	if signed && id.PageID != "" {
		user["onBehalfOfUser"] = id.PageID
	}
	out["context"] = map[string]any{
		"client": map[string]any{
			"clientName":    "WEB_REMIX",
			"clientVersion": clientVersion,
			"hl":            lang,
			"platform":      "DESKTOP",
			"userAgent":     c.opts.UserAgent,
			"originalUrl":   origin + "/",
		},
		"user":    user,
		"request": map[string]any{"useSsl": true},
	}
	return out
}

func (c *Client) once(ctx context.Context, endpoint string, payload []byte, signed bool, auth Auth, id Identity) (Node, time.Duration, error) {
	release, err := c.lim.acquire(ctx)
	if err != nil {
		return Node{}, 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(ctx, source.CallTimeout)
	defer cancel()
	u := c.base + "/youtubei/v1/" + endpoint + "?prettyPrint=false"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return Node{}, 0, errors.New("couldn't build the request")
	}
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", c.opts.UserAgent)
	h.Set("Origin", origin)
	h.Set("X-Origin", origin)
	h.Set("Referer", origin+"/")
	h.Set("X-Youtube-Client-Name", "67")
	h.Set("X-Youtube-Client-Version", clientVersion)
	cookie := consentCookie
	if signed {
		c.mu.Lock()
		jar := c.jar.clone()
		c.mu.Unlock()
		cookie = jar.Header() + "; " + consentCookie
		h.Set("Authorization", jar.authorization(c.now().Unix()))
		h.Set("X-Goog-AuthUser", strconv.Itoa(id.AuthUser))
		if id.PageID != "" {
			h.Set("X-Goog-PageId", id.PageID)
		}
	} else if visitor, _ := ctx.Value(visitorKey{}).(string); visitor != "" {
		h.Set("X-Goog-Visitor-Id", visitor)
	}
	h.Set("Cookie", cookie)

	resp, err := c.http.Do(req)
	if err != nil {
		// A url.Error quotes the URL; keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if ctx.Err() != nil {
			return Node{}, 0, ctx.Err()
		}
		if errors.Is(err, ErrRateLimited) {
			return Node{}, 0, ErrRateLimited // the transport kept it back after an earlier 429
		}
		return Node{}, 0, fmt.Errorf("couldn't reach YouTube Music: %w", err)
	}
	defer resp.Body.Close()
	if signed {
		c.absorbCookies(resp)
	}

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return Node{}, askedWait(resp.Header.Get("Retry-After")), ErrRateLimited
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		// The API refuses a session in JSON; a page is the address being
		// blocked, as with some VPNs.
		page := resp.StatusCode == http.StatusForbidden && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
		// The account menu is what a ping asks for, so a refusal there asks
		// to sign in whatever it says.
		if auth == AuthRequired && !page && (resp.StatusCode != http.StatusForbidden || endpoint == "account/account_menu" || !denied(resp)) {
			return Node{}, 0, ErrSignedOut
		}
		return Node{}, askedWait(resp.Header.Get("Retry-After")), HTTPError{Status: resp.StatusCode}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return Node{}, 0, HTTPError{Status: resp.StatusCode}
	}

	var r io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(r)
		if err != nil {
			return Node{}, 0, errors.New("YouTube Music sent a damaged reply")
		}
		defer zr.Close()
		r = zr
	}
	data, err := source.ReadCapped(r, c.maxBody)
	if err != nil {
		return Node{}, 0, fmt.Errorf("couldn't read the reply from YouTube Music: %w", err)
	}
	n, err := ParseNode(data)
	if err != nil {
		return Node{}, 0, errors.New("YouTube Music sent a reply that isn't JSON")
	}
	if auth == AuthRequired && !loggedInReply(n) {
		return Node{}, 0, ErrSignedOut
	}
	return n, 0, nil
}

// denied says a 403 is the API refusing this request to a session it accepted:
// a dead session is answered with 401 or as logged out.
func denied(resp *http.Response) bool {
	var body struct {
		Error struct {
			Status string `json:"status"`
		} `json:"error"`
	}
	var r io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(r)
		if err != nil {
			return false
		}
		defer zr.Close()
		r = zr
	}
	return json.NewDecoder(io.LimitReader(r, 64<<10)).Decode(&body) == nil && body.Error.Status == "PERMISSION_DENIED"
}

// loggedInReply reads the login flag in responseContext. A reply without
// the tracking params counts as logged out: the web app always sends them
// to a signed-in session.
func loggedInReply(n Node) bool {
	params := n.Get("responseContext", "serviceTrackingParams")
	if !params.Has() {
		return false
	}
	for _, svc := range params.Arr() {
		for _, p := range svc.Get("params").Arr() {
			if p.Get("key").Str() == "logged_in" {
				return p.Get("value").Str() == "1"
			}
		}
	}
	return true
}

// askedWait reads a Retry-After in seconds, 0 without a usable one.
func askedWait(h string) time.Duration {
	secs, err := strconv.ParseInt(strings.TrimSpace(h), 10, 64)
	if err != nil || secs < 1 {
		return 0
	}
	return time.Duration(min(secs, int64(maxReportWait/time.Second))) * time.Second
}

// absorbCookies applies Set-Cookie of a reply to the jar and reports a
// changed jar to OnCookies.
func (c *Client) absorbCookies(resp *http.Response) {
	cookies := resp.Cookies()
	c.mu.Lock()
	for _, ck := range cookies {
		d := strings.TrimPrefix(ck.Domain, ".")
		if d != "" && d != "youtube.com" && !strings.HasSuffix(d, ".youtube.com") {
			continue
		}
		if ck.MaxAge < 0 || (!ck.Expires.IsZero() && ck.Expires.Before(c.now())) {
			// Never drop the session itself on a stray expiry.
			if ck.Name != "SAPISID" && ck.Name != "__Secure-3PAPISID" && c.jar.remove(ck.Name) {
				c.dirty = true
			}
			continue
		}
		if c.jar.get(ck.Name) == ck.Value {
			continue
		}
		if c.jar.set(ck.Name, ck.Value) == nil {
			c.dirty = true
		}
	}
	header, gen := c.dueReportLocked()
	c.mu.Unlock()
	c.report(header, gen)
}

// Flush reports a changed jar now, skipping the once-a-minute limit.
func (c *Client) Flush() {
	c.mu.Lock()
	var header string
	var gen uint64
	if c.dirty && c.opts.OnCookies != nil {
		header, gen = c.takeLocked()
	}
	c.mu.Unlock()
	c.report(header, gen)
}

// dueReportLocked takes the jar when it changed and the last report is a minute old;
// a change that has to wait arms a timer, since no reply may follow.
func (c *Client) dueReportLocked() (string, uint64) {
	if !c.dirty || c.opts.OnCookies == nil {
		return "", 0
	}
	if wait := cookieNotifyEvery - c.now().Sub(c.lastNotify); wait > 0 {
		if c.held == nil {
			c.held = time.AfterFunc(wait, c.Flush)
		}
		return "", 0
	}
	return c.takeLocked()
}

func (c *Client) takeLocked() (string, uint64) {
	if c.held != nil {
		c.held.Stop()
		c.held = nil
	}
	c.dirty, c.lastNotify = false, c.now()
	c.gen++
	return c.jar.Header(), c.gen
}

// report calls OnCookies outside c.mu, skipping a jar older than one already
// reported by another goroutine.
func (c *Client) report(header string, gen uint64) {
	if header == "" {
		return
	}
	c.reportMu.Lock()
	defer c.reportMu.Unlock()
	if gen <= c.reported {
		return
	}
	c.reported = gen
	c.opts.OnCookies(header)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// limiter is a token bucket plus a cap on requests in flight. Waiting
// requests are served by priority, then in arrival order, so a page the user
// opened never queues behind a background load.
type limiter struct {
	mu       sync.Mutex
	rate     float64
	tokens   float64
	last     time.Time
	inflight int
	queue    []*waiter
	seq      uint64
	timer    *time.Timer
}

type waiter struct {
	ctx     context.Context
	prio    source.Priority
	seq     uint64
	granted bool
	ready   chan struct{}
}

// before says whether a is served ahead of b: foreground, then background,
// then prefetch.
func (a *waiter) before(b *waiter) bool {
	if a.prio != b.prio {
		return rank(a.prio) < rank(b.prio)
	}
	return a.seq < b.seq
}

func rank(p source.Priority) int {
	switch p {
	case source.PriorityForeground:
		return 0
	case source.PriorityPrefetch:
		return 2
	}
	return 1
}

func newLimiter() *limiter {
	return &limiter{rate: rateLimit, tokens: rateBurst, last: time.Now()}
}

func (l *limiter) acquire(ctx context.Context) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w := &waiter{ctx: ctx, prio: source.PriorityOf(ctx), ready: make(chan struct{})}
	l.mu.Lock()
	l.seq++
	w.seq = l.seq
	l.queue = append(l.queue, w)
	l.dispatch()
	l.mu.Unlock()
	select {
	case <-w.ready:
		return l.release, nil
	case <-ctx.Done():
		l.mu.Lock()
		if w.granted {
			l.inflight--
			l.dispatch()
		} else {
			l.queue = slices.DeleteFunc(l.queue, func(o *waiter) bool { return o == w })
		}
		l.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (l *limiter) release() {
	l.mu.Lock()
	l.inflight--
	l.dispatch()
	l.mu.Unlock()
}

// dispatch hands out slots to the best waiters while a token and a slot are
// free, else arms a timer for the next token. The caller holds l.mu.
func (l *limiter) dispatch() {
	now := time.Now()
	l.tokens = min(rateBurst, l.tokens+now.Sub(l.last).Seconds()*l.rate)
	l.last = now
	for len(l.queue) > 0 && l.inflight < maxInFlight && l.tokens >= 1 {
		best := 0
		for i, w := range l.queue {
			// a read can have become more urgent since it queued
			w.prio = source.PriorityOf(w.ctx)
			if w.before(l.queue[best]) {
				best = i
			}
		}
		w := l.queue[best]
		l.queue = slices.Delete(l.queue, best, best+1)
		l.tokens--
		l.inflight++
		w.granted = true
		close(w.ready)
	}
	if len(l.queue) == 0 || l.inflight >= maxInFlight || l.timer != nil {
		return
	}
	wait := time.Duration((1 - l.tokens) / l.rate * float64(time.Second))
	l.timer = time.AfterFunc(wait, func() {
		l.mu.Lock()
		l.timer = nil
		l.dispatch()
		l.mu.Unlock()
	})
}
