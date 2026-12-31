package saverules

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// An item is an album, a playlist or an artist saved once, by hand. It keeps
// the list of its tracks, so that what became of them can be shown later.

// itemRow is an item on record.
type itemRow struct {
	id            int64
	ref           transfer.Ref
	name          string
	folder, mount string
	// listed says that its tracks are known; active that some of them are still
	// to be saved. code is why they couldn't be listed.
	listed, active bool
	code           string
	// limited says that the service lists only a part of it.
	limited bool
}

const itemColumns = "id, library, kind, item, name, folder, mount, listed, active, code, limited"

func (r *Runner) items(ctx context.Context, where string, args ...any) ([]itemRow, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+itemColumns+" FROM items WHERE "+where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []itemRow
	for rows.Next() {
		var i itemRow
		if err := rows.Scan(&i.id, &i.ref.Library, &i.ref.Kind, &i.ref.ID, &i.name, &i.folder, &i.mount, &i.listed, &i.active, &i.code, &i.limited); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (r *Runner) item(ctx context.Context, ref transfer.Ref) (itemRow, bool, error) {
	rows, err := r.items(ctx, "library = ? AND kind = ? AND item = ?", ref.Library, ref.Kind, ref.ID)
	if err != nil || len(rows) == 0 {
		return itemRow{}, false, err
	}
	return rows[0], true, nil
}

// SaveItem saves all tracks of an item once, into folder or with "" into the
// fixed one. An item that is being saved into another folder goes to the new
// one instead.
func (r *Runner) SaveItem(ctx context.Context, ref transfer.Ref, folder string) (transfer.Item, error) {
	if err := ref.Check(); err != nil {
		return transfer.Item{}, err
	}
	if ref.Kind == source.ItemTrack {
		if _, err := r.SaveTracks(ctx, []source.Ref{{Library: ref.Library, ID: ref.ID}}, folder); err != nil {
			return transfer.Item{}, err
		}
		return r.itemState(ctx, ref)
	}
	if err := r.saver(ctx, ref.Library); err != nil {
		return transfer.Item{}, err
	}
	src, err := r.cfg.Libraries.Get(ref.Library)
	if err != nil {
		return transfer.Item{}, err
	}
	if !source.CanList(src, ref.Kind) {
		return transfer.Item{}, fmt.Errorf("the source can't list a %s", ref.Kind)
	}
	dir, mount, err := r.target(folder)
	if err != nil {
		return transfer.Item{}, err
	}
	// Two requests for the same item are one save.
	r.itemMu.Lock()
	defer r.itemMu.Unlock()
	old, ok, err := r.item(ctx, ref)
	if err != nil {
		return transfer.Item{}, err
	}
	if ok && old.active && old.folder == dir {
		return r.itemState(ctx, ref)
	}
	if ok {
		if _, err := r.StopItem(ctx, ref); err != nil {
			return transfer.Item{}, err
		}
	}
	res, err := r.db.ExecContext(ctx, "INSERT INTO items (library, kind, item, folder, mount) VALUES (?, ?, ?, ?, ?)", ref.Library, ref.Kind, ref.ID, dir, mount)
	if err != nil {
		return transfer.Item{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return transfer.Item{}, err
	}
	r.enqueue(task{item: id, ref: ref, folder: dir, mount: mount})
	r.notify.Touch([]transfer.Ref{ref})
	return r.itemState(ctx, ref)
}

// StopItem ends the saving of an item and forgets it, and says how many tracks
// are no longer saved. Finished files stay, as does what a rule, another item
// or a pick of single tracks wants. A track is taken out of every item.
func (r *Runner) StopItem(ctx context.Context, ref transfer.Ref) (int, error) {
	if err := ref.Check(); err != nil {
		return 0, err
	}
	if ref.Kind == source.ItemTrack {
		return r.stopTrack(ctx, source.Ref{Library: ref.Library, ID: ref.ID})
	}
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	i, ok, err := r.item(ctx, ref)
	if err != nil || !ok {
		return 0, err
	}
	gone := map[jobKey]bool{}
	if i.active {
		if gone, err = r.dropRows(ctx, `folder = ?1 AND library = ?2 AND NOT picked AND track IN (SELECT track FROM item_tracks WHERE item = ?3)
			AND track NOT IN (SELECT it.track FROM item_tracks it JOIN items o ON o.id = it.item
				WHERE o.id <> ?3 AND o.active AND o.library = ?2 AND o.folder = ?1)`, i.folder, ref.Library, i.id); err != nil {
			return 0, err
		}
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM items WHERE id = ?", i.id); err != nil {
		return 0, err
	}
	r.unpick(gone, func(t task) bool { return t.item == i.id })
	r.notify.Touch([]transfer.Ref{ref}, refsOf(gone)...)
	return len(gone), nil
}

func (r *Runner) stopTrack(ctx context.Context, ref source.Ref) (int, error) {
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	in, err := r.itemsWith(ctx, ref)
	if err != nil {
		return 0, err
	}
	gone, err := r.dropRows(ctx, "library = ? AND track = ?", ref.Library, ref.ID)
	if err != nil || len(gone) == 0 {
		return 0, err
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM item_tracks WHERE track = ? AND item IN (SELECT id FROM items WHERE active AND library = ?)", ref.ID, ref.Library); err != nil {
		return 0, err
	}
	r.finishItems(ref.Library)
	r.unpick(gone, func(task) bool { return false })
	r.notify.Touch(in, ref)
	return 1, nil
}

// dropRows deletes pending tracks and names them.
func (r *Runner) dropRows(ctx context.Context, where string, args ...any) (map[jobKey]bool, error) {
	rows, err := r.db.QueryContext(ctx, "DELETE FROM pending WHERE "+where+" RETURNING folder, library, track", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[jobKey]bool{}
	for rows.Next() {
		var k jobKey
		if err := rows.Scan(&k.folder, &k.ref.Library, &k.ref.ID); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// unpick takes tracks out of the queue that nobody picks any more, unless a
// rule wants them.
func (r *Runner) unpick(gone map[jobKey]bool, tasks func(task) bool) {
	r.drop(tasks, func(j *job) bool {
		j.hand = j.hand && !gone[j.key()]
		return len(j.rules) == 0 && !j.hand
	})
}

func refsOf(keys map[jobKey]bool) []source.Ref {
	out := make([]source.Ref, 0, len(keys))
	for k := range keys {
		out = append(out, k.ref)
	}
	return out
}

// itemsWith names the items being saved that hold a track.
func (r *Runner) itemsWith(ctx context.Context, ref source.Ref) ([]transfer.Ref, error) {
	rows, err := r.items(ctx, "active AND library = ? AND id IN (SELECT item FROM item_tracks WHERE track = ?)", ref.Library, ref.ID)
	out := make([]transfer.Ref, len(rows))
	for i, row := range rows {
		out[i] = row.ref
	}
	return out, err
}

// finishItems ends the items of a library with nothing left to save.
func (r *Runner) finishItems(lib string) {
	r.exec(`UPDATE items SET active = 0 WHERE active AND listed AND library = ? AND NOT EXISTS (SELECT 1 FROM item_tracks it
		JOIN pending p ON p.track = it.track AND p.library = items.library AND p.folder = items.folder WHERE it.item = items.id)`, lib)
}

// expandItem lists the tracks of an item and queues them.
func (r *Runner) expandItem(t task) {
	// One that was stopped must not be tried for ever.
	if rows, err := r.items(r.ctx, "id = ?", t.item); err == nil && len(rows) == 0 {
		return
	}
	list, err := r.list(r.ctx, t.ref)
	tracks := list.Tracks
	if r.ctx.Err() != nil {
		return
	}
	if err != nil {
		log.Warnf("save: the tracks of a %s: %v", t.ref.Kind, err)
		err = source.Unreachable(err)
		if v, away := r.away(t.ref.Library, t.id(), err); away {
			if !v.Out {
				r.putOff(t, v)
				r.notify.Touch([]transfer.Ref{t.ref})
				return
			}
			r.tally.Forget(t.id())
			err = keepsFailing(err)
		}
		switch {
		case r.board.Later(source.Ref{Library: t.ref.Library}, err):
			r.again(t)
		case r.parked(t.ref.Library): // on record until the library works
		case passes(err) && t.tries < maxAlbumTries:
			t.tries++
			t.until = time.Now().Add(brokenWait)
			r.requeue(t)
		default:
			r.exec("UPDATE items SET active = 0, code = ? WHERE id = ?", errCode(err), t.item)
			r.fail(source.Track{}, err)
		}
		r.notify.Touch([]transfer.Ref{t.ref})
		return
	}
	r.tally.Forget(t.id())
	if ok, err := r.storeListing(t, list); err != nil || !ok {
		if err != nil {
			log.Warnf("save: %v", err)
			t.until = time.Now().Add(brokenWait)
			r.requeue(t)
		}
		return
	}
	r.takeAll(task{folder: t.folder, mount: t.mount}, tracks)
	r.finishItems(t.ref.Library)
	refs := make([]source.Ref, len(tracks))
	for i, tr := range tracks {
		refs[i] = tr.Ref()
	}
	r.notify.Touch([]transfer.Ref{t.ref}, refs...)
}

// storeListing records the tracks of an item as picked, false when it was
// stopped meanwhile.
func (r *Runner) storeListing(t task, list source.Listing) (bool, error) {
	r.queueMu.Lock()
	defer r.queueMu.Unlock()
	tx, err := r.db.BeginTx(r.ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(r.ctx, "UPDATE items SET name = ?, limited = ?, listed = 1 WHERE id = ?", list.Name, list.Limited, t.item)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	for _, track := range list.Tracks {
		data, err := json.Marshal(track)
		if err != nil {
			return false, err
		}
		for _, q := range []struct {
			text string
			args []any
		}{
			{"INSERT OR IGNORE INTO item_tracks (item, track) VALUES (?, ?)", []any{t.item, track.ID}},
			{"INSERT OR IGNORE INTO pending (folder, mount, library, track, data, picked) VALUES (?, ?, ?, ?, ?, 0)", []any{t.folder, t.mount, track.Library, track.ID, string(data)}},
			{"DELETE FROM given_up WHERE library = ? AND track = ?", []any{track.Library, track.ID}},
			{"DELETE FROM skipped WHERE library = ? AND track = ?", []any{track.Library, track.ID}},
		} {
			if _, err := tx.ExecContext(r.ctx, q.text, q.args...); err != nil {
				return false, err
			}
		}
	}
	return true, tx.Commit()
}

// resumeItems queues the items an earlier run left before their tracks were
// known, of one library or of all.
func (r *Runner) resumeItems(library string) {
	rows, err := r.items(r.ctx, "active AND NOT listed AND (?1 = '' OR library = ?1)", library)
	if err != nil {
		log.Warnf("save: what is left to save: %v", err)
		return
	}
	for _, i := range rows {
		info, err := r.cfg.Libraries.Library(r.ctx, i.ref.Library)
		if errors.Is(err, source.ErrNotFound) {
			r.exec("DELETE FROM items WHERE library = ?", i.ref.Library)
			continue
		}
		if err != nil || !info.Enabled || r.hasItem(i.id) {
			continue
		}
		r.enqueue(task{item: i.id, ref: i.ref, folder: i.folder, mount: i.mount})
	}
}

func (r *Runner) hasItem(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queuedLocked(id)
}

// saveState is where the queue stands.
type saveState struct {
	current *jobKey
	// codes has why each queued track waits, "" when it can go on or only waits
	// for its turn.
	codes map[jobKey]string
	// keys finds the queued or current job of a track.
	keys map[source.Ref]jobKey
	// items has why the lists of items are put off.
	items map[int64]string
	// libraries has why the service of each can't be asked.
	libraries map[string]string
	files     files
}

func (r *Runner) state(ctx context.Context) saveState {
	s := saveState{codes: map[jobKey]string{}, keys: map[source.Ref]jobKey{}, items: map[int64]string{}, libraries: map[string]string{}}
	infos, err := r.cfg.Libraries.List(ctx)
	if err != nil {
		log.Warnf("save: %v", err)
	}
	for _, info := range infos {
		s.libraries[info.ID], _ = r.board.Waits(source.Ref{Library: info.ID})
		if s.libraries[info.ID] == "" {
			s.libraries[info.ID] = info.ErrorCode
		}
		if !info.Enabled {
			s.libraries[info.ID] = library.CodeLibraryOff
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.tasks {
		if t.item != 0 && time.Now().Before(t.until) {
			s.items[t.item] = t.why
		}
	}
	for _, j := range r.jobs {
		s.keys[j.track.Ref()] = j.key()
		s.codes[j.key()], _ = r.waitsLocked(j)
	}
	if r.current != nil {
		k := r.current.key()
		s.current, s.keys[k.ref] = &k, k
	}
	return s
}

// track says where a pending track stands.
func (s saveState) track(k jobKey) transfer.Track {
	t := transfer.Track{Ref: k.ref, State: transfer.Pending, Folder: k.folder}
	code, queued := s.codes[k]
	switch {
	case s.current != nil && *s.current == k:
		t.State = transfer.Active
	case queued:
		t.Code = code
	default:
		t.Code = s.libraries[k.ref.Library]
	}
	return t
}

// State says how far items are and what became of tracks. look checks that the
// files are still there.
func (r *Runner) State(ctx context.Context, items []transfer.Ref, tracks []source.Ref, look bool) (transfer.State, error) {
	st := transfer.State{Items: make([]transfer.Item, 0, len(items)), Tracks: make([]transfer.Track, 0, len(tracks))}
	s := r.state(ctx)
	if look {
		s.files = files{r, time.Now().Add(r.lookFor)}
	}
	for _, ref := range items {
		it, err := r.itemIn(ctx, s, ref)
		if err != nil {
			return st, err
		}
		st.Items = append(st.Items, it)
	}
	var paths []string
	for _, ref := range tracks {
		t, path, err := r.trackIn(ctx, s, ref)
		if err != nil {
			return st, err
		}
		st.Tracks, paths = append(st.Tracks, t), append(paths, path)
	}
	byFolder := map[string][]int{}
	for i, t := range st.Tracks {
		if paths[i] != "" {
			byFolder[t.Folder] = append(byFolder[t.Folder], i)
		}
	}
	for folder, at := range byFolder {
		in := make([]string, len(at))
		for n, i := range at {
			in[n] = paths[i]
		}
		gone, away := s.files.gone(folder, r.mountFor(ctx, folder), in)
		for n, i := range at {
			switch {
			case away:
				st.Tracks[i].Code = codeFolderGone
			case gone[n]:
				st.Tracks[i] = transfer.Track{Ref: st.Tracks[i].Ref, State: transfer.Idle}
			}
		}
	}
	return st, nil
}

func (r *Runner) itemState(ctx context.Context, ref transfer.Ref) (transfer.Item, error) {
	return r.itemIn(ctx, r.state(ctx), ref)
}

// trackIn is the state of one track, and the path of its file once saved.
func (r *Runner) trackIn(ctx context.Context, s saveState, ref source.Ref) (transfer.Track, string, error) {
	t := transfer.Track{Ref: ref, State: transfer.Idle}
	if k, queued := s.keys[ref]; queued {
		return s.track(k), "", nil
	}
	var folder string
	err := r.db.QueryRowContext(ctx, "SELECT folder FROM pending WHERE library = ? AND track = ? ORDER BY rowid DESC LIMIT 1", ref.Library, ref.ID).Scan(&folder)
	if err == nil {
		return s.track(jobKey{folder, ref}), "", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return t, "", err
	}
	var path string
	err = r.db.QueryRowContext(ctx, "SELECT folder, path FROM saved WHERE library = ? AND track = ? ORDER BY saved_at DESC, rowid DESC LIMIT 1", ref.Library, ref.ID).Scan(&folder, &path)
	if err == nil {
		t.State, t.Folder = transfer.Done, folder
		return t, path, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return t, "", err
	}
	err = r.db.QueryRowContext(ctx, "SELECT code FROM skipped WHERE library = ? AND track = ?", ref.Library, ref.ID).Scan(&t.Code)
	if err == nil {
		t.State = transfer.Skipped
	} else if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return t, "", err
}

func (r *Runner) itemIn(ctx context.Context, s saveState, ref transfer.Ref) (transfer.Item, error) {
	it := transfer.Item{Ref: ref, State: transfer.Idle}
	if ref.Kind == source.ItemTrack {
		t, path, err := r.trackIn(ctx, s, source.Ref{Library: ref.Library, ID: ref.ID})
		if err != nil || t.State == transfer.Idle {
			return it, err
		}
		gone, away := s.files.gone(t.Folder, r.mountFor(ctx, t.Folder), []string{path})
		if gone[0] && !away {
			return it, nil
		}
		it.Total, it.Folder = 1, t.Folder
		it.Add(t)
		if away {
			it.Code = codeFolderGone
		}
		it.Settle()
		return it, nil
	}
	i, ok, err := r.item(ctx, ref)
	if err != nil || !ok {
		return it, err
	}
	it.Name, it.Folder, it.Limited = i.name, i.folder, i.limited
	switch {
	case i.code != "":
		it.State, it.Code = transfer.Failed, i.code
		return it, nil
	case !i.listed:
		if it.State = transfer.Active; cmp.Or(s.libraries[ref.Library], s.items[i.id]) != "" {
			it.State, it.Code = transfer.Waiting, cmp.Or(s.libraries[ref.Library], s.items[i.id])
		}
		return it, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT it.track, p.track IS NOT NULL AND ?1, coalesce(d.path, ''), coalesce(k.code, '') FROM item_tracks it
		LEFT JOIN pending p ON p.folder = ?2 AND p.library = ?3 AND p.track = it.track
		LEFT JOIN saved d ON d.folder = ?2 AND d.library = ?3 AND d.track = it.track
		LEFT JOIN skipped k ON k.library = ?3 AND k.track = it.track
		WHERE it.item = ?4`, i.active, i.folder, ref.Library, i.id)
	if err != nil {
		return it, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var id, path, code string
		var pending bool
		if err := rows.Scan(&id, &pending, &path, &code); err != nil {
			return it, err
		}
		it.Total++
		switch {
		case pending:
			it.Add(s.track(jobKey{i.folder, source.Ref{Library: ref.Library, ID: id}}))
		case path != "":
			it.Add(transfer.Track{State: transfer.Done})
			paths = append(paths, path)
		case code != "":
			it.Add(transfer.Track{State: transfer.Skipped, Code: code})
		}
	}
	if err := rows.Err(); err != nil {
		return it, err
	}
	gone, away := s.files.gone(i.folder, i.mount, paths)
	if it.Settle(); away {
		if it.State == transfer.Done {
			it.Code = codeFolderGone
		}
		return it, nil
	}
	for _, g := range gone {
		if g {
			it.Missing++
			it.Done--
		}
	}
	if it.State == transfer.Done && it.Missing > 0 && it.Done == 0 {
		return transfer.Item{Ref: ref, State: transfer.Idle}, nil
	}
	return it, nil
}

// lookTimeout bounds how long a question waits for folders: a share that went
// away can hang for minutes.
const lookTimeout = 2 * time.Second

// files looks for saved files until a deadline. The zero value doesn't look.
type files struct {
	r     *Runner
	until time.Time
}

// gone says which of the files below folder have been deleted. away says that
// the whole folder is, as with a share that isn't mounted: that tells nothing
// of the files. Where it can't be told in time, all are there.
func (f files) gone(folder, mount string, paths []string) (out []bool, away bool) {
	out = make([]bool, len(paths))
	left := time.Until(f.until)
	if f.r == nil || left <= 0 || !slices.ContainsFunc(paths, func(p string) bool { return p != "" }) {
		return out, false
	}
	r := f.r
	t := time.NewTimer(left)
	defer t.Stop()
	// One look at a time: those at a share that hangs must not pile up.
	select {
	case r.looking <- struct{}{}:
	case <-t.C:
		return out, false
	}
	type result struct {
		gone []bool
		away bool
	}
	found := make(chan result, 1)
	go func() {
		defer func() { <-r.looking }()
		at, _ := mountOf(folder)
		if mount != "" && at != mount || r.deleted(folder) {
			found <- result{out, true}
			return
		}
		seen := make([]bool, len(paths))
		for i, p := range paths {
			seen[i] = p != "" && r.deleted(p)
		}
		found <- result{seen, false}
	}()
	select {
	case res := <-found:
		return res.gone, res.away
	case <-t.C:
	}
	return out, false
}

// mountFor is where the filesystem of a folder files were saved to has to be
// mounted, "" when that isn't known.
func (r *Runner) mountFor(ctx context.Context, folder string) string {
	r.mu.Lock()
	for _, rule := range r.file.rules {
		if rule.Folder == folder && rule.Mount != "" {
			r.mu.Unlock()
			return rule.Mount
		}
	}
	at, fixed := r.file.mount, r.file.location().Folder == folder
	r.mu.Unlock()
	if fixed && within(at, folder) {
		return at
	}
	var mount string
	_ = r.db.QueryRowContext(ctx, "SELECT mount FROM items WHERE folder = ? AND mount <> '' LIMIT 1", folder).Scan(&mount)
	return mount
}

// deleted says whether the file at path is gone, which a folder that can't be
// read doesn't tell.
func deleted(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// report publishes what changed; see transfer.Notifier.
func (r *Runner) report(items []transfer.Ref, tracks []source.Ref, stale bool) {
	if r.cfg.Publish == nil || r.ctx.Err() != nil || !r.listening() {
		return
	}
	st, err := r.State(r.ctx, items, tracks, false)
	if err != nil {
		if r.ctx.Err() == nil {
			log.Warnf("save: %v", err)
		}
		return
	}
	r.cfg.Publish(TopicState, transfer.Event{State: st, Stale: stale})
}

// listening says whether anyone follows the progress; working it out takes
// several queries.
func (r *Runner) listening() bool {
	return r.cfg.HasSubscriber == nil || r.cfg.HasSubscriber(TopicState)
}

// touchWaiting reports everything being saved: what holds it up changed.
func (r *Runner) touchWaiting() {
	if !r.listening() {
		return
	}
	rows, err := r.items(r.ctx, "active")
	if err != nil {
		return
	}
	items := make([]transfer.Ref, len(rows))
	for i, row := range rows {
		items[i] = row.ref
	}
	var tracks []source.Ref
	r.mu.Lock()
	for _, j := range r.jobs {
		tracks = append(tracks, j.track.Ref())
	}
	r.mu.Unlock()
	r.notify.Touch(items, tracks...)
}

// Folder is the folder that holds the files of a saved item, or the fixed save
// location without one.
func (r *Runner) Folder(ctx context.Context, ref *transfer.Ref) (string, error) {
	if ref == nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.file.location().Folder, nil
	}
	if err := ref.Check(); err != nil {
		return "", err
	}
	query, args := "SELECT folder, path FROM saved WHERE library = ? AND track = ? ORDER BY saved_at DESC, rowid DESC LIMIT 1", []any{ref.Library, ref.ID}
	if ref.Kind != source.ItemTrack {
		i, ok, err := r.item(ctx, *ref)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errNotSaved
		}
		query, args = `SELECT folder, path FROM saved WHERE folder = ? AND library = ? AND track IN (SELECT track FROM item_tracks WHERE item = ?)`,
			[]any{i.folder, ref.Library, i.id}
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	root, dir := "", ""
	for rows.Next() {
		var path string
		if err := rows.Scan(&root, &path); err != nil {
			return "", err
		}
		if dir == "" {
			dir = filepath.Dir(path)
		}
		for dir != root && !within(dir, path) && strings.HasPrefix(dir, root) {
			dir = filepath.Dir(dir)
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if dir == "" {
		return "", errNotSaved
	}
	// Files that were moved or deleted may have taken their folder along.
	for dir != root && within(root, dir) && deleted(dir) {
		dir = filepath.Dir(dir)
	}
	return dir, nil
}

var errNotSaved = errors.New("nothing of it is saved")

// Open shows the folder of a saved item, or the save location, in the file
// manager.
func (r *Runner) Open(ctx context.Context, ref *transfer.Ref) error {
	dir, err := r.Folder(ctx, ref)
	if err != nil {
		return err
	}
	if dir, err = cleanFolder(dir); err != nil {
		return err
	}
	if r.cfg.OpenFolder == nil {
		return errors.New("folders can't be opened here")
	}
	return r.cfg.OpenFolder(ctx, dir)
}
