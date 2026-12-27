package player

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sentTo is the last value the backend got for a property, by a log of
// playingMPV.
func sentTo(t *testing.T, log, name string) (last any) {
	t.Helper()
	data, err := os.ReadFile(log)
	require.NoError(t, err)
	for _, line := range strings.Split(string(data), "\n") {
		var cmd []any
		if json.Unmarshal([]byte(line), &cmd) == nil && len(cmd) == 3 && cmd[0] == "set_property" && cmd[1] == name {
			last = cmd[2]
		}
	}
	return last
}

// The app plays at 20, the receiver at 90. Whatever happens during the cast,
// the app, its backend and what is saved stay at 20.
func TestTheReceiversVolumeIsNotTheAppsOwn(t *testing.T) {
	for _, tt := range []struct {
		name   string
		during func(context.Context, *Player, *fakeRemote) error
		// cast is the volume shown at the end of the cast.
		cast   float64
		system bool
		muted  bool
	}{
		{name: "nothing", cast: 90},
		{name: "a setting changes", cast: 90, during: func(ctx context.Context, p *Player, _ *fakeRemote) error {
			o := DefaultOptions()
			o.Gapless = "yes"
			return p.Configure(ctx, o)
		}},
		{name: "the backend crashes", cast: 90, during: func(ctx context.Context, p *Player, _ *fakeRemote) error {
			_ = p.do(ctx, func(context.Context) error { return p.proc.signal(os.Kill) })
			time.Sleep(time.Second)
			return nil
		}},
		{name: "the receiver is turned down", cast: 70, during: func(ctx context.Context, p *Player, r *fakeRemote) error {
			err := p.SetVolume(ctx, -20, true)
			assert.Contains(t, r.take(), "volume 70")
			return err
		}},
		{name: "it is muted, which its next report shows as 0", cast: 90, muted: true, during: func(ctx context.Context, p *Player, r *fakeRemote) error {
			if err := p.SetMute(ctx, true); err != nil {
				return err
			}
			if err := p.RemoteUpdate(ctx, 1, 6, false, 0); err != nil {
				return err
			}
			_ = r.take()
			if err := p.SetMute(ctx, false); err != nil {
				return err
			}
			assert.Contains(t, r.take(), "volume 90")
			return p.SetMute(ctx, true)
		}},
		{name: "the system's volume is the app's", cast: 90, system: true, during: func(ctx context.Context, p *Player, _ *fakeRemote) error {
			o := DefaultOptions()
			o.VolumeTarget = VolumeSystem
			return p.Configure(ctx, o)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				log := filepath.Join(dir, "commands")
				o := DefaultOptions()
				own := 20.0
				if tt.system {
					o.VolumeTarget = VolumeSystem
				}
				p := New(Config{Socket: filepath.Join(dir, "mpv.sock"), Resolver: wavs(t, 60, "a"), Options: o,
					StatePath: filepath.Join(dir, "state.json"), System: &fakeSystem{volume: 20}})
				useFake(p, playingMPV(log))
				ctx := run(t, t.Context(), p)
				if tt.system {
					require.NoError(t, p.Configure(ctx, o))
					own = 100
				} else {
					require.NoError(t, p.SetVolume(ctx, 20, false))
				}
				require.NoError(t, p.Play(ctx, tracks("a"), 0, Origin{}))
				r := &fakeRemote{}
				require.NoError(t, p.SetRemote(ctx, r, false))
				require.NoError(t, p.RemoteUpdate(ctx, 1, 5, false, 90))
				if tt.during != nil {
					require.NoError(t, tt.during(ctx, p, r))
				}
				st, err := p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, tt.cast, st.Volume, "shown while casting")
				time.Sleep(2 * saveDelay)
				saved, err := loadState(p.cfg.StatePath)
				require.NoError(t, err)
				if !tt.system {
					assert.Equal(t, 20.0, saved.Volume, "saved while casting")
				}

				require.NoError(t, p.SetRemote(ctx, nil, true))
				time.Sleep(time.Second)
				st, err = p.Status(ctx)
				require.NoError(t, err)
				assert.Equal(t, 20.0, st.Volume, "shown after the cast")
				assert.Equal(t, own, sentTo(t, log, "volume"), "what the backend plays at")
				assert.Equal(t, tt.muted, sentTo(t, log, "mute"))
			})
		})
	}
}
