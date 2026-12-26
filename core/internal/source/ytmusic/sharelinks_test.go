package ytmusic

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/source"
)

func TestParseLinkReadsItemsAndRefusesEverythingElse(t *testing.T) {
	track := source.LinkTarget{Kind: source.ItemTrack, ID: "dQw4w9WgXcQ"}
	tests := []struct {
		link string
		want source.LinkTarget // zero when refused
	}{
		{"https://music.youtube.com/watch?v=dQw4w9WgXcQ&list=RDAMVMx&si=abc", track},
		{"  https://youtu.be/dQw4w9WgXcQ?si=abc\n", track},
		{"https://music.youtube.com/playlist?list=PLabc_-123", source.LinkTarget{Kind: source.ItemPlaylist, ID: "PLabc_-123"}},
		{"https://www.youtube.com/playlist?list=OLAK5uy_abc", source.LinkTarget{Kind: source.ItemPlaylist, ID: "OLAK5uy_abc"}},
		{"https://music.youtube.com/browse/VLPLabc", source.LinkTarget{Kind: source.ItemPlaylist, ID: "PLabc"}},
		{"https://music.youtube.com/browse/MPREb_abc123", source.LinkTarget{Kind: source.ItemAlbum, ID: "MPREb_abc123"}},
		{"https://music.youtube.com/channel/UCabc123", source.LinkTarget{Kind: source.ItemArtist, ID: "UCabc123"}},
		{"https://music.youtube.com/browse/UCabc123", source.LinkTarget{Kind: source.ItemArtist, ID: "UCabc123"}},
		{"https://music.youtube.com/channel/notachannel", source.LinkTarget{}},
		{"https://music.youtube.com/browse/FEmusic_home", source.LinkTarget{}},
		{"https://music.youtube.com/playlist?list=../../etc", source.LinkTarget{}},
		{"https://music.youtube.com/channel/UCabc/../../x", source.LinkTarget{}},
		{"https://music.youtube.com.evil.example/playlist?list=PLabc", source.LinkTarget{}},
		{"https://evil.example@music.youtube.com.example/watch?v=dQw4w9WgXcQ", source.LinkTarget{}},
		{"javascript://music.youtube.com/playlist?list=PLabc", source.LinkTarget{}},
		{"https://music.youtube.com/playlist?list=PL\x00abc", source.LinkTarget{}},
		{"https://music.youtube.com/playlist?list=PLabc&x=" + strings.Repeat("a", 3000), source.LinkTarget{}},
		{"never gonna give you up", source.LinkTarget{}},
	}
	for _, tt := range tests {
		got, ok := (&Source{}).ParseLink(tt.link)
		assert.Equal(t, tt.want != source.LinkTarget{}, ok, tt.link)
		assert.Equal(t, tt.want, got, tt.link)
	}
}

// What is copied can be pasted again.
func TestShareLinkRoundTrips(t *testing.T) {
	s := &Source{}
	for _, want := range []source.LinkTarget{
		{Kind: source.ItemTrack, ID: "dQw4w9WgXcQ"},
		{Kind: source.ItemAlbum, ID: "MPREb_abc123"},
		{Kind: source.ItemArtist, ID: "UCabc123"},
		{Kind: source.ItemPlaylist, ID: "PLabc"},
	} {
		link, ok := s.ShareLink(want.Kind, want.ID)
		assert.True(t, ok, want.Kind)
		assert.True(t, strings.HasPrefix(link, "https://music.youtube.com/"), link)
		got, ok := s.ParseLink(link)
		assert.True(t, ok, link)
		assert.Equal(t, want, got)
	}
	// Liked Music is the account's own, and uploads have no public page.
	for _, private := range [][2]string{{source.ItemPlaylist, "LM"}, {source.ItemArtist, "FEmusic_library_privately_owned_artist_detail"}, {source.ItemTrack, "a b"}, {"genre", "x"}} {
		_, ok := s.ShareLink(private[0], private[1])
		assert.False(t, ok, private)
	}
}

// An account-less library shares links too; a kind without them doesn't claim to.
func TestLinkSharingIsACapability(t *testing.T) {
	assert.Contains(t, source.Capabilities(newAnonymous(&Source{discovery: &discovery{}})), source.CapShareLinks)
}
