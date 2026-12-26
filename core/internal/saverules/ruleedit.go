package saverules

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/transfer"
)

// SetFormat chooses the file format of tracks saved from now on.
func (r *Runner) SetFormat(format string) error {
	if format != source.FormatOpus && format != source.FormatAAC {
		return errors.New("format must be opus or aac")
	}
	return r.edit(func(f *ruleFile) error {
		f.format = format
		return nil
	})
}

func (r *Runner) edit(change func(*ruleFile) error) error {
	r.rulesMu.Lock()
	defer r.rulesMu.Unlock()
	r.mu.Lock()
	f := r.file
	f.rules = slices.Clone(f.rules)
	r.mu.Unlock()
	if err := change(&f); err != nil {
		return err
	}
	if err := f.write(r.cfg.ConfigDir); err != nil {
		return err
	}
	r.mu.Lock()
	r.file = f
	r.mu.Unlock()
	return nil
}

// saver returns the library's source when it can write files.
func (r *Runner) saver(ctx context.Context, lib string) error {
	info, err := r.cfg.Libraries.Library(ctx, lib)
	if err != nil {
		return err
	}
	if !info.Enabled {
		return fmt.Errorf("library %s is turned off", info.Name)
	}
	src, err := r.cfg.Libraries.Get(lib)
	if err != nil {
		return err
	}
	if !source.CanSave(src) {
		return fmt.Errorf("library %s can't save files", info.Name)
	}
	return nil
}

// AddRule stores a rule and runs it. A rule that is already there is
// refused.
func (r *Runner) AddRule(ctx context.Context, in Rule) (Rule, error) {
	rule := Rule{ID: newID(), Library: source.Clean(in.Library), Kind: in.Kind, ItemID: source.Clean(in.ItemID)}
	if !slices.Contains(kinds, rule.Kind) {
		return rule, fmt.Errorf("kind must be one of %v", kinds)
	}
	switch {
	case needsItem(rule.Kind) && rule.ItemID == "":
		return rule, fmt.Errorf("a %s rule needs an id", rule.Kind)
	case !needsItem(rule.Kind):
		rule.ItemID = ""
	case len(rule.ItemID) > maxItemID:
		return rule, errors.New("the id is too long")
	}
	folder, err := cleanFolder(in.Folder)
	if err != nil {
		return rule, err
	}
	rule.Folder, rule.Mount = folder, comesAndGoes(folder)
	if err := r.saver(ctx, rule.Library); err != nil {
		return rule, err
	}
	if err := checkFolder(folder, ""); err != nil {
		return rule, err
	}
	rule.Name = r.nameOf(ctx, rule)
	err = r.edit(func(f *ruleFile) error {
		if len(f.rules) >= maxRules {
			return errors.New("there are too many rules")
		}
		if slices.ContainsFunc(f.rules, rule.same) {
			return errors.New("that rule already exists")
		}
		f.rules = append(f.rules, rule)
		return nil
	})
	if err != nil {
		return rule, err
	}
	r.enqueue(task{rule: rule, folder: rule.Folder, mount: rule.Mount})
	return rule, nil
}

// RemoveRule deletes a rule and ends its work. Files it wrote stay.
func (r *Runner) RemoveRule(id string) error {
	err := r.edit(func(f *ruleFile) error {
		n := len(f.rules)
		f.rules = slices.DeleteFunc(f.rules, func(x Rule) bool { return x.ID == id })
		if len(f.rules) == n {
			return errors.New("there is no such rule")
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.mu.Lock()
	delete(r.failing, id)
	r.mu.Unlock()
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	r.drop(func(t task) bool { return t.rule.ID == id }, func(j *job) bool {
		j.rules = without(j.rules, id)
		return len(j.rules) == 0 && !j.hand
	})
	return nil
}

// DropLibrary forgets a removed library: its rules, what was left to save and
// the tracks recorded as saved from it. Files already written stay.
func (r *Runner) DropLibrary(ctx context.Context, lib string) error {
	err := r.edit(func(f *ruleFile) error {
		f.rules = slices.DeleteFunc(f.rules, func(x Rule) bool { return x.Library == lib })
		return nil
	})
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	for _, table := range []string{"items", "pending", "saved", "given_up", "skipped"} {
		if _, derr := r.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE library = ?", lib); err == nil {
			err = derr
		}
	}
	r.drop(func(t task) bool { return t.library() == lib }, func(j *job) bool { return j.track.Library == lib })
	r.board.Drop(lib)
	return err
}

// CancelPending ends the saving of tracks picked by hand, into folder or with
// "" into any, and says how many are no longer saved. Finished files stay, and
// so does what a rule saves.
func (r *Runner) CancelPending(ctx context.Context, folder string) (int, error) {
	if folder != "" {
		folder = filepath.Clean(folder)
	}
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	res, err := r.db.ExecContext(ctx, "DELETE FROM pending WHERE ? = '' OR folder = ?", folder, folder)
	if err != nil {
		return 0, err
	}
	stopped, err := r.items(ctx, "active AND (?1 = '' OR folder = ?1)", folder)
	if err != nil {
		return 0, err
	}
	refs := make([]transfer.Ref, len(stopped))
	for i, row := range stopped {
		refs[i] = row.ref
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM items WHERE active AND (?1 = '' OR folder = ?1)", folder); err != nil {
		return 0, err
	}
	defer r.notify.Stale(refs)
	in := func(f string) bool { return folder == "" || f == folder }
	r.drop(func(t task) bool { return t.rule.ID == "" && in(t.folder) }, func(j *job) bool {
		j.hand = j.hand && !in(j.folder)
		return len(j.rules) == 0 && !j.hand
	})
	n, err := res.RowsAffected()
	return int(n), err
}

// SignedIn lets rules try the tracks again that were out of the old session's
// reach.
func (r *Runner) SignedIn(lib string) {
	r.exec("DELETE FROM given_up WHERE library = ?", lib)
	r.exec("DELETE FROM skipped WHERE library = ?", lib)
}

// without is list less id, as a new one: the worker reads the old one.
func without(list []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == id })
}

// drop takes work out of the queue and ends the track being saved if it is
// among it. jobs may also change who wants a job that stays.
func (r *Runner) drop(tasks func(task) bool, jobs func(*job) bool) {
	r.mu.Lock()
	r.tasks = slices.DeleteFunc(r.tasks, func(t task) bool {
		if !tasks(t) {
			return false
		}
		r.tally.Forget(t.id())
		for _, ref := range t.refs {
			r.tally.Forget(ref)
		}
		return true
	})
	kept := r.jobs[:0]
	for _, j := range r.jobs {
		if !jobs(&j) {
			kept = append(kept, j)
			continue
		}
		delete(r.queued, j.key())
		r.board.Forget(j.track.Ref())
		r.tally.Forget(j.track.Ref())
		r.total--
	}
	clear(r.jobs[len(kept):])
	r.jobs = kept
	if r.current != nil && jobs(r.current) {
		r.cancel()
	}
	report := r.reported
	r.mu.Unlock()
	if report {
		r.progress()
	}
	r.wakeUp()
}

func (r *Runner) wakeUp() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// SaveTracks queues tracks to be written into folder, or with "" into the fixed
// one, and reports how many.
func (r *Runner) SaveTracks(ctx context.Context, refs []source.Ref, folder string) (int, error) {
	refs = dedupe(refs)
	if len(refs) == 0 {
		return 0, errors.New("give at least one track")
	}
	if len(refs) > maxTracks {
		return 0, fmt.Errorf("at most %d tracks at once", maxTracks)
	}
	checked := map[string]bool{}
	for _, ref := range refs {
		if checked[ref.Library] {
			continue
		}
		if err := r.saver(ctx, ref.Library); err != nil {
			return 0, err
		}
		checked[ref.Library] = true
	}
	folder, mount, err := r.target(folder)
	if err != nil {
		return 0, err
	}
	if err := r.addPending(ctx, folder, mount, refs); err != nil {
		return 0, err
	}
	r.notify.Touch(nil, refs...)
	// One library to a task, so that one that has to wait holds up no other.
	byLibrary := map[string][]source.Ref{}
	var order []string
	for _, ref := range refs {
		if byLibrary[ref.Library] == nil {
			order = append(order, ref.Library)
		}
		byLibrary[ref.Library] = append(byLibrary[ref.Library], ref)
	}
	for _, lib := range order {
		r.enqueue(task{folder: folder, mount: mount, refs: byLibrary[lib]})
	}
	return len(refs), nil
}

func dedupe(refs []source.Ref) []source.Ref {
	seen := map[source.Ref]bool{}
	out := refs[:0:0]
	for _, ref := range refs {
		if ref.Library == "" || ref.ID == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

// LibraryScanned runs the rules of a library whose sync just finished,
// unless the connection is metered, and takes up tracks picked by hand that
// couldn't be saved while the library was off or broken.
func (r *Runner) LibraryScanned(lib string) {
	r.resumePending(lib)
	r.resumeItems(lib)
	if r.cfg.Metered != nil && r.cfg.Metered() {
		return
	}
	r.mu.Lock()
	var due []Rule
	for _, rule := range r.file.rules {
		if rule.Library == lib {
			due = append(due, rule)
		}
	}
	r.mu.Unlock()
	for _, rule := range due {
		r.enqueue(task{rule: rule, folder: rule.Folder, mount: rule.Mount})
	}
}

// nameOf is the item's title for the rule list; empty when the library
// doesn't answer or its catalog would have to be asked, which the first run
// does.
func (r *Runner) nameOf(ctx context.Context, rule Rule) string {
	if !needsItem(rule.Kind) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, nameTimeout)
	defer cancel()
	name := ""
	switch rule.Kind {
	case KindPlaylist:
		if src, err := r.cfg.Libraries.Get(rule.Library); err == nil {
			if pls, ok := src.(source.Playlists); ok {
				p, _ := pls.Playlist(ctx, rule.ItemID)
				name = p.Name
			}
		}
	case KindAlbum:
		if b, err := r.cfg.Libraries.Browser(ctx, rule.Library); err == nil {
			a, _ := b.Album(ctx, rule.ItemID)
			name = a.Name
		}
	case KindArtist:
		if b, err := r.cfg.Libraries.Browser(ctx, rule.Library); err == nil {
			if albums, _ := b.Albums(ctx, rule.ItemID); len(albums) > 0 {
				name = albums[0].Artist
			}
		}
	}
	return source.Clean(name)
}

// nameRule keeps the name a rule's item turned out to have.
func (r *Runner) nameRule(rule Rule, name string) {
	if rule.Name != "" || name == "" {
		return
	}
	err := r.edit(func(f *ruleFile) error {
		for i := range f.rules {
			if f.rules[i].ID == rule.ID {
				f.rules[i].Name = name
			}
		}
		return nil
	})
	if err != nil {
		log.Warnf("save: %v", err)
	}
}
