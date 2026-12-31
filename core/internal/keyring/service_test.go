package keyring

import (
	"os"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoginsInASecretService(t *testing.T) {
	s := testenv.NewSteps(t)
	addr := testenv.PrivateBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	fake := testenv.FakeSecrets(t, addr)
	store := Open()

	s.Step("a password is stored, read and replaced")
	require.NoError(s, store.Available())
	require.NoError(s, store.Check())
	require.NoError(s, store.Set("lib", "password", "first"))
	require.NoError(s, store.Set("lib", "password", "second"))
	require.NoError(s, store.Set("lib", "token", "tok"))
	got, err := store.Get("lib", "password")
	require.NoError(s, err)
	assert.Equal(s, "second", got)
	assert.Equal(s, []string{"second", "tok"}, fake.Values())

	s.Step("one secret is removed, then the library's others")
	require.NoError(s, store.DeleteKey("lib", "password"))
	assert.Equal(s, []string{"tok"}, fake.Values())
	require.NoError(s, store.Set("other", "password", "kept"))
	require.NoError(s, store.Delete("lib"))
	assert.Equal(s, []string{"kept"}, fake.Values())

	s.Step("a missing one is named")
	_, err = store.Get("lib", "password")
	assert.ErrorContains(s, err, "no password stored")

	s.Step("without a bus nothing is stored and removing is no failure")
	require.NoError(s, os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent"))
	gone := Open()
	assert.ErrorIs(s, gone.Set("lib", "password", "pw"), ErrUnavailable)
	assert.ErrorIs(s, gone.Check(), ErrUnavailable)
	assert.NoError(s, gone.Delete("lib"))
	assert.NoError(s, gone.DeleteKey("lib", "password"))
}
