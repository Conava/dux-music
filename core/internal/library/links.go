package library

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// LinkSources are the enabled libraries that know links, in name order.
func (m *Manager) LinkSources(ctx context.Context) ([]source.Source, error) {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var out []source.Source
	for _, lib := range libs {
		if !lib.Enabled {
			continue
		}
		// A library that doesn't work has no source to ask.
		if src, err := m.Get(lib.ID); err == nil {
			if _, ok := src.(source.Links); ok {
				out = append(out, src)
			}
		}
	}
	return out, nil
}

// ResolveLink is the track of the first of srcs that knows the link.
func ResolveLink(srcs []source.Source, link string) (source.Track, bool) {
	for _, src := range srcs {
		if l, ok := src.(source.Links); ok {
			if t, ok := l.LinkedTrack(link); ok {
				t.Library = src.Library().ID
				return t, true
			}
		}
	}
	return source.Track{}, false
}
