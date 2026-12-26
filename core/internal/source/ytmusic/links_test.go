package ytmusic

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

func TestLinkedTrackKnowsYouTubeLinksOnly(t *testing.T) {
	tests := []struct {
		link string
		want string // video id, "" when not ours
	}{
		{"https://music.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ"},
		{"https://music.youtube.com/watch?v=dQw4w9WgXcQ&list=RDAMVMx", "dQw4w9WgXcQ"},
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ"},
		{"https://youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ"},
		{"http://m.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ"},
		{"https://youtu.be/dQw4w9WgXcQ?t=3", "dQw4w9WgXcQ"},
		{"https://music.youtube.com/playlist?list=PL123", ""},
		{"https://music.youtube.com/watch?v=short", ""},
		{"https://music.youtube.com/watch?v=dQw4w9WgXcQ%2F..", ""},
		{"https://evil.example/watch?v=dQw4w9WgXcQ", ""},
		{"https://youtube.com.evil.example/watch?v=dQw4w9WgXcQ", ""},
		{"ftp://youtu.be/dQw4w9WgXcQ", ""},
		{"dQw4w9WgXcQ", ""},
	}
	s := &Source{}
	for _, tt := range tests {
		got, ok := s.LinkedTrack(tt.link)
		assert.Equal(t, tt.want != "", ok, tt.link)
		assert.Equal(t, tt.want, got.ID, tt.link)
		if ok {
			assert.Equal(t, "https://i.ytimg.com/vi/"+tt.want+"/mqdefault.jpg", got.CoverID, "a cover without a request")
		}
	}
}

// A picture address becomes the cover id the source sizes itself.
func TestLinkedCover(t *testing.T) {
	tests := []struct{ url, want string }{
		{"https://lh3.googleusercontent.com/abc=w544-h544-l90-rj", "https://lh3.googleusercontent.com/abc"},
		{"https://i.ytimg.com/vi/x/hqdefault.jpg", "https://i.ytimg.com/vi/x/hqdefault.jpg"},
		{"https://evil.example/cover.jpg", ""},
		{"file:///etc/passwd", ""},
	}
	s := &Source{}
	for _, tt := range tests {
		got, ok := s.LinkedCover(tt.url)
		assert.Equal(t, tt.want, got, tt.url)
		assert.Equal(t, tt.want != "", ok, tt.url)
	}
}

// Many tracks are described by one request; what the service doesn't answer for is left out.
func TestTracksByID(t *testing.T) {
	srv := newCoreServer(t)
	srv.queue = []byte(`{"queueDatas":[
		{"content":{"playlistPanelVideoRenderer":{"videoId":"aaaaaaaaaaa","title":{"runs":[{"text":"One"}]},"lengthText":{"runs":[{"text":"3:05"}]},
			"longBylineText":{"runs":[{"text":"Ann","navigationEndpoint":{"browseEndpoint":{"browseId":"UCann","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_ARTIST"}}}}},{"text":" • "},
				{"text":"Record","navigationEndpoint":{"browseEndpoint":{"browseId":"MPREb_rec","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_ALBUM"}}}}}]}}}}
	]}`)
	s := coreSource(t, srv)
	got, err := s.TracksByID(coreCtx(t), []string{"aaaaaaaaaaa", "bbbbbbbbbbb", "not an id"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, source.Track{Library: "yt", ID: "aaaaaaaaaaa", Title: "One", Artist: "Ann", ArtistID: "UCann",
		Artists: []source.ArtistRef{{ID: "UCann", Name: "Ann"}}, Album: "Record", AlbumID: "MPREb_rec", Duration: 185}, got[0])
	assert.Equal(t, []string{"aaaaaaaaaaa", "bbbbbbbbbbb"}, srv.asked, "only video ids are sent")
}
