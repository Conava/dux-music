package library

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// A library at a new address is taken for the same server unless the songs
// found there under the kept ids are other ones.
func TestANewAddressIsComparedBeforeItIsTrusted(t *testing.T) {
	type rig struct {
		m       *Manager
		store   *Store
		server  *catalogServer
		off     *clearRecorder
		dropped *int
		// plays counts the drops of the plays held for the old server.
		plays *int
	}
	// Five songs are sampled. t0 is the account's heart, t1 and t2 are the
	// app's own.
	setUp := func(t *testing.T) rig {
		m, store, server, _ := syncedFavorites(t)
		server.named = true
		server.set(func() { server.tracks = newCatalogServer(5).tracks })
		_, err := m.Scan(t.Context(), "srv", nil)
		require.NoError(t, err)
		syncOff(t, m, "srv")
		for _, id := range []string{"t1", "t2"} {
			require.NoError(t, store.SetMark(t.Context(), "srv", source.ItemTrack, id, boolPtr(true), nil))
		}
		_, err = store.db.ExecContext(t.Context(), `INSERT INTO marks (library_id, kind, id, favorite, changed_at) VALUES ('srv', 'track', 't0', 1, 0)
			ON CONFLICT (library_id, kind, id) DO UPDATE SET favorite = 1, changed_at = 0`)
		require.NoError(t, err)
		r := rig{m, store, server, &clearRecorder{}, new(int), new(int)}
		m.SetOffline(r.off)
		m.StartCatalogs(t.Context(), CatalogHooks{DropPlays: func(string) { *r.plays++ }, DropPending: func(string) {
			*r.dropped++
			lib, err := store.Library(t.Context(), "srv")
			require.NoError(t, err)
			if lib.Config["username"] == "dani" {
				assert.Contains(t, lib.Config, source.ConfigUncompared, "dropped before the server counts as compared")
			}
		}})
		return r
	}
	move := func(t *testing.T, r rig) {
		_, err := r.m.Update(t.Context(), "srv", "", map[string]any{"url": "http://elsewhere:4533"}, map[string]string{"password": "pw"})
		require.NoError(t, err)
	}
	decided := func(t *testing.T, r rig) {
		require.Eventually(t, func() bool {
			_, _ = r.m.Scan(t.Context(), "srv", nil)
			return !r.m.Uncompared("srv")
		}, 5*time.Second, 10*time.Millisecond)
	}
	hearts := func(t *testing.T, r rig) (ids []string) {
		for _, id := range []string{"t0", "t1", "t2"} {
			var n int
			require.NoError(t, r.store.db.QueryRowContext(t.Context(), "SELECT count(*) FROM marks WHERE library_id = 'srv' AND id = ? AND favorite = 1", id).Scan(&n))
			if n > 0 {
				ids = append(ids, id)
			}
		}
		return ids
	}
	notices := func(t *testing.T, r rig) (codes []string) {
		infos, err := r.m.List(t.Context())
		require.NoError(t, err)
		for _, n := range infos[0].NoticeCodes {
			codes = append(codes, n.Code)
		}
		return codes
	}
	// The songs under these ids are other ones.
	others := func(s *catalogServer, ids ...string) {
		for i := range s.tracks {
			if slices.Contains(ids, s.tracks[i].ID) {
				s.tracks[i].Title, s.tracks[i].Artist = "Somebody else's", "Somebody"
			}
		}
	}
	unknown := func(s *catalogServer, err error, ids ...string) {
		s.trackErrs = map[string]error{}
		for _, id := range ids {
			s.trackErrs[id] = err
		}
	}
	// What a reachable server has failed the lookups for adds up to a day.
	spent := func(t *testing.T, r rig, d time.Duration) {
		// Not while a comparison is writing its own count.
		r.m.compareMu.Lock()
		defer r.m.compareMu.Unlock()
		require.NoError(t, r.m.SetConfig(t.Context(), "srv", source.ConfigUncompared, d.Seconds()))
	}

	t.Run("another server", func(t *testing.T) {
		r := setUp(t)
		r.server.set(func() { others(r.server, "t0", "t1", "t3") })
		move(t, r)
		decided(t, r)

		assert.Equal(t, []string{"t2"}, hearts(t, r), "the app's heart on the same song stays")
		assert.Equal(t, []string{"srv"}, r.off.cleared)
		assert.Equal(t, 1, *r.dropped)
		assert.Equal(t, 1, *r.plays)
		assert.Contains(t, notices(t, r), source.NoticeServerReplaced)
	})

	for name, tt := range map[string]struct {
		server  func(s *catalogServer)
		decided bool
	}{
		"songs retagged": {func(s *catalogServer) {
			for i := range s.tracks {
				s.tracks[i].Title += " (Remastered)"
			}
		}, true},
		"no song found": {func(s *catalogServer) { s.trackErr = source.ErrNotFound }, true},
		"one other song among unknown ones": {func(s *catalogServer) {
			others(s, "t0")
			unknown(s, source.ErrNotFound, "t1", "t2", "t3", "t4")
		}, true},
		"other songs, but not most of the sample": {func(s *catalogServer) {
			others(s, "t0", "t1")
			unknown(s, source.ErrNotFound, "t2", "t3", "t4")
		}, true},
		"some lookups fail and nothing is proven": {func(s *catalogServer) {
			unknown(s, errors.New("HTTP 503"), "t1", "t2", "t3", "t4")
		}, false},
		"one lookup keeps failing, the rest fit": {func(s *catalogServer) {
			unknown(s, errors.New("HTTP 500"), "t2")
		}, true},
		"most of the sample fits, the rest fail": {func(s *catalogServer) {
			unknown(s, errors.New("HTTP 500"), "t1", "t4")
		}, true},
		"not most of the sample fits and a lookup fails": {func(s *catalogServer) {
			unknown(s, source.ErrNotFound, "t2", "t3")
			s.trackErrs["t4"] = errors.New("HTTP 500")
		}, false},
		"lookups that fail":   {func(s *catalogServer) { s.trackErr = errors.New("HTTP 503") }, false},
		"server out of reach": {func(s *catalogServer) { s.pingErr = source.ErrNoConnection }, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := setUp(t)
			r.server.set(func() { tt.server(r.server) })
			move(t, r)
			if tt.decided {
				decided(t, r)
			} else {
				_, err := r.m.Scan(t.Context(), "srv", nil)
				require.Error(t, err)
				require.True(t, r.m.Uncompared("srv"))
				assert.Contains(t, notices(t, r), source.NoticeAddressUnchecked)
			}

			assert.Equal(t, []string{"t0", "t1", "t2"}, hearts(t, r))
			assert.Empty(t, r.off.cleared)
			assert.Zero(t, *r.dropped)
			assert.Zero(t, *r.plays)
			assert.NotContains(t, notices(t, r), source.NoticeServerReplaced)
		})
	}

	t.Run("after a day of failing lookups it is the same server", func(t *testing.T) {
		r := setUp(t)
		r.server.set(func() { r.server.trackErr = errors.New("HTTP 503") })
		move(t, r)
		spent(t, r, compareGiveUp)

		decided(t, r)

		assert.Equal(t, []string{"t0", "t1", "t2"}, hearts(t, r))
		assert.Zero(t, *r.dropped)
	})
	for name, outage := range map[string]bool{"the day passes while it answers": false, "an outage doesn't count": true} {
		t.Run(name, func(t *testing.T) {
			r := setUp(t)
			r.server.set(func() { r.server.trackErr = errors.New("HTTP 503") })
			move(t, r)
			spent(t, r, compareGiveUp-time.Minute)
			scan := func() { _, _ = r.m.Scan(t.Context(), "srv", nil) }
			scan()
			r.m.compareMu.Lock()
			r.m.reached["srv"] = time.Now().Add(-time.Hour)
			r.m.compareMu.Unlock()
			if outage {
				r.server.set(func() { r.server.pingErr = source.ErrNoConnection })
				scan()
				r.server.set(func() { r.server.pingErr = nil })
			}

			scan()

			assert.Equal(t, outage, r.m.Uncompared("srv"))
		})
	}
	t.Run("an unreachable server isn't given up on", func(t *testing.T) {
		r := setUp(t)
		r.server.set(func() { r.server.pingErr = source.ErrNoConnection })
		move(t, r)
		spent(t, r, compareGiveUp)

		_, err := r.m.Scan(t.Context(), "srv", nil)

		require.Error(t, err)
		assert.True(t, r.m.Uncompared("srv"))
	})
	t.Run("saving the address doesn't wait for the server", func(t *testing.T) {
		r := setUp(t)
		hold := make(chan struct{})
		r.server.set(func() { r.server.trackHold = hold })
		defer close(hold)
		saved := make(chan struct{})

		go func() { move(t, r); close(saved) }()

		select {
		case <-saved:
		case <-time.After(5 * time.Second):
			t.Fatal("Update waited for the comparison")
		}
		assert.True(t, r.m.Uncompared("srv"))
	})
	t.Run("another account on another server keeps no heart", func(t *testing.T) {
		r := setUp(t)

		_, err := r.m.Update(t.Context(), "srv", "", map[string]any{"url": "http://elsewhere:4533", "username": "robin"},
			map[string]string{"password": "pw"})
		require.NoError(t, err)

		assert.Empty(t, hearts(t, r))
	})
}

type queueKeeper struct{ *catalogServer }

func (queueKeeper) SavedQueue(context.Context) (source.SavedQueue, error) {
	return source.SavedQueue{}, nil
}

func (queueKeeper) SaveQueue(context.Context, []string, int, time.Duration) error { return nil }

// A server not compared yet neither gives nor takes a play queue.
func TestThePlayQueueWaitsForTheComparison(t *testing.T) {
	server := newCatalogServer(2)
	m, _ := catalogManagerOf(t, server, queueKeeper{server})
	_, err := m.Scan(t.Context(), "srv", nil)
	require.NoError(t, err)
	require.Len(t, m.QueueStores(), 1)
	server.set(func() { server.trackErr = errors.New("HTTP 503") })

	_, err = m.Update(t.Context(), "srv", "", map[string]any{"url": "http://b"}, map[string]string{"password": "pw"})
	require.NoError(t, err)

	assert.Empty(t, m.QueueStores())
}
