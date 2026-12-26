package history

import "context"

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

// BlockedSong is one the user blocked; At is in unix seconds.
type BlockedSong struct {
	Library  string `json:"library"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	At       int64  `json:"at"`
	Disliked bool   `json:"-"`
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

func (s *Store) UnblockSong(ctx context.Context, library, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM blocked_songs WHERE library = ? AND track_id = ?", library, id)
	return err
}
