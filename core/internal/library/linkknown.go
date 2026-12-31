package library

import (
	"os"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// KnowsLink says whether some kind of library could open the link, whether or not there is one.
func (m *Manager) KnowsLink(link string) bool {
	dir, err := os.MkdirTemp("", "dmusic-link-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	for _, kind := range m.Kinds() {
		lib := source.Library{ID: "probe-" + source.NewID(), Kind: kind, Name: "probe", Enabled: true, Config: map[string]any{}}
		src, err := m.registry.Build(lib, source.Env{Secrets: overlay{nil, map[string]string{}}, CacheDir: dir, Version: m.env.Version})
		if err != nil {
			continue
		}
		s, ok := src.(source.ShareLinks)
		var known bool
		if ok {
			_, known = s.ParseLink(link)
		}
		_ = src.Close()
		if known {
			return true
		}
	}
	return false
}
