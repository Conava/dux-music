package saverules

import (
	"context"
	"time"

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
}

func (r *Runner) isSaved(ctx context.Context, folder string, ref source.Ref) (bool, error) {
	var ok bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM saved WHERE folder = ? AND library = ? AND track = ?)",
		folder, ref.Library, ref.ID).Scan(&ok)
	return ok, err
}

func (r *Runner) record(ctx context.Context, folder string, ref source.Ref, path, format string) error {
	_, err := r.db.ExecContext(ctx, `INSERT OR IGNORE INTO saved (folder, library, track, path, format, saved_at)
		VALUES (?, ?, ?, ?, ?, ?)`, folder, ref.Library, ref.ID, path, format, time.Now().Unix())
	return err
}
