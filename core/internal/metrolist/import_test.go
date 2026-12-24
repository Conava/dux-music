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
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/playlists"
	"github.com/Conava/dux-music/core/internal/source"
)

// service is a fake YouTube-like library: links, account playlists, likes.
type service struct {
	lib     source.Library
	account []source.Playlist
	lists   map[string][]source.Track
	mu      sync.Mutex
	listErr error
	favs    source.SearchResult
	asked   []string // playlists read
}

func (s *service) Library() source.Library { return s.lib }
func (s *service) Track(context.Context, string) (source.Track, error) {
	return source.Track{}, errors.New("a request per track")
}
func (s *service) StreamURL(context.Context, string) (string, error) { return "", nil }
func (s *service) Close() error                                      { return nil }
func (s *service) LinkedCover(u string) (string, bool)               { return u, strings.HasPrefix(u, "https://") }
func (s *service) LinkedTrack(link string) (source.Track, bool) {
	id, ok := strings.CutPrefix(link, "https://music.youtube.com/watch?v=")
	return source.Track{ID: id, CoverID: "still"}, ok && len(id) == 11
}
func (s *service) Playlists(context.Context) ([]source.Playlist, error) { return s.account, s.listErr }
func (s *service) Playlist(_ context.Context, id string) (source.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, id)
	tracks, ok := s.lists[id]
	if !ok {
		return source.Playlist{}, source.ErrNotFound
	}
	return source.Playlist{ID: id, Tracks: tracks}, nil
}
func (s *service) SetFavorite(context.Context, string, string, bool) error { return nil }
func (s *service) Favorites(context.Context) (source.SearchResult, error)  { return s.favs, s.listErr }

type history struct {
	listens []Listen
	marks   []Mark
	err     error
}

func (h *history) Import(_ context.Context, l []Listen, m []Mark) (int, error) {
	h.listens, h.marks = l, m
	return len(l), h.err
}

type rig struct {
	imp     *Importer
	src     *service
	store   *playlists.Store
	history *history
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
	r := &rig{history: &history{}, dir: dir, src: &service{}}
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
		History: r.history, Temp: tmp, Ctx: ctx, Location: time.UTC, NoLibrary: source.CodeError{Code: "needsYouTubeMusic", Message: "add one"},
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
	t.Cleanup(func() { r.imp.Wait(); r.imp.Playlists.Wait() })
	return r
}

func (r *rig) run(t testing.TB, path string) playlists.BackupSummary {
	t.Helper()
	sum, err := r.imp.Import(context.Background(), path)
	require.NoError(t, err)
	r.imp.Wait()
	r.imp.Playlists.Wait()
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

func (r *rig) notSent() int {
	for _, e := range r.events {
		if e["type"] == "likesNotSent" {
			return e["count"].(int)
		}
	}
	return 0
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
			('part', 'Partial', 'PLpart', 2), ('liked', 'Liked', 'LM', 1), ('empty', 'Empty', NULL, NULL)`,
		`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES ('local', 'bbbbbbbbbbb', 0), ('local', 'aaaaaaaaaaa', 1),
			('listed', 'aaaaaaaaaaa', 0), ('gone', 'ccccccccccc', 0), ('part', 'aaaaaaaaaaa', 0), ('liked', 'aaaaaaaaaaa', 0)`)

	sum := r.run(t, path)
	assert.Equal(t, 5, sum.Playlists)
	assert.Equal(t, []string{"Lost"}, sum.Unavailable)
	assert.Equal(t, map[string][]string{
		"Mix":      {"bbbbbbbbbbb", "aaaaaaaaaaa"},
		"Unlisted": {"ccccccccccc"},
		"Shell":    {"zzzzzzzzzzz"},
		"Partial":  {"aaaaaaaaaaa", "bbbbbbbbbbb"},
		"Empty":    {},
	}, r.names(t))

	// A second import of the same backup adds nothing, and keeps an edit.
	list, err := r.store.List(context.Background())
	require.NoError(t, err)
	for _, p := range list {
		if p.Name == "Mix" {
			require.NoError(t, r.store.Remove(context.Background(), p.ID, []int{0}))
		}
	}
	sum = r.run(t, path)
	assert.Zero(t, sum.Playlists)
	assert.Equal(t, []string{"aaaaaaaaaaa"}, r.names(t)["Mix"])
	assert.Len(t, r.names(t), 5)
}

// Without the account's list, an account playlist is taken from the backup
// rather than lost.
func TestImportPlaylistsSignedOut(t *testing.T) {
	r := newRig(t)
	r.src.listErr = source.ErrSignInNeeded
	sum := r.run(t, backupOf(t, songs, `INSERT INTO playlist (id, name, browseId) VALUES ('a', 'Cloud', 'PLx')`,
		`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES ('a', 'aaaaaaaaaaa', 0)`))
	assert.Equal(t, 1, sum.Playlists)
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
	assert.Equal(t, Listen{StartedAt: 1700000040, Offset: &offset, Heard: 60, Track: source.Track{Library: "yt", ID: "aaaaaaaaaaa", Title: "One",
		Artist: "Ann", ArtistID: "UCann", Artists: []source.ArtistRef{{ID: "UCann", Name: "Ann"}}, Album: "Record", AlbumID: "MPREb_r",
		Duration: 180, CoverID: "https://pic/one"}}, r.history.listens[0])
	assert.Equal(t, "Indexed two", r.history.listens[1].Track.Title, "the index is read where it has the song")
	assert.ElementsMatch(t, []Mark{
		{1700000000, "yt", source.ItemTrack, "aaaaaaaaaaa"}, {1600000000, "yt", source.ItemTrack, "bbbbbbbbbbb"},
		{1660000000, "yt", source.ItemAlbum, "MPREb_r"}, {1650000000, "yt", source.ItemArtist, "UCann"}, {1640000000, "yt", source.ItemArtist, "UCbob"},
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
