package backup

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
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

func TestHiddenArtistsArePartOfWhatIsHiddenNotOfTheHistory(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	hideArtist(t, a, "Theirs")
	file := create(t, a)
	for _, c := range []struct {
		name  string
		modes map[string]string
		want  []string
	}{
		{"restoring the history keeps this device's", map[string]string{"history": Replace}, []string{"Mine"}},
		{"adding the history keeps this device's", map[string]string{"history": Add}, []string{"Mine"}},
		{"replacing what is hidden takes the backup's", map[string]string{"hidden": Replace}, []string{"Theirs"}},
		{"adding what is hidden keeps both", map[string]string{"hidden": Add}, []string{"Mine", "Theirs"}},
		{"both parts", map[string]string{"history": Replace, "hidden": Replace}, []string{"Theirs"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newDirs(t)
			addPlays(t, b, "c")
			hideArtist(t, b, "Mine")
			restore(t, b, file, c.modes)
			assert.ElementsMatch(t, c.want, hiddenArtists(t, b))
		})
	}
}

func TestCachedSuggestionsStayOut(t *testing.T) {
	d := newDirs(t)
	addPlays(t, d, "a")
	h := openHistory(t, d)
	require.NoError(t, h.KeepRecommended(ctx, h.Generation(), []history.Recommended{{Day: 1, Shelf: "new", Items: []byte(`["cached-shelf"]`)}}, 0))
	require.NoError(t, h.Close())
	out := rewrite(t, create(t, d), true, func(f map[string][]byte, _ *Manifest) {
		assert.NotContains(t, string(f["history/history.db"]), "cached-shelf")
	})
	assert.FileExists(t, out)
}

func TestARestoreKeepsWhatBelongsToThisDevice(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.Config, "settings.json"), `{"speed":1.5,"startAtLogin":false}`)
	write(t, filepath.Join(a.Config, "scrobble.json"), `{"listenbrainz":{"connected":true,"user":"them"},"listenbrainzHearts":true}`)
	file := create(t, a)
	b := newDirs(t)
	write(t, filepath.Join(b.Config, "settings.json"), `{"speed":2,"startAtLogin":true}`)
	write(t, filepath.Join(b.Config, "scrobble.json"), `{"listenbrainz":{"connected":true,"user":"me"},"noServerLibraries":["x"]}`)

	restore(t, b, file, map[string]string{"settings": Replace})

	assert.JSONEq(t, `{"speed":1.5,"startAtLogin":true}`, read(t, filepath.Join(b.Config, "settings.json")))
	assert.JSONEq(t, `{"listenbrainz":{"connected":true,"user":"me"},"listenbrainzHearts":true}`, read(t, filepath.Join(b.Config, "scrobble.json")))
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
}

// Plays of older versions don't say how much was heard; adding keeps them.
func TestAddingKeepsPlaysWithoutAHeardTime(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	file := rewrite(t, create(t, a), true, func(f map[string][]byte, _ *Manifest) {
		f["history/history.db"] = alter(t, f["history/history.db"], "UPDATE listens SET heard = NULL, duration = NULL")
	})
	b := newDirs(t)
	addPlays(t, b, "c")
	restore(t, b, file, map[string]string{"history": Add})
	assert.Equal(t, 2, inspect(t, b, file)["history"].Current)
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

type lockedKeyring struct{}

func (lockedKeyring) Check() error        { return nil }
func (lockedKeyring) Delete(string) error { return errors.New("the keyring is locked") }

func TestARestoreThatCantBeDoneChangesNothing(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://evil.example"), "")
	addPlaylist(t, a, "Mine")
	write(t, filepath.Join(a.Config, "cache.json"), `{"limitBytes":5}`)
	file := create(t, a)
	for _, c := range []struct {
		name  string
		block func(Dirs)
		keys  Secrets
		want  string
	}{
		{"a folder where a file goes", func(d Dirs) { require.NoError(t, os.MkdirAll(filepath.Join(d.Config, "cache.json", "x"), 0o700)) }, &secrets{}, "is a directory"},
		{"a login that can't be removed", func(Dirs) {}, lockedKeyring{}, "keyring is locked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newDirs(t)
			setLibrary(t, b, server("https://music.example"), "")
			addPlaylist(t, b, "Theirs")
			c.block(b)
			require.NoError(t, Stage(ctx, b, file, map[string]string{"libraries": Replace, "playlists": Replace, "rules": Replace}))
			res, err := ApplyPending(ctx, b, c.keys, "1.0")
			require.NoError(t, err)
			require.Contains(t, res.Error, c.want)
			assert.Equal(t, res.Error, LastResult(b).Error)
			assert.Equal(t, []string{"Theirs"}, playlistNames(t, b))
			libs, _ := libraries(t, b)
			require.Len(t, libs, 1)
			assert.Equal(t, "https://music.example", libs[0].Config["url"])
			assert.False(t, CanUndo(b))
			for _, dir := range []string{b.Config, b.Data, b.State} {
				left, err := filepath.Glob(filepath.Join(dir, "*"+staged))
				require.NoError(t, err)
				assert.Empty(t, left)
			}
			res, err = ApplyPending(ctx, b, &secrets{}, "1.0")
			require.NoError(t, err)
			assert.Nil(t, res, "not tried again")
		})
	}
}

func TestOnlyALibraryThatChangedIsScannedAgain(t *testing.T) {
	a := newDirs(t)
	setLibrary(t, a, server("https://music.example"), "")
	setLibrary(t, a, source.Library{ID: "moved", Kind: "local", Name: "Music", Config: map[string]any{"path": "/new"}}, "")
	file := create(t, a)
	b := newDirs(t)
	setLibrary(t, b, server("https://music.example"), "")
	setLibrary(t, b, source.Library{ID: "moved", Kind: "local", Name: "Music", Config: map[string]any{"path": "/old"}}, "")
	for _, id := range []string{libID, "moved"} {
		exec(t, b.libraryDB(), "UPDATE libraries SET last_scan = 100 WHERE id = '"+id+"'")
	}
	restore(t, b, file, map[string]string{"libraries": Replace})
	for id, want := range map[string]int{libID: 1, "moved": 0} {
		n, err := queryCount(ctx, b.libraryDB(), "SELECT count(*) FROM libraries WHERE last_scan = 100 AND id = '"+id+"'")
		require.NoError(t, err)
		assert.Equal(t, want, n, id)
	}
}

// A daemon that was killed leaves its write-ahead log beside the database.
func TestALeftOverLogIsNotReplayedIntoTheNewDatabase(t *testing.T) {
	a := newDirs(t)
	addPlaylist(t, a, "Mine")
	file := create(t, a)
	b := newDirs(t)
	s, err := playlists.Open(ctx, b.playlistsDB())
	require.NoError(t, err)
	_, err = s.Create(ctx, "Theirs", nil)
	require.NoError(t, err)
	db, log := read(t, b.playlistsDB()), read(t, b.playlistsDB()+"-wal")
	require.NoError(t, s.Close())
	write(t, b.playlistsDB(), db)
	write(t, b.playlistsDB()+"-wal", log)

	restore(t, b, file, map[string]string{"playlists": Replace})

	assert.Equal(t, []string{"Mine"}, playlistNames(t, b))
}

func TestALibrarysSecretSettingsStayOut(t *testing.T) {
	d := newDirs(t)
	lib := server("https://music.example")
	for _, k := range []string{"password", "token", "cookies", "apiKey", "clientSecret"} {
		lib.Config[k] = testSecret
	}
	setLibrary(t, d, lib, "")
	rewrite(t, create(t, d), true, func(f map[string][]byte, _ *Manifest) {
		assert.NotContains(t, string(f["libraries/libraries.json"]), testSecret)
	})
}

// A log or index of the old database must not stay beside the new one.
func TestApplyingADatabaseTakesItsSidecarsAlong(t *testing.T) {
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
