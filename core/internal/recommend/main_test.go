package recommend

import (
	"fmt"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// noon is a Thursday.
var noon = time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC)

// song is track n of an artist, on an album of its own.
func song(artist string, n int) source.Track {
	return source.Track{Library: "l", ID: fmt.Sprintf("%s-%d", artist, n), Title: fmt.Sprintf("%s song %d", artist, n), Artist: artist, ArtistID: "id-" + artist,
		Album: artist + " album", AlbumID: "album-" + artist, Duration: 200}
}

// diary builds the records of a listener.
type diary struct {
	Records
	rows map[source.Ref]int64
}

func newDiary() *diary {
	return &diary{Records: Records{Tracks: map[int64]source.Track{}, Origins: map[int64]player.Origin{}}, rows: map[source.Ref]int64{}}
}

// hear adds a listen of seconds as h says it began and ended, picked by hand
// and played to the end or skipped when h doesn't.
func (l *diary) hear(t source.Track, at time.Time, seconds float64, h history.Heard) {
	row, ok := l.rows[t.Ref()]
	if !ok {
		row = int64(len(l.rows) + 1)
		l.rows[t.Ref()], l.Tracks[row] = row, t
	}
	h.Track, h.At, h.Local, h.Seconds, h.Duration = row, at.Unix(), at.Unix(), seconds, t.Duration
	if h.Began == "" && !h.Imported {
		h.Began = player.BeganPicked
	}
	if h.End == "" && !h.Imported {
		h.End = player.EndPlayed
		if seconds < t.Duration*fullShare {
			h.End = player.EndNext
		}
	}
	h.Counted = seconds >= t.Duration/2
	l.Listens = append(l.Listens, h)
}

// suggest adds a day of a suggested track.
func (l *diary) suggest(t source.Track, daysAgo int, what history.SuggestionDay) {
	what.Day, what.Library, what.Kind, what.ID = dayCode(today(noon)-daysAgo), t.Library, source.ItemTrack, t.ID
	what.Artist, what.ArtistID = t.Artist, t.ArtistID
	if what.Shelf == "" {
		what.Shelf = ShelfDiscover
	}
	l.Suggestions = append(l.Suggestions, what)
}

func ago(days float64) time.Time { return noon.Add(-time.Duration(days * float64(day))) }
