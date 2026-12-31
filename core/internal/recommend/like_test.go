package recommend

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/similar"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// stall is a small library written by hand: a line per song, "artist, artist: title | genre".
type stall struct {
	tracks []source.Track
	lists  []source.Playlist
}

func by(library, line string) source.Track {
	head, genre, _ := strings.Cut(line, " | ")
	names, title, _ := strings.Cut(head, ": ")
	t := source.Track{Library: library, ID: library + " " + head, Title: title, Artist: names, Genre: genre, Duration: 200}
	for _, n := range strings.Split(names, ", ") {
		t.Artists = append(t.Artists, source.ArtistRef{ID: library + " " + n, Name: n})
	}
	t.ArtistID = t.Artists[0].ID
	return t
}

func several(library string, lines ...string) (out []source.Track) {
	for _, line := range lines {
		out = append(out, by(library, line))
	}
	return out
}

func list(id string, tracks ...source.Track) source.Playlist {
	return source.Playlist{ID: id, Name: id, Tracks: tracks, TrackCount: len(tracks)}
}

// crowd are n songs of n artists of a genre.
func crowd(library, genre string, n int) (out []source.Track) {
	for i := range n {
		out = append(out, by(library, fmt.Sprintf("%s act %d: tune %d | %s", genre, i, i, genre)))
	}
	return out
}

func (c *stall) in(lib string, limit int, test func(source.Track) bool) (out []source.Track, err error) {
	for _, t := range c.tracks {
		if t.Library == lib && len(out) < limit && test(t) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (c *stall) TracksByArtists(_ context.Context, lib string, ids []string, limit int) ([]source.Track, error) {
	return c.in(lib, limit, func(t source.Track) bool {
		return slices.ContainsFunc(t.Artists, func(a source.ArtistRef) bool { return slices.Contains(ids, a.ID) })
	})
}

func (c *stall) Collaborators(_ context.Context, lib string, ids []string, _ int) (out []similar.Collaborator, err error) {
	shared := map[string]int{}
	for _, t := range c.tracks {
		if t.Library == lib && slices.ContainsFunc(t.Artists, func(a source.ArtistRef) bool { return slices.Contains(ids, a.ID) }) {
			for _, a := range t.Artists {
				if !slices.Contains(ids, a.ID) {
					shared[a.ID]++
				}
			}
		}
	}
	for id, n := range shared {
		out = append(out, similar.Collaborator{ID: id, Count: n})
	}
	return out, nil
}

func (c *stall) TracksByGenre(_ context.Context, lib, genre string, limit int) ([]source.Track, error) {
	return c.in(lib, limit, func(t source.Track) bool { return source.HasGenre(t.Genre, genre) })
}

func (c *stall) Libraries(context.Context) ([]string, error) { return []string{"files", "yt"}, nil }

func (c *stall) Albums(_ context.Context, lib string) (out []source.Album, err error) {
	for _, t := range c.tracks {
		if t.Library == lib {
			out = append(out, source.Album{Library: lib, ID: "of " + t.ID, Name: t.Title, Artist: t.Artist, ArtistID: t.ArtistID, Artists: t.Artists, Genre: t.Genre})
		}
	}
	return out, nil
}

func (c *stall) Songs(_ context.Context, lib string) ([]source.Track, error) {
	return c.in(lib, 10_000, func(source.Track) bool { return true })
}

func (c *stall) Favorites(context.Context, string) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}
func (c *stall) Present(_ context.Context, tracks []source.Track) []source.Track { return tracks }
func (c *stall) ArtistName(context.Context, string, string) string               { return "" }
func (c *stall) Playlists(context.Context) ([]source.Playlist, error)            { return c.lists, nil }
func (c *stall) PlaylistGone(context.Context, string, string) bool               { return false }

const zaag = "Dr. Peacock, Sefa: Summer of Zaag | Frenchcore; Hardcore"

// What stands on "More like" a hardcore techno song, by each thing that can
// link a song to it.
func TestMoreLikeASong(t *testing.T) {
	hardcore := several("files", "GPF: Kick It | Gabber", "Dr Donk: Donk | Hardcore Techno", "Maxtreme: Loud | Uptempo Hardcore", "Billx: Rave | Hardcore")
	rock := several("yt", "Måneskin: Slave | Rock; Glam Rock", "Bullet For My Valentine: Hand of Blood | Metalcore; Post-Hardcore")
	fans := several("yt", "Måneskin: Slave", "Bullet For My Valentine: Hand of Blood")
	for name, c := range map[string]struct {
		seed   string
		tracks []source.Track
		lists  []source.Playlist
		found  lists
		// likes are played a lot and finished.
		likes     []source.Track
		want, not []string
	}{
		"the same artists, in every library": {
			tracks: several("yt", "Dr. Peacock: Trip to Latvia", "Sefa: Going Under", "Somebody: Else"),
			want:   []string{"Trip to Latvia", "Going Under"}, not: []string{"Else", "Summer of Zaag"},
		},
		"people they worked with on other songs": {
			tracks: several("files", "Billx, Dr. Peacock: Together", "Billx: Alone | Hardcore", "Stranger: Nothing"),
			want:   []string{"Together", "Alone"}, not: []string{"Nothing"},
		},
		"people they worked with, known only from an answer": {
			tracks: several("yt", "Billx: Alone"),
			found:  lists{tracks: map[source.Ref][]source.Track{{Library: "yt", ID: "x"}: several("yt", "Dr. Peacock, Billx: Together")}},
			want:   []string{"Alone"},
		},
		"one song with somebody of other music isn't enough": {
			tracks: several("files", "Dr. Peacock, Tenor: Aria Kicks | Hardcore", "Tenor: Aria | Opera"),
			want:   []string{"Aria Kicks"}, not: []string{"Aria"},
		},
		"the same genre by any of its names": {
			tracks: slices.Concat(hardcore, rock, crowd("files", "House", 3), crowd("files", "Jazz", 3)),
			want:   []string{"Kick It", "Donk", "Loud", "Rave"}, not: []string{"Slave", "Hand of Blood", "tune 0"},
		},
		"Electronic alone is no reason": {
			tracks: slices.Concat(hardcore, several("files", "Somebody: Soft Pads | Electronic", "Another: Chart | Pop", "Third: Any | Music")),
			want:   []string{"Kick It"}, not: []string{"Soft Pads", "Chart", "Any"},
		},
		"a broad genre is better than nothing for a song that has no other": {
			seed:   "Nobody: Untitled | Electronic",
			tracks: slices.Concat(several("files", "Somebody: Soft Pads | Electronic"), rock),
			want:   []string{"Soft Pads"}, not: []string{"Slave", "Hand of Blood"},
		},
		"a service's list, without the other music the listener likes": {
			tracks: rock,
			found:  lists{tracks: map[source.Ref][]source.Track{{Library: "files", ID: "files " + strings.Split(zaag, " | ")[0]}: slices.Concat(fans, several("yt", "Partyraiser: Bass"))}},
			likes:  rock,
			want:   []string{"Bass"}, not: []string{"Slave", "Hand of Blood"},
		},
		"the genres a service told": {
			found: lists{
				tracks: map[source.Ref][]source.Track{{Library: "files", ID: "files " + strings.Split(zaag, " | ")[0]}: slices.Concat(fans, several("yt", "Partyraiser: Bass"))},
				genres: map[string][]string{"måneskin": {"rock"}, "maneskin": {"rock"}, "bullet for my valentine": {"metalcore"}, "partyraiser": {"hardcore techno"}},
			},
			want: []string{"Bass"}, not: []string{"Slave", "Hand of Blood"},
		},
		"a song without a genre goes with what most of its list is": {
			seed: "Newcomer: Fresh",
			found: lists{
				tracks: map[source.Ref][]source.Track{{Library: "files", ID: "files Newcomer: Fresh"}: slices.Concat(several("yt", "A: One", "B: Two", "C: Three"), fans)},
				genres: map[string][]string{"a": {"gabber"}, "b": {"hardcore"}, "c": {"frenchcore"}, "maneskin": {"rock"}, "bullet for my valentine": {"metalcore"}},
			},
			want: []string{"One", "Two", "Three"}, not: []string{"Slave", "Hand of Blood"},
		},
		"a playlist of one kind of music": {
			lists: []source.Playlist{list("Zaagtime", slices.Concat(several("yt", "Dr. Peacock, Sefa: Summer of Zaag", "Unknown Hero: Untagged"), crowd("files", "Hardcore", 8))...)},
			want:  []string{"Untagged", "tune 0"},
		},
		"a playlist of a few artists": {
			lists: []source.Playlist{list("Live", several("yt", "Dr. Peacock, Sefa: Summer of Zaag", "Duo: a", "Duo: b", "Duo: c", "Trio: d", "Trio: e", "Trio: f")...)},
			want:  []string{"a", "f"},
		},
		"a playlist of everything counts for little": {
			lists: []source.Playlist{
				list("Liked", slices.Concat(several("yt", "Dr. Peacock, Sefa: Summer of Zaag", "Unknown Hero: Untagged"), crowd("files", "Hardcore", 5), crowd("files", "Jazz", 8), crowd("files", "Country", 8), rock)...),
				list("Party", slices.Concat(several("yt", "Dr. Peacock, Sefa: Summer of Zaag", "Unknown Hero: Untagged"), crowd("files", "Rap", 5), crowd("files", "Salsa", 5), rock)...),
			},
			not: []string{"Untagged", "Slave", "Hand of Blood"},
		},
		"a rock playlist it strayed into": {
			lists: []source.Playlist{list("Guitars", slices.Concat(several("yt", "Dr. Peacock, Sefa: Summer of Zaag"), crowd("files", "Metalcore", 9), rock)...)},
			not:   []string{"Slave", "Hand of Blood", "tune 0"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			seed := by("files", zaag)
			if c.seed != "" {
				seed = by("files", c.seed)
			}
			l := newDiary()
			for i := range 6 {
				l.hear(seed, ago(float64(i)), 200, history.Heard{})
				for _, liked := range c.likes {
					l.hear(liked, ago(float64(20+i)), 200, history.Heard{})
				}
			}
			catalog := &stall{tracks: append(slices.Clone(c.tracks), seed), lists: c.lists}
			l.Songs = catalog.tracks
			if c.found.found == nil {
				c.found.found = map[string]*Found{}
			}
			k, err := newMaker(t.Context(), NewModel(l.Records, noon), rand.New(rand.NewPCG(1, 2)), catalog, c.found, nil)
			require.NoError(t, err)
			var got []string
			for _, a := range k.because(t.Context(), seed).all() {
				got = append(got, a.item.Track.Title)
			}
			assert.Subset(t, got, c.want)
			for _, title := range c.not {
				assert.NotContains(t, got, title)
			}
		})
	}
}

// Without a genre to go by, what an account likes is only held back.
func TestAServiceNamesWhatAnAccountLikes(t *testing.T) {
	seed, liked := by("yt", "Dr. Peacock: Trip"), by("yt", "Måneskin: Slave")
	l := newDiary()
	for i := range 6 {
		l.hear(liked, ago(float64(20+i)), 200, history.Heard{})
	}
	answer := lists{tracks: map[source.Ref][]source.Track{seed.Ref(): append(several("yt", "Måneskin: Another"), several("yt", "Stranger: Bass")...)}}
	k, err := newMaker(t.Context(), NewModel(l.Records, noon), rand.New(rand.NewPCG(1, 2)), &stall{tracks: []source.Track{seed, liked}}, answer, nil)
	require.NoError(t, err)
	weights := map[string]float64{}
	for _, c := range k.because(t.Context(), seed).all() {
		weights[c.item.Track.Title] = c.weight
	}
	require.Len(t, weights, 2)
	assert.Less(t, weights["Another"], weights["Bass"]/2)
}

// The shelf holds each kind of link, and the artist's own songs don't take it over.
func TestMoreLikeHasSomeOfEverything(t *testing.T) {
	seed := by("files", zaag)
	songs := []source.Track{seed}
	for i := range 20 {
		songs = append(songs, several("files", fmt.Sprintf("Dr. Peacock: Own %d | Hardcore", i), fmt.Sprintf("Billx: Friend %d | Hardcore", i))...)
	}
	songs = append(songs, by("files", "Billx, Dr. Peacock: Friend Together | Hardcore"))
	songs = append(songs, crowd("files", "Gabber", 40)...)
	mates := several("yt", "Dr. Peacock, Sefa: Summer of Zaag", "Mate A: Mate 1", "Mate A: Mate 2", "Mate B: Mate 3", "Mate B: Mate 4")
	catalog := &stall{tracks: songs, lists: []source.Playlist{list("Mates", mates...)}}
	l := newDiary()
	l.hear(seed, ago(1), 200, history.Heard{})
	l.Songs = songs
	m := NewModel(l.Records, noon)
	r := rand.New(rand.NewPCG(1, 2))
	k, err := newMaker(t.Context(), m, r, catalog, lists{}, nil)
	require.NoError(t, err)
	b := newBoard(m, r, k.barred, func(string, string) bool { return false })
	// Both have their places on Home already.
	b.artists[ArtistKey("", "", "Dr. Peacock")] = homePerArtist
	b.host = among(m.trackKeys(seed))

	items := b.fillLike(planOf(ShelfBecause), nil, k.because(t.Context(), seed))
	counts := map[string]int{}
	for _, it := range items {
		word, _, _ := strings.Cut(it.Track.Title, " ")
		counts[word]++
	}
	require.Len(t, items, 12)
	assert.Equal(t, 2, counts["Own"])
	assert.Positive(t, counts["Friend"])
	assert.GreaterOrEqual(t, counts["Mate"], 2)
	assert.GreaterOrEqual(t, counts["tune"], 4)
}
