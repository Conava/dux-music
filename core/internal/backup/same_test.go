package backup

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// distinct lists the values of one column.
func distinct(t *testing.T, path, query string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()
	rows, err := db.QueryContext(ctx, query)
	require.NoError(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		out = append(out, s)
	}
	require.NoError(t, rows.Err())
	return out
}

// A new device with the source set up again, then the backup added: the two
// are one source.
func TestAddingABackupTakesTheSameSourceForOne(t *testing.T) {
	const here = "ba9876543210"
	local := func(folders ...any) source.Library {
		return source.Library{Kind: "local", Name: "Music", Enabled: true, Config: map[string]any{"folders": folders}}
	}
	remote := func(kind, url, user string) source.Library {
		return source.Library{Kind: kind, Name: "Server", Enabled: true, Config: map[string]any{"url": url, "username": user}}
	}
	for name, c := range map[string]struct {
		backup, mine source.Library
		same         bool
	}{
		"the same folder":                 {local("/music"), local("/music/"), true},
		"one of its folders":              {local("/music", "/more"), local("/music"), true},
		"another folder":                  {local("/music"), local("/other"), false},
		"the same server and user":        {remote("subsonic", "https://home/", "Me"), remote("subsonic", "http://home", "me"), true},
		"another user of the server":      {remote("subsonic", "http://home", "me"), remote("subsonic", "http://home", "kim"), false},
		"the one YouTube Music there is":  {remote("ytmusic", "https://music.youtube.com", "me"), remote("ytmusic", "https://music.youtube.com", ""), true},
		"a server of another kind nearby": {remote("subsonic", "http://home", "me"), remote("jellyfin", "http://home", "me"), false},
		"keys, which name no user":        {remote("subsonic", "http://home", ""), remote("subsonic", "http://home", ""), false},
	} {
		t.Run(name, func(t *testing.T) {
			theirs, mine := newDirs(t), newDirs(t)
			c.backup.ID, c.mine.ID = libID, here
			setLibrary(t, theirs, c.backup, "a")
			addPlaylist(t, theirs, "Mine")
			addPlays(t, theirs, "a")
			write(t, theirs.pendingPath(), `{"version":1,"items":[{"library":"`+libID+`","kind":"track","id":"a","favorite":true}]}`)
			setLibrary(t, mine, c.mine, "")
			addPlaylist(t, mine, "Other")

			restore(t, mine, create(t, theirs), map[string]string{"libraries": Add, "favorites": Add, "playlists": Add, "history": Add})

			want := []string{libID, here}
			if c.same {
				want = []string{here}
			}
			libs, marks := libraries(t, mine)
			var ids []string
			for _, l := range libs {
				ids = append(ids, l.ID)
			}
			assert.ElementsMatch(t, want, ids)
			to := libID
			if c.same {
				to = here
			}
			require.Len(t, marks, 1)
			assert.Equal(t, to, marks[0].Library)
			// A change still waiting belongs to the account it was made for: the
			// YouTube Music here has no name yet, so it may be another one.
			if name == "the one YouTube Music there is" {
				assert.NoFileExists(t, mine.pendingPath())
			} else {
				assert.Contains(t, read(t, mine.pendingPath()), `"library": "`+to+`"`)
			}
			assert.Equal(t, []string{to}, distinct(t, filepath.Join(mine.Data, "playlists.db"),
				"SELECT i.library_id FROM items i JOIN playlists p ON p.id = i.playlist_id WHERE p.name = 'Mine'"))
			assert.Equal(t, []string{to}, distinct(t, filepath.Join(mine.Data, "history.db"), "SELECT DISTINCT library FROM tracks"))
			for _, stored := range distinct(t, filepath.Join(mine.Data, "playlists.db"),
				"SELECT CAST(i.track AS TEXT) FROM items i JOIN playlists p ON p.id = i.playlist_id WHERE p.name = 'Mine'") {
				assert.Contains(t, stored, `"library":"`+to+`"`, "inside the stored track too")
			}
			if name == "one of its folders" {
				assert.ElementsMatch(t, []any{"/music", "/more"}, libs[0].Config["folders"], "both folders, in one source")
			}
		})
	}
}

const hereID = "ba9876543210"

func account(id, kind, user string, config map[string]any) source.Library {
	c := map[string]any{"url": "http://home", "username": user}
	for k, v := range config {
		c[k] = v
	}
	return source.Library{ID: id, Kind: kind, Name: "Server", Enabled: true, Config: c}
}

// listed is the account of a library listing its favorites, later than every
// change made so far.
func listed(t *testing.T, d Dirs, lib string, ids ...string) {
	t.Helper()
	s, err := library.Open(ctx, filepath.Join(d.Data, "library.db"))
	require.NoError(t, err)
	defer s.Close()
	var res source.SearchResult
	for _, id := range ids {
		res.Tracks = append(res.Tracks, source.Track{ID: id})
	}
	_, err = s.ApplyFavorites(ctx, lib, res, 1<<40, nil, true)
	require.NoError(t, err)
}

func marked(t *testing.T, d Dirs) []string {
	t.Helper()
	_, marks := libraries(t, d)
	var out []string
	for _, m := range marks {
		if m.Favorite {
			out = append(out, m.ID)
		}
	}
	return out
}

func waiting(t *testing.T, d Dirs) []string {
	t.Helper()
	var p pending
	require.NoError(t, readJSON(d.pendingPath(), &p))
	var out []string
	for _, c := range p.Items {
		out = append(out, c.ID)
	}
	return out
}

// Hearts kept in the app, added to a source that syncs them, are sent to its
// account and not taken off before the account has them.
func TestAddedAppHeartsAreSentAndKept(t *testing.T) {
	off := map[string]any{source.ConfigSyncFavorites: false}
	anonymous := map[string]any{source.ConfigAnonymous: true}
	for name, c := range map[string]struct {
		backup, mine source.Library
		sent         bool
	}{
		"sync off in the backup":      {account(libID, "subsonic", "me", off), account(hereID, "subsonic", "me", nil), true},
		"no account in the backup":    {account(libID, "ytmusic", "", anonymous), account(hereID, "ytmusic", "me", nil), true},
		"sync off here too":           {account(libID, "subsonic", "me", off), account(hereID, "subsonic", "me", off), false},
		"another account of the kind": {account(libID, "ytmusic", "me", off), account(hereID, "ytmusic", "kim", nil), false},
	} {
		t.Run(name, func(t *testing.T) {
			theirs, mine := newDirs(t), newDirs(t)
			setLibrary(t, theirs, c.backup, "a")
			setLibrary(t, mine, c.mine, "")

			restore(t, mine, create(t, theirs), map[string]string{"libraries": Add, "favorites": Add})
			listed(t, mine, hereID)

			assert.Equal(t, []string{"a"}, marked(t, mine))
			if c.sent {
				assert.Equal(t, []string{"a"}, waiting(t, mine))
			} else {
				assert.NoFileExists(t, mine.pendingPath())
			}
		})
	}
}

// What one account had listed isn't shown under another one.
func TestAnotherAccountsLikesStayOut(t *testing.T) {
	for name, here := range map[string]string{"added under another id": hereID, "the source here by id": libID} {
		t.Run(name, func(t *testing.T) {
			theirs, mine := newDirs(t), newDirs(t)
			setLibrary(t, theirs, account(libID, "ytmusic", "me", nil), "own")
			listed(t, theirs, libID, "own", "liked")
			// The server refused this heart: still that account's business.
			s, err := library.Open(ctx, filepath.Join(theirs.Data, "library.db"))
			require.NoError(t, err)
			on := true
			require.NoError(t, s.SetMark(ctx, libID, "track", "refused", &on, nil))
			require.NoError(t, s.Close())
			setLibrary(t, mine, account(here, "ytmusic", "kim", nil), "")
			write(t, theirs.pendingPath(), `{"version":1,"items":[{"library":"`+libID+`","kind":"track","id":"own","favorite":true}]}`)

			restore(t, mine, create(t, theirs), map[string]string{"libraries": Add, "favorites": Add})

			assert.Empty(t, marked(t, mine))
			assert.NoFileExists(t, mine.pendingPath())
		})
	}
}

// Adding the same backup again doesn't send what went out after the first time.
func TestAChangeIsTakenFromABackupOnce(t *testing.T) {
	theirs, mine := newDirs(t), newDirs(t)
	setLibrary(t, theirs, account(libID, "subsonic", "me", nil), "a")
	write(t, theirs.pendingPath(), `{"version":1,"items":[{"library":"`+libID+`","kind":"track","id":"a","favorite":true}]}`)
	setLibrary(t, mine, account(hereID, "subsonic", "me", nil), "")
	file := create(t, theirs)
	restore(t, mine, file, map[string]string{"libraries": Add, "favorites": Add})
	require.Equal(t, []string{"a"}, waiting(t, mine))
	require.NoError(t, os.Remove(mine.pendingPath()))

	restore(t, mine, file, map[string]string{"libraries": Add, "favorites": Add})

	assert.NoFileExists(t, mine.pendingPath())
}

// A playlist's cover taken from a track follows its source to its id here.
func TestACoverFollowsItsSource(t *testing.T) {
	theirs, mine := newDirs(t), newDirs(t)
	setLibrary(t, theirs, account(libID, "subsonic", "me", nil), "")
	p, err := playlists.Open(ctx, filepath.Join(theirs.Data, "playlists.db"))
	require.NoError(t, err)
	list, err := p.Create(ctx, "Mine", []source.Track{track("a")})
	require.NoError(t, err)
	require.NoError(t, p.SetCover(ctx, list.ID, playlists.Cover{Type: "art", Library: libID, ID: "a"}))
	require.NoError(t, p.Close())
	setLibrary(t, mine, account(hereID, "subsonic", "me", nil), "")
	addPlaylist(t, mine, "Other")

	restore(t, mine, create(t, theirs), map[string]string{"libraries": Add, "playlists": Add})

	assert.ElementsMatch(t, []string{`{"type":"auto"}`, `{"type":"art","library":"` + hereID + `","id":"a"}`},
		distinct(t, filepath.Join(mine.Data, "playlists.db"), "SELECT cover FROM playlists"))
}

// A source keeps the backup's id where the sources here go, and where the one
// it would become is in the backup itself.
func TestASourceKeepsItsOwnID(t *testing.T) {
	const second = "cccccccccccc"
	local := func(id, folder string) source.Library {
		return source.Library{ID: id, Kind: "local", Name: "Music", Enabled: true, Config: map[string]any{"folders": []any{folder}}}
	}
	for name, c := range map[string]struct {
		backup []source.Library
		mode   string
		want   []string
	}{
		"replacing":                 {[]source.Library{local(libID, "/music")}, Replace, []string{libID}},
		"the one here is in it too": {[]source.Library{local(hereID, "/other"), local(libID, "/music")}, Add, []string{libID, hereID}},
		"only one can become it":    {[]source.Library{local(libID, "/music"), local(second, "/music")}, Add, []string{hereID, second}},
	} {
		t.Run(name, func(t *testing.T) {
			theirs, mine := newDirs(t), newDirs(t)
			for _, l := range c.backup {
				setLibrary(t, theirs, l, "")
			}
			setLibrary(t, mine, local(hereID, "/music"), "")

			restore(t, mine, create(t, theirs), map[string]string{"libraries": c.mode})

			libs, _ := libraries(t, mine)
			var ids []string
			for _, l := range libs {
				ids = append(ids, l.ID)
			}
			assert.ElementsMatch(t, c.want, ids)
		})
	}
}
