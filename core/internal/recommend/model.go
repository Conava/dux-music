// Package recommend works out from the listening history what the listener
// likes and which suggestions were taken up or ignored, and puts Home's own
// shelves together from that. Everything it reads and keeps is on this device.
package recommend

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/match"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Records is what the model is made of.
type Records struct {
	Tracks      map[int64]source.Track
	Origins     map[int64]player.Origin
	Listens     []history.Heard
	Server      []history.ServerPlays
	Reactions   []history.Reaction
	Suggestions []history.SuggestionDay
	// Favorites are the libraries' present ones, for those set before the
	// history began.
	Favorites source.SearchResult
	// Songs are what the libraries that are on hold, each with its title and
	// artists only.
	Songs []source.Track
}

type itemKey struct{ kind, library, id string }

// slots are the parts of the day, workday and weekend apart.
const slots = 12

// partStarts are the hours the parts of a day begin at.
var partStarts = []int{0, 5, 9, 12, 17, 21}

func slotOf(local time.Time) int {
	part := 0
	for i, h := range partStarts {
		if local.Hour() >= h {
			part = i
		}
	}
	if d := local.Weekday(); d == time.Saturday || d == time.Sunday {
		part += len(partStarts)
	}
	return part
}

type trackStat struct {
	track source.Track
	keys  []string
	first *artistStat
	// liking and weight are the sums of taste, slow the same without the mood.
	liking, weight, slow, slowWeight float64
	// What the artist gets of it, after the limit per day.
	artistLiking, artistWeight float64
	mark, markWeight           float64
	// heart, rated and listed are mark by its kind: like, rating and playlist.
	heart, rated, listed float64
	liked                bool
	markedAt             int64

	listens, finished, early, plays, recent int
	// lately is how often it was heard to the end in the last month.
	lately int
	// finishedDays are the days with a finished listen.
	finishedDays int
	last         int64
	autoSkipped  int64
	pickSkipped  int64
	slots        [slots]float64

	day, sameDay, finishedDay int
}

type artistStat struct {
	name     string
	followed bool
	// taste is worked out last.
	taste          float64
	listens        int
	last           int64
	liking, weight float64

	day  int
	used float64
}

type albumStat struct{ liking, weight, mark float64 }

type exposure struct{ exposed, taken float64 }

// Model is what the history says at one moment; it doesn't change.
type Model struct {
	now time.Time
	// generation is the history's when it was read.
	generation int
	tracks     map[source.Ref]*trackStat
	artists    map[string]*artistStat
	albums     map[source.Ref]*albumStat
	// names are the artist keys of ids whose name another record knows.
	names map[source.Ref]string
	// folded are the keys of the names met while it was made; read only after.
	folded map[string]string
	// unfollowed are the artists whose follow was taken back.
	unfollowed map[source.Ref]bool

	visible     map[string]float64
	exposedDays map[string]float64
	takenDays   map[string]float64
	// takenOn is the last day a suggestion of the artist was taken up.
	takenOn  map[string]int
	rate     float64
	tired    map[itemKey]float64
	rejected map[itemKey]bool

	genres  map[string]float64
	slots   [slots]float64
	listens int
	since   int64
	// distinct is how many tracks were heard.
	distinct int
	started  []startedList
	// songs are the libraries', loved what was played or is a favorite; they are
	// matched when first asked for, since most builds don't need it.
	songs, loved []source.Track
	matched      sync.Once
	held, taken  map[string]bool
}

// startedList is an album or playlist something was played from lately.
type startedList struct {
	origin player.Origin
	last   int64
	tracks map[source.Ref]bool
	days   map[int]bool
	from   source.Track
	// chosen says the listener started it, rather than tracks of it.
	chosen bool
}

// ArtistKey tells an artist apart in every library: by the folded name, or by
// library and id for one without a name.
func ArtistKey(library, id, name string) string {
	if name = source.NameKey(name); name != "" {
		return name
	}
	if id == "" {
		return ""
	}
	return library + "\x00" + id
}

func (m *Model) key(library, id, name string) string {
	if name == "" {
		if known := m.names[source.Ref{Library: library, ID: id}]; known != "" {
			return known
		}
		return ArtistKey(library, id, name)
	}
	if k, ok := m.folded[name]; ok {
		return k
	}
	return ArtistKey(library, id, name)
}

// keyed is ArtistKey of a named artist, kept so each name is folded once.
func (m *Model) keyed(library, id, name string) string {
	k, ok := m.folded[name]
	if !ok {
		k = ArtistKey(library, id, name)
		// A name of spaces only is keyed by library and id.
		if !strings.Contains(k, "\x00") {
			m.folded[name] = k
		}
	}
	return k
}

func (m *Model) keysOf(library string, artists []source.ArtistRef, name, id string) []string {
	if len(artists) == 0 {
		artists = []source.ArtistRef{{ID: id, Name: name}}
	}
	var out []string
	for _, a := range artists {
		if k := m.key(library, a.ID, a.Name); k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

func (m *Model) trackKeys(t source.Track) []string {
	return m.keysOf(t.Library, t.Artists, t.Artist, t.ArtistID)
}

func (m *Model) albumKeys(a source.Album) []string {
	return m.keysOf(a.Library, a.Artists, a.Artist, a.ArtistID)
}

func fade(days, halfLife float64) float64 { return math.Exp2(-max(days, 0) / halfLife) }

func (m *Model) daysAgo(at int64) float64 { return m.now.Sub(time.Unix(at, 0)).Hours() / 24 }

// age is how much of a listen's weight is left after days.
func age(days float64) float64 {
	return 0.5*fade(days, moodHalfLife) + 0.5*fade(days, tasteHalfLife)
}

// dayNumber counts the days since 1970 on the clock local is of.
func dayNumber(local int64) int { return int(math.Floor(float64(local) / 86400)) }

// dayOf turns 20260310 into a day number, and dayCode back.
func dayOf(code int) int {
	return dayNumber(time.Date(code/10_000, time.Month(code/100%100), code%100, 0, 0, 0, 0, time.UTC).Unix())
}

func dayCode(number int) int {
	y, m, d := time.Unix(int64(number)*86400, 0).UTC().Date()
	return y*10_000 + int(m)*100 + d
}

func today(now time.Time) int {
	_, east := now.Zone()
	return dayNumber(now.Unix() + int64(east))
}

func (m *Model) artist(key, name string) *artistStat {
	a := m.artists[key]
	if a == nil {
		a = &artistStat{day: -1}
		m.artists[key] = a
	}
	a.name = cmp.Or(a.name, name)
	return a
}

func (m *Model) stat(t source.Track) *trackStat {
	st := m.tracks[t.Ref()]
	if st == nil {
		st = &trackStat{track: t, keys: m.trackKeys(t), day: -1, finishedDay: -1}
		m.tracks[t.Ref()] = st
		for i, k := range st.keys {
			a := m.artist(k, creditName(t, i))
			if i == 0 {
				st.first = a
			}
		}
	}
	return st
}

// creditName is the name of a track's i-th artist.
func creditName(t source.Track, i int) string {
	if len(t.Artists) == 0 {
		return t.Artist
	}
	return t.Artists[min(i, len(t.Artists)-1)].Name
}

// NewModel reads the records as of now, whose zone is the listener's.
func NewModel(r Records, now time.Time) *Model {
	m := &Model{
		now: now, tracks: make(map[source.Ref]*trackStat, len(r.Tracks)), artists: map[string]*artistStat{}, albums: map[source.Ref]*albumStat{},
		names: map[source.Ref]string{}, folded: map[string]string{}, unfollowed: map[source.Ref]bool{}, visible: map[string]float64{}, exposedDays: map[string]float64{}, takenDays: map[string]float64{},
		takenOn: map[string]int{}, tired: map[itemKey]float64{}, rejected: map[itemKey]bool{}, genres: map[string]float64{},
	}
	m.learnNames(r)
	// A play from a shelf that was skipped at once is no success.
	kept := m.playedShelves(r.Suggestions)
	m.readListens(r, kept)
	m.readServer(r.Server)
	m.readLibraries(r.Songs)
	m.readMarks(r)
	m.sumUp()
	m.readSuggestions(r, kept)
	m.songs, m.loved = r.Songs, loved(r)
	return m
}

// loved are the tracks heard here, played on a server or hearted.
func loved(r Records) []source.Track {
	out := slices.Clone(r.Favorites.Tracks)
	heard := map[int64]bool{}
	for _, l := range r.Listens {
		if t, ok := r.Tracks[l.Track]; ok && !heard[l.Track] {
			heard[l.Track] = true
			out = append(out, t)
		}
	}
	for _, p := range r.Server {
		if p.Count > 0 {
			out = append(out, p.Track)
		}
	}
	return out
}

// matches reads which songs the libraries hold and which were taken up, by what
// copies of one recording share.
func (m *Model) matches() {
	m.matched.Do(func() {
		m.held, m.taken = map[string]bool{}, map[string]bool{}
		for _, t := range m.songs {
			m.held[match.Key(t)] = true
		}
		for _, t := range m.loved {
			m.taken[match.Key(t)] = true
		}
		delete(m.held, "")
		delete(m.taken, "")
		m.songs, m.loved = nil, nil
	})
}

// holds says whether a library has the song.
func (m *Model) holds(t source.Track) bool {
	m.matches()
	return m.held[match.Key(t)]
}

// had says whether the song is a favorite or was played, in whichever library.
func (m *Model) had(t source.Track) bool {
	m.matches()
	return m.taken[match.Key(t)]
}

func (m *Model) learnNames(r Records) {
	learn := func(lib, id, name string) {
		if id != "" && name != "" {
			m.names[source.Ref{Library: lib, ID: id}] = m.keyed(lib, id, name)
		}
	}
	each := func(lib string, artists []source.ArtistRef, name, id string) {
		for _, a := range artists {
			learn(lib, a.ID, a.Name)
		}
		if len(artists) == 0 {
			learn(lib, id, name)
		}
	}
	for _, t := range r.Tracks {
		each(t.Library, t.Artists, t.Artist, t.ArtistID)
	}
	for _, p := range r.Server {
		each(p.Track.Library, p.Track.Artists, p.Track.Artist, p.Track.ArtistID)
	}
	for _, t := range r.Favorites.Tracks {
		each(t.Library, t.Artists, t.Artist, t.ArtistID)
	}
	for _, a := range r.Favorites.Albums {
		each(a.Library, a.Artists, a.Artist, a.ArtistID)
	}
	for _, a := range r.Favorites.Artists {
		learn(a.Library, a.ID, a.Name)
	}
	for _, t := range r.Songs {
		each(t.Library, t.Artists, t.Artist, t.ArtistID)
	}
	for _, s := range r.Suggestions {
		learn(s.Library, s.ArtistID, s.Artist)
	}
}

type artistDay struct {
	key string
	day int
}

// What was heard of an artist on a day a suggestion of theirs was played.
type heardOf int

const (
	heardNothing heardOf = iota // recording was off
	heardSkips
	heardSome
)

func (m *Model) playedShelves(suggested []history.SuggestionDay) map[artistDay]heardOf {
	out := map[artistDay]heardOf{}
	for _, s := range suggested {
		if s.Played {
			out[artistDay{m.key(s.Library, s.ArtistID, s.Artist), dayOf(s.Day)}] = heardNothing
		}
	}
	return out
}

// outcome is what a listen says from 1 (heard) to -1 (skipped at once); early
// is a skip that counts against the track. known is false when it says nothing.
func outcome(h history.Heard) (value float64, early, known bool) {
	running := h.Began != "" && h.End == ""
	if h.Seconds < 0 {
		return 1, false, h.Counted
	}
	share := 0.0
	if h.Duration > 0 {
		share = h.Seconds / h.Duration
	}
	switch {
	case share >= fullShare || h.Duration <= 0 && h.Counted:
		return 1, false, true
	case running, h.Counted, h.Imported, h.End == "", h.End == player.EndStopped, h.End == player.EndQuit, h.End == player.EndFailed:
		return 0, false, false
	case h.Seconds < earlySeconds:
		return -1, true, true
	case h.Duration > 0 && share <= earlyShare:
		return -partSkip, true, true
	}
	return 0, false, true
}

func intent(h history.Heard, finished bool) float64 {
	picked := h.Began == player.BeganPicked || h.Added
	switch {
	case finished && (h.Imported || h.Began == ""):
		return finishedUnknown
	case h.Auto && finished:
		return finishedAuto
	case h.Auto:
		return skippedAuto
	case picked && finished:
		return finishedPicked
	case picked:
		return skippedPicked
	case !finished:
		return skippedNext
	case h.Shuffle:
		return finishedShuffle
	}
	return finishedNext
}

func (m *Model) readListens(r Records, kept map[artistDay]heardOf) {
	untouched := 0
	started := map[itemKey]int{}
	for _, h := range r.Listens {
		t, ok := r.Tracks[h.Track]
		days := m.daysAgo(h.At)
		// A clock that was wrong once must not outweigh everything since.
		if !ok || days < -1 {
			continue
		}
		if h.Began == player.BeganAuto {
			untouched++
		} else {
			untouched = 0
		}
		value, early, known := outcome(h)
		if !known {
			continue
		}
		st := m.stat(t)
		on := dayNumber(h.Local)
		if st.day != on {
			st.day, st.sameDay = on, 0
		}
		points := value * intent(h, value > 0) / (1 + math.Exp((float64(untouched)-unattendedAt)/unattendedSlope)) * math.Exp2(-float64(st.sameDay))
		st.sameDay++
		st.listens++
		m.listens++
		if m.since == 0 {
			m.since = h.At
		}
		st.last = max(st.last, h.At)
		if h.Counted {
			st.plays++
		}
		if days <= 30 {
			st.recent++
		}
		slow := fade(days, tasteHalfLife)
		st.slow += points * slow
		st.slowWeight += math.Abs(points) * slow
		left := age(days)
		st.liking += points * left
		st.weight += math.Abs(points) * left
		if a := st.first; a != nil {
			if a.day != on {
				a.day, a.used = on, 0
			}
			part := min(math.Abs(points), artistPerDay-a.used)
			a.used += part
			st.artistLiking += math.Copysign(part, points) * left
			st.artistWeight += part * left
			if len(kept) > 0 {
				key := artistDay{st.keys[0], on}
				if was, ok := kept[key]; ok {
					now := heardSome
					if early {
						now = heardSkips
					}
					kept[key] = max(was, now)
				}
			}
		}
		switch {
		case value > 0:
			st.finished++
			if days <= 30 {
				st.lately++
			}
			if st.finishedDay != on {
				st.finishedDay = on
				st.finishedDays++
			}
			slot := slotOf(time.Unix(h.Local, 0).UTC())
			st.slots[slot]++
			m.slots[slot]++
		case early && h.Auto:
			st.early++
			st.autoSkipped = max(st.autoSkipped, h.At)
		case early:
			st.early++
			st.pickSkipped = max(st.pickSkipped, h.At)
		}
		if days <= startedDays && !h.Auto && !early {
			m.noteStarted(started, r.Origins[h.Origin], t, h.At, on)
		}
	}
	m.distinct = len(m.tracks)
}

// noteStarted files a listen under the album or playlist it was played from. A
// play that doesn't say is taken as one of its album.
func (m *Model) noteStarted(at map[itemKey]int, o player.Origin, t source.Track, when int64, on int) {
	guessed := o.Kind == ""
	if guessed {
		o = player.Origin{Kind: source.ItemAlbum, Library: t.Library, ID: t.AlbumID}
	}
	if o.ID == "" || o.Kind != source.ItemAlbum && o.Kind != kindPlaylist {
		return
	}
	k := itemKey{o.Kind, o.Library, o.ID}
	i, ok := at[k]
	if !ok {
		i = len(m.started)
		at[k] = i
		m.started = append(m.started, startedList{origin: o, tracks: map[source.Ref]bool{}, days: map[int]bool{}})
	}
	l := &m.started[i]
	l.last, l.from, l.chosen = when, t, l.chosen || !guessed
	l.tracks[t.Ref()], l.days[on] = true, true
}

// readServer spreads the plays only a server knows of over the time between
// the day the track was added and its last play.
func (m *Model) readServer(plays []history.ServerPlays) {
	for _, p := range plays {
		if p.Count <= 0 {
			continue
		}
		last := cmp.Or(p.Last, p.Read)
		from := p.Track.Added
		if from <= 0 || from > last || p.Track.AddedSeen {
			from = last - int64(365*day/time.Second)
		}
		const steps = 8
		mean, slow := 0.0, 0.0
		for i := range steps {
			days := m.daysAgo(from + (last-from)*int64(2*i+1)/(2*steps))
			mean += age(days) / steps
			slow += fade(days, tasteHalfLife) / steps
		}
		st := m.stat(p.Track)
		n := float64(p.Count) * finishedUnknown
		st.liking += n * mean
		st.weight += n * mean
		st.slow += n * slow
		st.slowWeight += n * slow
		st.artistLiking += n * mean
		st.artistWeight += n * mean
		st.listens += p.Count
		st.finished += p.Count
		st.plays += p.Count
		// The days are unknown; as many as there can have been.
		st.finishedDays += min(p.Count, 1+int((last-from)/86400))
		if p.Last > 0 {
			st.last = max(st.last, p.Last)
		}
	}
	m.distinct = len(m.tracks)
}

type albumMark struct{ artist, album, what string }

type artistMark struct{ artist, what string }

// stronger is the mark that says more, the negative one of two as strong.
func stronger(a, b float64) float64 {
	if math.Abs(b) > math.Abs(a) || math.Abs(b) == math.Abs(a) && b < a {
		return b
	}
	return a
}

// songKey is one song of an artist, however many libraries and albums hold it.
type songKey struct{ artist, title string }

func songOf(artist string, t source.Track) songKey {
	title := source.NameKey(t.Title)
	if title == "" {
		title = t.Library + "\x00" + t.ID
	}
	return songKey{artist, title}
}

func creditShare(place int) float64 {
	if place > 0 {
		return featuredShare
	}
	return 1
}

// readLibraries gives an artist a little for the songs the libraries hold,
// less with every further one, so that size alone never makes a favorite.
func (m *Model) readLibraries(songs []source.Track) {
	seen := make(map[songKey]bool, len(songs))
	held := map[string]float64{}
	for _, t := range songs {
		keys := m.trackKeys(t)
		if len(keys) == 0 {
			continue
		}
		song := songOf(keys[0], t)
		if seen[song] {
			continue
		}
		seen[song] = true
		for i, k := range keys {
			m.artist(k, creditName(t, i))
			held[k] += creditShare(i)
		}
	}
	for k, n := range held {
		points := libraryMark * n / (n + librarySongs)
		a := m.artists[k]
		a.liking += points
		a.weight += points
	}
}

func ratingMark(stars int) float64 {
	switch stars {
	case 5:
		return likeMark
	case 4:
		return fourStarsMark
	case 2:
		return -fourStarsMark
	case 1:
		return -likeMark
	}
	return 0
}

func (m *Model) readMarks(r Records) {
	type markKey struct {
		itemKey
		what string
	}
	marks := map[markKey]history.Reaction{}
	for _, v := range r.Reactions {
		marks[markKey{itemKey{v.Kind, v.Library, v.ID}, v.What}] = v
	}
	known := map[source.Ref]source.Track{}
	albums := map[source.Ref]source.Album{}
	// A favorite nothing was recorded about is taken as a year old.
	old := m.now.AddDate(-1, 0, 0).Unix()
	// Marks on albums and artists count once, however many libraries hold them.
	onAlbums := map[albumMark]float64{}
	onArtists := map[artistMark]float64{}
	named := map[source.Ref]string{}
	favorite := func(kind, lib, id string) {
		k := markKey{itemKey{kind, lib, id}, "favorite"}
		if _, ok := marks[k]; !ok {
			marks[k] = history.Reaction{At: old, Library: lib, Kind: kind, ID: id, What: "favorite", Value: 1}
		}
	}
	for _, t := range r.Favorites.Tracks {
		known[t.Ref()] = t
		favorite(source.ItemTrack, t.Library, t.ID)
	}
	for _, a := range r.Favorites.Albums {
		albums[source.Ref{Library: a.Library, ID: a.ID}] = a
		favorite(source.ItemAlbum, a.Library, a.ID)
	}
	for _, a := range r.Favorites.Artists {
		named[source.Ref{Library: a.Library, ID: a.ID}] = a.Name
		favorite(source.ItemArtist, a.Library, a.ID)
	}
	for k, v := range marks {
		if v.Kind == source.ItemArtist && k.what == "favorite" && v.Value == 0 {
			m.unfollowed[source.Ref{Library: v.Library, ID: v.ID}] = true
		}
		mark := 0.0
		switch k.what {
		case "favorite":
			mark = likeMark * float64(v.Value)
		case "rating":
			mark = ratingMark(v.Value)
		case "playlist":
			mark = takenOutMark
			if v.Value > 0 {
				mark = playlistMark
			}
		}
		if mark == 0 {
			continue
		}
		liked := k.what == "favorite"
		left := fade(m.daysAgo(v.At), markHalfLife)
		ref := source.Ref{Library: v.Library, ID: v.ID}
		switch v.Kind {
		case source.ItemTrack:
			st := m.tracks[ref]
			if st == nil {
				t, ok := known[ref]
				if !ok {
					t = source.Track{Library: v.Library, ID: v.ID}
				}
				st = m.stat(t)
			}
			st.mark += mark * left
			st.markWeight += math.Abs(mark) * left
			st.liked = st.liked || liked
			switch k.what {
			case "favorite":
				st.heart += mark * left
			case "rating":
				st.rated += mark * left
			case "playlist":
				st.listed += mark * left
			}
			if mark > 0 {
				st.markedAt = max(st.markedAt, v.At)
			}
		case source.ItemAlbum:
			al := m.album(ref)
			al.mark += mark * left
			album := albums[ref]
			name := source.NameKey(album.Name)
			for _, artist := range m.albumKeys(album) {
				on := albumMark{artist, name, k.what}
				onAlbums[on] = stronger(onAlbums[on], mark*left)
			}
		case source.ItemArtist:
			key := m.key(v.Library, v.ID, "")
			a := m.artist(key, named[ref])
			a.followed = a.followed || liked && mark > 0
			on := artistMark{key, k.what}
			onArtists[on] = stronger(onArtists[on], mark*left)
		}
	}
	for on, mark := range onAlbums {
		a := m.artist(on.artist, "")
		a.liking += artistLike * mark / likeMark
		a.weight += artistLike * math.Abs(mark) / likeMark
	}
	for on, mark := range onArtists {
		a := m.artists[on.artist]
		a.liking += followMark * mark / likeMark
		a.weight += followMark * math.Abs(mark) / likeMark
	}
}

func (m *Model) album(ref source.Ref) *albumStat {
	al := m.albums[ref]
	if al == nil {
		al = &albumStat{}
		m.albums[ref] = al
	}
	return al
}

// songSum is what an artist gets of one song.
type songSum struct {
	keys []string
	// liking and weight are of the listens. A like, a rating and a playlist add
	// count once however many libraries hold the song.
	liking, weight, heart, rated, listed float64
}

// sumUp makes the artists and albums of their tracks.
func (m *Model) sumUp() {
	genres := 0.0
	songs := make(map[songKey]*songSum, len(m.tracks))
	for ref, st := range m.tracks {
		if len(st.keys) > 0 {
			key := songOf(st.keys[0], st.track)
			s := songs[key]
			if s == nil {
				s = &songSum{}
				songs[key] = s
			}
			for _, k := range st.keys {
				if !slices.Contains(s.keys, k) {
					s.keys = append(s.keys, k)
				}
				a := m.artists[k]
				a.listens += st.listens
				a.last = max(a.last, st.last)
			}
			s.liking += st.artistLiking
			s.weight += st.artistWeight
			s.heart = max(s.heart, st.heart)
			s.rated = stronger(s.rated, st.rated)
			s.listed = stronger(s.listed, st.listed)
		}
		if id := st.track.AlbumID; id != "" {
			al := m.album(source.Ref{Library: ref.Library, ID: id})
			al.liking += max(min(st.liking+st.mark, trackDoubt), -trackDoubt)
			al.weight += min(st.weight+st.markWeight, trackDoubt)
		}
		if st.liking > 0 {
			for _, g := range source.GenreKeys(st.track.Genre) {
				m.genres[g] += st.liking
				genres += st.liking
			}
		}
	}
	for g := range m.genres {
		m.genres[g] /= genres
	}
	for key, s := range songs {
		weight := min(s.weight, artistPerTrack) + (s.heart+math.Abs(s.rated)+math.Abs(s.listed))/likeMark*artistLike
		liking := max(min(s.liking, artistPerTrack), -artistPerTrack) + (s.heart+s.rated+s.listed)/likeMark*artistLike
		// The artist the song is filed under comes first.
		for _, k := range s.keys {
			of := 1.0
			if k != key.artist {
				of = featuredShare
			}
			a := m.artists[k]
			a.liking += liking * of
			a.weight += weight * of
		}
	}
	for _, a := range m.artists {
		a.taste = a.liking / (a.weight + artistDoubt)
	}
}

// visibilityOf is how much an artist's suggestions are held back or helped:
// exactly 1 without data, taken and exposed being the faded days they were
// taken up and shown, and rate the listener's usual share of the two.
func visibilityOf(taken, exposed, rate float64) float64 {
	if taken == 0 && exposed == 0 {
		return 1
	}
	r := (priorDays*rate + taken) / (priorDays + exposed) / rate
	power := demotePower
	if r > 1 {
		power = boostPower
	}
	return max(minVisible, min(maxVisible, math.Pow(r, power)))
}

func tiredness(days float64) float64 { return 1 / (1 + tiredWeight*math.Pow(days, tiredPower)) }

// readSuggestions counts days rather than showings, and of a day only the
// strongest sign: five albums of an artist on Home are one showing.
func (m *Model) readSuggestions(r Records, kept map[artistDay]heardOf) {
	now := today(m.now)
	liked := map[artistDay]bool{}
	for _, v := range r.Reactions {
		if v.Value > 0 && v.What != "rating" {
			_, east := time.Unix(v.At, 0).In(m.now.Location()).Zone()
			on := dayNumber(v.At + int64(east))
			switch v.Kind {
			case source.ItemArtist:
				liked[artistDay{m.key(v.Library, v.ID, ""), on}] = true
			case source.ItemTrack:
				if st := m.tracks[source.Ref{Library: v.Library, ID: v.ID}]; st != nil && len(st.keys) > 0 {
					liked[artistDay{st.keys[0], on}] = true
				}
			}
		}
	}
	days := map[artistDay]exposure{}
	shown := map[itemKey]map[int]bool{}
	for _, s := range r.Suggestions {
		on := dayOf(s.Day)
		if on > now {
			continue
		}
		item := itemKey{s.Kind, s.Library, s.ID}
		if s.Rejected && s.Shelf != autoplayShelf {
			m.rejected[item] = true
		}
		if s.Shown || s.Passed {
			if shown[item] == nil {
				shown[item] = map[int]bool{}
			}
			shown[item][on] = shown[item][on] || s.Opened || s.Played
		}
		key := m.key(s.Library, s.ArtistID, s.Artist)
		if key == "" {
			continue
		}
		at := artistDay{key, on}
		e := days[at]
		switch {
		case s.Passed || s.Rejected:
			e.exposed = max(e.exposed, exposedPassed)
		case s.Shown && s.Row >= belowRow:
			e.exposed = max(e.exposed, exposedSeen*exposedBelow)
		case s.Shown:
			e.exposed = max(e.exposed, exposedSeen)
		}
		if s.Played && kept[at] != heardSkips || liked[at] {
			e.taken = takenPlayed
		}
		if s.Opened {
			e.taken = max(e.taken, takenOpened)
		}
		days[at] = e
	}
	sumTaken, sumExposed := usualTaken, usualExposed
	for at, e := range days {
		ago := float64(now - at.day)
		halfLife := exposedHalfLife
		if e.taken > 0 {
			e.exposed, halfLife = 1, takenHalfLife
			m.takenOn[at.key] = max(m.takenOn[at.key], at.day)
		}
		sumTaken += e.taken
		sumExposed += e.exposed
		m.takenDays[at.key] += e.taken * fade(ago, takenHalfLife)
		m.exposedDays[at.key] += e.exposed * fade(ago, halfLife)
	}
	m.rate = max(minRate, min(maxRate, sumTaken/sumExposed))
	for key, exposed := range m.exposedDays {
		m.visible[key] = visibilityOf(m.takenDays[key], exposed, m.rate)
	}
	for item, on := range shown {
		ignored := 0.0
		for d, taken := range on {
			if !taken {
				ignored += fade(float64(now-d), tiredHalfLife)
			}
		}
		if ignored > 0 {
			m.tired[item] = tiredness(ignored)
		}
	}
}
