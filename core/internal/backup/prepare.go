package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/pendingmarks"
	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
)

// maxScrobbles is what the scrobble queue holds.
const maxScrobbles = 1000

// builder builds the files of a restore next to their targets. The current
// files are only read.
type builder struct {
	ctx      context.Context
	d        Dirs
	in, work string
	modes    map[string]string
	ops      []operation
	// forget are libraries whose stored login belongs to another server than
	// the one the backup names.
	forget []string
}

// prepare makes the copy for Undo and every new file, and lists what finishes
// the restore.
func prepare(ctx context.Context, d Dirs, req request, secrets Secrets, version string) (commit, error) {
	c := commit{Undo: req.Undo}
	for _, p := range Parts {
		if _, ok := req.Modes[p]; ok {
			c.Parts = append(c.Parts, p)
		}
	}
	work, err := scratch(d)
	if err != nil {
		return c, err
	}
	defer os.RemoveAll(work)
	b := &builder{ctx: ctx, d: d, in: d.unpacked(), work: work, modes: req.Modes}

	before := slices.Clone(c.Parts)
	// Replacing the libraries takes the favorites of the removed ones along.
	if req.Modes["libraries"] == Replace && !slices.Contains(before, "favorites") {
		before = append(before, "favorites")
	}
	undo := filepath.Join(work, "before")
	m, err := collect(ctx, d, undo, version, before, true)
	if err != nil {
		return c, fmt.Errorf("copy the current data: %w", err)
	}
	archive := filepath.Join(work, "before"+Ext)
	if err := writeArchive(archive, undo, m); err != nil {
		return c, fmt.Errorf("copy the current data: %w", err)
	}
	step()

	for _, build := range []func() error{b.settings, b.rules, b.library, b.playlists, b.history, b.scrobbles, b.hidden, b.lyrics} {
		if err := build(); err != nil {
			return c, err
		}
		step()
	}
	// Last, so that a restore which fails above keeps the older copy.
	if err := b.put("data/before-restore", archive); err != nil {
		return c, err
	}
	for _, id := range b.forget {
		if err := secrets.Delete(id); err != nil {
			return c, fmt.Errorf("remove the login of a server whose address changes: %w", err)
		}
	}
	c.Ops = b.ops
	return c, nil
}

// put stages the file src under a target's name.
func (b *builder) put(name, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return b.stageFile(name, f)
}

func (b *builder) write(name string, data []byte) error {
	return b.stageFile(name, bytes.NewReader(data))
}

func (b *builder) writeJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return b.write(name, data)
}

func (b *builder) stageFile(name string, r io.Reader) (err error) {
	path, ok := b.d.target(name)
	if !ok {
		return fmt.Errorf("unknown file %q", name)
	}
	// A folder in the way would stop the rename after the commit.
	if st, err := os.Lstat(path); err == nil && st.IsDir() {
		return fmt.Errorf("%s is a folder", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.Remove(path + staged); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	out, err := os.OpenFile(path+staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, r); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	b.ops = append(b.ops, operation{Name: name})
	return out.Close()
}

func (b *builder) remove(name string) {
	b.ops = append(b.ops, operation{Name: name, Delete: true})
}

// from is the path of a file of the backup, "" when it has none.
func (b *builder) from(name string) string {
	path := filepath.Join(b.in, name)
	if !exists(path) {
		return ""
	}
	return path
}

// replace makes a target the backup's file, or removes it when the backup
// has none.
func (b *builder) replace(name string) error {
	if src := b.from(name); src != "" {
		return b.put(name, src)
	}
	b.remove(name)
	return nil
}

// startAtLogin belongs to this machine's login entry, so a restore keeps it.
const startAtLogin = "startAtLogin"

func (b *builder) settings() error {
	if b.modes["settings"] == "" {
		return nil
	}
	for _, name := range []string{"settings/ui-settings.json", "settings/devices.json", "settings/lyrics.json"} {
		if err := b.replace(name); err != nil {
			return err
		}
	}
	if err := b.playback(); err != nil {
		return err
	}
	return b.accounts()
}

func (b *builder) playback() error {
	const name = "settings/settings.json"
	var cur, next map[string]json.RawMessage
	if path, _ := b.d.target(name); readJSON(path, &cur) != nil {
		cur = nil
	}
	if src := b.from(name); src != "" {
		if err := readJSON(src, &next); err != nil {
			return err
		}
	}
	mine, keep := cur[startAtLogin]
	_, theirs := next[startAtLogin]
	if !keep && !theirs {
		return b.replace(name)
	}
	delete(next, startAtLogin)
	if keep {
		if next == nil {
			next = map[string]json.RawMessage{}
		}
		next[startAtLogin] = mine
	}
	return b.writeJSON(name, next)
}

// accounts takes the backup's keys into scrobble.json and keeps the rest,
// which is about the accounts signed in here.
func (b *builder) accounts() error {
	const name = "settings/scrobble.json"
	var cur, next map[string]json.RawMessage
	if err := readJSON(b.d.scrobbles(), &cur); err != nil {
		log.Warnf("backup: scrobble.json is unreadable and replaced: %v", err)
		cur = nil
	}
	if src := b.from(name); src != "" {
		if err := readJSON(src, &next); err != nil {
			return err
		}
	}
	if cur == nil {
		cur = map[string]json.RawMessage{}
	}
	for _, k := range scrobbleKeys {
		delete(cur, k)
		if v, ok := next[k]; ok {
			cur[k] = v
		}
	}
	if len(cur) == 0 {
		b.remove(name)
		return nil
	}
	return b.writeJSON(name, cur)
}

func (b *builder) rules() error {
	if b.modes["rules"] == "" {
		return nil
	}
	return errors.Join(b.replace("rules/cache.json"), b.replace("rules/save-rules.json"))
}

// workCopy copies a database that is there into the scratch folder.
func (b *builder) workCopy(src string) (string, error) {
	path := filepath.Join(b.work, filepath.Base(src))
	if !exists(src) {
		return path, nil
	}
	return path, snapshot(b.ctx, src, path)
}

// putDB stages a closed database and folds the log of the one it replaces
// into its file, which can then be moved alone.
func (b *builder) putDB(name, path string) error {
	if err := sealDB(b.ctx, path); err != nil {
		return err
	}
	if cur, _ := b.d.target(name); exists(cur) {
		if err := sealDB(b.ctx, cur); err != nil {
			log.Warnf("backup: %v", err)
		}
	}
	return b.put(name, path)
}

// library writes libraries and favorites, which live in one database.
func (b *builder) library() error {
	libMode, favMode := b.modes["libraries"], b.modes["favorites"]
	if libMode == "" && favMode == "" {
		return nil
	}
	var libs []source.Library
	if src := b.from("libraries/libraries.json"); libMode != "" && src != "" {
		var err error
		if libs, err = readLibraries(src); err != nil {
			return err
		}
	}
	var marks []library.Mark
	var queued pending
	if favMode != "" {
		if err := errors.Join(b.read("favorites/marks.json", &marks), b.read("favorites/pending.json", &queued)); err != nil {
			return err
		}
	}
	current := b.d.libraryDB()
	// Without a database and with nothing to put into one there is nothing to do.
	if !exists(current) && len(libs) == 0 && len(marks) == 0 && len(queued.Items) == 0 {
		return nil
	}
	path, err := b.workCopy(current)
	if err != nil {
		return err
	}
	s, err := library.Open(b.ctx, path)
	if err != nil {
		return err
	}
	defer s.Close()
	if libMode != "" {
		if err := b.changedServers(s, libs); err != nil {
			return err
		}
		if err := s.RestoreLibraries(b.ctx, libs, libMode == Replace); err != nil {
			return err
		}
	}
	if favMode != "" {
		if err := s.RestoreMarks(b.ctx, marks, favMode == Replace); err != nil {
			return err
		}
		if err := b.pending(s, queued, favMode); err != nil {
			return err
		}
	}
	if err := s.Close(); err != nil {
		return err
	}
	return b.putDB("data/library.db", path)
}

// read decodes a file of the backup, leaving v as it is when there is none.
func (b *builder) read(name string, v any) error {
	if src := b.from(name); src != "" {
		return readJSON(src, v)
	}
	return nil
}

func (b *builder) changedServers(s *library.Store, libs []source.Library) error {
	cur, err := s.Libraries(b.ctx)
	if err != nil {
		return err
	}
	replace := b.modes["libraries"] == Replace
	for _, l := range libs {
		i := slices.IndexFunc(cur, func(c source.Library) bool { return c.ID == l.ID })
		if i < 0 || !replace {
			continue
		}
		was, _ := cur[i].Config["url"].(string)
		now, _ := l.Config["url"].(string)
		if cur[i].Kind != l.Kind || library.OtherServer(was, now) {
			b.forget = append(b.forget, l.ID)
		}
	}
	return nil
}

// pending writes the favorite changes still waiting for their servers.
func (b *builder) pending(s *library.Store, theirs pending, mode string) error {
	libs, err := s.Libraries(b.ctx)
	if err != nil {
		return err
	}
	known := func(c pendingmarks.Change) bool {
		return slices.ContainsFunc(libs, func(l source.Library) bool { return l.ID == c.Library })
	}
	items := []pendingmarks.Change{}
	if mode == Add {
		var cur pending
		if err := readJSON(b.d.pendingPath(), &cur); err != nil {
			log.Warnf("backup: pending favorites are unreadable and replaced: %v", err)
		}
		items = append(items, cur.Items...)
	}
	for _, c := range theirs.Items {
		same := func(x pendingmarks.Change) bool { return x.Library == c.Library && x.Kind == c.Kind && x.ID == c.ID }
		if known(c) && !slices.ContainsFunc(items, same) {
			items = append(items, c)
		}
	}
	if len(items) == 0 {
		b.remove("favorites/pending.json")
		return nil
	}
	return b.writeJSON("favorites/pending.json", pending{Version: 1, Items: items})
}

func (b *builder) playlists() error {
	mode := b.modes["playlists"]
	src := b.from("playlists/playlists.db")
	switch {
	case mode == "":
		return nil
	case mode == Replace && src == "":
		b.remove("data/playlists.db")
		return nil
	case mode == Replace || !exists(b.d.playlistsDB()):
		if src == "" {
			return nil
		}
		return b.putDB("data/playlists.db", src)
	case src == "":
		return nil
	}
	path, err := b.workCopy(b.d.playlistsDB())
	if err != nil {
		return err
	}
	// Opening brings the copy to this version's schema.
	s, err := playlists.Open(b.ctx, path)
	if err != nil {
		return err
	}
	if err := s.Close(); err != nil {
		return err
	}
	if err := addPlaylists(b.ctx, path, src); err != nil {
		return fmt.Errorf("add the playlists: %w", err)
	}
	return b.putDB("data/playlists.db", path)
}

// addPlaylists copies the playlists of src that path doesn't have.
func addPlaylists(ctx context.Context, path, src string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)")
	if err != nil {
		return err
	}
	defer db.Close()
	// ATTACH holds for one connection.
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS theirs", src); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		"CREATE TEMP TABLE added AS SELECT id FROM theirs.playlists WHERE id NOT IN (SELECT id FROM main.playlists)",
		"INSERT INTO main.playlists SELECT * FROM theirs.playlists WHERE id IN (SELECT id FROM added)",
		"INSERT INTO main.items SELECT * FROM theirs.items WHERE playlist_id IN (SELECT id FROM added)",
		"INSERT INTO main.item_artists SELECT * FROM theirs.item_artists WHERE playlist_id IN (SELECT id FROM added)",
		"DROP TABLE added",
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// history writes the history database. It also holds the artist choices,
// which are part of what is hidden: a restore of the history alone keeps
// those of this device.
func (b *builder) history() error {
	mode, hide := b.modes["history"], b.modes["hidden"]
	if mode == "" && hide == "" {
		return nil
	}
	src, current := b.from("history/history.db"), b.d.historyDB()
	var theirs []artistChoice
	if hide != "" {
		if err := b.read("hidden/artists.json", &theirs); err != nil {
			return err
		}
	}
	if mode == "" && !exists(current) && len(theirs) == 0 {
		return nil
	}
	mine, err := currentChoices(b.ctx, b.d, b.work)
	if err != nil {
		// A damaged history can still be replaced by a whole one.
		if mode != Replace {
			return err
		}
		log.Warnf("backup: the artist choices are unreadable: %v", err)
	}
	want := mine
	switch hide {
	case Replace:
		want = theirs
	case Add:
		for _, c := range theirs {
			if !slices.ContainsFunc(mine, func(m artistChoice) bool { return m.Key == c.Key }) {
				want = append(want, c)
			}
		}
	}
	if mode == Replace && src == "" && len(want) == 0 {
		b.remove("data/history.db")
		return nil
	}

	path, adding := filepath.Join(b.work, "history.db"), mode == Add && src != ""
	switch {
	case mode == Replace || adding && !exists(current):
		if src != "" {
			if err := snapshot(b.ctx, src, path); err != nil {
				return err
			}
		}
		adding = false
	case exists(current):
		if err := snapshot(b.ctx, current, path); err != nil {
			return err
		}
	}
	h, err := history.Open(b.ctx, path)
	if err != nil {
		return err
	}
	defer h.Close()
	if adding {
		if err := addHistory(b.ctx, h, src); err != nil {
			return fmt.Errorf("add the history: %w", err)
		}
	}
	if err := setChoices(b.ctx, h, want); err != nil {
		return err
	}
	if err := h.Close(); err != nil {
		return err
	}
	return b.putDB("data/history.db", path)
}

// setChoices makes the artist choices exactly want.
func setChoices(ctx context.Context, h *history.Store, want []artistChoice) error {
	have, err := h.ArtistChoices(ctx)
	if err != nil {
		return err
	}
	for _, c := range have {
		if err := h.ChooseArtist(ctx, history.ArtistChoice{Key: c.Key}); err != nil {
			return err
		}
	}
	for _, c := range want {
		if err := h.ChooseArtist(ctx, history.ArtistChoice{Key: c.Key, Library: c.Library, ArtistID: c.ArtistID, Artist: c.Artist,
			LessAt: c.LessAt, HiddenAt: c.HiddenAt, LessBefore: c.LessAt, HiddenBefore: c.HiddenAt}); err != nil {
			return err
		}
	}
	return nil
}

const (
	// importBatch stays below what one history import takes.
	importBatch = 100_000
	// longPlay is what counts as a play however long the track is.
	longPlay = 240
)

// addHistory imports the listens and favorite marks of the database at src.
func addHistory(ctx context.Context, h *history.Store, src string) error {
	db, err := sql.Open("sqlite", "file:"+src+"?mode=ro&_pragma=trusted_schema(OFF)")
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT l.id / 1000, l.utc_offset, l.counted, l.heard, l.duration, t.library, t.track_id, t.album_id, t.track
		FROM listens l JOIN tracks t ON t.id = l.track ORDER BY l.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var batch []history.Imported
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		_, err := h.Import(ctx, batch, nil)
		batch = batch[:0]
		return err
	}
	for rows.Next() {
		var at int64
		var offset, heard, duration sql.NullInt64
		var counted bool
		var lib, id, album string
		var data []byte
		if err := rows.Scan(&at, &offset, &counted, &heard, &duration, &lib, &id, &album, &data); err != nil {
			return err
		}
		var t source.Track
		if json.Unmarshal(data, &t) != nil || t.Title == "" {
			continue
		}
		t.Library, t.ID, t.AlbumID = lib, id, album
		t.Title, t.Artist, t.Album = source.Clean(t.Title), source.Clean(t.Artist), source.Clean(t.Album)
		if duration.Valid {
			t.Duration = float64(duration.Int64)
		}
		l := history.Imported{Track: t, StartedAt: at, Heard: float64(heard.Int64)}
		// Plays of older versions don't say how much was heard.
		if !heard.Valid && counted {
			l.Heard = max(t.Duration, longPlay)
		}
		if offset.Valid {
			o := int(offset.Int64)
			l.Offset = &o
		}
		if batch = append(batch, l); len(batch) >= importBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := errors.Join(rows.Err(), flush()); err != nil {
		return err
	}
	return addFavoriteMarks(ctx, h, db)
}

// addFavoriteMarks imports the favorites of src that h has no record of.
func addFavoriteMarks(ctx context.Context, h *history.Store, src *sql.DB) error {
	have, err := h.Reactions(ctx)
	if err != nil {
		return err
	}
	type item struct{ library, kind, id string }
	known := map[item]bool{}
	for _, r := range have {
		if r.What == "favorite" {
			known[item{r.Library, r.Kind, r.ID}] = true
		}
	}
	rows, err := src.QueryContext(ctx, "SELECT at, library, kind, id, value FROM reactions WHERE what = 'favorite' ORDER BY at, rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	latest := map[item]int64{}
	for rows.Next() {
		var at int64
		var i item
		var value int
		if err := rows.Scan(&at, &i.library, &i.kind, &i.id, &value); err != nil {
			return err
		}
		if delete(latest, i); value > 0 {
			latest[i] = at
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var marks []history.ImportedMark
	for i, at := range latest {
		if !known[i] {
			marks = append(marks, history.ImportedMark{At: at, Library: i.library, Kind: i.kind, ID: i.id})
		}
	}
	_, err = h.Import(ctx, nil, marks)
	return err
}

type scrobbleQueue struct {
	Version int               `json:"version"`
	Items   []json.RawMessage `json:"items"`
}

func (b *builder) scrobbles() error {
	const name = "scrobbles/scrobble-queue.json"
	switch b.modes["scrobbles"] {
	case Replace:
		return b.replace(name)
	case "":
		return nil
	}
	var cur, theirs scrobbleQueue
	path, _ := b.d.target(name)
	if err := readJSON(path, &cur); err != nil {
		log.Warnf("backup: the scrobble queue is unreadable and replaced: %v", err)
		cur = scrobbleQueue{}
	}
	if err := b.read(name, &theirs); err != nil {
		return err
	}
	if len(theirs.Items) == 0 {
		return nil
	}
	if cur.Version == 0 {
		cur.Version = theirs.Version
	}
	seen := map[string]bool{}
	for _, item := range cur.Items {
		seen[canonical(item)] = true
	}
	for _, item := range theirs.Items {
		if k := canonical(item); !seen[k] {
			seen[k], cur.Items = true, append(cur.Items, item)
		}
	}
	// The queue drops its oldest first.
	cur.Items = cur.Items[max(0, len(cur.Items)-maxScrobbles):]
	return b.writeJSON(name, cur)
}

// canonical is an item as text that doesn't depend on spacing or key order.
func canonical(item json.RawMessage) string {
	var v any
	if json.Unmarshal(item, &v) != nil {
		return string(item)
	}
	data, _ := json.Marshal(v)
	return string(data)
}

// hidden writes the hidden songs into the window's state file and keeps the
// rest of it.
func (b *builder) hidden() error {
	mode := b.modes["hidden"]
	if mode == "" {
		return nil
	}
	var theirs []hidden
	if err := b.read("hidden/hidden.json", &theirs); err != nil {
		return err
	}
	if !exists(b.d.uiState()) && len(theirs) == 0 {
		return nil
	}
	var state map[string]json.RawMessage
	if err := readJSON(b.d.uiState(), &state); err != nil {
		log.Warnf("backup: ui-state.json is unreadable and replaced: %v", err)
		state = nil
	}
	if state == nil {
		state = map[string]json.RawMessage{}
	}
	want := theirs
	if mode == Add {
		mine, err := readHidden(b.d.uiState())
		if err != nil {
			mine = nil
		}
		keys := map[string]bool{}
		for _, h := range mine {
			k, _ := hiddenKey(h)
			keys[k] = true
		}
		want = mine
		for _, h := range theirs {
			if k, _ := hiddenKey(h); !keys[k] {
				want = append(want, h)
			}
		}
	}
	if want == nil {
		want = []hidden{}
	}
	data, err := json.Marshal(want)
	if err != nil {
		return err
	}
	state["hiddenItems"] = data
	return b.writeJSON("hidden/ui-state.json", state)
}

// lyrics writes the chosen lyrics and timing nudges, one file per track.
func (b *builder) lyrics() error {
	mode := b.modes["lyrics"]
	if mode == "" {
		return nil
	}
	files := func(dir, sub string) (map[string]bool, error) {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		names := map[string]bool{}
		for _, e := range entries {
			if name := "lyrics/" + sub + "/" + e.Name(); lyricsName.MatchString(name) {
				names[name] = true
			}
		}
		return names, err
	}
	for _, sub := range lyricsDirs {
		theirs, err := files(filepath.Join(b.in, "lyrics"), sub)
		if err != nil {
			return err
		}
		mine, err := files(b.d.Data, sub)
		if err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(theirs)) {
			if mode == Add && mine[name] {
				continue
			}
			if err := b.put(name, filepath.Join(b.in, name)); err != nil {
				return err
			}
		}
		if mode != Replace {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(mine)) {
			if !theirs[name] {
				b.remove(name)
			}
		}
	}
	return nil
}
