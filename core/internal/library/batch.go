package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// IndexedTrack is a track row with what the scanner needs to skip unchanged
// files.
type IndexedTrack struct {
	source.Track
	Path  string
	Size  int64
	MTime int64
	// ReplayGain tag values in dB; nil when the file has no such tag.
	RGTrack *float64
	RGAlbum *float64
	// AlbumArtists are the album's artists; Track.Artists the track's.
	AlbumArtists []source.ArtistRef
	// Which album tags the file has; Compilation is COMPILATION (iTunes TCMP) set.
	AlbumArtistTagged bool
	AlbumTagged       bool
	Compilation       bool
	// The album facts this file is tagged with; see albumTags.
	ReleaseType string
	// PictureNo counts from 1 to the file's embedded picture to show; 0 is none.
	PictureNo int
	// PictureFile is the cached copy of that picture and Track.CoverID its id.
	PictureFile string
	// AlbumPicture is the id of the picture in the album cover PutTrack gets.
	AlbumPicture string
}

// FileStamps returns path → (size, mtime) for a library, to skip unchanged
// files on rescan. Missing tracks get a zero stamp, so they are reread and
// lose the mark once their file is back.
func (s *Store) FileStamps(ctx context.Context, libID string) (map[string][2]int64, error) {
	return s.fileStamps(ctx, "library_id = ?2", "", libID)
}

// FileStampsUnder is FileStamps for the tracks at or below dir.
func (s *Store) FileStampsUnder(ctx context.Context, libID, dir string) (map[string][2]int64, error) {
	return s.fileStamps(ctx, under+" AND library_id = ?2", dir, libID)
}

func (s *Store) fileStamps(ctx context.Context, where, dir, libID string) (map[string][2]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT path, CASE missing WHEN 0 THEN size ELSE -1 END, mtime FROM tracks WHERE "+where, dir, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][2]int64)
	for rows.Next() {
		var p string
		var size, mtime int64
		if err := rows.Scan(&p, &size, &mtime); err != nil {
			return nil, err
		}
		out[p] = [2]int64{size, mtime}
	}
	return out, rows.Err()
}

// PictureFiles returns path → picture file for the tracks that have one.
func (s *Store) PictureFiles(ctx context.Context, libID string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT path, cover FROM tracks WHERE library_id = ? AND cover <> ''", libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var path, file string
		if err := rows.Scan(&path, &file); err != nil {
			return nil, err
		}
		out[path] = file
	}
	return out, rows.Err()
}

// under matches a path that is dir itself or lies below it. The range, up to
// the byte after '/', lets the (library_id, path) index find them.
const under = "(path >= ?1 AND path < ?1 || '0' AND (path = ?1 OR path >= ?1 || '/'))"

// HasTracksUnder says whether the index has tracks at or below dir.
func (s *Store) HasTracksUnder(ctx context.Context, libID, dir string) bool {
	var n int
	_ = s.db.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM tracks WHERE "+under+" AND library_id = ?2 LIMIT 1)",
		dir, libID).Scan(&n)
	return n > 0
}

// AllMissing says whether dir has indexed tracks and every one is marked
// missing.
func (s *Store) AllMissing(ctx context.Context, libID, dir string) bool {
	var all bool
	_ = s.db.QueryRowContext(ctx, "SELECT coalesce(min(missing), 0) FROM tracks WHERE "+under+" AND library_id = ?2",
		dir, libID).Scan(&all)
	return all
}

// MarkMissing flags the tracks at or below dir as missing, keeping them in
// the index. It reports whether any track changed.
func (s *Store) MarkMissing(ctx context.Context, libID, dir string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "UPDATE tracks SET missing = 1 WHERE "+under+" AND library_id = ?2 AND missing = 0", dir, libID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.changed(libID, nil)
	}
	return n > 0, nil
}

// TrackReason says why an indexed track can't play: its file is known to
// be gone, or the player doesn't play its format.
func (s *Store) TrackReason(ctx context.Context, libID, id string) Reason {
	var missing bool
	var path string
	err := s.db.QueryRowContext(ctx, "SELECT missing, path FROM tracks WHERE library_id = ? AND id = ?", libID, id).Scan(&missing, &path)
	switch {
	case err != nil:
		return Reason{}
	case missing:
		return TrackMissing
	case !s.canPlay(path):
		return NeedsMPV
	}
	return Reason{}
}

// TrackByPath finds the indexed track of a file in any enabled library.
// CROSS JOIN keeps libraries the outer loop, so each lookup uses the
// (library_id, path) index instead of scanning every track.
func (s *Store) TrackByPath(ctx context.Context, path string) (source.Ref, bool) {
	var ref source.Ref
	if path == "" {
		return ref, false
	}
	err := s.db.QueryRowContext(ctx, `SELECT t.library_id, t.id FROM libraries l CROSS JOIN tracks t
		ON t.library_id = l.id AND t.path = ? WHERE l.enabled = 1 LIMIT 1`, path).Scan(&ref.Library, &ref.ID)
	return ref, err == nil
}

// Path returns the file of an indexed track.
func (s *Store) Path(ctx context.Context, libID, id string) (string, bool) {
	var p string
	err := s.db.QueryRowContext(ctx, "SELECT path FROM tracks WHERE library_id = ? AND id = ?", libID, id).Scan(&p)
	return p, err == nil
}

// Batch writes one scan generation. Rows not touched in gen are removed by
// Finish. It commits every batchFor, so a long scan never holds the write
// lock for long; the generation keeps the partial commits consistent.
type Batch struct {
	db     *DB
	tx     *sql.Tx
	opened time.Time
	libID  string
	gen    int64
	// since guards marks during a sync; see BeginCatalog.
	since int64
	// hold keeps the open transaction from committing in the middle of
	// writes that belong together; listing does the same from the album list
	// to the next Commit.
	hold    bool
	listing bool
	// dateNew dates the albums a sync sees for the first time and whose
	// source gives no date; albumAt counts the listed ones.
	dateNew int64
	albumAt int
	// discTitles are those of the albums a sync put, by album id.
	discTitles map[string]map[int]string
	// catalog is a server sync (BeginCatalog), leaveFavorites one that
	// writes ratings only.
	catalog        bool
	leaveFavorites bool
	// swept is set once Sweep has dropped the unseen tracks, removed counts them.
	swept   bool
	removed int
	// replaced are cover files taken off a track or an album.
	replaced []string
	// The albums and artists a local file batch wrote or took a track from,
	// and the tracks it removed: all a partial scan can have orphaned.
	albums, artists idSet
	gone            []string
}

type idSet map[string]bool

func (s *idSet) add(ids ...string) {
	if *s == nil {
		*s = idSet{}
	}
	for _, id := range ids {
		(*s)[id] = true
	}
}

// jsonIDs passes any number of ids as one parameter, for json_each.
func jsonIDs(ids []string) string {
	data, _ := json.Marshal(ids)
	return string(data)
}

// each runs a query inside the batch and calls f for every row.
func (b *Batch) each(ctx context.Context, f func(*sql.Rows) error, q string, args ...any) error {
	rows, err := b.query(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

const batchFor = 250 * time.Millisecond

func (s *Store) Begin(_ context.Context, libID string, gen int64) (*Batch, error) {
	return &Batch{db: s.db, libID: libID, gen: gen}, nil
}

// open commits the transaction once it has been open for batchFor, unless
// held, and begins the next one.
func (b *Batch) open(ctx context.Context) error {
	if b.tx != nil && !b.hold && !b.listing && time.Since(b.opened) > batchFor {
		err := b.tx.Commit()
		b.tx = nil
		if err != nil {
			return err
		}
	}
	if b.tx == nil {
		tx, err := b.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		b.tx, b.opened = tx, time.Now()
	}
	return nil
}

func (b *Batch) exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if err := b.open(ctx); err != nil {
		return nil, err
	}
	return b.tx.ExecContext(ctx, q, args...)
}

// query reads inside the batch, so it sees the batch's own writes.
func (b *Batch) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if err := b.open(ctx); err != nil {
		return nil, err
	}
	return b.tx.QueryContext(ctx, q, args...)
}

// atomically runs f in one transaction: nothing f writes is committed
// without the rest.
func (b *Batch) atomically(ctx context.Context, f func() error) error {
	if err := b.open(ctx); err != nil {
		return err
	}
	b.hold = true
	defer func() { b.hold = false }()
	return f()
}

// Commit ends the open transaction, so nothing holds the write lock while
// the next page comes over the network.
func (b *Batch) Commit() error {
	b.listing = false
	if b.tx == nil {
		return nil
	}
	err := b.tx.Commit()
	b.tx = nil
	return err
}

func (b *Batch) Touch(ctx context.Context, path string) error {
	_, err := b.exec(ctx, "UPDATE tracks SET scan_gen = ? WHERE library_id = ? AND path = ?", b.gen, b.libID, path)
	return err
}

// KeepMissing keeps the tracks at or below dir through this scan, marked
// missing: their folder is gone, which may only mean an unmounted drive.
func (b *Batch) KeepMissing(ctx context.Context, dir string) error {
	_, err := b.exec(ctx, "UPDATE tracks SET scan_gen = ?3, missing = 1 WHERE "+under+" AND library_id = ?2",
		dir, b.libID, b.gen)
	return err
}

// sameAudio is a reread file whose audio is still the one measured: a tag
// write (ratings, a cover) moves the mtime but keeps the duration and
// changes the size by little. A re-encode to the same length within 64 KiB
// keeps its old measurement too.
const sameAudio = "tracks.duration = excluded.duration AND abs(tracks.size - excluded.size) <= 65536"

func (b *Batch) PutTrack(ctx context.Context, t IndexedTrack, cover string) error {
	var old retired
	err := b.each(ctx, func(rows *sql.Rows) error {
		var album, artist, file, picture string
		err := rows.Scan(&album, &artist, &file, &picture)
		b.albums.add(album)
		b.artists.add(artist)
		if file != t.PictureFile {
			b.replace(file)
			old = retired{id: picture, track: t.ID, album: album}
		}
		return err
	}, "SELECT album_id, artist_id, cover, cover_id FROM tracks WHERE library_id = ? AND id = ?", b.libID, t.ID)
	if err == nil {
		err = b.retire(ctx, old)
	}
	if err != nil {
		return err
	}
	pictureID := ""
	if t.PictureFile != "" {
		pictureID = t.CoverID
	}
	b.albums.add(t.AlbumID)
	b.artists.add(t.ArtistID)
	_, err = b.exec(ctx, `INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id,
			album_artist, track_no, disc_no, year, genre, duration, size, mtime, scan_gen, rg_track_gain, rg_album_gain,
			composer, format, bitrate, album_artist_tagged, album_tagged, compilation, disc_title, release_type, original_year, match_key, added, cover, cover_id, regroup_from, first_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', unixepoch())
		ON CONFLICT (library_id, id) DO UPDATE SET path = excluded.path, title = excluded.title,
			artist = excluded.artist, artist_id = excluded.artist_id, album = excluded.album,
			album_id = excluded.album_id, album_artist = excluded.album_artist, track_no = excluded.track_no,
			disc_no = excluded.disc_no, year = excluded.year, genre = excluded.genre,
			duration = excluded.duration, size = excluded.size, mtime = excluded.mtime, scan_gen = excluded.scan_gen, missing = 0,
			rg_track_gain = excluded.rg_track_gain, rg_album_gain = excluded.rg_album_gain,
			composer = excluded.composer, format = excluded.format, bitrate = excluded.bitrate,
			album_artist_tagged = excluded.album_artist_tagged, album_tagged = excluded.album_tagged,
			compilation = excluded.compilation, disc_title = excluded.disc_title, release_type = excluded.release_type,
			original_year = excluded.original_year, match_key = excluded.match_key,
			cover = excluded.cover, cover_id = excluded.cover_id,
			added = coalesce(nullif(tracks.added, 0), excluded.added), regroup_from = coalesce(tracks.regroup_from, tracks.album_id),
			loudness_gain = CASE WHEN `+sameAudio+` THEN tracks.loudness_gain END,
			loudness_state = CASE WHEN `+sameAudio+` THEN tracks.loudness_state ELSE '' END,
			silence_start = CASE WHEN `+sameAudio+` THEN tracks.silence_start END,
			silence_end = CASE WHEN `+sameAudio+` THEN tracks.silence_end END`,
		b.libID, t.ID, t.Path, t.Title, t.Artist, t.ArtistID, t.Album, t.AlbumID, t.AlbumArtist,
		t.TrackNo, t.DiscNo, t.Year, t.Genre, t.Duration, t.Size, t.MTime, b.gen, t.RGTrack, t.RGAlbum,
		t.Composer, t.Format, t.Bitrate, t.AlbumArtistTagged, t.AlbumTagged, t.Compilation, t.DiscTitle, t.ReleaseType, t.OriginalYear, matchKey(t.Track), source.Date(t.MTime/1e9), t.PictureFile, pictureID)
	if err != nil {
		return fmt.Errorf("index %s: %w", t.Path, err)
	}
	if len(t.AlbumArtists) == 0 {
		if _, err := b.exec(ctx, `INSERT INTO artists (library_id, id, name) VALUES (?, ?, ?)
			ON CONFLICT DO NOTHING`, b.libID, t.ArtistID, t.AlbumArtist); err != nil {
			return err
		}
	}
	if err := b.putArtists(ctx, source.ItemTrack, t.ID, t.Artists); err != nil {
		return err
	}
	if err := b.putArtists(ctx, source.ItemAlbum, t.AlbumID, t.AlbumArtists); err != nil {
		return err
	}
	// The same file name may hold another picture than before, so its id follows the name.
	_, err = b.exec(ctx, `INSERT INTO albums (library_id, id, name, artist, artist_id, year, cover, cover_id, added)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, (SELECT added FROM tracks WHERE library_id = ? AND id = ?))
		ON CONFLICT (library_id, id) DO UPDATE SET year = max(albums.year, excluded.year),
			cover_id = CASE WHEN excluded.cover <> '' AND albums.cover IN ('', excluded.cover) THEN excluded.cover_id ELSE albums.cover_id END,
			cover = CASE WHEN albums.cover = '' THEN excluded.cover ELSE albums.cover END,
			added = CASE WHEN albums.added = 0 THEN excluded.added ELSE min(albums.added, excluded.added) END`,
		b.libID, t.AlbumID, t.Album, t.AlbumArtist, t.ArtistID, t.Year, cover, t.AlbumPicture, b.libID, t.ID)
	return err
}

func (b *Batch) putArtists(ctx context.Context, kind, id string, refs []source.ArtistRef) error {
	if err := b.dropArtists(ctx, "item_id = ?3", kind, id); err != nil {
		return err
	}
	for i, a := range refs {
		b.artists.add(a.ID)
		if _, err := b.exec(ctx, "INSERT INTO artists (library_id, id, name) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", b.libID, a.ID, a.Name); err != nil {
			return err
		}
		if _, err := b.exec(ctx, "INSERT INTO item_artists VALUES (?, ?, ?, ?, ?)", b.libID, kind, id, i, a.ID); err != nil {
			return err
		}
	}
	return nil
}

// dropArtists deletes item_artists rows of one kind and notes their artists.
func (b *Batch) dropArtists(ctx context.Context, where, kind, arg string) error {
	return b.each(ctx, func(rows *sql.Rows) error {
		var artist string
		err := rows.Scan(&artist)
		b.artists.add(artist)
		return err
	}, "DELETE FROM item_artists WHERE library_id = ?1 AND kind = ?2 AND "+where+" RETURNING artist_id", b.libID, kind, arg)
}

// Stale lists the libraries with files the next scan must reread (after a
// migration) or folders it must group (after a scan that stopped first). A
// server row has no file, and may have no date either.
func (s *Store) Stale(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT library_id FROM tracks WHERE (mtime = 0 OR regroup_from IS NOT NULL) AND path <> ''")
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

// Finish drops rows the scan didn't see (unless Sweep already did), then
// albums and artists left without tracks, and commits. A sync keeps
// favorite artists without tracks (followed ones). It returns how many
// tracks were removed. With scope, only rows at or below those paths count
// as seen or unseen (a partial scan); without, the whole library does.
func (b *Batch) Finish(ctx context.Context, scope ...string) (int, error) {
	if !b.swept {
		if err := b.Sweep(ctx, scope...); err != nil {
			b.Abort()
			return 0, err
		}
	}
	removed := b.removed
	clean := b.clean
	if !b.catalog && len(scope) > 0 {
		clean = b.cleanTouched
	}
	if err := clean(ctx); err != nil {
		b.Abort()
		return 0, err
	}
	if !b.catalog {
		if _, err := b.exec(ctx, albumTags+"library_id = ?1 AND id IN (SELECT value FROM json_each(?2))",
			b.libID, jsonIDs(slices.Collect(maps.Keys(b.albums)))); err != nil {
			b.Abort()
			return 0, err
		}
	}
	if err := b.tx.Commit(); err != nil {
		return 0, err
	}
	if removed > 0 {
		b.db.compactLater()
	}
	return removed, nil
}

// replace notes a cover file that may no longer be used.
func (b *Batch) replace(cover string) {
	if cover != "" {
		b.replaced = append(b.replaced, cover)
	}
}

// deleteCovered runs a delete that returns cover files, and notes them.
func (b *Batch) deleteCovered(ctx context.Context, q string, args ...any) error {
	return b.each(ctx, func(rows *sql.Rows) error {
		var cover string
		err := rows.Scan(&cover)
		b.replace(cover)
		return err
	}, q+" RETURNING cover", args...)
}

// retired is a picture id a track no longer has.
type retired struct{ id, track, album string }

// retire keeps whose picture an id was: history, the queue and playlists may
// still hold it, and Cover resolves it through this.
func (b *Batch) retire(ctx context.Context, r retired) error {
	if !strings.HasPrefix(r.id, source.PictureID) {
		return nil
	}
	_, err := b.exec(ctx, "INSERT OR REPLACE INTO old_pictures (library_id, id, track_id, album_id) VALUES (?, ?, ?, ?)",
		b.libID, r.id, r.track, r.album)
	return err
}

// clean drops whatever in the library is left without a track.
func (b *Batch) clean(ctx context.Context) error {
	artists := `DELETE FROM artists WHERE library_id = ?1 AND id NOT IN (SELECT artist_id FROM tracks WHERE library_id = ?1)
		AND id NOT IN (SELECT artist_id FROM item_artists WHERE library_id = ?1)`
	if b.catalog {
		artists += " AND id NOT IN (SELECT id FROM marks WHERE library_id = ?1 AND kind = 'artist' AND favorite = 1)"
	}
	albums := "DELETE FROM albums WHERE library_id = ?1 AND id NOT IN (SELECT album_id FROM tracks WHERE library_id = ?1)"
	if b.leaveFavorites {
		albums += " AND id NOT IN (SELECT id FROM marks WHERE library_id = ?1 AND kind = 'album' AND favorite = 1)"
	}
	if err := b.deleteCovered(ctx, albums, b.libID); err != nil {
		return err
	}
	for _, q := range []string{
		"DELETE FROM item_artists WHERE library_id = ?1 AND kind = 'track' AND item_id NOT IN (SELECT id FROM tracks WHERE library_id = ?1)",
		"DELETE FROM item_artists WHERE library_id = ?1 AND kind = 'album' AND item_id NOT IN (SELECT id FROM albums WHERE library_id = ?1)",
		artists,
	} {
		if _, err := b.exec(ctx, q, b.libID); err != nil {
			return err
		}
	}
	return nil
}

// cleanTouched is clean for a partial scan of files: it looks only at what
// the batch touched, so one changed file doesn't cost a pass over the library.
func (b *Batch) cleanTouched(ctx context.Context) error {
	if err := b.dropArtists(ctx, "item_id IN (SELECT value FROM json_each(?3))", source.ItemTrack, jsonIDs(b.gone)); err != nil {
		return err
	}
	var albums []string
	err := b.each(ctx, func(rows *sql.Rows) error {
		var id, artist, cover string
		err := rows.Scan(&id, &artist, &cover)
		b.replace(cover)
		albums = append(albums, id)
		b.artists.add(artist)
		return err
	}, `DELETE FROM albums WHERE library_id = ?1 AND id IN (SELECT value FROM json_each(?2))
		AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.library_id = ?1 AND t.album_id = albums.id) RETURNING id, artist_id, cover`,
		b.libID, jsonIDs(slices.Collect(maps.Keys(b.albums))))
	if err != nil {
		return err
	}
	if err := b.dropArtists(ctx, "item_id IN (SELECT value FROM json_each(?3))", source.ItemAlbum, jsonIDs(albums)); err != nil {
		return err
	}
	_, err = b.exec(ctx, `DELETE FROM artists WHERE library_id = ?1 AND id IN (SELECT value FROM json_each(?2))
		AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.library_id = ?1 AND t.artist_id = artists.id)
		AND NOT EXISTS (SELECT 1 FROM item_artists ia WHERE ia.library_id = ?1 AND ia.artist_id = artists.id)`,
		b.libID, jsonIDs(slices.Collect(maps.Keys(b.artists))))
	return err
}

// spared is the condition that keeps a sweep from tracks the app holds the
// only record of: with favorites left to the app, a heart is the only record
// of an item the service doesn't hold, such as a search result.
func (b *Batch) spared() string {
	if !b.leaveFavorites {
		return ""
	}
	return ` AND NOT EXISTS (SELECT 1 FROM marks m WHERE m.library_id = tracks.library_id AND m.kind = 'track'
			AND m.id = tracks.id AND m.favorite = 1)
		AND NOT EXISTS (SELECT 1 FROM marks m WHERE m.library_id = tracks.library_id AND m.kind = 'album'
			AND m.id = tracks.album_id AND m.favorite = 1)`
}

// Unseen counts the tracks a Sweep of the whole library would drop.
func (b *Batch) Unseen(ctx context.Context) (n int, err error) {
	rows, err := b.query(ctx, "SELECT count(*) FROM tracks WHERE library_id = ? AND scan_gen <> ?"+b.spared(), b.libID, b.gen)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	if rows.Next() {
		err = rows.Scan(&n)
	}
	return n, err
}

// Sweep drops the tracks the scan didn't see, scoped as in Finish, and
// marks the folders they leave for RegroupFolder.
func (b *Batch) Sweep(ctx context.Context, scope ...string) error {
	b.swept = true
	var paths []string
	var pictures []retired
	del := func(where string, args ...any) error {
		return b.each(ctx, func(rows *sql.Rows) error {
			var p, id, album, artist, file, picture string
			err := rows.Scan(&p, &id, &album, &artist, &file, &picture)
			b.replace(file)
			if file != "" {
				pictures = append(pictures, retired{id: picture, track: id, album: album})
			}
			paths = append(paths, p)
			b.gone = append(b.gone, id)
			b.albums.add(album)
			b.artists.add(artist)
			return err
		}, "DELETE FROM tracks WHERE "+where+" RETURNING path, id, album_id, artist_id, cover, cover_id", args...)
	}
	spare := b.spared()
	return b.atomically(ctx, func() error {
		if len(scope) == 0 {
			if err := del("library_id = ? AND scan_gen <> ?"+spare, b.libID, b.gen); err != nil {
				return err
			}
		}
		for _, p := range scope {
			if err := del(under+" AND library_id = ?2 AND scan_gen <> ?3"+spare, p, b.libID, b.gen); err != nil {
				return err
			}
		}
		b.removed += len(paths)
		for _, r := range pictures {
			if err := b.retire(ctx, r); err != nil {
				return err
			}
		}
		for _, dir := range folders(paths) {
			if _, err := b.exec(ctx, "UPDATE tracks SET regroup_from = coalesce(regroup_from, album_id) WHERE "+inFolder,
				folderKey(dir), b.libID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Changed tells listeners that a library's index changed outside a request;
// d is nil when what changed isn't known.
func (s *Store) Changed(libID string, d *Delta) { s.changed(libID, d) }

// Abort drops the writes since the last commit.
func (b *Batch) Abort() {
	b.listing = false
	if b.tx != nil {
		_ = b.tx.Rollback()
	}
}
