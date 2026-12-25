package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	duxipc "github.com/duxlabs-dev/dux-go/ipc"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/library"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/recommend"
	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

// shelfSource is a library whose tracks are in the index; it can shuffle.
type shelfSource struct {
	markedSource
	tracks []source.Track
}

func (s *shelfSource) TrackCount(context.Context) (int, error) { return len(s.tracks), nil }
func (s *shelfSource) RandomTracks(_ context.Context, n int) ([]source.Track, error) {
	return source.Window(s.tracks, 0, n), nil
}

// recsRig is the feature over a real library index and history, with artists
// of ten tracks each.
type recsRig struct {
	libs   *library.Manager
	store  *history.Store
	svc    *recommend.Service
	tracks []source.Track
}

func newRecsRig(t *testing.T, artists int) *recsRig {
	ctx := t.Context()
	index := openLibrary(t)
	t.Cleanup(func() { index.Close() })
	src := &shelfSource{}
	rig := &recsRig{libs: library.NewManager(index, source.Registry{"fake": func(l source.Library, _ source.Env) (source.Source, error) {
		src.lib = l
		return src, nil
	}}, source.Env{})}
	t.Cleanup(rig.libs.Close)
	require.NoError(t, rig.libs.Load(ctx))
	lib, err := rig.libs.Add(ctx, "fake", "Music", map[string]any{}, nil)
	require.NoError(t, err)
	for a := range artists {
		name := fmt.Sprintf("artist %d", a)
		album := source.Album{ID: "al" + name, Name: "of " + name, Artist: name, ArtistID: "ar" + name}
		require.NoError(t, index.AddServerAlbum(ctx, lib.ID, album, true))
		for i := range 10 {
			track := source.Track{Library: lib.ID, ID: fmt.Sprintf("t%d-%d", a, i), Title: fmt.Sprintf("song %d-%d", a, i), Artist: name, ArtistID: album.ArtistID,
				Artists: []source.ArtistRef{{ID: album.ArtistID, Name: name}}, Album: album.Name, AlbumID: album.ID, AlbumArtist: name, Genre: "Rock", Duration: 200}
			require.NoError(t, index.AddServerTrack(ctx, lib.ID, track))
			rig.tracks = append(rig.tracks, track)
		}
	}
	src.tracks = rig.tracks
	rig.store, err = history.Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	require.NoError(t, err)
	t.Cleanup(func() { rig.store.Close() })
	rig.svc = recommend.New(recommend.Config{History: func() *history.Store { return rig.store }, Catalog: suggestible{catalog{rig.libs}}})
	historyStore.Store(rig.store)
	recommender.Store(rig.svc)
	t.Cleanup(func() { historyStore.Store(nil); recommender.Store(nil) })
	return rig
}

func TestAutoplayLeavesOutHiddenArtistsAndWhatWasSkippedLately(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := t.Context()
	rig := newRecsRig(t, 4)
	next := continueQueue(rig.libs)
	seeds := rig.tracks[:1]
	count := func(mode string, of func(source.Track) bool) (n, all int) {
		for range 40 {
			ts, why, err := next(ctx, mode, seeds, map[source.Ref]bool{})
			require.NoError(s, err)
			require.Len(s, ts, continueTracks)
			for _, t := range ts {
				all++
				if of(t) {
					n++
				}
				if mode == player.ContinueSimilar {
					assert.Positive(s, why[t.Ref()].Policy)
					assert.NotEmpty(s, why[t.Ref()].Signal)
				}
			}
		}
		return n, all
	}
	hidden := func(t source.Track) bool { return t.Artist == "artist 2" }

	s.Step("without any history every artist comes up")
	n, _ := count(player.ContinueSimilar, hidden)
	assert.Positive(s, n)

	s.Step("skipped lately comes up far less")
	skipped := func(t source.Track) bool { return t.Artist == "artist 1" }
	before, _ := count(player.ContinueSimilar, skipped)
	for i, t := range rig.tracks[10:20] {
		_, err := rig.store.Record(ctx, player.Listen{Seq: uint64(i + 1), Track: t, Start: time.Now().Add(-time.Hour).Unix(), Heard: 4, Duration: 200, Began: player.BeganAuto, End: player.EndNext, Auto: true})
		require.NoError(s, err)
	}
	require.NoError(s, rig.svc.Prepare(ctx))
	after, _ := count(player.ContinueSimilar, skipped)
	assert.Less(s, after, before/2)

	s.Step("hidden never does, also when the queue goes on at random")
	require.NoError(s, rig.svc.Hide(ctx, recommend.Artist{Artist: "Artist 2"}))
	for _, mode := range []string{player.ContinueSimilar, player.ContinueRandom} {
		n, all := count(mode, hidden)
		assert.Zero(s, n, mode)
		assert.Positive(s, all)
	}
}

func TestRecsAnswerOverIPC(t *testing.T) {
	s := testenv.NewSteps(t)
	rig := newRecsRig(t, 30)
	handle := recommend.Handler(recommender.Load, func(_ context.Context, h *recommend.Home) {
		finishHome(ipc.Deps{Libraries: rig.libs, Stats: rig.store, Ctx: t.Context()}, h)
	})
	ask := func(method string, params map[string]any, out any) string {
		server, client := net.Pipe()
		defer server.Close()
		defer client.Close()
		go handle(t.Context(), duxipc.NewConnWriter(server), ipc.Request{ID: 1, Method: method, Params: params})
		require.NoError(s, client.SetReadDeadline(time.Now().Add(testenv.Wait)))
		var resp struct {
			Error  string          `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		require.NoError(s, json.NewDecoder(bufio.NewReader(client)).Decode(&resp))
		if out != nil && resp.Error == "" {
			require.NoError(s, json.Unmarshal(resp.Result, out))
		}
		return resp.Error
	}
	type home struct {
		Day       string
		Preparing bool
		Shelves   []struct {
			ID    string
			Items []map[string]any
		}
	}
	var h home
	require.Empty(s, ask("recs.home", nil, &h))
	assert.True(s, h.Preparing)

	s.Step("shelves of the library's own, with what each item is and why it is there")
	require.NoError(s, rig.svc.Prepare(t.Context()))
	require.Empty(s, ask("recs.home", nil, &h))
	require.NotEmpty(s, h.Shelves)
	first := h.Shelves[0].Items[0]
	assert.Equal(s, "album", first["kind"])
	assert.NotEmpty(s, first["title"])
	assert.Equal(s, map[string]any{"code": "fresh"}, first["reason"])

	s.Step("hide and unhide an artist by name")
	artist := map[string]any{"library": first["library"], "artistId": first["artistId"], "artist": first["artist"]}
	require.Empty(s, ask("recs.hide", artist, nil))
	var hidden []map[string]any
	require.Empty(s, ask("recs.hidden", nil, &hidden))
	require.Len(s, hidden, 1)
	assert.Equal(s, first["artist"], hidden[0]["artist"])
	require.Empty(s, ask("recs.unhide", map[string]any{"artist": first["artist"]}, nil))
	require.Empty(s, ask("recs.hidden", nil, &hidden))
	assert.Empty(s, hidden)
	assert.NotEmpty(s, ask("recs.hide", nil, nil))
}
