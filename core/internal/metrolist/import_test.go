package metrolist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
)

// service is a fake YouTube-like library with an account: links, playlists,
// likes, batches.
type service struct {
	lib     source.Library
	account []source.Playlist
	lists   map[string][]source.Track
	mu      sync.Mutex
	listErr error
	refuse  error
	favs    source.SearchResult
	asked   []string // playlists read
	// gate holds every request until it closes.
	gate     chan struct{}
	requests []string // one per request that names a single item
}

func (s *service) request() {
	s.mu.Lock()
	gate := s.gate
	s.mu.Unlock()
	if gate != nil {
		<-gate
	}
}

func (s *service) Library() source.Library { return s.lib }
func (s *service) Track(_ context.Context, id string) (source.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, id)
	return source.Track{}, errors.New("a request per track")
}
func (s *service) Ping(context.Context) (source.ServerInfo, error) { return source.ServerInfo{}, nil }
func (s *service) TracksByID(context.Context, []string) ([]source.Track, error) {
	s.request()
	return nil, nil
}
func (s *service) StreamURL(context.Context, string) (string, error) { return "", nil }
func (s *service) Close() error                                      { return nil }
func (s *service) LinkedCover(u string) (string, bool)               { return u, strings.HasPrefix(u, "https://") }
func (s *service) LinkedTrack(link string) (source.Track, bool) {
	id, ok := strings.CutPrefix(link, "https://music.youtube.com/watch?v=")
	return source.Track{ID: id, CoverID: "still"}, ok && len(id) == 11
}
func (s *service) Playlists(context.Context) ([]source.Playlist, error) {
	s.request()
	return s.account, s.listErr
}
func (s *service) Playlist(_ context.Context, id string) (source.Playlist, error) {
	s.request()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, id)
	tracks, ok := s.lists[id]
	if !ok {
		return source.Playlist{}, source.ErrNotFound
	}
	return source.Playlist{ID: id, Tracks: tracks}, nil
}
func (s *service) SetFavorite(context.Context, string, string, bool) error { return s.refuse }
func (s *service) Favorites(context.Context) (source.SearchResult, error) {
	s.request()
	return s.favs, s.listErr
}

type fakeHistory struct {
	listens []history.Imported
	marks   []history.ImportedMark
	err     error
}

func (h *fakeHistory) Import(_ context.Context, l []history.Imported, m []history.ImportedMark) (int, error) {
	h.listens, h.marks = l, m
	return len(l), h.err
}

type rig struct {
	imp     *Importer
	src     *service
	store   *playlists.Store
	history *fakeHistory
	dir     string // everything the app writes

	mu      sync.Mutex
	sent    []string // "kind:id" in the order it went out
	answers []error
	events  []map[string]any
}

func newRig(t testing.TB, libs ...source.Library) *rig {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := library.Open(ctx, filepath.Join(dir, "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	if libs == nil {
		libs = []source.Library{{ID: "yt", Name: "YouTube Music", Enabled: true}}
	}
	r := &rig{history: &fakeHistory{}, dir: dir, src: &service{}}
	for _, l := range libs {
		l.Kind = "fake"
		require.NoError(t, store.AddLibrary(ctx, l))
		r.src.lib = l
	}
	m := library.NewManager(store, source.Registry{"fake": func(source.Library, source.Env) (source.Source, error) { return r.src, nil }}, source.Env{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))
	r.store, err = playlists.Open(ctx, filepath.Join(dir, "playlists.db"))
	require.NoError(t, err)
	t.Cleanup(func() { r.store.Close() })
	publish := func(_ string, data any) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.events = append(r.events, data.(map[string]any))
	}
	tmp := filepath.Join(dir, "cache")
	require.NoError(t, os.Mkdir(tmp, 0o700))
	r.imp = &Importer{
		Libraries: m, Playlists: &playlists.Service{Store: r.store, Libraries: m, Publish: publish, Ctx: ctx},
		History: r.history.Import, Temp: tmp, Ctx: ctx, Location: time.UTC, NoLibrary: source.CodeError{Code: "needsYouTubeMusic", Message: "add one"},
		Favorite: func(_ context.Context, lib, kind, id string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.sent = append(r.sent, kind+":"+id)
			if len(r.answers) == 0 {
				return nil
			}
			err := r.answers[0]
			r.answers = r.answers[1:]
			return err
		},
	}
	t.Cleanup(r.imp.Wait)
	return r
}

func (r *rig) run(t testing.TB, path string) playlists.BackupSummary {
	t.Helper()
	sum, err := r.imp.Import(context.Background(), path)
	require.NoError(t, err)
	r.imp.Wait()
	return sum
}

func (r *rig) names(t *testing.T) map[string][]string {
	t.Helper()
	ctx := context.Background()
	list, err := r.store.List(ctx)
	require.NoError(t, err)
	out := map[string][]string{}
	for _, p := range list {
		full, err := r.store.Get(ctx, p.ID)
		require.NoError(t, err)
		out[p.Name] = []string{}
		for _, tr := range full.Tracks {
			out[p.Name] = append(out[p.Name], tr.ID)
		}
	}
	return out
}

func (r *rig) event(kind string) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e["type"] == kind {
			return e
		}
	}
	return nil
}

func (r *rig) notSent() int {
	n, _ := r.event("likesNotSent")["count"].(int)
	return n
}

func backupOf(t testing.TB, statements ...string) string {
	t.Helper()
	db, _ := database(t, schema72, false, statements...)
	return archive(t, entry{"song.db", db})
}

const songs = `INSERT INTO song (id, title, duration, thumbnailUrl, albumId, albumName, liked, likedDate, totalPlayTime) VALUES
	('aaaaaaaaaaa', 'One', 180, 'https://pic/one', 'MPREb_r', 'Record', 1, 1700000000000, 0),
	('bbbbbbbbbbb', 'Two', 90, NULL, NULL, NULL, 1, 1600000000000, 0),
	('ccccccccccc', 'Three', 60, NULL, NULL, NULL, 0, NULL, 0),
	('not-a-video-id-at-all', 'Odd', 60, NULL, NULL, NULL, 1, 1, 0)`

var artistsSQL = []string{
	`INSERT INTO artist (id, name, lastUpdateTime, bookmarkedAt) VALUES ('UCann', 'Ann', 0, 1650000000000), ('UCbob', 'Bob', 0, 1640000000000)`,
	`INSERT INTO song_artist_map (songId, artistId, position) VALUES ('aaaaaaaaaaa', 'UCann', 0)`,
	`INSERT INTO album (id, title, songCount, duration, lastUpdateTime, bookmarkedAt) VALUES ('MPREb_r', 'Record', 1, 0, 0, 1660000000000)`,
}

const saved = `UPDATE playlist SET bookmarkedAt = 1700000000000 WHERE browseId IS NOT NULL`

func TestImportPlaylists(t *testing.T) {
	r := newRig(t)
	r.src.account = []source.Playlist{{ID: "PLlisted", Name: "Kept in account"}}
	r.src.lists = map[string][]source.Track{
		"PLshell": {{ID: "zzzzzzzzzzz", Title: "Fetched"}},
		"PLpart":  {{ID: "aaaaaaaaaaa"}, {ID: "bbbbbbbbbbb"}},
	}
	path := backupOf(t, songs,
		`INSERT INTO playlist (id, name, browseId, remoteSongCount) VALUES ('local', 'Mix', NULL, NULL), ('listed', 'Kept', 'VLPLlisted', 1),
			('gone', 'Unlisted', 'PLgone', 1), ('shell', 'Shell', 'PLshell', 1), ('lost', 'Lost', 'PLlost', 3),
			('part', 'Partial', 'PLpart', 2), ('liked', 'Liked', 'LM', 1), ('empty', 'Empty', NULL, NULL), ('device', 'Device', NULL, NULL)`,
		`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES ('local', 'bbbbbbbbbbb', 0), ('local', 'aaaaaaaaaaa', 1),
			('listed', 'aaaaaaaaaaa', 0), ('gone', 'ccccccccccc', 0), ('part', 'aaaaaaaaaaa', 0), ('liked', 'aaaaaaaaaaa', 0),
			('device', 'onlyondevice', 0)`, saved)

	sum := r.run(t, path)
	assert.Equal(t, 2, sum.Playlists, "the backup's own")
	assert.Equal(t, 5, sum.Pending, "the account's, checked afterwards")
	assert.Equal(t, []string{"Device"}, sum.Unavailable)
	assert.Equal(t, map[string][]string{
		"Mix":      {"bbbbbbbbbbb", "aaaaaaaaaaa"},
		"Unlisted": {"ccccccccccc"},
		"Shell":    {"zzzzzzzzzzz"},
		"Partial":  {"aaaaaaaaaaa", "bbbbbbbbbbb"},
		"Empty":    {},
	}, r.names(t))
	assert.Equal(t, map[string]any{"type": "importedPlaylists", "added": 3, "unavailable": 1, "incomplete": 0}, r.event("importedPlaylists"))

	// A second import of the same backup adds nothing, and keeps an edit.
	list, err := r.store.List(context.Background())
	require.NoError(t, err)
	for _, p := range list {
		if p.Name == "Mix" || p.Name == "Partial" {
			_, err := r.store.Remove(context.Background(), p.ID, []int{0})
			require.NoError(t, err)
		}
	}
	sum = r.run(t, path)
	assert.Zero(t, sum.Playlists)
	assert.Equal(t, []string{"aaaaaaaaaaa"}, r.names(t)["Mix"])
	assert.Equal(t, []string{"bbbbbbbbbbb"}, r.names(t)["Partial"])
	assert.Len(t, r.names(t), 5)
}

// Without the account's list, an account playlist is taken from the backup
// rather than lost.
func TestImportPlaylistsSignedOut(t *testing.T) {
	r := newRig(t)
	r.src.listErr = source.ErrSignInNeeded
	r.run(t, backupOf(t, songs, `INSERT INTO playlist (id, name, browseId) VALUES ('a', 'Cloud', 'PLx')`,
		`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES ('a', 'aaaaaaaaaaa', 0)`, saved))
	assert.Equal(t, map[string][]string{"Cloud": {"aaaaaaaaaaa"}}, r.names(t))
}

// A playlist that couldn't be read whole is said to be, and filled up by a
// later import unless it was edited.
func TestImportCompletesAShortPlaylistLater(t *testing.T) {
	for name, tc := range map[string]struct {
		edit bool
		want []string
	}{"untouched": {false, []string{"aaaaaaaaaaa", "bbbbbbbbbbb"}}, "edited": {true, []string{"aaaaaaaaaaa", "aaaaaaaaaaa"}}} {
		r := newRig(t)
		path := backupOf(t, songs, `INSERT INTO playlist (id, name, browseId, remoteSongCount) VALUES ('a', 'Cloud', 'PLx', 2)`,
			`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES ('a', 'aaaaaaaaaaa', 0)`, saved)
		r.run(t, path)
		assert.Equal(t, 1, r.event("importedPlaylists")["incomplete"], name)
		if tc.edit {
			p := r.names(t)
			require.Len(t, p["Cloud"], 1, name)
			list, err := r.store.List(context.Background())
			require.NoError(t, err)
			require.NoError(t, r.store.Add(context.Background(), list[0].ID, []source.Track{{Library: "yt", ID: "aaaaaaaaaaa"}}, -1))
		}
		r.src.lists = map[string][]source.Track{"PLx": {{ID: "aaaaaaaaaaa"}, {ID: "bbbbbbbbbbb"}}}
		r.run(t, path)
		assert.Equal(t, tc.want, r.names(t)["Cloud"], name)
	}
}

// The reply waits for nothing of the service. A second backup is taken while
// the first one's background work runs, and its own waits for that.
func TestImportRepliesWithoutTheService(t *testing.T) {
	r := newRig(t)
	gate := make(chan struct{})
	r.src.gate = gate
	r.src.lists = map[string][]source.Track{"PLx": {{ID: "aaaaaaaaaaa"}, {ID: "bbbbbbbbbbb"}}}
	path := backupOf(t, append([]string{songs, `INSERT INTO playlist (id, name, browseId, remoteSongCount) VALUES ('a', 'Cloud', 'PLx', 2), ('l', 'Mine', NULL, NULL)`,
		`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES ('a', 'aaaaaaaaaaa', 0), ('l', 'aaaaaaaaaaa', 0)`,
		`INSERT INTO event (songId, timestamp, playTime) VALUES ('aaaaaaaaaaa', 1700000100000, 60000)`, saved}, artistsSQL...)...)
	sum, err := r.imp.Import(context.Background(), path)
	require.NoError(t, err)
	assert.Equal(t, []int{1, 1, 1, 3, 2}, []int{sum.Playlists, sum.Pending, sum.Plays, sum.Likes, sum.Follows})

	_, err = r.imp.Import(context.Background(), path)
	require.NoError(t, err)
	close(gate)
	r.imp.Wait()
	assert.Len(t, r.names(t), 2)
	assert.Equal(t, []string{"PLx"}, r.src.asked, "the second job sees what the first one added")
	assert.Nil(t, r.event("likesNotSent"))
}

// Background jobs send one after the other, and a shutdown drops those still
// waiting.
func TestImportQueuesBackgroundWork(t *testing.T) {
	for name, shutdown := range map[string]bool{"in turn": false, "shutdown": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.imp.Ctx = ctx
			release := make(chan struct{})
			var sent atomic.Int32
			r.imp.Favorite = func(ctx context.Context, _, _, _ string) error {
				if sent.Add(1) == 1 {
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				return ctx.Err()
			}
			path := backupOf(t, append([]string{songs}, artistsSQL...)...)
			for range 2 {
				_, err := r.imp.Import(context.Background(), path)
				require.NoError(t, err)
			}
			assert.Never(t, func() bool { return sent.Load() > 1 }, 50*time.Millisecond, time.Millisecond)
			if shutdown {
				cancel()
			} else {
				close(release)
			}
			r.imp.Wait()
			assert.Equal(t, map[bool]int32{false: 10, true: 1}[shutdown], sent.Load())
		})
	}
}

func TestImportRefusesTwoAtOnce(t *testing.T) {
	r := newRig(t)
	reading, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.imp.History = func(context.Context, []history.Imported, []history.ImportedMark) (int, error) {
		once.Do(func() { close(reading); <-release })
		return 0, nil
	}
	path := backupOf(t, songs, `INSERT INTO event (songId, timestamp, playTime) VALUES ('aaaaaaaaaaa', 1700000100000, 60000)`)
	first := make(chan error, 1)
	go func() {
		_, err := r.imp.Import(context.Background(), path)
		first <- err
	}()
	<-reading
	_, err := r.imp.Import(context.Background(), path)
	var code source.CodeError
	require.ErrorAs(t, err, &code)
	assert.Equal(t, "importRunning", code.Code)
	close(release)
	require.NoError(t, <-first)
}

// A liked item shows nowhere in the library unless its like went through.
func TestImportedLikesRefusedAreNotListed(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	store := r.imp.Libraries.Store()
	deps := likeDeps(t, r.imp.Libraries)
	shown := func() int {
		tracks, err := store.TracksByID(ctx, "yt", []string{"aaaaaaaaaaa", "bbbbbbbbbbb"})
		require.NoError(t, err)
		albums, err := store.Albums(ctx, "yt", "")
		require.NoError(t, err)
		return len(tracks) + len(albums)
	}
	r.src.refuse = errors.New("refused")
	r.imp.Favorite = func(ctx context.Context, lib, kind, id string) error {
		assert.Zero(t, shown(), "before the like of %s %s", kind, id)
		return ipc.SetFavorite(ctx, deps, lib, kind, id)
	}
	r.run(t, backupOf(t, songs, `INSERT INTO album (id, title, songCount, duration, lastUpdateTime, bookmarkedAt) VALUES ('MPREb_r', 'Record', 1, 0, 0, 1660000000000)`))
	assert.Positive(t, r.notSent())
	assert.Zero(t, shown())
}

func TestImportTracksAndHistory(t *testing.T) {
	r := newRig(t)
	idx, err := r.imp.Libraries.Store().Begin(context.Background(), "yt", 1)
	require.NoError(t, err)
	require.NoError(t, idx.PutTrack(context.Background(), library.IndexedTrack{Track: source.Track{Library: "yt", ID: "bbbbbbbbbbb", Title: "Indexed two"}}, ""))
	_, err = idx.Finish(context.Background())
	require.NoError(t, err)
	sum := r.run(t, backupOf(t, append([]string{songs,
		`INSERT INTO event (songId, timestamp, playTime, utcOffsetMinutes) VALUES ('aaaaaaaaaaa', 1700000100000, 60000, 60),
			('bbbbbbbbbbb', 1700000200000, 40000, 60), ('not-a-video-id-at-all', 1700000300000, 40000, 60), ('missing', 1700000300000, 40000, 60)`}, artistsSQL...)...))

	assert.Equal(t, 2, sum.Plays)
	assert.False(t, sum.PlaysFailed)
	require.Len(t, r.history.listens, 2)
	offset := 60
	assert.Equal(t, history.Imported{StartedAt: 1700000040, Offset: &offset, Heard: 60, Track: source.Track{Library: "yt", ID: "aaaaaaaaaaa", Title: "One",
		Artist: "Ann", ArtistID: "UCann", Artists: []source.ArtistRef{{ID: "UCann", Name: "Ann"}}, Album: "Record", AlbumID: "MPREb_r",
		Duration: 180, CoverID: "https://pic/one"}}, r.history.listens[0])
	assert.Equal(t, "Indexed two", r.history.listens[1].Track.Title, "the index is read where it has the song")
	assert.ElementsMatch(t, []history.ImportedMark{
		{At: 1700000000, Library: "yt", Kind: source.ItemTrack, ID: "aaaaaaaaaaa"}, {At: 1600000000, Library: "yt", Kind: source.ItemTrack, ID: "bbbbbbbbbbb"},
		{At: 1660000000, Library: "yt", Kind: source.ItemAlbum, ID: "MPREb_r"}, {At: 1650000000, Library: "yt", Kind: source.ItemArtist, ID: "UCann"}, {At: 1640000000, Library: "yt", Kind: source.ItemArtist, ID: "UCbob"},
	}, r.history.marks)

	r.history.err = errors.New("not available")
	sum = r.run(t, backupOf(t, songs, `INSERT INTO event (songId, timestamp, playTime) VALUES ('aaaaaaaaaaa', 1700000100000, 60000)`))
	assert.True(t, sum.PlaysFailed)
	assert.Zero(t, sum.Plays)
}

// Likes and follows go out one after the other, only the missing ones, the
// newest like last.
func TestImportLikes(t *testing.T) {
	path := func(t *testing.T) string { return backupOf(t, append([]string{songs}, artistsSQL...)...) }
	all := []string{"artist:UCbob", "artist:UCann", "album:MPREb_r", "track:bbbbbbbbbbb", "track:aaaaaaaaaaa"}
	for name, tc := range map[string]struct {
		favs    source.SearchResult
		answers []error
		listErr error
		sent    []string
		notSent int
	}{
		"all of them, oldest first": {sent: all},
		"only the missing ones": {favs: source.SearchResult{Tracks: []source.Track{{ID: "bbbbbbbbbbb"}},
			Artists: []source.Artist{{ID: "UCann"}}, Albums: []source.Album{{ID: "MPREb_r"}}}, sent: []string{"artist:UCbob", "track:aaaaaaaaaaa"}},
		"a refused sign-in stops":    {answers: []error{nil, source.ErrSignInNeeded}, sent: all[:2], notSent: 4},
		"a rate limit stops":         {answers: []error{source.ErrRateLimited}, sent: all[:1], notSent: 5},
		"no connection stops":        {answers: []error{fmt.Errorf("like: %w", source.ErrNoConnection)}, sent: all[:1], notSent: 5},
		"one refusal is passed over": {answers: []error{errors.New("no such song")}, sent: all, notSent: 1},
		"three in a row stop":        {answers: []error{errors.New("a"), errors.New("b"), errors.New("c")}, sent: all[:3], notSent: 5},
		"the list can't be read":     {listErr: source.ErrSignInNeeded, notSent: 5},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.src.favs, r.src.listErr, r.answers = tc.favs, tc.listErr, tc.answers
			sum := r.run(t, path(t))
			assert.Equal(t, 3, sum.Likes, "songs and albums")
			assert.Equal(t, 2, sum.Follows)
			assert.Equal(t, tc.sent, r.sent)
			assert.Equal(t, tc.notSent, r.notSent())
		})
	}
}

func TestImportPacesTheAccount(t *testing.T) {
	r := newRig(t)
	r.imp.Pause = 30 * time.Millisecond
	start := time.Now()
	r.run(t, backupOf(t, append([]string{songs}, artistsSQL...)...))
	assert.GreaterOrEqual(t, time.Since(start), 4*r.imp.Pause)
}

func TestImportNeedsALibrary(t *testing.T) {
	for name, libs := range map[string][]source.Library{"none": {}, "disabled": {{ID: "yt", Name: "Off"}}} {
		r := newRig(t, libs...)
		_, err := r.imp.Import(context.Background(), backupOf(t, songs))
		var code source.CodeError
		require.ErrorAs(t, err, &code, name)
		assert.Equal(t, "needsYouTubeMusic", code.Code, name)
		assert.Empty(t, r.names(t), name)
	}
}

// The hearts go through a real library: every one of them is listed, with
// sync off and on, and none asks the service about its item.
func TestImportedLikesAreListed(t *testing.T) {
	for name, sync := range map[string]bool{"sync favorites off": false, "sync favorites on": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, source.Library{ID: "yt", Name: "YouTube Music", Enabled: true,
				Config: map[string]any{source.ConfigSyncFavorites: sync}})
			deps := likeDeps(t, r.imp.Libraries)
			r.imp.Favorite = func(ctx context.Context, lib, kind, id string) error {
				return ipc.SetFavorite(ctx, deps, lib, kind, id)
			}
			path := backupOf(t, `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 299)
				INSERT INTO song (id, title, duration, liked, likedDate, totalPlayTime) SELECT printf('s%010d', i), 'Song ' || i, 100, 1, 1700000000000+i, 0 FROM n`,
				`INSERT INTO album (id, title, songCount, duration, lastUpdateTime, bookmarkedAt) VALUES ('MPREb_r', 'Record', 1, 0, 0, 1660000000000)`,
				`INSERT INTO artist (id, name, lastUpdateTime, bookmarkedAt) VALUES ('UCann', 'Ann', 0, 1650000000000)`)
			sum := r.run(t, path)
			assert.Equal(t, []int{301, 1, 0}, []int{sum.Likes, sum.Follows, r.notSent()})
			sum = r.run(t, path)
			assert.Equal(t, []int{0, 0}, []int{sum.Likes, sum.Follows}, "nothing left to add")
			// Ends what a heart may have started.
			r.imp.Libraries.Close()

			favs, err := r.imp.Libraries.Store().Favorites(context.Background(), "yt")
			require.NoError(t, err)
			assert.Len(t, favs.Tracks, 300)
			require.Len(t, favs.Albums, 1)
			assert.Equal(t, "Record", favs.Albums[0].Name)
			require.Len(t, favs.Artists, 1)
			assert.Equal(t, "Ann", favs.Artists[0].Name)
			assert.Empty(t, r.src.requests)
		})
	}
}

// likeDeps are what ipc.SetFavorite needs, over a real player.
func likeDeps(t *testing.T, libs *library.Manager) ipc.Deps {
	dir := t.TempDir()
	pl := player.New(player.Config{Binary: filepath.Join(dir, "no-mpv"), Socket: filepath.Join(dir, "mpv.sock"), Resolver: libs})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { pl.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return ipc.Deps{Bus: ipc.NewBus(), Libraries: libs, Player: pl, Ctx: ctx}
}

// Once the library no longer is what the import started with, nothing more
// goes to it.
func TestImportStopsWhenTheLibraryChanges(t *testing.T) {
	changes := map[string]func(context.Context, *library.Manager) error{
		"another account": func(ctx context.Context, m *library.Manager) error {
			_, err := m.Update(ctx, "yt", "", map[string]any{"username": "kim"}, nil)
			return err
		},
		"turned off": func(ctx context.Context, m *library.Manager) error { return m.SetEnabled(ctx, "yt", false) },
	}
	lib := source.Library{ID: "yt", Name: "YouTube Music", Enabled: true, Config: map[string]any{"username": "dani"}}
	for name, change := range changes {
		t.Run(name+" while liking", func(t *testing.T) {
			r := newRig(t, lib)
			sending := make(chan struct{})
			var sent atomic.Int32
			r.imp.Favorite = func(ctx context.Context, _, _, _ string) error {
				if sent.Add(1) == 1 {
					close(sending)
					<-ctx.Done()
				}
				return ctx.Err()
			}
			_, err := r.imp.Import(context.Background(), backupOf(t, append([]string{songs}, artistsSQL...)...))
			require.NoError(t, err)
			<-sending
			require.NoError(t, change(context.Background(), r.imp.Libraries))
			r.imp.Wait()
			assert.Equal(t, int32(1), sent.Load())
			assert.Equal(t, 5, r.notSent())
		})
		t.Run(name+" before the account playlists", func(t *testing.T) {
			r := newRig(t, lib)
			gate := make(chan struct{})
			r.src.gate = gate
			_, err := r.imp.Import(context.Background(), backupOf(t, songs, `INSERT INTO playlist (id, name, browseId) VALUES ('a', 'Cloud', 'PLx')`,
				`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES ('a', 'aaaaaaaaaaa', 0)`, saved))
			require.NoError(t, err)
			require.NoError(t, change(context.Background(), r.imp.Libraries))
			close(gate)
			r.imp.Wait()
			assert.Empty(t, r.names(t))
			assert.Empty(t, r.sent)
		})
	}
}

// A library with an account takes the backup over one without, whatever their names.
func TestImportPrefersTheLibraryWithAnAccount(t *testing.T) {
	ctx := context.Background()
	store, err := library.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "anon", Kind: "anonymous", Name: "A", Enabled: true}))
	require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "mine", Kind: "account", Name: "B", Enabled: true}))
	m := library.NewManager(store, source.Registry{
		"anonymous": func(l source.Library, _ source.Env) (source.Source, error) {
			s := &service{lib: l}
			return struct {
				source.Source
				source.Links
			}{s, s}, nil
		},
		"account": func(l source.Library, _ source.Env) (source.Source, error) { return &service{lib: l}, nil },
	}, source.Env{})
	t.Cleanup(m.Close)
	require.NoError(t, m.Load(ctx))

	target, err := (&Importer{Libraries: m}).target(ctx)
	require.NoError(t, err)
	assert.Equal(t, "mine", target.Library().ID)
}

// The account's cookie in the backup never leaves the read: not to the reply,
// a log, an event or a file.
func TestImportKeepsTheCookieToItself(t *testing.T) {
	const canary = "cookiecanary4242"
	var logged bytes.Buffer
	log.GetLogger().SetOutput(&logged)
	defer log.GetLogger().SetOutput(os.Stderr)

	r := newRig(t)
	db, _ := database(t, schema72, false, songs, `INSERT INTO playlist (id, name) VALUES ('p', 'P')`)
	cookie := []string{"innerTubeCookie", "SAPISID=" + canary, "visitorData", canary}
	for name, content := range map[string][]byte{
		// the cookie on both sides of the one setting that is read
		"fine":    settings("innerTubeCookie", canary, "likedSongsJson", "[]", "visitorData", canary),
		"damaged": append(settings(cookie...), []byte("}}")...)[:60],
		"wrong":   []byte(`{"entries":[{"key":"innerTubeCookie","value":"` + canary + `"},{"key":1}]}`),
	} {
		sum, err := r.imp.Import(context.Background(), archive(t, entry{"settings.json", content}, entry{"song.db", db}))
		r.imp.Wait()
		reply, _ := json.Marshal(sum)
		assert.NotContains(t, fmt.Sprint(string(reply), err, r.events), canary, name)
		if name == "fine" {
			assert.NoError(t, err)
		}
	}
	assert.NotContains(t, logged.String(), canary)
	require.NoError(t, filepath.WalkDir(r.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		assert.NotContains(t, string(data), canary, p)
		return err
	}))
	left, _ := os.ReadDir(r.imp.Temp)
	assert.Empty(t, left)
}

// A 50 MB backup with 100,000 plays.
func BenchmarkImportLarge(b *testing.B) {
	var sb []string
	sb = append(sb, `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 19999)
		INSERT INTO song (id, title, duration, thumbnailUrl, albumId, albumName, liked, likedDate, totalPlayTime)
		SELECT printf('s%010d', i), 'Song number ' || i, 200, 'https://pic/' || hex(randomblob(40)), 'MPREb_' || (i/10), 'Album ' || (i/10), i < 2000, 1700000000000+i, 0 FROM n`,
		`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 999)
		INSERT INTO artist (id, name, lastUpdateTime, bookmarkedAt) SELECT printf('UC%020d', i), 'Artist ' || i, 0, CASE WHEN i < 300 THEN 1700000000000 END FROM n`,
		`INSERT INTO song_artist_map SELECT id, printf('UC%020d', CAST(substr(id, 2) AS INTEGER) % 1000), 0 FROM song`,
		`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 99999)
		INSERT INTO event (songId, timestamp, playTime, remoteFeedbackToken, utcOffsetMinutes) SELECT printf('s%010d', abs(random()) % 20000), 1600000000000 + i*60000, 90000, hex(randomblob(220)), 60 FROM n`,
		`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 49)
		INSERT INTO playlist (id, name) SELECT 'p' || i, 'Playlist ' || i FROM n`,
		`INSERT INTO playlist_song_map (playlistId, songId, position) SELECT p.id, s.id, s.rowid FROM playlist p, (SELECT id, rowid FROM song LIMIT 200) s`)
	db, _ := database(b, schema72, false, sb...)
	path := archive(b, entry{"song.db", db})
	info, _ := os.Stat(path)
	b.Logf("database %d MB, zip %d MB", len(db)>>20, info.Size()>>20)
	r := newRig(b)
	r.src.listErr = errors.New("skip the likes")
	b.ResetTimer()
	for b.Loop() {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		sum := r.run(b, path)
		runtime.ReadMemStats(&after)
		b.Logf("playlists %d, plays %d, allocated %d MB, heap from the OS %d MB", sum.Playlists, sum.Plays,
			(after.TotalAlloc-before.TotalAlloc)>>20, after.HeapSys>>20)
	}
}
