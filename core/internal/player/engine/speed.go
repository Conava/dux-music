package engine

import (
	"context"
	"math"
)

// openAt opens a stream that plays f at speed. The stream's rate is f's times
// speed, so the sound server does the resampling and frames still count the
// file's own.
func openAt(out Output, f format, speed float64, sink string, props map[string]string, wait bool) (Stream, error) {
	rate := int(math.Round(float64(f.rate) * speed))
	step := (rate + maxRate - 1) / maxRate
	st, err := out.Open(format{rate: rate / step, channels: f.channels}, sink, props, wait, false)
	if err != nil || step <= 1 {
		return st, err
	}
	return &thinned{Stream: st, step: step, channels: f.channels}, nil
}

// thinned averages every step frames into one, for a rate above what a sound
// server takes. Counts stay in the frames given to it.
type thinned struct {
	Stream
	step, channels int
	buf            []float32
}

func (t *thinned) Write(ctx context.Context, frames []float32) (int, error) {
	group := t.step * t.channels
	n := len(frames) / group
	if n == 0 {
		return len(frames), nil
	}
	t.buf = t.buf[:0]
	for i := range n * t.channels {
		from, sum := i/t.channels*group+i%t.channels, float32(0)
		for k := range t.step {
			sum += frames[from+k*t.channels]
		}
		t.buf = append(t.buf, sum/float32(t.step))
	}
	written, err := t.Stream.Write(ctx, t.buf)
	return written * t.step, err
}

func (t *thinned) Position() (int64, int64, error) {
	written, played, err := t.Stream.Position()
	return written * int64(t.step), played * int64(t.step), err
}
