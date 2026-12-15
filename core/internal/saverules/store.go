package saverules

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-player/core/internal/source"
)

// migrations of saved.db; each entry upgrades it by one version.
var migrations = []string{
	// One row per track written into a folder. It stays when the file is
	// deleted, so the track isn't written again.
	`CREATE TABLE saved (
		folder   TEXT NOT NULL,
		library  TEXT NOT NULL,
		track    TEXT NOT NULL,
		path     TEXT NOT NULL,
		format   TEXT NOT NULL,
		saved_at INTEGER NOT NULL,
		UNIQUE (folder, library, track)
	);`,
	// pending are the tracks picked by hand that aren't saved yet; data is the
	// track as JSON once it is known. writing are the files on their way into a
	// folder: the hidden file, and the name it gets once that is chosen.
	`CREATE TABLE pending (
		folder  TEXT NOT NULL,
		mount   TEXT NOT NULL,
		library TEXT NOT NULL,
		track   TEXT NOT NULL,
		data    TEXT NOT NULL DEFAULT '',
		UNIQUE (folder, library, track)
	);
	CREATE TABLE writing (
		tmp     TEXT PRIMARY KEY,
		path    TEXT NOT NULL DEFAULT '',
		folder  TEXT NOT NULL,
		library TEXT NOT NULL,
		track   TEXT NOT NULL,
		format  TEXT NOT NULL
	);`,
	// Tracks no rule tries again; see source.GivenUp.
	`CREATE TABLE given_up (
		library TEXT NOT NULL,
		track   TEXT NOT NULL,
		UNIQUE (library, track)
	);`,
}

func (r *Runner) isSaved(ctx context.Context, folder string, ref source.Ref) (bool, error) {
	var ok bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM saved WHERE folder = ? AND library = ? AND track = ?)",
		folder, ref.Library, ref.ID).Scan(&ok)
	return ok, err
}

func (r *Runner) isGivenUp(ref source.Ref) bool {
	var ok bool
	err := r.db.QueryRowContext(r.ctx, "SELECT EXISTS (SELECT 1 FROM given_up WHERE library = ? AND track = ?)", ref.Library, ref.ID).Scan(&ok)
	return err == nil && ok
}

func (r *Runner) isPending(folder string, ref source.Ref) bool {
	var ok bool
	err := r.db.QueryRowContext(r.ctx, "SELECT EXISTS (SELECT 1 FROM pending WHERE folder = ? AND library = ? AND track = ?)",
		folder, ref.Library, ref.ID).Scan(&ok)
	return err != nil || ok
}

// addPending remembers tracks picked by hand until they are saved.
func (r *Runner) addPending(ctx context.Context, folder, mount string, refs []source.Ref) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, ref := range refs {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO pending (folder, mount, library, track) VALUES (?, ?, ?, ?)",
			folder, mount, ref.Library, ref.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM given_up WHERE library = ? AND track = ?", ref.Library, ref.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// exec runs a statement whose failure costs no more than a track saved or
// looked up once more.
func (r *Runner) exec(query string, args ...any) {
	if _, err := r.db.ExecContext(context.WithoutCancel(r.ctx), query, args...); err != nil {
		log.Warnf("save: %v", err)
	}
}

// describePending keeps what is known of a track picked by hand, and says false
// when it isn't wanted any more.
func (r *Runner) describePending(folder string, t source.Track) bool {
	data, err := json.Marshal(t)
	if err != nil {
		return false
	}
	res, err := r.db.ExecContext(r.ctx, "UPDATE pending SET data = ? WHERE folder = ? AND library = ? AND track = ?", string(data), folder, t.Library, t.ID)
	if err != nil {
		return false
	}
	n, err := res.RowsAffected()
	return err == nil && n > 0
}

func (r *Runner) dropPending(folder string, ref source.Ref) {
	r.exec("DELETE FROM pending WHERE folder = ? AND library = ? AND track = ?", folder, ref.Library, ref.ID)
}

// resumePending queues what earlier runs left of the tracks picked by hand,
// of one library or of all.
func (r *Runner) resumePending(library string) {
	rows, err := r.db.QueryContext(r.ctx, "SELECT folder, mount, library, track, data FROM pending WHERE ? = '' OR library = ? ORDER BY rowid",
		library, library)
	if err != nil {
		log.Warnf("save: what is left to save: %v", err)
		return
	}
	type key struct{ folder, library string }
	var order []key
	known, unknown := map[key][]source.Track{}, map[key][]source.Ref{}
	mounts := map[string]string{}
	for rows.Next() {
		var k key
		var mount, id, data string
		if err := rows.Scan(&k.folder, &mount, &k.library, &id, &data); err != nil {
			continue
		}
		mounts[k.folder] = mount
		if known[k] == nil && unknown[k] == nil {
			order = append(order, k)
		}
		var t source.Track
		if json.Unmarshal([]byte(data), &t) == nil && t.ID == id && t.Library == k.library {
			known[k] = append(known[k], t)
			continue
		}
		unknown[k] = append(unknown[k], source.Ref{Library: k.library, ID: id})
	}
	rows.Close()
	for _, k := range order {
		info, err := r.cfg.Libraries.Library(r.ctx, k.library)
		if errors.Is(err, source.ErrNotFound) {
			r.exec("DELETE FROM pending WHERE library = ?", k.library)
			continue
		}
		if err != nil || !info.Enabled {
			continue // its next sync comes back to them
		}
		r.enqueue(task{folder: k.folder, mount: mounts[k.folder], refs: unknown[k], tracks: known[k]})
	}
}

// settleWriting clears up after a run that was cut off: a file that got its
// name counts as saved, a hidden one goes.
func (r *Runner) settleWriting() {
	r.unsettled = false
	rows, err := r.db.QueryContext(r.ctx, "SELECT tmp, path, folder, library, track, format FROM writing")
	if err != nil {
		log.Warnf("save: unfinished files: %v", err)
		return
	}
	type row struct{ tmp, path, folder, library, track, format string }
	var left []row
	for rows.Next() {
		var w row
		if rows.Scan(&w.tmp, &w.path, &w.folder, &w.library, &w.track, &w.format) == nil {
			left = append(left, w)
		}
	}
	rows.Close()
	for _, w := range left {
		if _, err := os.Stat(w.folder); err != nil {
			r.unsettled = true // not there now, as an unmounted share
			continue
		}
		if w.path != "" {
			if fi, err := os.Lstat(w.path); err == nil && fi.Mode().IsRegular() {
				r.exec(insertSaved, w.folder, w.library, w.track, w.path, w.format, time.Now().Unix())
			}
		}
		_ = os.Remove(w.tmp)
		r.exec("DELETE FROM writing WHERE tmp = ?", w.tmp)
	}
}

const insertSaved = `INSERT OR IGNORE INTO saved (folder, library, track, path, format, saved_at) VALUES (?, ?, ?, ?, ?, ?)`
