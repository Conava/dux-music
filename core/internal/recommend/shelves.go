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

	"github.com/Conava/dux-music/core/internal/similar"
	"github.com/Conava/dux-music/core/internal/source"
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
	{id: ShelfDiscover, size: 20, least: 6, tryOuts: 5, perArtist: 1},
	{id: ShelfNewReleases, size: 12, least: 1, perArtist: 1, ordered: true},
	{id: ShelfForgotten, size: 12, least: 6, perArtist: 2},
	{id: ShelfKeepListening, size: 10, least: 3, perArtist: 1, ordered: true},
	{id: ShelfTimeOfDay, size: 12, least: 6, perArtist: 2},
	{id: ShelfWeekly, size: 30, least: 6, tryOuts: 5, perArtist: 1, fixed: true},
}

// fillOrder puts the shelves with the fewest candidates first, since what one
// shows is missing on the next.
var fillOrder = []string{ShelfKeepListening, ShelfNewReleases, ShelfBecause, ShelfForgotten, ShelfTimeOfDay, ShelfDiscover, ShelfWeekly}

func planOf(id string) shelfPlan {
	return shelfPlans[slices.IndexFunc(shelfPlans, func(p shelfPlan) bool { return p.id == id })]
}

// lists are the stored answers of services.
type lists struct {
	// tracks are those like a seed, artists those like the artist of that key.
	tracks  map[source.Ref][]source.Track
	artists map[string][]Similar
	// found are online artists by key, nil for one no catalog has.
	found map[string]*source.Artist
}

// release is an album of a followed artist and when it was first seen.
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

// known are the heard tracks that test accepts and that are still there. The
// order is the same each time, so that the same chance draws the same.
func (k *maker) known(ctx context.Context, test func(*trackStat) bool) []*trackStat {
	var tracks []source.Track
	for _, st := range k.m.tracks {
		if st.listens > 0 && k.on[st.track.Library] && test(st) {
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
				a = source.Album{Library: lib, ID: ref.ID, Name: cmp.Or(l.origin.Name, l.from.Album), Artist: cmp.Or(l.from.AlbumArtist, l.from.Artist), CoverID: l.from.CoverID, Year: l.from.Year}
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

// newReleases go by the week they were first seen and within it by taste. A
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
		all = append(all, dated{candidate{item: it, artists: keys}, int(k.since(r.seen) / (7 * day)),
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
// get their turn; those of the last days, in resting, are left out.
func (k *maker) seeds(ctx context.Context, resting map[itemKey]bool) []source.Track {
	recent := func(at int64) bool { return at > 0 && k.since(at) < seedDays }
	var all []candidate
	for _, st := range k.known(ctx, func(st *trackStat) bool {
		return st.taste() > 0 && (st.markedAt > 0 || st.finished >= seedPlays) && !resting[itemKey{source.ItemTrack, st.track.Library, st.track.ID}]
	}) {
		weight := st.taste() * k.m.visibility(st.keys)
		lately := recent(st.markedAt) || st.finished >= seedPlays && recent(st.last)
		if !lately {
			weight *= olderSeed
		}
		all = append(all, candidate{item: trackItem(st.track), artists: st.keys, weight: weight * weight})
	}
	var out []source.Track
	for _, c := range (&board{m: k.m, r: k.r}).draw(all) {
		out = append(out, *c.item.Track)
	}
	return out
}

// because are tracks like seed by other artists that weren't heard lately.
func (k *maker) because(ctx context.Context, seed source.Track) []candidate {
	own := k.m.trackKeys(seed)
	skip := func(t source.Track) bool {
		if !k.usable(t) || slices.ContainsFunc(k.m.trackKeys(t), func(a string) bool { return slices.Contains(own, a) }) {
			return true
		}
		st := k.m.tracks[t.Ref()]
		return st != nil && st.listens > 0 && k.since(st.last) < forgotten
	}
	scores := map[source.Ref]float64{}
	tracks := map[source.Ref]source.Track{}
	add := func(t source.Track, score float64) {
		if !skip(t) {
			scores[t.Ref()] += score
			if _, ok := tracks[t.Ref()]; !ok {
				tracks[t.Ref()] = t
			}
		}
	}
	for _, c := range similar.Candidates(ctx, similar.Input{Seeds: []source.Track{seed}, Catalog: k.catalog, Skip: skip}) {
		add(c.Track, c.Score)
	}
	for place, t := range k.lists.tracks[seed.Ref()] {
		add(t, listFit*nth(place))
	}
	if len(own) > 0 {
		for _, s := range k.lists.artists[own[0]] {
			for _, t := range k.tracksOf(ctx, []string{ArtistKey("", "", s.Name)}, 10) {
				add(t, similarFit*s.Score)
			}
		}
	}
	reason := Reason{Code: ReasonBecause, SeedKind: source.ItemTrack, SeedID: seed.ID, SeedLibrary: seed.Library, SeedName: seed.Title}
	var out []candidate
	for _, ref := range sorted(scores) {
		it := trackItem(tracks[ref])
		it.Reason, it.SeedArtists = reason, own
		out = append(out, k.candidate(it, scores[ref], k.m.Taste(tracks[ref])))
	}
	return out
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
		for _, a := range k.byArtist[key] {
			id := a.ArtistID
			if len(a.Artists) > 0 {
				id = a.Artists[0].ID
			}
			if id != "" && !slices.Contains(ids[a.Library], id) {
				ids[a.Library] = append(ids[a.Library], id)
			}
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

// discover are artists the listener never or hardly heard: those of the own
// libraries and those that services name.
func (k *maker) discover() []candidate {
	near := k.near()
	most := 0.0
	for _, share := range k.m.genres {
		most = max(most, share)
	}
	var out []candidate
	for _, key := range slices.Sorted(maps.Keys(k.byArtist)) {
		if !k.m.unheard([]string{key}) {
			continue
		}
		albums := k.byArtist[key]
		for _, a := range albums {
			fit := anyFit
			best := 0.0
			for _, g := range source.GenreKeys(a.Genre) {
				best = max(best, k.m.genres[g])
			}
			if best > 0 {
				fit += genreFit * best / most
			}
			it := albumItem(a)
			it.Reason = Reason{Code: ReasonFresh}
			if l, ok := near[key]; ok {
				fit += l.fit
				it.Reason, it.SeedArtists = l.reason, []string{l.artist}
			}
			c := k.candidate(it, fit, k.m.AlbumTaste(a))
			// An artist isn't likelier for having more albums.
			c.weight /= float64(len(albums))
			out = append(out, c)
		}
	}
	type found struct {
		track  source.Track
		fit    float64
		best   float64
		reason Reason
		seed   []string
	}
	tracks := map[source.Ref]found{}
	for _, seed := range sorted(k.lists.tracks) {
		st := k.m.tracks[seed]
		if st == nil || slices.ContainsFunc(st.keys, k.barred) {
			continue
		}
		for place, t := range k.lists.tracks[seed] {
			if !k.usable(t) || !k.m.unheard(k.m.trackKeys(t)) {
				continue
			}
			f := tracks[t.Ref()]
			f.track = t
			fit := listFit * nth(place)
			f.fit += fit
			if fit > f.best {
				f.best = fit
				f.reason = Reason{Code: ReasonSimilar, SeedKind: source.ItemTrack, SeedID: seed.ID, SeedLibrary: seed.Library, SeedName: st.track.Title}
				f.seed = st.keys
			}
			tracks[t.Ref()] = f
		}
	}
	for _, ref := range sorted(tracks) {
		f := tracks[ref]
		it := trackItem(f.track)
		it.Reason, it.SeedArtists = f.reason, f.seed
		out = append(out, k.candidate(it, f.fit, k.m.Taste(f.track)))
	}
	for _, key := range slices.Sorted(maps.Keys(near)) {
		a := k.lists.found[key]
		if a == nil || !k.on[a.Library] || len(k.byArtist[key]) > 0 || !k.m.unheard([]string{key}) {
			continue
		}
		it := artistItem(*a)
		it.Reason, it.SeedArtists = near[key].reason, []string{near[key].artist}
		out = append(out, k.candidate(it, near[key].fit, 0))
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
	for _, c := range k.discover() {
		if c.item.Track != nil {
			fresh = append(fresh, c)
		}
	}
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
