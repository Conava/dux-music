package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Add stores a new library and builds it. Secrets go to the secret store,
// never into the config.
func (m *Manager) Add(ctx context.Context, kind, name string, config map[string]any, secrets map[string]string) (source.Library, error) {
	return m.AddWithID(ctx, source.NewID(), kind, name, config, secrets)
}

// AddWithID is Add for a library whose id is already chosen: a Quick
// Connect token belongs to the device id made from it.
func (m *Manager) AddWithID(ctx context.Context, id, kind, name string, config map[string]any, secrets map[string]string) (source.Library, error) {
	if _, ok := m.registry[kind]; !ok {
		return source.Library{}, fmt.Errorf("unknown source kind %q (known: %s)", kind, strings.Join(m.Kinds(), ", "))
	}
	if err := m.checkSingleLibrary(ctx, kind); err != nil {
		return source.Library{}, err
	}
	if anonymous, _ := config[source.ConfigAnonymous].(bool); anonymous {
		if spec, ok := m.SessionSpec(kind); !ok || !spec.Anonymous {
			return source.Library{}, fmt.Errorf("%s can't be used without an account", kind)
		}
		// There is no service to take the hearts.
		config = withSyncFavorites(config, false)
	}
	name = source.Clean(name)
	if address, ok := config["url"].(string); ok {
		config = maps.Clone(config)
		config["url"] = strings.TrimRight(address, "/")
		// A name made from the address loses its slash with it.
		if short := strings.TrimRight(name, "/"); short != name && strings.HasSuffix(config["url"].(string), short) {
			name = short
		}
	}
	if name == "" {
		return source.Library{}, errors.New("a source needs a name")
	}
	lib := source.Library{ID: id, Kind: kind, Name: name, Enabled: true, Config: config}
	if config["auth"] == authQuickConnect && secrets["token"] == "" {
		return source.Library{}, errNoQuickConnectSession
	}
	if err := m.checkConflicts(ctx, id, name, nil, config); err != nil {
		return source.Library{}, err
	}
	for k, v := range secrets {
		if err := m.env.Secrets.Set(lib.ID, k, v); err != nil {
			m.dropSecrets(lib.ID)
			return source.Library{}, fmt.Errorf("store %s: %w", k, err)
		}
	}
	probe, err := m.registry.Build(lib, m.env)
	if err != nil {
		m.dropSecrets(lib.ID)
		return source.Library{}, err
	}
	_ = probe.Close()
	if err := m.addChecked(ctx, lib); err != nil {
		m.dropSecrets(lib.ID)
		return source.Library{}, err
	}
	m.noteOptions(lib)
	m.build(lib)
	m.startCatalogCheck(lib)
	return lib, nil
}

// addChecked stores lib, re-checking a single-library kind under a lock so
// two adds that passed the early check can't both land. It touches only the
// store, never the network.
func (m *Manager) addChecked(ctx context.Context, lib source.Library) error {
	m.addMu.Lock()
	defer m.addMu.Unlock()
	if err := m.checkSingleLibrary(ctx, lib.Kind); err != nil {
		return err
	}
	return m.store.AddLibrary(ctx, lib)
}

// checkSingleLibrary refuses a second library of a kind that allows one.
func (m *Manager) checkSingleLibrary(ctx context.Context, kind string) error {
	if spec, ok := m.SessionSpec(kind); !ok || !spec.SingleLibrary {
		return nil
	}
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if lib.Kind == kind {
			return Detailed{Reason{CodeKindAdded, "Already added as " + lib.Name}, lib.Name}
		}
	}
	return nil
}

// HostPaths maps each path to the host path it stands for, or to itself.
// In a Flatpak every picked folder is its own document portal path, so a
// folder and its subfolder share no prefix until resolved.
type HostPaths func(ctx context.Context, paths []string) map[string]string

// SetHostPaths sets how folder paths are resolved before they are compared.
func (m *Manager) SetHostPaths(f HostPaths) { m.hostPaths.Store(&f) }

// checkConflicts refuses a library config whose new folders don't exist or
// lie in another library's folder, or whose server account another library
// already has. before is the config being edited, nil for a new library;
// what it already had isn't checked again. name is the library's own name.
func (m *Manager) checkConflicts(ctx context.Context, id, name string, before, config map[string]any) error {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return err
	}
	libs = slices.DeleteFunc(libs, func(l source.Library) bool { return l.ID == id })
	had, folders := source.ConfigFolders(before), source.ConfigFolders(config)
	var added []string
	for _, folder := range folders {
		if slices.Contains(had, folder) {
			continue
		}
		if st, err := os.Stat(folder); err != nil || !st.IsDir() {
			return Detailed{Reason{CodeFolderNotFound, "Folder not found: " + folder}, folder}
		}
		added = append(added, folder)
	}
	host := m.resolveFolders(ctx, libs, added, folders)
	for _, folder := range added {
		for _, other := range folders {
			// Nested plain folders in one library are allowed; nested portal
			// folders are two documents over the same files.
			if other == folder || (host(folder) == folder && host(other) == other) {
				continue
			}
			if source.InFolder(host(folder), host(other)) || source.InFolder(host(other), host(folder)) {
				return Detailed{Reason{CodeFolderInLibrary, "Already in " + name}, name}
			}
		}
		for _, lib := range libs {
			for _, root := range source.ConfigFolders(lib.Config) {
				if source.InFolder(host(folder), host(root)) {
					return Detailed{Reason{CodeFolderInLibrary, "Already in " + lib.Name}, lib.Name}
				}
			}
		}
	}
	key, user := serverAccount(config)
	if key == "" || user == "" {
		return nil
	}
	if oldKey, oldUser := serverAccount(before); oldKey == key && strings.EqualFold(oldUser, user) {
		return nil
	}
	for _, lib := range libs {
		if k, u := serverAccount(lib.Config); k == key && strings.EqualFold(u, user) {
			return Detailed{Reason{CodeServerAdded, "Already added as " + lib.Name}, lib.Name}
		}
	}
	return nil
}

// resolveFolders looks up the host paths of added, own and every library's
// folders in one call; without a resolver each path stands for itself.
func (m *Manager) resolveFolders(ctx context.Context, libs []source.Library, added, own []string) func(string) string {
	f := m.hostPaths.Load()
	if f == nil || len(added) == 0 {
		return func(p string) string { return p }
	}
	paths := slices.Concat(added, own)
	for _, lib := range libs {
		paths = append(paths, source.ConfigFolders(lib.Config)...)
	}
	hosts := (*f)(ctx, paths)
	return func(p string) string {
		if h, ok := hosts[p]; ok && filepath.IsAbs(h) {
			return filepath.Clean(h)
		}
		return p
	}
}

// serverAccount is a config's server, as ServerKey, and user name.
func serverAccount(config map[string]any) (key, user string) {
	address, _ := config["url"].(string)
	user, _ = config["username"].(string)
	return source.ServerKey(address), user
}

// dropSecrets undoes a half-added library's credentials; a failure leaves them in the keyring.
func (m *Manager) dropSecrets(id string) {
	if err := m.env.Secrets.Delete(id); err != nil {
		log.Warnf("library %s: can't remove its stored credentials: %v", id, err)
	}
}

func (m *Manager) Remove(ctx context.Context, id string) error {
	m.await(ctx, id)
	defer m.endWrites(id)()
	m.stopWalk(ctx, id)
	if err := m.store.RemoveLibrary(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	src := m.sources[id]
	delete(m.sources, id)
	delete(m.errs, id)
	delete(m.down, id)
	delete(m.why, id)
	delete(m.refused, id)
	delete(m.held, id)
	delete(m.pacers, id)
	m.changes.Add(1)
	delete(m.syncOff, id)
	delete(m.shorts, id)
	delete(m.queueOff, id)
	delete(m.shown, id)
	delete(m.lists, id)
	// The user removed it: the queue passes over its tracks without a notice
	// until the player drops them.
	m.noticed[id] = true
	m.mu.Unlock()
	if src != nil {
		_ = src.Close()
	}
	// It names the server's address.
	if dir := cmp.Or(m.env.StateDir, m.env.CacheDir); dir != "" {
		if err := os.Remove(reach.StateFile(dir, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warnf("library %s: can't remove what was known of its server: %v", id, err)
		}
	}
	m.removeShelfKinds(id)
	if off := m.offline.Load(); off != nil {
		if err := (*off).Clear(ctx, id); err != nil {
			log.Warnf("clear the cache of library %s: %v", id, err)
		}
	}
	m.removeCovers(id)
	return m.env.Secrets.Delete(id)
}

// removeShelfKinds deletes what was learned of the shelves of an account.
func (m *Manager) removeShelfKinds(id string) {
	dir := cmp.Or(m.env.StateDir, m.env.CacheDir)
	if dir == "" {
		return
	}
	if err := os.Remove(source.ShelfKindsFile(dir, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warnf("library %s: can't remove what was learned of its shelves: %v", id, err)
	}
}

// removeCovers deletes the covers cached for one library. An id that isn't a
// plain file name would delete something else.
func (m *Manager) removeCovers(id string) {
	if m.env.CacheDir == "" || id == "." || id == ".." || filepath.Base(id) != id {
		return
	}
	if err := os.RemoveAll(filepath.Join(m.env.CacheDir, "covers", id)); err != nil {
		log.Warnf("library %s: can't remove its covers: %v", id, err)
	}
}
