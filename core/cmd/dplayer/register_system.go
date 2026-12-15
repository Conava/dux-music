package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Conava/dux-player/core/internal/cast"
	"github.com/Conava/dux-player/core/internal/devices"
	"github.com/Conava/dux-player/core/internal/ipc"
	"github.com/Conava/dux-player/core/internal/loudness"
	"github.com/Conava/dux-player/core/internal/player"
	"github.com/Conava/dux-player/core/internal/sysvol"
)

// The external programs and services the player uses, checked on request
// for the about page.
func init() {
	addFeature(feature{register: func(r *ipc.Registry, d *daemon) {
		r.Group("system", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
			w.Respond(req.ID, map[string]any{"components": checkComponents(ctx, d)})
		}, ipc.MethodSpec{Name: "system.components", Desc: "Which external programs and services are installed", Read: true})
	}})
}

const (
	componentOK      = "ok"
	componentMissing = "missing"
	componentTooOld  = "tooOld"
	componentFailed  = "failed"
	// componentRestart is installed now but was missing when the daemon
	// started, which is when ffmpeg, wpctl and PipeWire are looked up.
	componentRestart = "restart"
)

type component struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	Version    string `json:"version,omitempty"`
	MinVersion string `json:"minVersion,omitempty"`
	// Detail says in plain English why a component can't be used.
	Detail string `json:"detail,omitempty"`
}

func found(id string, ok bool) component {
	if ok {
		return component{ID: id, Status: componentOK}
	}
	return component{ID: id, Status: componentMissing}
}

// foundAtStart is found for a component the daemon only looks up at start.
func foundAtStart(id string, now, atStart bool) component {
	if now && !atStart {
		return component{ID: id, Status: componentRestart}
	}
	return found(id, now)
}

// checkComponents runs every check at once; each bounds its own wait.
func checkComponents(ctx context.Context, d *daemon) []component {
	checks := []func() component{
		func() component {
			c := component{ID: "mpv", Status: componentOK, MinVersion: fmt.Sprintf("%d.%d", player.MinMPV[0], player.MinMPV[1])}
			version, err := player.CheckMPV(ctx, "mpv")
			c.Version = version
			switch {
			case err == nil:
			case errors.Is(err, exec.ErrNotFound):
				c.Status = componentMissing
			case version != "":
				c.Status, c.Detail = componentTooOld, err.Error()
			default:
				c.Status, c.Detail = componentFailed, err.Error()
			}
			return c
		},
		func() component {
			c := foundAtStart("ffmpeg", loudness.Find(false).Available(), d.FFmpeg)
			return withVersion(ctx, c, "ffmpeg", []string{"-version"}, parseFFmpegVersion)
		},
		func() component {
			c := foundAtStart("pipewire", devices.PipeWireAvailable(), d.PipeWire)
			return withVersion(ctx, c, "pipewire", []string{"--version"}, func(s string) string { return parseLinked(s, "libpipewire") })
		},
		func() component {
			c := foundAtStart("wpctl", sysvol.Find() != nil, d.Mixer != nil)
			// wpctl has no version flag; it ships with WirePlumber.
			return withVersion(ctx, c, "wireplumber", []string{"--version"}, func(s string) string { return parseLinked(s, "libwireplumber") })
		},
		func() component { return checkYtDlp(ctx) },
		func() component {
			err := d.Secrets.Available()
			c := found("keyring", err == nil)
			if err != nil {
				c.Detail = err.Error()
			}
			return c
		},
		func() component { return found("cast-helper", cast.FindHelper() != "") },
	}
	out := make([]component, len(checks))
	var wg sync.WaitGroup
	for i, check := range checks {
		wg.Go(func() { out[i] = check() })
	}
	wg.Wait()
	return out
}

const (
	versionMaxOut = 4 << 10
	versionMaxLen = 64
)

// Variables so a test can shorten them.
var (
	versionTimeout   = 2 * time.Second
	versionWaitDelay = time.Second
)

// checkYtDlp looks yt-dlp up the way the YouTube Music source does, which
// is on every library open, so a program installed later needs no restart.
func checkYtDlp(ctx context.Context) component {
	_, err := exec.LookPath("yt-dlp")
	return withVersion(ctx, found("yt-dlp", err == nil), "yt-dlp", []string{"--version"}, parseFirstLine)
}

// withVersion adds the version of an installed component. The version is
// informational: a failed read leaves it empty and the status as it was.
func withVersion(ctx context.Context, c component, bin string, args []string, parse func(string) string) component {
	if c.Status == componentOK || c.Status == componentRestart {
		c.Version = readVersion(ctx, bin, args, parse)
	}
	return c
}

// discard keeps the first versionMaxOut bytes and swallows the rest, so a
// chatty program neither grows memory nor dies of a broken pipe. It does
// not embed bytes.Buffer, whose ReadFrom would let io.Copy bypass the cap.
type discard struct{ buf bytes.Buffer }

func (d *discard) Write(b []byte) (int, error) {
	if room := versionMaxOut - d.buf.Len(); room > 0 {
		d.buf.Write(b[:min(len(b), room)])
	}
	return len(b), nil
}

func (d *discard) String() string { return d.buf.String() }

// readVersion runs bin with argv under a short timeout and returns what
// parse finds in its output, or "" when anything goes wrong.
func readVersion(ctx context.Context, bin string, args []string, parse func(string) string) string {
	path, err := exec.LookPath(bin)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	var out discard
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = versionWaitDelay
	if err := cmd.Run(); err != nil {
		return ""
	}
	return parse(out.String())
}

// cleanVersion drops a string that is too long or holds control characters.
func cleanVersion(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > versionMaxLen || strings.ContainsFunc(v, unicode.IsControl) {
		return ""
	}
	return v
}

// parseFirstLine reads a version printed alone on the first line.
func parseFirstLine(out string) string {
	line, _, _ := strings.Cut(out, "\n")
	return cleanVersion(line)
}

// parseFFmpegVersion reads "ffmpeg version n9.1 Copyright ...".
func parseFFmpegVersion(out string) string {
	line, _, _ := strings.Cut(out, "\n")
	rest, ok := strings.CutPrefix(line, "ffmpeg version ")
	if !ok {
		return ""
	}
	token, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	return cleanVersion(token)
}

// parseLinked reads "Linked with <lib> X", the version of the library in
// use rather than the one the program was built against.
func parseLinked(out, lib string) string {
	prefix := "Linked with " + lib + " "
	for line := range strings.Lines(out) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			return cleanVersion(rest)
		}
	}
	return ""
}
