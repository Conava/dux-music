package ytmusic

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func coreImage(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestCoverRefusesAHostOutsideTheList(t *testing.T) {
	t.Parallel()
	src := coreSource(t, newCoreServer(t))
	tests := []struct {
		name  string
		id    string
		allow bool
	}{
		{"google photos host", "https://lh3.googleusercontent.com/abc", true},
		{"channel art host", "https://yt3.googleusercontent.com/abc", true},
		{"ggpht", "https://yt3.ggpht.com/abc", true},
		{"video thumbnail", "https://i.ytimg.com/vi/IluRBvnYMoY/hqdefault.jpg", true},
		{"mix cover", "https://music.youtube.com/image/mixart?r=EMgBGMgBMgIIDQ", true},
		{"another page of music.youtube.com", "https://music.youtube.com/youtubei/v1/browse", false},
		{"mix cover over http", "http://music.youtube.com/image/mixart?r=EMgBGMgBMgIIDQ", false},
		{"another host", "https://evil.example/abc", false},
		{"lookalike suffix", "https://googleusercontent.com.evil.example/abc", false},
		{"bare apex of a listed domain", "https://googleusercontent.com/abc", false},
		{"plain http", "http://lh3.googleusercontent.com/abc", false},
		{"credentials in the address", "https://user:pw@lh3.googleusercontent.com/abc", false},
		{"a file", "file:///etc/passwd", false},
		{"not a URL", "%zz", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.allow {
				_, err := src.coverURL(tt.id, 300)
				assert.NoError(t, err)
				return
			}
			_, err := src.Cover(t.Context(), tt.id, 300)
			assert.ErrorIs(t, err, source.ErrNotFound)
		})
	}
}

func TestCoverIsFetchedOnceAndBadAnswersAreErrors(t *testing.T) {
	t.Parallel()
	st := testenv.NewSteps(t)
	srv := newCoreServer(t)
	img := coreImage(t)

	st.Step("a cover is sized and kept in the cache")
	srv.assets["/cover1=w300-h300-l90-rj"] = img
	src := coreSource(t, srv)
	id := srv.URL + "/cover1"

	path, err := src.Cover(t.Context(), id, 300)
	require.NoError(st, err)
	got, err := os.ReadFile(path)
	require.NoError(st, err)
	assert.Equal(st, img, got)
	assert.Contains(st, path, src.coverDir)

	again, err := src.Cover(t.Context(), id, 300)
	require.NoError(st, err)
	assert.Equal(st, path, again)
	assert.Equal(st, 1, srv.count("asset:"), "the second call reads the cache")

	u, err := src.coverURL("https://lh3.googleusercontent.com/abc", 99999)
	require.NoError(st, err)
	assert.Equal(st, "https://lh3.googleusercontent.com/abc=w1200-h1200-l90-rj", u, "sizes are clamped")
	u, err = src.coverURL("https://i.ytimg.com/vi/x/hq.jpg?sqp=1", 300)
	require.NoError(st, err)
	assert.Equal(st, "https://i.ytimg.com/vi/x/hq.jpg?sqp=1", u, "ytimg thumbnails have fixed sizes")

	st.Step("a bad answer is an error, not a file")
	srv.assets["/page=w544-h544-l90-rj"] = []byte("<html>not an image</html>")
	srv.moved["/away=w544-h544-l90-rj"] = "https://evil.example/x"
	_, err = src.Cover(t.Context(), srv.URL+"/page", 0)
	assert.ErrorContains(st, err, "unexpected")
	_, err = src.Cover(t.Context(), srv.URL+"/missing", 0)
	assert.ErrorContains(st, err, "404")
	_, err = src.Cover(t.Context(), srv.URL+"/away", 0)
	assert.ErrorIs(st, err, source.ErrRedirected, "a redirect off the host list is refused")
}

func TestAPlaceholderIsNoCoverAndAskedForOnce(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	for _, size := range []string{"300", "512"} {
		srv.moved["/mix=w"+size+"-h"+size+"-l90-rj"] = "https://www.gstatic.com/youtube/media/placeholder.png"
	}
	dir := t.TempDir()
	for _, size := range []int{300, 300, 512} { // each a start of the app
		src := coreSource(t, srv)
		src.coverDir = dir
		_, err := src.Cover(t.Context(), srv.URL+"/mix", size)
		require.ErrorIs(t, err, source.ErrNoCover)
		require.NotErrorIs(t, err, source.ErrRedirected)
	}
	assert.Equal(t, 1, srv.count("asset:/mix"))
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)

	// It may have got one since.
	old := time.Now().Add(-8 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, files[0].Name()), old, old))
	clear(srv.moved)
	srv.assets["/mix=w300-h300-l90-rj"] = coreImage(t)
	src := coreSource(t, srv)
	src.coverDir = dir
	_, err = src.Cover(t.Context(), srv.URL+"/mix", 300)
	assert.NoError(t, err)
}
