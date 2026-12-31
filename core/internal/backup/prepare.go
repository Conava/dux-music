package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// maxScrobbles is what the scrobble queue holds.
const maxScrobbles = 1000

// builder builds the files of a restore next to their targets. The current
// files are only read.
type builder struct {
	ctx      context.Context
	d        Dirs
	in, work string
	modes    map[string]string
	undo     bool
	ops      []operation
	// knownMarks says the backup's marks need no conversion.
	knownMarks bool
	// leftOut is what the backup couldn't read and copied what the copy for
	// Undo holds.
	leftOut []string
	current Manifest
	// aside are the targets that hold a damaged file.
	aside map[string]bool
	// forget are libraries whose stored login belongs to another server than
	// the one the backup names, stale those gone or reading other data, moved
	// the latter without the removed ones. had are the libraries here before,
	// restored those there will be.
	forget, stale, moved, had, restored []string
	// renamed holds the backup's files with this device's source ids, and
	// folders what its sources get from the backup's.
	renamed string
	folders []folder
	// adopted are the sources here that take the backup's own of the same
	// account, whose waiting changes therefore still belong to them.
	adopted []string
	// marked are the items the sources here have a mark for, and owed the
	// hearts of the backup to send to their accounts.
	marked map[[3]string]bool
	owed   []pendingmarks.Change
}

// dbsOf are the databases a part is read from.
var dbsOf = map[string]func(Dirs) string{
	"libraries": Dirs.libraryDB, "favorites": Dirs.libraryDB, "playlists": Dirs.playlistsDB,
	"history": Dirs.historyDB, "hidden": Dirs.historyDB,
}

// besides are the files of a part that lie next to its database. No copy holds
// the part when the database is damaged, so they are kept like it.
var besides = map[string]func(Dirs) string{"favorites": Dirs.pendingPath, "hidden": Dirs.uiState}

// prepare makes the copy for Undo and every new file, and lists what finishes
// the restore.
func prepare(ctx context.Context, d Dirs, req request, secrets Secrets, version string) (commit, error) {
	c := commit{Undo: req.Undo}
	for _, p := range Parts {
		if _, ok := req.Modes[p]; ok {
			c.Parts = append(c.Parts, p)
		}
	}
	if err := intact(d.unpacked(), req); err != nil {
		return c, err
	}
	work, err := scratch(d)
	if err != nil {
		return c, err
	}
	defer os.RemoveAll(work)
	b := &builder{ctx: ctx, d: d, in: d.unpacked(), work: work, modes: req.Modes, undo: req.Undo,
		leftOut: req.Manifest.LeftOut, knownMarks: req.Manifest.KnownMarks, aside: map[string]bool{}}

	before := slices.Clone(c.Parts)
	// Replacing the libraries takes the favorites of the removed ones along,
	// and one that moved loses what waits to be sent.
	if req.Modes["libraries"] == Replace {
		for _, p := range []string{"favorites", "scrobbles"} {
			if !slices.Contains(before, p) {
				before = append(before, p)
			}
		}
	}
	undo := filepath.Join(work, "before")
	// Only a damaged database may be replaced without a copy of it.
	damaged := map[string]bool{}
	m, err := collect(ctx, d, undo, version, before, func(part string, err error) bool {
		db := dbsOf[part]
		if db == nil || !Corrupt(err) {
			return false
		}
		damaged[db(d)] = true
		return true
	})
	if err != nil {
		return c, fmt.Errorf("copy the current data: %w", err)
	}
	if err := wholly(d, req, damaged); err != nil {
		return c, err
	}
	maps.Copy(b.aside, damaged)
	b.current = m
	for _, name := range m.LeftOut {
		switch name {
		case "hidden/hidden.json":
			b.aside[d.uiState()] = true
		case "settings/scrobble.json":
			b.aside[d.scrobbles()] = true
		case "favorites/pending.json":
			b.aside[d.pendingPath()] = true
		default:
			if path, ok := d.target(name); ok {
				b.aside[path] = true
			}
		}
	}
	step()

	if err := b.takeIDs(req.Manifest); err != nil {
		return c, err
	}
	for _, build := range []func() error{b.settings, b.rules, b.library, b.pending, b.playlists, b.history, b.scrobbles, b.hidden, b.lyrics} {
		if err := build(); err != nil {
			return c, err
		}
		step()
	}
	if len(b.forget) > 0 {
		if err := secrets.Check(); err != nil {
			return c, noKeyring(err)
		}
	}
	// Last, so that a restore which fails above keeps the older copies.
	archive, err := b.archive(undo, m)
	switch {
	case err != nil:
	case req.Undo:
		if err = b.pop(); err == nil {
			err = b.push(keptNames, archive)
		}
	default:
		err = b.push(slotNames, archive)
	}
	if err != nil {
		return c, fmt.Errorf("copy the current data: %w", err)
	}
	c.Ops, c.Forget, c.Stale = b.ops, b.forget, b.stale
	keep := maps.Clone(b.aside)
	for part, path := range besides {
		if damaged[dbsOf[part](d)] {
			keep[path(d)] = true
		}
	}
	for i, op := range c.Ops {
		if path, _ := d.target(op.Name); keep[path] && exists(path) {
			c.Ops[i].Aside = strings.TrimPrefix(atomicfile.Aside(path), path)
		}
	}
	return c, nil
}

// intact checks the unpacked files of the chosen parts: one that went missing
// or lost its content would read as "the backup has none".
func intact(dir string, req request) error {
	for name, want := range req.Manifest.Files {
		if req.Modes[partOf(name)] == "" {
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return damaged(name + " is gone")
		}
		sum, err := checksum(f)
		f.Close()
		if err != nil {
			return err
		}
		if sum != want.SHA256 {
			return damaged(name + " doesn't match its checksum")
		}
	}
	return nil
}

// wholly refuses to replace a damaged database unless every part kept in it is
// replaced: the rest of it would be lost.
func wholly(d Dirs, req request, damaged map[string]bool) error {
	var names, tick []string
	short := false
	for _, db := range []string{d.libraryDB(), d.playlistsDB(), d.historyDB()} {
		if !damaged[db] {
			continue
		}
		var parts []string
		replaced := true
		for _, p := range Parts {
			if at := dbsOf[p]; at == nil || at(d) != db {
				continue
			}
			if !hasPart(req.Manifest, p) {
				short, replaced = true, false
				continue
			}
			parts = append(parts, p)
			replaced = replaced && req.Modes[p] == Replace
		}
		if !replaced {
			names = append(names, filepath.Base(db))
			tick = append(tick, parts...)
		}
	}
	switch {
	case len(names) == 0:
		return nil
	case short:
		return &refusal{reason: reasonDamaged, err: fmt.Errorf("damaged: %s; restore a full backup first", strings.Join(names, " and "))}
	}
	slices.SortFunc(tick, func(a, b string) int { return slices.Index(Parts, a) - slices.Index(Parts, b) })
	return &refusal{reason: reasonDamaged, tick: tick, err: fmt.Errorf("damaged: %s; restore %s with replace", strings.Join(names, " and "), strings.Join(tick, " and "))}
}

// there says a current database can be read.
func (b *builder) there(path string) bool { return exists(path) && !b.aside[path] }

// left says the backup doesn't hold this because it couldn't be read.
func (b *builder) left(name string) bool { return slices.Contains(b.leftOut, name) }

// archive writes what the restore replaces, collected in dir, into one checked
// backup file.
func (b *builder) archive(dir string, m Manifest) (string, error) {
	// Waiting plays are only changed for a library that moved: putting them back
	// otherwise would send again what went out since.
	if b.modes["scrobbles"] == "" && len(b.moved) == 0 {
		delete(m.Parts, "scrobbles")
		delete(m.Files, "scrobbles/scrobble-queue.json")
	}
	// A login that goes takes its header values with it, so the copy must not
	// name them.
	if _, ok := m.Files["libraries/libraries.json"]; ok && len(b.forget) > 0 {
		path := filepath.Join(dir, "libraries/libraries.json")
		var libs []source.Library
		if err := readJSON(path, &libs); err != nil {
			return "", err
		}
		for _, l := range libs {
			if slices.Contains(b.forget, l.ID) {
				dropSignIn(l.Config)
			}
		}
		if err := writeJSON(path, libs); err != nil {
			return "", err
		}
		if err := addFile(&m, dir, "libraries/libraries.json"); err != nil {
			return "", err
		}
	}
	archive := filepath.Join(b.work, "before"+Ext)
	check := restorable(b.ctx, b.work)
	return archive, writeArchive(archive, dir, m, func(written string) error {
		// The copies are in the archive now; checking it needs their room.
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		return check(written)
	})
}

// push keeps the archive as the newest of the named files and drops the oldest.
func (b *builder) push(names []string, archive string) error {
	for i := len(names) - 1; i > 0; i-- {
		if src, _ := b.d.target(names[i-1]); exists(src) {
			if err := b.put(names[i], src); err != nil {
				return err
			}
		}
	}
	return b.put(names[0], archive)
}

// pop drops the newest copy for Undo, which is being restored.
func (b *builder) pop() error {
	for i, name := range slotNames {
		if i+1 < len(slotNames) && exists(b.d.slot(i+1)) {
			if err := b.put(name, b.d.slot(i+1)); err != nil {
				return err
			}
		} else if exists(b.d.slot(i)) {
			b.remove(name)
		}
	}
	return nil
}

// put stages the file src under a target's name, as a second name for the same
// bytes where the file system can. src must not be written to afterwards.
func (b *builder) put(name, src string) error {
	path, err := b.stagedPath(name)
	if err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := errors.Join(f.Chmod(0o600), f.Sync()); err != nil {
		return err
	}
	if os.Link(src, path) != nil {
		return b.stageFile(name, f)
	}
	syncDir(filepath.Dir(path))
	b.ops = append(b.ops, operation{Name: name})
	return nil
}

// stagedPath is where a target's new file waits, with nothing there.
func (b *builder) stagedPath(name string) (string, error) {
	path, ok := b.d.target(name)
	if !ok {
		return "", fmt.Errorf("unknown file %q", name)
	}
	// A folder in the way would stop the rename after the commit.
	if st, err := os.Lstat(path); err == nil && st.IsDir() {
		return "", fmt.Errorf("%s is a folder", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.Remove(path + staged); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return path + staged, nil
}

func (b *builder) write(name string, data []byte) error {
	return b.stageFile(name, bytes.NewReader(data))
}

func (b *builder) writeJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return b.write(name, data)
}

func (b *builder) stageFile(name string, r io.Reader) error {
	path, err := b.stagedPath(name)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, r); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	b.ops = append(b.ops, operation{Name: name})
	return out.Close()
}

func (b *builder) remove(name string) {
	b.ops = append(b.ops, operation{Name: name, Delete: true})
}

// from is the path of a file of the backup, "" when it has none.
func (b *builder) from(name string) string {
	if b.renamed != "" && exists(filepath.Join(b.renamed, name)) {
		return filepath.Join(b.renamed, name)
	}
	path := filepath.Join(b.in, name)
	if !exists(path) {
		return ""
	}
	return path
}

// replace makes a target the backup's file, or removes it when the backup
// has none.
func (b *builder) replace(name string) error {
	if src := b.from(name); src != "" {
		return b.put(name, src)
	}
	if !b.left(name) {
		b.remove(name)
	}
	return nil
}

func (b *builder) settings() error {
	if b.modes["settings"] == "" {
		return nil
	}
	for _, name := range []string{"settings/ui-settings.json", "settings/devices.json", "settings/lyrics.json"} {
		if err := b.replace(name); err != nil {
			return err
		}
	}
	if err := b.playback(); err != nil {
		return err
	}
	return b.accounts()
}

// deviceKeys are the settings about this machine, which a restore keeps: its
// login entry, its backup folder, its proxy, and whether its user has answered
// the notice about online services.
var deviceKeys = []string{"startAtLogin", "backupFolder", "backupInterval", "proxyUrl", "proxyBypassLocal", "servicesSeen"}

func (b *builder) playback() error {
	const name = "settings/settings.json"
	if b.left(name) {
		return nil
	}
	var cur, next map[string]json.RawMessage
	if path, _ := b.d.target(name); readJSON(path, &cur) != nil {
		cur = nil
	}
	if src := b.from(name); src != "" {
		if err := readJSON(src, &next); err != nil {
			return err
		}
	}
	touched := false
	for _, k := range deviceKeys {
		mine, keep := cur[k]
		_, theirs := next[k]
		if !keep && !theirs {
			continue
		}
		touched = true
		delete(next, k)
		if keep {
			if next == nil {
				next = map[string]json.RawMessage{}
			}
			next[k] = mine
		}
	}
	if !touched || next == nil {
		return b.replace(name)
	}
	return b.writeJSON(name, next)
}

// accounts takes the backup's keys into scrobble.json and keeps the rest,
// which is about the accounts signed in here.
func (b *builder) accounts() error {
	const name = "settings/scrobble.json"
	if b.left(name) {
		return nil
	}
	var cur, next map[string]json.RawMessage
	if err := readJSON(b.d.scrobbles(), &cur); err != nil {
		log.Warnf("backup: scrobble.json is unreadable and replaced: %v", err)
		cur = nil
	}
	if src := b.from(name); src != "" {
		if err := readJSON(src, &next); err != nil {
			return err
		}
	}
	if cur == nil {
		cur = map[string]json.RawMessage{}
	}
	for _, k := range scrobbleKeys {
		delete(cur, k)
		if v, ok := next[k]; ok {
			cur[k] = v
		}
	}
	if len(cur) == 0 {
		b.remove(name)
		return nil
	}
	return b.writeJSON(name, cur)
}

func (b *builder) rules() error {
	if b.modes["rules"] == "" {
		return nil
	}
	return errors.Join(b.replace("rules/cache.json"), b.replace("rules/save-rules.json"))
}

// workCopy copies a database that can be read into the scratch folder.
func (b *builder) workCopy(src string) (string, error) {
	path := filepath.Join(b.work, filepath.Base(src))
	if !b.there(src) {
		return path, nil
	}
	return path, snapshot(b.ctx, src, path)
}

// putDB stages a closed database and folds the log of the one it replaces
// into its file, which can then be moved alone.
func (b *builder) putDB(name, path string) error {
	if err := sealDB(b.ctx, path); err != nil {
		return err
	}
	if cur, _ := b.d.target(name); b.there(cur) {
		if err := sealDB(b.ctx, cur); err != nil {
			log.Warnf("backup: %v", err)
		}
	}
	return b.put(name, path)
}

// library writes libraries and favorites, which live in one database.
func (b *builder) library() error {
	libMode, favMode := b.modes["libraries"], b.modes["favorites"]
	if libMode == "" && favMode == "" {
		return nil
	}
	var libs []source.Library
	if src := b.from("libraries/libraries.json"); libMode != "" && src != "" {
		var err error
		if libs, err = readLibraries(src); err != nil {
			return err
		}
	}
	var picks []library.Pick
	if libMode != "" {
		if err := b.read("libraries/picks.json", &picks); err != nil {
			return err
		}
	}
	var marks []library.Mark
	if favMode != "" {
		if err := b.read("favorites/marks.json", &marks); err != nil {
			return err
		}
		if !b.knownMarks {
			if err := b.asAccounts(marks); err != nil {
				return err
			}
		}
	}
	current := b.d.libraryDB()
	// Without a database and with nothing to put into one there is nothing to do.
	if !b.there(current) && len(libs) == 0 && len(marks) == 0 {
		return nil
	}
	path, err := b.workCopy(current)
	if err != nil {
		return err
	}
	s, err := library.Open(b.ctx, path)
	if err != nil {
		return err
	}
	defer s.Close()
	here, err := s.Libraries(b.ctx)
	if err != nil {
		return err
	}
	mine, err := s.Marks(b.ctx)
	if err != nil {
		return err
	}
	b.marked = map[[3]string]bool{}
	// Replacing the favorites leaves none of the marks here.
	if favMode != Replace {
		for _, m := range mine {
			b.marked[[3]string{m.Library, m.Kind, m.ID}] = true
		}
	}
	if favMode != "" {
		if marks, err = b.keepAccounts(here, marks, b.marked); err != nil {
			return err
		}
	}
	if libMode != "" {
		if err := b.changedServers(s, libs); err != nil {
			return err
		}
		if err := s.RestoreLibraries(b.ctx, libs, libMode == Replace); err != nil {
			return err
		}
		if err := s.RestorePicks(b.ctx, picks, libMode == Replace); err != nil {
			return err
		}
		if err := b.addFolders(s); err != nil {
			return err
		}
	}
	if favMode != "" {
		if err := s.RestoreMarks(b.ctx, marks, favMode == Replace); err != nil {
			return err
		}
	}
	restored, err := s.Libraries(b.ctx)
	if err != nil {
		return err
	}
	for _, l := range restored {
		b.restored = append(b.restored, l.ID)
	}
	// Without a change of the libraries, those there will be are those here.
	if libMode == "" {
		b.had = b.restored
	}
	if err := s.Close(); err != nil {
		return err
	}
	return b.putDB("data/library.db", path)
}

// asAccounts converts by the libraries and queue the backup holds.
func (b *builder) asAccounts(marks []library.Mark) error {
	src := b.from("libraries/libraries.json")
	if src == "" {
		return nil
	}
	libs, err := readLibraries(src)
	if err != nil {
		return err
	}
	var p pending
	if err := b.read("favorites/pending.json", &p); err != nil {
		return err
	}
	asAccounts(marks, libs, p.Items)
	return nil
}

// read decodes a file of the backup, leaving v as it is when there is none.
func (b *builder) read(name string, v any) error {
	if src := b.from(name); src != "" {
		return readJSON(src, v)
	}
	return nil
}

// dropSignIn removes what only works with values kept in the keyring, or a
// file of this device.
func dropSignIn(config map[string]any) {
	delete(config, source.ConfigHeaders)
	delete(config, source.ConfigClientCert)
}

// changedServers decides what of the stored logins and of the backup's
// connection settings may be used. libs is changed to match.
func (b *builder) changedServers(s *library.Store, libs []source.Library) error {
	cur, err := s.Libraries(b.ctx)
	if err != nil {
		return err
	}
	replace := b.modes["libraries"] == Replace
	for _, c := range cur {
		b.had = append(b.had, c.ID)
		if replace && !slices.ContainsFunc(libs, func(l source.Library) bool { return l.ID == c.ID }) {
			b.stale = append(b.stale, c.ID)
			// The restore being undone brought it, and two undos can bring it
			// back at another address.
			if b.undo && signsIn(c) {
				b.forget = append(b.forget, c.ID)
			}
		}
	}
	for _, l := range libs {
		i := slices.IndexFunc(cur, func(c source.Library) bool { return c.ID == l.ID })
		if i < 0 {
			// A login left behind by a removed library belongs to where that
			// one was. Undo brings back what the app itself removed.
			if !b.undo {
				if signsIn(l) {
					b.forget = append(b.forget, l.ID)
				}
				delete(l.Config, source.ConfigSecondURL)
				delete(l.Config, source.ConfigTrust)
				dropSignIn(l.Config)
			}
			continue
		}
		if !replace {
			continue
		}
		was, _ := cur[i].Config["url"].(string)
		now, _ := l.Config["url"].(string)
		forget := cur[i].Kind != l.Kind || library.OtherServer(was, now) ||
			strings.HasPrefix(strings.ToLower(was), "https:") && strings.HasPrefix(strings.ToLower(now), "http:")
		if forget && (signsIn(l) || signsIn(cur[i])) {
			b.forget = append(b.forget, l.ID)
		}
		if library.OtherData(cur[i], l) {
			b.moved = append(b.moved, l.ID)
			b.stale = append(b.stale, l.ID)
		}
		if !b.undo {
			keepKnown(l.Config, cur[i].Config)
		}
		if forget {
			dropSignIn(l.Config)
		}
	}
	return nil
}

// signsIn says whether a library can have a login in the keyring.
func signsIn(l source.Library) bool {
	anonymous, _ := l.Config[source.ConfigAnonymous].(bool)
	return l.Kind != "local" && !anonymous
}

// keepKnown drops the connection settings of a backup that this device doesn't
// have: a second address or a certificate nobody accepted here, and headers or
// a client certificate without their secrets.
func keepKnown(theirs, mine map[string]any) {
	same := func(key string) bool { return fmt.Sprint(theirs[key]) == fmt.Sprint(mine[key]) }
	for _, key := range []string{source.ConfigSecondURL, source.ConfigHeaders, source.ConfigClientCert} {
		if !same(key) {
			delete(theirs, key)
		}
	}
	accepted, _ := mine[source.ConfigTrust].(map[string]any)
	trust, _ := theirs[source.ConfigTrust].(map[string]any)
	maps.DeleteFunc(trust, func(address string, print any) bool { return fmt.Sprint(accepted[address]) != fmt.Sprint(print) })
	if len(trust) == 0 {
		delete(theirs, source.ConfigTrust)
	}
}

// pending writes the favorite changes still waiting for their servers. Those
// of the backup are taken only for a library that wasn't here: they may have
// been sent since.
func (b *builder) pending() error {
	mode := b.modes["favorites"]
	const name = "favorites/pending.json"
	path := b.d.pendingPath()
	if mode == "" && (len(b.moved) == 0 || !exists(path)) {
		return nil
	}
	var cur, theirs pending
	if err := readJSON(path, &cur); err != nil {
		log.Warnf("backup: pending favorites are unreadable and replaced: %v", err)
	}
	items := []pendingmarks.Change{}
	// Replacing drops this device's own, unless the backup couldn't read its.
	if mode != Replace || b.left(name) {
		for _, c := range cur.Items {
			if !slices.Contains(b.moved, c.Library) {
				items = append(items, c)
			}
		}
	}
	if mode != "" {
		if err := b.read(name, &theirs); err != nil {
			return err
		}
	}
	add := func(c pendingmarks.Change) {
		same := func(x pendingmarks.Change) bool { return x.Library == c.Library && x.Kind == c.Kind && x.ID == c.ID }
		if !slices.ContainsFunc(items, same) {
			items = append(items, c)
		}
	}
	for _, c := range theirs.Items {
		// Where the item has a mark here, the change may have gone out before.
		adopted := slices.Contains(b.adopted, c.Library) && !b.marked[[3]string{c.Library, c.Kind, c.ID}]
		if slices.Contains(b.restored, c.Library) && (b.undo || !slices.Contains(b.had, c.Library) || adopted) {
			add(c)
		}
	}
	for _, c := range b.owed {
		add(c)
	}
	if len(items) == 0 {
		if exists(path) {
			b.remove(name)
		}
		return nil
	}
	return b.writeJSON(name, pending{Version: 1, Items: items})
}

func (b *builder) playlists() error {
	mode := b.modes["playlists"]
	src := b.from("playlists/playlists.db")
	switch {
	case mode == "":
		return nil
	case mode == Replace && src == "":
		b.remove("data/playlists.db")
		return nil
	case mode == Replace || !b.there(b.d.playlistsDB()):
		if src == "" {
			return nil
		}
		return b.putDB("data/playlists.db", src)
	case src == "":
		return nil
	}
	path, err := b.workCopy(b.d.playlistsDB())
	if err != nil {
		return err
	}
	// Opening brings the copy to this version's schema.
	s, err := playlists.Open(b.ctx, path)
	if err != nil {
		return err
	}
	if err := s.Close(); err != nil {
		return err
	}
	if err := errors.Join(addPlaylists(b.ctx, path, src), addFolders(b.ctx, path, src)); err != nil {
		return fmt.Errorf("add the playlists: %w", err)
	}
	return b.putDB("data/playlists.db", path)
}

func addFolders(ctx context.Context, path, src string) error {
	s, err := playlists.Open(ctx, path)
	if err != nil {
		return err
	}
	defer s.Close()
	theirs, err := playlists.Open(ctx, src)
	if err != nil {
		return err
	}
	defer theirs.Close()
	return errors.Join(s.AddFolders(ctx, theirs), theirs.Close(), s.Close())
}

// addPlaylists copies the playlists of src that path doesn't have.
func addPlaylists(ctx context.Context, path, src string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)")
	if err != nil {
		return err
	}
	defer db.Close()
	// ATTACH holds for one connection.
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS theirs", src); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		"CREATE TEMP TABLE added AS SELECT id FROM theirs.playlists WHERE id NOT IN (SELECT id FROM main.playlists)",
		"INSERT INTO main.playlists SELECT * FROM theirs.playlists WHERE id IN (SELECT id FROM added)",
		"INSERT INTO main.items SELECT * FROM theirs.items WHERE playlist_id IN (SELECT id FROM added)",
		"INSERT INTO main.item_artists SELECT * FROM theirs.item_artists WHERE playlist_id IN (SELECT id FROM added)",
		"DROP TABLE added",
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// theirBlocks are the backup's blocked songs, and read is false when it could
// not read them. A list of hidden songs, as earlier versions wrote, counts too.
func (b *builder) theirBlocks() (songs []history.BlockedSong, read bool, err error) {
	const name, earlier = "hidden/blocked.json", "hidden/hidden.json"
	var list []blockedSong
	var old []hidden
	if err := errors.Join(b.read(name, &list), b.read(earlier, &old)); err != nil {
		return nil, false, err
	}
	for _, s := range list {
		songs = addBlocks(songs, s.stored())
	}
	for _, h := range old {
		songs = addBlocks(songs, blockOf(h))
	}
	return songs, len(songs) > 0 || !b.left(name) && !b.left(earlier), nil
}

// history writes the history database. It also holds what is blocked, which
// is a part of its own: a restore of the history alone keeps that of this
// device.
func (b *builder) history() error {
	mode, hide := b.modes["history"], b.modes["hidden"]
	if mode == "" && hide == "" && len(b.stale) == 0 {
		return nil
	}
	src, current := b.from("history/history.db"), b.d.historyDB()
	var theirs []artistChoice
	var theirSongs []history.BlockedSong
	songsRead := false
	if hide != "" {
		if err := b.read("hidden/artists.json", &theirs); err != nil {
			return err
		}
		var err error
		if theirSongs, songsRead, err = b.theirBlocks(); err != nil {
			return err
		}
	}
	there := b.there(current)
	if mode == "" && !there && len(theirs) == 0 && len(theirSongs) == 0 {
		return nil
	}
	var cur blocks
	if there {
		var err error
		if cur, err = currentBlocks(b.ctx, b.d, b.work); err != nil {
			return err
		}
	}
	mine, mySongs := cur.artists, cur.songs
	want, wantSongs := mine, mySongs
	switch hide {
	case Replace:
		if !b.left("hidden/artists.json") {
			want = theirs
		}
		if songsRead {
			wantSongs = theirSongs
		}
	case Add:
		for _, c := range theirs {
			if !slices.ContainsFunc(mine, func(m artistChoice) bool { return m.Key == c.Key }) {
				want = append(want, c)
			}
		}
		wantSongs = addBlocks(mySongs, theirSongs...)
	}
	// The flags an undo brings back belong to the account it returns to.
	flagged := wantSongs
	if b.undo && hide == Replace && songsRead {
		flagged = nil
	}
	told, forgot := b.forgetStale(cur.told, flagged)
	if mode == "" && hide == "" && !forgot {
		return nil
	}
	if mode == Replace && src == "" && len(want) == 0 && len(wantSongs) == 0 && len(told) == 0 {
		b.remove("data/history.db")
		return nil
	}

	path, adding := filepath.Join(b.work, "history.db"), mode == Add && src != ""
	switch {
	case mode == Replace || adding && !there:
		if src != "" {
			if err := snapshot(b.ctx, src, path); err != nil {
				return err
			}
		}
		adding = false
	case there:
		if err := snapshot(b.ctx, current, path); err != nil {
			return err
		}
	}
	h, err := history.Open(b.ctx, path)
	if err != nil {
		return err
	}
	defer h.Close()
	if adding {
		if err := addHistory(b.ctx, h, src); err != nil {
			return fmt.Errorf("add the history: %w", err)
		}
	}
	if err := errors.Join(setChoices(b.ctx, h, want), h.SetBlockedSongs(b.ctx, wantSongs), setTold(b.ctx, h, told)); err != nil {
		return err
	}
	if err := h.Close(); err != nil {
		return err
	}
	return b.putDB("data/history.db", path)
}

// forgetStale drops what an account was told, and is to be told, for the
// libraries that are gone or now read another one: nothing may be removed there.
func (b *builder) forgetStale(told, songs []history.BlockedSong) (kept []history.BlockedSong, forgot bool) {
	for _, s := range told {
		if slices.Contains(b.stale, s.Library) {
			forgot = true
		} else {
			kept = append(kept, s)
		}
	}
	for i := range songs {
		if songs[i].Disliked && slices.Contains(b.stale, songs[i].Library) {
			songs[i].Disliked, forgot = false, true
		}
	}
	return kept, forgot
}

// setTold makes the dislikes told to accounts exactly this device's.
func setTold(ctx context.Context, h *history.Store, want []history.BlockedSong) error {
	have, err := h.AccountDislikes(ctx)
	if err != nil {
		return err
	}
	for _, s := range have {
		if err := h.SetAccountDislike(ctx, s.Library, s.ID, false); err != nil {
			return err
		}
	}
	for _, s := range want {
		if err := h.SetAccountDislike(ctx, s.Library, s.ID, true); err != nil {
			return err
		}
	}
	return nil
}

// setChoices makes the artist choices exactly want.
func setChoices(ctx context.Context, h *history.Store, want []artistChoice) error {
	have, err := h.ArtistChoices(ctx)
	if err != nil {
		return err
	}
	for _, c := range have {
		if err := h.ChooseArtist(ctx, history.ArtistChoice{Key: c.Key}); err != nil {
			return err
		}
	}
	for _, c := range want {
		if err := h.ChooseArtist(ctx, history.ArtistChoice{Key: c.Key, Library: c.Library, ArtistID: c.ArtistID, Artist: c.Artist,
			LessAt: c.LessAt, HiddenAt: c.HiddenAt, LessBefore: c.LessAt, HiddenBefore: c.HiddenAt}); err != nil {
			return err
		}
	}
	return nil
}

const (
	// importBatch stays below what one history import takes.
	importBatch = 100_000
	// longPlay is what counts as a play however long the track is.
	longPlay = 240
)

// addHistory imports the listens and favorite marks of the database at src.
func addHistory(ctx context.Context, h *history.Store, src string) error {
	db, err := sql.Open("sqlite", "file:"+src+"?mode=ro&_pragma=trusted_schema(OFF)")
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT l.id / 1000, l.utc_offset, l.counted, l.heard, l.duration, t.library, t.track_id, t.album_id, t.track
		FROM listens l JOIN tracks t ON t.id = l.track ORDER BY l.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var batch []history.Imported
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		_, err := h.Import(ctx, batch, nil)
		batch = batch[:0]
		return err
	}
	for rows.Next() {
		var at int64
		var offset, heard, duration sql.NullInt64
		var counted bool
		var lib, id, album string
		var data []byte
		if err := rows.Scan(&at, &offset, &counted, &heard, &duration, &lib, &id, &album, &data); err != nil {
			return err
		}
		var t source.Track
		if json.Unmarshal(data, &t) != nil || t.Title == "" {
			continue
		}
		t.Library, t.ID, t.AlbumID = lib, id, album
		t.Title, t.Artist, t.Album = source.Clean(t.Title), source.Clean(t.Artist), source.Clean(t.Album)
		if duration.Valid {
			t.Duration = float64(duration.Int64)
		}
		l := history.Imported{Track: t, StartedAt: at, Heard: float64(heard.Int64)}
		// Plays of older versions don't say how much was heard.
		if !heard.Valid && counted {
			l.Heard = max(t.Duration, longPlay)
		}
		if offset.Valid {
			o := int(offset.Int64)
			l.Offset = &o
		}
		if batch = append(batch, l); len(batch) >= importBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := errors.Join(rows.Err(), flush()); err != nil {
		return err
	}
	return addFavoriteMarks(ctx, h, db)
}

// addFavoriteMarks imports the favorites of src that h has no record of.
func addFavoriteMarks(ctx context.Context, h *history.Store, src *sql.DB) error {
	have, err := h.Reactions(ctx)
	if err != nil {
		return err
	}
	type item struct{ library, kind, id string }
	known := map[item]bool{}
	for _, r := range have {
		if r.What == "favorite" {
			known[item{r.Library, r.Kind, r.ID}] = true
		}
	}
	rows, err := src.QueryContext(ctx, "SELECT at, library, kind, id, value FROM reactions WHERE what = 'favorite' ORDER BY at, rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	latest := map[item]int64{}
	for rows.Next() {
		var at int64
		var i item
		var value int
		if err := rows.Scan(&at, &i.library, &i.kind, &i.id, &value); err != nil {
			return err
		}
		if delete(latest, i); value > 0 {
			latest[i] = at
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var marks []history.ImportedMark
	for i, at := range latest {
		if !known[i] {
			marks = append(marks, history.ImportedMark{At: at, Library: i.library, Kind: i.kind, ID: i.id})
		}
	}
	_, err = h.Import(ctx, nil, marks)
	return err
}

type scrobbleQueue struct {
	Version int               `json:"version"`
	Items   []json.RawMessage `json:"items"`
}

func (b *builder) scrobbles() error {
	const name = "scrobbles/scrobble-queue.json"
	mode := b.modes["scrobbles"]
	if mode == Replace && !b.left(name) {
		return b.replace(name)
	}
	path, _ := b.d.target(name)
	if mode == "" && (len(b.moved) == 0 || !exists(path)) {
		return nil
	}
	var cur, theirs scrobbleQueue
	if err := readJSON(path, &cur); err != nil {
		log.Warnf("backup: the scrobble queue is unreadable and replaced: %v", err)
		cur = scrobbleQueue{}
	}
	// Plays for the server of a library that moved name other tracks now.
	was := len(cur.Items)
	cur.Items = slices.DeleteFunc(cur.Items, func(item json.RawMessage) bool {
		var p struct{ Target, Library string }
		return json.Unmarshal(item, &p) == nil && (p.Target == "library" || p.Target == "unknown") && slices.Contains(b.moved, p.Library)
	})
	changed := len(cur.Items) != was
	if mode == Add {
		if err := b.read(name, &theirs); err != nil {
			return err
		}
	}
	if cur.Version == 0 {
		cur.Version = theirs.Version
	}
	seen := map[string]bool{}
	for _, item := range cur.Items {
		seen[canonical(item)] = true
	}
	for _, item := range theirs.Items {
		if k := canonical(item); !seen[k] {
			seen[k], cur.Items, changed = true, append(cur.Items, item), true
		}
	}
	if !changed {
		return nil
	}
	// The queue drops its oldest first.
	cur.Items = cur.Items[max(0, len(cur.Items)-maxScrobbles):]
	return b.writeJSON(name, cur)
}

// canonical is an item as text that doesn't depend on spacing or key order.
func canonical(item json.RawMessage) string {
	var v any
	if json.Unmarshal(item, &v) != nil {
		return string(item)
	}
	data, _ := json.Marshal(v)
	return string(data)
}

// hidden empties the window's list of hidden songs, which it would otherwise
// move into the blocks that just replaced them.
func (b *builder) hidden() error {
	if b.modes["hidden"] != Replace {
		return nil
	}
	if _, read, err := b.theirBlocks(); err != nil || !read {
		return err
	}
	var state map[string]json.RawMessage
	var list uiStateFile
	// A file that can't be read is left: the window reads nothing from it either.
	if readJSON(b.d.uiState(), &state) != nil || readJSON(b.d.uiState(), &list) != nil || len(list.Items) == 0 {
		return nil
	}
	state["hiddenItems"] = json.RawMessage("[]")
	return b.writeJSON("hidden/ui-state.json", state)
}

// lyrics writes the chosen lyrics and timing nudges, one file per track.
func (b *builder) lyrics() error {
	mode := b.modes["lyrics"]
	if mode == "" {
		return nil
	}
	files := func(dir, sub string) (map[string]bool, error) {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		names := map[string]bool{}
		for _, e := range entries {
			if name := "lyrics/" + sub + "/" + e.Name(); lyricsName.MatchString(name) {
				names[name] = true
			}
		}
		return names, err
	}
	for _, sub := range lyricsDirs {
		theirs, err := files(filepath.Join(b.in, "lyrics"), sub)
		if err != nil {
			return err
		}
		mine, err := files(b.d.Data, sub)
		if err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(theirs)) {
			if mode == Add && mine[name] {
				continue
			}
			if err := b.put(name, filepath.Join(b.in, name)); err != nil {
				return err
			}
		}
		if mode != Replace || b.left("lyrics") {
			continue
		}
		cut := slices.Contains(b.current.LeftOut, "lyrics")
		for _, name := range slices.Sorted(maps.Keys(mine)) {
			// What no copy holds stays.
			_, copied := b.current.Files[name]
			if !theirs[name] && !b.left(name) && (copied || !cut || b.undo) {
				b.remove(name)
			}
		}
	}
	return nil
}
