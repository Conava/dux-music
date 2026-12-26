package legacy

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

type env struct {
	config, data, state, cache, run string
}

func setup(t *testing.T) env {
	t.Helper()
	root := t.TempDir()
	e := env{filepath.Join(root, "c"), filepath.Join(root, "d"), filepath.Join(root, "s"), filepath.Join(root, "k"), filepath.Join(root, "r")}
	t.Setenv("XDG_CONFIG_HOME", e.config)
	t.Setenv("XDG_DATA_HOME", e.data)
	t.Setenv("XDG_STATE_HOME", e.state)
	t.Setenv("XDG_CACHE_HOME", e.cache)
	t.Setenv("XDG_RUNTIME_DIR", e.run)
	require.NoError(t, os.MkdirAll(e.run, 0o700))
	return e
}

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestMigrateMovesDirsAndRewritesStoredPaths(t *testing.T) {
	e := setup(t)
	oldCache, newCache := filepath.Join(e.cache, "dplayer"), filepath.Join(e.cache, "dmusic")
	write(t, filepath.Join(e.config, "dplayer", "settings.json"), `{"a":1}`)
	write(t, filepath.Join(e.state, "dplayer", "player-state.json"), `{"cover":"`+oldCache+`/covers/x.jpg"}`)
	write(t, filepath.Join(oldCache, "tracks", "ab", "t.opus"), "audio")

	dbPath := filepath.Join(e.data, "dplayer", "library.db")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o700))
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE albums (id TEXT, cover TEXT, n INTEGER); INSERT INTO albums VALUES ('a', '` + oldCache + `/covers/x.jpg', 7), ('b', '/music/b.jpg', 8)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	require.NoError(t, MigrateDirs("dplayer", "dmusic", e.run))

	for _, base := range []string{e.config, e.data, e.state, e.cache} {
		assert.NoDirExists(t, filepath.Join(base, "dplayer"))
	}
	assert.Equal(t, `{"a":1}`, read(t, filepath.Join(e.config, "dmusic", "settings.json")))
	assert.Equal(t, `{"cover":"`+newCache+`/covers/x.jpg"}`, read(t, filepath.Join(e.state, "dmusic", "player-state.json")))
	assert.Equal(t, "audio", read(t, filepath.Join(newCache, "tracks", "ab", "t.opus")))

	db, err = sql.Open("sqlite", filepath.Join(e.data, "dmusic", "library.db"))
	require.NoError(t, err)
	defer db.Close()
	var a, b string
	var n int
	require.NoError(t, db.QueryRow(`SELECT cover, n FROM albums WHERE id = 'a'`).Scan(&a, &n))
	require.NoError(t, db.QueryRow(`SELECT cover FROM albums WHERE id = 'b'`).Scan(&b))
	assert.Equal(t, newCache+"/covers/x.jpg", a)
	assert.Equal(t, 7, n)
	assert.Equal(t, "/music/b.jpg", b)
}

func TestMigrateNeverTouchesAnExistingNewDir(t *testing.T) {
	e := setup(t)
	write(t, filepath.Join(e.config, "dplayer", "settings.json"), "old")
	write(t, filepath.Join(e.config, "dmusic", "settings.json"), "new")
	write(t, filepath.Join(e.data, "dplayer", "library.db"), "old")

	require.NoError(t, MigrateDirs("dplayer", "dmusic", e.run))

	assert.Equal(t, "new", read(t, filepath.Join(e.config, "dmusic", "settings.json")))
	assert.Equal(t, "old", read(t, filepath.Join(e.config, "dplayer", "settings.json")))
	assert.Equal(t, "old", read(t, filepath.Join(e.data, "dmusic", "library.db")))
}

func TestMigrateRefusesWhileTheOldDaemonRuns(t *testing.T) {
	e := setup(t)
	write(t, filepath.Join(e.data, "dplayer", "library.db"), "old")
	lock, err := os.OpenFile(filepath.Join(e.run, "dplayer.daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	require.NoError(t, err)
	defer lock.Close()
	require.NoError(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))

	err = MigrateDirs("dplayer", "dmusic", e.run)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "still running")
	assert.Equal(t, "old", read(t, filepath.Join(e.data, "dplayer", "library.db")))
	for _, base := range []string{e.config, e.data, e.state, e.cache} {
		assert.NoDirExists(t, filepath.Join(base, "dmusic"))
	}
}

func TestMigrateWithNothingToMoveCreatesNothing(t *testing.T) {
	e := setup(t)
	require.NoError(t, MigrateDirs("dplayer", "dmusic", e.run))
	for _, base := range []string{e.config, e.data, e.state, e.cache} {
		assert.NoDirExists(t, filepath.Join(base, "dmusic"))
	}
}

func TestMigrateFailureIsAnError(t *testing.T) {
	e := setup(t)
	write(t, filepath.Join(e.config, "dplayer", "settings.json"), "old")
	require.NoError(t, os.Chmod(e.config, 0o500))
	defer os.Chmod(e.config, 0o700)
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}

	err := MigrateDirs("dplayer", "dmusic", e.run)

	require.Error(t, err)
	assert.Equal(t, "old", read(t, filepath.Join(e.config, "dplayer", "settings.json")))
}

func TestMigrateConcurrentCallersMoveOnce(t *testing.T) {
	e := setup(t)
	write(t, filepath.Join(e.data, "dplayer", "library.db"), "old")
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = MigrateDirs("dplayer", "dmusic", e.run)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		assert.NoError(t, err)
	}
	assert.Equal(t, "old", read(t, filepath.Join(e.data, "dmusic", "library.db")))
}

func seedDB(t *testing.T, path, value string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE tracks (path TEXT); INSERT INTO tracks VALUES ('` + value + `')`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
}

func dbValue(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	var v string
	require.NoError(t, db.QueryRow(`SELECT path FROM tracks`).Scan(&v))
	return v
}

func TestMigrateFailedRewriteMovesNothingAndTheNextStartRetries(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	e := setup(t)
	idx := filepath.Join(e.cache, "dplayer", "tracks", "index.db")
	seedDB(t, idx, filepath.Join(e.cache, "dplayer", "tracks", "a.opus"))
	write(t, filepath.Join(e.config, "dplayer", "settings.json"), `{"a":1}`)
	require.NoError(t, os.Chmod(idx, 0o400))

	err := MigrateDirs("dplayer", "dmusic", e.run)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "index.db")
	for _, base := range []string{e.config, e.cache} {
		assert.DirExists(t, filepath.Join(base, "dplayer"))
		assert.NoDirExists(t, filepath.Join(base, "dmusic"))
	}

	require.NoError(t, os.Chmod(idx, 0o600))
	require.NoError(t, MigrateDirs("dplayer", "dmusic", e.run))
	assert.Equal(t, filepath.Join(e.cache, "dmusic", "tracks", "a.opus"), dbValue(t, filepath.Join(e.cache, "dmusic", "tracks", "index.db")))
}

func TestMigrateAfterAPartialMoveFixesTheStoredPaths(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	e := setup(t)
	seedDB(t, filepath.Join(e.data, "dplayer", "library.db"), filepath.Join(e.state, "dplayer", "x.png"))
	write(t, filepath.Join(e.state, "dplayer", "player-state.json"), `{"p":"`+e.data+`/dplayer/y"}`)
	require.NoError(t, os.Chmod(e.state, 0o500))
	defer os.Chmod(e.state, 0o700)

	require.Error(t, MigrateDirs("dplayer", "dmusic", e.run))
	assert.DirExists(t, filepath.Join(e.data, "dmusic"))
	assert.DirExists(t, filepath.Join(e.state, "dplayer"))

	require.NoError(t, os.Chmod(e.state, 0o700))
	require.NoError(t, MigrateDirs("dplayer", "dmusic", e.run))
	assert.Equal(t, filepath.Join(e.state, "dmusic", "x.png"), dbValue(t, filepath.Join(e.data, "dmusic", "library.db")))
	assert.Equal(t, `{"p":"`+e.data+`/dmusic/y"}`, read(t, filepath.Join(e.state, "dmusic", "player-state.json")))
}

func TestMigrateRewritesInsideASymlinkedOldDir(t *testing.T) {
	e := setup(t)
	target := filepath.Join(t.TempDir(), "dotfiles", "dplayer")
	write(t, filepath.Join(target, "settings.json"), `{"c":"`+e.cache+`/dplayer/c.jpg"}`)
	require.NoError(t, os.MkdirAll(e.config, 0o700))
	require.NoError(t, os.Symlink(target, filepath.Join(e.config, "dplayer")))
	write(t, filepath.Join(e.cache, "dplayer", "c.jpg"), "img")

	require.NoError(t, MigrateDirs("dplayer", "dmusic", e.run))

	info, err := os.Lstat(filepath.Join(e.config, "dmusic"))
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink)
	assert.Equal(t, `{"c":"`+e.cache+`/dmusic/c.jpg"}`, read(t, filepath.Join(e.config, "dmusic", "settings.json")))
}

func TestMigrateSkipsFilesThatAreNotWhatTheirNameSays(t *testing.T) {
	e := setup(t)
	bad := `not json ` + e.cache + `/dplayer/x`
	write(t, filepath.Join(e.config, "dplayer", "broken.json"), bad)
	write(t, filepath.Join(e.config, "dplayer", "junk.db"), "plain text")
	write(t, filepath.Join(e.cache, "dplayer", "keep"), "k")
	huge := filepath.Join(e.config, "dplayer", "huge.json")
	write(t, huge, bad)
	require.NoError(t, os.Truncate(huge, maxJSON+1))

	require.NoError(t, MigrateDirs("dplayer", "dmusic", e.run))

	assert.Equal(t, bad, read(t, filepath.Join(e.config, "dmusic", "broken.json")))
	assert.Equal(t, "plain text", read(t, filepath.Join(e.config, "dmusic", "junk.db")))
	info, err := os.Stat(filepath.Join(e.config, "dmusic", "huge.json"))
	require.NoError(t, err)
	assert.EqualValues(t, maxJSON+1, info.Size())
}
