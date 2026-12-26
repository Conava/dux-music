package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Conava/dux-music/core/internal/source"
)

// Local albums are identified by artist and title. Editions that share both
// get the plain id, editionMark and a hash of what sets them apart.
const editionMark = "~"

// plainAlbum is an album id without its edition.
func plainAlbum(id string) string {
	plain, _, _ := strings.Cut(id, editionMark)
	return plain
}

// EditionCover is an edition that needs its own cover, and one of its files.
type EditionCover struct{ ID, Path string }

// EditionCovers lists the editions Finish wrote.
func (b *Batch) EditionCovers() []EditionCover { return b.covers }

// SetAlbumCover sets the cover of a local album.
func (s *Store) SetAlbumCover(ctx context.Context, libID, albumID, cover string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE albums SET cover = ? WHERE library_id = ? AND id = ?", cover, libID, albumID)
	return err
}

type editionTrack struct {
	id, path, title, release, albumID, album, artist, artistID string
	disc, number                                               int
	before                                                     sql.NullString
}

// finishAlbums runs once every folder is grouped: it keeps editions apart,
// moves what pointed at an id no track has any more, and ends the pending
// regroup, all in one transaction.
func (b *Batch) finishAlbums(ctx context.Context) error {
	return b.atomically(ctx, func() error {
		err := b.each(ctx, func(rows *sql.Rows) error {
			var now, before string
			err := rows.Scan(&now, &before)
			b.albums.add(now, before)
			return err
		}, "SELECT album_id, regroup_from FROM tracks WHERE library_id = ? AND regroup_from IS NOT NULL AND path <> ''", b.libID)
		if err != nil {
			return err
		}
		plain := map[string]bool{}
		for id := range b.albums {
			plain[plainAlbum(id)] = true
		}
		delete(plain, "")
		for _, id := range slices.Sorted(maps.Keys(plain)) {
			if err := b.splitEditions(ctx, id); err != nil {
				return err
			}
		}
		// Tracks with an album artist tag only move between editions: a
		// retagged one leaves its old album's favorite where it is.
		went := map[string]map[string]int{}
		err = b.each(ctx, func(rows *sql.Rows) error {
			var from, to string
			var tagged bool
			if err := rows.Scan(&from, &to, &tagged); err != nil {
				return err
			}
			if !tagged || plainAlbum(from) == plainAlbum(to) {
				if went[from] == nil {
					went[from] = map[string]int{}
				}
				went[from][to]++
			}
			return nil
		}, `SELECT regroup_from, album_id, album_artist_tagged FROM tracks
			WHERE library_id = ? AND regroup_from <> '' AND regroup_from <> album_id AND path <> ''`, b.libID)
		if err != nil {
			return err
		}
		for _, old := range slices.Sorted(maps.Keys(went)) {
			if err := b.moveAlbum(ctx, old, mostOf(went[old])); err != nil {
				return err
			}
		}
		for _, q := range []string{
			"UPDATE tracks SET regroup_from = NULL WHERE library_id = ? AND regroup_from IS NOT NULL",
			// An album that is real again: a move away from it is over.
			"DELETE FROM album_moves WHERE library_id = ?1 AND old_id IN (SELECT album_id FROM tracks WHERE library_id = ?1)",
		} {
			if _, err := b.exec(ctx, q, b.libID); err != nil {
				return err
			}
		}
		return nil
	})
}

// splitEditions gives the local tracks of one artist and title the ids of
// their editions, or the plain id when there is only one.
func (b *Batch) splitEditions(ctx context.Context, plain string) error {
	var tracks []editionTrack
	err := b.each(ctx, func(rows *sql.Rows) error {
		var t editionTrack
		err := rows.Scan(&t.id, &t.path, &t.title, &t.release, &t.albumID, &t.album, &t.artist, &t.artistID,
			&t.disc, &t.number, &t.before)
		tracks = append(tracks, t)
		return err
	}, `SELECT id, path, title, mb_release, album_id, album, album_artist, artist_id, disc_no, track_no, regroup_from
		FROM tracks WHERE library_id = ?1 AND path <> '' AND (album_id = ?2 OR album_id > ?3 AND album_id < ?4)
		ORDER BY path`, b.libID, plain, plain+editionMark, plain+"\x7f")
	if err != nil {
		return err
	}
	ids := editions(plain, tracks)
	if !slices.ContainsFunc(ids, func(id string) bool { return id != plain }) &&
		!slices.ContainsFunc(tracks, func(t editionTrack) bool { return t.albumID != plain }) {
		return nil
	}
	members := map[string][]editionTrack{}
	for i, t := range tracks {
		members[ids[i]] = append(members[ids[i]], t)
	}
	split := len(members) > 1
	if split {
		cover, err := b.albumCover(ctx, plain)
		if err != nil {
			return err
		}
		if cover != "" {
			b.replaced = append(b.replaced, cover)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(members)) {
		group := members[id]
		from := map[string]bool{}
		changed := false
		for _, t := range group {
			from[t.albumID] = true
			if t.before.String != "" {
				from[t.before.String] = true
			}
			changed = changed || t.before.Valid || t.albumID != id
		}
		if !split && !changed {
			continue
		}
		refs, err := b.albumArtists(ctx, append([]string{id, plain}, slices.Sorted(maps.Keys(from))...))
		if err != nil {
			return err
		}
		if len(refs) == 0 {
			refs = []source.ArtistRef{{ID: group[0].artistID, Name: group[0].artist}}
		}
		for _, t := range group {
			b.albums.add(t.albumID, id)
			b.artists.add(t.artistID, refs[0].ID)
			if t.albumID == id {
				continue
			}
			if _, err := b.exec(ctx, "UPDATE tracks SET album_id = ?, regroup_from = coalesce(regroup_from, album_id) WHERE library_id = ? AND id = ?",
				id, b.libID, t.id); err != nil {
				return err
			}
		}
		g := AlbumGroup{ID: id, Name: group[0].album, Artist: group[0].artist, Artists: refs}
		if err := b.putGroupAlbum(ctx, g, slices.Sorted(maps.Keys(from)), nil); err != nil {
			return err
		}
		if split {
			b.covers = append(b.covers, EditionCover{ID: id, Path: group[0].path})
		}
	}
	return nil
}

// albumArtists are the artists of the first of the albums that has any.
func (b *Batch) albumArtists(ctx context.Context, ids []string) ([]source.ArtistRef, error) {
	for _, id := range ids {
		var refs []source.ArtistRef
		err := b.each(ctx, func(rows *sql.Rows) error {
			var r source.ArtistRef
			err := rows.Scan(&r.ID, &r.Name)
			refs = append(refs, r)
			return err
		}, `SELECT a.id, a.name FROM item_artists ia JOIN artists a ON a.library_id = ia.library_id AND a.id = ia.artist_id
			WHERE ia.library_id = ? AND ia.kind = ? AND ia.item_id = ? ORDER BY ia.pos`, b.libID, source.ItemAlbum, id)
		if err != nil || len(refs) > 0 {
			return refs, err
		}
	}
	return nil, nil
}

// editions is the album id of each track. Tracks of one MusicBrainz release
// are one edition. The others go by folder, the discs of one album counting
// as one: folders are one edition unless they hold the same track numbers.
func editions(plain string, tracks []editionTrack) []string {
	type part struct {
		key, unit string
		tracks    []int
		numbers   map[string]bool
	}
	var releases, folders []*part
	byKey := map[string]*part{}
	for i, t := range tracks {
		unit := discUnit(filepath.Dir(t.path))
		key, list := "release\x00"+strings.ToLower(t.release), &releases
		if t.release == "" {
			key, list = "folder\x00"+unit, &folders
		}
		p := byKey[key]
		if p == nil {
			p = &part{key: key, unit: unit, numbers: map[string]bool{}}
			byKey[key] = p
			*list = append(*list, p)
		}
		p.tracks = append(p.tracks, i)
		number := strconv.Itoa(t.number)
		if t.number == 0 {
			number = strings.ToLower(t.title)
		}
		p.numbers[strconv.Itoa(max(t.disc, 1))+"\x00"+number] = true
	}
	byName := func(a, b *part) int { return strings.Compare(a.key, b.key) }
	slices.SortFunc(releases, byName)
	slices.SortFunc(folders, byName)
	out := releases
	for _, f := range folders {
		fits := func(p *part) bool { return !collide(p.numbers, f.numbers) }
		at := slices.IndexFunc(out, func(p *part) bool { return p.unit == f.unit && fits(p) })
		if at < 0 {
			at = slices.IndexFunc(out, fits)
		}
		if at < 0 {
			out = append(out, f)
			continue
		}
		out[at].tracks = append(out[at].tracks, f.tracks...)
		maps.Copy(out[at].numbers, f.numbers)
	}
	ids := make([]string, len(tracks))
	for _, p := range out {
		id := plain
		if len(out) > 1 {
			sum := sha256.Sum256([]byte(p.key))
			id += editionMark + hex.EncodeToString(sum[:8])
		}
		for _, i := range p.tracks {
			ids[i] = id
		}
	}
	return ids
}

// collide says two folders hold the same album twice. One shared number is a
// stray copy, not a second edition.
func collide(a, b map[string]bool) bool {
	shared := 0
	for n := range a {
		if b[n] {
			shared++
		}
	}
	return shared > 1 || shared == 1 && len(a) == 1 && len(b) == 1
}

var discFolder = regexp.MustCompile(`(?i)^(.*?)(?:^|[ _.\-\[(]+)(?:cd|disc|disk)[ _.\-]*\d{1,2}(?:$|[ _.\-\])])`)

// discUnit is the folder an album's files count as: a disc folder (CD1,
// "Name (Disc 2)") stands for the album it is a disc of.
func discUnit(dir string) string {
	m := discFolder.FindStringSubmatch(filepath.Base(dir))
	if m == nil {
		return dir
	}
	return filepath.Join(filepath.Dir(dir), strings.ToLower(strings.TrimRight(m[1], " _.-[(")))
}
