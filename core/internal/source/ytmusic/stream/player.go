package stream

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// num is a JSON number that InnerTube may send as a string.
type num int64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		f, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil {
			return nil // a field of an unexpected type is absent, not fatal
		}
		v = int64(f)
	}
	*n = num(v)
	return nil
}

type rawFormat struct {
	Itag            int      `json:"itag"`
	URL             string   `json:"url"`
	MimeType        string   `json:"mimeType"`
	Bitrate         num      `json:"bitrate"`
	AverageBitrate  num      `json:"averageBitrate"`
	ContentLength   num      `json:"contentLength"`
	ApproxDuration  num      `json:"approxDurationMs"`
	AudioSampleRate num      `json:"audioSampleRate"`
	LoudnessDb      *float64 `json:"loudnessDb"`
	IsDrc           bool     `json:"isDrc"`
	DrmFamilies     []any    `json:"drmFamilies"`
	Cipher          string   `json:"signatureCipher"`
	AudioTrack      *struct {
		DisplayName    string `json:"displayName"`
		AudioIsDefault bool   `json:"audioIsDefault"`
	} `json:"audioTrack"`
}

type playerResponse struct {
	Playability struct {
		Status        string `json:"status"`
		Reason        string `json:"reason"`
		LegacyAgeGate *num   `json:"desktopLegacyAgeGateReason"`
		ErrorScreen   struct {
			Renderer struct {
				Reason struct {
					SimpleText string `json:"simpleText"`
				} `json:"reason"`
			} `json:"playerErrorMessageRenderer"`
		} `json:"errorScreen"`
	} `json:"playabilityStatus"`
	VideoDetails struct {
		VideoID       string `json:"videoId"`
		LengthSeconds num    `json:"lengthSeconds"`
	} `json:"videoDetails"`
	StreamingData *struct {
		ExpiresInSeconds num         `json:"expiresInSeconds"`
		AdaptiveFormats  []rawFormat `json:"adaptiveFormats"`
	} `json:"streamingData"`
	PlayerConfig struct {
		AudioConfig struct {
			LoudnessDb           *float64 `json:"loudnessDb"`
			PerceptualLoudnessDb *float64 `json:"perceptualLoudnessDb"`
			LoudnessTargetLkfs   *float64 `json:"loudnessTargetLkfs"`
		} `json:"audioConfig"`
	} `json:"playerConfig"`
}

// audioFormat is a format whose URL plays as it is.
type audioFormat struct {
	itag       int
	url        string
	container  string
	codec      string
	bitrate    int
	sampleRate int
	length     int64
	duration   float64
	loudness   *float64
	expires    time.Time
	drc        bool
	langPref   int
	userAgent  string
}

type playerInfo struct{ formats []audioFormat }

// Nominal bitrates of the audio itags for when the response has none.
var nominalBitrate = map[int]int{774: 256_000, 251: 160_000, 250: 70_000, 249: 50_000, 141: 256_000, 140: 128_000, 139: 48_000}

// parsePlayer reads a player response into the audio formats a player can
// use as is. Formats that need the player script (a signature cipher or an n
// challenge) are left out.
func parsePlayer(body []byte, videoID string, now time.Time) (*playerInfo, error) {
	var pr playerResponse
	if err := json.Unmarshal(body, &pr); err != nil {
		return nil, errors.New("the player answered something that is not JSON")
	}
	if err := checkPlayability(&pr); err != nil {
		return nil, err
	}
	if got := pr.VideoDetails.VideoID; got != "" && got != videoID {
		return nil, fmt.Errorf("%w: it answered for another video", errBlocked)
	}
	if pr.StreamingData == nil {
		return nil, errors.New("the player response has no streaming data")
	}
	lifetime := defaultLifetime
	if s := pr.StreamingData.ExpiresInSeconds; s > 0 && s < 24*3600*7 {
		lifetime = time.Duration(s) * time.Second
	}
	track := trackLoudness(&pr)
	info := &playerInfo{}
	for _, rf := range pr.StreamingData.AdaptiveFormats {
		if af, ok := rf.audio(now.Add(lifetime), track); ok {
			info.formats = append(info.formats, af)
		}
	}
	if len(info.formats) == 0 {
		return nil, errors.New("the player offered no audio that plays without its script")
	}
	return info, nil
}

func trackLoudness(pr *playerResponse) *float64 {
	ac := pr.PlayerConfig.AudioConfig
	if ac.LoudnessDb != nil {
		return ac.LoudnessDb
	}
	if ac.PerceptualLoudnessDb == nil {
		return nil
	}
	target := -14.0
	if ac.LoudnessTargetLkfs != nil {
		target = *ac.LoudnessTargetLkfs
	}
	v := *ac.PerceptualLoudnessDb - target
	return &v
}

var unavailableWords = []string{"unavailable", "private", "removed", "country", "copyright", "terminated", "members", "no longer"}

func checkPlayability(pr *playerResponse) error {
	p := pr.Playability
	switch p.Status {
	case "OK":
		return nil
	case "":
		return errors.New("the player response has no playability status")
	}
	reason := p.Reason
	if reason == "" {
		reason = p.ErrorScreen.Renderer.Reason.SimpleText
	}
	lower := strings.ToLower(reason)
	if ageGated(p.Status, lower, p.LegacyAgeGate != nil) {
		return fmt.Errorf("%w: %s", source.ErrAgeRestricted, shorten(reason))
	}
	// What an anonymous session gets for too many videos; it passes.
	if strings.Contains(lower, "available, try again later") {
		return &refused{code: source.ErrTooManyRequests, reason: shorten(reason)}
	}
	unavailable := p.Status == "ERROR" || p.Status == "LIVE_STREAM_OFFLINE"
	for _, w := range unavailableWords {
		if (p.Status == "UNPLAYABLE" || p.Status == "LOGIN_REQUIRED") && strings.Contains(lower, w) {
			unavailable = true
		}
	}
	if unavailable {
		return fmt.Errorf("%w: %s", ErrUnavailable, shorten(reason))
	}
	if saysBot(lower) {
		return &refused{code: source.ErrBotCheck, reason: shorten(reason)}
	}
	said := shorten(p.Status)
	if text := shorten(reason); text != "" {
		said += ": " + text
	}
	if p.Status == "LOGIN_REQUIRED" {
		return fmt.Errorf("%w (%s)", errBlocked, said)
	}
	return fmt.Errorf("the video can't be played (%s)", said)
}

// saysBot recognizes "Sign in to confirm you're not a bot", whichever
// apostrophe it comes with.
func saysBot(lower string) bool { return strings.Contains(lower, "not a bot") }

// ageGated is an anonymous session refused for the viewer's age. The player
// is asked in English, so the reason can be matched. No anonymous client
// gets past it, yt-dlp included.
func ageGated(status, lowerReason string, legacyGate bool) bool {
	switch status {
	case "AGE_CHECK_REQUIRED", "AGE_VERIFICATION_REQUIRED":
		return true
	case "LOGIN_REQUIRED":
		return legacyGate || strings.Contains(lowerReason, "confirm your age")
	}
	return false
}

// longWord is where a word counts as an id or a token; no English word in the
// service's messages comes near it.
const longWord = 20

// shorten makes a message of the service or yt-dlp fit for an error: cleaned,
// cut before the first word that may be a URL, a path, an address or a token,
// and at most 120 characters.
func shorten(s string) string {
	var words []string
	for _, w := range strings.Fields(source.Clean(s)) {
		bare := strings.TrimLeft(w, `'"([<`)
		if strings.ContainsAny(w, `=@\`) || strings.Contains(w, "://") || strings.HasPrefix(bare, "/") || strings.HasPrefix(bare, "~") ||
			strings.HasPrefix(bare, "www.") || utf8.RuneCountInString(w) >= longWord {
			break
		}
		words = append(words, w)
	}
	s = strings.TrimRight(strings.Join(words, " "), " :;,")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	return s
}

// audio converts a format when it is audio-only, has a plain URL and no DRM.
func (rf rawFormat) audio(defaultExpiry time.Time, track *float64) (audioFormat, bool) {
	if !strings.HasPrefix(rf.MimeType, "audio/") || rf.URL == "" || rf.Cipher != "" || len(rf.DrmFamilies) > 0 {
		return audioFormat{}, false
	}
	u, err := url.Parse(rf.URL)
	if err != nil || u.Query().Has("n") {
		return audioFormat{}, false
	}
	container, codec := classify(rf.MimeType)
	if container == "" {
		return audioFormat{}, false
	}
	q := u.Query()
	af := audioFormat{
		itag:       rf.Itag,
		url:        rf.URL,
		container:  container,
		codec:      codec,
		bitrate:    int(max(rf.AverageBitrate, rf.Bitrate)),
		sampleRate: int(rf.AudioSampleRate),
		length:     int64(rf.ContentLength),
		expires:    defaultExpiry,
		drc:        rf.IsDrc,
		loudness:   track,
		userAgent:  clientUserAgent,
	}
	if af.bitrate == 0 {
		af.bitrate = nominalBitrate[rf.Itag]
	}
	if af.length == 0 {
		af.length, _ = strconv.ParseInt(q.Get("clen"), 10, 64)
	}
	switch {
	case rf.ApproxDuration > 0:
		af.duration = float64(rf.ApproxDuration) / 1000
	default:
		af.duration, _ = strconv.ParseFloat(q.Get("dur"), 64)
	}
	if rf.LoudnessDb != nil {
		af.loudness = rf.LoudnessDb
	}
	if e, err := strconv.ParseInt(q.Get("expire"), 10, 64); err == nil && e > 0 {
		af.expires = time.Unix(e, 0)
	}
	if t := rf.AudioTrack; t != nil {
		name := strings.ToLower(t.DisplayName)
		switch {
		case strings.Contains(name, "descriptive"):
			af.langPref = -10
		case strings.Contains(name, "original"):
			af.langPref = 10
		case t.AudioIsDefault:
			af.langPref = 5
		default:
			af.langPref = -1
		}
	} else {
		af.langPref = -1
	}
	return af, true
}

// classify names the container and codec of a mime type like
// `audio/webm; codecs="opus"`; both are empty for what the app can't read.
func classify(mime string) (container, codec string) {
	lower := strings.ToLower(mime)
	switch {
	case strings.HasPrefix(lower, "audio/webm") && strings.Contains(lower, "opus"):
		return "webm", "opus"
	case strings.HasPrefix(lower, "audio/mp4") && strings.Contains(lower, "mp4a"):
		return "m4a", "aac"
	}
	return "", ""
}

// pick chooses the format to play: the original language, no DRC variant,
// the preferred codec when offered at all, then the highest bitrate.
func (info *playerInfo) pick(prefer Prefer) (*audioFormat, error) {
	if len(info.formats) == 0 {
		return nil, errors.New("no audio format to pick")
	}
	pool := make([]*audioFormat, len(info.formats))
	for i := range info.formats {
		pool[i] = &info.formats[i]
	}
	pool = narrow(pool, func(f *audioFormat) bool { return !f.drc })
	best := pool[0].langPref
	for _, f := range pool {
		best = max(best, f.langPref)
	}
	pool = narrow(pool, func(f *audioFormat) bool { return f.langPref == best })
	want := prefer.String()
	pool = narrow(pool, func(f *audioFormat) bool { return f.codec == want })
	var top *audioFormat
	for _, f := range pool {
		// Ties go to the larger file, then the lower itag, so the pick is stable.
		if top == nil || f.bitrate > top.bitrate ||
			f.bitrate == top.bitrate && (f.length > top.length || f.length == top.length && f.itag < top.itag) {
			top = f
		}
	}
	if top == nil {
		return nil, errors.New("no audio format to pick")
	}
	return top, nil
}

// narrow keeps the formats that pass, or all of them when none does.
func narrow(pool []*audioFormat, keep func(*audioFormat) bool) []*audioFormat {
	var out []*audioFormat
	for _, f := range pool {
		if keep(f) {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return pool
	}
	return out
}

func (f *audioFormat) format() Format {
	return Format{
		URL: f.url, Itag: f.itag, Container: f.container, Codec: f.codec, Bitrate: f.bitrate,
		SampleRate: f.sampleRate, Length: f.length, Duration: f.duration, LoudnessDB: f.loudness,
		Expires: f.expires, UserAgent: f.userAgent,
	}
}
