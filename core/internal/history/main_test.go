package history

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// Add records a play that counted, of which nothing else is known.
func (s *Store) Add(ctx context.Context, t source.Track, at time.Time) error {
	seq := testListens.Add(1)
	return record(ctx, s, player.Listen{Seq: seq, Track: t, Start: at.Unix(), Counted: true, End: player.EndPlayed})
}

var testListens atomic.Uint64

// openStore is a new, empty history, closed after the test.
func openStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	testenv.Template(t, "history", path, func(path string) (*library.DB, error) { return library.OpenDB(ctx, path, migrations) })
	s, err := Open(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

func record(ctx context.Context, s *Store, l player.Listen) error {
	_, err := s.Record(ctx, l)
	return err
}
