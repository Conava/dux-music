package backup

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func exec(t *testing.T, path, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, statement)
	require.NoError(t, err)
}

func openHistory(t *testing.T, d Dirs) *history.Store {
	t.Helper()
	h, err := history.Open(ctx, d.historyDB())
	require.NoError(t, err)
	return h
}

func hideArtist(t *testing.T, d Dirs, name string) {
	t.Helper()
	h := openHistory(t, d)
	defer h.Close()
	require.NoError(t, h.ChooseArtist(ctx, history.ArtistChoice{Key: strings.ToLower(name), Artist: name, HiddenAt: 1_700_000_000}))
}

func hiddenArtists(t *testing.T, d Dirs) []string {
	t.Helper()
	out := []string{}
	if !exists(d.historyDB()) {
		return out
	}
	h := openHistory(t, d)
	defer h.Close()
	all, err := h.ArtistChoices(ctx)
	require.NoError(t, err)
	for _, c := range all {
		out = append(out, c.Artist)
	}
	return out
}

func TestARestoreKeepsWhatBelongsToThisDevice(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "settings.json"), `{"speed":1.5,"startAtLogin":false}`)
	write(t, filepath.Join(a.Config, "scrobble.json"), `{"listenbrainz":{"connected":true,"user":"them"},"listenbrainzHearts":true}`)
	setLibrary(t, a, server("https://music.example"), "")
	// Favorites that were waiting when the backup was made may have been sent.
	write(t, a.pendingPath(), `{"version":1,"items":[{"library":"`+libID+`","kind":"track","id":"42","favorite":true}]}`)
	file := create(t, a)
	b := newDirs(t)
	write(t, filepath.Join(b.Config, "settings.json"), `{"speed":2,"startAtLogin":true}`)
	write(t, filepath.Join(b.Config, "scrobble.json"), `{"listenbrainz":{"connected":true,"user":"me"},"noServerLibraries":["x"]}`)

	restore(t, b, file, map[string]string{"settings": Replace, "favorites": Replace})

	assert.JSONEq(t, `{"speed":1.5,"startAtLogin":true}`, read(t, filepath.Join(b.Config, "settings.json")))
	assert.JSONEq(t, `{"listenbrainz":{"connected":true,"user":"me"},"listenbrainzHearts":true}`, read(t, filepath.Join(b.Config, "scrobble.json")))
	assert.NoFileExists(t, b.pendingPath())

	// A backup of a device without that file keeps this device's own keys only.
	bare := newDirs(t)
	write(t, filepath.Join(bare.Config, "ui-settings.json"), `{"themeMode":"dark"}`)
	restore(t, b, create(t, bare), map[string]string{"settings": Replace})
	assert.JSONEq(t, `{"startAtLogin":true}`, read(t, filepath.Join(b.Config, "settings.json")))
	write(t, b.resultPath(), "{")
	assert.Nil(t, LastResult(b), "a result that can't be read is none")
}

func TestLyricsAndQueuedPlaysReplaceOrAdd(t *testing.T) {
	theirs, mine := strings.Repeat("a", 64)+".json", strings.Repeat("b", 64)+".json"
	a := newDirs(t)
	write(t, filepath.Join(a.Data, "lyrics-chosen", theirs), `{"raw":true}`)
	write(t, filepath.Join(a.State, "scrobble-queue.json"), `{"version":1,"items":[{"target":"lastfm","id":"1"},{"target":"lastfm","id":"2"}]}`)
	file := create(t, a)
	for _, mode := range []string{Replace, Add} {
		t.Run(mode, func(t *testing.T) {
			b := newDirs(t)
			write(t, filepath.Join(b.Data, "lyrics-chosen", mine), `{"raw":false}`)
			write(t, filepath.Join(b.State, "scrobble-queue.json"), `{"version":1,"items":[{"id":"2","target":"lastfm"},{"target":"lastfm","id":"3"}]}`)
			restore(t, b, file, map[string]string{"lyrics": mode, "scrobbles": mode})
			assert.FileExists(t, filepath.Join(b.Data, "lyrics-chosen", theirs))
			queue := read(t, filepath.Join(b.State, "scrobble-queue.json"))
			if mode == Replace {
				assert.NoFileExists(t, filepath.Join(b.Data, "lyrics-chosen", mine))
				assert.NotContains(t, queue, `"3"`)
				return
			}
			assert.FileExists(t, filepath.Join(b.Data, "lyrics-chosen", mine))
			assert.Equal(t, 1, strings.Count(queue, `"2"`), "queued once")
			for _, id := range []string{`"1"`, `"3"`} {
				assert.Contains(t, queue, id)
			}
		})
	}
	t.Run("lyrics past the limit are not removed", func(t *testing.T) {
		was := maxLyrics
		maxLyrics = 1
		t.Cleanup(func() { maxLyrics = was })
		full := newDirs(t)
		write(t, filepath.Join(full.Data, "lyrics-chosen", theirs), `{"raw":true}`)
		write(t, filepath.Join(full.Data, "lyrics-chosen", mine), `{"raw":true}`)
		m, err := Create(ctx, full, filepath.Join(t.TempDir(), "x.dmbackup"), "1.0")
		require.NoError(t, err)
		assert.Contains(t, m.LeftOut, "lyrics")
		other := newDirs(t)
		write(t, filepath.Join(other.Data, "lyrics-offset", theirs), `{"offset":1}`)
		restore(t, full, create(t, other), map[string]string{"lyrics": Replace})
		assert.FileExists(t, filepath.Join(full.Data, "lyrics-chosen", mine), "it was in no copy")
	})
}

// Backups and data of earlier versions keep everything.
func TestDataOfEarlierVersions(t *testing.T) {
	st := testenv.NewSteps(t)
	a := newDirs(t)
	addPlaylist(t, a, "Old")
	addPlays(t, a, "a")
	// The playlist schema before covers were rewritten and folders came, and
	// plays that don't say how much was heard.
	file := rewrite(t, create(t, a), true, func(f map[string][]byte, _ *Manifest) {
		f["playlists/playlists.db"] = alter(t, f["playlists/playlists.db"], "ALTER TABLE items DROP COLUMN added; DROP TABLE folder_items; DROP TABLE folders; PRAGMA user_version = 2")
		f["history/history.db"] = alter(t, f["history/history.db"], "UPDATE listens SET heard = NULL, duration = NULL")
	})

	st.Step("an older database is migrated and its plays are added")
	b := newDirs(st.T)
	addPlays(st.T, b, "c")
	restore(st.T, b, file, map[string]string{"playlists": Replace, "history": Add})
	assert.Equal(st, []string{"Old"}, playlistNames(st.T, b))
	undated, err := queryCount(ctx, b.playlistsDB(), "SELECT count(*) FROM items i JOIN playlists p ON p.id = i.playlist_id WHERE i.added <> p.created")
	require.NoError(st, err)
	assert.Zero(st, undated, "items from before are as old as their playlist")

	st.Step("added to what is there, an older playlist and a current one keep their items' dates")
	current := newDirs(st.T)
	addPlaylist(st.T, current, "Now")
	exec(st.T, current.playlistsDB(), "UPDATE items SET added = 42")
	merged := newDirs(st.T)
	addPlaylist(st.T, merged, "Here")
	restore(st.T, merged, file, map[string]string{"playlists": Add})
	restore(st.T, merged, create(st.T, current), map[string]string{"playlists": Add})
	kept, err := queryCount(ctx, merged.playlistsDB(), `SELECT count(*) FROM items i JOIN playlists p ON p.id = i.playlist_id
		WHERE p.name = 'Now' AND i.added = 42 OR p.name = 'Old' AND i.added = p.created`)
	require.NoError(st, err)
	assert.Equal(st, 2, kept)
	assert.Equal(st, 2, inspect(st.T, b, file)["history"].Current)

	st.Step("adding keeps a play's clock and passes over one that can't be read")
	odd := newDirs(st.T)
	addPlays(st.T, odd, "a", "b")
	exec(st.T, odd.historyDB(), "UPDATE listens SET utc_offset = 120; UPDATE tracks SET track = 'broken' WHERE id = 1")
	added := newDirs(st.T)
	addPlays(st.T, added, "c")
	restore(st.T, added, create(st.T, odd), map[string]string{"history": Add})
	assert.Equal(st, 2, plays(st.T, added))
	n, err := queryCount(ctx, added.historyDB(), "SELECT count(*) FROM listens WHERE utc_offset = 120")
	require.NoError(st, err)
	assert.Equal(st, 1, n)

	st.Step("one unreadable play blocks nothing")
	d := newDirs(st.T)
	addPlays(st.T, d, "a", "b")
	exec(st.T, d.historyDB(), "UPDATE tracks SET track = 'broken' WHERE id = 1; UPDATE listens SET flags = flags | 16 WHERE track = 1")
	restore(st.T, d, create(st.T, d), map[string]string{"history": Replace})
	n, err = queryCount(ctx, d.historyDB(), "SELECT count(*) FROM tracks WHERE track = 'broken'")
	require.NoError(st, err)
	assert.Equal(st, 1, n)
}

// state is everything a restore of all parts can change.
func state(t *testing.T, d Dirs) map[string]any {
	t.Helper()
	out := map[string]any{}
	for _, path := range []string{
		filepath.Join(d.Config, "settings.json"), filepath.Join(d.Config, "ui-settings.json"), filepath.Join(d.Config, "scrobble.json"),
		filepath.Join(d.Config, "cache.json"), filepath.Join(d.Config, "save-rules.json"), filepath.Join(d.State, "scrobble-queue.json"),
		filepath.Join(d.State, "ui-state.json"), filepath.Join(d.Data, "lyrics-offset", strings.Repeat("a", 64)+".json"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// No hidden songs and an empty list of them are the same.
		out[filepath.Base(path)] = strings.Replace(strings.Join(strings.Fields(string(data)), ""), `"hiddenItems":[],`, "", 1)
	}
	// Only a database that is there is read, so that reading creates none.
	if exists(d.libraryDB()) {
		libs, marks := libraries(t, d)
		for _, l := range libs {
			out["library "+l.Name] = l.Config["url"]
		}
		for _, m := range marks {
			out["mark "+m.ID] = true
		}
	}
	if exists(d.playlistsDB()) {
		out["playlists"] = playlistNames(t, d)
	}
	if exists(d.historyDB()) {
		h := openHistory(t, d)
		defer h.Close()
		plays, err := h.List(ctx, 100, 0)
		require.NoError(t, err)
		for _, p := range plays {
			out["play "+p.Track.ID] = p.PlayedAt
		}
		out["artists"] = hiddenArtists(t, d)
		out["blocked"] = blockedSongs(t, d)
	}
	return out
}

// Killed at any step, a restore of every part leaves the old state until it is
// committed, and the next start ends with the whole new state.
func TestEverythingOrNothing(t *testing.T) {
	testenv.NotUnderRace(t, "a restore starts no goroutine")
	a := newDirs(t)
	fill(t, a)
	hideArtist(t, a, "Theirs")
	file := create(t, a)
	old := func() Dirs {
		b := newDirs(t)
		write(t, filepath.Join(b.Config, "settings.json"), `{"speed":2}`)
		write(t, filepath.Join(b.Config, "save-rules.json"), `{"rules":[]}`)
		write(t, filepath.Join(b.State, "ui-state.json"), `{"lastPane":"lyrics"}`)
		setLibrary(t, b, server("https://other.example"), "old")
		addPlaylist(t, b, "Theirs")
		addPlays(t, b, "c")
		hideArtist(t, b, "Mine")
		return b
	}
	want := old()
	before := state(t, want)
	restore(t, want, file, replaceAll(t, want, file))
	after := state(t, want)
	require.NotEqual(t, before, after)

	t.Cleanup(func() { step = func() {} })
	committed, uncommitted := 0, 0
	for n := 0; ; n++ {
		require.Less(t, n, 100)
		b := old()
		require.NoError(t, Stage(ctx, b, file, replaceAll(t, b, file)))
		steps, crashed := 0, false
		step = func() {
			if steps == n {
				crashed = true
				panic("crash")
			}
			steps++
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = ApplyPending(ctx, b, &secrets{}, "1.0")
		}()
		step = func() {}
		if !crashed {
			break
		}
		if exists(b.commitPath()) {
			committed++
		} else if exists(b.requestPath()) {
			uncommitted++
			require.Equal(t, before, state(t, b), "crash at step %d, before the commit", n)
		}
		_, err := ApplyPending(ctx, b, &secrets{}, "1.0")
		require.NoError(t, err)
		require.Equal(t, after, state(t, b), "crash at step %d", n)
		require.NoError(t, StageUndo(ctx, b))
		_, err = ApplyPending(ctx, b, &secrets{}, "1.0")
		require.NoError(t, err)
		require.Equal(t, before, state(t, b), "undo after a crash at step %d", n)
	}
	assert.Greater(t, committed, 10)
	assert.Greater(t, uncommitted, 5)
}

// A daemon that was killed leaves its write-ahead log beside the database. No
// log or index of the old database may stay beside the new one.
func TestALeftOverLogIsNotReplayedIntoTheNewDatabase(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Mine")
	file := create(t, a)
	b := newDirs(t)
	s, err := playlists.Open(ctx, b.playlistsDB())
	require.NoError(t, err)
	// Opening shrinks a new database in the background, which moves the log into
	// the database: copy them again until that didn't happen in between.
	db, log := "", ""
	require.True(t, testenv.Poll(func() bool {
		_, err := s.Create(ctx, "Theirs", nil)
		require.NoError(t, err)
		db, log = read(t, b.playlistsDB()), read(t, b.playlistsDB()+"-wal")
		return log != "" && db == read(t, b.playlistsDB())
	}))
	require.NoError(t, s.Close())
	write(t, b.playlistsDB(), db)
	write(t, b.playlistsDB()+"-wal", log)

	restore(t, b, file, map[string]string{"playlists": Replace})

	assert.Equal(t, []string{"Mine"}, playlistNames(t, b))

	for _, op := range []operation{{Name: "data/history.db"}, {Name: "data/history.db", Delete: true}} {
		path := filepath.Join(t.TempDir(), "history.db")
		for _, suffix := range []string{"", "-wal", "-shm", staged} {
			write(t, path+suffix, "x")
		}
		require.NoError(t, apply(op, path))
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")
		require.NoError(t, apply(op, path), "repeated")
		if !op.Delete {
			assert.FileExists(t, path)
		}
	}
}

func TestAStagedDatabaseIsNotWrittenTo(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://music.example"), "a")
	other := server("https://second.example")
	other.ID = "second"
	setLibrary(t, a, other, "b")
	write(t, a.pendingPath(), `{"version":1,"items":[{"library":"second","kind":"track","id":"42","favorite":true}]}`)
	file := create(t, a)
	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "mine")
	require.NoError(t, Stage(ctx, b, file, map[string]string{"libraries": Replace, "favorites": Replace}))
	var first []byte
	var changed bool
	t.Cleanup(func() { step = func() {} })
	step = func() {
		data, err := os.ReadFile(b.libraryDB() + staged)
		switch {
		case err != nil:
		case first == nil:
			first = data
		case string(first) != string(data):
			changed = true
		}
	}
	res, _ := applyPending(t, b)
	require.Empty(t, res.Error)
	require.NotNil(t, first)
	assert.False(t, changed)
}
