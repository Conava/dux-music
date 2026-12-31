package main

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/netproxy"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

type slowSecrets struct {
	fakeProxySecrets
	asked, answer chan struct{}
}

func (s slowSecrets) Get(id, key string) (string, error) {
	s.asked <- struct{}{}
	<-s.answer
	return s.fakeProxySecrets.Get(id, key)
}

func TestSettingsDoNotWaitForTheKeyring(t *testing.T) {
	s := slowSecrets{fakeProxySecrets{"http://ann@first:1": "pw"}, make(chan struct{}), make(chan struct{})}
	p := &proxySetup{proxy: netproxy.New(), secrets: s}
	done := make(chan struct{})
	go func() {
		p.apply(settings.Settings{ProxyURL: "http://ann@first:1"})
		close(done)
	}()
	<-s.asked
	got := make(chan bool)
	go func() { got <- p.hasPassword() }()
	select {
	case has := <-got:
		assert.False(t, has)
	case <-time.After(testenv.Wait):
		t.Error("blocked behind the keyring")
	}
	// a setting changed meanwhile stays
	p.apply(settings.Settings{ProxyURL: "http://other:1"})
	close(s.answer)
	<-done
	assert.Equal(t, "http://other:1", p.cfg.URL)
	assert.False(t, p.hasPassword())
}
