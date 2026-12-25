package main

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/netproxy"
	"github.com/Conava/dux-music/core/internal/settings"
)

type fakeProxySecrets map[string]string

func (f fakeProxySecrets) Get(_, key string) (string, error) {
	if v, ok := f[key]; ok {
		return v, nil
	}
	return "", errors.New("no secret")
}
func (f fakeProxySecrets) Set(_, key, value string) error { f[key] = value; return nil }
func (f fakeProxySecrets) DeleteKey(_, key string) error  { delete(f, key); return nil }

func TestProxyPasswordStaysWithItsAddress(t *testing.T) {
	secrets := fakeProxySecrets{}
	p := &proxySetup{proxy: netproxy.New(), secrets: secrets}
	through := func() string {
		req, err := http.NewRequest(http.MethodGet, "https://example.com", nil)
		require.NoError(t, err)
		u, err := p.proxy.Proxy(req)
		require.NoError(t, err)
		return u.String()
	}
	set := func(address string) { p.apply(settings.Settings{ProxyURL: address}) }

	set("http://first:1")
	require.Error(t, p.setPassword("pw"), "no user to go with it")
	set("http://ann@first:1")
	require.NoError(t, p.setPassword("pw"))
	assert.Equal(t, "http://ann:pw@first:1", through())
	assert.True(t, p.hasPassword())

	set("http://ann@other:1")
	assert.Equal(t, "http://ann@other:1", through(), "another proxy never gets it")
	assert.False(t, p.hasPassword())

	set("http://ann@first:1")
	assert.Equal(t, "http://ann:pw@first:1", through())
	require.NoError(t, p.setPassword(""))
	assert.Equal(t, "http://ann@first:1", through())
	assert.Empty(t, secrets)
}
