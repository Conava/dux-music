package library

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"slices"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Songs of one album added this close after each other came in together, and
// stand in Recently added as the album.
const addedTogether = 24 * 3600

// MaxRecent bounds what Recent answers.
const MaxRecent = 500

// RecentEntry is one thing that was added: an album, or a song.
type RecentEntry struct {
	Album *source.Album
	Track *source.Track
}

// addition is one song coming in. at 0: its source gives no date, only the
// album's place. track "" is a listed album without songs stored.
type addition struct {
	lib, album, track string
	at                int64
	position          int
	listed            bool
	// noted is the song as a playlist had it
	noted *source.Track
}

type recent struct {
	addition
	isAlbum bool
}

// Recent is what was added to the enabled libraries, newest first, at most
// limit entries: songs of one album that came in together are the album, a
// song that came alone is the song. Sources without dates take turns with the
// others, each in its own order.
func (s *Store) Recent(ctx context.Context, limit int) ([]RecentEntry, error) {
	adds, err := s.additions(ctx)
	if err != nil {
		return nil, err
	}
	return s.hydrate(ctx, mixRecent(together(adds), min(max(limit, 0), MaxRecent)))
}

// Recent is the enabled libraries' Recently added.
func (m *Manager) Recent(ctx context.Context, limit int) ([]RecentEntry, error) {
	return m.store.Recent(ctx, limit)
}

// additions lists the songs of dated sources and of saved albums, and the
// songs noted in playlists.
func (s *Store) additions(ctx context.Context) ([]addition, error) {
	const on = " JOIN libraries l ON l.id = x.library_id AND l.enabled = 1 "
	// rows stored by an earlier version may hold a date source.Date refuses
	dated := func(col string) string { return "iif(" + col + " BETWEEN 1 AND unixepoch() + 86400, " + col + ", 0)" }
	// a song without a date of its own has its album's
	rows, err := s.db.QueryContext(ctx, `SELECT x.library_id, x.album_id, x.id,
			coalesce(nullif(`+dated("x.added")+`, 0), `+dated("a.added")+`, 0), coalesce(a.position, 0), coalesce(a.listed, 0)
		FROM tracks x`+on+`LEFT JOIN albums a ON a.library_id = x.library_id AND a.id = x.album_id
		WHERE `+dated("x.added")+` > 0 OR a.listed = 1
		UNION ALL SELECT x.library_id, x.id, '', `+dated("x.added")+`, x.position, 1 FROM albums x`+on+`
		WHERE x.listed = 1 AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.library_id = x.library_id AND t.album_id = x.id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []addition
	for rows.Next() {
		var a addition
		if err := rows.Scan(&a.lib, &a.album, &a.track, &a.at, &a.position, &a.listed); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	notes, err := s.db.QueryContext(ctx, `SELECT x.library_id, x.track_id, x.added, x.track, coalesce(t.album_id, '')
		FROM playlist_added x`+on+`LEFT JOIN tracks t ON t.library_id = x.library_id AND t.id = x.track_id
		WHERE `+dated("x.added")+` > 0`)
	if err != nil {
		return nil, err
	}
	defer notes.Close()
	for notes.Next() {
		var a addition
		var data, album string
		if err := notes.Scan(&a.lib, &a.track, &a.at, &data, &album); err != nil {
			return nil, err
		}
		a.noted = &source.Track{}
		if json.Unmarshal([]byte(data), a.noted) != nil {
			continue
		}
		a.noted.Library = a.lib
		a.album = cmp.Or(album, a.noted.AlbumID)
		out = append(out, a)
	}
	return out, notes.Err()
}

// together groups the additions into entries, each album and song once, at its
// newest.
func together(adds []addition) []recent {
	slices.SortFunc(adds, func(a, b addition) int {
		return cmp.Or(cmp.Compare(a.lib, b.lib), cmp.Compare(a.album, b.album), cmp.Compare(b.at, a.at), cmp.Compare(a.track, b.track))
	})
	var out []recent
	songs := map[[2]string]bool{}
	albumShown := false
	for from, to := 0, 0; from < len(adds); from = to {
		first := adds[from]
		if from == 0 || first.lib != adds[from-1].lib || first.album != adds[from-1].album {
			albumShown = false
		}
		// one cluster: each song at most a day after the one before
		ids := map[string]bool{}
		entry := recent{addition: first}
		for to = from; to < len(adds); to++ {
			a := adds[to]
			if a.lib != first.lib || a.album != first.album || to > from && adds[to-1].at-a.at > addedTogether {
				break
			}
			ids[a.track] = true
			entry.listed = entry.listed || a.listed
			entry.position = cmp.Or(entry.position, a.position)
			if entry.noted == nil {
				entry.noted = a.noted
			}
		}
		if first.album != "" && (len(ids) > 1 || first.track == "") {
			if !albumShown {
				albumShown, entry.isAlbum = true, true
				out = append(out, entry)
			}
			continue
		}
		// a song alone, or songs without an album
		for _, a := range adds[from:to] {
			if key := [2]string{a.lib, a.track}; !songs[key] {
				songs[key] = true
				out = append(out, recent{addition: a})
			}
		}
	}
	return out
}

// mixRecent orders the entries: newest first where there is a date. Those
// without keep their source's order (a lower position is newer) and the sources
// take turns, so none leads for having or lacking dates.
func mixRecent(entries []recent, limit int) []recent {
	place := func(r recent) int { return cmp.Or(r.position, math.MaxInt) }
	slices.SortStableFunc(entries, func(a, b recent) int {
		return cmp.Or(cmp.Compare(a.lib, b.lib), cmp.Compare(b.at, a.at), cmp.Compare(place(a), place(b)))
	})
	var queues [][]recent
	for from, to := 0, 0; from < len(entries); from = to {
		for to = from; to < len(entries) && entries[to].lib == entries[from].lib; to++ {
		}
		queues = append(queues, entries[from:to])
	}
	taken := make([]int, len(queues))
	out := make([]recent, 0, min(limit, len(entries)))
	for len(out) < cap(out) {
		newest := -1
		for i, q := range queues {
			if taken[i] < len(q) && q[taken[i]].at > 0 && (newest < 0 || q[taken[i]].at > queues[newest][taken[newest]].at) {
				newest = i
			}
		}
		pick := -1
		for i, q := range queues {
			if taken[i] < len(q) && (i == newest || q[taken[i]].at <= 0) && (pick < 0 || taken[i] < taken[pick]) {
				pick = i
			}
		}
		out = append(out, queues[pick][taken[pick]])
		taken[pick]++
	}
	return out
}

// hydrate reads the albums and songs of the entries. One the index doesn't
// hold, known only from a playlist, is made from the noted song.
func (s *Store) hydrate(ctx context.Context, entries []recent) ([]RecentEntry, error) {
	albumIDs, trackIDs := map[string][]string{}, map[string][]string{}
	for _, e := range entries {
		if e.isAlbum {
			albumIDs[e.lib] = append(albumIDs[e.lib], e.album)
		} else {
			trackIDs[e.lib] = append(trackIDs[e.lib], e.track)
		}
	}
	albums := map[[2]string]source.Album{}
	for lib, ids := range albumIDs {
		list, err := s.queryAlbums(ctx, lib, "AND al.id IN (SELECT value FROM json_each(?2))", 0, jsonIDs(ids))
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			albums[[2]string{lib, a.ID}] = a
		}
	}
	tracks := map[string]map[string]source.Track{}
	for lib, ids := range trackIDs {
		found, err := s.TracksByID(ctx, lib, ids)
		if err != nil {
			return nil, err
		}
		tracks[lib] = found
	}
	out := make([]RecentEntry, 0, len(entries))
	for _, e := range entries {
		if !e.isAlbum {
			t, ok := tracks[e.lib][e.track]
			if !ok && e.noted != nil {
				t, ok = *e.noted, true
			}
			if ok {
				t.Added, t.AddedSeen = e.at, false
				out = append(out, RecentEntry{Track: &t})
			}
			continue
		}
		a, ok := albums[[2]string{e.lib, e.album}]
		if !ok {
			if e.noted == nil {
				continue
			}
			t := e.noted
			a = source.Album{Library: e.lib, ID: e.album, Name: t.Album, Artist: cmp.Or(t.AlbumArtist, t.Artist),
				ArtistID: t.ArtistID, Artists: t.Artists, Year: t.Year, CoverID: t.AlbumCoverID()}
		}
		// off the album list the index holds only some of its songs
		if !e.listed {
			a.TrackCount, a.Duration = 0, 0
		}
		a.Added = e.at
		out = append(out, RecentEntry{Album: &a})
	}
	return out, nil
}
