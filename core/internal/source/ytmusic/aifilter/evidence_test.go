package aifilter

import (
	"context"
	"fmt"
	"testing"
	"time"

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

func TestEvidenceAboutAnArtistFlipsBackAndExpires(t *testing.T) {
	const artist = "UCartistCCCCCCCCCCCCCCCC"
	srv := evidenceServer(t, artist, 3)
	clk := &clock{}
	clk.now.Store(1_000_000)
	ck := newTestChecker(t, srv, clk, "")
	seed(t, ck, artist, "", 3, 0)
	require.True(t, ck.ArtistAI(artist))

	// a clean track of the artist arrives: three of four is not clear
	ck.NoteTrack("UCartist900", artist, "")
	require.Equal(t, Clean, ck.Check(context.Background(), []string{"UCartist900"}, 0)["UCartist900"])
	assert.False(t, ck.ArtistAI(artist), "one clean track in four flips it back")

	clk.advance(22 * 24 * time.Hour)
	assert.False(t, ck.ArtistAI(artist), "and the evidence expires")
}

func TestEvidenceSurvivesARestartAndLateVerdictsCount(t *testing.T) {
	const artist = "UCartistDDDDDDDDDDDDDDDD"
	dir := t.TempDir()
	srv := evidenceServer(t, artist, 3)
	ck := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: dir}))
	seed(t, ck, artist, "", 3, 0)
	require.True(t, ck.ArtistAI(artist))
	ck.Flush()

	again := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL, Dir: dir}))
	assert.True(t, again.ArtistAI(artist), "kept next to the verdicts")

	// tracks whose verdict was known before they were noted count when they are
	other := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL}))
	ids := []string{"UCartist000", "UCartist001", "UCartist002"}
	other.Check(context.Background(), ids, 0)
	assert.False(t, other.ArtistAI(artist))
	for _, id := range ids {
		other.NoteTrack(id, artist, "")
	}
	assert.True(t, other.ArtistAI(artist))
}

func TestEvidenceIsBoundedPerArtist(t *testing.T) {
	const artist = "UCartistEEEEEEEEEEEEEEEE"
	srv := newLabelServer(t)
	ck := closed(t, NewChecker(CheckerOptions{Client: srv.Client(), Base: srv.URL}))
	var ids []string
	for i := range 3 * evidencePerSubject {
		id := fmt.Sprintf("UCartist%03d", i)
		ids = append(ids, id)
		ck.NoteTrack(id, artist, "")
	}
	ck.Check(context.Background(), ids, 0)
	ck.mu.Lock()
	defer ck.mu.Unlock()
	assert.LessOrEqual(t, len(ck.evid["A"+artist].clean), evidencePerSubject)
}
