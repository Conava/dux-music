package library

import (
	"os"
	"slices"

	"github.com/Conava/dux-music/core/internal/source"
)

// SessionSpec is the browser sign-in of a kind whose source is a
// SessionSignIn.
func (m *Manager) SessionSpec(kind string) (source.SessionSpec, bool) {
	if _, ok := m.registry[kind]; !ok {
		return source.SessionSpec{}, false
	}
	m.sessionSpecMu.Lock()
	e, ok := m.sessionSpecs[kind]
	m.sessionSpecMu.Unlock()
	if ok {
		return e.spec, e.ok
	}
	spec, ok := m.buildSessionSpec(kind)
	m.sessionSpecMu.Lock()
	if m.sessionSpecs == nil {
		m.sessionSpecs = map[string]sessionSpecEntry{}
	}
	m.sessionSpecs[kind] = sessionSpecEntry{spec, ok}
	m.sessionSpecMu.Unlock()
	return spec, ok
}

type sessionSpecEntry struct {
	spec source.SessionSpec
	ok   bool
}

// buildSessionSpec builds a throwaway source of the kind to ask it.
func (m *Manager) buildSessionSpec(kind string) (source.SessionSpec, bool) {
	dir, err := os.MkdirTemp("", "dmusic-session-")
	if err != nil {
		return source.SessionSpec{}, false
	}
	defer os.RemoveAll(dir)
	lib := source.Library{ID: "probe-" + source.NewID(), Kind: kind, Name: "probe", Enabled: true, Config: map[string]any{}}
	src, err := m.registry.Build(lib, source.Env{Secrets: overlay{nil, map[string]string{}}, CacheDir: dir, Version: m.env.Version})
	if err != nil {
		return source.SessionSpec{}, false
	}
	defer src.Close()
	s, ok := src.(source.SessionSignIn)
	if !ok {
		return source.SessionSpec{}, false
	}
	return s.Session(), true
}

// SessionKinds lists the kinds that sign in with a browser session, in Kinds
// order. Kinds don't change while running, so the answer is kept.
func (m *Manager) SessionKinds() []string {
	m.sessionKindsOnce.Do(func() {
		m.sessionKinds = []string{}
		for _, k := range m.Kinds() {
			if _, ok := m.SessionSpec(k); ok {
				m.sessionKinds = append(m.sessionKinds, k)
			}
		}
	})
	return slices.Clone(m.sessionKinds)
}

// sessionAccepted tells a library that the user signed in, when secrets hold
// the session that came of it: only one the service accepted gets this far.
func (m *Manager) sessionAccepted(id string, secrets map[string]string) {
	if secrets[source.SecretCookies] == "" {
		return
	}
	m.mu.RLock()
	src, refused := m.sources[id], m.refused[id]
	m.mu.RUnlock()
	if s, ok := src.(source.SessionAccepter); ok && !refused {
		m.endHold(id, nil)
		s.SessionAccepted()
		m.emit(TopicLibraries, map[string]any{"type": "signedIn", "library": id})
	}
}
