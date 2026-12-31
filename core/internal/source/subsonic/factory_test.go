package subsonic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

type secrets map[string]string

func (m secrets) Get(lib, key string) (string, error) {
	if v, ok := m[lib+"/"+key]; ok {
		return v, nil
	}
	return "", source.ErrNoSecret
}
func (m secrets) Set(lib, key, value string) error { m[lib+"/"+key] = value; return nil }
func (m secrets) Delete(string) error              { return nil }

func TestALibraryFromItsSettings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(reply(`"x":0`)))
	}))
	t.Cleanup(srv.Close)
	env := source.Env{Secrets: secrets{"nd/password": "sesame"}, CacheDir: t.TempDir()}
	lib := func(config map[string]any) source.Library {
		return source.Library{ID: "nd", Kind: Kind, Name: "ND", Config: config}
	}
	_, err := Factory(lib(map[string]any{"url": srv.URL}), env)
	assert.ErrorContains(t, err, "needs a username")
	_, err = Factory(source.Library{ID: "other", Config: map[string]any{"url": srv.URL, "username": "demo"}}, env)
	assert.ErrorIs(t, err, source.ErrNoSecret)

	src, err := Factory(lib(map[string]any{"url": srv.URL, "username": "demo", source.ConfigSecondURL: "https://music.example.com"}), env)
	require.NoError(t, err)
	s := src.(*Source)
	assert.Equal(t, "ND", s.Library().Name)
	_, err = s.Ping(context.Background())
	require.NoError(t, err, "the server is told apart without a sign-in")
	require.NoError(t, s.Close())

	src, err = Factory(lib(map[string]any{"url": "http://music.example.com", "username": "demo"}), env)
	require.NoError(t, err)
	notices := src.(*Source).Notices()
	require.Len(t, notices, 1, "a password over plain http is pointed out")
}
