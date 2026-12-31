package main

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"unicode"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/netproxy"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
)

// The keyring keeps the password under this id, keyed by the proxy's address,
// so another proxy never gets it.
const proxySecrets = "proxy"

// maxProxyPassword is what SOCKS takes.
const maxProxyPassword = 255

type proxySecretStore interface {
	Get(id, key string) (string, error)
	Set(id, key, value string) error
	DeleteKey(id, key string) error
}

// proxySetup joins the setting with its password.
type proxySetup struct {
	proxy *netproxy.Proxy

	mu      sync.Mutex
	cfg     netproxy.Config
	secrets proxySecretStore
	// read is the address whose password cfg holds, so other settings don't
	// ask the keyring.
	read string
}

// startProxy makes the setting the proxy of the process. The password follows
// once the keyring has answered.
func startProxy(s settings.Settings) *proxySetup {
	if err := netproxy.Default.Listen(); err != nil {
		log.Warnf("proxy: %v; mpv and yt-dlp can't follow the setting", err)
	}
	p := &proxySetup{proxy: netproxy.Default}
	p.apply(s)
	netproxy.Default.Install()
	return p
}

// apply follows the settings and returns the proxy for mpv. The keyring may
// prompt, so it is asked outside the lock.
func (p *proxySetup) apply(s settings.Settings) string {
	p.mu.Lock()
	password, ask := p.cfg.Password, false
	if s.ProxyURL != p.read {
		u, err := url.Parse(s.ProxyURL)
		password, p.read = "", ""
		ask = p.secrets != nil && err == nil && u.User != nil
	}
	p.cfg = netproxy.Config{URL: s.ProxyURL, BypassLocal: s.ProxyBypassLocal, Password: password}
	p.proxy.Set(p.cfg)
	secrets := p.secrets
	p.mu.Unlock()
	if ask {
		p.fetch(secrets, s.ProxyURL)
	}
	return p.proxy.ChildURL()
}

// fetch adds the address's password, unless the address or the password
// changed while the keyring answered. A failure asks again next time.
func (p *proxySetup) fetch(secrets proxySecretStore, address string) {
	password, err := secrets.Get(proxySecrets, address)
	if err != nil {
		log.Debugf("proxy password: %v", err)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cfg.URL != address || p.read == address {
		return
	}
	p.cfg.Password, p.read = password, address
	p.proxy.Set(p.cfg)
}

func (p *proxySetup) playerOptions(s settings.Settings) player.Options {
	o := s.PlayerOptions()
	o.HTTPProxy = p.proxy.ChildURL()
	return o
}

func (p *proxySetup) hasPassword() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg.Password != ""
}

// setPassword stores the password of the current address, or forgets it when
// empty.
func (p *proxySetup) setPassword(password string) error {
	p.mu.Lock()
	address, secrets := p.cfg.URL, p.secrets
	p.mu.Unlock()
	if u, err := url.Parse(address); err != nil || u.User == nil {
		return errors.New("add a user name to the proxy address first")
	}
	if len(password) > maxProxyPassword || strings.ContainsFunc(password, unicode.IsControl) {
		return errors.New("the password is too long or holds control characters")
	}
	var err error
	if password == "" {
		err = secrets.DeleteKey(proxySecrets, address)
	} else {
		err = secrets.Set(proxySecrets, address, password)
	}
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cfg.URL != address {
		return nil
	}
	p.cfg.Password, p.read = password, address
	p.proxy.Set(p.cfg)
	return nil
}

func init() {
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			r.Group("proxy", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
				if err := d.proxies.setPassword(ipc.Str(req.Params, "password")); err != nil {
					w.RespondError(req.ID, err.Error())
					return
				}
				ipc.PublishSettings(d.Deps)
				w.Respond(req.ID, map[string]bool{"stored": d.proxies.hasPassword()})
			}, ipc.MethodSpec{Name: "proxy.setPassword", Desc: "Keep the proxy user's password in the keyring; empty forgets it", Params: []ipc.ParamSpec{ipc.Opt("password", "password")}})
		},
		start: func(d *daemon) error {
			d.proxies.mu.Lock()
			d.proxies.secrets = d.Secrets
			d.proxies.mu.Unlock()
			d.ApplyProxy, d.ProxyPassword = d.proxies.apply, d.proxies.hasPassword
			// The keyring may prompt; startup doesn't wait for it.
			go func() {
				if d.proxies.apply(d.Settings.Get()) != "" {
					ipc.PublishSettings(d.Deps)
				}
			}()
			return nil
		},
	})
}
