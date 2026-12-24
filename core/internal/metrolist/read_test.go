package metrolist

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/Conava/dux-music/core/internal/source"
)

// database builds a song.db from a schema and statements. With wal the rows
// stay in the write-ahead log, which is returned too.
func database(t testing.TB, schema []string, wal bool, statements ...string) (db, log []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "song.db")
	dsn := "file:" + path
	if wal {
		dsn += "?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)"
	}
	conn, err := sql.Open("sqlite", dsn)
	require.NoError(t, err)
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	tx, err := conn.Begin()
	require.NoError(t, err)
	for _, s := range append(append([]string{}, schema...), statements...) {
		_, err := tx.Exec(s)
		require.NoError(t, err, s)
	}
	require.NoError(t, tx.Commit())
	// Read while the connection is open: closing checkpoints the log away.
	db, err = os.ReadFile(path)
	require.NoError(t, err)
	if wal {
		log, err = os.ReadFile(path + "-wal")
		require.NoError(t, err)
	}
	return db, log
}

type entry struct {
	name string
	data []byte
}

func archive(t testing.TB, entries ...entry) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		f, err := w.Create(e.name)
		require.NoError(t, err)
		_, err = f.Write(e.data)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	path := filepath.Join(t.TempDir(), "metrolist-backup.zip")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
	return path
}

// settings is a settings.json as 14.2 writes it.
func settings(pairs ...string) []byte {
	type one struct {
		Key   string `json:"key"`
		Type  string `json:"type"`
		Value string `json:"value"`
	}
	var entries []one
	for i := 0; i+1 < len(pairs); i += 2 {
		entries = append(entries, one{pairs[i], "STRING", pairs[i+1]})
	}
	data, _ := json.Marshal(map[string]any{"formatVersion": 1, "entries": entries})
	return data
}

func ms(y int, mo time.Month, d, h, mi int) int64 {
	return time.Date(y, mo, d, h, mi, 0, 0, time.UTC).UnixMilli()
}

func readZip(t *testing.T, path string, loc *time.Location) (*Backup, error) {
	t.Helper()
	tmp := t.TempDir()
	b, err := Read(context.Background(), path, tmp, loc)
	left, _ := os.ReadDir(tmp)
	assert.Empty(t, left, "nothing stays in the temp dir")
	return b, err
}

// A small library both schemas hold.
var library13 = []string{
	`INSERT INTO song (id, title, duration, thumbnailUrl, albumId, albumName, liked, likedDate, totalPlayTime) VALUES
		('aaaaaaaaaaa', 'One', 180, 'https://lh3.googleusercontent.com/one=w100', 'MPREb_record', 'Record', 1, 2000000000000, 0),
		('bbbbbbbbbbb', 'Two', -1, NULL, 'LAmadeup', 'Unnamed', 'true', 1800000000000, 0),
		('ccccccccccc', 'Three', 90, NULL, NULL, NULL, 'false', NULL, 0)`,
	`INSERT INTO song (id, title, duration, liked, totalPlayTime, isLocal) VALUES ('LSlocalsong', 'Device', 100, 0, 0, 1)`,
	`INSERT INTO artist (id, name, lastUpdateTime, bookmarkedAt) VALUES
		('UCann', 'Ann', 0, 1700000000000), ('MPLAUCbob', 'Bob', 0, NULL), ('LAx', 'Made up', 0, 1700000000000)`,
	`INSERT INTO song_artist_map (songId, artistId, position) VALUES
		('aaaaaaaaaaa', 'MPLAUCbob', 1), ('aaaaaaaaaaa', 'UCann', 0), ('bbbbbbbbbbb', 'LAx', 0)`,
	`INSERT INTO album (id, title, songCount, duration, lastUpdateTime, bookmarkedAt) VALUES
		('MPREb_record', 'Record', 1, 0, 0, 1700000001000), ('LAalbum', 'Made up', 1, 0, 0, 1700000001000), ('MPREb_other', 'Seen', 1, 0, 0, NULL)`,
	`INSERT INTO playlist (id, name, browseId, remoteSongCount, bookmarkedAt) VALUES ('LP1', 'Mix', NULL, NULL, NULL), ('LP2', 'Cloud', 'VLPLcloud', 5, 1700000000000)`,
	`INSERT INTO playlist_song_map (playlistId, songId, position) VALUES
		('LP1', 'bbbbbbbbbbb', 1), ('LP1', 'aaaaaaaaaaa', 0), ('LP1', 'LSlocalsong', 2)`,
}

func TestReadBothGenerations(t *testing.T) {
	old, _ := database(t, schema38, false, append(library13,
		fmt.Sprintf("INSERT INTO event (songId, timestamp, playTime) VALUES ('aaaaaaaaaaa', %d, 60000)", ms(2024, 3, 1, 10, 0)))...)
	recent, wal := database(t, schema72, true, append(library13,
		fmt.Sprintf(`INSERT INTO event (songId, timestamp, playTime, source, utcOffsetMinutes) VALUES
			('aaaaaaaaaaa', %[1]d, 60000, 'LOCAL', 0), ('aaaaaaaaaaa', %[1]d, 60000, 'YOUTUBE', 0)`, ms(2024, 3, 1, 10, 0)))...)
	liked := `[{"id":"ddddddddddd","title":"Only liked","artists":[{"id":"UCdee","name":"Dee"}],"album":{"id":"MPREb_d","name":"D"},"duration":61,"thumbnail":"https://i.ytimg.com/vi/d/hq.jpg"},{"id":"aaaaaaaaaaa","title":"One","artists":[]}]`

	for name, tc := range map[string]struct {
		path  string
		likes []string
	}{
		"13.7 likes come from the database, newest first": {
			archive(t, entry{"song.db", old}, entry{"settings.preferences_pb", []byte("junk")}), []string{"aaaaaaaaaaa", "bbbbbbbbbbb"}},
		"14.2 likes come from settings.json, rows in the log": {
			archive(t, entry{"backup.json", []byte("{}")}, entry{"settings.json", settings("innerTubeCookie", "SAPISID=secret", "likedSongsJson", liked)},
				entry{"song.db", recent}, entry{"song.db-wal", wal}), []string{"ddddddddddd", "aaaaaaaaaaa"}},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := readZip(t, tc.path, time.UTC)
			require.NoError(t, err)
			assert.Equal(t, tc.likes, b.Likes)
			assert.Equal(t, []Playlist{
				{ID: "LP1", Name: "Mix", Songs: []string{"aaaaaaaaaaa", "bbbbbbbbbbb", "LSlocalsong"}},
				{ID: "LP2", Name: "Cloud", BrowseID: "PLcloud", RemoteCount: 5},
			}, b.Playlists, "in order")
			assert.NotContains(t, b.Songs, "LSlocalsong", "the device's own files are no songs of the service")
			assert.Equal(t, []Marked{{ID: "UCann", At: 1700000000, Name: "Ann"}}, b.Artists)
			assert.Equal(t, []Marked{{ID: "MPREb_record", At: 1700000001, Name: "Record"}}, b.Albums)
			assert.Equal(t, []Play{{Song: "aaaaaaaaaaa", StartedAt: ms(2024, 3, 1, 10, 0)/1000 - 60, Offset: b.Plays[0].Offset, Heard: 60}}, b.Plays, "local plays only")
			assert.Equal(t, Song{ID: "aaaaaaaaaaa", Title: "One", Duration: 180, AlbumID: "MPREb_record", Album: "Record",
				Artists: []source.ArtistRef{{ID: "UCann", Name: "Ann"}, {ID: "UCbob", Name: "Bob"}},
				Picture: "https://lh3.googleusercontent.com/one=w100", LikedAt: 2000000000}, b.Songs["aaaaaaaaaaa"])
			two := b.Songs["bbbbbbbbbbb"]
			assert.Equal(t, []source.ArtistRef{{Name: "Made up"}}, two.Artists, "a made-up id is dropped, the name kept")
			assert.Empty(t, two.AlbumID)
			assert.Zero(t, two.Duration)
		})
	}

	b, err := readZip(t, archive(t, entry{"song.db", recent}, entry{"song.db-wal", wal}, entry{"settings.json", settings("likedSongsJson", liked)}), time.UTC)
	require.NoError(t, err)
	assert.Equal(t, Song{ID: "ddddddddddd", Title: "Only liked", Duration: 61, AlbumID: "MPREb_d", Album: "D",
		Artists: []source.ArtistRef{{ID: "UCdee", Name: "Dee"}}, Picture: "https://i.ytimg.com/vi/d/hq.jpg"}, b.Songs["ddddddddddd"])
}

// Metrolist keeps every playlist the user ever opened; its library shows the
// saved ones and its own.
func TestReadPlaylists(t *testing.T) {
	for name, tc := range map[string]struct {
		browse, bookmarked, local string
		want                      []Playlist
	}{
		"saved":                    {"'VLPLx'", "1700000000000", "0", []Playlist{{ID: "p", Name: "P", BrowseID: "PLx"}}},
		"only viewed":              {"'PLx'", "NULL", "0", nil},
		"a mix only viewed":        {"'RDCLAK5x'", "NULL", "0", nil},
		"made on the device":       {"NULL", "NULL", "1", []Playlist{{ID: "p", Name: "P"}}},
		"made by an import":        {"NULL", "NULL", "0", []Playlist{{ID: "p", Name: "P"}}},
		"local with a browse id":   {"'PLx'", "NULL", "1", []Playlist{{ID: "p", Name: "P"}}},
		"local and saved, as said": {"'PLx'", "1700000000000", "1", []Playlist{{ID: "p", Name: "P"}}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, schema := range [][]string{schema38, schema72} {
				db, _ := database(t, schema, false, fmt.Sprintf(
					"INSERT INTO playlist (id, name, browseId, bookmarkedAt, isLocal) VALUES ('p', 'P', %s, %s, %s)", tc.browse, tc.bookmarked, tc.local))
				b, err := readZip(t, archive(t, entry{"song.db", db}), time.UTC)
				require.NoError(t, err)
				assert.Equal(t, tc.want, b.Playlists)
			}
		})
	}
}

// Likes that can't be read from the settings come from the database, and the
// rest of the backup with them.
func TestReadUnreadableLikes(t *testing.T) {
	db, _ := database(t, schema72, false, library13...)
	for name, value := range map[string]string{"empty": "", "of another kind": `{"a":1}`, "cut short": `[{"id":`, "null": "null"} {
		b, err := readZip(t, archive(t, entry{"song.db", db}, entry{"settings.json", settings("likedSongsJson", value)}), time.UTC)
		require.NoError(t, err, name)
		assert.Equal(t, []string{"aaaaaaaaaaa", "bbbbbbbbbbb"}, b.Likes, name)
		assert.Len(t, b.Playlists, 2, name)
	}
}

// 13.7 stored the phone's wall clock as if it were UTC; 14.2 stores real UTC
// with the offset, and rows without one are read like the old ones.
func TestReadTimes(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	stamp := ms(2024, 7, 1, 12, 0)
	plus2 := 120
	for name, tc := range map[string]struct {
		schema []string
		insert string
		want   Play
		liked  int64
	}{
		"13.7": {schema38, "INSERT INTO event (songId, timestamp, playTime) VALUES ('aaaaaaaaaaa', %d, 30000)",
			Play{Song: "aaaaaaaaaaa", StartedAt: stamp/1000 - 7200 - 30, Heard: 30}, 2000000000 - 7200},
		"14.2 with an offset": {schema72, "INSERT INTO event (songId, timestamp, playTime, utcOffsetMinutes) VALUES ('aaaaaaaaaaa', %d, 30000, 120)",
			Play{Song: "aaaaaaaaaaa", StartedAt: stamp/1000 - 30, Offset: &plus2, Heard: 30}, 2000000000},
		"14.2 without one": {schema72, "INSERT INTO event (songId, timestamp, playTime) VALUES ('aaaaaaaaaaa', %d, 30000)",
			Play{Song: "aaaaaaaaaaa", StartedAt: stamp/1000 - 7200 - 30, Heard: 30}, 2000000000},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := database(t, tc.schema, false, append(library13, fmt.Sprintf(tc.insert, stamp))...)
			b, err := readZip(t, archive(t, entry{"song.db", db}), berlin)
			require.NoError(t, err)
			assert.Equal(t, []Play{tc.want}, b.Plays)
			assert.Equal(t, tc.liked, b.Songs["aaaaaaaaaaa"].LikedAt)
		})
	}
}

// The file comes from outside: each of these is refused, or read without harm.
func TestReadHostileFiles(t *testing.T) {
	good, _ := database(t, schema38, false, library13...)
	withRows := func(statements ...string) []byte {
		db, _ := database(t, schema38, false, statements...)
		return db
	}
	view, _ := database(t, schema38, false, "DROP TABLE event",
		"CREATE VIEW event AS WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 3) SELECT x AS songId, x AS timestamp, x AS playTime FROM c")
	missing, _ := database(t, schema38, false, "DROP TABLE playlist_song_map")
	// a good database but for how far its padding packs
	padded := withRows("CREATE TABLE pad (b BLOB)", "INSERT INTO pad VALUES (zeroblob(8388608))")

	for name, tc := range map[string]struct {
		entries []entry
		limit   func()
		code    string
	}{
		"not a zip backup":          {[]entry{{"hello.txt", []byte("hi")}}, nil, "notABackup"},
		"a database that isn't one": {[]entry{{"song.db", []byte(strings.Repeat("not sqlite ", 100))}}, nil, "backupUnreadable"},
		"tables missing":            {[]entry{{"song.db", missing}}, nil, "notABackup"},
		"a view for a table":        {[]entry{{"song.db", view}}, nil, "notABackup"},
		"a zip bomb":                {[]entry{{"song.db", padded}}, nil, "backupUnreadable"},
		"too many entries":          {[]entry{{"song.db", good}, {"a", nil}, {"b", nil}}, func() { maxEntries = 2 }, "backupUnreadable"},
		"the database twice":        {[]entry{{"song.db", good}, {"song.db", good}}, nil, "backupUnreadable"},
		"a database too large":      {[]entry{{"song.db", good}}, func() { maxDatabase = 1000 }, "backupUnreadable"},
		"too many rows":             {[]entry{{"song.db", good}}, func() { maxRows = 3 }, "backupUnreadable"},
		"settings that aren't JSON": {[]entry{{"song.db", good}, {"settings.json", []byte(`{"entries":[{`)}}, nil, "backupUnreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			defer func(e int, d int64, r int) { maxEntries, maxDatabase, maxRows = e, d, r }(maxEntries, maxDatabase, maxRows)
			if tc.limit != nil {
				tc.limit()
			}
			_, err := readZip(t, archive(t, tc.entries...), time.UTC)
			var code source.CodeError
			require.ErrorAs(t, err, &code)
			assert.Equal(t, tc.code, code.Code, code.Message)
		})
	}

	t.Run("wrong types and huge cells", func(t *testing.T) {
		db := withRows(
			`INSERT INTO song (id, title, duration, liked, likedDate, totalPlayTime) VALUES
				('aaaaaaaaaaa', x'00ff', 'soon', 'maybe', 'yesterday', 0), ('bbbbbbbbbbb', printf('%.*c', 300000, 'x'), 1e300, 2, -5, 0), (x'01', 'blob id', 1, 1, 1, 0)`,
			`INSERT INTO playlist (id, name) VALUES ('p', 'bad'||char(10)||'name'||char(7))`,
			`INSERT INTO event (songId, timestamp, playTime) VALUES ('aaaaaaaaaaa', 'now', 1), ('aaaaaaaaaaa', -1, 1), ('aaaaaaaaaaa', 9e18, 1), ('aaaaaaaaaaa', 1700000000000, -7)`)
		b, err := readZip(t, archive(t, entry{"song.db", db}), time.UTC)
		require.NoError(t, err)
		assert.Empty(t, b.Songs["aaaaaaaaaaa"].Title)
		assert.Zero(t, b.Songs["aaaaaaaaaaa"].Duration)
		assert.Zero(t, b.Songs["bbbbbbbbbbb"].Duration)
		assert.LessOrEqual(t, len(b.Songs["bbbbbbbbbbb"].Title), 1024)
		assert.Equal(t, "badname", b.Playlists[0].Name)
		assert.Equal(t, []Play{{Song: "aaaaaaaaaaa", StartedAt: 1700000000}}, b.Plays)
	})

	t.Run("names with paths go nowhere", func(t *testing.T) {
		root := t.TempDir()
		tmp := filepath.Join(root, "a", "b")
		require.NoError(t, os.MkdirAll(tmp, 0o700))
		path := archive(t, entry{"../../escaped", []byte("x")}, entry{"/abs", []byte("x")}, entry{"../song.db", good}, entry{"song.db", good})
		_, err := Read(context.Background(), path, tmp, time.UTC)
		require.NoError(t, err)
		var found []string
		require.NoError(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if !d.IsDir() {
				found = append(found, p)
			}
			return err
		}))
		assert.Empty(t, found)
	})

	t.Run("a directory or a pipe is refused", func(t *testing.T) {
		_, err := Read(context.Background(), t.TempDir(), t.TempDir(), time.UTC)
		assert.Error(t, err)
	})

}
