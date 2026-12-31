package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Suggestion is one thing that happened to an item the app offered on a shelf:
// it was shown, or its page was opened or it was played or hidden from there.
type Suggestion struct {
	Shelf, Library, Kind, ID string
	// The item's first artist, empty for a playlist.
	ArtistID, Artist                string
	Shown, Opened, Played, Rejected bool
	// Passed: shown while another item of its shelf was opened or played.
	Passed bool
	// Row is the row of the page its shelf stands in, Policy the ranking that
	// ordered it; 0 is the service's own order.
	Row, Policy int
	// Reason is a code for what brought the item, SeedKind and SeedID the item
	// it started from; all "" when nothing says.
	Reason, SeedKind, SeedID string
	// SeedLibrary is set where SeedID is of a library.
	SeedLibrary string
	// Position is where on the shelf it was shown, from 0; -1 for unknown.
	Position int
}

// SuggestedArtist sums up what was done with one artist's suggestions.
type SuggestedArtist struct {
	Library  string `json:"library"`
	ArtistID string `json:"artistId"`
	Artist   string `json:"artist"`
	Shown    int    `json:"shown"`
	Opened   int    `json:"opened"`
	Played   int    `json:"played"`
	Rejected int    `json:"rejected"`
	Passed   int    `json:"passed"`
	// on how many days, which a ranking counts rather than showings
	ShownDays  int `json:"shownDays"`
	OpenedDays int `json:"openedDays"`
	PlayedDays int `json:"playedDays"`
}

const (
	maxSuggestions = 200
	// shownPerDay keeps an item scrolled past again and again from looking ignored.
	shownPerDay = 4
	// Older suggestions are deleted.
	suggestionDays   = 400
	maxSuggestionID  = 512
	maxSuggestedName = 256
	maxPosition      = 10_000
	maxRow           = 1000
	maxPolicy        = 1_000_000
	// autoplayShelf stands for the tracks auto-continue adds.
	autoplayShelf   = "autoplay"
	maxArtistTotals = 5000
)

// suggestionDay numbers the local day back days before now as 20260310.
func suggestionDay(now time.Time, back int) int {
	y, m, d := now.AddDate(0, 0, -back).Date()
	return y*10_000 + int(m)*100 + d
}

// Suggested adds a batch to today's counts.
func (s *Store) Suggested(ctx context.Context, batch []Suggestion) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	if _, on := s.recording(); !on {
		return nil
	}
	return s.suggested(ctx, batch)
}

// TurnedDown counts an autoplay pick the user didn't want as rejected.
func (s *Store) TurnedDown(ctx context.Context, v player.TurnedDown) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	t := v.Track
	if s.beforeClear(v.Told) || t.Library == "" || t.ID == "" {
		return nil
	}
	pick := Suggestion{Shelf: autoplayShelf, Library: t.Library, Kind: source.ItemTrack, ID: t.ID, ArtistID: t.ArtistID, Artist: t.Artist, Rejected: true, Position: -1}
	if len(t.Artists) > 0 {
		pick.ArtistID, pick.Artist = t.Artists[0].ID, t.Artists[0].Name
	}
	if w := v.Why; w != nil {
		pick.Reason, pick.Policy = w.Mode, w.Policy
		if w.Signal != "" {
			pick.Reason += "-" + w.Signal
		}
		if w.Seed.ID != "" {
			pick.SeedKind, pick.SeedID, pick.SeedLibrary = source.ItemTrack, w.Seed.ID, w.Seed.Library
		}
	}
	action := undoable{"pick", t.Library, t.ID}
	if v.Undone {
		if s.wasUnstored(action) {
			return nil
		}
		return s.takeBackRejection(ctx, pick)
	}
	_, on := s.recording()
	s.note(action, on)
	if !on {
		return nil
	}
	return s.suggested(ctx, []Suggestion{pick})
}

// takeBackRejection takes it from today's row, else from yesterday's: Undo can
// follow midnight. It needs s.writing held.
func (s *Store) takeBackRejection(ctx context.Context, v Suggestion) error {
	const row = ` WHERE day = ? AND shelf = ? AND library = ? AND kind = ? AND id = ? AND policy = ? AND reason = ? AND seed_kind = ? AND seed_id = ? AND seed_library = ?`
	now := s.now().In(s.zone())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for ago := range 2 {
		args := []any{suggestionDay(now, ago), v.Shelf, v.Library, v.Kind, v.ID, v.Policy, v.Reason, v.SeedKind, v.SeedID, v.SeedLibrary}
		res, err := tx.ExecContext(ctx, "UPDATE suggestions SET rejected = rejected - 1"+row+" AND rejected > 0", args...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM suggestions"+row+" AND shown + opened + played + rejected + passed = 0", args...); err != nil {
			return err
		}
		break
	}
	return tx.Commit()
}

// Rows of the days before the newest suggestionDays that have any. Days are
// counted rather than measured from today: a wrong clock would delete them all.
const oldSuggestions = `DELETE FROM suggestions WHERE day < (SELECT day FROM (SELECT DISTINCT day FROM suggestions ORDER BY day DESC) LIMIT 1 OFFSET ?)`

// suggested needs s.writing held.
func (s *Store) suggested(ctx context.Context, batch []Suggestion) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now().In(s.zone())
	// A passing told after midnight belongs to the day of the showing.
	showing, err := tx.PrepareContext(ctx, "SELECT 1 FROM suggestions WHERE day = ? AND shelf = ? AND library = ? AND kind = ? AND id = ? AND shown > 0 LIMIT 1")
	if err != nil {
		return err
	}
	defer showing.Close()
	// The day's showings are counted over all reasons, so a row takes another
	// only while the item has room.
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO suggestions (day, shelf, library, kind, id, reason, seed_kind, seed_id, artist_id, artist, shown, opened, played, rejected, position, passed, "row", policy, seed_library)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10,
			?11 AND (SELECT ifnull(sum(shown), 0) FROM suggestions WHERE day = ?1 AND shelf = ?2 AND library = ?3 AND kind = ?4 AND id = ?5) < ?16,
			?12, ?13, ?14, ?15, ?17, ?18, ?19, ?20)
		ON CONFLICT DO UPDATE SET
			shown = shown + excluded.shown, opened = opened + excluded.opened,
			played = played + excluded.played, rejected = rejected + excluded.rejected,
			passed = min(passed + excluded.passed, ?16),
			"row" = iif(excluded.position IS NOT NULL AND (position IS NULL OR excluded.position < position), excluded."row", "row"),
			position = min(ifnull(position, excluded.position), ifnull(excluded.position, position)),
			artist_id = iif(excluded.artist_id = '', artist_id, excluded.artist_id),
			artist = iif(excluded.artist = '', artist, excluded.artist)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	day := suggestionDay(now, 0)
	for _, v := range batch {
		var position any
		if v.Shown && v.Position >= 0 {
			position = v.Position
		}
		on := day
		if v.Passed && !v.Shown {
			var shownOn int
			err := showing.QueryRowContext(ctx, day, v.Shelf, v.Library, v.Kind, v.ID).Scan(&shownOn)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				on = suggestionDay(now, 1)
			case err != nil:
				return err
			}
		}
		if _, err := stmt.ExecContext(ctx, on, v.Shelf, v.Library, v.Kind, v.ID, v.Reason, v.SeedKind, v.SeedID, v.ArtistID, v.Artist,
			v.Shown, v.Opened, v.Played, v.Rejected, position, shownPerDay, v.Passed, v.Row, v.Policy, v.SeedLibrary); err != nil {
			return err
		}
	}
	// Once a day: it reads the whole table.
	if s.prunedOn != day {
		if _, err := tx.ExecContext(ctx, oldSuggestions, suggestionDays-1); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.prunedOn = day
	return nil
}

// An artist counts once per shelf and day however many of their items were
// there, so the inner query takes the largest of each, and none was passed over
// where something of theirs was taken. The + keeps its grouping
// from reading the whole artist index instead of the days asked for by the
// primary key.
const artistTotalsQuery = `SELECT library, artist_id, max(artist), sum(shown), sum(opened), sum(played), sum(rejected), sum(passed),
		count(DISTINCT iif(shown > 0, day, NULL)), count(DISTINCT iif(opened > 0, day, NULL)), count(DISTINCT iif(played > 0, day, NULL))
	FROM (SELECT library, artist_id, iif(artist_id = '', artist, '') AS name, max(artist) AS artist, shelf, day,
			max(shown) AS shown, max(opened) AS opened, max(played) AS played, max(rejected) AS rejected,
			iif(max(opened) > 0 OR max(played) > 0, 0, max(passed)) AS passed
		FROM suggestions WHERE day BETWEEN ? AND ? AND (artist_id != '' OR artist != '')
		GROUP BY +library, +artist_id, name, shelf, day)
	GROUP BY library, artist_id, name
	ORDER BY sum(shown) DESC, library, artist_id, max(artist) LIMIT ?`

// SuggestedArtists sums the suggestions of the last days days, today included,
// per artist, the most shown first. An artist without an id goes by name.
func (s *Store) SuggestedArtists(ctx context.Context, days int) ([]SuggestedArtist, error) {
	now := s.now().In(s.zone())
	rows, err := s.db.QueryContext(ctx, artistTotalsQuery, suggestionDay(now, days-1), suggestionDay(now, 0), maxArtistTotals)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SuggestedArtist{}
	for rows.Next() {
		var a SuggestedArtist
		if err := rows.Scan(&a.Library, &a.ArtistID, &a.Artist, &a.Shown, &a.Opened, &a.Played, &a.Rejected, &a.Passed, &a.ShownDays, &a.OpenedDays, &a.PlayedDays); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// suggestionsParam reads the items of a batch and leaves out what isn't one.
func suggestionsParam(p map[string]any) ([]Suggestion, error) {
	items, ok := p["items"].([]any)
	if !ok {
		return nil, errors.New("items is not a list")
	}
	if len(items) > maxSuggestions {
		return nil, fmt.Errorf("more than %d items", maxSuggestions)
	}
	var out []Suggestion
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		flag := func(key string) bool { b, _ := m[key].(bool); return b }
		// id is "" for anything that can't be one
		id := func(key string) string {
			v, _ := m[key].(string)
			if len(v) > maxSuggestionID || strings.ContainsFunc(v, unicode.IsControl) {
				return ""
			}
			return v
		}
		name, _ := m["artist"].(string)
		v := Suggestion{
			Shelf: id("shelf"), Library: id("library"), Kind: id("kind"), ID: id("id"), ArtistID: id("artistId"), Artist: cut(source.Clean(name), maxSuggestedName),
			Shown: flag("shown"), Opened: flag("opened"), Played: flag("played"), Rejected: flag("rejected"), Passed: flag("passed"), Position: -1,
		}
		// number is 0 for anything out of range
		number := func(key string, limit int) int {
			if n, ok := m[key].(float64); ok && n >= 0 && n <= float64(limit) {
				return int(n)
			}
			return 0
		}
		v.Row, v.Policy = number("row", maxRow), number("policy", maxPolicy)
		if n, ok := m["position"].(float64); ok && v.Shown && n >= 0 && n <= maxPosition {
			v.Position = int(n)
		}
		kinds := []string{source.ItemTrack, source.ItemAlbum, source.ItemArtist, "playlist"}
		if reason := id("reason"); ipc.IsShelfID(reason) {
			v.Reason = reason
			if kind, seed := id("seedKind"), id("seedId"); seed != "" && slices.Contains(kinds, kind) {
				v.SeedKind, v.SeedID, v.SeedLibrary = kind, seed, id("seedLibrary")
			}
		}
		if !ipc.IsShelfID(v.Shelf) || v.Library == "" || v.ID == "" || !slices.Contains(kinds, v.Kind) || !v.Shown && !v.Opened && !v.Played && !v.Rejected && !v.Passed {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

// cut keeps the first n characters.
func cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
