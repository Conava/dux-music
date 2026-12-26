package pendingmarks

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func change(favorite, dislike *bool) Change {
	return Change{Library: "s", Kind: "track", ID: "1", Favorite: favorite, Dislike: dislike}
}

func flushed(t *testing.T, q *Queue, fail error) []Change {
	t.Helper()
	var sent []Change
	q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"s": true} }, func(_ context.Context, c Change) error {
		c.seq, c.Tries = 0, 0
		sent = append(sent, c)
		return fail
	})
	return sent
}

// A heart and a dislike of one song exclude each other, and a dislike that
// never left can be taken back without telling anyone.
func TestDislikes(t *testing.T) {
	tests := map[string]struct {
		changes []Change
		cancel  bool
		// cancelled is what CancelDislike answers.
		cancelled bool
		sent      []Change
	}{
		"sent once back":               {changes: []Change{change(nil, fav(true))}, sent: []Change{change(nil, fav(true))}},
		"a heart replaces the dislike": {changes: []Change{change(nil, fav(true)), change(fav(true), nil)}, sent: []Change{change(fav(true), nil)}},
		"a dislike replaces the heart": {changes: []Change{change(fav(true), nil), change(nil, fav(true))}, sent: []Change{change(fav(false), fav(true))}},
		"a removed heart stays removed": {changes: []Change{change(fav(false), nil), change(nil, fav(true))}, cancel: true, cancelled: true,
			sent: []Change{change(fav(false), nil)}},
		"nothing waiting":        {cancel: true},
		"taking back is sent on": {changes: []Change{change(nil, fav(false))}, cancel: true, sent: []Change{change(nil, fav(false))}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			q := Open(path)
			for _, c := range tc.changes {
				require.NoError(t, q.Add(c))
			}
			if tc.cancel {
				assert.Equal(t, tc.cancelled, q.CancelDislike("s", "1"))
			}
			assert.Equal(t, tc.sent, flushed(t, Open(path), nil), "also after a restart, when nothing was cancelled in memory only")
		})
	}
}

func TestADislikeBeingSentCantBeCancelled(t *testing.T) {
	q := Open(filepath.Join(t.TempDir(), FileName))
	require.NoError(t, q.Add(change(nil, fav(true))))
	q.Flush(context.Background(), func() map[string]bool { return map[string]bool{"s": true} }, func(context.Context, Change) error {
		assert.False(t, q.CancelDislike("s", "1"))
		require.NoError(t, q.Add(change(nil, fav(false))))
		return nil
	})
	assert.Equal(t, []Change{change(nil, fav(false))}, flushed(t, q, nil), "the later choice goes out next")
}

func TestAGivenUpChangeIsToldOnce(t *testing.T) {
	q := Open(filepath.Join(t.TempDir(), FileName))
	var given []Change
	q.GaveUp = func(c Change) {
		c.seq, c.Tries = 0, 0
		given = append(given, c)
	}
	require.NoError(t, q.Add(change(nil, fav(true))))
	for range maxTries + 1 {
		flushed(t, q, errors.New("refused"))
	}
	assert.Equal(t, []Change{change(nil, fav(true))}, given)
	assert.Zero(t, q.Len())
}
