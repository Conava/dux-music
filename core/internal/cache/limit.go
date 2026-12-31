package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// The size limit and the local playlists kept on this device live in
// $XDG_CONFIG_HOME/dmusic/cache.json, so clearing the cache directory
// doesn't reset them. Keys this version doesn't know are kept when it is
// rewritten.

func limitPath(dir string) string { return filepath.Join(dir, "cache.json") }

// SeedRules gives a new install its rule, before the cache opens: what was
// played is kept on this device. It is saved once, so removing it lasts. A
// cache.json that is already there, readable or not, is left alone.
func SeedRules(configDir string) error {
	if _, err := os.Stat(limitPath(configDir)); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	rule := Rule{Kind: KindPlayed, Limit: &Limit{Bytes: DefaultLimit}}
	data, err := json.MarshalIndent(map[string]any{"rules": []any{rule.saved()}}, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(limitPath(configDir), data, 0o600)
}

// OnlySeeded says whether the one rule in cache.json is the one a new install
// gets.
func OnlySeeded(configDir string) bool {
	m, err := readFile(configDir)
	if err != nil {
		return false
	}
	got, errGot := json.Marshal(m["rules"])
	rule := Rule{Kind: KindPlayed, Limit: &Limit{Bytes: DefaultLimit}}
	data, errSeed := json.Marshal([]any{rule.saved()})
	// Through any, so both have their keys in the same order.
	var seed any
	if errors.Join(errGot, errSeed, json.Unmarshal(data, &seed)) != nil {
		return false
	}
	want, err := json.Marshal(seed)
	return err == nil && string(got) == string(want)
}

// readFile reads cache.json; a missing file is empty.
func readFile(dir string) (map[string]any, error) {
	m := map[string]any{}
	data, err := os.ReadFile(limitPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	return m, err
}

func loadLimit(dir string) int64 {
	m, err := readFile(dir)
	if err != nil {
		log.Warnf("cache: the limit in cache.json is unreadable, using the default: %v", err)
	}
	if v, ok := m["limitBytes"].(float64); ok && v >= minLimit {
		return int64(v)
	}
	return DefaultLimit
}

// keepEveryCopy raises the limit when cache.json can't be read: the one it held
// is lost, and the default could evict what the user made room for.
func (c *Cache) keepEveryCopy(ctx context.Context) error {
	if _, err := readFile(c.cfg.ConfigDir); err == nil {
		return nil
	}
	var used int64
	if err := c.db.QueryRowContext(ctx, "SELECT coalesce(sum(size), 0) FROM entries").Scan(&used); err != nil {
		return err
	}
	// Whole gigabytes, as the settings slider has them.
	c.limit = max(c.limit, (used+1e9-1)/1e9*1e9)
	log.Warnf("cache: the size limit is lost, using %d GB", c.limit/1e9)
	return nil
}

// SetLimit changes the size limit and evicts down to it.
func (c *Cache) SetLimit(ctx context.Context, bytes int64) error {
	if bytes < minLimit {
		return fmt.Errorf("the limit must be at least %d MB", int64(minLimit/1e6))
	}
	if err := c.writeKey("limitBytes", bytes); err != nil {
		return err
	}
	c.mu.Lock()
	raised := bytes > c.limit
	c.limit, c.full = bytes, false
	c.mu.Unlock()
	if raised {
		c.Spawn(func() { c.syncAll(c.ctx, all) })
	}
	err := c.evict(ctx, source.Ref{}, false)
	c.changed()
	return err
}

// Resync syncs every library again, for lists that weren't there before.
func (c *Cache) Resync(ctx context.Context) {
	c.syncAll(ctx, all)
	c.changed()
}

// syncAll syncs every library.
func (c *Cache) syncAll(ctx context.Context, match func(key string) bool) {
	infos, err := c.cfg.Libraries.List(ctx)
	if err != nil {
		return
	}
	for _, info := range infos {
		c.Sync(ctx, info.ID, match)
	}
}

func (c *Cache) writeKey(key string, v any) error {
	return c.editFile(func(m map[string]any) { m[key] = v })
}

// editFile changes cache.json in one read-modify-write. A file that doesn't
// parse is moved aside to cache.json.bad rather than overwritten.
func (c *Cache) editFile(edit func(m map[string]any)) error {
	c.fileMu.Lock()
	defer c.fileMu.Unlock()
	path := limitPath(c.cfg.ConfigDir)
	m, err := readFile(c.cfg.ConfigDir)
	if err != nil {
		log.Warnf("cache: %s is unreadable, moved aside: %v", path, err)
		if err := os.Rename(path, path+".bad"); err != nil {
			return err
		}
		m = map[string]any{}
		c.mu.Lock()
		m["limitBytes"] = c.limit
		c.mu.Unlock()
	}
	edit(m)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, data, 0o600)
}

func (c *Cache) localPlaylists() []string {
	ids, err := c.readPlaylists()
	if err != nil {
		log.Warnf("cache: the playlists in cache.json are unreadable: %v", err)
	}
	return ids
}

func (c *Cache) readPlaylists() ([]string, error) {
	c.fileMu.Lock()
	defer c.fileMu.Unlock()
	m, err := readFile(c.cfg.ConfigDir)
	if err == nil {
		err = wantList(m, "localPlaylists")
	}
	return playlistIDs(m), err
}

// wantList refuses a value of key that is no list: what it names is unknown
// then, not nothing.
func wantList(m map[string]any, key string) error {
	if _, ok := m[key].([]any); !ok && m[key] != nil {
		return fmt.Errorf("%s in cache.json is not a list", key)
	}
	return nil
}

func playlistIDs(m map[string]any) []string {
	out := []string{}
	list, _ := m["localPlaylists"].([]any)
	for _, v := range list {
		if id, ok := v.(string); ok && id != "" {
			out = append(out, id)
		}
	}
	return out
}

// keepLocal keeps a local playlist on this device or lets it go.
func (c *Cache) keepLocal(ctx context.Context, r Rule, keep bool) error {
	if r.Kind != KindPlaylist || r.ID == "" {
		return errors.New("only playlists of this device can be kept without a source")
	}
	key := localPrefix + r.ID
	var unlink func() error
	c.rulesMu.Lock()
	err := c.editFile(func(m map[string]any) {
		list := slices.DeleteFunc(playlistIDs(m), func(x string) bool { return x == r.ID })
		if keep {
			list = append(list, r.ID)
		}
		m["localPlaylists"] = list
	})
	if err == nil && !keep {
		unlink, err = c.releaseRule(ctx, "", key)
	}
	c.rulesMu.Unlock()
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.full = false
	c.mu.Unlock()
	if keep {
		c.Spawn(func() { c.syncAll(c.ctx, func(k string) bool { return k == key }) })
	} else {
		if err := unlink(); err != nil {
			return err
		}
		c.syncAll(context.WithoutCancel(ctx), none)
	}
	c.changed()
	return nil
}

// LocalPlaylistChanged resyncs after a kept local playlist was edited.
func (c *Cache) LocalPlaylistChanged(ctx context.Context, id string) {
	if slices.Contains(c.localPlaylists(), id) {
		c.syncAll(ctx, func(k string) bool { return k == localPrefix+id })
	}
}
