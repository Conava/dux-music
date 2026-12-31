package devices

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/cmplx"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/capture"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
)

// The equalizer is one more `pipewire -c` child after mpv (filter-chain sink
// dmusic_eq), so mpv's track changes never reset its filters. PipeWire
// biquads restart from zero state (a click) on any coefficient change, so the
// graph holds two copies of the bands: a change goes to the muted copy, which
// settles unheard, then the mixer crossfades to it.
const (
	eqNode = "dmusic_eq"
	// EQDevice is what mpv plays to while the equalizer is on.
	EQDevice = "pipewire/" + eqNode
	// eqSettle outlasts the transient of the narrowest band (31 Hz, about
	// 15 ms time constant) many times over.
	eqSettle = 150 * time.Millisecond
	// The crossfade takes eqFadeSteps steps of about one graph cycle each.
	eqFadeSteps = 16
	eqStepEvery = 20 * time.Millisecond
	// Q 1.41 is one octave wide, like the bands' spacing.
	eqQ = 1.41
)

var eqChains = [2]string{"a", "b"}

// tuning is everything one copy of the chain is set to: the multiplier that
// keeps it from clipping, the correction's filters and the band gains.
type tuning struct {
	pre   float64
	corr  []settings.Filter
	bands [10]float64
}

func tuningOf(s settings.Sound) tuning {
	t := tuning{pre: preamp(s), bands: s.Bands}
	if s.Correction != nil {
		t.corr = s.Correction.Filters
	}
	return t
}

func (t tuning) equal(o tuning) bool {
	return t.pre == o.pre && t.bands == o.bands && slices.Equal(t.corr, o.corr)
}

// sameChain says whether a chain built for t can be retuned to o: a filter's
// type is fixed once the chain runs.
func (t tuning) sameChain(o tuning) bool {
	return slices.EqualFunc(t.corr, o.corr, func(a, b settings.Filter) bool { return a.Type == b.Type })
}

var filterLabels = map[string]string{settings.Peak: "bq_peaking", settings.LowShelf: "bq_lowshelf", settings.HighShelf: "bq_highshelf"}

// biquad is a filter's coefficients, divided by a0.
type biquad struct{ b0, b1, b2, a1, a2 float64 }

// coefficients are the ones PipeWire's builtin biquads compute at rate.
func coefficients(f settings.Filter, rate float64) biquad {
	a := math.Pow(10, f.Gain/40)
	w := math.Pi * min(f.Freq*2/rate, 1)
	alpha, k := math.Sin(w)/(2*f.Q), math.Cos(w)
	if w >= math.Pi {
		// At the Nyquist frequency a low shelf is a plain gain, the others pass.
		if f.Type == settings.LowShelf {
			return biquad{b0: a * a}
		}
		return biquad{b0: 1}
	}
	var b0, b1, b2, a0, a1, a2 float64
	switch k2 := 2 * math.Sqrt(a) * alpha; f.Type {
	case settings.LowShelf:
		b0, b1, b2 = a*((a+1)-(a-1)*k+k2), 2*a*((a-1)-(a+1)*k), a*((a+1)-(a-1)*k-k2)
		a0, a1, a2 = (a+1)+(a-1)*k+k2, -2*((a-1)+(a+1)*k), (a+1)+(a-1)*k-k2
	case settings.HighShelf:
		b0, b1, b2 = a*((a+1)+(a-1)*k+k2), -2*a*((a-1)+(a+1)*k), a*((a+1)+(a-1)*k-k2)
		a0, a1, a2 = (a+1)-(a-1)*k+k2, 2*((a-1)-(a+1)*k), (a+1)-(a-1)*k-k2
	default:
		b0, b1, b2 = 1+alpha*a, -2*k, 1-alpha*a
		a0, a1, a2 = 1+alpha/a, -2*k, 1-alpha/a
	}
	return biquad{b0 / a0, b1 / a0, b2 / a0, a1 / a0, a2 / a0}
}

// response is the filter's gain in dB at the frequency z = e^(-iw) stands for.
func (c biquad) response(z complex128) float64 {
	h := (complex(c.b0, 0) + z*(complex(c.b1, 0)+z*complex(c.b2, 0))) / (1 + z*(complex(c.a1, 0)+z*complex(c.a2, 0)))
	return 20 * math.Log10(max(cmplx.Abs(h), 1e-12))
}

// peak is the loudest point in dB of the whole chain's curve, at the graph
// rates in use: overlapping and narrow filters add up to more than any one.
func peak(filters []settings.Filter) float64 {
	loudest := 0.0
	for _, rate := range []float64{44100, 48000, 96000} {
		chain := make([]biquad, len(filters))
		// The grid is fine enough for the narrowest filter; the centers make
		// sure none is stepped over.
		points := make([]float64, 0, 2048)
		for i, f := range filters {
			chain[i] = coefficients(f, rate)
			points = append(points, f.Freq)
		}
		for f := 1.0; f < rate/2; f *= 1.005 {
			points = append(points, f)
		}
		for _, f := range append(points, rate/2) {
			z := cmplx.Exp(complex(0, -2*math.Pi*min(f, rate/2)/rate))
			sum := 0.0
			for _, c := range chain {
				sum += c.response(z)
			}
			loudest = max(loudest, sum)
		}
	}
	return loudest
}

// preamp is the multiplier ahead of the filters. No frequency comes out louder
// than it went in, and a correction file's own preamp is kept when it cuts
// more.
func preamp(s settings.Sound) float64 {
	var filters []settings.Filter
	own := 0.0
	if s.Correction != nil {
		filters, own = slices.Clone(s.Correction.Filters), s.Correction.Preamp
	}
	for i, g := range s.Bands {
		if g != 0 {
			filters = append(filters, settings.Filter{Type: settings.Peak, Freq: float64(settings.EQBands[i]), Gain: g, Q: eqQ})
		}
	}
	return math.Pow(10, min(own, -peak(filters), 0)/20)
}

// eqConf targets sink, or the system default when sink is empty. wait keeps
// the stream unlinked instead of moving it to the default output when sink
// goes away. Both copies start at g, a heard.
func eqConf(sink string, wait bool, t tuning) string {
	var nodes, links strings.Builder
	nodes.WriteString(`          { type = builtin label = copy name = in }
          { type = builtin label = mixer name = mix control = { "Gain 1" = 1.0 "Gain 2" = 0.0 } }
`)
	for n, c := range eqChains {
		fmt.Fprintf(&nodes, `          { type = builtin label = linear name = %spre control = { "Mult" = %s "Add" = 0.0 } }`+"\n", c, mult(t.pre))
		fmt.Fprintf(&links, `          { output = "in:Out" input = "%spre:In" }`+"\n", c)
		prev := c + "pre"
		for i, f := range t.corr {
			fmt.Fprintf(&nodes, `          { type = builtin label = %s name = %sc%d control = { "Freq" = %s "Q" = %s "Gain" = %s } }`+"\n", filterLabels[f.Type], c, i, secs(f.Freq), secs(f.Q), secs(f.Gain))
			fmt.Fprintf(&links, `          { output = "%s:Out" input = "%sc%d:In" }`+"\n", prev, c, i)
			prev = fmt.Sprintf("%sc%d", c, i)
		}
		for i, f := range settings.EQBands {
			fmt.Fprintf(&nodes, `          { type = builtin label = bq_peaking name = %s%d control = { "Freq" = %d.0 "Q" = %v "Gain" = %s } }`+"\n", c, i, f, eqQ, secs(t.bands[i]))
			fmt.Fprintf(&links, `          { output = "%s:Out" input = "%s%d:In" }`+"\n", prev, c, i)
			prev = fmt.Sprintf("%s%d", c, i)
		}
		fmt.Fprintf(&links, `          { output = "%s:Out" input = "mix:In %d" }`+"\n", prev, n+1)
	}
	play := `media.class = "Stream/Output/Audio/Internal" stream.dont-remix = true state.restore-props = false`
	if sink != "" {
		play += ` target.object = "` + sink + `" node.dont-move = true`
	} else {
		// Not the output WirePlumber remembers for it.
		play += ` state.restore-target = false`
	}
	if wait {
		play += ` node.dont-fallback = true node.linger = true`
	}
	return confHead + `  { name = libpipewire-module-filter-chain
    args = {
      node.description = "Dux Music equalizer"
      audio.channels = 2
      audio.position = [ FL FR ]
      filter.graph = {
        nodes = [
` + nodes.String() + `        ]
        links = [
` + links.String() + `        ]
        inputs = [ "in:In" ]
        outputs = [ "mix:Out" ]
      }
      capture.props = { node.name = "` + eqNode + `" media.class = "Audio/Sink/Internal" state.restore-props = false }
      playback.props = { node.name = "` + eqNode + `.play" ` + play + ` }
    }
  }
]
`
}

// mult keeps the precision of a large cut.
func mult(v float64) string { return strconv.FormatFloat(v, 'f', 8, 64) }

// chainParams sets copy c (0 or 1) to t.
func chainParams(c int, t tuning) string {
	var b strings.Builder
	name := eqChains[c]
	fmt.Fprintf(&b, `{ params = [ "%spre:Mult" %s`, name, mult(t.pre))
	for i, f := range t.corr {
		fmt.Fprintf(&b, ` "%sc%d:Freq" %s "%sc%d:Q" %s "%sc%d:Gain" %s`, name, i, secs(f.Freq), name, i, secs(f.Q), name, i, secs(f.Gain))
	}
	for i, v := range t.bands {
		fmt.Fprintf(&b, ` "%s%d:Gain" %s`, name, i, secs(v))
	}
	b.WriteString(" ] }")
	return b.String()
}

// mixParams is step k of eqFadeSteps from copy from to the other one.
func mixParams(from, k int) string {
	to := float64(k) / eqFadeSteps
	gains := [2]float64{}
	gains[from], gains[1-from] = 1-to, to
	return fmt.Sprintf(`{ params = [ "mix:Gain 1" %s "mix:Gain 2" %s ] }`, secs(gains[0]), secs(gains[1]))
}

// fadeParams are the crossfade's steps from copy from to the other one.
func fadeParams(from int) []string {
	steps := make([]string, eqFadeSteps)
	for k := range steps {
		steps[k] = mixParams(from, k+1)
	}
	return steps
}

// eqChild is the running equalizer, retuned live by its tuner goroutine.
type eqChild struct {
	c     *child
	sink  string
	wait  bool
	tuned tuning
	want  chan tuning
	quit  chan struct{}
	done  chan struct{}
}

func startEQ(ctx context.Context, dir, sink string, wait bool, t tuning) (*eqChild, error) {
	c, err := startChild(dir, "eq", eqConf(sink, wait, t))
	if err != nil {
		return nil, err
	}
	if err := waitNode(ctx, eqNode); err != nil {
		c.close()
		return nil, err
	}
	e := &eqChild{c: c, sink: sink, wait: wait, tuned: t, want: make(chan tuning, 1), quit: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(e.done)
		id := ""
		tune(e.want, e.quit, func(bands string, fade []string) error {
			return e.apply(&id, bands, fade)
		}, e.c.gen.Load)
	}()
	return e, nil
}

// retune moves the chain to t, which it fits; the newest t wins.
func (e *eqChild) retune(t tuning) {
	if t.equal(e.tuned) {
		return
	}
	e.tuned = t
	// The file is what a restarted child reads.
	if err := e.c.rewrite(eqConf(e.sink, e.wait, t)); err != nil {
		log.Warnf("equalizer on %s: can't write its config: %v", e.sink, err)
	}
	select {
	case <-e.want:
	default:
	}
	e.want <- t
}

// sleep waits d or until quit; false means quit.
func sleep(quit <-chan struct{}, d time.Duration) bool {
	select {
	case <-quit:
		return false
	case <-time.After(d):
		return true
	}
}

// tune applies each wanted tuning to the muted copy and crossfades to it. One
// that arrives meanwhile follows once that is done. gen changes when the
// child restarts.
func tune(want <-chan tuning, quit <-chan struct{}, apply func(bands string, fade []string) error, gen func() uint64) {
	heard, seen := 0, gen()
	for {
		var t tuning
		select {
		case <-quit:
			return
		case t = <-want:
		}
		// A restarted child came up from the config file: copy a heard.
		if n := gen(); n != seen {
			heard, seen = 0, n
		}
		muted := 1 - heard
		err := apply(chainParams(muted, t), fadeParams(heard))
		select {
		case <-quit:
			return
		default:
		}
		if err != nil {
			log.Warnf("equalizer: %v", err)
			continue
		}
		heard = muted
	}
}

// pwCLIError is pw-cli's report of a failed set-param or connection; the
// other errors it prints while connecting are harmless.
var pwCLIError = regexp.MustCompile(`(?m)^.*Error: "(set-param|failed to connect).*$`)

// apply runs one change through one pw-cli: bands on the muted copy, which
// settles for eqSettle, then the fade steps every eqStepEvery. The node id
// is looked up once per child (it changes when the child restarts). An
// error means the bands didn't apply; failed fade steps are only logged.
func (e *eqChild) apply(id *string, bands string, fade []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*eqSettle+eqFadeSteps*eqStepEvery+execTimeout)
	defer cancel()
	go func() {
		select {
		case <-e.quit:
			cancel()
		case <-ctx.Done():
		}
	}()
	if *id == "" {
		var err error
		if *id, err = nodeID(ctx, eqNode); err != nil {
			return fmt.Errorf("sink %s: %w", e.sink, err)
		}
	}
	out := capture.Head{Max: maxOutput}
	cmd := exec.CommandContext(ctx, "pw-cli")
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pw-cli: %w", err)
	}
	failed := func() []string { return pwCLIError.FindAllString(out.String(), -1) }
	send := func(params string) error {
		_, err := fmt.Fprintf(in, "set-param %s Props %s\n", *id, params)
		return err
	}
	settle := func(params string) error {
		if err := send(params); err != nil {
			return err
		}
		if !sleep(ctx.Done(), eqSettle) {
			return ctx.Err()
		}
		return nil
	}

	// A line sent before pw-cli has connected can run before it has seen
	// the node.
	for range eqSettle / (5 * time.Millisecond) {
		if strings.Contains(out.String(), "remote 0 is named") || !sleep(ctx.Done(), 5*time.Millisecond) {
			break
		}
	}
	err = settle(bands)
	// A restarted child has a new id, and the line can still lose the race.
	if err == nil && len(failed()) > 0 {
		if *id, err = nodeID(ctx, eqNode); err == nil {
			err = settle(bands)
		}
		if err == nil && len(failed()) > 1 {
			err = errors.New(strings.Join(failed(), "; "))
		}
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		*id = ""
		return fmt.Errorf("couldn't set the bands on %s for sink %s: %w", eqNode, e.sink, err)
	}
	fadeFrom, sent := len(failed()), 0
	for _, p := range fade {
		if send(p) != nil || !sleep(ctx.Done(), eqStepEvery) {
			break
		}
		sent++
	}
	// pw-cli keeps running after its input ends.
	_, qerr := in.Write([]byte("quit\n"))
	_ = in.Close()
	werr := cmd.Wait()
	// A crossfade that stopped partway leaves both copies heard; tune then
	// keeps the old one as heard.
	switch {
	case sent < len(fade):
		return fmt.Errorf("crossfade on %s stopped after %d of %d steps: %v", e.sink, sent, len(fade), errors.Join(ctx.Err(), werr))
	case qerr != nil || werr != nil:
		return fmt.Errorf("crossfade on %s: pw-cli: %v", e.sink, errors.Join(qerr, werr))
	}
	if f := failed(); len(f) > fadeFrom {
		log.Warnf("equalizer: crossfade on %s: %s", e.sink, strings.Join(f[fadeFrom:], "; "))
	}
	return nil
}

func (e *eqChild) close() {
	close(e.quit)
	<-e.done
	e.c.close()
}
