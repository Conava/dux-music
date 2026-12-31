package recommend

import (
	"math"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// autoplayShelf is where the history counts what autoplay's picks met with.
const autoplayShelf = "autoplay"

func (st *trackStat) known() bool { return st != nil && st.weight+st.markWeight > 0 }

func (st *trackStat) taste() float64 {
	return (st.liking + st.mark) / (st.weight + st.markWeight + trackDoubt)
}

// lasting is the taste without the mood of the last weeks.
func (st *trackStat) lasting() float64 {
	return (st.slow + st.mark) / (st.slowWeight + st.markWeight + trackDoubt)
}

// Taste is how much the listener likes a track, from -1 to 1; 0 is unknown.
// One never heard takes part of its artist's.
func (m *Model) Taste(t source.Track) float64 {
	if st := m.tracks[t.Ref()]; st.known() {
		return st.taste()
	}
	return unheardShare * m.tasteOf(m.trackKeys(t))
}

func (m *Model) tasteOf(keys []string) float64 {
	if len(keys) == 0 {
		return 0
	}
	if a := m.artists[keys[0]]; a != nil {
		return a.taste
	}
	return 0
}

// ArtistTaste is the same of an artist.
func (m *Model) ArtistTaste(library, id, name string) float64 {
	return m.tasteOf([]string{m.key(library, id, name)})
}

// AlbumTaste is the same of an album.
func (m *Model) AlbumTaste(a source.Album) float64 {
	al := m.albums[source.Ref{Library: a.Library, ID: a.ID}]
	if al == nil || al.weight+math.Abs(al.mark) == 0 {
		return unheardShare * m.tasteOf(m.albumKeys(a))
	}
	return (al.liking + al.mark) / (al.weight + math.Abs(al.mark) + albumDoubt)
}

// Visibility is how much an artist's suggestions are held back or helped, 0.7 to
// 1.2 by what was done with them and 0.4 by the user's wish; exactly 1 without data.
func (m *Model) Visibility(library, id, name string) float64 {
	return m.visibility([]string{m.key(library, id, name)})
}

func (m *Model) visibility(keys []string) float64 {
	if len(keys) == 0 {
		return 1
	}
	if v, ok := m.visible[keys[0]]; ok {
		return v
	}
	return 1
}

func (m *Model) fatigue(k itemKey) float64 {
	if f, ok := m.tired[k]; ok {
		return f
	}
	return 1
}

// rest keeps what was just heard from being suggested as something new.
func (m *Model) rest(ref source.Ref) float64 {
	st := m.tracks[ref]
	if st == nil || st.listens == 0 {
		return 1
	}
	if m.skipped(st) < 1 {
		return skippedRest
	}
	r := 1 - math.Exp(-max(m.daysAgo(st.last), 0)/restDays)
	return r / (1 + math.Pow(float64(st.recent)/heavyRotation, 2))
}

// skipped is below 1 for a track skipped early lately.
func (m *Model) skipped(st *trackStat) float64 {
	within := func(at int64, d time.Duration) bool { return at > 0 && m.now.Sub(time.Unix(at, 0)) < d }
	switch {
	case within(st.autoSkipped, skippedFor):
		return skippedRest
	case within(st.pickSkipped, pickSkippedFor):
		return pickSkippedRest
	}
	return 1
}

// Weigh is the factor autoplay gives a candidate for the listener's taste, how
// the artist's suggestions were met and skips of late. It is exactly 1 for a
// track nothing is known about.
func (m *Model) Weigh(t source.Track) float64 {
	w := math.Exp(tasteSway*m.Taste(t)) * m.visibility(m.trackKeys(t))
	if st := m.tracks[t.Ref()]; st != nil {
		w *= m.skipped(st)
	}
	return w
}

// unknown says the listener hardly knows the artist and wasn't shown them often.
func (m *Model) unknown(keys []string) bool {
	return m.unheard(keys) && m.exposedDays[keys[0]] < unknownExposed
}

func (m *Model) unheard(keys []string) bool {
	if len(keys) == 0 {
		return false
	}
	a := m.artists[keys[0]]
	return a == nil || a.listens < unknownListens && !a.followed
}
