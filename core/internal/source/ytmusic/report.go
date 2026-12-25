package ytmusic

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/innertube"
)

var _ source.PlayReporter = (*Source)(nil)

const (
	// The two addresses a player reply may name, on these hosts only.
	playbackPath  = "/api/stats/playback"
	watchtimePath = "/api/stats/watchtime"
	cpnAlphabet   = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
)

var reportHosts = map[string]bool{"s.youtube.com": true, "music.youtube.com": true}

// OpenPlayReport asks for the play's own tracking addresses with the
// library's account and reports its start.
func (s *Source) OpenPlayReport(ctx context.Context, trackID string) (source.PlayReport, error) {
	// A session refused before, or an account that can't be told for certain,
	// gets nothing: the play would land on another account and stay there.
	if page, set := s.lib.Config[configAccountPage]; set && page != "" {
		if p, ok := page.(string); !ok || !innertube.ValidPageID(p) {
			return nil, &source.ReportError{Failure: source.ReportDropped, Reason: "the account isn't certain"}
		}
	}
	if s.refused.Load() {
		return nil, &source.ReportError{Failure: source.ReportSignedOut, Reason: "signed out"}
	}
	n, retryAfter, err := s.client.SignedOnce(ctx, "player", map[string]any{
		"videoId": trackID,
		// The web app's signature timestamp is the day since 1970.
		"playbackContext": map[string]any{"contentPlaybackContext": map[string]any{"signatureTimestamp": time.Now().Unix()/86400 - 1}},
	})
	if err != nil {
		return nil, reportError(err, retryAfter)
	}
	status := n.Get("playabilityStatus")
	if st := status.Get("status").Str(); st != "OK" {
		return nil, playabilityError(st, status.Get("reason").Str())
	}
	playback, ok1 := s.trackingURL(n.Get("playbackTracking", "videostatsPlaybackUrl", "baseUrl").Str(), playbackPath)
	watchtime, ok2 := s.trackingURL(n.Get("playbackTracking", "videostatsWatchtimeUrl", "baseUrl").Str(), watchtimePath)
	if !ok1 || !ok2 {
		return nil, &source.ReportError{Failure: source.ReportNoTracking, Reason: "no tracking addresses"}
	}
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	for i, b := range random {
		random[i] = cpnAlphabet[int(b)%len(cpnAlphabet)]
	}
	r := &playReport{source: s, watchtime: watchtime, cpn: string(random)}
	if err := r.ping(ctx, playback, nil); err != nil {
		return nil, err
	}
	return r, nil
}

// trackingURL checks an address from a reply before the session is sent to
// it. A test or harness base stands in for both hosts.
func (s *Source) trackingURL(raw, path string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !reportHosts[u.Hostname()] || u.Path != path {
		return nil, false
	}
	if s.base != nil {
		u.Scheme, u.Host = s.base.Scheme, s.base.Host
	}
	return u, true
}

type playReport struct {
	source    *Source
	watchtime *url.URL
	cpn       string
}

func (r *playReport) ping(ctx context.Context, address *url.URL, extra url.Values) error {
	u := *address
	q := u.Query()
	q.Set("ver", "2")
	q.Set("c", "WEB_REMIX")
	q.Set("cpn", r.cpn)
	for k, v := range extra {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	if retryAfter, err := r.source.client.Ping(ctx, u.String()); err != nil {
		return reportError(err, retryAfter)
	}
	return nil
}

// Heard implements source.PlayReport.
func (r *playReport) Heard(ctx context.Context, stretches []source.Stretch, final bool) error {
	if len(stretches) == 0 {
		return nil
	}
	// Cut to milliseconds, never rounded up.
	seconds := func(v float64) string { return strconv.FormatFloat(float64(int64(v*1000))/1000, 'f', -1, 64) }
	from, to := make([]string, len(stretches)), make([]string, len(stretches))
	for i, s := range stretches {
		from[i], to[i] = seconds(s.From), seconds(s.To)
	}
	extra := url.Values{"st": {strings.Join(from, ",")}, "et": {strings.Join(to, ",")}}
	if final {
		extra.Set("final", "1")
	}
	return r.ping(ctx, r.watchtime, extra)
}

func reportError(err error, retryAfter time.Duration) error {
	e := &source.ReportError{Failure: source.ReportDropped, RetryAfter: retryAfter, Reason: "the request failed"}
	var status innertube.HTTPError
	switch {
	case errors.Is(err, innertube.ErrRateLimited):
		e.Failure, e.Reason = source.ReportRefused, "too many requests"
	case errors.Is(err, innertube.ErrSignedOut):
		e.Failure, e.Reason = source.ReportSignedOut, "signed out"
	case errors.As(err, &status) && status.Status == http.StatusForbidden:
		e.Failure, e.Reason = source.ReportRefused, "refused"
	case errors.As(err, &status) && status.Status == http.StatusUnauthorized:
		e.Failure, e.Reason = source.ReportSignedOut, "signed out"
	}
	return e
}

func playabilityError(status, reason string) error {
	e := &source.ReportError{Failure: source.ReportDropped, Reason: "the track isn't playable"}
	lower := strings.ToLower(reason)
	switch {
	case strings.Contains(lower, "not a bot"):
		e.Failure, e.Reason = source.ReportDistrusted, "bot check"
	case strings.Contains(lower, "needs to be reloaded"):
		e.Failure, e.Reason = source.ReportDistrusted, "the page needs to be reloaded"
	case strings.Contains(lower, "content isn't available") || strings.Contains(lower, "content isn’t available"):
		e.Failure, e.Reason = source.ReportUnavailable, "content unavailable to the account"
	case status == "LOGIN_REQUIRED" && strings.Contains(lower, "sign in to confirm your age"):
	case status == "LOGIN_REQUIRED":
		e.Failure, e.Reason = source.ReportSignedOut, "sign-in required"
	}
	return e
}
