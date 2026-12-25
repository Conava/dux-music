package ipc

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/settings"
)

func TestStartAtLoginIsOnlyKeptWhenItTookEffect(t *testing.T) {
	store, err := settings.Open(t.TempDir())
	require.NoError(t, err)
	var asked []bool
	var fail error
	deps := Deps{Settings: store, SetStartAtLogin: func(_ context.Context, on bool) error {
		asked = append(asked, on)
		return fail
	}}
	require.NoError(t, startAtLogin(context.Background(), deps, map[string]any{"lyrics": false}))
	assert.Empty(t, asked, "another setting leaves the entry alone")

	require.NoError(t, startAtLogin(context.Background(), deps, map[string]any{"startAtLogin": "true"}))
	assert.Equal(t, []bool{true}, asked)

	fail = errors.New("not allowed")
	require.Error(t, startAtLogin(context.Background(), deps, map[string]any{"startAtLogin": true}))
	require.Error(t, startAtLogin(context.Background(), deps, map[string]any{"startAtLogin": "maybe"}))
}
