package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Conava/dux-music/core/internal/source"
)

// inFolder matches the files directly in a folder (?1, from folderKey) of a
// library (?2), through the (library_id, path) index.
const inFolder = "library_id = ?2 AND path > ?1 || '/' AND path < ?1 || '0' AND instr(substr(path, length(?1) + 2), '/') = 0"

// albumTags gives local albums the release type and original year of their
// first track by path, so editions merged into one album answer the same after
// every scan. +t.path keeps SQLite on the album index: by path it walks the
// library once per album. The condition naming the albums follows it.
const albumTags = `UPDATE albums SET (release_type, original_year) = (SELECT t.release_type, t.original_year FROM tracks t
	WHERE t.library_id = albums.library_id AND t.album_id = albums.id ORDER BY +t.path LIMIT 1)
	WHERE EXISTS (SELECT 1 FROM tracks t WHERE t.library_id = albums.library_id AND t.album_id = albums.id) AND `

// folderKey is a folder as inFolder takes it: "/" becomes "".
func folderKey(dir string) string { return strings.TrimSuffix(dir, "/") }

// folders lists the distinct folders of local files, sorted.
func folders(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		if d := filepath.Dir(p); !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// PendingFolders lists the folders whose albums wait for RegroupFolder: a
// file in them was added, changed or removed, maybe by a scan that stopped
// before grouping them.
func (b *Batch) PendingFolders(ctx context.Context) ([]string, error) {
	rows, err := b.query(ctx, "SELECT path FROM tracks WHERE library_id = ? AND regroup_from IS NOT NULL AND path <> ''", b.libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return folders(paths), rows.Err()
}

// FolderTrack is a track as the album grouping of its folder sees it.
type FolderTrack struct {
	ID, Path, Artist, Album, AlbumID, AlbumArtist, ArtistID string
	Artists                                                 []source.ArtistRef
	AlbumArtistTagged, AlbumTagged, Compilation             bool
	// From is the album id the track had before the pending regroup; "" for a new track.
	From string
}

// FolderTracks lists the tracks directly in dir, by path.
func (b *Batch) FolderTracks(ctx context.Context, dir string) ([]FolderTrack, error) {
	rows, err := b.query(ctx, `SELECT t.id, t.path, t.artist, t.album, t.album_id, t.album_artist, t.artist_id, `+
		artistsCol(source.ItemTrack, "t")+`, t.album_artist_tagged, t.album_tagged, t.compilation,
		coalesce(t.regroup_from, t.album_id) FROM tracks t WHERE `+inFolder+` ORDER BY t.path`, folderKey(dir), b.libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FolderTrack
	for rows.Next() {
		var t FolderTrack
		var artists []byte
		if err := rows.Scan(&t.ID, &t.Path, &t.Artist, &t.Album, &t.AlbumID, &t.AlbumArtist, &t.ArtistID, &artists,
			&t.AlbumArtistTagged, &t.AlbumTagged, &t.Compilation, &t.From); err != nil {
			return nil, err
		}
		t.Artists = artistRefs(artists, t.Artist, "")
		out = append(out, t)
	}
	return out, rows.Err()
}

// AlbumGroup is one album of a folder and the tracks that belong to it.
type AlbumGroup struct {
	ID, Name, Artist string
	// Artists are the album artists; the first is the album's artist id.
	Artists []source.ArtistRef
	Tracks  []FolderTrack
}

// RegroupFolder puts the tracks of dir into groups, all in one transaction:
// their album ids, album artists, the albums' rows and artists. An album id
// no track has any more moves to the group most of its tracks went to,
// with its favorite and rating (see AlbumMoves). It clears the folder's
// pending mark and returns the ids of the tracks that changed album.
func (b *Batch) RegroupFolder(ctx context.Context, dir string, groups []AlbumGroup) ([]string, error) {
	var changed []string
	err := b.atomically(ctx, func() error {
		went := map[string]map[string]int{}
		for _, g := range groups {
			if len(g.Tracks) == 0 || len(g.Artists) == 0 {
				continue
			}
			var from, fresh []string
			for _, t := range g.Tracks {
				b.albums.add(t.AlbumID, t.From, g.ID)
				b.artists.add(t.ArtistID, g.Artists[0].ID)
				if t.AlbumID != g.ID || t.AlbumArtist != g.Artist || t.ArtistID != g.Artists[0].ID {
					if _, err := b.exec(ctx, "UPDATE tracks SET album_id = ?, album_artist = ?, artist_id = ? WHERE library_id = ? AND id = ?",
						g.ID, g.Artist, g.Artists[0].ID, b.libID, t.ID); err != nil {
						return err
					}
				}
				if t.AlbumID != g.ID {
					changed = append(changed, t.ID)
				}
				from = append(from, t.AlbumID, t.From)
				if t.AlbumID != t.From && t.AlbumID != g.ID {
					fresh = append(fresh, t.AlbumID)
				}
				if t.From != "" && t.From != g.ID {
					if went[t.From] == nil {
						went[t.From] = map[string]int{}
					}
					went[t.From][g.ID]++
				}
			}
			if err := b.putGroupAlbum(ctx, g, from, fresh); err != nil {
				return err
			}
		}
		if _, err := b.exec(ctx, "UPDATE tracks SET regroup_from = NULL WHERE "+inFolder, folderKey(dir), b.libID); err != nil {
			return err
		}
		// Here too: a scan that stopped before Finish groups its folders next time.
		if _, err := b.exec(ctx, albumTags+"library_id = ?2 AND id IN (SELECT album_id FROM tracks WHERE "+inFolder+")",
			folderKey(dir), b.libID); err != nil {
			return err
		}
		for _, old := range slices.Sorted(maps.Keys(went)) {
			if err := b.moveAlbum(ctx, old, mostOf(went[old])); err != nil {
				return err
			}
		}
		return nil
	})
	return changed, err
}

// putGroupAlbum writes a group's album row. Its cover is one this scan
// found (on fresh, the albums of reread tracks before grouping), else its
// own, else one of the albums its tracks came from (from). A cover it
// replaces goes to ReplacedCovers.
func (b *Batch) putGroupAlbum(ctx context.Context, g AlbumGroup, from, fresh []string) error {
	before, _, err := b.albumPicture(ctx, g.ID)
	if err != nil {
		return err
	}
	args := []any{b.libID, g.ID, g.Name, g.Artist, g.Artists[0].ID}
	for _, id := range slices.Concat(from, fresh) {
		args = append(args, id)
	}
	// Numbered, as pick names the same ids twice.
	marks := func(first, n int) string {
		var list strings.Builder
		for i := range n {
			fmt.Fprintf(&list, ", ?%d", first+i)
		}
		return list.String()
	}
	inFrom, inFresh := marks(6, len(from)), marks(6+len(from), len(fresh))
	// The cover and the id of its picture come from the same row.
	pick := func(col string) string {
		return `coalesce((SELECT ` + col + ` FROM albums WHERE library_id = ?1 AND id IN (?2` + inFrom + `) AND cover <> ''
				ORDER BY id IN (''` + inFresh + `) DESC, id = ?2 DESC, id LIMIT 1), '')`
	}
	_, err = b.exec(ctx, `INSERT INTO albums (library_id, id, name, artist, artist_id, year, cover, cover_id, added)
		SELECT ?1, ?2, ?3, ?4, ?5, coalesce(max(year), 0), `+pick("cover")+`, `+pick("cover_id")+`,
			coalesce(min(nullif(added, 0)), 0)
		FROM tracks WHERE library_id = ?1 AND album_id = ?2
		ON CONFLICT (library_id, id) DO UPDATE SET name = excluded.name, artist = excluded.artist,
			artist_id = excluded.artist_id, year = excluded.year,
			cover = CASE WHEN excluded.cover <> '' THEN excluded.cover ELSE albums.cover END,
			cover_id = CASE WHEN excluded.cover <> '' THEN excluded.cover_id ELSE albums.cover_id END,
			added = CASE WHEN albums.added = 0 THEN excluded.added ELSE min(albums.added, excluded.added) END`, args...)
	if err != nil {
		return err
	}
	after, _, err := b.albumPicture(ctx, g.ID)
	if err != nil {
		return err
	}
	if before != after {
		b.replace(before)
	}
	// The album is real again: a move away from it is over.
	if _, err := b.exec(ctx, "DELETE FROM album_moves WHERE library_id = ? AND old_id = ?", b.libID, g.ID); err != nil {
		return err
	}
	return b.putArtists(ctx, source.ItemAlbum, g.ID, g.Artists)
}

// albumPicture is an album's cover file and the id of the picture in it.
func (b *Batch) albumPicture(ctx context.Context, id string) (cover, picture string, err error) {
	rows, err := b.query(ctx, "SELECT cover, cover_id FROM albums WHERE library_id = ? AND id = ?", b.libID, id)
	if err != nil {
		return "", "", err
	}
	if rows.Next() {
		err = rows.Scan(&cover, &picture)
	}
	return cover, picture, errors.Join(err, rows.Close())
}

// PickAlbumPictures gives the albums of this batch that have no cover file of
// their own the picture of one of their tracks: the one they show while a
// track still holds it, else the first track's. cacheDir holds the cached
// pictures; a cover outside it is a file of the user's and stays.
func (b *Batch) PickAlbumPictures(ctx context.Context, cacheDir string) error {
	return b.atomically(ctx, func() error {
		for _, album := range slices.Sorted(maps.Keys(b.albums)) {
			cover, id, err := b.albumPicture(ctx, album)
			if err != nil {
				return err
			}
			if cover != "" && filepath.Dir(cover) != cacheDir {
				continue
			}
			var file, picture string
			err = b.each(ctx, func(rows *sql.Rows) error { return rows.Scan(&file, &picture) },
				`SELECT cover, cover_id FROM tracks WHERE library_id = ? AND album_id = ? AND cover <> ''
				ORDER BY cover_id <> ?, disc_no, track_no, path LIMIT 1`, b.libID, album, id)
			if err != nil {
				return err
			}
			// Without any id, the cover is from an index that didn't record it: keep it until a file says more.
			if file == cover || file == "" && id == "" {
				continue
			}
			if _, err := b.exec(ctx, "UPDATE albums SET cover = ?, cover_id = ? WHERE library_id = ? AND id = ?",
				file, picture, b.libID, album); err != nil {
				return err
			}
			b.replace(cover)
		}
		return nil
	})
}

// ReplacedCovers lists the cover files taken off a track or an album, which
// may leave a cached copy nothing uses.
func (b *Batch) ReplacedCovers() []string { return b.replaced }

// CoverInUse says whether a track or an album of a library shows the file cover.
func (s *Store) CoverInUse(ctx context.Context, libID, cover string) (bool, error) {
	var used bool
	// A track's picture is named after its id, which has the index.
	id := strings.TrimSuffix(filepath.Base(cover), filepath.Ext(cover))
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM albums WHERE library_id = ?1 AND cover = ?2)
		OR EXISTS (SELECT 1 FROM tracks WHERE library_id = ?1 AND cover_id = ?3 AND cover = ?2)`, libID, cover, id).Scan(&used)
	return used, err
}

// mostOf is the key with the highest count, the smallest key on a tie.
func mostOf(counts map[string]int) string {
	best := ""
	for k, n := range counts {
		if best == "" || n > counts[best] || n == counts[best] && k < best {
			best = k
		}
	}
	return best
}

// moveAlbum records old → new and merges old's favorite and rating into
// new's, unless a track still has old. The placeholder album of untagged
// files (from before they were grouped by folder) moves nowhere: its
// tracks went to many albums.
func (b *Batch) moveAlbum(ctx context.Context, old, new string) error {
	rows, err := b.query(ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE library_id = ?1 AND album_id = ?2)
		OR EXISTS (SELECT 1 FROM albums WHERE library_id = ?1 AND id = ?2 AND name = ?3)`, b.libID, old, source.UnknownAlbum)
	if err != nil {
		return err
	}
	var keep bool
	if rows.Next() {
		err = rows.Scan(&keep)
	}
	if err = errors.Join(err, rows.Close()); err != nil || keep {
		return err
	}
	for _, q := range []string{
		`INSERT INTO album_moves (library_id, old_id, new_id) VALUES (?1, ?2, ?3)
			ON CONFLICT (library_id, old_id) DO UPDATE SET new_id = excluded.new_id`,
		`INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at, hearted_at)
			SELECT library_id, kind, ?3, favorite, rating, changed_at, hearted_at FROM marks WHERE library_id = ?1 AND kind = 'album' AND id = ?2
			ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = max(marks.favorite, excluded.favorite),
				rating = max(marks.rating, excluded.rating), changed_at = max(marks.changed_at, excluded.changed_at),
				hearted_at = max(marks.hearted_at, excluded.hearted_at)`,
		"DELETE FROM marks WHERE library_id = ?1 AND kind = 'album' AND id = ?2",
	} {
		if _, err := b.exec(ctx, q, b.libID, old, new); err != nil {
			return err
		}
	}
	return nil
}

// AlbumMoves maps the ids of albums that were merged into another to the
// album they are now, following a chain of moves to its end. An id that is
// an album again, or a cycle, is left out.
func (s *Store) AlbumMoves(ctx context.Context, libID string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT old_id, new_id FROM album_moves WHERE library_id = ?1
		AND old_id NOT IN (SELECT id FROM albums WHERE library_id = ?1)`, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	next := map[string]string{}
	for rows.Next() {
		var old, nw string
		if err := rows.Scan(&old, &nw); err != nil {
			return nil, err
		}
		next[old] = nw
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(next))
	for old, to := range next {
		seen := map[string]bool{old: true}
		for !seen[to] {
			seen[to] = true
			after, ok := next[to]
			if !ok {
				out[old] = to
				break
			}
			to = after
		}
	}
	return out, nil
}
