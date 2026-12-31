// Package similarartists asks ListenBrainz which artists are listened to with
// a given one, and keeps the answers on disk.
package similarartists

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Similar is an artist like the one asked about. Score is above 0 and at most
// 1, which is the closest one.
type Similar struct {
	Name  string  `json:"name"`
	MBID  string  `json:"mbid"`
	Score float64 `json:"score"`
}

// ListenBrainz allows one request a second:
// https://listenbrainz.readthedocs.io/en/latest/users/api/index.html
const gap = time.Second

const (
	// endpoint is in the experimental part of ListenBrainz and may change.
	endpoint  = "https://labs.api.listenbrainz.org/similar-artists/json"
	algorithm = "session_based_days_7500_session_300_contribution_5_threshold_10_limit_100_filter_True_skip_30"

	keep         = 30 * 24 * time.Hour
	callTimeout  = 10 * time.Second
	maxReply     = 1 << 20
	maxArtists   = 100
	maxName      = 256
	maxScore     = 1e12
	maxEntries   = 1000
	firstBackoff = 30 * time.Second
	maxBackoff   = time.Hour
)

// ErrBackingOff means a service failed lately and isn't asked for now.
var ErrBackingOff = fmt.Errorf("similar artists: waiting after a failed request: %w", source.ErrBusy)

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Config struct {
	// Dir holds the cached answers.
	Dir     string
	Version string
	// Enabled says whether anything may be asked online.
	Enabled func() bool
	// MBID looks an artist's MusicBrainz id up by name, "" when there is no
	// sure match. It keeps to MusicBrainz' own rate limit.
	MBID func(ctx context.Context, name string) (string, error)
	// Transport replaces the network in tests.
	Transport http.RoundTripper
}

type Client struct {
	cfg        Config
	http       *http.Client
	maxEntries int
	// turn is held by the one caller that may go online; it guards the rest.
	turn       chan struct{}
	next       time.Time
	lb, lookup backoff
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: callTimeout, Transport: cfg.Transport}, maxEntries: maxEntries, turn: make(chan struct{}, 1)}
}

type backoff struct {
	until time.Time
	last  time.Duration
}

// fail holds requests back, longer each time in a row, or as long as asked.
func (b *backoff) fail(asked time.Duration) {
	b.last = min(max(2*b.last, firstBackoff), maxBackoff)
	b.until = time.Now().Add(max(b.last, asked))
}

func (b *backoff) waiting() bool { return time.Now().Before(b.until) }

type entry struct {
	At      int64     `json:"at"`
	Artists []Similar `json:"artists"`
}

// SimilarArtists returns the artists like the one with mbid, or like name when
// mbid is empty, the closest first. Answers, empty ones too, are kept for 30
// days. While switched off it returns nothing and asks nobody.
func (c *Client) SimilarArtists(ctx context.Context, name, mbid string) ([]Similar, error) {
	if !c.cfg.Enabled() {
		return nil, nil
	}
	name = strings.TrimSpace(source.Clean(name))
	mbid = strings.ToLower(mbid)
	var key string
	switch {
	case uuid.MatchString(mbid):
		key = "id-" + mbid
	case name == "" || utf8.RuneCountInString(name) > maxName:
		return nil, nil
	default:
		mbid = ""
		key = fmt.Sprintf("name-%x", sha256.Sum256([]byte(strings.ToLower(name))))[:40]
	}
	if e, ok := c.load(key); ok {
		return e, nil
	}
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// The switch may have gone off while waiting.
	if !c.cfg.Enabled() {
		return nil, nil
	}
	// Another caller may have asked the same meanwhile.
	if e, ok := c.load(key); ok {
		return e, nil
	}
	if mbid == "" {
		if c.cfg.MBID == nil {
			return nil, nil
		}
		id, err := c.id(ctx, name)
		// Switched off during the lookup, its answer says nothing.
		if !c.cfg.Enabled() {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if id == "" {
			c.save(key, nil)
			return nil, nil
		}
		if e, ok := c.load("id-" + id); ok {
			c.save(key, e)
			return e, nil
		}
		mbid = id
	}
	found, err := c.fetch(ctx, mbid)
	if err != nil || found == nil {
		return nil, err
	}
	c.save("id-"+mbid, found)
	if key != "id-"+mbid {
		c.save(key, found)
	}
	return found, nil
}

func (c *Client) id(ctx context.Context, name string) (string, error) {
	if c.lookup.waiting() {
		return "", ErrBackingOff
	}
	id, err := c.cfg.MBID(ctx, name)
	if err != nil {
		// A busy MusicBrainz is held back where it is asked.
		if ctx.Err() == nil && !errors.Is(err, source.ErrBusy) {
			c.lookup.fail(0)
		}
		return "", err
	}
	c.lookup = backoff{}
	if id = strings.ToLower(id); !uuid.MatchString(id) {
		return "", nil
	}
	return id, nil
}

// fetch asks ListenBrainz. It returns nil and no error only when the switch
// went off while waiting.
func (c *Client) fetch(ctx context.Context, mbid string) ([]Similar, error) {
	if c.lb.waiting() {
		return nil, ErrBackingOff
	}
	select {
	case <-time.After(time.Until(c.next)):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if !c.cfg.Enabled() {
		return nil, nil
	}
	c.next = time.Now().Add(gap)
	body, asked, err := c.get(ctx, endpoint+"?"+url.Values{"artist_mbids": {mbid}, "algorithm": {algorithm}}.Encode())
	var raw []json.RawMessage
	if err == nil {
		err = json.Unmarshal(body, &raw)
	}
	if err != nil {
		if ctx.Err() == nil {
			c.lb.fail(asked)
		}
		return nil, fmt.Errorf("similar artists: %w", err)
	}
	c.lb = backoff{}
	return read(raw, mbid), nil
}

// get returns the reply, or with an error how long the server asked to wait.
func (c *Client) get(ctx context.Context, u string) (body []byte, asked time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	version := cmp.Or(c.cfg.Version, "dev")
	req.Header.Set("User-Agent", "dmusic/"+version)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// Its text has the address with the artist's id.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		failed := fmt.Errorf("HTTP %d", resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			failed = fmt.Errorf("HTTP %d: %w", resp.StatusCode, source.ErrBusy)
		}
		headers := []string{"Retry-After"}
		if resp.StatusCode == http.StatusTooManyRequests {
			headers = append(headers, "X-RateLimit-Reset-In")
		}
		for _, h := range headers {
			if n, err := strconv.ParseInt(resp.Header.Get(h), 10, 64); err == nil && n > 0 {
				// Clamped before multiplying, which would overflow.
				return nil, time.Duration(min(n, int64(maxBackoff/time.Second))) * time.Second, failed
			}
		}
		return nil, 0, failed
	}
	body, err = source.ReadCapped(resp.Body, maxReply)
	return body, 0, err
}

// read keeps the entries that are what they should be, without the artist
// asked about, scaled so that the closest scores 1. It never returns nil.
func read(raw []json.RawMessage, seed string) []Similar {
	out := []Similar{}
	for _, r := range raw {
		var v struct {
			MBID  string  `json:"artist_mbid"`
			Name  string  `json:"name"`
			Score float64 `json:"score"`
		}
		if json.Unmarshal(r, &v) != nil {
			continue
		}
		s := Similar{Name: strings.TrimSpace(source.Clean(v.Name)), MBID: v.MBID, Score: v.Score}
		if !uuid.MatchString(s.MBID) || s.MBID == seed || s.Name == "" || utf8.RuneCountInString(s.Name) > maxName || !(s.Score > 0 && s.Score <= maxScore) {
			continue
		}
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(a, b Similar) int { return cmp.Compare(b.Score, a.Score) })
	seen := map[string]bool{}
	out = slices.DeleteFunc(out, func(s Similar) bool {
		again := seen[s.MBID]
		seen[s.MBID] = true
		return again
	})
	out = out[:min(len(out), maxArtists)]
	if len(out) > 0 {
		top := out[0].Score
		for i := range out {
			out[i].Score /= top
		}
	}
	return out
}

func (c *Client) load(key string) ([]Similar, bool) {
	f, err := os.Open(filepath.Join(c.cfg.Dir, key+".json"))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := source.ReadCapped(f, maxReply)
	var e entry
	if err != nil || json.Unmarshal(data, &e) != nil {
		return nil, false
	}
	age := time.Since(time.Unix(e.At, 0))
	return e.Artists, age >= 0 && age < keep
}

// save keeps an answer; a failure only means asking again.
func (c *Client) save(key string, artists []Similar) {
	data, err := json.Marshal(entry{At: time.Now().Unix(), Artists: artists})
	if err == nil {
		err = os.MkdirAll(c.cfg.Dir, 0o700)
	}
	if err == nil {
		err = atomicfile.WriteFile(filepath.Join(c.cfg.Dir, key+".json"), data, 0o600)
	}
	if err != nil {
		log.Warnf("similar artists: keep an answer: %v", err)
		return
	}
	c.evict()
}

// evict drops the oldest answers past maxEntries.
func (c *Client) evict() {
	files, err := os.ReadDir(c.cfg.Dir)
	if err != nil || len(files) <= c.maxEntries {
		return
	}
	type file struct {
		name string
		at   time.Time
	}
	all := make([]file, 0, len(files))
	for _, f := range files {
		if info, err := f.Info(); err == nil {
			all = append(all, file{f.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b file) int { return a.at.Compare(b.at) })
	for _, f := range all[:max(len(all)-c.maxEntries, 0)] {
		if err := os.Remove(filepath.Join(c.cfg.Dir, f.name)); err != nil {
			log.Warnf("similar artists: %v", err)
			return
		}
	}
}
