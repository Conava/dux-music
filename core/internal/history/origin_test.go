package history

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func lines(t *testing.T, s *Store, query string) []string {
	t.Helper()
	res, err := s.db.QueryContext(context.Background(), query)
	require.NoError(t, err)
	defer res.Close()
	var out []string
	for res.Next() {
		var line string
		require.NoError(t, res.Scan(&line))
		out = append(out, line)
	}
	require.NoError(t, res.Err())
	return out
}

// sourcesOfListens is what each listen, oldest first, was played from.
const sourcesOfListens = `SELECT format('%s %s/%s shelf=%s %s', s.kind, s.library, s.ref, s.shelf, s.name)
	FROM listens l JOIN sources s ON s.id = l.source ORDER BY l.id`

func TestEachListenKeepsWhereItWasPlayedFrom(t *testing.T) {
	ctx := context.Background()
	album := func(shelf string) player.Origin {
		return player.Origin{Kind: "album", Library: "l", ID: "A", Name: "Alpha", Shelf: shelf}
	}
	search := func(query string) player.Origin { return player.Origin{Kind: "search", Name: query} }
	for _, tc := range []struct {
		name    string
		from    []player.Origin
		want    []string
		sources int
	}{
		{name: "one album from two shelves is two sources", from: []player.Origin{album("recentlyAdded"), album("mostPlayed"), album(""), album("recentlyAdded")},
			want: []string{
				"album l/A shelf=recentlyAdded Alpha", "album l/A shelf=mostPlayed Alpha",
				"album l/A shelf= Alpha", "album l/A shelf=recentlyAdded Alpha",
			}, sources: 3},
		{name: "a new name of one album is the same source", from: []player.Origin{album(""), {Kind: "album", Library: "l", ID: "A", Name: "Omega"}},
			want: []string{"album l/A shelf= Omega", "album l/A shelf= Omega"}, sources: 1},
		{name: "two searches keep their words", from: []player.Origin{search("first"), search("second"), search("first")},
			want: []string{"search / shelf= first", "search / shelf= second", "search / shelf= first"}, sources: 2},
		{name: "two picks without a list keep their names", from: []player.Origin{{Kind: "adhoc", Name: "Downloads"}, {Kind: "adhoc", Name: "Music"}},
			want: []string{"adhoc / shelf= Downloads", "adhoc / shelf= Music"}, sources: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := recordStore(t)
			for i, o := range tc.from {
				l := ended(uint64(i+1), trackA, testNow+int64(i), 150, player.EndNext)
				l.Origin = o
				require.NoError(t, record(ctx, s, l))
			}
			assert.Equal(t, tc.want, lines(t, s, sourcesOfListens))
			assert.Equal(t, tc.sources, tables(t, s)["sources"])
		})
	}
}

// autoplayRows is why each listen autoplay chose was chosen.
const autoplayRows = `SELECT format('%s mode=%d signal=%s seed=%s%s', t.track_id, a.mode, ifnull(a.signal, '-'), ifnull(seed.library || '/' || seed.track_id, '-'), iif(a.policy = 0, '', format(' policy=%d', a.policy)))
	FROM autoplay a JOIN listens l ON l.id = a.listen JOIN tracks t ON t.id = l.track
	LEFT JOIN tracks seed ON seed.id = a.seed ORDER BY a.listen`

func autoListen(seq uint64, start int64, why *player.Why) player.Listen {
	l := ended(seq, trackB, start, 60, player.EndNext)
	l.Auto, l.Why = why != nil, why
	return l
}

func TestAutoplayKeepsWhyItChoseATrack(t *testing.T) {
	ctx := context.Background()
	similar := func(signal, seed string) *player.Why {
		return &player.Why{Mode: player.ContinueSimilar, Signal: signal, Seed: source.Ref{Library: "l", ID: seed}}
	}
	for _, tc := range []struct {
		name string
		tell []player.Listen
		want []string
	}{
		{name: "a picked track has no row", tell: []player.Listen{autoListen(1, testNow, nil)}},
		{name: "a random pick has its mode only", tell: []player.Listen{autoListen(1, testNow, &player.Why{Mode: player.ContinueRandom})},
			want: []string{"b mode=2 signal=- seed=-"}},
		{name: "a similar pick names seed and signal", tell: []player.Listen{
			ended(1, trackA, testNow, 200, player.EndPlayed), autoListen(2, testNow+1, similar("playlist", "a")),
		}, want: []string{"b mode=1 signal=4 seed=l/a"}},
		{name: "a seed that was never listened to", tell: []player.Listen{autoListen(1, testNow, similar("server", "never"))},
			want: []string{"b mode=1 signal=5 seed=l/never"}},
		{name: "a row once for a listen told twice", tell: func() []player.Listen {
			counted := autoListen(1, testNow, similar("artist", "a"))
			counted.End = ""
			done := counted
			done.End = player.EndPlayed
			return []player.Listen{counted, done}
		}(), want: []string{"b mode=1 signal=1 seed=l/a"}},
		{name: "a ranking's policy is kept", tell: []player.Listen{autoListen(1, testNow, &player.Why{Mode: player.ContinueRandom, Policy: 2})},
			want: []string{"b mode=2 signal=- seed=- policy=2"}},
		{name: "words it doesn't know are left out", tell: []player.Listen{autoListen(1, testNow, &player.Why{Mode: "guess", Signal: "stars"})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := recordStore(t)
			for _, l := range tc.tell {
				require.NoError(t, record(ctx, s, l))
			}
			assert.Equal(t, tc.want, lines(t, s, autoplayRows))
		})
	}
}

// A seed that had no track row yet gets the track's snapshot with its first
// import or listen.
func TestASeedsRowTakesTheTrackThatArrivesLater(t *testing.T) {
	ctx := context.Background()
	seedOnly := &player.Why{Mode: player.ContinueSimilar, Signal: "artist", Seed: source.Ref{Library: "l", ID: "a"}}
	for name, arrive := range map[string]func(s *Store) error{
		"listen": func(s *Store) error { return record(ctx, s, ended(2, trackA, testNow+10, 200, player.EndPlayed)) },
		"import": func(s *Store) error {
			_, err := s.Import(ctx, []Imported{{Track: trackA, StartedAt: testNow - 100, Heard: 200}}, nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := recordStore(t)
			require.NoError(t, record(ctx, s, autoListen(1, testNow, seedOnly)))
			require.NoError(t, arrive(s))
			list, err := s.List(ctx, 10, 0)
			require.NoError(t, err)
			var titles []string
			for _, p := range list {
				titles = append(titles, p.Track.Title)
			}
			assert.Contains(t, titles, "a")
			assert.Equal(t, []string{"b mode=1 signal=1 seed=l/a"}, lines(t, s, autoplayRows))
		})
	}
}

const playlistRows = `SELECT format('%s %s/%s %s=%d at=%d', kind, library, id, what, value, at) FROM reactions ORDER BY rowid`

func TestPlaylistEditsByHandAreReactions(t *testing.T) {
	ctx := context.Background()
	yes := true
	refs := func(ids ...string) []source.Ref {
		out := make([]source.Ref, len(ids))
		for i, id := range ids {
			out[i] = source.Ref{Library: "l", ID: id}
		}
		return out
	}
	row := func(id string, value int) string {
		return fmt.Sprintf("track l/%s playlist=%d at=%d", id, value, testNow)
	}
	t.Run("added and removed, also when it repeats", func(t *testing.T) {
		s := recordStore(t)
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Added: true, Tracks: refs("a", "b")}))
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Added: true, Tracks: refs("a")}))
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Tracks: refs("a", "")}))
		require.NoError(t, s.React(ctx, ipc.Reaction{Library: "l", Kind: "track", ID: "a", Favorite: &yes}))
		assert.Equal(t, []string{row("a", 1), row("b", 1), row("a", 1), row("a", 0), fmt.Sprintf("track l/a favorite=1 at=%d", testNow)},
			lines(t, s, playlistRows))
	})
	t.Run("an undone removal takes itself back", func(t *testing.T) {
		s := recordStore(t)
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Added: true, Tracks: refs("a", "b")}))
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Tracks: refs("a")}))
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Added: true, Undo: true, Tracks: refs("a")}))
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Added: true, Undo: true, Tracks: refs("b")}))
		assert.Equal(t, []string{row("a", 1), row("b", 1)}, lines(t, s, playlistRows))
	})
	t.Run("at most 500 of one action", func(t *testing.T) {
		s := recordStore(t)
		many := make([]source.Ref, 501)
		for i := range many {
			many[i] = source.Ref{Library: "l", ID: fmt.Sprint(i)}
		}
		require.NoError(t, s.PlaylistEdited(ctx, ipc.PlaylistChange{Added: true, Tracks: many}))
		assert.Equal(t, 500, tables(t, s)["reactions"])
	})
	t.Run("not after the history was deleted", func(t *testing.T) {
		s := recordStore(t)
		c := ipc.PlaylistChange{Added: true, Tracks: refs("a"), Told: time.Now()}
		require.NoError(t, s.Clear(ctx))
		require.NoError(t, s.PlaylistEdited(ctx, c))
		assert.Zero(t, tables(t, s)["reactions"])
	})
}

func TestClearAndPruneCoverAutoplay(t *testing.T) {
	ctx := context.Background()
	old, recent := testNow-400*24*3600, testNow-100
	why := func(seed string) *player.Why {
		return &player.Why{Mode: player.ContinueSimilar, Signal: "genre", Seed: source.Ref{Library: "l", ID: seed}}
	}
	fill := func(s *Store) {
		require.NoError(t, record(ctx, s, autoListen(1, old, why("gone"))))
		require.NoError(t, record(ctx, s, autoListen(2, recent, why("kept"))))
	}
	t.Run("clear", func(t *testing.T) {
		s := recordStore(t)
		fill(s)
		require.NoError(t, s.Clear(ctx))
		assert.Empty(t, lines(t, s, "SELECT listen FROM autoplay"))
		assert.Zero(t, tables(t, s)["tracks"])
	})
	t.Run("prune", func(t *testing.T) {
		s := recordStore(t)
		fill(s)
		require.NoError(t, s.Prune(ctx, 12))
		assert.Equal(t, []string{"b mode=1 signal=3 seed=l/kept"}, lines(t, s, autoplayRows))
		assert.Equal(t, []string{"b", "kept"}, lines(t, s, "SELECT track_id FROM tracks ORDER BY track_id"))
	})
}
