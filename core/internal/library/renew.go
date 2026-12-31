package library

import (
	"cmp"
	"context"
	"maps"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// SessionReader reads a browser profile's session for a kind, as a Cookie header.
type SessionReader func(ctx context.Context, profile string, spec source.SessionSpec) (string, error)

// SetSessionReader sets how a refused browser sign-in is taken again.
func (m *Manager) SetSessionReader(r SessionReader) { m.readSession.Store(&r) }

// renewTimeout bounds reading the browser and asking the service about it.
const renewTimeout = 45 * time.Second

type renewal struct {
	src source.Source
	srv source.ServerInfo
	err error
}

// renewSession takes the sign-in again from the browser profile a library
// signed in from, once its stored session is refused; the browser may hold a
// newer one. Only a session of the same account counts.
func (m *Manager) renewSession(ctx context.Context, lib source.Library, src source.Source) (renewal, bool) {
	profile, _ := lib.Config[source.ConfigBrowserProfile].(string)
	user, _ := lib.Config["username"].(string)
	read := m.readSession.Load()
	s, ok := src.(source.SessionSignIn)
	if profile == "" || user == "" || read == nil || !ok {
		return renewal{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, renewTimeout)
	defer cancel()
	header, err := (*read)(ctx, profile, s.Session())
	if err != nil {
		log.Infof("library %s: no session in its browser to sign in again with: %v", lib.Name, err)
		return renewal{}, false
	}
	if stored, err := m.env.Secrets.Get(lib.ID, source.SecretCookies); err == nil && stored == header {
		return renewal{}, false
	}
	info, err := m.Test(ctx, lib.Kind, maps.Clone(lib.Config), map[string]string{source.SecretCookies: header})
	if err != nil {
		log.Infof("library %s: the browser's session doesn't work either: %v", lib.Name, err)
		return renewal{}, false
	}
	if !strings.EqualFold(user, cmp.Or(info.AccountID, info.Account)) {
		log.Infof("library %s: its browser is signed in to another account now", lib.Name)
		return renewal{}, false
	}
	if err := m.env.Secrets.Set(lib.ID, source.SecretCookies, header); err != nil {
		log.Warnf("library %s: keep the session from its browser: %v", lib.Name, err)
		return renewal{}, false
	}
	m.build(lib)
	m.emit(TopicLibraries, map[string]any{"type": "signedIn", "library": lib.ID})
	m.mu.RLock()
	renewed, ok := m.sources[lib.ID]
	m.mu.RUnlock()
	p, pings := renewed.(source.Pinger)
	if !ok || !pings {
		return renewal{}, false
	}
	log.Infof("library %s: signed in again from its browser", lib.Name)
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	srv, err := p.Ping(pctx)
	return renewal{renewed, srv, err}, true
}
