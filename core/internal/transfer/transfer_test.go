package transfer

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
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
