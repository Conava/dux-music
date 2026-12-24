package library

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/testenv"
)

// A change of where a library's writes go cancels the one under way, waits for
// it and refuses the next.
func TestWritesEndWithTheirLibrary(t *testing.T) {
	off := false
	for name, change := range map[string]func(context.Context, *Manager) error{
		"another account": func(ctx context.Context, m *Manager) error {
			_, err := m.Update(ctx, "srv", "", map[string]any{"username": "kim"}, map[string]string{"password": "p"})
			return err
		},
		"favorites switched": func(ctx context.Context, m *Manager) error {
			_, err := m.SetOptions(ctx, "srv", Options{SyncFavorites: &off})
			return err
		},
		"turned off": func(ctx context.Context, m *Manager) error { return m.SetEnabled(ctx, "srv", false) },
		"removed":    func(ctx context.Context, m *Manager) error { return m.Remove(ctx, "srv") },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			m, _ := catalogManager(t, newCatalogServer(1))
			w := m.Writes("srv")
			started, release := make(chan struct{}), make(chan struct{})
			cancelled := make(chan struct{})
			go func() {
				_ = w.Do(func(ctx context.Context) error {
					close(started)
					<-ctx.Done()
					close(cancelled)
					<-release
					return nil
				})
			}()
			<-started
			changed := make(chan error, 1)
			go func() { changed <- change(ctx, m) }()
			select {
			case <-cancelled:
			case <-time.After(testenv.Wait):
				t.Fatal("the write under way wasn't cancelled")
			}
			select {
			case <-changed:
				t.Fatal("the change didn't wait for the write")
			case <-time.After(50 * time.Millisecond):
			}
			close(release)
			require.NoError(t, <-changed)
			assert.ErrorIs(t, w.Do(func(context.Context) error { t.Error("a write after the change"); return nil }), ErrLibraryChanged)
		})
	}
}

// What leaves the account alone leaves the writes going.
func TestWritesGoOnThroughARename(t *testing.T) {
	ctx := context.Background()
	m, _ := catalogManager(t, newCatalogServer(1))
	w := m.Writes("srv")
	on := true
	_, err := m.Update(ctx, "srv", "Renamed", nil, nil)
	require.NoError(t, err)
	_, err = m.SetOptions(ctx, "srv", Options{SyncFavorites: &on})
	require.NoError(t, err)
	require.NoError(t, w.Do(func(ctx context.Context) error { return ctx.Err() }))
}
