package aifilter

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seed notes and checks labelled+clean tracks of one artist and album.
func seed(t *testing.T, c *Checker, artist, album string, labelled, clean int) {
	t.Helper()
	var all []string
	for i := range labelled + clean {
		id := fmt.Sprintf("%s%03d", artist[:8], i)
		all = append(all, id)
		c.NoteTrack(id, artist, album)
	}
	got := c.Check(context.Background(), all, 10*time.Second)
	for _, id := range all {
		require.NotEqual(t, Unknown, got[id], id)
	}
}

func evidenceServer(t *testing.T, artist string, labelled int) *labelServer {
	var ids []string
	for i := range labelled {
		ids = append(ids, fmt.Sprintf("%s%03d", artist[:8], i))
	}
	return newLabelServer(t, ids...)
}

// An artist needs a clear majority of its checked tracks labelled, an album all of them.
func TestAnArtistOrAlbumIsAIOnlyWhenItsCheckedTracksAreClearlyLabelled(t *testing.T) {
	const artist, album = "UCartistAAAAAAAAAAAAAAAA", "MPREb_albumBBBB"
	for name, c := range map[string]struct {
		onAlbum         bool
		labelled, clean int
		want            bool
	}{
		"artist: nothing checked":                       {false, 0, 0, false},
		"artist: two labelled, not enough":              {false, 2, 0, false},
		"artist: three labelled":                        {false, 3, 0, true},
		"artist: three labelled and one clean":          {false, 3, 1, false},
		"artist: nine labelled and one clean":           {false, 9, 1, true},
		"artist: eight labelled and one clean":          {false, 8, 1, false},
		"artist: a long catalog with a few clean":       {false, 30, 3, true},
		"artist: a long catalog with more than a tenth": {false, 30, 4, false},
		"artist: a human with a few labelled":           {false, 3, 20, false},
		"artist: a human with one labelled":             {false, 1, 12, false},
		"artist: clean tracks only":                     {false, 0, 15, false},
		"album: one labelled track":                     {true, 1, 0, false},
		"album: two labelled":                           {true, 2, 0, true},
		"album: two and one clean":                      {true, 2, 1, false},
		"album: all of a long one":                      {true, 11, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			// the labelled ones are the first c.labelled ids, as evidenceServer names them
			srv := evidenceServer(t, artist, c.labelled)
			ck := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL}))
			on := ""
			if c.onAlbum {
				on = album
			}
			seed(t, ck, artist, on, c.labelled, c.clean)
			got := ck.ArtistAI(artist)
			if c.onAlbum {
				got = ck.AlbumAI(album)
			}
			assert.Equal(t, c.want, got)
		})
	}
}

func TestEvidenceFlipsBackExpiresAndSurvivesARestart(t *testing.T) {
	const artist = "UCartistCCCCCCCCCCCCCCCC"
	st := testenv.NewSteps(t)
	srv := evidenceServer(t, artist, 3)
	clk, dir := testClock(), t.TempDir()
	ck := newTestChecker(t, srv, clk, dir)
	labelled := []string{"UCartist000", "UCartist001", "UCartist002"}

	st.Step("tracks whose verdict was known before they were noted count when they are")
	ck.Check(context.Background(), labelled, 0)
	assert.False(st, ck.ArtistAI(artist))
	for _, id := range labelled {
		ck.NoteTrack(id, artist, "")
	}
	require.True(st, ck.ArtistAI(artist))

	st.Step("kept next to the verdicts")
	ck.Flush()
	assert.True(st, newTestChecker(t, srv, clk, dir).ArtistAI(artist))

	st.Step("one clean track in four flips it back")
	ck.NoteTrack("UCartist900", artist, "")
	require.Equal(st, Clean, check(ck, "UCartist900", 0))
	assert.False(st, ck.ArtistAI(artist))

	st.Step("only so many tracks of an artist are kept")
	var more []string
	for i := range 3 * evidencePerSubject {
		id := fmt.Sprintf("UCartist%03d", 100+i)
		more = append(more, id)
		ck.NoteTrack(id, artist, "")
	}
	ck.Check(context.Background(), more, 0)
	func() {
		ck.mu.Lock()
		defer ck.mu.Unlock()
		assert.LessOrEqual(st, len(ck.evid["A"+artist].clean)+len(ck.evid["A"+artist].labelled), evidencePerSubject)
	}()

	st.Step("and the evidence expires")
	clk.advance(22 * 24 * time.Hour)
	labelledN, cleanN := ck.evidenceCounts("A" + artist)
	assert.Zero(st, labelledN+cleanN)

	st.Step("a track whose verdict changes counts once, with the new one")
	srv.mu.Lock()
	srv.labeled["UCartist900"] = true
	srv.mu.Unlock()
	ck.NoteTrack("UCartist900", artist, "")
	require.Equal(st, AI, check(ck, "UCartist900", 0))
	ck.mu.Lock()
	defer ck.mu.Unlock()
	assert.NotContains(st, ck.evid["A"+artist].clean, "UCartist900")
	assert.Contains(st, ck.evid["A"+artist].labelled, "UCartist900")
}
