package playlists

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func ids(tracks []source.Track) []string {
	out := []string{}
	for _, t := range tracks {
		out = append(out, t.Library+":"+t.ID)
	}
	return out
}

const watch = "https://music.youtube.com/watch?v="

func tr(lib, id string) source.Track {
	return source.Track{Library: lib, ID: id, Title: "T" + id, Duration: 10, CoverID: "c" + id}
}

// Each edit starts from a, b, c, d; a refused edit leaves the list as it was.
func TestStoreEdits(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	x := []source.Track{tr("l", "x")}
	tests := []struct {
		name    string
		edit    func(id string) error
		want    []string
		wantErr bool
	}{
		{"add at start", func(id string) error { return s.Add(ctx, id, x, 0) }, []string{"l:x", "l:a", "l:b", "l:c", "l:d"}, false},
		{"add past the end appends", func(id string) error { return s.Add(ctx, id, x, 9) }, []string{"l:a", "l:b", "l:c", "l:d", "l:x"}, false},
		{"move down", func(id string) error { return s.Move(ctx, id, 0, 2) }, []string{"l:b", "l:c", "l:a", "l:d"}, false},
		{"move up", func(id string) error { return s.Move(ctx, id, 3, 1) }, []string{"l:a", "l:d", "l:b", "l:c"}, false},
		{"move out of range", func(id string) error { return s.Move(ctx, id, 0, 4) }, []string{"l:a", "l:b", "l:c", "l:d"}, true},
		{"remove several", func(id string) error { _, err := s.Remove(ctx, id, []int{3, 0}); return err }, []string{"l:b", "l:c"}, false},
		{"remove one bad position", func(id string) error { _, err := s.Remove(ctx, id, []int{1, 4}); return err }, []string{"l:a", "l:b", "l:c", "l:d"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := s.Create(ctx, "P", []source.Track{tr("l", "a"), tr("l", "b"), tr("l", "c"), tr("l", "d")})
			require.NoError(t, err)
			err = tt.edit(p.ID)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			got, err := s.Get(ctx, p.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, ids(got.Tracks))
		})
	}
	require.Error(t, s.Add(ctx, "missing", x, 0))

	p, err := s.Create(ctx, "M", []source.Track{tr("srv", "b"), tr("srv", "c"), tr("local", "d")})
	require.NoError(t, err)
	got, err := s.Get(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, got.TrackCount)
	assert.Equal(t, 30.0, got.Duration)
	assert.Equal(t, []CoverRef{{"srv", "cb"}, {"srv", "cc"}, {"local", "cd"}}, got.Mosaic)
	assert.Equal(t, "Tb", got.Tracks[0].Title)
}

func TestCoverValidation(t *testing.T) {
	tests := []struct {
		name  string
		cover Cover
		ok    bool
	}{
		{"auto", Cover{Type: "auto"}, true},
		{"art", Cover{Type: "art", Library: "l", ID: "t"}, true},
		{"red", Cover{Type: "shape", Accent: "red", Shape: "pill"}, true},
		{"pink", Cover{Type: "shape", Accent: "pink", Shape: "softBurst"}, true},
		{"empty", Cover{}, false},
		{"art without id", Cover{Type: "art", Library: "l"}, false},
		{"auto with id", Cover{Type: "auto", ID: "x"}, false},
		{"hex accent", Cover{Type: "shape", Accent: "#00ff00", Shape: "pill"}, false},
		{"unknown accent", Cover{Type: "shape", Accent: "magenta", Shape: "pill"}, false},
		{"capitalized accent", Cover{Type: "shape", Accent: "Blue", Shape: "pill"}, false},
		{"padded accent", Cover{Type: "shape", Accent: " blue", Shape: "pill"}, false},
		{"no accent", Cover{Type: "shape", Shape: "pill"}, false},
		{"bad shape", Cover{Type: "shape", Accent: "blue", Shape: "a b"}, false},
		{"shape with track", Cover{Type: "shape", Accent: "blue", Shape: "pill", ID: "t"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.ok {
				assert.NoError(t, tt.cover.validate())
			} else {
				assert.Error(t, tt.cover.validate())
			}
		})
	}
}

// A database of each older version, opened: playlists stored before the artist
// index existed are indexed, and hex shape covers, which never drew, become auto.
func TestMigrations(t *testing.T) {
	ctx := context.Background()
	open := func(t *testing.T, version int, statements ...string) *Store {
		t.Helper()
		path := filepath.Join(t.TempDir(), "playlists.db")
		old, err := library.OpenDB(ctx, path, migrations[:version])
		require.NoError(t, err)
		for _, q := range statements {
			_, err = old.ExecContext(ctx, q)
			require.NoError(t, err, q)
		}
		require.NoError(t, old.Close())
		s, err := Open(ctx, path)
		require.NoError(t, err)
		t.Cleanup(func() { s.Close() })
		return s
	}
	t.Run("artist index", func(t *testing.T) {
		s := open(t, 1, `INSERT INTO playlists (id, name, created, updated) VALUES ('p', 'Old', 0, 0)`,
			`INSERT INTO items (playlist_id, pos, library_id, track_id, track) VALUES ('p', 0, 'loc', 'x', '{"artistId":"bob"}')`)
		m, err := s.ArtistMatches(ctx, "loc", "bob", "")
		require.NoError(t, err)
		assert.Equal(t, map[string]int{"p": 1}, m)
		assert.True(t, s.Holds(ctx, "loc", "x"))
		assert.False(t, s.Holds(ctx, "loc", "y"))
	})
	t.Run("hex covers", func(t *testing.T) {
		var inserts []string
		for id, cover := range map[string]string{
			"hex":  `{"type":"shape","accent":"#aabbcc","shape":"clover"}`,
			"name": `{"type":"shape","accent":"green","shape":"heart"}`,
			"art":  `{"type":"art","library":"l","id":"t"}`,
			"junk": `not json`,
		} {
			inserts = append(inserts, fmt.Sprintf("INSERT INTO playlists VALUES ('%s', '%s', '%s', 1, 1)", id, id, cover))
		}
		list, err := open(t, 2, inserts...).List(ctx)
		require.NoError(t, err)
		got := map[string]Cover{}
		for _, p := range list {
			got[p.ID] = p.Cover
		}
		assert.Equal(t, map[string]Cover{
			"hex":  {Type: "auto"},
			"name": {Type: "shape", Accent: "green", Shape: "heart"},
			"art":  {Type: "art", Library: "l", ID: "t"},
			"junk": {},
		}, got)
	})
}

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		data string
		want []Entry
	}{
		{"extended m3u with BOM and CRLF", "\xef\xbb\xbf#EXTM3U\r\n#EXTINF:123,Ann - One\r\nA/01.flac\r\n\r\n# comment\r\n/abs/02.mp3\r\n",
			[]Entry{{Path: "/music/A/01.flac", Title: "Ann - One", Duration: 123}, {Path: "/abs/02.mp3"}}},
		{"urls", "file:///x/y%20z.ogg\nhttps://radio.example/stream\n../up.wav\n",
			[]Entry{{Path: "/x/y z.ogg"}, {URL: "https://radio.example/stream"}, {Path: "/up.wav"}}},
		{"windows separators", "Sub\\b.mp3\n", []Entry{{Path: "/music/Sub/b.mp3"}}},
		{"pls out of order", "[playlist]\nTitle2=Two\nFile2=/b.mp3\nFile1=a.mp3\nLength1=61\nFile3=\nNumberOfEntries=3\nVersion=2\n",
			[]Entry{{Path: "/music/a.mp3", Duration: 61}, {Path: "/b.mp3", Title: "Two"}}},

		// the files Metrolist writes, old and new
		{"csv v14: artists joined by comma, the formula guard undone",
			"\"Title\",\"Artist\",\"Album\",\"URL\"\n\"'=SUM\",\"Ann, Bob\",\"Re\"\"cord\",\"" + watch + "aaaaaaaaaaa\"\n\"'quoted'\",\"'-x\",\"\",\"" + watch + "bbbbbbbbbbb\"\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "=SUM", Artist: "Ann, Bob", Album: `Re"cord`},
				{URL: watch + "bbbbbbbbbbb", Title: "'quoted'", Artist: "-x"}}},
		{"csv v13: a bare id, artists joined by semicolon",
			"Title,Artist,Album,YouTube Video ID\nSong,Ann;Bob,Record,aaaaaaaaaaa\n'-,x,,bbbbbbbbbbb\n,,,\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "Song", Artist: "Ann, Bob", Album: "Record"},
				{URL: watch + "bbbbbbbbbbb", Title: "'-", Artist: "x"}}},
		{"m3u v14: label split, unknown length",
			"#EXTM3U\n#EXTINF:213,Ann, Bob - Song - Live\n" + watch + "aaaaaaaaaaa\n#EXTINF:-1,Solo\n" + watch + "bbbbbbbbbbb\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "Song - Live", Artist: "Ann, Bob", Duration: 213},
				{URL: watch + "bbbbbbbbbbb", Title: "Solo"}}},
		{"m3u v14: title only and artist length markers",
			"#METROLIST:TITLE-ONLY\n#EXTINF:5,A - B\n" + watch + "aaaaaaaaaaa\n#METROLIST:ARTIST-LENGTH:7\n#EXTINF:5,A - 𝄞x - Song\n" + watch + "bbbbbbbbbbb\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "A - B", Duration: 5},
				{URL: watch + "bbbbbbbbbbb", Artist: "A - 𝄞x", Title: "Song", Duration: 5}}},
		{"m3u v13 library: artists joined by semicolon",
			"#EXTINF:100,Ann;Bob - Song\nhttps://youtube.com/watch?v=aaaaaaaaaaa\n",
			[]Entry{{URL: "https://youtube.com/watch?v=aaaaaaaaaaa", Title: "Song", Artist: "Ann, Bob", Duration: 100}}},
		{"m3u v13 online: ids only",
			"#EXTINF:null,Ann - One\n#YTM:aaaaaaaaaaa\n#EXTINF:7,Two\n#YTM:bbbbbbbbbbb\n#YTM:ccccccccccc\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "One", Artist: "Ann"},
				{URL: watch + "bbbbbbbbbbb", Title: "Two", Duration: 7}, {URL: watch + "ccccccccccc"}}},
		{"an id comment before the URL of the same song counts once",
			"#EXTINF:7,Two\n#YTM:aaaaaaaaaaa\n" + watch + "aaaaaaaaaaa\n",
			[]Entry{{URL: watch + "aaaaaaaaaaa", Title: "Two", Duration: 7}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.data), "/music")
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	// what is written is read back
	written := []Entry{{Path: "/m/a.flac", Title: "Ann - One", Duration: 61}, {Path: "/m/b c.mp3", Title: "Two", Duration: 2}}
	for name, data := range map[string][]byte{"m3u8": FormatM3U(written), "pls": FormatPLS(written)} {
		got, err := Parse(data, "/elsewhere")
		require.NoError(t, err, name)
		assert.Equal(t, written, got, name)
	}
}
