package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/sponsorblock"
)

func TestOnlyMusicVideosAreToldToSponsorBlock(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = w.Write([]byte(`[{"videoID":"videoVideo1","segments":[{"segment":[0,12],"category":"music_offtopic","actionType":"skip","videoDuration":200}]}]`))
	}))
	t.Cleanup(srv.Close)
	isVideo := func(_ context.Context, t source.Track) bool { return t.ID == "videoVideo1" }
	spans := offtopicSpans(isVideo, sponsorblock.New(srv.URL, t.TempDir(), "dmusic/test"))

	assert.Empty(t, spans(t.Context(), source.Track{ID: "songSongSo1"}))
	assert.Zero(t, asked.Load(), "a song is never asked about")
	assert.Equal(t, []player.Span{{Start: 0, End: 12, VideoDuration: 200}}, spans(t.Context(), source.Track{ID: "videoVideo1"}))
}
