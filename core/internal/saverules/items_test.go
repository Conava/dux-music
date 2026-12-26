package saverules

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/holdoff"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
	"github.com/Conava/dux-music/core/internal/transfer"
)

type stored interface {
	source.Source
	source.Pinger
	source.Browser
}

// server is a library that hands out its own files.
type server struct {
	stored
	f *fake
}

func (s *server) OriginalFileURL(_ context.Context, id string) (string, string, error) {
	s.f.cat.mu.Lock()
	defer s.f.cat.mu.Unlock()
	s.f.cat.asked++
	return s.f.cat.url + "/original/" + id, s.f.cat.suffixes[id], s.f.cat.refuseAll
}

func (s *server) Playlists(context.Context) ([]source.Playlist, error) { return nil, nil }
func (s *server) Playlist(_ context.Context, id string) (source.Playlist, error) {
	s.f.cat.mu.Lock()
	defer s.f.cat.mu.Unlock()
	if s.f.cat.albumErr != nil {
		return source.Playlist{}, s.f.cat.albumErr
	}
	if s.f.cat.bad[id] || s.f.cat.down {
		return source.Playlist{}, reply(http.StatusBadGateway)
	}
	return source.Playlist{Name: "List " + id, Tracks: s.f.cat.list(s.f.cat.albums[id])}, nil
}

// syncing is a server whose catalog is synced.
type syncing struct{ *server }

func (syncing) CatalogChanged(context.Context, string) (bool, string, error) { return false, "x", nil }
func (syncing) CatalogBusy(context.Context) bool                             { return false }

type service interface {
	source.Source
	source.Pinger
	source.FormatStream
	source.StreamGate
}

// online is a service used without an account: a catalog and nothing saved.
type online struct {
	service
	f *fake
}

func (o *online) CatalogSearch(context.Context, string, int) (source.CatalogResult, error) {
	return source.CatalogResult{}, nil
}
func (o *online) CatalogAlbum(ctx context.Context, id string) (source.Album, error) {
	return o.f.Album(ctx, id)
}
func (o *online) ArtistSongsLimited(string) bool { return o.f.cat.limited }
func (o *online) CatalogArtist(_ context.Context, id string) (source.ArtistPage, error) {
	o.f.cat.mu.Lock()
	defer o.f.cat.mu.Unlock()
	o.f.cat.listedAt = append(o.f.cat.listedAt, time.Now())
	return source.ArtistPage{Artist: source.Artist{ID: id, Name: "Singer"}, SongsID: "songs"}, nil
}
func (o *online) CatalogArtistAlbums(context.Context, string, string) ([]source.Album, error) {
	return nil, nil
}
func (o *online) CatalogPlaylist(ctx context.Context, id string) (source.Playlist, error) {
	a, err := o.f.Album(ctx, id)
	return source.Playlist{Name: "List " + id, Tracks: a.Tracks}, err
}
func (o *online) CatalogArtistSongs(context.Context, string, string, int, int) ([]source.Track, int, error) {
	o.f.cat.mu.Lock()
	defer o.f.cat.mu.Unlock()
	o.f.cat.listedAt = append(o.f.cat.listedAt, time.Now())
	return o.f.cat.list(o.f.cat.songs), -1, nil
}

func (e *env) add(t *testing.T, kind string) string {
	t.Helper()
	lib, err := e.r.cfg.Libraries.Add(context.Background(), kind, kind, map[string]any{}, nil)
	require.NoError(t, err)
	return lib.ID
}

func (c *catalog) set(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn()
}

func (e *env) state(t *testing.T, ref transfer.Ref) transfer.Item {
	t.Helper()
	st, err := e.r.State(context.Background(), []transfer.Ref{ref}, nil, true)
	require.NoError(t, err)
	return st.Items[0]
}

func (e *env) track(t *testing.T, lib, id string) transfer.Track {
	t.Helper()
	st, err := e.r.State(context.Background(), nil, []source.Ref{{Library: lib, ID: id}}, true)
	require.NoError(t, err)
	return st.Tracks[0]
}

func (e *env) reaches(t *testing.T, want transfer.Item) {
	t.Helper()
	require.EventuallyWithT(t, func(ct *assert.CollectT) { assert.Equal(ct, want, e.state(t, want.Ref)) }, testenv.Wait, 5*time.Millisecond)
}

const flacHead = "fLaC\x00\x00\x00\x22 its own tags and audio"

// A server's file arrives byte for byte, in the folder its names say and with
// the extension of what it is, whatever the server calls it.
func TestAServersTracksAreSavedAsTheOriginalFiles(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "server")
	files := map[string]struct{ body, suffix, name string }{
		"a": {flacHead, "flac", "01 One.flac"},
		"b": {"ID3\x04 x", "MP3", "02 Two.mp3"},
		"c": {"OggS x", "../../etc/opus", "03 Three.ogg"},
		"d": {"\x00\x00\x00\x20ftypM4A x", "mov,mp4,m4a", "04 Four.m4a"},
		"e": {"OggS y", ".opus", "05 Five.opus"},
		"f": {"fLaC y", "sh", "06 Six.flac"},
		"g": {"unknown", "wma", "07 Seven.wma"},
	}
	titles := strings.Fields("One Two Three Four Five Six Seven")
	e.cat.set(func() {
		e.cat.originals, e.cat.suffixes, e.cat.albums["A1"] = map[string][]byte{}, map[string]string{}, nil
		for i, id := range strings.Split("abcdefg", "") {
			e.cat.tracks[id] = track(id, titles[i], i+1)
			e.cat.originals[id], e.cat.suffixes[id] = []byte(files[id].body), files[id].suffix
			e.cat.albums["A1"] = append(e.cat.albums["A1"], id)
		}
	})
	e.r.pause = time.Minute // is for services that can refuse downloads
	ref := transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}
	_, err := e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.Len(t, e.files(t), len(files))
	for id, f := range files {
		got, err := os.ReadFile(filepath.Join(e.folder, "Band", "Record", f.name))
		if assert.NoError(t, err, id) {
			assert.Equal(t, f.body, string(got))
		}
	}
	assert.Equal(t, transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Done: 7, Total: 7, Folder: e.folder}, e.state(t, ref))
}

func TestWhatIsNoAudioIsNotSaved(t *testing.T) {
	for name, f := range map[string]struct{ body, suffix string }{
		"an error as JSON": {` {"subsonic-response":{"status":"failed"}}`, "mp3"},
		"an error as XML":  {"\xef\xbb\xbf<?xml version=\"1.0\"?>", "flac"},
		"another type":     {"#!/bin/sh", "sh"},
		"no type":          {"\x7fELF", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := fileType([]byte(f.body), f.suffix)
			assert.ErrorIs(t, err, errNoAudio)
		})
	}
}

// A server that went away holds its tracks up, however long that takes, and so
// does a refused sign-in, without the others asking.
func TestASaveWaitsForAServerThatIsAway(t *testing.T) {
	for name, tt := range map[string]struct {
		// fail breaks the server and returns what mends it.
		fail  func(c *catalog) func()
		code  string
		asked int
	}{
		"away": {func(c *catalog) func() {
			up := c.url
			c.url = "http://127.0.0.1:1"
			return func() { c.url = up }
		}, "noConnection", 0},
		"signed out": {func(c *catalog) func() {
			c.refuseAll = source.ErrSignInNeeded
			return func() { c.refuseAll = nil }
		}, "signInExpired", 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			lib := e.add(t, "server")
			e.originals()
			var mend func()
			e.cat.set(func() { mend = tt.fail(e.cat) })
			ref := transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}
			_, err := e.r.SaveItem(t.Context(), ref, e.folder)
			require.NoError(t, err)
			e.reaches(t, transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Waiting, Code: tt.code, Total: 3, Folder: e.folder})
			if tt.asked > 0 {
				assert.Equal(t, tt.asked, e.asked(), "the others don't ask")
			}
			e.cat.set(mend)
			e.r.board.Drop(lib)
			e.idle(t)
			assert.Len(t, e.files(t), 3)
		})
	}
}

func TestWithoutAnAccountEveryKindOfItemIsSaved(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "online")
	e.cat.set(func() { e.cat.songs, e.cat.albums["P"] = []string{"c"}, []string{"b"} })
	for _, tt := range []struct {
		kind, id, name, file string
		// limited is an artist with more songs than the service lists.
		limited bool
	}{
		{source.ItemAlbum, "A1", "Album A1", "Band/Record/01 One.opus", false},
		{source.ItemPlaylist, "P", "List P", "Band/Record/02 Two.opus", false},
		{source.ItemArtist, "R", "Singer", "Band/Record/03 Three.opus", true},
	} {
		e.folder = t.TempDir()
		e.cat.set(func() { e.cat.limited = tt.limited })
		ref := transfer.Ref{Library: lib, Kind: tt.kind, ID: tt.id}
		_, err := e.r.SaveItem(t.Context(), ref, e.folder)
		require.NoError(t, err)
		e.idle(t)
		assert.Contains(t, e.files(t), tt.file)
		it := e.state(t, ref)
		assert.Equal(t, []any{transfer.Done, tt.name, tt.limited}, []any{it.State, it.Name, it.Limited}, tt.kind)

		rules := t.TempDir()
		rule, err := e.r.AddRule(t.Context(), Rule{Library: lib, Kind: tt.kind, ItemID: tt.id, Folder: rules})
		require.NoError(t, err)
		e.idle(t)
		assert.FileExists(t, filepath.Join(rules, tt.file))
		list := e.r.Status().Rules
		assert.Equal(t, tt.name, list[len(list)-1].Name)
		require.NoError(t, e.r.RemoveRule(rule.ID))
	}
	_, err := e.r.SaveItem(t.Context(), transfer.Ref{Library: e.plain, Kind: source.ItemAlbum, ID: "A1"}, e.folder)
	assert.Error(t, err)
}

// No sync runs the rules of a library without an account, so time does.
func TestRulesOfALibraryThatNeverSyncsRunAgain(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "online")
	_, err := e.r.AddRule(t.Context(), Rule{Library: lib, Kind: KindPlaylist, ItemID: "A1", Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)
	now := time.Now()
	e.r.recheck(now)
	e.idle(t)
	require.Len(t, e.files(t), 3)
	require.NoError(t, os.Remove(filepath.Join(e.folder, "Band", "Record", "01 One.opus")))
	e.cat.set(func() {
		e.cat.tracks["d"] = track("d", "Four", 4)
		e.cat.albums["A1"] = append(e.cat.albums["A1"], "d")
	})
	e.r.recheck(now.Add(holdoff.RecheckEvery - time.Minute))
	e.idle(t)
	assert.Len(t, e.files(t), 2)

	e.cat.set(func() { e.cat.albumErr = context.DeadlineExceeded })
	e.r.recheck(now.Add(holdoff.RecheckEvery))
	e.idle(t)
	assert.Len(t, e.files(t), 2)
	e.cat.set(func() { e.cat.albumErr = nil })
	e.r.recheck(now.Add(holdoff.RecheckEvery + holdoff.RecheckTick))
	e.idle(t)
	assert.Len(t, e.files(t), 3, "the new track, and not the deleted one")
	assert.FileExists(t, filepath.Join(e.folder, "Band", "Record", "04 Four.opus"))
}

// Nobody gets an age-restricted track without an account: it is left out with
// its reason, the rest is saved and the run has no failure.
func TestATrackThatNeedsAnAccountIsSkipped(t *testing.T) {
	e := setup(t)
	lib := e.add(t, "online")
	e.cat.set(func() { e.cat.refused, e.cat.refusal = map[string]bool{"a": true}, source.ErrAgeRestricted })
	ref := transfer.Ref{Library: lib, Kind: source.ItemAlbum, ID: "A1"}
	_, err := e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.Equal(t, transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Done: 2, Total: 3, Folder: e.folder,
		Skipped: []transfer.Skip{{Code: "ageRestricted", Count: 1}}}, e.state(t, ref))
	assert.Equal(t, transfer.Track{Ref: source.Ref{Library: lib, ID: "a"}, State: transfer.Skipped, Code: "ageRestricted"}, e.track(t, lib, "a"))
	assert.Equal(t, map[string]any{"type": "done", "saved": 2, "failed": 0, "skipped": 1}, e.last())
	assert.NotContains(t, e.eventTypes(), "failed")

	// A rule leaves it alone until the user signs in.
	_, err = e.r.AddRule(t.Context(), Rule{Library: lib, Kind: KindAlbum, ItemID: "A1", Folder: e.folder})
	require.NoError(t, err)
	e.idle(t)
	asked := e.asked()
	e.r.LibraryScanned(lib)
	e.idle(t)
	assert.Equal(t, asked, e.asked())
	e.cat.set(func() { e.cat.refused = nil })
	e.r.SignedIn(lib)
	e.r.LibraryScanned(lib)
	e.idle(t)
	assert.Equal(t, transfer.Done, e.track(t, lib, "a").State)
	assert.Equal(t, 3, e.state(t, ref).Done)
}

func TestSavingByHandBringsADeletedFileBackAndARuleDoesNot(t *testing.T) {
	e := setup(t)
	rule := Rule{Library: e.lib, Kind: KindAlbum, ItemID: "A1", Folder: e.folder}
	_, err := e.r.AddRule(t.Context(), rule)
	require.NoError(t, err)
	e.idle(t)
	one := filepath.Join(e.folder, "Band", "Record", "01 One.opus")
	require.NoError(t, os.Remove(one))
	assert.Equal(t, transfer.Idle, e.track(t, e.lib, "a").State)
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	require.NoFileExists(t, one)

	ref := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}
	_, err = e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	e.idle(t)
	assert.FileExists(t, one)
	assert.Equal(t, []int{2, 1}, []int{e.hits("a"), e.hits("b")}, "only the deleted one")

	require.NoError(t, os.Remove(one))
	assert.Equal(t, transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Done: 2, Total: 3, Missing: 1, Folder: e.folder}, e.state(t, ref))
	// A pick that was stopped leaves the rule's word as it was.
	e.refuse(source.ErrBotCheck, time.Hour)
	_, err = e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	e.waitsFor(t, "botCheck")
	n, err := e.r.StopItem(t.Context(), ref)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	e.refuse(nil, 0)
	e.idle(t)
	e.r.LibraryScanned(e.lib)
	e.idle(t)
	assert.NoFileExists(t, one)
}

func TestAnItemIsShownFromStartToEnd(t *testing.T) {
	e := setup(t)
	e.r.notify.Every = 20 * time.Millisecond
	e.refuse(source.ErrBotCheck, time.Hour)
	ref := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}
	assert.Equal(t, transfer.Item{Ref: ref, State: transfer.Idle}, e.state(t, ref))
	_, err := e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	waits := transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Waiting, Code: "botCheck", Total: 3, Folder: e.folder}
	e.reaches(t, waits)
	require.Eventually(t, func() bool { return e.told(waits) }, testenv.Wait, time.Millisecond)
	assert.Equal(t, []transfer.Item{waits}, e.r.Status().Items)
	assert.Equal(t, transfer.Track{Ref: source.Ref{Library: e.lib, ID: "b"}, State: transfer.Pending, Code: "botCheck", Folder: e.folder}, e.track(t, e.lib, "b"))
	e.refuse(nil, 0)
	e.idle(t)
	done := transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Done: 3, Total: 3, Folder: e.folder}
	assert.Equal(t, done, e.state(t, ref))
	assert.Empty(t, e.r.Status().Items)
	assert.Equal(t, transfer.Track{Ref: source.Ref{Library: e.lib, ID: "b"}, State: transfer.Done, Folder: e.folder}, e.track(t, e.lib, "b"))
	assert.Equal(t, transfer.Idle, e.track(t, e.lib, "nobody").State)

	require.Eventually(t, func() bool { return e.told(done) }, testenv.Wait, time.Millisecond)
	data, err := json.Marshal(done)
	require.NoError(t, err)
	assert.JSONEq(t, `{"library":"`+e.lib+`","kind":"album","id":"A1","name":"Album A1","state":"done","done":3,"total":3,"folder":"`+e.folder+`"}`, string(data))
}

// told says whether an event carried it.
func (e *env) told(it transfer.Item) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range e.states {
		for _, got := range ev.Items {
			if assert.ObjectsAreEqual(it, got) {
				return true
			}
		}
	}
	return false
}

// Two albums and a single pick share track b: stopping one leaves what the
// others want. What is stopped while its service can't be reached is not
// asked for again.
func TestStoppingAnItemLeavesTheOthers(t *testing.T) {
	s := testenv.NewSteps(t)
	e := setup(t)
	e.cat.set(func() { e.cat.albums["A2"] = []string{"b", "d"}; e.cat.tracks["d"] = track("d", "Four", 4) })
	e.refuse(source.ErrBotCheck, time.Hour)
	one, two := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}, transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A2"}
	for _, ref := range []transfer.Ref{one, two} {
		_, err := e.r.SaveItem(t.Context(), ref, e.folder)
		require.NoError(t, err)
	}
	_, err := e.r.SaveTracks(t.Context(), []source.Ref{{Library: e.lib, ID: "c"}}, e.folder)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return e.state(t, one).Total == 3 && e.state(t, two).Total == 2 }, testenv.Wait, time.Millisecond)

	s.Step("stopping an album drops only what nothing else wants")
	n, err := e.r.StopItem(t.Context(), one)
	require.NoError(s, err)
	assert.Equal(s, 1, n, "a alone")
	assert.Equal(s, transfer.Idle, e.state(t, one).State)

	s.Step("stopping a track takes it out of every item")
	n, err = e.r.StopItem(t.Context(), transfer.Ref{Library: e.lib, Kind: source.ItemTrack, ID: "d"})
	require.NoError(s, err)
	assert.Equal(s, 1, n)
	assert.Equal(s, 1, e.state(t, two).Total)
	e.refuse(nil, 0)
	e.idle(t)
	assert.ElementsMatch(s, []string{"Band/Record/02 Two.opus", "Band/Record/03 Three.opus"}, e.files(t))
	assert.Equal(s, transfer.Done, e.state(t, two).State)

	s.Step("an item stopped before it was listed is not asked for again")
	asks := func() (n int) { e.cat.set(func() { n = e.cat.albumAsks }); return n }
	before := asks()
	e.cat.set(func() { e.cat.albumErr = heldError{source.ErrRateLimited} })
	e.folder = t.TempDir()
	_, err = e.r.SaveItem(t.Context(), one, e.folder)
	require.NoError(s, err)
	require.Eventually(s, func() bool { return asks() > before }, testenv.Wait, time.Millisecond)
	_, err = e.r.StopItem(t.Context(), one)
	require.NoError(s, err)
	e.idle(s.T)
	assert.Empty(s, e.files(s.T))
}

// The second folder takes over from the first.
func TestAnItemGoesToTheFolderPickedLast(t *testing.T) {
	e := setup(t)
	first := t.TempDir()
	e.refuse(source.ErrBotCheck, time.Hour)
	ref := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}
	for _, folder := range []string{first, e.folder} {
		_, err := e.r.SaveItem(t.Context(), ref, folder)
		require.NoError(t, err)
		e.reaches(t, transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Waiting, Code: "botCheck", Total: 3, Folder: folder})
	}
	e.refuse(nil, 0)
	e.idle(t)
	assert.Len(t, e.files(t), 3)
	left, err := os.ReadDir(first)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestAnItemSurvivesARestartBeforeItsTracksAreKnown(t *testing.T) {
	e := setup(t)
	e.cat.set(func() { e.cat.albumErr = heldError{source.ErrRateLimited} })
	ref := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}
	_, err := e.r.SaveItem(t.Context(), ref, e.folder)
	require.NoError(t, err)
	require.Eventually(t, func() bool { e.cat.mu.Lock(); defer e.cat.mu.Unlock(); return e.cat.albumAsks > 0 }, testenv.Wait, time.Millisecond)
	assert.Zero(t, e.state(t, ref).Total)
	e.cat.set(func() { e.cat.albumErr = nil })
	e.reopen(t)
	e.reaches(t, transfer.Item{Ref: ref, Name: "Album A1", State: transfer.Done, Done: 3, Total: 3, Folder: e.folder})

	e.cat.set(func() { e.cat.albumErr = source.ErrNotFound })
	gone := transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "gone"}
	_, err = e.r.SaveItem(t.Context(), gone, e.folder)
	require.NoError(t, err)
	e.reaches(t, transfer.Item{Ref: gone, State: transfer.Failed, Code: "notFound", Folder: e.folder})
}

func TestSaveLocation(t *testing.T) {
	e := setup(t)
	home := t.TempDir()
	for k, v := range map[string]string{"HOME": home, "XDG_CONFIG_HOME": home, "XDG_DOWNLOAD_DIR": ""} {
		t.Setenv(k, v)
	}
	assert.Equal(t, Location{LocationAsk, filepath.Join(home, "Downloads"), true}, e.r.Status().Location)
	require.NoError(t, os.WriteFile(filepath.Join(home, "user-dirs.dirs"), []byte("# x\nXDG_DOWNLOAD_DIR=\"$HOME/Geladen\"\n"), 0o600))
	assert.Equal(t, filepath.Join(home, "Geladen"), e.r.Status().Location.Folder)
	one := []source.Ref{{Library: e.lib, ID: "a"}}
	_, err := e.r.SaveTracks(t.Context(), one, "")
	assert.ErrorIs(t, err, ErrNoFolder)

	mode := LocationFolder
	require.NoError(t, os.WriteFile(filepath.Join(e.cfgDir, rulesFile), []byte(`{"later": 1}`), 0o600))
	e.reopen(t)
	_, err = e.r.SetLocation(&mode, nil)
	require.NoError(t, err)
	_, err = e.r.SaveTracks(t.Context(), one, "")
	assert.Equal(t, codeFolderGone, errCode(err), "nothing creates the folder")
	for _, bad := range []string{"relative", filepath.Join(home, "none"), filepath.Join(home, "user-dirs.dirs"), "/a\nb"} {
		_, err = e.r.SetLocation(nil, &bad)
		assert.Error(t, err, bad)
	}
	_, err = e.r.SetLocation(nil, &e.folder)
	require.NoError(t, err)
	e.reopen(t)
	assert.Equal(t, Location{LocationFolder, e.folder, false}, e.r.Status().Location)
	_, err = e.r.SaveItem(t.Context(), transfer.Ref{Library: e.lib, Kind: source.ItemAlbum, ID: "A1"}, "")
	require.NoError(t, err)
	e.idle(t)
	assert.Len(t, e.files(t), 3)

	empty := ""
	l, err := e.r.SetLocation(nil, &empty)
	require.NoError(t, err)
	assert.Equal(t, Location{LocationFolder, filepath.Join(home, "Geladen"), true}, l)
	data, err := os.ReadFile(filepath.Join(e.cfgDir, rulesFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"later": 1, "format": "opus", "location": "folder", "rules": []}`, string(data))
}

// A mode this version doesn't know asks, and stays in the file.
func TestAnUnknownSaveModeIsKept(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, rulesFile), []byte(`{"location": "perLibrary", "folder": 7}`), 0o600))
	f, err := readRules(dir)
	require.NoError(t, err)
	assert.Equal(t, LocationAsk, f.location().Mode)
	require.NoError(t, f.write(dir))
	data, err := os.ReadFile(filepath.Join(dir, rulesFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"location": "perLibrary", "folder": 7, "format": "opus", "rules": []}`, string(data))
}

func TestTheFolderOfASavedItem(t *testing.T) {
	e := setup(t)
	other := track("z", "Else", 1)
	other.AlbumArtist, other.Album = "Other", "Thing"
	e.cat.set(func() { e.cat.tracks["z"], e.cat.albums["P"] = other, []string{"a", "z"} })
	opened := ""
	e.r.cfg.OpenFolder = func(_ context.Context, dir string) error { opened = dir; return nil }
	ref := func(kind, id string) *transfer.Ref { return &transfer.Ref{Library: e.lib, Kind: kind, ID: id} }
	assert.Error(t, e.r.Open(t.Context(), ref(source.ItemAlbum, "A1")), "nothing is saved")
	for _, id := range []string{"A1", "P"} {
		_, err := e.r.SaveItem(t.Context(), *ref(source.ItemAlbum, id), e.folder)
		require.NoError(t, err)
	}
	e.idle(t)
	record := filepath.Join(e.folder, "Band", "Record")
	for _, tt := range []struct {
		ref  *transfer.Ref
		want string
	}{
		{ref(source.ItemAlbum, "A1"), record},
		{ref(source.ItemTrack, "z"), filepath.Join(e.folder, "Other", "Thing")},
		{ref(source.ItemAlbum, "P"), e.folder},
	} {
		require.NoError(t, e.r.Open(t.Context(), tt.ref))
		assert.Equal(t, tt.want, opened)
	}
	require.NoError(t, os.RemoveAll(record))
	require.NoError(t, e.r.Open(t.Context(), ref(source.ItemAlbum, "A1")))
	assert.Equal(t, filepath.Join(e.folder, "Band"), opened)
}

// The database of an earlier version keeps its picks and what was given up.
func TestAnOlderStateDatabaseIsTakenOver(t *testing.T) {
	e := setup(t)
	_, err := e.r.SaveTracks(t.Context(), []source.Ref{{Library: e.lib, ID: "a"}}, e.folder)
	require.NoError(t, err)
	e.idle(t)
	for _, q := range []string{"DROP TABLE item_tracks", "DROP TABLE items", "DROP TABLE skipped", "DROP INDEX saved_track", "ALTER TABLE pending DROP COLUMN picked",
		"INSERT INTO given_up (library, track) VALUES ('l', 'x')",
		"INSERT INTO pending (folder, mount, library, track) VALUES ('" + e.folder + "', '', '" + e.lib + "', 'b')"} {
		_, err := e.r.db.Exec(q)
		require.NoError(t, err, q)
	}
	for _, m := range migrations[3:] {
		_, err = e.r.db.Exec(m)
		require.NoError(t, err)
	}
	assert.Equal(t, transfer.Skipped, e.track(t, "l", "x").State)
	e.reopen(t)
	e.idle(t)
	assert.Len(t, e.files(t), 2)
}
