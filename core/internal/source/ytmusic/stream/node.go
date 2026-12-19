package stream

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// googlevideo names the node that serves a file in the URL's host and lists
// the others in mn. A node can be missing from DNS, such as a cache inside one
// provider's network, or not answer; then every request for the URL fails. The
// signature doesn't cover the host, so another listed node serves the same URL.
var (
	nodeHost = regexp.MustCompile(`^(rr?[0-9]+---)(sn-[a-z0-9]+(?:-[a-z0-9]+)*)\.googlevideo\.com$`)
	nodeName = regexp.MustCompile(`^sn-[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

// otherNode returns f on the first node its URL lists that is neither the one
// it uses nor in skip, and the name of the node f uses. ok is false when the
// URL isn't on a node or lists no other.
func otherNode(f Format, skip []string) (next Format, from string, ok bool) {
	u, err := url.Parse(f.URL)
	if err != nil {
		return f, "", false
	}
	m := nodeHost.FindStringSubmatch(strings.ToLower(u.Hostname()))
	if m == nil {
		return f, "", false
	}
	for _, n := range strings.Split(u.Query().Get("mn"), ",") {
		if n == m[2] || slices.Contains(skip, n) || !nodeName.MatchString(n) {
			continue
		}
		u.Host = m[1] + n + ".googlevideo.com"
		next = f
		next.URL = u.String()
		return next, m[2], true
	}
	return f, m[2], false
}

// rehost replaces a cached URL that didn't work with another of the same file.
func (r *Resolver) rehost(videoID string, prefer Prefer, stale, fresh string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range []lane{shared, playing, download} {
		key := cacheKey{videoID, prefer, l}
		if c, ok := r.cache[key]; ok && c.f.URL == stale {
			c.f.URL = fresh
			r.cache[key] = c
		}
	}
}
