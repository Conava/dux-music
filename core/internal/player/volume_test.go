package player

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSystem struct {
	mu     sync.Mutex
	volume float64
	muted  bool
}

func (f *fakeSystem) Get(context.Context) (float64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.volume, f.muted, nil
}

func (f *fakeSystem) SetVolume(_ context.Context, v float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volume = v
	return nil
}

func (f *fakeSystem) SetMute(_ context.Context, m bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.muted = m
	return nil
}

// With the system target, volume and mute drive the system output and
// status reports it; the app volume stays as it was.
func TestVolumeTarget(t *testing.T) {
	cases := []struct {
		name       string
		target     string
		noSystem   bool
		wantSystem float64
		wantStatus float64
		wantTarget string
	}{
		{name: "system", target: VolumeSystem, wantSystem: 60, wantStatus: 60, wantTarget: VolumeSystem},
		{name: "app", target: VolumeApp, wantSystem: 30, wantStatus: 50, wantTarget: VolumeApp},
		{name: "system without a mixer", target: VolumeSystem, noSystem: true, wantSystem: 30, wantStatus: 50, wantTarget: VolumeApp},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sys := &fakeSystem{volume: 30}
			opts := DefaultOptions()
			opts.VolumeTarget = tc.target
			cfg := Config{Binary: filepath.Join(t.TempDir(), "no-mpv"), Options: opts, System: sys}
			if tc.noSystem {
				cfg.System = nil
			}
			p := New(cfg)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			run(t, ctx, p)
			require.NoError(t, p.Configure(ctx, opts))

			require.NoError(t, p.SetVolume(ctx, 50, false))
			require.NoError(t, p.SetVolume(ctx, 10, true))
			if tc.target == VolumeSystem && !tc.noSystem {
				// changed outside the player, then by the player again
				require.NoError(t, sys.SetVolume(ctx, 50))
				require.NoError(t, p.SystemChanged(ctx, 50, false))
				require.NoError(t, p.SetVolume(ctx, 10, true))
			} else {
				require.NoError(t, p.SetVolume(ctx, -10, true))
			}
			require.NoError(t, p.SetMute(ctx, true))
			st, err := p.Status(ctx)
			require.NoError(t, err)
			assert.InDelta(t, tc.wantStatus, st.Volume, 0.001)
			assert.Equal(t, tc.wantTarget, st.VolumeTarget)
			assert.True(t, st.Muted)
			assert.Equal(t, !tc.noSystem, st.SystemVolume)
			assert.InDelta(t, tc.wantSystem, sys.volume, 0.001)
			assert.Equal(t, tc.wantTarget == VolumeSystem, sys.muted)
		})
	}
	t.Run("boost turned off drops the volume to the limit", func(t *testing.T) {
		p := New(Config{Binary: filepath.Join(t.TempDir(), "no-mpv")})
		p.volume = 120
		p.opts.VolumeMax = 100
		p.applyOptions(context.Background())
		assert.Equal(t, 100.0, p.status().Volume)
	})
}

// A new install shows the volume its first song plays at, and a file from a
// version that saved none counts as one.
func TestANewInstallShowsTheVolumeItPlaysAt(t *testing.T) {
	for name, state := range map[string]string{"new": "", "nothing played yet": `{"version":2,"queue":{},"volume":-1}`} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				log := filepath.Join(dir, "commands")
				path := filepath.Join(dir, "state.json")
				if state != "" {
					require.NoError(t, os.WriteFile(path, []byte(state), 0o600))
				}
				p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: wavs(t, 60, "a"), StatePath: path})
				useFake(p, playingMPV(log))
				ctx := run(t, t.Context(), p)
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, 100.0, st.Volume)
				require.NoError(t, p.SetVolume(ctx, -5, true))
				require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
				assert.Equal(t, 95.0, sentTo(t, log, "volume"))
			})
		})
	}
}

// The status couldn't be sent or saved with one of these in it.
func TestValuesThatAreNoNumbersAreRefused(t *testing.T) {
	p, ctx := castPlayer(t, Config{})
	require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
	require.NoError(t, p.Stop(ctx))
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, relative := range []bool{true, false} {
			assert.Error(t, p.SetVolume(ctx, v, relative))
			assert.Error(t, p.Seek(ctx, v, relative))
		}
	}
	st, err := p.Status(ctx)
	require.NoError(t, err)
	_, err = json.Marshal(st)
	assert.NoError(t, err)
}
