package recommend

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// How well a track fits the one its shelf is named after, by what links them.
const (
	ownFit    = 0.6
	guestFit  = 0.6
	sharedFit = 0.6
	sharedTop = 0.9
	// ownShared is what a playlist counts that holds another song of the artist.
	ownShared = 0.4
	// A playlist of everything says next to nothing.
	mixedFit  = 0.05
	mixedTop  = 0.1
	mixedLen  = 30.0
	styleFit  = 0.35
	familyFit = 0.15
	leastFit  = 0.12
	// strongLink is what a track of another kind of music needs.
	strongLink = 0.5

	// What the genre leaves of the fit.
	unknownGenre = 0.6
	broadGenre   = 0.7
	kinGenre     = 0.4
	farGenre     = 0.5
	// A service names what an account likes among what is alike. pushedFit is
	// left of a known artist's song that nothing else speaks for.
	pushedFit = 0.5

	// likeSway holds taste back where a track has to fit another one: an artist
	// liked a lot would come first wherever it is listed.
	likeSway = 1.0 / 3
	// likeRest is how long a track heard doesn't come up again.
	likeRest = 14 * day

	mostGuests = 12
	mostTags   = 6
)

// Places kept for what the listener expects beside the best fits.
const (
	ownPlaces    = 3
	guestPlaces  = 3
	sharedPlaces = 3
)

// mix is a playlist as far as it says which songs belong together.
type mix struct {
	len     int
	songs   map[songKey]source.Track
	artists map[string]bool
	// sound is what most of it is, bond from 0 to 1 how much it is of one kind.
	sound sound
	bond  float64
}

// scene is what the maker knows of artists and playlists across libraries.
type scene struct {
	// ids are an artist's in the libraries, genres those of their albums.
	ids    map[string][]source.Ref
	genres map[string]map[string]int
	sounds map[string]sound
	// tags counts the albums of each genre in a library.
	tags map[string]map[string]int
	// heard is when a song was last played, whichever library's copy.
	heard map[songKey]int64
	// together counts the songs two artists share in what services answered.
	together map[string]map[string]int
	mixes    []mix
	// tagged are the tracks read of a library's genre.
	tagged map[[2]string][]source.Track
}

func count[K, L comparable](m map[K]map[L]int, a K, b L, n int) {
	if m[a] == nil {
		m[a] = map[L]int{}
	}
	m[a][b] += n
}

// scene is worked out once, when a shelf first needs it.
func (k *maker) scene(ctx context.Context) *scene {
	if k.seen != nil {
		return k.seen
	}
	s := &scene{ids: map[string][]source.Ref{}, genres: map[string]map[string]int{}, sounds: map[string]sound{}, tags: map[string]map[string]int{},
		heard: map[songKey]int64{}, together: map[string]map[string]int{}, tagged: map[[2]string][]source.Track{}}
	k.seen = s
	for ref, key := range k.m.names {
		if k.on[ref.Library] {
			s.ids[key] = append(s.ids[key], ref)
		}
	}
	for _, refs := range s.ids {
		slices.SortFunc(refs, compareRefs)
	}
	for key, albums := range k.byArtist {
		for _, a := range albums {
			for _, g := range source.GenreKeys(a.Genre) {
				count(s.genres, key, g, 1)
				count(s.tags, a.Library, g, 1)
			}
		}
	}
	for key, genres := range k.lists.genres {
		for _, g := range genres {
			count(s.genres, key, g, 1)
		}
	}
	for _, st := range k.m.tracks {
		if st.listens > 0 && len(st.keys) > 0 {
			song := songOf(st.keys[0], st.track)
			s.heard[song] = max(s.heard[song], st.last)
		}
	}
	for _, tracks := range k.lists.tracks {
		k.credit(s, tracks)
	}
	for _, f := range k.lists.found {
		if f != nil {
			k.credit(s, f.Songs)
		}
	}
	own, err := k.catalog.Playlists(ctx)
	k.warn("playlists", err)
	for _, p := range slices.Concat(own, k.lists.playlists) {
		k.credit(s, p.Tracks)
		if m, ok := k.mixOf(s, p); ok {
			s.mixes = append(s.mixes, m)
		}
	}
	return s
}

func (k *maker) credit(s *scene, tracks []source.Track) {
	for _, t := range tracks {
		if len(t.Artists) < 2 {
			continue
		}
		keys := k.m.trackKeys(t)
		for _, a := range keys {
			for _, b := range keys {
				if a != b {
					count(s.together, a, b, 1)
				}
			}
		}
	}
}

// ofArtist is how an artist's albums sound for the most part.
func (s *scene) ofArtist(key string) sound {
	known, ok := s.sounds[key]
	if ok {
		return known
	}
	most := 0
	for _, n := range s.genres[key] {
		most = max(most, n)
	}
	var genres []string
	for _, g := range slices.Sorted(maps.Keys(s.genres[key])) {
		if 3*s.genres[key][g] >= most {
			genres = append(genres, g)
		}
	}
	known = soundOf(genres)
	s.sounds[key] = known
	return known
}

// of is how a track sounds: by its own genre, or by its artists' when that is
// missing or as broad as Electronic.
func (s *scene) of(t source.Track, keys []string) sound {
	own := soundOf(source.GenreKeys(t.Genre))
	if own.exact() {
		return own
	}
	for _, key := range keys {
		by := s.ofArtist(key)
		if by.known() && (!own.known() || by.exact() && own.near(by) != genreFar) {
			return by
		}
	}
	return own
}

// mixOf reads a playlist, unless it is too short to say anything.
func (k *maker) mixOf(s *scene, p source.Playlist) (mix, bool) {
	m := mix{len: max(p.TrackCount, len(p.Tracks)), songs: map[songKey]source.Track{}, artists: map[string]bool{}}
	kinds, families, by := map[string]int{}, map[string]int{}, map[string]int{}
	told := 0
	for _, t := range p.Tracks {
		keys := k.m.trackKeys(t)
		if len(keys) == 0 {
			continue
		}
		song := songOf(keys[0], t)
		if _, again := m.songs[song]; again {
			continue
		}
		m.songs[song] = t
		by[keys[0]]++
		for _, a := range keys {
			m.artists[a] = true
		}
		how := s.of(t, keys)
		if !how.known() {
			continue
		}
		told++
		seen := map[string]bool{}
		for _, st := range how.styles {
			if f := family(st); !seen[f] {
				seen[f] = true
				families[f]++
			}
			if st != family(st) {
				kinds[st]++
			}
		}
		for _, g := range how.tags {
			if len(stylesOf(g)) == 0 {
				kinds[g]++
			}
		}
	}
	n := len(m.songs)
	if n < 2 {
		return mix{}, false
	}
	// As many artists as would share it evenly: a playlist of a few is a bubble.
	spread := 0.0
	for _, c := range by {
		share := float64(c) / float64(n)
		spread -= share * math.Log(share)
	}
	if n >= 4 {
		m.bond = max(0, 1-spread/math.Log(12))
	}
	if told < max(4, n/4) {
		return m, true
	}
	top := func(of map[string]int) (string, float64) {
		best := ""
		for _, g := range slices.Sorted(maps.Keys(of)) {
			if best == "" || of[g] > of[best] {
				best = g
			}
		}
		return best, float64(of[best]) / float64(told)
	}
	kind, kindShare := top(kinds)
	fam, famShare := top(families)
	m.bond = max(m.bond, (kindShare-0.4)/0.6, (famShare-0.5)/0.5/2)
	switch {
	case kindShare >= 0.5:
		m.sound = soundLike(kind)
	case famShare >= 0.5:
		m.sound = soundLike(fam)
	}
	return m, true
}

// link is what ties a track to the one asked about.
type link struct {
	track source.Track
	keys  []string
	// own is its artist, guest one its artist worked with, shared and mixed the
	// playlists of one kind and of all kinds that hold both, listed the
	// service's own answer and alike an artist listened to with it.
	own, guest, shared, mixed, listed, alike float64
}

func (l *link) sum() float64 { return l.own + l.guest + l.shared + l.mixed + l.listed + l.alike }

func (l *link) fit(genre nearness, exact bool) float64 {
	switch genre {
	case genreNear:
		return l.sum() + styleFit
	case genreBroad:
		// Against a known style the family alone is no evidence.
		if exact {
			return l.sum() * broadGenre
		}
		return l.sum() + familyFit
	case genreKin:
		return l.sum() * kinGenre
	case genreFar:
		if l.own+l.guest+l.shared < strongLink {
			return 0
		}
		return l.sum() * farGenre
	}
	return l.sum() * unknownGenre
}

// likes are the tracks that go with one, each by its strongest kind of link.
type likes struct{ own, guests, shared, rest []candidate }

func (l likes) all() []candidate { return slices.Concat(l.own, l.guests, l.shared, l.rest) }

// because are the tracks that go with seed.
func (k *maker) because(ctx context.Context, seed source.Track) likes {
	s := k.scene(ctx)
	own := k.m.trackKeys(seed)
	if len(own) == 0 {
		return likes{}
	}
	seedSong := songOf(own[0], seed)
	links := map[songKey]*link{}
	add := func(t source.Track) *link {
		keys := k.m.trackKeys(t)
		if !k.usable(t) || len(keys) == 0 {
			return nil
		}
		song := songOf(keys[0], t)
		if at, ok := s.heard[song]; song == seedSong || ok && k.since(at) < likeRest {
			return nil
		}
		l := links[song]
		if l == nil {
			l = &link{track: t, keys: keys}
			links[song] = l
		} else if l.track.Library != seed.Library && (t.Library == seed.Library || compareRefs(t.Ref(), l.track.Ref()) < 0) {
			l.track, l.keys = t, keys
		}
		return l
	}
	from := func(tracks []source.Track) {
		for _, t := range tracks {
			add(t)
		}
	}

	guests := k.guests(ctx, s, own)
	from(k.tracksOf(ctx, own, 40))
	from(k.tracksOf(ctx, slices.Sorted(maps.Keys(guests)), 80))
	alike := map[string]float64{}
	for _, a := range own {
		for _, o := range k.lists.artists[a] {
			key := ArtistKey("", "", o.Name)
			alike[key] = max(alike[key], similarFit*o.Score)
			if f := k.lists.found[key]; f != nil {
				from(f.Songs)
			}
		}
	}
	from(k.tracksOf(ctx, slices.Sorted(maps.Keys(alike)), 100))
	for place, t := range k.lists.tracks[seed.Ref()] {
		if l := add(t); l != nil {
			l.listed = max(l.listed, listFit*nth(place))
		}
	}
	how := s.of(seed, own)
	for _, m := range s.mixes {
		holds := 0.0
		if _, ok := m.songs[seedSong]; ok {
			holds = 1
		} else if slices.ContainsFunc(own, func(a string) bool { return m.artists[a] }) {
			holds = ownShared
		} else {
			continue
		}
		// A playlist of other music the song strayed into says nothing about it.
		one := m.bond
		if m.sound.near(how) == genreFar {
			one = 0
		}
		for _, song := range slices.SortedFunc(maps.Keys(m.songs), compareSongs) {
			if l := add(m.songs[song]); l != nil {
				l.shared += holds * sharedFit * one
				l.mixed += holds * mixedFit * min(1, mixedLen/float64(m.len))
			}
		}
	}
	for _, l := range links {
		if slices.ContainsFunc(l.keys, func(a string) bool { return slices.Contains(own, a) }) {
			l.own = ownFit
		}
		for _, a := range l.keys {
			if n := guests[a]; n > 0 {
				l.guest = max(l.guest, guestFit*(1+float64(n)/float64(n+2))/2)
			}
		}
		l.alike = alike[l.keys[0]]
		l.shared, l.mixed = min(l.shared, sharedTop), min(l.mixed, mixedTop)
	}
	if !how.known() {
		how = s.guess(links)
	}
	from(k.sameGenre(ctx, s, how))

	reason := Reason{Code: ReasonBecause, SeedKind: source.ItemTrack, SeedID: seed.ID, SeedLibrary: seed.Library, SeedName: seed.Title}
	var out likes
	for _, song := range slices.SortedFunc(maps.Keys(links), compareSongs) {
		l := links[song]
		near := how.near(s.of(l.track, l.keys))
		fit := l.fit(near, how.exact())
		if near == genreUnknown && l.sum() == l.listed && !k.m.unheard(l.keys) {
			fit *= pushedFit
		}
		if fit < leastFit {
			continue
		}
		it := trackItem(l.track)
		it.Reason, it.SeedArtists = reason, own
		c := k.candidate(it, fit, likeSway*k.m.Taste(l.track))
		switch {
		case l.own > 0:
			out.own = append(out.own, c)
		case l.guest > 0:
			out.guests = append(out.guests, c)
		case l.shared >= sharedFit/4:
			out.shared = append(out.shared, c)
		default:
			out.rest = append(out.rest, c)
		}
	}
	return out
}

func compareSongs(a, b songKey) int {
	return cmp.Or(cmp.Compare(a.artist, b.artist), cmp.Compare(a.title, b.title))
}

// guests are the artists that share songs with these, and how many.
func (k *maker) guests(ctx context.Context, s *scene, own []string) map[string]int {
	all := map[string]int{}
	for _, a := range own {
		for b, n := range s.together[a] {
			all[b] = max(all[b], n)
		}
		for _, ref := range s.ids[a] {
			found, err := k.catalog.Collaborators(ctx, ref.Library, []string{ref.ID}, 2*mostGuests)
			k.warn("collaborators", err)
			for _, c := range found {
				if b := k.nameOf(ctx, ref.Library, c.ID); b != "" {
					all[b] = max(all[b], c.Count)
				}
			}
		}
	}
	for _, a := range own {
		delete(all, a)
	}
	keys := slices.SortedFunc(maps.Keys(all), func(a, b string) int { return cmp.Or(cmp.Compare(all[b], all[a]), cmp.Compare(a, b)) })
	for _, a := range keys[min(len(keys), mostGuests):] {
		delete(all, a)
	}
	return all
}

func (k *maker) nameOf(ctx context.Context, library, id string) string {
	if key := k.m.names[source.Ref{Library: library, ID: id}]; key != "" {
		return key
	}
	return ArtistKey("", "", k.catalog.ArtistName(ctx, library, id))
}

// guess is how a song without a genre sounds by what most of its links are.
func (s *scene) guess(links map[songKey]*link) sound {
	kinds, by := map[string]float64{}, map[string]map[string]int{}
	total := 0.0
	for _, l := range links {
		how := s.of(l.track, l.keys)
		if !how.known() || l.sum() == 0 {
			continue
		}
		total += l.sum()
		for _, st := range how.styles {
			kinds[st] += l.sum()
			count(by, st, l.keys[0], 1)
			if f := family(st); f != st {
				kinds[f] += l.sum()
				count(by, f, l.keys[0], 1)
			}
		}
	}
	best := ""
	for _, st := range slices.Sorted(maps.Keys(kinds)) {
		// A style says more than its family.
		if kinds[st] >= total/2 && len(by[st]) >= 3 && (best == "" || kinds[st] > kinds[best] || st != family(st) && family(st) == best) {
			best = st
		}
	}
	if best == "" {
		return sound{}
	}
	return soundLike(best)
}

// sameGenre are tracks of the libraries whose genre is the one of how.
func (k *maker) sameGenre(ctx context.Context, s *scene, how sound) []source.Track {
	if !how.known() {
		return nil
	}
	want := genreNear
	if !how.exact() {
		want = genreBroad
	}
	var out []source.Track
	for _, lib := range slices.Sorted(maps.Keys(s.tags)) {
		tags := s.tags[lib]
		near := slices.DeleteFunc(slices.Sorted(maps.Keys(tags)), func(g string) bool { return how.near(soundOf([]string{g})) != want })
		slices.SortStableFunc(near, func(a, b string) int { return cmp.Compare(tags[b], tags[a]) })
		for _, g := range near[:min(len(near), mostTags)] {
			at := [2]string{lib, g}
			ts, ok := s.tagged[at]
			if !ok {
				var err error
				ts, err = k.catalog.TracksByGenre(ctx, lib, g, 80)
				k.warn("tracks by genre", err)
				s.tagged[at] = ts
			}
			out = append(out, ts...)
		}
	}
	return out
}

// fillLike puts some songs of the artist on the shelf, some of those they
// worked with and some that share its playlists, and then what fits best.
func (b *board) fillLike(p shelfPlan, kept []Item, l likes) []Item {
	out := slices.Clone(kept)
	part := func(from []candidate, most int) {
		have := 0
		for _, it := range out {
			if slices.ContainsFunc(from, func(c candidate) bool { return c.item.key() == it.key() }) {
				have++
			}
		}
		some := p
		some.size, some.tryOuts = min(p.size, len(out)+max(most-have, 0)), 0
		out = b.fill(some, out, from)
	}
	part(l.own, ownPlaces)
	part(l.guests, guestPlaces)
	part(l.shared, sharedPlaces)
	out = b.fill(p, out, slices.Concat(l.guests, l.shared, l.rest))
	added := out[len(kept):]
	b.r.Shuffle(len(added), func(i, j int) { added[i], added[j] = added[j], added[i] })
	return out
}

// likeSeeds are the songs the shelf can be named after, in the order they get
// their turn: favorites, and what was played most of late.
func (k *maker) likeSeeds(ctx context.Context) []source.Track {
	top := k.m.mostPlayedLately()
	all := k.stats(ctx, func(st *trackStat) bool {
		return st.taste() > 0 && (st.heart > 0 || top[st.track.Ref()])
	})
	var listed, other []candidate
	for _, st := range all {
		weight := st.taste() * k.m.visibility(st.keys)
		if !top[st.track.Ref()] && (st.markedAt == 0 || k.since(st.markedAt) >= seedDays) {
			weight *= olderSeed
		}
		c := candidate{item: trackItem(st.track), artists: st.keys, weight: weight * weight}
		if len(k.lists.tracks[st.track.Ref()]) > 0 {
			listed = append(listed, c)
		} else {
			other = append(other, c)
		}
	}
	b := &board{m: k.m, r: k.r}
	return tracksIn(alternate(b.draw(listed), b.draw(other)))
}

func tracksIn(from []candidate) (out []source.Track) {
	for _, c := range from {
		out = append(out, *c.item.Track)
	}
	return out
}

// alternate takes from a and b in turn.
func alternate[T any](a, b []T) []T {
	out := make([]T, 0, len(a)+len(b))
	for i := range max(len(a), len(b)) {
		if i < len(a) {
			out = append(out, a[i])
		}
		if i < len(b) {
			out = append(out, b[i])
		}
	}
	return out
}

// mostPlayedLately are the tracks finished most in the last month.
func (m *Model) mostPlayedLately() map[source.Ref]bool {
	var all []*trackStat
	for _, st := range m.tracks {
		if st.lately >= seedPlays {
			all = append(all, st)
		}
	}
	slices.SortFunc(all, func(a, b *trackStat) int {
		return cmp.Or(cmp.Compare(b.lately, a.lately), compareRefs(a.track.Ref(), b.track.Ref()))
	})
	out := map[source.Ref]bool{}
	for _, st := range all[:min(len(all), seedTop)] {
		out[st.track.Ref()] = true
	}
	return out
}
