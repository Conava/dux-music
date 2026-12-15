package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Conava/dux-player/core/internal/source"
)

const (
	ytdlpTimeout   = 45 * time.Second
	ytdlpMaxOutput = 8 << 20
	ytdlpMaxStderr = 4 << 10
	ytdlpWaitDelay = 2 * time.Second
)

// ytdlpInfo is the part of `yt-dlp -J` the resolver reads. With -f it holds
// the chosen format at the top level.
type ytdlpInfo struct {
	URL         string            `json:"url"`
	Ext         string            `json:"ext"`
	ACodec      string            `json:"acodec"`
	ABR         float64           `json:"abr"`
	ASR         float64           `json:"asr"`
	Filesize    num               `json:"filesize"`
	FilesizeApx num               `json:"filesize_approx"`
	Duration    float64           `json:"duration"`
	Headers     map[string]string `json:"http_headers"`
	Requested   []struct {
		URL string `json:"url"`
	} `json:"requested_formats"`
}

// viaYtDlp asks yt-dlp, anonymously and without its user configuration, for
// the audio of the video. Its URL gets the same checks as the native one.
func (r *Resolver) viaYtDlp(ctx context.Context, id string, prefer Prefer) (Format, error) {
	return r.ytdlpFormat(ctx, id, prefer, nil)
}

// viaYtDlpSigned plays an age-restricted video, which no anonymous client can,
// through yt-dlp with the library's session. gate is the player's refusal and
// is what the caller gets when there is nothing to sign in with.
func (r *Resolver) viaYtDlpSigned(ctx context.Context, id string, prefer Prefer, gate error) (Format, error) {
	if ctx.Err() != nil {
		return Format{}, ctx.Err()
	}
	var header string
	if r.session != nil {
		header = r.session()
	}
	if header == "" {
		return Format{}, gate
	}
	cookies, ok := netscapeCookies(header, time.Now())
	if !ok {
		return Format{}, fmt.Errorf("%w (the session can't be passed to yt-dlp)", source.ErrStreamRefused)
	}
	if r.ytdlp == "" {
		return Format{}, fmt.Errorf("%w (%w)", source.ErrNeedsYtDlp, gate)
	}
	if r.deno == "" {
		return Format{}, fmt.Errorf("%w (%w)", source.ErrNeedsJSRuntime, errNoRuntime)
	}
	f, err := r.ytdlpFormat(ctx, id, prefer, &signedRun{cookies: cookies, runtime: r.deno})
	if err == nil {
		return f, nil
	}
	if ctx.Err() != nil || errors.Is(err, ErrUnavailable) {
		return Format{}, err
	}
	return Format{}, fmt.Errorf("%w (%w; yt-dlp: %w)", source.ErrStreamRefused, gate, err)
}

var errNoRuntime = errors.New("no JavaScript runtime for yt-dlp")

// signedRun is what a yt-dlp run with a session needs besides the video.
type signedRun struct {
	cookies string // Netscape cookies.txt text
	runtime string // path of deno
}

func (r *Resolver) ytdlpFormat(ctx context.Context, id string, prefer Prefer, signed *signedRun) (Format, error) {
	out, err := r.runYtDlp(ctx, id, prefer, signed)
	if err != nil {
		return Format{}, err
	}
	var info ytdlpInfo
	if json.Unmarshal(out, &info) != nil {
		return Format{}, errors.New("yt-dlp printed something that is not JSON")
	}
	if info.URL == "" && len(info.Requested) > 0 {
		info.URL = info.Requested[0].URL
	}
	if !r.allowedUpstream(info.URL) {
		return Format{}, errors.New("yt-dlp gave a media URL on an unexpected host")
	}
	f, err := info.format()
	if err != nil {
		return Format{}, err
	}
	if err := r.probe(ctx, f); err != nil {
		return Format{}, err
	}
	return f, nil
}

func (i ytdlpInfo) format() (Format, error) {
	f := Format{
		URL:        i.URL,
		Bitrate:    int(i.ABR * 1000),
		SampleRate: int(i.ASR),
		Length:     int64(i.Filesize),
		Duration:   i.Duration,
		UserAgent:  clientUserAgent,
		Expires:    time.Now().Add(defaultLifetime),
	}
	switch strings.ToLower(i.Ext) {
	case "webm":
		f.Container, f.Codec = "webm", "opus"
	case "m4a", "mp4":
		f.Container, f.Codec = "m4a", "aac"
	default:
		return Format{}, fmt.Errorf("yt-dlp chose a format the app can't read (%s)", source.Clean(i.Ext))
	}
	if ua := i.Headers["User-Agent"]; ua != "" && len(ua) < 512 && !strings.ContainsAny(ua, "\r\n") {
		f.UserAgent = ua
	}
	u, err := url.Parse(i.URL)
	if err != nil {
		return Format{}, errors.New("yt-dlp gave a bad media URL")
	}
	q := u.Query()
	if f.Length == 0 {
		f.Length, _ = strconv.ParseInt(q.Get("clen"), 10, 64)
	}
	if f.Length <= 0 {
		return Format{}, errors.New("yt-dlp didn't say how long the file is")
	}
	if e, err := strconv.ParseInt(q.Get("expire"), 10, 64); err == nil && e > 0 {
		f.Expires = time.Unix(e, 0)
	}
	return f, nil
}

func ytdlpSelector(prefer Prefer) string {
	if prefer == PreferAAC {
		return "bestaudio[ext=m4a]/bestaudio"
	}
	return "bestaudio[acodec=opus]/bestaudio"
}

// runYtDlp runs the binary with argv only, a deadline and capped output. A
// session reaches it as a cookies file in a private directory that is gone
// when the run ends; yt-dlp writes rotated cookies back into it and they are
// dropped with it.
func (r *Resolver) runYtDlp(ctx context.Context, id string, prefer Prefer, signed *signedRun) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, r.ytdlpTimeout)
	defer cancel()
	args := []string{"--ignore-config", "-J", "--no-warnings", "--no-playlist", "-f", ytdlpSelector(prefer)}
	if signed != nil {
		file, remove, err := writeCookieFile(signed.cookies)
		if err != nil {
			return nil, err
		}
		defer remove()
		args = append(args, "--cookies", file, "--js-runtimes", "deno:"+signed.runtime)
	}
	cmd := exec.CommandContext(ctx, r.ytdlp, append(args, "--", "https://music.youtube.com/watch?v="+id)...)
	cmd.WaitDelay = ytdlpWaitDelay
	var stderr limitedBuffer
	stderr.limit = ytdlpMaxStderr
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("couldn't start yt-dlp: %w", err)
	}
	out, readErr := io.ReadAll(io.LimitReader(stdout, ytdlpMaxOutput+1))
	tooBig := len(out) > ytdlpMaxOutput
	if tooBig {
		cancel() // kills the process; it would block on the full pipe
	}
	waitErr := cmd.Wait()
	switch {
	case tooBig:
		return nil, fmt.Errorf("yt-dlp printed more than %d MiB", ytdlpMaxOutput>>20)
	case ctx.Err() != nil:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("yt-dlp took too long")
		}
		return nil, ctx.Err()
	case readErr != nil:
		return nil, readErr
	case waitErr != nil:
		msg := strings.ToLower(stderr.buf.String())
		for _, w := range unavailableWords {
			if strings.Contains(msg, "video "+w) || strings.Contains(msg, w+" video") {
				return nil, fmt.Errorf("%w: yt-dlp says so", ErrUnavailable)
			}
		}
		return nil, errors.New("yt-dlp failed")
	}
	return out, nil
}

// limitedBuffer keeps the first limit bytes and drops the rest.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
