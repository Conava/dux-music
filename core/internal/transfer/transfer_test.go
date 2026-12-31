package transfer

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

type report struct {
	at     time.Duration
	items  int
	tracks int
	stale  bool
}

func TestChangesAreReportedTogetherAndNeverTooOften(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []report
		start := time.Now()
		n := &Notifier{Every: time.Second, Report: func(items []Ref, tracks []source.Ref, stale bool) {
			got = append(got, report{time.Since(start), len(items), len(tracks), stale})
		}}
		album := []Ref{{"l", source.ItemAlbum, "A"}}
		track := func(i int) source.Ref { return source.Ref{Library: "l", ID: fmt.Sprint(i)} }

		n.Touch(nil)
		n.Touch(album, track(0))
		synctest.Wait()
		for i := range 10 {
			n.Touch(album, track(i%3))
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(time.Minute)
		var many []source.Ref
		for i := range MaxTracks + 1 {
			many = append(many, track(i))
		}
		n.Touch(nil, many...)
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, []report{{0, 1, 1, false}, {time.Second, 1, 3, false}, {time.Minute + 500*time.Millisecond, 0, 0, true}}, got)

		n.Touch(album)
		synctest.Wait()
		n.Touch(album)
		n.Close()
		n.Touch(album)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.Len(t, got, 4, "nothing after Close")
	})
}

func TestAnItemIsAsFarAsItsTracks(t *testing.T) {
	ref := Ref{"l", source.ItemAlbum, "A"}
	track := func(state, code string) Track { return Track{State: state, Code: code} }
	for _, c := range []struct {
		name   string
		tracks []Track
		want   Item
	}{
		{"all there or left out", []Track{track(Done, ""), track(Skipped, "big"), track(Skipped, "age"), track(Skipped, "big")},
			Item{State: Done, Done: 1, Total: 4, Skipped: []Skip{{"big", 2}, {"age", 1}}}},
		{"waiting gives the first reason", []Track{track(Pending, "offline"), track(Pending, "metered")},
			Item{State: Waiting, Code: "offline", Total: 2}},
		{"one that can go on makes it active", []Track{track(Pending, "offline"), track(Pending, ""), track(Pending, "metered")},
			Item{State: Active, Total: 3}},
		{"a running one too", []Track{track(Active, ""), track(Pending, "offline")}, Item{State: Active, Total: 2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Item{Ref: ref, State: Idle, Total: len(c.tracks)}
			for _, tr := range c.tracks {
				got.Add(tr)
			}
			got.Settle()
			c.want.Ref = ref
			assert.Equal(t, c.want, got)
		})
	}
}
