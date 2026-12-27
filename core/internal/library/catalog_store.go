package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
)

// A server's catalog is stored in the local tables, with an empty path. These
// writers exist because PutTrack assumes tags of a local file: it never
// renames an artist or album, and takes its cover from a file.

// validID refuses an id that can't be stored as it came. An id is sent back
// to the server, so it can't be cleaned like text.
func validID(id string) bool { return id != "" && id == source.Clean(id) }

// BeginCatalog starts a sync. Marks changed on this device at or after since
// stay as they are: the server's answer may be older than they are.
func (s *Store) BeginCatalog(libID string, gen, since int64) *Batch {
	return &Batch{db: s.db, libID: libID, gen: gen, since: since, catalog: true}
}

// DateNew makes the batch date new albums that come without a date: a sync
// after the first, where new means added since the one before.
func (b *Batch) DateNew(at int64) { b.dateNew = at }

// LeaveFavorites makes the batch write the server's ratings and keep the
// favorites the app has.
func (b *Batch) LeaveFavorites() { b.leaveFavorites = true }

// UnlistAlbums takes every album of the library off its album list, for the
// album puts that follow to list again. It holds the transaction open until
// the next Commit, so no reader sees the list empty. Call it only with the full
// album list already in hand.
func (b *Batch) UnlistAlbums(ctx context.Context) error {
	if _, err := b.exec(ctx, "UPDATE albums SET listed = 0 WHERE library_id = ? AND listed <> 0", b.libID); err != nil {
		return err
	}
	b.listing = true
	return nil
}

// A heart taken off is also kept as a row of its own, of kind "off:track" and
// the like, since a rating alone leaves favorite 0 too. A row rather than a
// column, so that older versions still open the database. It only counts while
// the item's own row has no heart.
const (
	noteHeartOff = `INSERT OR IGNORE INTO marks (library_id, kind, id, changed_at) VALUES (?1, 'off:' || ?2, ?3, 0)`
	// forgetAccountFollows drops the artist hearts read from an account, the
	// only marks with changed_at 0 that stay with Sync favorites off.
	forgetAccountFollows = "DELETE FROM marks WHERE library_id = ?1 AND kind = 'artist' AND changed_at = 0"
	// noteHeartsOff takes a narrowing condition and goes before the update.
	noteHeartsOff = `INSERT OR IGNORE INTO marks (library_id, kind, id, changed_at)
		SELECT library_id, 'off:' || kind, id, 0 FROM marks WHERE library_id = ? AND favorite = 1`
)

// A heart or rating leaves the app only when the account's own list says so
// after it knew it. changed_at 0 marks what the account is known to have, set
// by every list that agrees; anything else was set here and isn't taken off.
//
// putMark stores the server's favorite and rating of an item. No row is kept
// for an item without either.
func (b *Batch) putMark(ctx context.Context, kind, id string, favorite bool, rating int) error {
	if b.leaveFavorites {
		return b.putRating(ctx, kind, id, rating)
	}
	var err error
	if !favorite {
		if _, err = b.exec(ctx, noteHeartsOff+` AND kind = ? AND id = ? AND changed_at = 0`,
			b.libID, kind, id); err != nil {
			return err
		}
	}
	if favorite || rating != 0 {
		_, err = b.exec(ctx, `INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at) VALUES (?1, ?2, ?3, ?4, ?5, 0)
			ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = ?4 OR (favorite AND changed_at > 0),
				rating = iif(?5 <> 0, ?5, iif(changed_at > 0, rating, 0)),
				changed_at = iif((?4 OR NOT favorite OR changed_at = 0) AND (?5 <> 0 OR rating = 0 OR changed_at = 0), 0, changed_at)
			WHERE marks.changed_at < ?6`,
			b.libID, kind, id, favorite, rating, b.since)
		return err
	}
	_, err = b.exec(ctx, `UPDATE marks SET favorite = 0, rating = 0 WHERE library_id = ? AND kind = ? AND id = ?
		AND changed_at = 0 AND (favorite <> 0 OR rating <> 0)`, b.libID, kind, id)
	return err
}

// putRating is putMark for the rating alone; a new row is no favorite.
func (b *Batch) putRating(ctx context.Context, kind, id string, rating int) error {
	var err error
	if rating != 0 {
		_, err = b.exec(ctx, `INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at) VALUES (?1, ?2, ?3, 0, ?4, 0)
			ON CONFLICT (library_id, kind, id) DO UPDATE SET rating = ?4, changed_at = iif(favorite, changed_at, 0)
			WHERE marks.changed_at < ?5`,
			b.libID, kind, id, rating, b.since)
		return err
	}
	_, err = b.exec(ctx, `UPDATE marks SET rating = 0 WHERE library_id = ? AND kind = ? AND id = ?
		AND changed_at = 0 AND rating <> 0`, b.libID, kind, id)
	return err
}

// putServerArtists lists an item's artists. A ref without an id has no row
// of its own: the item's display name stands in for it when read.
func (b *Batch) putServerArtists(ctx context.Context, kind, id string, refs []source.ArtistRef) error {
	if _, err := b.exec(ctx, "DELETE FROM item_artists WHERE library_id = ? AND kind = ? AND item_id = ?", b.libID, kind, id); err != nil {
		return err
	}
	pos := 0
	for _, a := range refs {
		if !validID(a.ID) {
			continue
		}
		if _, err := b.exec(ctx, `INSERT INTO artists (library_id, id, name) VALUES (?, ?, ?)
			ON CONFLICT (library_id, id) DO UPDATE SET name = excluded.name`, b.libID, a.ID, a.Name); err != nil {
			return err
		}
		if _, err := b.exec(ctx, "INSERT INTO item_artists VALUES (?, ?, ?, ?, ?)", b.libID, kind, id, pos, a.ID); err != nil {
			return err
		}
		pos++
	}
	return nil
}

// PutServerArtist stores an artist; keepMark leaves its marks alone.
func (b *Batch) PutServerArtist(ctx context.Context, a source.Artist, keepMark bool) error {
	if !validID(a.ID) {
		return nil
	}
	if _, err := b.exec(ctx, `INSERT INTO artists (library_id, id, name, cover_id) VALUES (?, ?, ?, ?)
		ON CONFLICT (library_id, id) DO UPDATE SET name = excluded.name, cover_id = excluded.cover_id`,
		b.libID, a.ID, a.Name, a.CoverID); err != nil {
		return err
	}
	if keepMark {
		return nil
	}
	return b.putMark(ctx, source.ItemArtist, a.ID, a.Favorite, a.Rating)
}

// PutServerAlbum stores an album on the library's album list; keepMark
// leaves its marks alone.
func (b *Batch) PutServerAlbum(ctx context.Context, a source.Album, keepMark bool) error {
	return b.putServerAlbum(ctx, a, keepMark, true)
}

// putServerAlbum is PutServerAlbum; unlisted, a new row stays off the album
// list and an existing row keeps its place.
func (b *Batch) putServerAlbum(ctx context.Context, a source.Album, keepMark, listed bool) error {
	if !validID(a.ID) {
		return nil
	}
	a.Added = source.Date(a.Added)
	position := 0
	if listed && b.listing {
		b.albumAt++
		position = b.albumAt
	}
	if _, err := b.exec(ctx, `INSERT INTO albums (library_id, id, name, artist, artist_id, year, cover_id, added, play_count, last_played, listed, release_type, original_year, position)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, iif(?8 > 0, ?8, ?14), ?9, ?10, ?11, ?12, ?13, ?15)
		ON CONFLICT (library_id, id) DO UPDATE SET name = excluded.name, artist = excluded.artist, artist_id = excluded.artist_id,
			year = excluded.year, cover_id = excluded.cover_id, added = iif(?8 > 0, ?8, albums.added),
			position = iif(?15 > 0, ?15, albums.position),
			play_count = excluded.play_count, last_played = excluded.last_played, listed = ?11 OR albums.listed,
			release_type = excluded.release_type, original_year = excluded.original_year`,
		b.libID, a.ID, a.Name, a.Artist, a.ArtistID, a.Year, a.CoverID, a.Added, a.PlayCount, a.LastPlayed, listed, a.ReleaseType, a.OriginalYear, b.dateNew, position); err != nil {
		return err
	}
	if a.DiscTitles != nil {
		if b.discTitles == nil {
			b.discTitles = map[string]map[int]string{}
		}
		b.discTitles[a.ID] = a.DiscTitles
	}
	if err := b.putServerArtists(ctx, source.ItemAlbum, a.ID, a.Artists); err != nil {
		return err
	}
	if keepMark {
		return nil
	}
	return b.putMark(ctx, source.ItemAlbum, a.ID, a.Favorite, a.Rating)
}

// PutServerTrack stores a track; keepMark leaves its marks alone. An album
// the index doesn't have gets a row from the track, off the album list.
func (b *Batch) PutServerTrack(ctx context.Context, t source.Track, keepMark bool) error {
	if !validID(t.ID) {
		return nil
	}
	t.Added = source.Date(t.Added)
	var rgTrack, rgAlbum *float64
	if t.ReplayGain != nil {
		rgTrack, rgAlbum = t.ReplayGain.Track, t.ReplayGain.Album
	}
	// A track doesn't carry its disc's title; its album does. Without the
	// album, such as for one track stored outside a walk, the title stays.
	titles, known := b.discTitles[t.AlbumID]
	if t.DiscTitle == "" {
		t.DiscTitle = titles[t.DiscNo]
	}
	keepTitle := !known && t.DiscTitle == ""
	if _, err := b.exec(ctx, `INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist,
			track_no, disc_no, year, genre, duration, size, mtime, scan_gen, rg_track_gain, rg_album_gain,
			composer, format, bitrate, cover_id, play_count, last_played, video, disc_title, match_key, added)
		VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (library_id, id) DO UPDATE SET title = excluded.title, artist = excluded.artist, artist_id = excluded.artist_id,
			album = excluded.album, album_id = excluded.album_id, album_artist = excluded.album_artist,
			track_no = excluded.track_no, disc_no = excluded.disc_no, year = excluded.year, genre = excluded.genre,
			duration = excluded.duration, mtime = excluded.mtime, scan_gen = excluded.scan_gen,
			rg_track_gain = excluded.rg_track_gain, rg_album_gain = excluded.rg_album_gain, composer = excluded.composer,
			format = excluded.format, bitrate = excluded.bitrate, cover_id = excluded.cover_id,
			play_count = excluded.play_count, last_played = excluded.last_played, video = excluded.video, match_key = excluded.match_key,
			added = coalesce(nullif(excluded.added, 0), tracks.added),
			disc_title = CASE WHEN ? THEN tracks.disc_title ELSE excluded.disc_title END`,
		b.libID, t.ID, t.Title, t.Artist, t.ArtistID, t.Album, t.AlbumID, t.AlbumArtist, t.TrackNo, t.DiscNo, t.Year, t.Genre,
		t.Duration, t.Added*1e9, b.gen, rgTrack, rgAlbum, t.Composer, t.Format, t.Bitrate, t.CoverID, t.PlayCount, t.LastPlayed, t.Video,
		t.DiscTitle, matchKey(t), t.Added, keepTitle); err != nil {
		return fmt.Errorf("index track %s: %w", t.ID, err)
	}
	if err := b.putServerArtists(ctx, source.ItemTrack, t.ID, t.Artists); err != nil {
		return err
	}
	if validID(t.AlbumID) {
		if _, err := b.exec(ctx, `INSERT INTO albums (library_id, id, name, artist, artist_id, year, cover_id, added, listed)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0) ON CONFLICT DO NOTHING`,
			b.libID, t.AlbumID, t.Album, t.AlbumArtist, t.ArtistID, t.Year, t.CoverID, cmp.Or(t.Added, b.dateNew)); err != nil {
			return err
		}
	}
	if keepMark {
		return nil
	}
	return b.putMark(ctx, source.ItemTrack, t.ID, t.Favorite, t.Rating)
}

// AddServerTrack stores one track outside a walk and leaves its marks alone.
// A walk that started before it doesn't count it as seen and sweeps it; the
// next walk brings it back.
func (s *Store) AddServerTrack(ctx context.Context, libID string, t source.Track) error {
	return s.addServer(ctx, libID, func(b *Batch) error { return b.PutServerTrack(ctx, t, true) })
}

// AddServerAlbum is AddServerTrack for an album and its tracks. listed puts
// it on the album list; false leaves an existing row's place alone.
func (s *Store) AddServerAlbum(ctx context.Context, libID string, a source.Album, listed bool) error {
	if !validID(a.ID) {
		return fmt.Errorf("album id %q can't be stored", a.ID)
	}
	return s.addServer(ctx, libID, func(b *Batch) error {
		if err := b.putServerAlbum(ctx, a, true, listed); err != nil {
			return err
		}
		for _, t := range a.Tracks {
			if t.AlbumID == "" {
				t.AlbumID, t.Album = a.ID, a.Name
			}
			if err := b.PutServerTrack(ctx, t, true); err != nil {
				return err
			}
		}
		return nil
	})
}

// AddServerArtist is AddServerTrack for an artist.
func (s *Store) AddServerArtist(ctx context.Context, libID string, a source.Artist) error {
	if !validID(a.ID) {
		return fmt.Errorf("artist id %q can't be stored", a.ID)
	}
	return s.addServer(ctx, libID, func(b *Batch) error { return b.PutServerArtist(ctx, a, true) })
}

func (s *Store) addServer(ctx context.Context, libID string, put func(*Batch) error) error {
	b := s.BeginCatalog(libID, time.Now().UnixNano(), 0)
	defer b.Abort()
	if err := b.atomically(ctx, func() error { return put(b) }); err != nil {
		return err
	}
	return b.Commit()
}

// Synced says whether a turned-on library is a server with a complete sync,
// which is what browsing reads from. A local library never has a stamp.
func (s *Store) Synced(ctx context.Context, libID string) bool {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM libraries WHERE id = ? AND enabled = 1 AND last_scan > 0
		AND catalog_stamp <> ''`, libID).Scan(&n)
	return err == nil
}

// SyncedLibraries is Synced for every library.
func (s *Store) SyncedLibraries(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM libraries WHERE enabled = 1 AND last_scan > 0 AND catalog_stamp <> ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// CatalogState is the stamp of a library's last sync and when it finished;
// both are empty before the first.
func (s *Store) CatalogState(ctx context.Context, libID string) (stamp string, lastScan int64, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT catalog_stamp, last_scan FROM libraries WHERE id = ?", libID).Scan(&stamp, &lastScan)
	return stamp, lastScan, err
}

// The stamps that mark a catalog whose old account's rows are still to clear,
// with or without the app's own hearts; no server sends them.
const (
	stampForget     = "dmusic:forget"
	stampForgetKeep = "dmusic:forget-keep"
)

// UpdateLibraryAccount is UpdateLibrary that, with forget set, also records
// in the same transaction that the library's rows belong to an old account
// (keeping the app's own hearts when *forget) and makes it unsynced, so a
// restart before the clear still clears them.
func (s *Store) UpdateLibraryAccount(ctx context.Context, lib source.Library, forget *bool) error {
	if forget == nil {
		return s.UpdateLibrary(ctx, lib)
	}
	cfg, err := json.Marshal(lib.Config)
	if err != nil {
		return err
	}
	stamp := stampForget
	if *forget {
		stamp = stampForgetKeep
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE libraries SET name = ?, enabled = ?, config = ?, last_scan = 0, catalog_stamp = ? WHERE id = ?",
		lib.Name, lib.Enabled, string(cfg), stamp, lib.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("source %s: %w", lib.ID, source.ErrNotFound)
	}
	return tx.Commit()
}

// syncStamp is a stored stamp as a server may see it: a mark of the app's
// own is no server's stamp.
func syncStamp(stamp string) string {
	if strings.HasPrefix(stamp, "dmusic:") {
		return ""
	}
	return stamp
}

// PendingForgets lists the libraries UpdateLibraryAccount marked and ClearCatalog
// hasn't cleared yet, with whether their hearts stay.
func (s *Store) PendingForgets(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, catalog_stamp FROM libraries WHERE catalog_stamp IN (?, ?)", stampForget, stampForgetKeep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id, stamp string
		if err := rows.Scan(&id, &stamp); err != nil {
			return nil, err
		}
		out[id] = stamp == stampForgetKeep
	}
	return out, rows.Err()
}

// SetCatalogStamp keeps a newer stamp for a catalog that hasn't changed.
func (s *Store) SetCatalogStamp(ctx context.Context, libID, stamp string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE libraries SET catalog_stamp = ? WHERE id = ?", stamp, libID)
	return err
}

// SetCatalogSynced records a complete sync.
func (s *Store) SetCatalogSynced(ctx context.Context, libID, stamp string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE libraries SET catalog_stamp = ?, last_scan = unixepoch() WHERE id = ?", stamp, libID)
	return err
}

// ClearCatalog forgets a library's rows and sync: ids and favorites belong
// to the account they were read with. keepHearts keeps the favorites set in
// the app with Sync favorites off, and the rows they need to list; the
// account's follows go.
func (s *Store) ClearCatalog(ctx context.Context, libID string, keepHearts bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	clear := []string{
		"DELETE FROM tracks WHERE library_id = ?1",
		"DELETE FROM albums WHERE library_id = ?1",
		"DELETE FROM artists WHERE library_id = ?1",
		"DELETE FROM item_artists WHERE library_id = ?1",
		"DELETE FROM marks WHERE library_id = ?1",
		"DELETE FROM playlist_added WHERE library_id = ?1",
	}
	if keepHearts {
		hearted := func(kind, col string) string {
			return " AND " + col + " NOT IN (SELECT id FROM marks WHERE library_id = ?1 AND kind = '" + kind + "' AND favorite = 1)"
		}
		clear = []string{
			forgetAccountFollows,
			"DELETE FROM tracks WHERE library_id = ?1" + hearted(source.ItemTrack, "id") + hearted(source.ItemAlbum, "album_id"),
			"DELETE FROM albums WHERE library_id = ?1 AND id NOT IN (SELECT album_id FROM tracks WHERE library_id = ?1)" + hearted(source.ItemAlbum, "id"),
			"DELETE FROM item_artists WHERE library_id = ?1 AND kind = 'track' AND item_id NOT IN (SELECT id FROM tracks WHERE library_id = ?1)",
			"DELETE FROM item_artists WHERE library_id = ?1 AND kind = 'album' AND item_id NOT IN (SELECT id FROM albums WHERE library_id = ?1)",
			`DELETE FROM artists WHERE library_id = ?1 AND id NOT IN (SELECT artist_id FROM tracks WHERE library_id = ?1)
				AND id NOT IN (SELECT artist_id FROM albums WHERE library_id = ?1)
				AND id NOT IN (SELECT artist_id FROM item_artists WHERE library_id = ?1)` + hearted(source.ItemArtist, "id"),
			"DELETE FROM marks WHERE library_id = ?1 AND favorite = 0 AND rating = 0",
		}
	}
	for _, q := range clear {
		if _, err := tx.ExecContext(ctx, q, libID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE libraries SET last_scan = 0, catalog_stamp = '' WHERE id = ?", libID); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkChange is one favorite that differs from what the index had.
type MarkChange struct {
	Kind, ID string
	Favorite bool
}

// favoriteItem is a kind and id, as the favorites list names an item.
type favoriteItem struct{ kind, id string }

func listedItems(listed source.SearchResult) map[favoriteItem]bool {
	want := map[favoriteItem]bool{}
	for _, a := range listed.Artists {
		want[favoriteItem{source.ItemArtist, a.ID}] = true
	}
	for _, a := range listed.Albums {
		want[favoriteItem{source.ItemAlbum, a.ID}] = true
	}
	for _, t := range listed.Tracks {
		want[favoriteItem{source.ItemTrack, t.ID}] = true
	}
	return want
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// storedFavorites maps each favorite to whether the account is known to have
// it.
func storedFavorites(ctx context.Context, q queryer, libID string) (map[favoriteItem]bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT kind, id, changed_at = 0 FROM marks WHERE library_id = ? AND favorite = 1", libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[favoriteItem]bool{}
	for rows.Next() {
		var it favoriteItem
		var known bool
		if err := rows.Scan(&it.kind, &it.id, &known); err != nil {
			return nil, err
		}
		have[it] = known
	}
	return have, rows.Err()
}

// shortFavorites says how many stored favorites a listing would take off, and
// whether that is a list too short to believe: under half of what the account
// is known to have.
func shortFavorites(want, have map[favoriteItem]bool) (dropped int, short bool) {
	known := 0
	for it, ok := range have {
		if ok {
			known++
			if !want[it] {
				dropped++
			}
		}
	}
	return dropped, len(want)*2 < known
}

// FavoritesShort is shortFavorites for what the index holds: how many
// favorites the listing would take off, and whether it is too short to apply
// without asking.
func (s *Store) FavoritesShort(ctx context.Context, libID string, listed source.SearchResult) (dropped int, short bool, err error) {
	have, err := storedFavorites(ctx, s.db, libID)
	if err != nil {
		return 0, false, err
	}
	dropped, short = shortFavorites(listedItems(listed), have)
	return dropped, short, nil
}

// knowOlderMarks marks the hearts, ratings and follows that earlier versions
// left on a syncing server as the account's, except those still waiting to be
// sent. It does its work once.
func (s *Store) knowOlderMarks(ctx context.Context, waiting func(lib, kind, id string) bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT o.library_id, o.kind, o.id FROM older_marks o JOIN libraries l ON l.id = o.library_id
		WHERE l.kind <> 'local' AND COALESCE(json_extract(l.config, '$.syncFavorites'), 1)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var known [][3]string
	for rows.Next() {
		var m [3]string
		if err := rows.Scan(&m[0], &m[1], &m[2]); err != nil {
			return err
		}
		if !waiting(m[0], m[1], m[2]) {
			known = append(known, m)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range known {
		if _, err := tx.ExecContext(ctx, "UPDATE marks SET changed_at = 0 WHERE library_id = ? AND kind = ? AND id = ?", m[0], m[1], m[2]); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM older_marks"); err != nil {
		return err
	}
	return tx.Commit()
}

// An unfollow in the app has nothing left to override once the account's list
// lacks the artist too: a later follow from elsewhere shows.
func endUnfollows(ctx context.Context, tx *sql.Tx, libID string, listed map[favoriteItem]bool, since int64, keep func(kind, id string) bool) error {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM marks WHERE library_id = ? AND kind = ? AND favorite = 0 AND hearted_at = 0 AND changed_at > 0 AND changed_at < ?",
		libID, source.ItemArtist, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if !listed[favoriteItem{source.ItemArtist, id}] && (keep == nil || !keep(source.ItemArtist, id)) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, "UPDATE marks SET changed_at = 0 WHERE library_id = ? AND kind = ? AND id = ?", libID, source.ItemArtist, id); err != nil {
			return err
		}
	}
	return nil
}

// ApplyFavorites adds the hearts the server listed and takes off those it had
// and no longer lists, except for items keep names and marks changed on this
// device at or after since.
// A list too short to believe is an error unless force is set.
func (s *Store) ApplyFavorites(ctx context.Context, libID string, listed source.SearchResult, since int64, keep func(kind, id string) bool, force bool) ([]MarkChange, error) {
	want := listedItems(listed)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	have, err := storedFavorites(ctx, tx, libID)
	if err != nil {
		return nil, err
	}
	// Acting on a short list deletes offline copies, so it gets the walk's
	// rule: a real change arrives with the next walk, item by item.
	if _, short := shortFavorites(want, have); short && !force {
		return nil, fmt.Errorf("the server lists %d favorites, %d are stored; nothing changed", len(want), len(have))
	}
	var changes []MarkChange
	apply := func(it favoriteItem, on bool) error {
		if !validID(it.id) || keep != nil && keep(it.kind, it.id) {
			return nil
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO marks (library_id, kind, id, favorite, changed_at) VALUES (?1, ?2, ?3, ?4, 0)
			ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = ?4, changed_at = iif(?4, 0, changed_at)
			WHERE marks.changed_at < ?5 AND (?4 OR marks.changed_at = 0)`, libID, it.kind, it.id, on, since)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			if !on {
				if _, err := tx.ExecContext(ctx, noteHeartOff, libID, it.kind, it.id); err != nil {
					return err
				}
			}
			changes = append(changes, MarkChange{it.kind, it.id, on})
		}
		return nil
	}
	for it := range want {
		known, stored := have[it]
		if !stored {
			if err := apply(it, true); err != nil {
				return nil, err
			}
		} else if !known && (keep == nil || !keep(it.kind, it.id)) {
			if _, err := tx.ExecContext(ctx, "UPDATE marks SET changed_at = 0 WHERE library_id = ? AND kind = ? AND id = ? AND changed_at < ?",
				libID, it.kind, it.id, since); err != nil {
				return nil, err
			}
		}
	}
	for it := range have {
		if !want[it] {
			if err := apply(it, false); err != nil {
				return nil, err
			}
		}
	}
	if err := endUnfollows(ctx, tx, libID, want, since, keep); err != nil {
		return nil, err
	}
	return changes, tx.Commit()
}

// MarkRef names a marked item of a library.
type MarkRef struct {
	Kind, ID string
}

// ClearFavorites takes the account's favorites of a library off, except the
// followed artists with keepFollows. Hearts the account was never seen to have
// stay, and so do the ratings. It returns the items it took off.
func (s *Store) ClearFavorites(ctx context.Context, libID string, keepFollows bool) ([]MarkChange, error) {
	spared := ""
	if keepFollows {
		spared = source.ItemArtist
	}
	if _, err := s.db.ExecContext(ctx, noteHeartsOff+" AND changed_at = 0 AND kind <> ?", libID, spared); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "UPDATE marks SET favorite = 0 WHERE library_id = ? AND favorite <> 0 AND changed_at = 0 AND kind <> ? RETURNING kind, id", libID, spared)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MarkChange
	for rows.Next() {
		var c MarkChange
		if err := rows.Scan(&c.Kind, &c.ID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LocalFavorites lists the favorites set on this device, which the server
// may not have.
func (s *Store) LocalFavorites(ctx context.Context, libID string) ([]MarkRef, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind, id FROM marks WHERE library_id = ? AND favorite = 1 AND changed_at > 0 ORDER BY kind, id", libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MarkRef
	for rows.Next() {
		var m MarkRef
		if err := rows.Scan(&m.Kind, &m.ID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Marked lists every item of a library that has a mark row, favorite or not.
func (s *Store) Marked(ctx context.Context, libID string) ([]MarkRef, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind, id FROM marks WHERE library_id = ?", libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MarkRef
	for rows.Next() {
		var m MarkRef
		if err := rows.Scan(&m.Kind, &m.ID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// favoriteMarksBatch keeps each query well below SQLite's limit on
// parameters.
const favoriteMarksBatch = 500

// FavoriteMarks says which of the ids of one kind are favorites; an id
// that isn't is left out.
func (s *Store) FavoriteMarks(ctx context.Context, libID, kind string, ids []string) (map[string]bool, error) {
	if !source.ValidItemKind(kind) {
		return nil, fmt.Errorf("%q is not track, album or artist", kind)
	}
	out := map[string]bool{}
	for chunk := range slices.Chunk(ids, favoriteMarksBatch) {
		if err := s.favoriteMarks(ctx, libID, kind, chunk, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) favoriteMarks(ctx context.Context, libID, kind string, ids []string, out map[string]bool) error {
	args := []any{libID, kind}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM marks WHERE library_id = ? AND kind = ? AND favorite = 1
		AND id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		out[id] = true
	}
	return rows.Err()
}

// Unfavorited lists which of the tracks lost their heart, and their album's:
// taken off in the app, or on the server by a list the app believed. albums has
// each track's album, for those the index no longer holds. A track the app knows
// of no heart taken off is left out, rated or not.
func (s *Store) Unfavorited(ctx context.Context, libID string, albums map[string]string) ([]string, error) {
	asked, err := json.Marshal(albums)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT q.key FROM json_each(?2) q
		LEFT JOIN tracks t ON t.library_id = ?1 AND t.id = q.key
		LEFT JOIN marks own ON own.library_id = ?1 AND own.kind = 'track' AND own.id = q.key
		LEFT JOIN marks al ON al.library_id = ?1 AND al.kind = 'album' AND al.id = coalesce(t.album_id, q.value)
		WHERE EXISTS (SELECT 1 FROM marks o WHERE o.library_id = ?1 AND (o.kind = 'off:track' AND o.id = q.key
			OR o.kind = 'off:album' AND o.id = coalesce(t.album_id, q.value))) AND coalesce(own.favorite, 0) = 0 AND coalesce(al.favorite, 0) = 0`,
		libID, string(asked))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ApplyPlays stores the server's play counts of tracks.
func (s *Store) ApplyPlays(ctx context.Context, libID string, tracks []source.Track) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range tracks {
		if _, err := tx.ExecContext(ctx, "UPDATE tracks SET play_count = ?, last_played = ? WHERE library_id = ? AND id = ?",
			max(t.PlayCount, 0), t.LastPlayed, libID, t.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AddPlay counts a play the server accepted, so lists show it before the
// next read of the server's numbers.
func (s *Store) AddPlay(ctx context.Context, libID, id string, at int64) error {
	var album string
	err := s.db.QueryRowContext(ctx, "SELECT album_id FROM tracks WHERE library_id = ? AND id = ?", libID, id).Scan(&album)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []struct{ table, id string }{{"tracks", id}, {"albums", album}} {
		if _, err := tx.ExecContext(ctx, "UPDATE "+q.table+` SET play_count = play_count + 1, last_played = max(last_played, ?)
			WHERE library_id = ? AND id = ?`, at, libID, q.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
