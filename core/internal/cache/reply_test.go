package cache

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

const (
	jsonGone = `{"subsonic-response":{"status":"failed","version":"1.16.1","type":"navidrome","serverVersion":"0.64.2 (10114574)","openSubsonic":true,"error":{"code":0,"message":"Internal Server Error: open /music/Artist/Song.mp3: no such file or directory"}}}`
	xmlGone  = `<?xml version="1.0"?><subsonic-response status="failed" version="1.16.1"><error code="0" message="open /music/a.mp3: no such file or directory"/></subsonic-response>`
)

// flac is what the server streams when it is well.
var flac = "fLaC\x00\x00\x00\x22" + strings.Repeat("\x00\x10", 40)

// navidrome is a cache over a real Subsonic source. reply is what stream
// answers, indexes what getIndexes does.
func navidrome(t *testing.T, reply, contentType, indexes *string, streamed ...func()) (*Cache, *library.Manager, string) {
	t.Helper()
	ctx := context.Background()
	const ok = `{"subsonic-response":{"status":"ok","version":"1.16.1"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/stream":
			for _, told := range streamed {
				if told != nil {
					told()
				}
			}
			w.Header().Set("Content-Type", *contentType)
			_, _ = io.WriteString(w, *reply)
		case "/rest/getIndexes":
			_, _ = io.WriteString(w, *indexes)
		case "/rest/getSong":
			_, _ = fmt.Fprintf(w, `{"subsonic-response":{"status":"ok","song":{"id":%q,"title":"Song","suffix":"mp3"}}}`, r.FormValue("id"))
		default:
			_, _ = io.WriteString(w, ok)
		}
	}))
	t.Cleanup(srv.Close)
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	m := library.NewManager(store, source.Registry{subsonic.Kind: subsonic.Factory}, source.Env{Secrets: password{}, CacheDir: t.TempDir()})
	t.Cleanup(m.Close)
	lib, err := m.Add(ctx, subsonic.Kind, "Navidrome", map[string]any{"url": srv.URL, "username": "demo"}, map[string]string{"password": "x"})
	require.NoError(t, err)
	storeSong(t, store, lib.ID)
	c, err := Open(ctx, Config{Dir: t.TempDir(), ConfigDir: t.TempDir(), Libraries: m})
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	m.SetOffline(c)
	c.pause = 0
	return c, m, lib.ID
}

// storeSong gives a library the song that makes an empty index its server's loss.
func storeSong(t *testing.T, store *library.Store, lib string) {
	t.Helper()
	b := store.BeginCatalog(lib, 1, 1<<40)
	require.NoError(t, b.PutServerTrack(context.Background(), source.Track{Library: lib, ID: "s1", Title: "Song"}, false))
	_, err := b.Finish(context.Background())
	require.NoError(t, err)
}

type password struct{ noSecrets }

func (password) Get(string, string) (string, error) { return "x", nil }

const (
	someMusic = `{"subsonic-response":{"status":"ok","indexes":{"lastModified":1,"index":[{"name":"A","artist":[{"id":"ar","name":"A"}]}]}}}`
	noMusic   = `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Library not found or empty"}}}`
)

func TestAnErrorAnswerIsNeverStoredAsASong(t *testing.T) {
	for name, c := range map[string]struct {
		reply, contentType, indexes string
		code                        string
	}{
		"JSON, file gone":    {jsonGone, "application/json", someMusic, source.ErrFileMissing.Code},
		"XML, file gone":     {xmlGone, "application/xml", someMusic, source.ErrFileMissing.Code},
		"JSON, library gone": {jsonGone, "application/json", noMusic, source.ErrNoMusic.Code},
		"XML, library gone":  {xmlGone, "text/xml", noMusic, source.ErrNoMusic.Code},
		"a proxy's page":     {"<!DOCTYPE html><p>oops</p>", "text/html", someMusic, ""},
		"nothing at all":     {"", "audio/flac", someMusic, ""},
	} {
		t.Run(name, func(t *testing.T) {
			cache, _, lib := navidrome(t, &c.reply, &c.contentType, &c.indexes)
			ref := source.Ref{Library: lib, ID: "s1"}

			err := cache.fetch(context.Background(), job{track: source.Track{Library: lib, ID: "s1", Title: "Song"}})

			require.Error(t, err)
			assert.Equal(t, c.code, source.CodeOf(err, ""))
			assert.True(t, passing(err), "tried again later: %v", err)
			assert.NotContains(t, err.Error(), "/music")
			has, _ := cache.Has(context.Background(), ref)
			assert.False(t, has)
			files, err := filepath.Glob(filepath.Join(cache.cfg.Dir, "????????", "*"))
			require.NoError(t, err)
			assert.Empty(t, files)
		})
	}
}

func TestAudioUnderAWrongTypeIsStored(t *testing.T) {
	for _, contentType := range []string{"text/plain", ""} {
		reply, indexes := flac, someMusic
		cache, _, lib := navidrome(t, &reply, &contentType, &indexes)

		require.NoError(t, cache.fetch(context.Background(), job{track: source.Track{Library: lib, ID: "s1"}}))

		st, ok := cache.Cached(context.Background(), source.Ref{Library: lib, ID: "s1"})
		require.True(t, ok, contentType)
		data, err := os.ReadFile(st.URL)
		require.NoError(t, err)
		assert.Equal(t, flac, string(data))
	}
}

// storeOld puts a copy with these bytes into the index, as an earlier version did.
func storeOld(t *testing.T, c *Cache, ref source.Ref, file, data string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(data), 0o600))
	_, err := c.db.Exec("INSERT INTO entries (library_id, id, file, size, added, used, track) VALUES (?, ?, ?, ?, 0, 0, '{}')",
		ref.Library, ref.ID, file, len(data))
	require.NoError(t, err)
}

func TestABrokenCopyGoesAwayAndTheSongPlaysFromItsStream(t *testing.T) {
	reply, contentType, indexes := flac, "audio/flac", someMusic
	c, m, lib := navidrome(t, &reply, &contentType, &indexes)
	ref := source.Ref{Library: lib, ID: "s1"}
	file := filepath.Join(c.cfg.Dir, "0a0a0a0a", "copy")
	storeOld(t, c, ref, file, jsonGone)

	st, err := m.Stream(context.Background(), ref)

	require.NoError(t, err)
	assert.Contains(t, st.URL, "/rest/stream")
	assert.NoFileExists(t, file)
	has, _ := c.Has(context.Background(), ref)
	assert.False(t, has)
}

func TestCopiesStoredBeforeAreFoundAtTheStart(t *testing.T) {
	reply, contentType, indexes := flac, "audio/flac", someMusic
	c, _, lib := navidrome(t, &reply, &contentType, &indexes)
	bad := filepath.Join(c.cfg.Dir, "0a0a0a0a", "bad")
	good := filepath.Join(c.cfg.Dir, "0a0a0a0a", "good")
	empty := filepath.Join(c.cfg.Dir, "0a0a0a0a", "empty")
	mine := filepath.Join(t.TempDir(), "mine.mp3")
	storeOld(t, c, source.Ref{Library: lib, ID: "bad"}, bad, xmlGone)
	storeOld(t, c, source.Ref{Library: lib, ID: "good"}, good, "some bytes no decoder knows\x00\x01")
	storeOld(t, c, source.Ref{Library: lib, ID: "empty"}, empty, "")
	storeOld(t, c, source.Ref{Library: lib, ID: "mine"}, mine, jsonGone)

	c.Start()

	assert.Eventually(t, func() bool {
		_, errBad := os.Stat(bad)
		_, errEmpty := os.Stat(empty)
		return errBad != nil && errEmpty != nil
	}, 5*time.Second, 10*time.Millisecond)
	assert.FileExists(t, good, "a format nothing decodes is no reason")
	assert.FileExists(t, mine, "only the cache's own files are deleted")
	_, ok := c.Cached(context.Background(), source.Ref{Library: lib, ID: "mine"})
	assert.True(t, ok)
	assert.FileExists(t, mine)
}

// songs is n tracks of a library.
func songs(lib string, n int) (out []source.Track) {
	for i := range n {
		out = append(out, source.Track{Library: lib, ID: fmt.Sprint("s", i), Title: "Song"})
	}
	return out
}

func (c *Cache) failedAhead(tracks []source.Track) (failed int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range tracks {
		if b := c.pre.buf[t.Ref()]; b != nil && b.failed {
			failed++
		}
	}
	return failed
}

// A drive that isn't mounted under an intact index fails for every song.
func TestSongsWithoutAFileAreNotAllAskedFor(t *testing.T) {
	for name, start := range map[string]func(c *Cache, tracks []source.Track){
		"downloads": func(c *Cache, tracks []source.Track) {
			c.Spawn(func() { c.run(c.ctx) })
			c.mu.Lock()
			for _, t := range tracks {
				c.wanted[t.Ref()] = true
			}
			c.mu.Unlock()
			c.enqueue(tracks, true)
		},
		"prefetch": func(c *Cache, tracks []source.Track) {
			c.Spawn(func() { c.runPrefetch(c.ctx) })
			c.setWindow(context.Background(), nil, tracks, nil, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			reply, contentType, indexes := jsonGone, "application/json", someMusic
			var asked atomic.Int32
			c, m, lib := navidrome(t, &reply, &contentType, &indexes, func() { asked.Add(1) })
			c.poll = time.Millisecond

			start(c, songs(lib, 12))

			require.Eventually(t, func() bool { return asked.Load() >= 5 }, testenv.Wait, time.Millisecond)
			assert.Never(t, func() bool { return asked.Load() > 5 }, 200*time.Millisecond, time.Millisecond)
			list, err := m.List(context.Background())
			require.NoError(t, err)
			assert.Empty(t, list[0].NoticeCodes, "the server still lists its music")
		})
	}
}

// Once the server is back, the songs given up for it are cached ahead again as
// their turn comes.
func TestSongsPassedOverAreCachedAheadAfterARecovery(t *testing.T) {
	reply, contentType, indexes := jsonGone, "application/json", noMusic
	c, _, lib := navidrome(t, &reply, &contentType, &indexes, nil)
	tracks := songs(lib, 3)
	c.Spawn(func() { c.runPrefetch(c.ctx) })
	c.setWindow(context.Background(), nil, tracks, nil, false)
	require.Eventually(t, func() bool { return c.failedAhead(tracks) == 3 }, testenv.Wait, time.Millisecond)

	// Nothing is being asked for any more, so the answers can change.
	reply, contentType = flac, "audio/flac"
	for i := 1; i < 3; i++ {
		c.setWindow(context.Background(), nil, tracks[i:], nil, false)
		assert.Eventually(t, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.pre.buf[tracks[i].Ref()].ready
		}, testenv.Wait, time.Millisecond, "song %d", i)
	}
}

// The song may be fetched again between the look at a broken copy and its
// removal.
func TestACopyStoredAnewIsNotRemovedAsTheBrokenOneItReplaced(t *testing.T) {
	reply, contentType, indexes := flac, "audio/flac", someMusic
	c, _, lib := navidrome(t, &reply, &contentType, &indexes)
	ref := source.Ref{Library: lib, ID: "s1"}
	file := filepath.Join(c.cfg.Dir, "0a0a0a0a", "copy")
	storeOld(t, c, ref, file, jsonGone)

	c.exMu.Lock() // store holds it
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.removeBroken(context.Background(), ref, file)
	}()
	time.Sleep(100 * time.Millisecond)
	require.NoError(t, os.WriteFile(file, []byte(flac), 0o600))
	c.exMu.Unlock()
	<-done

	assert.FileExists(t, file)
	has, _ := c.Has(context.Background(), ref)
	assert.True(t, has)
}

// The hold for a row of dead songs is for what runs by itself. A download
// picked by hand starts at once, and any stream that works ends the hold.
func TestAHoldForDeadSongsGivesWay(t *testing.T) {
	for name, c := range map[string]struct {
		then func(c *Cache, lib string)
		held bool
	}{
		"a download by hand": {func(c *Cache, lib string) {
			c.Spawn(func() { c.run(c.ctx) })
			require.NoError(t, c.Keep(context.Background(), []source.Ref{{Library: lib, ID: "hand"}}, true))
		}, true},
		"a stream that works": {func(c *Cache, lib string) {
			c.Loaded(context.Background(), player.Loaded{Track: source.Track{Library: lib, ID: "played"}, Whole: true})
			c.setWindow(context.Background(), nil, songs(lib, 12)[7:], nil, false)
		}, false},
		"the server back from away": {func(c *Cache, lib string) {
			c.LibrariesChanged(context.Background())
			c.setWindow(context.Background(), nil, songs(lib, 12)[7:], nil, false)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			reply, contentType, indexes := jsonGone, "application/json", someMusic
			var asked atomic.Int32
			cache, _, lib := navidrome(t, &reply, &contentType, &indexes, func() { asked.Add(1) })
			cache.poll = time.Millisecond
			cache.Spawn(func() { cache.runPrefetch(cache.ctx) })
			cache.setWindow(context.Background(), nil, songs(lib, 12), nil, false)
			require.Eventually(t, func() bool { return cache.board.MissingHeld(lib) }, testenv.Wait, time.Millisecond)
			require.Equal(t, int32(5), asked.Load())

			c.then(cache, lib)

			assert.Eventually(t, func() bool { return asked.Load() > 5 }, 2*time.Second, time.Millisecond)
			if c.held {
				assert.True(t, cache.board.MissingHeld(lib), "what runs by itself still waits")
			}
		})
	}
}

// An index that lists music again ends the hold too.
func TestAServerWithItsMusicBackEndsTheHoldForDeadSongs(t *testing.T) {
	reply, contentType, indexes := jsonGone, "application/json", noMusic
	c, m, lib := navidrome(t, &reply, &contentType, &indexes)
	ctx := context.Background()
	require.Error(t, c.fetch(ctx, job{track: source.Track{Library: lib, ID: "s1"}}))
	c.LibrariesChanged(ctx)
	for i := range 5 {
		c.board.Tried(source.Ref{Library: lib, ID: fmt.Sprint(i)}, source.ErrFileMissing)
	}
	c.LibrariesChanged(ctx)
	require.True(t, c.board.MissingHeld(lib), "still empty")

	indexes = someMusic
	src, err := m.Get(lib)
	require.NoError(t, err)
	_, _, err = src.(source.CatalogSync).CatalogChanged(ctx, "")
	require.NoError(t, err)
	c.LibrariesChanged(ctx)

	assert.False(t, c.board.MissingHeld(lib))
}
