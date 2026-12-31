// Package sponsorblock asks SponsorBlock (https://sponsor.ajay.app) which
// parts of a music video have no music. Its data is licensed CC BY-NC-SA 4.0.
package sponsorblock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"golang.org/x/sync/singleflight"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Service is the public server.
const Service = "https://sponsor.ajay.app"

const (
	category = "music_offtopic"
	timeout  = 10 * time.Second
	// keep is how long an answer is used before it is asked again.
	keep = 24 * time.Hour
	// retryAfter is how long a failed request isn't repeated.
	retryAfter  = 10 * time.Minute
	maxReply    = 2 << 20
	maxSegments = 64
	maxSeconds  = 24 * 3600
)

var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// Segment is a part without music, in seconds. VideoDuration is how long the
// video was when the part was marked, 0 when unknown.
type Segment struct {
	Start         float64 `json:"start"`
	End           float64 `json:"end"`
	VideoDuration float64 `json:"videoDuration,omitempty"`
}

// answer is what one request told about every video of a hash prefix.
type answer struct {
	At     time.Time            `json:"at"`
	Videos map[string][]Segment `json:"videos"`
}

// Client asks the service and remembers its answers in a directory.
type Client struct {
	base, dir, agent string
	http             *http.Client
	now              func() time.Time

	// asking joins the callers that want the same prefix.
	asking singleflight.Group
	mu     sync.Mutex
	failed time.Time
}

// New returns a client of the server at base that caches in dir.
func New(base, dir, userAgent string) *Client {
	return &Client{base: base, dir: dir, agent: userAgent, now: time.Now,
		http: &http.Client{Timeout: timeout, CheckRedirect: source.SameOrigin}}
}

// prefix is all the service is told about a video.
func prefix(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:2])
}

// Segments returns the parts of the video without music.
func (c *Client) Segments(ctx context.Context, id string) ([]Segment, error) {
	if !videoID.MatchString(id) {
		return nil, errors.New("not a video id")
	}
	p := prefix(id)
	path := filepath.Join(c.dir, p+".json")
	if a, ok := c.cached(path); ok {
		return a.Videos[id], nil
	}
	// The request is shared, so it outlives a caller that gives up; the
	// client's timeout bounds it.
	shared := context.WithoutCancel(ctx)
	ch := c.asking.DoChan(p, func() (any, error) { return c.fetch(shared, p, path) })
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.(map[string][]Segment)[id], nil
	}
}

// Known returns the parts from an answer already on this device, however old,
// and asks nobody.
func (c *Client) Known(id string) []Segment {
	if !videoID.MatchString(id) {
		return nil
	}
	a, _ := c.read(filepath.Join(c.dir, prefix(id)+".json"))
	return a.Videos[id]
}

func (c *Client) read(path string) (answer, bool) {
	var a answer
	data, err := os.ReadFile(path)
	return a, err == nil && json.Unmarshal(data, &a) == nil
}

func (c *Client) cached(path string) (answer, bool) {
	a, ok := c.read(path)
	return a, ok && c.now().Sub(a.At) < keep
}

func (c *Client) fetch(ctx context.Context, p, path string) (map[string][]Segment, error) {
	// Another request may have answered since the caller looked.
	if a, ok := c.cached(path); ok {
		return a.Videos, nil
	}
	c.mu.Lock()
	failed := c.failed
	c.mu.Unlock()
	if c.now().Sub(failed) < retryAfter {
		return nil, errors.New("SponsorBlock failed a moment ago")
	}
	videos, err := c.ask(ctx, p)
	if err != nil {
		c.mu.Lock()
		c.failed = c.now()
		c.mu.Unlock()
		return nil, fmt.Errorf("SponsorBlock: %w", err)
	}
	if err := c.save(path, answer{c.now(), videos}); err != nil {
		log.Debugf("sponsorblock: cache: %v", err)
	}
	return videos, nil
}

func (c *Client) save(path string, a answer) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return atomicfile.WriteFile(path, data, 0o600)
}

func (c *Client) ask(ctx context.Context, p string) (map[string][]Segment, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.base+"/api/skipSegments/"+p+"?actionType=skip&category="+category+"&service=YouTube", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.agent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound: // nothing is marked for this prefix
		return map[string][]Segment{}, nil
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("it answered %d", resp.StatusCode)
	}
	body, err := source.ReadCapped(resp.Body, maxReply)
	if err != nil {
		return nil, err
	}
	var reply []struct {
		VideoID  string `json:"videoID"`
		Segments []struct {
			Segment       []float64 `json:"segment"`
			Category      string    `json:"category"`
			ActionType    string    `json:"actionType"`
			VideoDuration float64   `json:"videoDuration"`
		} `json:"segments"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return nil, errors.New("it answered something unexpected")
	}
	out := map[string][]Segment{}
	for _, v := range reply {
		if !videoID.MatchString(v.VideoID) {
			continue
		}
		for _, s := range v.Segments {
			if s.Category != category || s.ActionType != "skip" || len(s.Segment) != 2 || len(out[v.VideoID]) >= maxSegments {
				continue
			}
			from, to := s.Segment[0], s.Segment[1]
			if from >= 0 && to > from && to <= maxSeconds {
				out[v.VideoID] = append(out[v.VideoID], Segment{from, to, min(max(s.VideoDuration, 0), maxSeconds)})
			}
		}
	}
	return out, nil
}
