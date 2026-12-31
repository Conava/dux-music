package cache

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

func (c *Cache) loadRules() {
	m, err := readFile(c.cfg.ConfigDir)
	if err != nil {
		log.Warnf("cache: the rules in cache.json are unreadable: %v", err)
	}
	if err == nil {
		if err = wantList(m, "rules"); err != nil {
			log.Warnf("cache: %v", err)
		}
	}
	c.ruleList, c.unknownRules = parseRules(m["rules"], "")
	c.rulesUnread = err != nil
}

// rules lists the rules that apply to a server library: its own and those
// for all server libraries it can resolve. Only enabled server libraries
// cache.
func (c *Cache) rules(ctx context.Context, libID string) ([]Rule, source.Source, bool) {
	lib, err := c.cfg.Libraries.Library(ctx, libID)
	if err != nil || !lib.Enabled {
		return nil, nil, false
	}
	src, err := c.cfg.Libraries.Get(libID)
	if err != nil {
		return nil, nil, false
	}
	if _, remote := src.(source.Pinger); !remote {
		return nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []Rule{}
	for _, r := range c.ruleList {
		if r.Library == libID || (r.Library == "" && supports(src, r.Kind)) {
			out = append(out, r)
		}
	}
	return out, src, true
}

// servers lists the libraries rules apply to.
func (c *Cache) servers(ctx context.Context) ([]string, error) {
	infos, err := c.cfg.Libraries.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the sources: %w", err)
	}
	var out []string
	for _, info := range infos {
		if _, _, ok := c.rules(ctx, info.ID); ok {
			out = append(out, info.ID)
		}
	}
	return out, nil
}

// editRules applies edit to the rules and saves them to cache.json.
func (c *Cache) editRules(edit func([]Rule) ([]Rule, error)) error {
	return c.editAll(func(list []Rule, unknown []any) ([]Rule, []any, error) {
		list, err := edit(list)
		return list, unknown, err
	})
}

// editAll is editRules with the entries this version can't read.
func (c *Cache) editAll(edit func([]Rule, []any) ([]Rule, []any, error)) error {
	c.rulesMu.Lock()
	defer c.rulesMu.Unlock()
	return c.editLocked(edit)
}

// editLocked is editAll with rulesMu held.
func (c *Cache) editLocked(edit func([]Rule, []any) ([]Rule, []any, error)) error {
	c.mu.Lock()
	list, unknown := slices.Clone(c.ruleList), slices.Clone(c.unknownRules)
	c.mu.Unlock()
	list, unknown, err := edit(list, unknown)
	if err != nil {
		return err
	}
	out := make([]any, 0, len(list)+len(unknown))
	for _, r := range list {
		out = append(out, r.saved())
	}
	if err := c.writeKey("rules", append(out, unknown...)); err != nil {
		return err
	}
	c.mu.Lock()
	c.ruleList, c.unknownRules, c.full, c.rulesUnread = list, unknown, false, false
	c.mu.Unlock()
	return nil
}

// checkScope says whether a rule of kind can cover scope: a working server
// library that resolves it, or "" for all of them.
func (c *Cache) checkScope(ctx context.Context, scope, kind string) error {
	if scope == "" {
		return nil
	}
	_, src, ok := c.rules(ctx, scope)
	if !ok {
		return fmt.Errorf("source %s isn't a working server source", scope)
	}
	if !supports(src, kind) {
		return fmt.Errorf("this server can't keep %s offline", kind)
	}
	return nil
}

// AddRule adds an offline rule for library scope, "" for all server
// libraries, and syncs it; scope "" with kind playlist keeps a local
// playlist, which can hold tracks of every server library.
func (c *Cache) AddRule(ctx context.Context, scope string, r Rule) error {
	r.ID = source.Clean(r.ID)
	if scope == "" && r.Kind == KindPlaylist {
		return c.keepLocal(ctx, r, true)
	}
	r.Library = scope
	r, err := validRule(r)
	if err != nil {
		return err
	}
	if err := c.checkScope(ctx, r.Library, r.Kind); err != nil {
		return err
	}
	err = c.editRules(func(rules []Rule) ([]Rule, error) {
		if slices.ContainsFunc(rules, r.same) {
			return nil, errUnchanged
		}
		return append(rules, r), nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	if err != nil {
		return err
	}
	if it, ok := itemOf(r.Library, r.key()); ok {
		c.notify.Touch([]transfer.Ref{it})
	}
	c.Spawn(func() {
		for _, lib := range c.scopeLibraries(c.ctx, r.Library) {
			c.Sync(c.ctx, lib, func(k string) bool { return k == r.key() })
		}
	})
	c.changed()
	return nil
}

// scopeLibraries lists the libraries a rule of scope covers.
func (c *Cache) scopeLibraries(ctx context.Context, scope string) []string {
	if scope != "" {
		return []string{scope}
	}
	libs, err := c.servers(ctx)
	if err != nil {
		log.Warnf("cache: %v", err)
	}
	return libs
}

var errUnchanged = errors.New("unchanged")

// globalKinds can cover all server libraries at once.
var globalKinds = []string{KindEverything, KindFavorites, KindPlayed, KindMostPlayed}

// UpdateRule changes a dynamic rule's limit, or moves a rule to another
// scope ("" for all server libraries); nil leaves either as it is.
func (c *Cache) UpdateRule(ctx context.Context, scope, kind, id string, limit *Limit, newScope *string) error {
	old := Rule{Kind: kind, ID: source.Clean(id), Library: scope}
	if limit != nil {
		if err := validLimit(limit); err != nil {
			return err
		}
	}
	moved := newScope != nil && *newScope != scope
	if moved {
		if !slices.Contains(globalKinds, kind) {
			return fmt.Errorf("a %s rule can't change its source", kind)
		}
		if err := c.checkScope(ctx, *newScope, kind); err != nil {
			return err
		}
	}
	var r Rule
	var unlinks []func() error
	c.rulesMu.Lock()
	edit := func(rules []Rule) ([]Rule, error) {
		i := slices.IndexFunc(rules, old.same)
		if i < 0 {
			return nil, errors.New("there is no such rule")
		}
		r = rules[i]
		if limit != nil {
			if !r.dynamic() {
				return nil, fmt.Errorf("a %s rule has no limit", kind)
			}
			l := *limit
			r.Limit = &l
		}
		if moved {
			r.Library = *newScope
			if slices.ContainsFunc(rules, r.same) {
				return nil, errors.New("that source already has this rule")
			}
			// Before the rule changes, so no sync drops the old key first: the
			// new key takes over its rows in the library both scopes reach,
			// and the copies stay even when the server can't be listed now.
			if lib := cmp.Or(scope, *newScope); scope == "" || *newScope == "" {
				if _, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO covers (library_id, id, rule, static)
					SELECT library_id, id, ?, static FROM covers WHERE library_id = ? AND rule = ?`, r.key(), lib, old.key()); err != nil {
					return nil, err
				}
			}
		}
		rules[i] = r
		return rules, nil
	}
	err := c.editLocked(func(rules []Rule, unknown []any) ([]Rule, []any, error) {
		rules, err := edit(rules)
		return rules, unknown, err
	})
	if err == nil && moved {
		// The libraries the rule has left. Its new key has its rows already in
		// the one both scopes reach.
		var had []string
		had, err = column(context.WithoutCancel(ctx), c.db, "SELECT DISTINCT library_id FROM covers WHERE rule = ?", old.key())
		for _, lib := range had {
			if err == nil && (scope == "" || lib == scope) && (old.key() != r.key() || (*newScope != "" && lib != *newScope)) {
				var unlink func() error
				if unlink, err = c.releaseRule(ctx, lib, old.key()); err == nil {
					unlinks = append(unlinks, unlink)
				}
			}
		}
	}
	c.rulesMu.Unlock()
	for _, unlink := range unlinks {
		err = errors.Join(err, unlink())
	}
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	libs := c.scopeLibraries(ctx, scope)
	if moved {
		libs = c.scopeLibraries(ctx, "")
		if scope != "" && *newScope != "" {
			libs = []string{scope, *newScope}
		}
	}
	// The new key covers its tracks before the old one is dropped, so the
	// copies both hold stay.
	c.Spawn(func() {
		for _, lib := range libs {
			if r.dynamic() {
				c.refresh(c.ctx, lib, true)
			}
			c.Sync(c.ctx, lib, func(k string) bool { return k == r.key() })
		}
	})
	c.changed()
	return nil
}

// RemoveRule removes a rule and deletes the copies no other rule holds.
func (c *Cache) RemoveRule(ctx context.Context, scope string, r Rule) error {
	r.ID = source.Clean(r.ID)
	if scope == "" && r.Kind == KindPlaylist {
		return c.keepLocal(ctx, r, false)
	}
	r.Library = scope
	// No sync releases stale coverage between the save and the copies going.
	c.rulesMu.Lock()
	var unlink func() error
	err := c.editLocked(func(rules []Rule, unknown []any) ([]Rule, []any, error) {
		return slices.DeleteFunc(rules, r.same), unknown, nil
	})
	if err == nil {
		unlink, err = c.releaseRule(ctx, scope, r.key())
	}
	c.rulesMu.Unlock()
	if err != nil {
		return err
	}
	if err := unlink(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	for _, lib := range c.scopeLibraries(ctx, scope) {
		c.Sync(ctx, lib, none)
	}
	c.forgetLists(func(k listKey) bool { return k.key == r.key() && (scope == "" || k.library == scope) })
	if it, ok := itemOf(scope, r.key()); ok {
		c.notify.Touch([]transfer.Ref{it})
	}
	c.changed()
	return nil
}

// forgetLibraries drops the rules and exclusions of libraries that were
// removed; infos lists every library.
func (c *Cache) forgetLibraries(infos []library.Info) {
	known := map[string]bool{}
	for _, info := range infos {
		known[info.ID] = true
	}
	c.forgetExclusions(known)
	c.forgetLists(func(k listKey) bool { return !known[k.library] })
	gone := func(r Rule) bool { return r.Library != "" && !known[r.Library] }
	goneRaw := func(v any) bool {
		m, _ := v.(map[string]any)
		lib, _ := m["library"].(string)
		return lib != "" && !known[lib]
	}
	c.mu.Lock()
	stale := slices.ContainsFunc(c.ruleList, gone) || slices.ContainsFunc(c.unknownRules, goneRaw)
	c.mu.Unlock()
	if !stale {
		return
	}
	err := c.editAll(func(rules []Rule, unknown []any) ([]Rule, []any, error) {
		return slices.DeleteFunc(rules, gone), slices.DeleteFunc(unknown, goneRaw), nil
	})
	if err != nil {
		log.Warnf("cache: drop the rules of removed libraries: %v", err)
		return
	}
	c.changed()
}

func hasKind(rules []Rule, kind string) bool {
	return slices.ContainsFunc(rules, func(r Rule) bool { return r.Kind == kind })
}
