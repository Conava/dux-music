package local

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A start reads a folder whose tracks are all missing. It may only drop a
// track when the folder it was in is evidently back without it.
func TestAStartNeverDropsTheTracksOfADriveThatIsStillAway(t *testing.T) {
	gone := library.TrackMissing.Message
	files := []string{"usb/A/one.wav", "usb/A/two.wav", "usb/B/three.wav"}
	all := map[string]string{"usb/A/one.wav": gone, "usb/A/two.wav": gone, "usb/B/three.wav": gone}
	withNew := map[string]string{"new.wav": "", "usb/A/one.wav": gone, "usb/A/two.wav": gone, "usb/B/three.wav": gone}
	for name, tc := range map[string]struct {
		add   []string // indexed besides files
		away  []string // removed while the app was off
		empty []string // left as empty folders, like a mount point
		new   bool     // a file beside the drive, so the read is seen to finish
		slow  bool     // the folder answers only after Start gave up waiting
		back  bool     // a second library folder returns while the first is read
		want  map[string]string
	}{
		"the library folder is gone":  {away: []string{"."}, want: all},
		"the library folder is empty": {away: []string{"usb"}, empty: []string{"."}, want: all},
		"a drive below it is gone":    {away: []string{"usb"}, new: true, want: withNew},
		"a drive below it is empty":   {away: []string{"usb"}, empty: []string{"usb"}, new: true, want: withNew},
		"a drive below a slow mount":  {away: []string{"usb"}, empty: []string{"usb"}, new: true, slow: true, want: withNew},
		"back with a file deleted":    {away: []string{"usb/A/two.wav"}, want: map[string]string{"usb/A/one.wav": "", "usb/B/three.wav": ""}},
		"back with an album deleted":  {away: []string{"usb/B"}, want: map[string]string{"usb/A/one.wav": "", "usb/A/two.wav": "", "usb/B/three.wav": gone}},
		"a mount point two deep is gone": {add: []string{"mnt/local.wav", "mnt/usb/far.wav"}, away: []string{"usb", "mnt/usb"}, new: true,
			want: map[string]string{"new.wav": "", "mnt/local.wav": "", "mnt/usb/far.wav": gone, "usb/A/one.wav": gone, "usb/A/two.wav": gone, "usb/B/three.wav": gone}},
		"a mount point three deep is gone": {add: []string{"a/b/local.wav", "a/b/usb/far.wav"}, away: []string{"usb", "a/b/usb"}, new: true,
			want: map[string]string{"new.wav": "", "a/b/local.wav": "", "a/b/usb/far.wav": gone, "usb/A/one.wav": gone, "usb/A/two.wav": gone, "usb/B/three.wav": gone}},
		"back slowly, a file deleted":  {away: []string{"usb/A/two.wav"}, slow: true, want: map[string]string{"usb/A/one.wav": "", "usb/B/three.wav": ""}},
		"a whole top folder is absent": {away: []string{"usb"}, new: true, want: withNew},
		// Another folder coming back makes it a rescan of everything.
		"another folder comes back meanwhile": {away: []string{"usb"}, empty: []string{"usb"}, new: true, back: true,
			want: map[string]string{"new.wav": "", "o.wav": "", "usb/A/one.wav": gone, "usb/A/two.wav": gone, "usb/B/three.wav": gone}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := filepath.Join(t.TempDir(), "music")
			for i, f := range append(slices.Clone(files), tc.add...) {
				writeWAV(t, filepath.Join(root, f), tags(f, "Ann", "Ex", string(rune('1'+i))))
			}
			folders := []any{root}
			other := filepath.Join(t.TempDir(), "other")
			if tc.back {
				writeWAV(t, filepath.Join(other, "o.wav"), tags("o.wav", "Cy", "Far", "1"))
				folders = append(folders, other)
			}
			first, store := newLibraryWith(t, root, nil, map[string]any{"folders": folders})
			_, err := first.Scan(ctx, nil)
			require.NoError(t, err)
			require.NoError(t, first.Close())
			_, err = store.MarkMissing(ctx, "lib1", root)
			require.NoError(t, err)
			for _, p := range tc.away {
				require.NoError(t, os.RemoveAll(filepath.Join(root, p)))
			}
			for _, p := range tc.empty {
				require.NoError(t, os.MkdirAll(filepath.Join(root, p), 0o755))
			}
			if tc.new {
				writeWAV(t, filepath.Join(root, "new.wav"), tags("new.wav", "Bo", "New", "1"))
			}

			if tc.back {
				require.NoError(t, os.Rename(other, other+".away"))
			}

			src, err := Factory(store)(first.lib, source.Env{CacheDir: t.TempDir()})
			require.NoError(t, err)
			s := src.(*Source)
			t.Cleanup(func() { s.Close() })
			release := make(chan struct{})
			if tc.slow {
				s.open = func(p string) (*os.File, error) { <-release; return os.Open(p) }
			}
			if tc.back {
				// Away when Start looks, back at the next look.
				var looks atomic.Int32
				s.open = func(p string) (*os.File, error) {
					if p == other && looks.Add(1) == 2 {
						require.NoError(t, os.Rename(other+".away", other))
					}
					return os.Open(p)
				}
			}
			s.Start()
			close(release)

			now := func() map[string]string {
				page, err := s.TrackPage(ctx, source.TrackQuery{Limit: 20})
				require.NoError(t, err)
				out := map[string]string{}
				for _, tr := range page.Tracks {
					out[tr.Title] = tr.Unavailable
				}
				return out
			}
			// Nothing to see happens when everything is kept.
			time.Sleep(10 * debounce)
			require.Eventually(t, func() bool { return len(now()) == len(tc.want) }, testenv.Wait, 20*time.Millisecond)
			assert.Equal(t, tc.want, now())
		})
	}
}
