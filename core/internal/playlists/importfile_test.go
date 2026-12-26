package playlists

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const spotifyPlaylists = `{"playlists": [
 {"name": "Late drive", "lastModifiedDate": "2024-01-02", "items": [
  {"track": {"trackName": "Halogen", "artistName": "Neon Tundra", "albumName": "Fold", "trackUri": "spotify:track:1"}, "episode": null, "localTrack": null},
  {"track": null, "episode": {"episodeName": "A podcast", "showName": "Show"}, "localTrack": null},
  {"track": null, "episode": null, "localTrack": {"uri": "spotify:local:Saltwater+Choir:Low+Tide:Marram:187"}}
 ]},
 {"name": "Empty", "items": []}
]}`

const spotifyLibrary = `{"tracks": [{"artist": "Neon Tundra", "album": "Fold", "track": "Halogen", "uri": "spotify:track:1"}], "albums": [], "artists": []}`

func zipped(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, content := range files {
		f, err := w.Create(name)
		require.NoError(t, err)
		_, err = f.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return b.Bytes()
}

func utf16LE(s string) []byte {
	out := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func readList(t *testing.T, name string, data []byte) ([]ImportList, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return ReadImport(path)
}

func TestReadingExportsOfOtherServices(t *testing.T) {
	halogen := ImportSong{Title: "Halogen", Artist: "Neon Tundra", Album: "Fold"}
	timed := ImportSong{Title: "Halogen", Artist: "Neon Tundra", Album: "Fold", Duration: 200}
	drive := ImportList{Name: "Late drive", Songs: []ImportSong{halogen, {Title: "Marram", Artist: "Saltwater Choir", Album: "Low Tide", Duration: 187}}}
	tests := []struct {
		name string
		file string
		data []byte
		want []ImportList
	}{
		{"Spotify playlists", "Playlist1.json", []byte(spotifyPlaylists), []ImportList{drive}},
		{"Spotify liked songs", "YourLibrary.json", []byte(spotifyLibrary), []ImportList{{Name: "Liked songs", Songs: []ImportSong{halogen}}}},
		{"Spotify account data zip", "my_spotify_data.zip", zipped(t, map[string]string{
			"Spotify Account Data/Playlist1.json":   spotifyPlaylists,
			"Spotify Account Data/YourLibrary.json": spotifyLibrary,
			"Spotify Account Data/Userdata.json":    `{"email": "someone"}`,
		}), []ImportList{drive, {Name: "Liked songs", Songs: []ImportSong{halogen}}}},
		{"Exportify", "Road_trip.csv", []byte("\ufeff\"Track URI\",\"Track Name\",\"Album Name\",\"Artist Name(s)\",\"Release Date\",\"Duration (ms)\"\n" +
			"\"spotify:track:1\",\"Halogen\",\"Fold\",\"Neon Tundra\",\"2020\",\"200000\"\n"),
			[]ImportList{{Name: "Road_trip", Songs: []ImportSong{timed}}}},
		{"TuneMyMusic, several playlists, artists and albums left out", "My library.csv", []byte("Track name,Artist name,Album,Playlist name,Type,ISRC\n" +
			"Halogen,Neon Tundra,Fold,Late drive,Playlist,X\n" + ",Neon Tundra,,Favorites,Artist,\n" + "Halogen,Neon Tundra,Fold,Gym,Playlist,X\n" + "Halogen,Neon Tundra,Fold,Late drive,Playlist,X\n"),
			[]ImportList{{Name: "Late drive", Songs: []ImportSong{halogen, halogen}}, {Name: "Gym", Songs: []ImportSong{halogen}}}},
		{"Soundiiz", "list.csv", []byte("title;artist;album;isrc\nHalogen;Neon Tundra;Fold;X\n"), []ImportList{{Name: "list", Songs: []ImportSong{halogen}}}},
		{"tabs and German headers", "Liste.csv", []byte("Titel\tInterpret\tAlbum\tDauer\nHalogen\tNeon Tundra\tFold\t3:20\n"), []ImportList{{Name: "Liste", Songs: []ImportSong{timed}}}},
		{"UTF-16", "list.csv", utf16LE("Song,Artist,Album\r\nHalogen,Neon Tundra,Fold\r\n"), []ImportList{{Name: "list", Songs: []ImportSong{halogen}}}},
		{"a link column", "list.csv", []byte("title,artist,url\nHalogen,Neon Tundra,https://music.youtube.com/watch?v=abc\n"),
			[]ImportList{{Name: "list", Songs: []ImportSong{{Title: "Halogen", Artist: "Neon Tundra", URL: "https://music.youtube.com/watch?v=abc"}}}}},
		{"formulas and control characters are text", "list.csv", []byte("title,artist\n\"'=HYPERLINK(1)\",\"Neon\x07 Tundra\"\n=1+1,@x\n,Nobody\n"),
			[]ImportList{{Name: "list", Songs: []ImportSong{{Title: "=HYPERLINK(1)", Artist: "Neon Tundra"}, {Title: "=1+1", Artist: "@x"}}}}},
		{"a path in an archive is never used", "data.zip", zipped(t, map[string]string{"../../../YourLibrary.json": spotifyLibrary}),
			[]ImportList{{Name: "Liked songs", Songs: []ImportSong{halogen}}}},

		// these are read the way they always were
		{"M3U", "mix.m3u8", []byte("#EXTM3U\n#EXTINF:200,Neon Tundra - Halogen\n/music/halogen.flac\n"), nil},
		{"PLS", "mix.pls", []byte("[playlist]\nFile1=/music/halogen.flac\n"), nil},
		{"a Metrolist playlist", "mix.csv", []byte("Title,Artist,Album,URL\nHalogen,Neon Tundra,Fold,https://x\n"), nil},
		{"another app's backup", "backup.zip", zipped(t, map[string]string{"song.db": "x"}), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readList(t, tt.file, tt.data)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDamagedAndHostileImportFilesAreRefused(t *testing.T) {
	var manyLists strings.Builder
	manyLists.WriteString("title,artist,playlist\n")
	for i := range maxImportLists + 1 {
		manyLists.WriteString("a,b," + strings.Repeat("p", i+1) + "\n")
	}
	tests := []struct {
		name string
		file string
		data []byte
		says string
	}{
		{"an archive that unpacks too large", "bomb.zip", zipped(t, map[string]string{"Playlist1.json": strings.Repeat(" ", maxImportBytes+1)}), "larger than 50 MB"},
		{"a file too large", "big.csv", append([]byte("title,artist\n"), bytes.Repeat([]byte("a,b\n"), maxImportBytes/4+1)...), "larger than 50 MB"},
		{"a million rows", "rows.csv", []byte("title,artist\n" + strings.Repeat("a,b\n", 1_000_000)), "more than 20000"},
		{"too many playlists", "lists.csv", []byte(manyLists.String()), "more than 200"},
		{"cut off JSON", "Playlist1.json", []byte(spotifyPlaylists[:100]), "damaged"},
		{"a cut off archive", "data.zip", zipped(t, map[string]string{"YourLibrary.json": spotifyLibrary})[:60], "damaged"},
		{"other JSON", "settings.json", []byte(`{"volume": 3}`), "no songs"},
		{"a CSV without the columns", "money.csv", []byte("date,amount\n1,2\n"), "title and artist"},
		{"nothing but a header", "empty.csv", []byte("title,artist\n"), "no songs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readList(t, tt.file, tt.data)
			require.ErrorContains(t, err, tt.says)
			assert.Empty(t, got)
		})
	}
}
