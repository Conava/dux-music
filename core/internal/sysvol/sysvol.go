// Package sysvol is the default audio output's volume and mute, through
// WirePlumber's wpctl, for the "system" volume target. Changes made
// elsewhere arrive through `pw-dump --monitor` while someone watches.
package sysvol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

const (
	sink        = "@DEFAULT_AUDIO_SINK@"
	callTimeout = 3 * time.Second
	maxOutput   = 4 << 10
	// settle merges the burst of events one volume change makes.
	settle = 50 * time.Millisecond
	// rewatch is how long a watcher whose pw-dump ended waits to start it again.
	rewatch = 10 * time.Second
	// maxRecord bounds what pw-dump may print without finishing an object.
	maxRecord = 4 << 20
)

// Mixer runs wpctl; pw-dump, which ships with PipeWire, reports changes.
type Mixer struct {
	wpctl, pwDump string
}

// Find returns the mixer, or nil without wpctl.
func Find() *Mixer {
	w, err := exec.LookPath("wpctl")
	if err != nil {
		return nil
	}
	p, _ := exec.LookPath("pw-dump")
	return &Mixer{wpctl: w, pwDump: p}
}

// capped keeps the first maxOutput bytes written to it.
type capped struct{ bytes.Buffer }

func (c *capped) Write(b []byte) (int, error) {
	if room := maxOutput - c.Len(); room > 0 {
		c.Buffer.Write(b[:min(len(b), room)])
	}
	return len(b), nil
}

func (m *Mixer) run(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var out, errOut capped
	cmd := exec.CommandContext(ctx, m.wpctl, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errOut.String()); msg != "" {
			return "", fmt.Errorf("wpctl %s: %s", args[0], msg)
		}
		return "", fmt.Errorf("wpctl %s: %w", args[0], err)
	}
	return out.String(), nil
}

// Get returns the volume in percent and whether the output is muted.
func (m *Mixer) Get(ctx context.Context) (float64, bool, error) {
	out, err := m.run(ctx, "get-volume", sink)
	if err != nil {
		return 0, false, err
	}
	return parse(out)
}

// parse reads wpctl's "Volume: 0.40" or "Volume: 0.40 [MUTED]".
func parse(out string) (float64, bool, error) {
	fields := strings.Fields(out)
	if len(fields) < 2 || fields[0] != "Volume:" {
		return 0, false, errors.New("wpctl get-volume answered something unexpected")
	}
	v, err := strconv.ParseFloat(fields[1], 64)
	if err != nil || v < 0 || v > 10 {
		return 0, false, errors.New("wpctl get-volume answered something unexpected")
	}
	return v * 100, strings.Contains(out, "[MUTED]"), nil
}

func (m *Mixer) SetVolume(ctx context.Context, percent float64) error {
	_, err := m.run(ctx, "set-volume", sink, strconv.FormatFloat(percent/100, 'f', 3, 64))
	return err
}

func (m *Mixer) SetMute(ctx context.Context, muted bool) error {
	state := "0"
	if muted {
		state = "1"
	}
	_, err := m.run(ctx, "set-mute", sink, state)
	return err
}

// Watch calls changed after the default output or its volume may have
// changed, until ctx ends. Without pw-dump it returns at once.
func (m *Mixer) Watch(ctx context.Context, changed func()) {
	if m.pwDump == "" {
		return
	}
	for {
		err := m.watchOnce(ctx, changed)
		if ctx.Err() != nil {
			return
		}
		log.Warnf("watching the system volume: %v; trying again in %s", err, rewatch)
		select {
		case <-ctx.Done():
			return
		case <-time.After(rewatch):
		}
	}
}

func (m *Mixer) watchOnce(ctx context.Context, changed func()) error {
	cmd := exec.CommandContext(ctx, m.pwDump, "--monitor")
	var errOut capped
	cmd.Stderr = &errOut
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var timer *time.Timer
	err = scan(stdout, func() {
		if timer == nil {
			timer = time.AfterFunc(settle, changed)
		} else {
			timer.Reset(settle)
		}
	})
	if timer != nil {
		timer.Stop()
	}
	if err != nil {
		err = fmt.Errorf("reading pw-dump: %w", err)
	}
	cmd.Process.Kill()
	_ = cmd.Wait()
	if msg := strings.TrimSpace(errOut.String()); msg != "" && ctx.Err() == nil {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}

// record is the part of a pw-dump object the filter reads.
type record struct {
	Type  string
	Props struct {
		Name string `json:"metadata.name"`
	}
	Metadata []struct{ Key string }
	Info     *struct {
		ChangeMask []string `json:"change-mask"`
		Props      struct {
			Class string `json:"media.class"`
		}
	}
}

// relevant reports whether the record is a sink's volume or mute change,
// or a new default output.
func (r *record) relevant() bool {
	switch r.Type {
	case "PipeWire:Interface:Node":
		return r.Info != nil && (r.Info.Props.Class == "Audio/Sink" || r.Info.Props.Class == "Audio/Duplex") && slices.Contains(r.Info.ChangeMask, "params")
	case "PipeWire:Interface:Metadata":
		return r.Props.Name == "default" && slices.ContainsFunc(r.Metadata, func(e struct{ Key string }) bool {
			return e.Key == "default.audio.sink"
		})
	}
	return false
}

// guard fails a read once n bytes arrive without the counter being reset,
// so one huge record can't grow the decoder's buffer without bound.
type guard struct {
	r   io.Reader
	n   int
	err error
}

func (g *guard) Read(p []byte) (int, error) {
	n, err := g.r.Read(p)
	g.n += n
	if g.n > maxRecord {
		g.err = errors.New("pw-dump record too large")
		return n, g.err
	}
	return n, err
}

// scan reads pw-dump --monitor output, a dump of every object followed by
// one JSON array of the changed objects per update, and calls ping for each
// relevant change. It returns when the stream ends or breaks.
func scan(r io.Reader, ping func()) error {
	g := &guard{r: r}
	dec := json.NewDecoder(g)
	for initial := true; ; initial = false {
		g.n = 0
		if _, err := dec.Token(); err != nil {
			if err == io.EOF {
				return errors.New("pw-dump ended")
			}
			return err
		}
		for dec.More() {
			g.n = 0
			var rec record
			if err := dec.Decode(&rec); err != nil {
				return err
			}
			if !initial && rec.relevant() {
				ping()
			}
		}
		// A restarted pw-dump has missed changes: its first dump asks for a re-read.
		if initial && g.err == nil {
			ping()
		}
		// More hides a read error, and the decoder may still hold the closing bracket.
		if g.err != nil {
			return g.err
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
}
