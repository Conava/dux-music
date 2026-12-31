package main

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/similar"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A seed far into a long playlist still finds it, with the full length.
func TestPlaylistSetMatchesPastTheSample(t *testing.T) {
	seed := source.Track{Library: "L", ID: "seed"}
	var long []source.Track
	for i := range 400 {
		long = append(long, source.Track{Library: "L", ID: fmt.Sprintf("t%d", i)})
	}
	long[350] = seed

	set := newPlaylistSet()
	set.add("long", long)
	set.add("other", long[:10])
	out := map[string]similar.Playlist{}
	set.match([]source.Ref{seed.Ref()}, 100, "L\x00", out)

	require.Contains(t, out, "L\x00long")
	assert.NotContains(t, out, "L\x00other")
	pl := out["L\x00long"]
	assert.Equal(t, 400, pl.Len)
	assert.Equal(t, []source.Ref{seed.Ref()}, pl.Seeds)
	assert.Len(t, pl.Tracks, 100)
}

type aiSource struct {
	source.Source
	hide  map[string]bool
	asked int
}

func (a *aiSource) SetHideAI(bool) {}
func (a *aiSource) LeaveOutAI(_ context.Context, ts []source.Track) []source.Track {
	a.asked += len(ts)
	return slices.DeleteFunc(slices.Clone(ts), func(t source.Track) bool { return a.hide[t.ID] })
}

func TestAContinueChecksOnlyItsPicksAndDropsWhatAServiceHides(t *testing.T) {
	yt := &aiSource{hide: map[string]bool{"b": true, "s": true}}
	picks := []source.Track{{Library: "yt", ID: "a"}, {Library: "yt", ID: "b"}, {Library: "local", ID: "b"}, {Library: "yt", ID: "c"}, {Library: "yt", ID: "s"}}
	got := leaveOutAI(t.Context(), picks, func(lib string) source.Source {
		if lib == "yt" {
			return yt
		}
		return nil
	}, func(t source.Track) bool { return t.ID == "s" })
	assert.Equal(t, []source.Track{picks[0], picks[2], picks[3], picks[4]}, got,
		"a track of a source that can't filter stays, and so does a saved one the service labels")
	assert.Equal(t, 3, yt.asked, "saved picks aren't asked about")
}
