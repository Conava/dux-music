package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// artistsCol is the JSON list of an item's artists in order.
func artistsCol(kind, table string) string {
	return `(SELECT json_group_array(json_object('id', id, 'name', name)) FROM (SELECT ia.artist_id AS id, ar.name AS name
		FROM item_artists ia JOIN artists ar ON ar.library_id = ia.library_id AND ar.id = ia.artist_id
		WHERE ia.library_id = ` + table + `.library_id AND ia.kind = '` + kind + `' AND ia.item_id = ` + table + `.id ORDER BY ia.pos))`
}

// artistRefs reads artistsCol; a row from before artists were indexed gets
// its display name.
func artistRefs(data []byte, name, id string) []source.ArtistRef {
	var refs []source.ArtistRef
	if json.Unmarshal(data, &refs) == nil && len(refs) > 0 {
		return refs
	}
	return source.SingleArtist(name, id)
}

var trackCols = `t.library_id, t.id, t.path, t.title, t.artist, t.artist_id, t.album, t.album_id, t.album_artist,
	t.track_no, t.disc_no, t.year, t.genre, t.duration, a.cover, a.cover_id, t.cover, t.missing, ` + markCols(source.ItemTrack, "t") + `, ` +
	artistsCol(source.ItemTrack, "t") + `, t.composer, t.format, t.bitrate, t.added, t.first_seen, t.cover_id,
	t.play_count, t.last_played, t.rg_track_gain, t.rg_album_gain, t.video, t.disc_title,
	coalesce(nullif(a.original_year, 0), t.original_year)`

const tracksFrom = ` FROM tracks t
	LEFT JOIN albums a ON a.library_id = t.library_id AND a.id = t.album_id
	`

func (s *Store) scanTrack(rows interface{ Scan(...any) error }) (IndexedTrack, error) {
	var t IndexedTrack
	var cover, albumPicture sql.NullString
	var picture string
	var missing bool
	var artists []byte
	var coverID string
	var seen int64
	err := rows.Scan(&t.Library, &t.ID, &t.Path, &t.Title, &t.Artist, &t.ArtistID, &t.Album, &t.AlbumID,
		&t.AlbumArtist, &t.TrackNo, &t.DiscNo, &t.Year, &t.Genre, &t.Duration, &cover, &albumPicture, &picture, &missing, &t.Favorite, &t.Rating, &artists,
		&t.Composer, &t.Format, &t.Bitrate, &t.Added, &seen, &coverID, &t.PlayCount, &t.LastPlayed, &t.RGTrack, &t.RGAlbum, &t.Video, &t.DiscTitle, &t.OriginalYear)
	mainID := ""
	if t.Artist == t.AlbumArtist {
		mainID = t.ArtistID
	}
	t.Artists = artistRefs(artists, t.Artist, mainID)
	t.CoverID = coverID
	if t.Added == 0 && seen > 0 {
		t.Added, t.AddedSeen = seen, true
	}
	// A file's own picture goes before the album's cover, under the album's id when they are equal.
	if cover.String != "" && (picture == "" || coverID == albumPicture.String) {
		t.CoverID = t.AlbumID
	}
	// A local file carries its gain; a server's is lost when it transcodes.
	if t.Path == "" && (t.RGTrack != nil || t.RGAlbum != nil) {
		t.ReplayGain = &source.ReplayGain{Track: t.RGTrack, Album: t.RGAlbum}
	}
	switch {
	case missing:
		t.Unavailable, t.UnavailableCode = TrackMissing.Message, TrackMissing.Code
	case !s.canPlay(t.Path):
		t.Unavailable, t.UnavailableCode = NeedsMPV.Message, NeedsMPV.Code
	}
	return t, err
}

func (s *Store) queryTracks(ctx context.Context, where string, args ...any) ([]source.Track, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+trackCols+tracksFrom+"WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Track{}
	for rows.Next() {
		t, err := s.scanTrack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t.Track)
	}
	return out, rows.Err()
}

type addedDate struct {
	at   int64
	seen bool
}

// addedDates is Added and AddedSeen of the indexed tracks among ids.
func (s *Store) addedDates(ctx context.Context, libID string, ids []string) (map[string]addedDate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, coalesce(nullif(added, 0), first_seen), added = 0 AND first_seen > 0 FROM tracks
		WHERE library_id = ? AND id IN (SELECT value FROM json_each(?))`, libID, jsonIDs(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]addedDate{}
	for rows.Next() {
		var id string
		var d addedDate
		if err := rows.Scan(&id, &d.at, &d.seen); err != nil {
			return nil, err
		}
		out[id] = d
	}
	return out, rows.Err()
}

// TracksByID returns the indexed tracks among ids, by id, in one query.
func (s *Store) TracksByID(ctx context.Context, libID string, ids []string) (map[string]source.Track, error) {
	list, err := s.queryTracks(ctx, "t.library_id = ?1 AND t.id IN (SELECT value FROM json_each(?2))", libID, jsonIDs(ids))
	if err != nil {
		return nil, err
	}
	out := make(map[string]source.Track, len(list))
	for _, t := range list {
		out[t.ID] = t
	}
	return out, nil
}

// Items returns the named rows as the library's lists show them; one that isn't
// in them, such as an album off the album list, is left out.
func (s *Store) Items(ctx context.Context, libID string, ids source.Items) (out source.SearchResult, err error) {
	if out.Artists, err = s.queryArtists(ctx, libID, "AND ar.id IN (SELECT value FROM json_each(?))", jsonIDs(ids.Artists)); err != nil {
		return out, err
	}
	if out.Albums, err = s.queryAlbums(ctx, libID, "AND al.listed = 1 AND al.id IN (SELECT value FROM json_each(?))", 0, jsonIDs(ids.Albums)); err != nil {
		return out, err
	}
	out.Tracks, err = s.queryTracks(ctx, "t.library_id = ? AND t.id IN (SELECT value FROM json_each(?))", libID, jsonIDs(ids.Tracks))
	return out, err
}

// Track returns one indexed track with its file path.
func (s *Store) Track(ctx context.Context, libID, id string) (IndexedTrack, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+trackCols+tracksFrom+"WHERE t.library_id = ? AND t.id = ?", libID, id)
	t, err := s.scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return IndexedTrack{}, fmt.Errorf("track %s: %w", id, source.ErrNotFound)
	}
	return t, err
}

// Saved says whether a track is stored for the library or marked a favorite.
func (s *Store) Saved(ctx context.Context, libID, id string) bool {
	var saved bool
	_ = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE library_id = ?1 AND id = ?2)
		OR EXISTS (SELECT 1 FROM marks WHERE library_id = ?1 AND kind = 'track' AND id = ?2 AND favorite = 1)`, libID, id).Scan(&saved)
	return saved
}

// Songs are a library's tracks that are there, each with only its title and
// artists. A join rather than artistsCol: it is read whole, and building JSON
// per track costs time.
func (s *Store) Songs(ctx context.Context, libID string) ([]source.Track, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.title, t.artist, t.artist_id, ar.id, ar.name FROM tracks t
		LEFT JOIN item_artists ia ON ia.library_id = t.library_id AND ia.kind = 'track' AND ia.item_id = t.id
		LEFT JOIN artists ar ON ar.library_id = ia.library_id AND ar.id = ia.artist_id
		WHERE t.library_id = ? AND t.missing = 0 ORDER BY t.id, ia.pos`, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []source.Track
	for rows.Next() {
		t := source.Track{Library: libID}
		var id, name sql.NullString
		if err := rows.Scan(&t.ID, &t.Title, &t.Artist, &t.ArtistID, &id, &name); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != t.ID {
			out = append(out, t)
		}
		if id.Valid {
			last := &out[len(out)-1]
			last.Artists = append(last.Artists, source.ArtistRef{ID: id.String, Name: name.String})
		}
	}
	for i := range out {
		if t := &out[i]; len(t.Artists) == 0 {
			t.Artists = source.SingleArtist(t.Artist, t.ArtistID)
		}
	}
	return out, rows.Err()
}

func (s *Store) Artists(ctx context.Context, libID string) ([]source.Artist, error) {
	return s.queryArtists(ctx, libID, "")
}

// albumCount counts the albums an artist is an album artist of.
const albumCount = `(SELECT count(*) FROM item_artists ia WHERE ia.library_id = ar.library_id AND ia.kind = 'album'
	AND ia.artist_id = ar.id)`

var artistCols = "ar.id, ar.name, ar.cover_id, " + albumCount + ", " + markCols(source.ItemArtist, "ar")

func (s *Store) queryArtists(ctx context.Context, libID, having string, args ...any) ([]source.Artist, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+artistCols+` FROM artists ar
		WHERE ar.library_id = ? `+having+` ORDER BY ar.name COLLATE NOCASE`, append([]any{libID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Artist{}
	for rows.Next() {
		a := source.Artist{Library: libID}
		if err := rows.Scan(&a.ID, &a.Name, &a.CoverID, &a.AlbumCount, &a.Favorite, &a.Rating); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

var albumCols = `al.id, al.name, al.artist, al.artist_id, al.year, al.cover, al.cover_id, al.play_count, al.last_played, al.added,
	(SELECT count(*) FROM tracks t WHERE t.library_id = al.library_id AND t.album_id = al.id),
	(SELECT coalesce(sum(duration), 0) FROM tracks t WHERE t.library_id = al.library_id AND t.album_id = al.id),
	coalesce((SELECT t.genre FROM tracks t WHERE t.library_id = al.library_id AND t.album_id = al.id AND t.genre != ''
		GROUP BY t.genre ORDER BY count(*) DESC, t.genre LIMIT 1), ''), ` +
	markCols(source.ItemAlbum, "al") + `, ` + artistsCol(source.ItemAlbum, "al") + `, al.release_type, al.original_year, al.position`

func (s *Store) queryAlbums(ctx context.Context, libID, where string, limit int, args ...any) ([]source.Album, error) {
	if limit <= 0 {
		limit = -1
	}
	args = append(append([]any{libID}, args...), limit)
	rows, err := s.db.QueryContext(ctx, "SELECT "+albumCols+" FROM albums al WHERE al.library_id = ? "+where+
		" ORDER BY al.artist COLLATE NOCASE, coalesce(nullif(al.original_year, 0), al.year), al.name COLLATE NOCASE LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []source.Album{}
	for rows.Next() {
		a := source.Album{Library: libID}
		var cover string
		var artists []byte
		if err := rows.Scan(&a.ID, &a.Name, &a.Artist, &a.ArtistID, &a.Year, &cover, &a.CoverID, &a.PlayCount, &a.LastPlayed, &a.Added, &a.TrackCount, &a.Duration, &a.Genre, &a.Favorite, &a.Rating, &artists, &a.ReleaseType, &a.OriginalYear, &a.AddedPosition); err != nil {
			return nil, err
		}
		a.Artists = artistRefs(artists, a.Artist, a.ArtistID)
		if cover != "" {
			a.CoverID = a.ID
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Albums is a library's album list, or with artistID every album of that
// artist, listed or not.
func (s *Store) Albums(ctx context.Context, libID, artistID string) ([]source.Album, error) {
	if artistID == "" {
		return s.queryAlbums(ctx, libID, "AND al.listed = 1", 0)
	}
	// Albums the artist only appears on (a featured track) count too.
	return s.queryAlbums(ctx, libID, `AND (al.artist_id = ?2 OR al.id IN (SELECT item_id FROM item_artists
		WHERE library_id = ?1 AND kind = 'album' AND artist_id = ?2) OR al.id IN (SELECT t.album_id FROM item_artists ia
		JOIN tracks t ON t.library_id = ia.library_id AND t.id = ia.item_id
		WHERE ia.library_id = ?1 AND ia.kind = 'track' AND ia.artist_id = ?2))`, 0, artistID)
}

// Album returns an album with its tracks; the id of an album that was
// merged into another (see AlbumMoves) returns that one. Tracks with the
// same disc and number keep their file names' order.
func (s *Store) Album(ctx context.Context, libID, id string) (source.Album, error) {
	albums, err := s.queryAlbums(ctx, libID, "AND al.id = ?", 0, id)
	if err != nil {
		return source.Album{}, err
	}
	if len(albums) == 0 {
		moves, err := s.AlbumMoves(ctx, libID)
		if err != nil {
			return source.Album{}, err
		}
		if to, ok := moves[id]; ok {
			albums, err = s.queryAlbums(ctx, libID, "AND al.id = ?", 0, to)
			if err != nil {
				return source.Album{}, err
			}
		}
	}
	if len(albums) == 0 {
		return source.Album{}, fmt.Errorf("album %s: %w", id, source.ErrNotFound)
	}
	a := albums[0]
	a.Tracks, err = s.queryTracks(ctx, "t.library_id = ? AND t.album_id = ? ORDER BY t.disc_no, t.track_no, t.path COLLATE natural_order, t.title",
		libID, a.ID)
	return a, err
}

// ItemName is the stored name of an album or artist, whether or not its
// library is on; "" when the index doesn't have it.
func (s *Store) ItemName(ctx context.Context, libID, kind, id string) string {
	table := "artists"
	if kind == source.ItemAlbum {
		table = "albums"
	}
	var name string
	_ = s.db.QueryRowContext(ctx, "SELECT name FROM "+table+" WHERE library_id = ? AND id = ?", libID, id).Scan(&name)
	return name
}

// ArtistCover is the cover id stored for an artist, "" when there is none.
func (s *Store) ArtistCover(ctx context.Context, libID, id string) string {
	var cover string
	_ = s.db.QueryRowContext(ctx, "SELECT cover_id FROM artists WHERE library_id = ? AND id = ?", libID, id).Scan(&cover)
	return cover
}

// Cover returns the stored cover file of an album or of a track's picture, if any.
func (s *Store) Cover(ctx context.Context, libID, id string) (string, error) {
	var cover string
	q := "SELECT cover FROM albums WHERE library_id = ? AND id = ?"
	if strings.HasPrefix(id, source.PictureID) {
		q = "SELECT cover FROM tracks WHERE library_id = ? AND cover_id = ? AND cover <> '' LIMIT 1"
	}
	err := s.db.QueryRowContext(ctx, q, libID, id).Scan(&cover)
	if errors.Is(err, sql.ErrNoRows) && strings.HasPrefix(id, source.PictureID) {
		// No track holds that picture any more: the one that did shows its own now, else its album's.
		err = s.db.QueryRowContext(ctx, `SELECT coalesce(nullif(t.cover, ''), a.cover, '') FROM old_pictures o
			LEFT JOIN tracks t ON t.library_id = o.library_id AND t.id = o.track_id
			LEFT JOIN albums a ON a.library_id = o.library_id AND a.id = coalesce(t.album_id, o.album_id)
			WHERE o.library_id = ? AND o.id = ?`, libID, id).Scan(&cover)
	}
	if errors.Is(err, sql.ErrNoRows) || err == nil && cover == "" {
		return "", fmt.Errorf("cover %s: %w", id, source.ErrNotFound)
	}
	return cover, err
}

// LocalCovers are the cover ids the local tracks among ids show now.
func (s *Store) LocalCovers(ctx context.Context, libID string, ids []string) (map[string]string, error) {
	list, err := s.queryTracks(ctx, "t.library_id = ?1 AND t.path <> '' AND t.id IN (SELECT value FROM json_each(?2))", libID, jsonIDs(ids))
	out := make(map[string]string, len(list))
	for _, t := range list {
		out[t.ID] = t.CoverID
	}
	return out, err
}

// RandomTracks returns up to limit tracks in random order.
func (s *Store) RandomTracks(ctx context.Context, libID string, limit int) ([]source.Track, error) {
	return s.queryTracks(ctx, "t.library_id = ? AND t.missing = 0 ORDER BY random() LIMIT ?", libID, limit)
}

func (s *Store) TrackCount(ctx context.Context, libID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM tracks WHERE library_id = ? AND missing = 0", libID).Scan(&n)
	return n, err
}

// PendingMeasure lists tracks waiting for measuring: those without a
// ReplayGain tag and, with silence, those without their silence.
func (s *Store) PendingMeasure(ctx context.Context, libID string, silence bool, limit int) ([]IndexedTrack, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, path FROM tracks WHERE library_id = ? AND missing = 0
		AND ((rg_track_gain IS NULL AND loudness_state = '') OR (? AND silence_start IS NULL)) LIMIT ?`, libID, silence, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IndexedTrack
	for rows.Next() {
		var t IndexedTrack
		if err := rows.Scan(&t.ID, &t.Path); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetMeasured stores a measurement; nil is a failed one, which plays the
// track uncorrected and untrimmed instead of measuring it again.
func (s *Store) SetMeasured(ctx context.Context, libID, id string, r *loudness.Result) error {
	if r == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE tracks SET silence_start = 0, silence_end = 0,
			loudness_state = CASE loudness_state WHEN '' THEN 'failed' ELSE loudness_state END
			WHERE library_id = ? AND id = ?`, libID, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE tracks SET loudness_gain = ?, loudness_state = 'measured',
		silence_start = ?, silence_end = ? WHERE library_id = ? AND id = ?`, r.Gain, r.Silence.Start, r.Silence.End, libID, id)
	return err
}

// Silence is a track's measured silence; zero when not measured.
func (s *Store) Silence(ctx context.Context, libID, id string) loudness.Silence {
	var start, end sql.NullFloat64
	_ = s.db.QueryRowContext(ctx, "SELECT silence_start, silence_end FROM tracks WHERE library_id = ? AND id = ?",
		libID, id).Scan(&start, &end)
	return loudness.Silence{Start: start.Float64, End: end.Float64}
}

// LoudnessGain is the measured gain of a track without ReplayGain tags.
func (s *Store) LoudnessGain(ctx context.Context, libID, id string) (float64, bool) {
	var gain sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT loudness_gain FROM tracks WHERE library_id = ? AND id = ?
		AND rg_track_gain IS NULL AND loudness_state = 'measured'`, libID, id).Scan(&gain)
	return gain.Float64, err == nil && gain.Valid
}

// SetMark changes the favorite flag or the rating of an item; nil leaves a
// value as it is.
func (s *Store) SetMark(ctx context.Context, libID, kind, id string, favorite *bool, rating *int) error {
	if !source.ValidItemKind(kind) {
		return fmt.Errorf("%q is not track, album or artist", kind)
	}
	if rating != nil && (*rating < 0 || *rating > 5) {
		return errors.New("rating must be 0 to 5")
	}
	if favorite != nil && !*favorite {
		if _, err := s.db.ExecContext(ctx, noteHeartOff, libID, kind, id); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO marks (library_id, kind, id, favorite, rating, changed_at, hearted_at)
		VALUES (?1, ?2, ?3, coalesce(?4, 0), coalesce(?5, 0), unixepoch(), iif(?4, unixepoch(), 0))
		ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = coalesce(?4, favorite),
			hearted_at = CASE WHEN ?4 IS NULL THEN hearted_at WHEN NOT ?4 THEN 0 WHEN favorite THEN hearted_at ELSE unixepoch() END,
			position = CASE WHEN NOT ?4 THEN 0 ELSE position END,
			rating = coalesce(?5, rating), changed_at = unixepoch()`, libID, kind, id, favorite, rating)
	return err
}

func (s *Store) Favorites(ctx context.Context, libID string) (source.SearchResult, error) {
	var res source.SearchResult
	var err error
	fav := func(kind, table string) string {
		return "EXISTS (SELECT 1 FROM marks m WHERE m.library_id = " + table + ".library_id AND m.kind = '" + kind +
			"' AND m.id = " + table + ".id AND m.favorite = 1)"
	}
	if res.Tracks, err = s.queryTracks(ctx, "t.library_id = ? AND "+fav(source.ItemTrack, "t")+" ORDER BY t.title COLLATE NOCASE", libID); err != nil {
		return res, err
	}
	if err = s.dateFavorites(ctx, libID, res.Tracks); err != nil {
		return res, err
	}
	if res.Albums, err = s.queryAlbums(ctx, libID, "AND "+fav(source.ItemAlbum, "al"), 0); err != nil {
		return res, err
	}
	res.Artists, err = s.queryArtists(ctx, libID, "AND "+fav(source.ItemArtist, "ar"))
	return res, err
}

// artistTracks is the WHERE for the tracks of an artist (?1 library, ?2
// artist): as album artist or as one of the track's artists.
const artistTracks = `t.library_id = ?1 AND (t.artist_id = ?2 OR t.id IN (SELECT item_id FROM item_artists
	WHERE library_id = ?1 AND kind = 'track' AND artist_id = ?2))`

// ArtistInfo is an artist's name, marks and counts.
func (s *Store) ArtistInfo(ctx context.Context, libID, id string) (source.ArtistInfo, error) {
	artists, err := s.queryArtists(ctx, libID, "AND ar.id = ?", id)
	if err != nil {
		return source.ArtistInfo{}, err
	}
	if len(artists) == 0 {
		return source.ArtistInfo{}, fmt.Errorf("artist %s: %w", id, source.ErrNotFound)
	}
	info := source.ArtistInfo{Artist: artists[0], Similar: []source.Artist{}}
	err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM tracks t WHERE "+artistTracks, libID, id).Scan(&info.TrackCount)
	return info, err
}

// ArtistPaths lists files of an artist's tracks, album by album.
func (s *Store) ArtistPaths(ctx context.Context, libID, id string, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT t.path FROM tracks t WHERE "+artistTracks+
		" AND t.missing = 0 ORDER BY t.album_id, t.disc_no, t.track_no, t.path COLLATE natural_order LIMIT ?3", libID, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
