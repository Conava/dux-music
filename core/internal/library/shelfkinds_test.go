package library

import (
	"context"
	"os"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestKeptShelfKindsGoWithTheAccountAndTheLibrary(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	m := gatedManager(s.T, new(atomic.Int64), new(atomic.Int32))
	m.env.StateDir = t.TempDir()
	path := source.ShelfKindsFile(m.env.StateDir, "srv")
	require.NoError(s, os.MkdirAll(m.env.StateDir+"/servers", 0o700))
	write := func() { require.NoError(s, os.WriteFile(path, []byte("{}"), 0o600)) }

	s.Step("renaming keeps them")
	_, err := m.Update(ctx, "srv", "", map[string]any{"username": "dani"}, nil)
	require.NoError(s, err)
	write()
	_, err = m.Update(ctx, "srv", "Renamed", nil, nil)
	require.NoError(s, err)
	assert.FileExists(s, path)

	s.Step("another account clears them")
	_, err = m.Update(ctx, "srv", "", map[string]any{"username": "robin"}, nil)
	require.NoError(s, err)
	assert.NoFileExists(s, path)

	s.Step("signing out of the account clears them")
	write()
	_, err = m.Update(ctx, "srv", "", map[string]any{source.ConfigAnonymous: true}, nil)
	require.NoError(s, err)
	assert.NoFileExists(s, path)

	s.Step("removing the library does too")
	write()
	require.NoError(s, m.Remove(ctx, "srv"))
	assert.NoFileExists(s, path)
}
