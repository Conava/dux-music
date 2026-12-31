package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// The radius is read from Hyprland only, and clamped.
func TestParseRounding(t *testing.T) {
	s := testenv.NewSteps(t)
	for name, tt := range map[string]struct {
		in   string
		want int
		err  bool
	}{
		"plain":         {`{"option":"decoration:rounding","int":10,"set":true}`, 10, false},
		"zero":          {`{"option":"decoration:rounding","int":0}`, 0, false},
		"clamped above": {`{"option":"decoration:rounding","int":200}`, 64, false},
		"clamped below": {`{"option":"decoration:rounding","int":-3}`, 0, false},
		"malformed":     {`not json`, 0, true},
		"empty":         {``, 0, true},
		"no int":        {`{"option":"decoration:rounding","float":1.5}`, 0, true},
	} {
		s.Run(name, func(s *testing.T) {
			got, err := parseRounding([]byte(tt.in))
			if tt.err {
				assert.Error(s, err)
				return
			}
			require.NoError(s, err)
			assert.Equal(s, tt.want, got)
		})
	}

	s.Step("other compositors aren't asked")
	{
		called := false
		run := func(context.Context, []string) ([]byte, error) { called = true; return nil, nil }
		_, err := readRounding(context.Background(), "", run)
		assert.Error(s, err)
		assert.False(s, called)
	}

	s.Step("hyprctl is asked for the option")
	{
		var argv []string
		run := func(_ context.Context, a []string) ([]byte, error) {
			argv = a
			return []byte(`{"int":12}`), nil
		}
		got, err := readRounding(context.Background(), "sig", run)
		require.NoError(s, err)
		assert.Equal(s, 12, got)
		assert.Equal(s, []string{"hyprctl", "-j", "getoption", "decoration:rounding"}, argv)
	}
}

// The UI asks once at startup, often before hyprctl has answered: the reply waits
// for the read instead of reporting no radius, and says why there is none.
func TestWindowRadiusWaitsForTheRead(t *testing.T) {
	s := testenv.NewSteps(t)
	r := newWindowRadius()
	release := make(chan struct{})
	go r.load(context.Background(), func(context.Context) (int, error) {
		<-release
		return 12, nil
	})
	got := make(chan int, 1)
	go func() {
		v, err := r.get(context.Background())
		assert.NoError(s, err)
		got <- v
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	select {
	case v := <-got:
		assert.Equal(s, 12, v)
	case <-time.After(testenv.Wait):
		require.FailNow(s, "no reply after the read finished")
	}

	s.Step("a failed read is reported")
	{
		r := newWindowRadius()
		r.load(context.Background(), func(context.Context) (int, error) { return 0, errors.New("not running under Hyprland") })
		_, err := r.get(context.Background())
		assert.EqualError(s, err, "not running under Hyprland")
	}

	s.Step("a request that ends stops waiting")
	{
		r := newWindowRadius()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := r.get(ctx)
		assert.ErrorIs(s, err, context.Canceled)
	}
}
