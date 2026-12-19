package stream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Conava/dux-music/core/internal/source"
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

// What a signed run can lack.
var (
	errNoSession  = errors.New("no session")
	errNoYtDlp    = errors.New("no yt-dlp")
	errBadSession = errors.New("the session can't be passed to yt-dlp")
)

// signedSetup gathers what a signed run needs, or names what is missing.
func (r *Resolver) signedSetup() (*signedRun, error) {
	var header string
	if r.session != nil {
		header = r.session()
	}
	if header == "" {
		return nil, errNoSession
	}
	cookies, ok := netscapeCookies(header, time.Now())
	switch {
	case !ok:
		return nil, errBadSession
	case r.ytdlp == "":
		return nil, errNoYtDlp
	case r.deno == "":
		return nil, errNoRuntime
	}
	return &signedRun{cookies: cookies, runtime: r.deno, by: accountOf(header)}, nil
}

var errNoRuntime = errors.New("no JavaScript runtime for yt-dlp")

// signedRun is what a yt-dlp run with a session needs besides the video.
type signedRun struct {
	cookies string // Netscape cookies.txt text
	runtime string // path of deno
	by      account
}

// account tells one sign-in from another without keeping anything of it.
type account [sha256.Size]byte

// accountOf digests the cookie that stays the same for as long as a sign-in
// lasts, while others next to it rotate.
func accountOf(header string) account {
	for _, part := range strings.Split(header, ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "SAPISID="); ok {
			return sha256.Sum256([]byte(v))
		}
	}
	return account{}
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
// when the run ends; yt-dlp's rotations go to Rotated first.
func (r *Resolver) runYtDlp(ctx context.Context, id string, prefer Prefer, signed *signedRun) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, r.ytdlpTimeout)
	defer cancel()
	args := []string{"--ignore-config", "-J", "--no-warnings", "--no-playlist", "-f", ytdlpSelector(prefer)}
	var cookieFile string
	if signed != nil {
		file, remove, err := writeCookieFile(signed.cookies)
		if err != nil {
			return nil, err
		}
		defer remove()
		cookieFile = file
		args = append(args, "--cookies", file, "--js-runtimes", "deno:"+signed.runtime)
	}
	cmd := exec.CommandContext(ctx, r.ytdlp, append(args, "--", "https://music.youtube.com/watch?v="+id)...)
	cmd.WaitDelay = ytdlpWaitDelay
	// Its own process group, so that the runtime it starts, or the program a
	// wrapper starts, ends with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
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
	// What it left running goes before it is reaped: until then its process id,
	// and with it the group's, can't belong to anyone else.
	awaitExit(cmd.Process.Pid)
	_ = killGroup(cmd.Process.Pid)
	waitErr := cmd.Wait()
	// Only a run that ended by itself finished writing the file.
	if cookieFile != "" && r.rotated != nil && !tooBig && ctx.Err() == nil && cmd.ProcessState != nil && cmd.ProcessState.Exited() {
		if h := rotatedCookies(signed.cookies, cookieFile); h != "" {
			r.rotated(h)
		}
	}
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
		return nil, ytdlpFailure(stderr.buf.String(), signed != nil)
	}
	return out, nil
}

func killGroup(pid int) error {
	if err := syscall.Kill(-pid, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return os.ErrProcessDone
}

// awaitExit returns once the child pid has exited, without reaping it.
func awaitExit(pid int) {
	for {
		err := unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			return
		}
	}
}

// ytdlpError is the line yt-dlp ends with, "ERROR: [youtube] <id>: <reason>"
// or "yt-dlp: error: <reason>" for its arguments.
var ytdlpError = regexp.MustCompile(`(?m)^(?:ERROR|[^\s:/]+: error): (?:\[[^\]\n]*\] (?:[^\s:]+: )?)?(.+)$`)

// ytdlpFailure turns what a failed run printed into an error. The reason of a
// signed run is left out unless it is one of those known here, as it may
// speak of the account.
func ytdlpFailure(stderr string, signed bool) error {
	msg := strings.ToLower(stderr)
	if signed && strings.Contains(msg, "confirm your age") {
		return source.ErrAgeNotConfirmed
	}
	for _, w := range unavailableWords {
		if strings.Contains(msg, "video "+w) || strings.Contains(msg, w+" video") {
			return fmt.Errorf("%w: yt-dlp says so", ErrUnavailable)
		}
	}
	var reason string
	if all := ytdlpError.FindAllStringSubmatch(stderr, -1); len(all) > 0 {
		reason = all[len(all)-1][1]
	}
	lower := strings.ToLower(reason)
	switch {
	case saysBot(lower):
		return &refused{code: source.ErrBotCheck, reason: "Sign in to confirm you're not a bot"}
	case strings.Contains(lower, "http error 429"), strings.Contains(lower, "rate-limited"):
		return &refused{code: source.ErrTooManyRequests, reason: "HTTP error 429"}
	}
	// The first sentence says what happened, the rest how to report it.
	reason, _, _ = strings.Cut(reason, ". ")
	reason, _, _ = strings.Cut(reason, ";")
	if reason = shorten(reason); signed || reason == "" {
		return errors.New("yt-dlp failed")
	}
	return errors.New(reason)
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
