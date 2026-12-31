package stream

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	visitorMaxAge = 24 * time.Hour
	// withoutMaxAge is how long requests go without a visitor after the
	// service refused one.
	withoutMaxAge     = time.Hour
	visitorTimeout    = 10 * time.Second
	visitorPageLimit  = 4 << 20
	visitorPageTimout = 15 * time.Second
	browserUserAgent  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36"
)

// visitorStore keeps an anonymous visitor session. YouTube buckets visitors
// and some get URLs that stop after a MiB; a refused probe rotates it.
type visitorStore struct {
	mu      sync.Mutex
	data    string
	created time.Time
	// without is when requests started to go without a visitor; zero when
	// they carry one.
	without time.Time
	// network is where the session was made; it is worth nothing elsewhere.
	network context.Context
}

// get returns the current session, fetching one when there is none or it is
// a day old. The lock is held while fetching so concurrent callers share it.
// It is "" when the service refused the last one or gives none: the player
// answers such a request too, and yt-dlp sends the same when it has none.
func (v *visitorStore) get(ctx context.Context, r *Resolver) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := r.conn.now()
	if n := r.conn.current(); n != v.network {
		v.network, v.data, v.without = n, "", time.Time{}
	}
	if !v.without.IsZero() && now.Sub(v.without) < withoutMaxAge {
		return "", nil
	}
	if v.data != "" && now.Sub(v.created) < visitorMaxAge {
		return v.data, nil
	}
	data, err := r.fetchVisitor(ctx)
	switch {
	case isHeld(err):
		return "", err // nothing was asked, so nothing was refused
	case source.ConnectionRefused(err), errors.Is(err, errNoVisitor):
		v.data, v.without = "", now
		return "", nil
	case err != nil:
		return "", err
	}
	v.data, v.created, v.without = data, now, time.Time{}
	return data, nil
}

// forgo goes without a visitor after data, the current one, was refused.
func (v *visitorStore) forgo(data string, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if data != "" && v.data == data {
		v.data, v.without = "", now
	}
}

// rotate drops data if it is still the current session.
func (v *visitorStore) rotate(data string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data == data {
		v.data, v.without = "", time.Time{}
	}
}

var errNoVisitor = errors.New("no visitor data from the service")

func (r *Resolver) fetchVisitor(ctx context.Context) (string, error) {
	text, err := r.getText(ctx, r.origin+"/sw.js_data", visitorTimeout, maxPlayerBody)
	if err == nil {
		if v := parseSWData(text); v != "" {
			return v, nil
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if source.ConnectionRefused(err) || isHeld(err) {
		return "", err
	}
	page, perr := r.getText(ctx, r.origin+"/", visitorPageTimout, visitorPageLimit)
	if perr != nil {
		return "", perr
	}
	if v := parsePageVisitor(page); v != "" {
		return v, nil
	}
	return "", errNoVisitor
}

func (r *Resolver) getText(ctx context.Context, target string, timeout time.Duration, limit int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUserAgent)
	resp, err := r.do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", tooManyRequests(resp)
	}
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("the service answered " + http.StatusText(resp.StatusCode))
	}
	b, err := source.ReadCapped(resp.Body, limit)
	if err != nil {
		return "", &networkError{err}
	}
	return string(b), nil
}

// parseSWData reads the visitor token from sw.js_data: ")]}'" and JSON, the
// token at [0][2][0][0][13] or, when that moves, the first string shaped like
// one (base64url protobuf starting "Cg").
func parseSWData(text string) string {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), ")]}'"))
	var doc any
	if json.Unmarshal([]byte(text), &doc) != nil {
		return ""
	}
	if s, ok := at(doc, 0, 2, 0, 0, 13).(string); ok && looksLikeVisitor(s) {
		return s
	}
	return findVisitor(doc, 0)
}

func at(v any, path ...int) any {
	for _, i := range path {
		a, ok := v.([]any)
		if !ok || i >= len(a) {
			return nil
		}
		v = a[i]
	}
	return v
}

func findVisitor(v any, depth int) string {
	if depth > 12 {
		return ""
	}
	switch t := v.(type) {
	case string:
		if looksLikeVisitor(t) {
			return t
		}
	case []any:
		for _, e := range t {
			if s := findVisitor(e, depth+1); s != "" {
				return s
			}
		}
	case map[string]any:
		for _, e := range t {
			if s := findVisitor(e, depth+1); s != "" {
				return s
			}
		}
	}
	return ""
}

// parsePageVisitor reads "VISITOR_DATA":"…" out of the home page.
func parsePageVisitor(html string) string {
	const key = `"VISITOR_DATA":"`
	i := strings.Index(html, key)
	if i < 0 {
		return ""
	}
	rest := html[i+len(key):]
	j := strings.IndexByte(rest, '"')
	if j < 0 || !looksLikeVisitor(rest[:j]) {
		return ""
	}
	return rest[:j]
}

func looksLikeVisitor(s string) bool {
	if len(s) < 20 || len(s) > 512 || !strings.HasPrefix(s, "Cg") {
		return false
	}
	for _, c := range []byte(s) {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_%=", c) >= 0
		if !ok {
			return false
		}
	}
	return true
}
