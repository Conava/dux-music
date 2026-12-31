package saverules

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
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
	// Tracks rules leave alone; see source.AgeBlocked.
	`CREATE TABLE given_up (
		library TEXT NOT NULL,
		track   TEXT NOT NULL,
		UNIQUE (library, track)
	);`,
	// items are the albums, playlists and artists saved by hand, the last save
	// of each. picked marks the pending tracks that were picked one by one, not
	// with an item. skipped has why a track wasn't saved, as a code.
	`CREATE TABLE items (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		library TEXT NOT NULL,
		kind    TEXT NOT NULL,
		item    TEXT NOT NULL,
		name    TEXT NOT NULL DEFAULT '',
		folder  TEXT NOT NULL,
		mount   TEXT NOT NULL,
		listed  INTEGER NOT NULL DEFAULT 0,
		active  INTEGER NOT NULL DEFAULT 1,
		code    TEXT NOT NULL DEFAULT '',
		UNIQUE (library, kind, item)
	);
	CREATE TABLE item_tracks (
		item  INTEGER NOT NULL REFERENCES items (id) ON DELETE CASCADE,
		track TEXT NOT NULL,
		UNIQUE (item, track)
	);
	CREATE INDEX item_tracks_track ON item_tracks (track);
	ALTER TABLE pending ADD COLUMN picked INTEGER NOT NULL DEFAULT 1;
	CREATE INDEX saved_track ON saved (library, track);
	CREATE TABLE skipped (
		library TEXT NOT NULL,
		track   TEXT NOT NULL,
		code    TEXT NOT NULL,
		UNIQUE (library, track)
	);
	INSERT INTO skipped (library, track, code) SELECT library, track, '` + codeFailed + `' FROM given_up;`,
	// limited says that the service lists only a part of the item.
	`ALTER TABLE items ADD COLUMN limited INTEGER NOT NULL DEFAULT 0;`,

	// When a track was given up, so it is tried again later. Two skip codes
	// are no longer produced.
	`ALTER TABLE given_up ADD COLUMN since INTEGER NOT NULL DEFAULT 0;
	UPDATE given_up SET since = unixepoch();
	UPDATE skipped SET code = 'ageRestricted' WHERE code = 'ageNotConfirmed';
	DELETE FROM skipped WHERE code = 'needsJsRuntime';`,
}

// isSaved says whether a track was saved into folder. by hand, a file that has
// been deleted since doesn't count.
func (r *Runner) isSaved(ctx context.Context, folder string, ref source.Ref, hand bool) (bool, error) {
	var path string
	err := r.db.QueryRowContext(ctx, "SELECT path FROM saved WHERE folder = ? AND library = ? AND track = ?", folder, ref.Library, ref.ID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !hand || !deleted(path), nil
}

func (r *Runner) isGivenUp(ref source.Ref) bool {
	var ok bool
	err := r.db.QueryRowContext(r.ctx, "SELECT EXISTS (SELECT 1 FROM given_up WHERE library = ? AND track = ? AND since > ?)",
		ref.Library, ref.ID, time.Now().Add(-source.AgeRetryAfter).Unix()).Scan(&ok)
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
		if _, err := tx.ExecContext(ctx, `INSERT INTO pending (folder, mount, library, track) VALUES (?, ?, ?, ?)
			ON CONFLICT (folder, library, track) DO UPDATE SET picked = 1`, folder, mount, ref.Library, ref.ID); err != nil {
			return err
		}
		for _, table := range []string{"given_up", "skipped"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE library = ? AND track = ?", ref.Library, ref.ID); err != nil {
				return err
			}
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

// dropPending ends the wait for a track that is saved or left out, and the
// items that waited for it alone.
func (r *Runner) dropPending(folder string, ref source.Ref) {
	in, err := r.itemsWith(r.ctx, ref)
	if err != nil {
		log.Warnf("save: %v", err)
	}
	r.exec("DELETE FROM pending WHERE folder = ? AND library = ? AND track = ?", folder, ref.Library, ref.ID)
	r.finishItems(ref.Library)
	r.notify.Touch(in, ref)
}

// skip remembers why a track wasn't saved, until it is or is picked again.
func (r *Runner) skip(ref source.Ref, code string) {
	r.exec("INSERT OR REPLACE INTO skipped (library, track, code) VALUES (?, ?, ?)", ref.Library, ref.ID, code)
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

const insertSaved = `INSERT INTO saved (folder, library, track, path, format, saved_at) VALUES (?, ?, ?, ?, ?, ?)
	ON CONFLICT (folder, library, track) DO UPDATE SET path = excluded.path, format = excluded.format, saved_at = excluded.saved_at`
