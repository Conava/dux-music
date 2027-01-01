package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// SetEnabled turns a library on or off. A library that is off has no
// source: no watcher, no requests, nothing cached for it.
func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) error {
	m.await(ctx, id)
	if !enabled {
		defer m.endWrites(id)()
		m.stopWalk(ctx, id)
	}
	m.cfgMu.Lock()
	err := m.store.SetEnabled(ctx, id, enabled)
	m.cfgMu.Unlock()
	if err != nil {
		return err
	}
	lib, err := m.library(ctx, id)
	if err != nil {
		return err
	}
	m.build(lib)
	if enabled {
		m.check(ctx, lib)
		if m.IndexOutdated(ctx, id) {
			m.kick(id)
		}
	}
	m.PublishChanges(ctx)
	return nil
}

// Update renames a library and changes its config keys and secrets, then
// rebuilds it. A nil config value removes the key.
func (m *Manager) Update(ctx context.Context, id, name string, config map[string]any, secrets map[string]string) (source.Library, error) {
	// Switching it needs the clear and reset that only SetOptions does.
	if _, ok := config[source.ConfigSyncFavorites]; ok {
		return source.Library{}, errors.New("sync favorites is changed with the source's options")
	}
	if _, ok := config[source.ConfigSyncQueue]; ok {
		return source.Library{}, errors.New("syncing the play queue is changed with the source's options")
	}
	if _, ok := config[source.ConfigHideAI]; ok {
		return source.Library{}, errors.New("hiding AI-generated music is changed with the source's options")
	}
	if _, ok := config[source.ConfigPreferSongs]; ok {
		return source.Library{}, errors.New("preferring songs is changed with the source's options")
	}
	m.await(ctx, id)
	lib, err := m.library(ctx, id)
	if err != nil {
		return lib, err
	}
	if name = source.Clean(name); name != "" {
		lib.Name = name
	}
	if lib.Config == nil {
		lib.Config = map[string]any{}
	}
	before := maps.Clone(lib.Config)
	oldURL, _ := lib.Config["url"].(string)
	oldAuth, _ := lib.Config["auth"].(string)
	oldUser, _ := lib.Config["username"].(string)
	// A certificate accepted with the edit joins those accepted before, and
	// is the only one that follows to another server.
	accepted, _ := config[source.ConfigTrust].(map[string]any)
	config = maps.Clone(config)
	delete(config, source.ConfigTrust)
	// Headers and a client certificate given with the edit are the new
	// server's, so they are added after the old ones are dropped.
	added := map[string]any{}
	for _, key := range []string{source.ConfigHeaders, source.ConfigClientCert} {
		if v, ok := config[key]; ok {
			added[key] = v
			delete(config, key)
		}
	}
	applyConfig(lib.Config, config)
	// Headers and the client certificate are for one server; they don't follow
	// to another, nor onto a connection anyone can read.
	var leave []string
	newAddr, addressGiven := config["url"].(string)
	moved := addressGiven && otherHost(oldURL, newAddr)
	stepped := addressGiven && !moved && stepsDown(oldURL, newAddr)
	switch {
	case moved:
		leave = leaveServer(lib.Config)
	case stepped:
		leave = dropCredentials(lib.Config)
	}
	if len(added) > 0 && !moved && !stepped {
		return lib, errors.New("headers and a client certificate of the same server are changed with its connection settings")
	}
	applyConfig(lib.Config, added)
	leave = slices.DeleteFunc(leave, func(key string) bool { _, given := secrets[key]; return given })
	accept(lib.Config, accepted)
	if err := m.checkConflicts(ctx, id, lib.Name, before, lib.Config); err != nil {
		return lib, err
	}
	// The stored password must not follow the library to another server. One
	// given empty counts: an account may have none.
	_, given := secrets["password"]
	_, newToken := secrets["token"]
	if newAuth, _ := lib.Config["auth"].(string); !newToken && oldAuth != authQuickConnect && newAuth == authQuickConnect {
		return lib, errNoQuickConnectSession
	}
	if newURL, _ := lib.Config["url"].(string); otherHost(oldURL, newURL) && !given && !newToken {
		if auth, _ := lib.Config["auth"].(string); auth == authQuickConnect {
			return lib, errors.New("a new server address needs a new Quick Connect sign-in")
		}
		return lib, errors.New("a new server address needs the password again")
	}
	// Built with the new values first, so a bad edit changes nothing.
	probe, err := m.registry.Build(lib, source.Env{Secrets: overlay{m.env.Secrets, secrets}, CacheDir: m.env.CacheDir,
		StateDir: m.env.StateDir, Version: m.env.Version, Metered: m.env.Metered})
	if err != nil {
		return lib, err
	}
	ic, _ := probe.(source.IndexConfig)
	reindex := ic != nil && ic.IndexChanged(before, lib.Config)
	_ = probe.Close()
	_, catalog := probe.(source.CatalogSync)
	newURL, _ := lib.Config["url"].(string)
	newUser, _ := lib.Config["username"].(string)
	// A library that had no account has nothing of another account to forget.
	wasAnonymous, _ := before[source.ConfigAnonymous].(bool)
	otherAccount := !wasAnonymous && !strings.EqualFold(oldUser, newUser)
	if p, ok := probe.(source.AccountPicker); ok && !wasAnonymous && !p.SameAccount(before, lib.Config) {
		otherAccount = true
	}
	anonymous, _ := lib.Config[source.ConfigAnonymous].(bool)
	// The same user at another address may be the same server moved: nothing is
	// forgotten unless settle finds another one there.
	unsure := catalog && !otherAccount && !anonymous && otherServer(oldURL, newURL)
	forget := catalog && !unsure && (otherServer(oldURL, newURL) || otherAccount)
	// Before the secrets, which a write under way would pick up.
	if otherServer(oldURL, newURL) || otherAccount || anonymous != wasAnonymous {
		defer m.endWrites(id)()
	}
	for k, v := range secrets {
		if err := m.env.Secrets.Set(id, k, v); err != nil {
			return lib, fmt.Errorf("store %s: %w", k, err)
		}
	}
	// A moved server is still the user's: the hearts the app holds for it stay.
	// Another account's likes are its own.
	keepHearts := !otherAccount || !m.SyncFavorites(id) && !otherServer(oldURL, newURL)
	// The mark goes with the new config, so a restart before the clear still
	// clears, and a config that isn't stored leaves no mark.
	var markForget *bool
	if forget {
		markForget = &keepHearts
	}
	// The first bump comes before the write: a scan that ends from here on
	// doesn't mark the library scanned over the reset. The second, after the
	// build, covers a scan that registered before the new source was in. A
	// failed write leaves one spurious rescan, never a lost one.
	if reindex {
		m.mu.Lock()
		m.indexGen[id]++
		m.mu.Unlock()
	}
	// A config the index follows also resets the last scan, so a restart or
	// turning the library on before its rescan still scans.
	// The probe may have waited long on the keyring, so the changes go onto
	// the library as it is now: an option set meanwhile stays.
	m.cfgMu.Lock()
	fresh, err := m.library(ctx, id)
	if err == nil {
		if name != "" {
			fresh.Name = name
		}
		if fresh.Config == nil {
			fresh.Config = map[string]any{}
		}
		applyConfig(fresh.Config, config)
		switch {
		case moved:
			leaveServer(fresh.Config)
		case stepped:
			dropCredentials(fresh.Config)
		}
		applyConfig(fresh.Config, added)
		accept(fresh.Config, accepted)
		delete(fresh.Config, source.ConfigOtherServer)
		if forget {
			delete(fresh.Config, source.ConfigUncompared)
		}
		if unsure {
			fresh.Config[source.ConfigUncompared] = float64(0)
		}
		lib = fresh
		if reindex && markForget == nil {
			err = m.store.UpdateLibraryIndexed(ctx, lib)
		} else {
			err = m.store.UpdateLibraryAccount(ctx, lib, markForget)
		}
	}
	m.cfgMu.Unlock()
	if err != nil {
		return lib, err
	}
	// Cached copies are named by a server's ids. They stay with the user's own
	// server at a new address, and with another account on the same one.
	if off := m.offline.Load(); off != nil && otherServer(oldURL, newURL) && otherAccount {
		if err := (*off).Clear(ctx, id); err != nil {
			log.Warnf("library %s: can't forget the old server's downloads: %v", lib.Name, err)
		}
	}
	m.dropKeys(id, leave...)
	// What was known of another address says nothing about this one.
	changed := addressGiven && strings.TrimRight(oldURL, "/") != strings.TrimRight(newAddr, "/")
	if changed && m.env.StateDir+m.env.CacheDir != "" {
		_ = os.Remove(reach.StateFile(cmp.Or(m.env.StateDir, m.env.CacheDir), id))
	}
	// A library that signs in with a code keeps no password.
	if auth, _ := lib.Config["auth"].(string); auth == authQuickConnect {
		if kd, ok := m.env.Secrets.(source.KeyDeleter); ok {
			if err := kd.DeleteKey(id, "password"); err != nil {
				log.Warnf("library %s: can't remove its old password: %v", lib.Name, err)
			}
		}
	}
	if forget {
		// Before the build, so nothing queued for the old account goes out
		// through the new one's source, and no walk starts until the clear.
		m.beginForget(id, keepHearts)
		if run := m.catalog.Load(); otherAccount && run != nil {
			if run.hooks.DropPending != nil {
				run.hooks.DropPending(id)
			}
			if run.hooks.DropPlays != nil {
				run.hooks.DropPlays(id)
			}
		}
	}
	m.noteOptions(lib)
	m.build(lib)
	// After the build, which closed the source that may have written it.
	if otherAccount || anonymous != wasAnonymous {
		m.removeShelfKinds(id)
	}
	if unsure {
		// The check after the ping compares, however recent the last one was.
		m.mu.Lock()
		delete(m.checked, id)
		m.mu.Unlock()
	}
	if _, signedIn := secrets[source.SecretCookies]; signedIn {
		m.emit(TopicLibraries, map[string]any{"type": "signedIn", "library": id})
	}
	// Saving the server again learns anew who it is, and a new address is
	// confirmed where it was typed in.
	if c, ok := m.connected(id); ok && changed {
		_ = c.ConfirmNetwork(ctx, false)
	} else if ok && addressGiven {
		c.Relearn(ctx)
	}
	if reindex {
		m.mu.Lock()
		m.indexGen[id]++
		m.mu.Unlock()
		if lib.Enabled {
			m.kick(id)
		}
	}
	// The account did change; a clear that failed is retried by the next
	// catalog check, and after a restart.
	if forget {
		_ = m.forgetAccount(ctx, lib)
	}
	m.check(ctx, lib)
	m.PublishChanges(ctx)
	return lib, nil
}

// applyConfig writes changes into config; a nil value removes its key.
func applyConfig(config, changes map[string]any) {
	for k, v := range changes {
		if v == nil {
			delete(config, k)
			continue
		}
		config[k] = v
	}
}

// editConfig changes keys of a library's stored config, keeping the others.
func (m *Manager) editConfig(ctx context.Context, id string, changes map[string]any) (source.Library, error) {
	m.cfgMu.Lock()
	defer m.cfgMu.Unlock()
	lib, err := m.library(ctx, id)
	if err != nil {
		return lib, err
	}
	if lib.Config == nil {
		lib.Config = map[string]any{}
	}
	applyConfig(lib.Config, changes)
	return lib, m.store.UpdateLibrary(ctx, lib)
}

// forgetTimeout bounds clearing an old account's rows, which goes on when
// the request that changed the account gives up.
const forgetTimeout = time.Minute

// errAccountChanging refuses a walk while an old account's rows are cleared.
var errAccountChanging = errors.New("its account is changing")

// forgetAccount clears the rows a library read from its old account or
// server, once its walk stopped. A failure leaves it for the next catalog
// check, which tries again before anything else.
func (m *Manager) forgetAccount(ctx context.Context, lib source.Library) error {
	m.mu.RLock()
	keepHearts, pending := m.forgetting[lib.ID]
	m.mu.RUnlock()
	if !pending {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
	defer cancel()
	m.stopWalk(ctx, lib.ID)
	err := m.awaitScan(ctx, lib.ID)
	if err == nil {
		m.optMu.Lock()
		err = m.store.ClearCatalog(ctx, lib.ID, keepHearts)
		if err == nil {
			m.mu.Lock()
			delete(m.forgetting, lib.ID)
			m.mu.Unlock()
		}
		m.optMu.Unlock()
	}
	if err != nil {
		log.Warnf("library %s: can't forget the old account's catalog: %v", lib.Name, err)
		return err
	}
	m.emit(TopicLibraries, map[string]any{"type": "accountChanged", "library": lib.ID})
	return nil
}

// awaitScan waits until no scan of the library runs; a walk that was about
// to register when stopWalk looked ends with the scan.
func (m *Manager) awaitScan(ctx context.Context, id string) error {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		m.mu.RLock()
		busy := m.scanning[id]
		m.mu.RUnlock()
		if !busy {
			return nil
		}
		m.stopWalk(ctx, id)
		select {
		case <-ctx.Done():
			return fmt.Errorf("the old account's sync didn't stop: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// account is the count of a library's account changes, to tell whether one
// came while something was read.
func (m *Manager) account(id string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.accounts[id]
}

func otherHost(a, b string) bool {
	ua, erra := url.Parse(a)
	ub, errb := url.Parse(b)
	if erra != nil || errb != nil {
		return a != b
	}
	return !strings.EqualFold(ua.Hostname(), ub.Hostname()) || explicitPort(ua) != explicitPort(ub)
}

// stepsDown says the address gave up https.
func stepsDown(a, b string) bool {
	ua, erra := url.Parse(a)
	ub, errb := url.Parse(b)
	return erra == nil && errb == nil && strings.EqualFold(ua.Scheme, "https") && strings.EqualFold(ub.Scheme, "http")
}

// explicitPort is the URL's port, empty when it only spells out the scheme's
// default: http://h and http://h:80 are one server, and so are http://h and
// https://h.
func explicitPort(u *url.URL) string {
	port := u.Port()
	if strings.EqualFold(u.Scheme, "http") && port == "80" || strings.EqualFold(u.Scheme, "https") && port == "443" {
		return ""
	}
	return port
}

// otherServer is otherHost for what a server holds: two servers can share a
// host under different paths. The scheme isn't compared, so moving to https
// keeps a catalog.
func otherServer(a, b string) bool {
	return otherHost(a, b) || serverPath(a) != serverPath(b)
}

func serverPath(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.Path, "/")
}

// SetConfig changes one key of a library's config without rebuilding it.
func (m *Manager) SetConfig(ctx context.Context, id, key string, value any) error {
	_, err := m.editConfig(ctx, id, map[string]any{key: value})
	return err
}
