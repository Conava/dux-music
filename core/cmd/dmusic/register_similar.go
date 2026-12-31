package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/similarartists"
)

// similarArtists is set once the feature started.
var similarArtists atomic.Pointer[similarartists.Client]

func init() {
	addFeature(feature{register: func(*ipc.Registry, *daemon) {}, start: func(d *daemon) error {
		allowed := func() bool { return d.Settings.Get().Allows(settings.SimilarArtists) }
		similarArtists.Store(similarartists.New(similarartists.Config{
			Dir:     filepath.Join(d.CacheDir, "similar-artists"),
			Version: d.Version,
			Enabled: allowed,
			MBID: func(ctx context.Context, name string) (string, error) {
				svc := artistService.Load()
				if svc == nil {
					return "", errors.New("artist lookups haven't started")
				}
				return svc.MusicBrainzID(ctx, name, allowed)
			},
		}))
		return nil
	}})
}
