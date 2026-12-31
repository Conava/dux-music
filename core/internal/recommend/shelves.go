package recommend

import (
	"cmp"
	"context"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/similar"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Catalog is what the libraries hold, as far as this device knows without
// asking a server.
type Catalog interface {
	similar.Catalog
	// Libraries are the ids of those that are on.
	Libraries(ctx context.Context) ([]string, error)
	Albums(ctx context.Context, library string) ([]source.Album, error)
	// Songs are the library's tracks, with at least title and artists.
	Songs(ctx context.Context, library string) ([]source.Track, error)
	Favorites(ctx context.Context, library string) (source.SearchResult, error)
	// Present returns the tracks that can still be suggested, as they are now.
	Present(ctx context.Context, tracks []source.Track) []source.Track
	// ArtistName is the name of a library's artist, "" when it isn't known.
	ArtistName(ctx context.Context, library, id string) string
	// Playlists are those of this device, with their tracks.
	Playlists(ctx context.Context) ([]source.Playlist, error)
	// PlaylistGone says a playlist no longer exists.
	PlaylistGone(ctx context.Context, library, id string) bool
}

// Similar is an artist like another; Score is above 0 and at most 1.
type Similar struct {
	Name  string  `json:"name"`
	MBID  string  `json:"mbid"`
	Score float64 `json:"score"`
}

// shelfPlans are in the order Home gets them.
var shelfPlans = []shelfPlan{
	{id: ShelfBecause, size: 12, least: 6, tryOuts: 2, perArtist: 2},
	{id: ShelfDiscover, size: discoverSize, least: 6, tryOuts: 5, perArtist: 1, paged: true},
	{id: ShelfNewReleases, size: 12, least: 1, perArtist: 1, ordered: true},
	{id: ShelfForgotten, size: 12, least: 6, perArtist: 2},
	{id: ShelfKeepListening, size: 10, least: 1, perArtist: 1, ordered: true},
	{id: ShelfTimeOfDay, size: 12, least: 6, perArtist: 2},
	{id: ShelfWeekly, size: 30, least: 6, tryOuts: 5, perArtist: 1, fixed: true},
}

// fillOrder puts the shelves with the fewest candidates first, since what one
// shows is missing on the next.
var fillOrder = []string{ShelfKeepListening, ShelfNewReleases, ShelfBecause, ShelfForgotten, ShelfTimeOfDay, ShelfDiscover, ShelfWeekly}

// What Discover is made of.
const (
	// discoverSize is also how many songs of the libraries' own may make it up.
	discoverSize = 20
	// discoverMore is how long new songs alone can make it, for its own page;
	// Home shows the first discoverSize.
	discoverMore = 50
	// discoverTried are the unheard artists of the libraries drawn from.
	discoverTried = 60
	discoverSongs = 5
)

func planOf(id string) shelfPlan {
	return shelfPlans[slices.IndexFunc(shelfPlans, func(p shelfPlan) bool { return p.id == id })]
}

// lists are the stored answers of services.
type lists struct {
	// tracks are those like a seed, artists those like the artist of that key.
	tracks  map[source.Ref][]source.Track
	artists map[string][]Similar
	// found are online artists by key, nil for one no catalog has.
	found map[string]*Found
	// genres are those of artists by key.
	genres map[string][]string
	// playlists are the servers', as far as they were read.
	playlists []source.Playlist
}

// release is an album of a followed artist and when it was first seen, 0 when
// it was out before.
type release struct {
	artistID string
	album    source.Album
	seen     int64
}

// maker works out what could stand on each shelf.
type maker struct {
	m        *Model
	r        *rand.Rand
	catalog  Catalog
	lists    lists
	releases []release
	on       map[string]bool
	albums   map[source.Ref]source.Album
	byArtist map[string][]source.Album
	warned   map[string]bool
	// barred artists aren't seeds either.
	barred func(artist string) bool
	seen   *scene
}

func newMaker(ctx context.Context, m *Model, r *rand.Rand, c Catalog, l lists, releases []release) (*maker, error) {
	k := &maker{m: m, r: r, catalog: c, lists: l, releases: releases, on: map[string]bool{},
		albums: map[source.Ref]source.Album{}, byArtist: map[string][]source.Album{}, warned: map[string]bool{}, barred: func(string) bool { return false }}
	libs, err := c.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	for _, lib := range libs {
		k.on[lib] = true
		albums, err := c.Albums(ctx, lib)
		k.warn("albums", err)
		for _, a := range albums {
			k.albums[source.Ref{Library: lib, ID: a.ID}] = a
			if a.Name == source.UnknownAlbum {
				continue
			}
			if keys := m.albumKeys(a); len(keys) > 0 {
				k.byArtist[keys[0]] = append(k.byArtist[keys[0]], a)
			}
		}
	}
	return k, nil
}

func (k *maker) warn(what string, err error) {
	if err != nil && !k.warned[what] {
		k.warned[what] = true
		log.Warnf("recommendations: %s: %v", what, err)
	}
}

// score is relevance weighed by everything known about the item. Its square is
// the chance of a place, so what fits better wins often but not always.
func (k *maker) candidate(it Item, relevance, taste float64) candidate {
	keys := k.m.artistsOf(it)
	c := candidate{item: it, artists: keys}
	score := relevance * math.Exp(tasteSway*taste) * k.m.visibility(keys) * k.m.fatigue(it.key())
	if it.Track != nil {
		score *= k.m.rest(it.Track.Ref())
	}
	c.weight = score * score
	if k.m.unknown(keys) {
		c.relevance = relevance
	}
	return c
}

// familiar weighs something known: how often it was played counts as well,
// since that says best what is heard again.
func (k *maker) familiar(it Item, taste float64, plays int) candidate {
	keys := k.m.artistsOf(it)
	score := taste * (1 + math.Log1p(float64(plays))) * k.m.fatigue(it.key()) * math.Sqrt(k.m.visibility(keys))
	return candidate{item: it, artists: keys, weight: score * score}
}

func (k *maker) usable(t source.Track) bool {
	return k.on[t.Library] && t.Unavailable == "" && t.Title != ""
}

func (k *maker) known(ctx context.Context, test func(*trackStat) bool) []*trackStat {
	return k.stats(ctx, func(st *trackStat) bool { return st.listens > 0 && test(st) })
}

// stats are the tracks that test accepts and that are still there, heard or
// not. The order is the same each time, so that the same chance draws the same.
func (k *maker) stats(ctx context.Context, test func(*trackStat) bool) []*trackStat {
	var tracks []source.Track
	for _, st := range k.m.tracks {
		if k.on[st.track.Library] && test(st) {
			tracks = append(tracks, st.track)
		}
	}
	tracks = k.catalog.Present(ctx, tracks)
	slices.SortFunc(tracks, func(a, b source.Track) int { return compareRefs(a.Ref(), b.Ref()) })
	var out []*trackStat
	for _, t := range tracks {
		if k.usable(t) {
			st := *k.m.tracks[t.Ref()]
			st.track = t
			out = append(out, &st)
		}
	}
	return out
}

func compareRefs(a, b source.Ref) int {
	return cmp.Or(strings.Compare(a.Library, b.Library), strings.Compare(a.ID, b.ID))
}

func (k *maker) since(at int64) time.Duration { return k.m.now.Sub(time.Unix(at, 0)) }

func (k *maker) forgotten(ctx context.Context) []candidate {
	var out []candidate
	for _, st := range k.known(ctx, func(st *trackStat) bool {
		return k.since(st.last) >= forgotten && st.lasting() > forgottenOf && st.early*3 < st.listens &&
			(st.liked || st.finished >= 5 && st.finishedDays >= 3)
	}) {
		c := k.familiar(trackItem(st.track), st.lasting(), st.finished)
		c.item.Reason = Reason{Code: ReasonForgotten}
		out = append(out, c)
	}
	return out
}

// timeOfDay takes what is heard in this part of the day more than in others.
func (k *maker) timeOfDay(ctx context.Context) []candidate {
	slot := slotOf(k.m.now)
	total := 0.0
	for _, n := range k.m.slots {
		total += n
	}
	if k.m.listens < timeListens || k.since(k.m.since) < timeSpan || total == 0 || k.m.slots[slot] == 0 {
		return nil
	}
	usual := k.m.slots[slot] / total
	var out []candidate
	for _, st := range k.known(ctx, func(st *trackStat) bool { return st.slots[slot] > 0 && st.taste() > timeTaste }) {
		all := 0.0
		for _, n := range st.slots {
			all += n
		}
		lift := (st.slots[slot] + 10*usual) / (all + 10) / usual
		c := k.familiar(trackItem(st.track), st.taste()*max(0.5, min(2, lift)), st.finished)
		c.item.Reason = Reason{Code: ReasonTime}
		out = append(out, c)
	}
	return out
}

// keepListening are the albums and playlists begun and not finished lately,
// then the tracks heard again and again, in order.
func (k *maker) keepListening(ctx context.Context) []candidate {
	type begun struct {
		candidate
		at float64
	}
	var all []begun
	add := func(it Item, at float64) {
		it.Reason = Reason{Code: ReasonContinue}
		all = append(all, begun{candidate{item: it, artists: k.m.artistsOf(it)}, at})
	}
	for _, l := range k.m.started {
		lib := l.origin.Library
		if lib != "" && !k.on[lib] || !l.chosen && len(l.tracks) < 2 {
			continue
		}
		left := 0.5
		var it Item
		if l.origin.Kind == source.ItemAlbum {
			ref := source.Ref{Library: lib, ID: l.origin.ID}
			a, ok := k.albums[ref]
			if !ok {
				a = source.Album{Library: lib, ID: ref.ID, Name: cmp.Or(l.origin.Name, l.from.Album), Artist: cmp.Or(l.from.AlbumArtist, l.from.Artist), CoverID: l.from.AlbumCoverID(), Year: l.from.Year}
				if a.Artist == l.from.Artist {
					a.ArtistID, a.Artists = l.from.ArtistID, l.from.Artists
				}
			}
			if a.Name == "" || a.Name == source.UnknownAlbum {
				continue
			}
			if a.TrackCount > 0 {
				left = 1 - float64(len(l.tracks))/float64(a.TrackCount)
			}
			it = albumItem(a)
		} else {
			if l.origin.Name == "" || k.catalog.PlaylistGone(ctx, lib, l.origin.ID) {
				continue
			}
			it = playlistItem(source.Playlist{Library: lib, ID: l.origin.ID, Name: l.origin.Name})
		}
		// Heard to the end and played on several days is on repeat.
		if left < 0.1 {
			if len(l.days) < 3 {
				continue
			}
			left = 0.1
		}
		add(it, 1+fade(k.m.daysAgo(l.last), 3)*(0.3+0.7*left))
	}
	for _, st := range k.known(ctx, func(st *trackStat) bool {
		return st.recent >= 3 && st.finishedDays >= 3 && k.since(st.last) < 7*day && st.taste() > timeTaste
	}) {
		add(trackItem(st.track), fade(k.m.daysAgo(st.last), 3)*st.taste())
	}
	slices.SortStableFunc(all, func(a, b begun) int { return cmp.Compare(b.at, a.at) })
	out := make([]candidate, len(all))
	for i, b := range all {
		out[i] = b.candidate
	}
	return out
}

// newReleases go by the week they were first seen and within it by taste, then
// those that were out before the artist was first checked, by year. A
// follow is a clear wish, so ignoring them holds an artist back only a little.
func (k *maker) newReleases() []candidate {
	type dated struct {
		candidate
		week  int
		score float64
	}
	var all []dated
	for _, r := range k.releases {
		a := r.album
		ref := source.Ref{Library: a.Library, ID: a.ID}
		if own, ok := k.albums[ref]; ok {
			a = own
		}
		by := source.Ref{Library: a.Library, ID: r.artistID}
		if heard := k.m.albums[ref]; k.m.unfollowed[by] || heard != nil && heard.weight > 0 {
			continue
		}
		it := albumItem(a)
		keys := k.m.artistsOf(it)
		it.Reason = Reason{Code: ReasonNew, SeedKind: source.ItemArtist, SeedID: r.artistID, SeedLibrary: a.Library, SeedName: a.Artist}
		week := int(k.since(r.seen) / (7 * day))
		if r.seen == 0 {
			week = 100 + k.m.now.Year() - a.Year
		}
		all = append(all, dated{candidate{item: it, artists: keys}, week,
			math.Exp(tasteSway*k.m.tasteOf(keys)) * max(releaseVisible, k.m.visibility(keys))})
	}
	slices.SortStableFunc(all, func(a, b dated) int { return cmp.Or(cmp.Compare(a.week, b.week), cmp.Compare(b.score, a.score)) })
	out := make([]candidate, len(all))
	for i, r := range all {
		out[i] = r.candidate
	}
	return out
}

// seeds are the tracks the listener liked or took to lately, in the order they
// get their turn.
func (k *maker) seeds(ctx context.Context) []source.Track {
	recent := func(at int64) bool { return at > 0 && k.since(at) < seedDays }
	var all []candidate
	for _, st := range k.known(ctx, func(st *trackStat) bool {
		return st.taste() > 0 && (st.markedAt > 0 || st.finished >= seedPlays)
	}) {
		weight := st.taste() * k.m.visibility(st.keys)
		lately := recent(st.markedAt) || st.finished >= seedPlays && recent(st.last)
		if !lately {
			weight *= olderSeed
		}
		all = append(all, candidate{item: trackItem(st.track), artists: st.keys, weight: weight * weight})
	}
	return tracksIn((&board{m: k.m, r: k.r}).draw(all))
}

// nth is what place r of a list is worth against the first.
func nth(r int) float64 { return 10 / float64(10+r) }

func sorted[V any](m map[source.Ref]V) []source.Ref {
	refs := make([]source.Ref, 0, len(m))
	for r := range m {
		refs = append(refs, r)
	}
	slices.SortFunc(refs, compareRefs)
	return refs
}

// tracksOf are up to limit tracks per library of the artists with these keys.
func (k *maker) tracksOf(ctx context.Context, keys []string, limit int) []source.Track {
	ids := map[string][]string{}
	for _, key := range keys {
		for _, ref := range k.scene(ctx).ids[key] {
			ids[ref.Library] = append(ids[ref.Library], ref.ID)
		}
	}
	var out []source.Track
	for _, lib := range slices.Sorted(maps.Keys(ids)) {
		ts, err := k.catalog.TracksByArtists(ctx, lib, ids[lib], limit)
		k.warn("tracks by artist", err)
		out = append(out, ts...)
	}
	return out
}

// likeness is what brings an artist near the listener.
type likeness struct {
	fit    float64
	reason Reason
	artist string
}

// near are the artists like those the listener likes, by the stored lists.
func (k *maker) near() map[string]likeness {
	out := map[string]likeness{}
	for _, key := range slices.Sorted(maps.Keys(k.lists.artists)) {
		a := k.m.artists[key]
		if a == nil || a.taste <= 0 || k.barred(key) {
			continue
		}
		for _, s := range k.lists.artists[key] {
			fit := similarFit * s.Score * math.Exp(tasteSway*a.taste)
			if to := ArtistKey("", "", s.Name); fit > out[to].fit {
				out[to] = likeness{fit, Reason{Code: ReasonSimilar, SeedKind: source.ItemArtist, SeedName: a.name}, key}
			}
		}
	}
	return out
}

// discover are songs the listener neither played nor hearted: new ones that
// services name and no library holds, and those of artists hardly heard that
// wait in a library.
func (k *maker) discover(ctx context.Context) (fresh, held []candidate) {
	near := k.near()
	fresh = k.freshSongs(near, func(t source.Track, _ []string) bool { return !k.m.holds(t) && !k.m.had(t) })
	return fresh, k.heldSongs(ctx, near)
}

// heldSongs picks some of the unheard artists first, since reading the songs of
// all of them would take long.
func (k *maker) heldSongs(ctx context.Context, near map[string]likeness) []candidate {
	most := 0.0
	for _, share := range k.m.genres {
		most = max(most, share)
	}
	fits := map[string]float64{}
	var artists []candidate
	for _, key := range slices.Sorted(maps.Keys(k.byArtist)) {
		if !k.m.unheard([]string{key}) || k.barred(key) {
			continue
		}
		best := 0.0
		for _, a := range k.byArtist[key] {
			for _, g := range source.GenreKeys(a.Genre) {
				best = max(best, k.m.genres[g])
			}
		}
		fits[key] = anyFit + near[key].fit
		if best > 0 {
			fits[key] += genreFit * best / most
		}
		c := k.candidate(albumItem(k.byArtist[key][0]), fits[key], unheardShare*k.m.tasteOf([]string{key}))
		c.artists = []string{key}
		artists = append(artists, c)
	}
	drawn := (&board{m: k.m, r: k.r}).draw(artists)
	keys := make([]string, 0, discoverTried)
	for _, c := range drawn[:min(len(drawn), discoverTried)] {
		keys = append(keys, c.artists[0])
	}
	songs := map[string][]source.Track{}
	for chunk := range slices.Chunk(keys, 10) {
		for _, t := range k.tracksOf(ctx, chunk, 80) {
			if by := k.m.trackKeys(t); k.usable(t) && !k.m.had(t) && len(by) > 0 && fits[by[0]] > 0 {
				songs[by[0]] = append(songs[by[0]], t)
			}
		}
	}
	var out []candidate
	for _, key := range keys {
		tracks := songs[key][:min(len(songs[key]), discoverSongs)]
		for _, t := range tracks {
			it := trackItem(t)
			it.Reason = Reason{Code: ReasonFresh}
			if l, ok := near[key]; ok {
				it.Reason, it.SeedArtists = l.reason, []string{l.artist}
			}
			c := k.candidate(it, fits[key], k.m.Taste(t))
			// An artist isn't likelier for having more songs.
			c.weight /= float64(len(tracks))
			out = append(out, c)
		}
	}
	return out
}

// unheardSongs are the fresh songs of artists hardly heard and held by no
// library, as the weekly list takes them.
func (k *maker) unheardSongs(near map[string]likeness) []candidate {
	return k.freshSongs(near, func(_ source.Track, keys []string) bool {
		return k.m.unheard(keys) && len(k.byArtist[keys[0]]) == 0
	})
}

// freshSongs are those services found like what was liked, and the best known
// ones of artists like the listener's, as far as takes accepts them.
func (k *maker) freshSongs(near map[string]likeness, takes func(source.Track, []string) bool) []candidate {
	type found struct {
		track  source.Track
		fit    float64
		best   float64
		reason Reason
		seed   []string
	}
	tracks := map[source.Ref]found{}
	add := func(t source.Track, fit float64, reason Reason, seed []string) {
		keys := k.m.trackKeys(t)
		if !k.usable(t) || len(keys) == 0 || !takes(t, keys) {
			return
		}
		f := tracks[t.Ref()]
		f.track = t
		f.fit += fit
		if fit > f.best {
			f.best, f.reason, f.seed = fit, reason, seed
		}
		tracks[t.Ref()] = f
	}
	starters := map[source.Ref]string{}
	for key, f := range k.lists.found {
		if f != nil && len(f.Songs) > 0 {
			starters[f.Songs[0].Ref()] = key
		}
	}
	for _, seed := range sorted(k.lists.tracks) {
		var reason Reason
		var keys []string
		if st := k.m.tracks[seed]; st != nil {
			keys = st.keys
			reason = Reason{Code: ReasonSimilar, SeedKind: source.ItemTrack, SeedID: seed.ID, SeedLibrary: seed.Library, SeedName: st.track.Title}
		} else if key, ok := starters[seed]; ok {
			by := k.lists.found[key].Artist
			keys = []string{key}
			reason = Reason{Code: ReasonSimilar, SeedKind: source.ItemArtist, SeedID: by.ID, SeedLibrary: by.Library, SeedName: by.Name}
		} else {
			continue
		}
		if slices.ContainsFunc(keys, k.barred) {
			continue
		}
		for place, t := range k.lists.tracks[seed] {
			add(t, listFit*nth(place), reason, keys)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(near)) {
		f := k.lists.found[key]
		if f == nil {
			continue
		}
		for place, t := range f.Songs {
			add(t, near[key].fit*nth(place), near[key].reason, []string{near[key].artist})
		}
	}
	var out []candidate
	for _, ref := range sorted(tracks) {
		f := tracks[ref]
		it := trackItem(f.track)
		it.Reason, it.SeedArtists = f.reason, f.seed
		out = append(out, k.candidate(it, f.fit, k.m.Taste(f.track)))
	}
	return out
}

// fillDiscover puts what no library holds first and lets it make up the shelf,
// artists hardly known leading. The libraries' own songs stand in only while
// there are fewer than discoverSize others, and a second song of an artist only
// while there are fewer than that altogether.
func (b *board) fillDiscover(p shelfPlan, kept []Item, isNew func(Item) bool, hardlyKnown func(candidate) bool, fresh, held []candidate) []Item {
	var out, own []Item
	for _, it := range kept {
		if isNew(it) {
			out = append(out, it)
			continue
		}
		// New songs take their places first.
		b.drop(it)
		own = append(own, it)
	}
	out = b.fill(p, b.fill(p, out, filter(fresh, hardlyKnown)), fresh)
	p.size = min(p.size, discoverSize)
	own = own[:max(0, min(len(own), p.size-len(out)))]
	for _, it := range own {
		b.put(it, b.m.artistsOf(it), map[string]int{})
	}
	out = b.fill(p, append(out, own...), held)
	if len(out) >= p.size {
		return out
	}
	p.perArtist = 2
	out = b.fill(p, b.fill(p, out, fresh), held)
	return append(filter(out, isNew), filter(out, func(it Item) bool { return !isNew(it) })...)
}

// isNew says whether no library holds an item's song.
func (k *maker) isNew(it Item) bool { return it.Track != nil && !k.m.holds(*it.Track) }

// hardlyKnown says whether a candidate's artist is in no library and was hardly
// heard.
func (k *maker) hardlyKnown(c candidate) bool {
	return k.m.unheard(c.artists) && len(k.byArtist[c.artists[0]]) == 0
}

func filter[T any](from []T, test func(T) bool) (out []T) {
	for _, v := range from {
		if test(v) {
			out = append(out, v)
		}
	}
	return out
}

// weekly is a list of tracks for a week: what was liked and not heard for some
// time, and tracks that are new to the listener.
func (k *maker) weekly(ctx context.Context) (known, fresh []candidate) {
	if k.m.distinct < weeklyTracks {
		return nil, nil
	}
	rested := func(d time.Duration) []candidate {
		var out []candidate
		for _, st := range k.known(ctx, func(st *trackStat) bool {
			return k.since(st.last) >= d && st.lasting() > 0.1 && st.early*3 < st.listens
		}) {
			c := k.familiar(trackItem(st.track), st.lasting(), st.finished)
			c.item.Reason = Reason{Code: ReasonForgotten}
			out = append(out, c)
		}
		return out
	}
	if known = rested(weeklyRest); len(known) < 2*weeklyKnown {
		known = rested(weeklySoon)
	}
	fresh = k.unheardSongs(k.near())
	keys := slices.Sorted(maps.Keys(k.byArtist))
	k.r.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	for chunk := range slices.Chunk(keys[:min(len(keys), 200)], 20) {
		for _, t := range k.tracksOf(ctx, chunk, 40) {
			if st := k.m.tracks[t.Ref()]; !k.usable(t) || st != nil && st.listens > 0 {
				continue
			}
			it := trackItem(t)
			it.Reason = Reason{Code: ReasonFresh}
			fresh = append(fresh, k.candidate(it, anyFit, k.m.Taste(t)))
		}
	}
	return known, fresh
}
