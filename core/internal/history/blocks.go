package history

import (
	"context"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const maxBlockedText = 200

// ClipBlockText makes a title or artist fit for the list of blocked songs.
func ClipBlockText(text string) string {
	text = source.Clean(text)
	for utf8.RuneCountInString(text) > maxBlockedText {
		_, size := utf8.DecodeLastRuneInString(text)
		text = text[:len(text)-size]
	}
	return text
}

// blockTables hold the songs that never come up by themselves; blocked artists
// are among the artist choices.
const blockTables = `
CREATE TABLE blocked_songs (
	library  TEXT NOT NULL,
	track_id TEXT NOT NULL,
	title    TEXT NOT NULL,
	artist   TEXT NOT NULL,
	at       INTEGER NOT NULL,
	-- set when the block also disliked the song in the library's account
	disliked INTEGER NOT NULL,
	PRIMARY KEY (library, track_id)
) WITHOUT ROWID;`

// dislikeTables hold the songs a library's account may have a dislike of from
// this app, which outlasts the block until it is taken back.
const dislikeTables = `
CREATE TABLE account_dislikes (
	library  TEXT NOT NULL,
	track_id TEXT NOT NULL,
	PRIMARY KEY (library, track_id)
) WITHOUT ROWID;
INSERT INTO account_dislikes SELECT library, track_id FROM blocked_songs WHERE disliked;`

// BlockedSong is one the user blocked; At is in unix seconds.
type BlockedSong struct {
	Library string `json:"library"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	At      int64  `json:"at"`
	// Disliked says the account should dislike it.
	Disliked bool `json:"-"`
}

// BlockedSongs are the blocked songs, the latest first.
func (s *Store) BlockedSongs(ctx context.Context) ([]BlockedSong, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT library, track_id, title, artist, at, disliked FROM blocked_songs ORDER BY at DESC, library, track_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BlockedSong
	for rows.Next() {
		var b BlockedSong
		if err := rows.Scan(&b.Library, &b.ID, &b.Title, &b.Artist, &b.At, &b.Disliked); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BlockSong stores or replaces a block. Clear keeps it, like the artist choices.
func (s *Store) BlockSong(ctx context.Context, b BlockedSong) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO blocked_songs VALUES (?, ?, ?, ?, ?, ?)", b.Library, b.ID, b.Title, b.Artist, b.At, b.Disliked)
	return err
}

// SetBlockedSongs makes the blocks exactly want.
func (s *Store) SetBlockedSongs(ctx context.Context, want []BlockedSong) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM blocked_songs"); err != nil {
		return err
	}
	for _, b := range want {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO blocked_songs VALUES (?, ?, ?, ?, ?, ?)", b.Library, b.ID, b.Title, b.Artist, b.At, b.Disliked); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UnblockSong(ctx context.Context, library, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM blocked_songs WHERE library = ? AND track_id = ?", library, id)
	return err
}

// AccountDislikes are the songs their accounts may dislike.
func (s *Store) AccountDislikes(ctx context.Context) ([]BlockedSong, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT library, track_id FROM account_dislikes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BlockedSong
	for rows.Next() {
		var b BlockedSong
		if err := rows.Scan(&b.Library, &b.ID); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) SetAccountDislike(ctx context.Context, library, id string, disliked bool) error {
	query := "DELETE FROM account_dislikes WHERE library = ? AND track_id = ?"
	if disliked {
		query = "INSERT OR IGNORE INTO account_dislikes VALUES (?, ?)"
	}
	_, err := s.db.ExecContext(ctx, query, library, id)
	return err
}
