package library

import (
	"context"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// maxArtistPictures bounds the noted addresses of all libraries together.
	maxArtistPictures = 5000
	// noPictureFor is how long an artist without a picture is believed to have none.
	noPictureFor = 7 * 24 * time.Hour
)

var _ source.PictureStore = (*Store)(nil)

// ArtistPicture implements source.PictureStore.
func (s *Store) ArtistPicture(ctx context.Context, libID, id string) (string, bool) {
	var url string
	err := s.db.QueryRowContext(ctx, "SELECT url FROM artist_pictures WHERE library_id = ? AND id = ? AND (url <> '' OR at > ?)",
		libID, id, time.Now().Add(-noPictureFor).Unix()).Scan(&url)
	return url, err == nil
}

// NotePictures implements source.PictureStore. An address noted again counts as
// new once it is a day old; the oldest rows over the cap go.
func (s *Store) NotePictures(ctx context.Context, libID string, pictures map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now, changed := time.Now().Unix(), int64(0)
	for id, url := range pictures {
		res, err := tx.ExecContext(ctx, `INSERT INTO artist_pictures (library_id, id, url, at) VALUES (?, ?, ?, ?)
			ON CONFLICT (library_id, id) DO UPDATE SET url = excluded.url, at = excluded.at
			WHERE url <> excluded.url OR excluded.url = '' OR at < excluded.at - 86400`, libID, id, url, now)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed += n
	}
	if changed == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM artist_pictures WHERE rowid IN
		(SELECT rowid FROM artist_pictures ORDER BY at DESC, rowid DESC LIMIT -1 OFFSET ?)`, maxArtistPictures); err != nil {
		return err
	}
	return tx.Commit()
}

// ForgetPicture implements source.PictureStore.
func (s *Store) ForgetPicture(ctx context.Context, libID, id, url string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM artist_pictures WHERE library_id = ? AND id = ? AND url = ?", libID, id, url)
	return err
}
