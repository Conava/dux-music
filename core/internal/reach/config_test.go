package reach

import (
	"crypto/x509"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"software.sslmate.com/src/go-pkcs12"

	"github.com/Conava/dux-music/core/internal/source"
)

type secrets map[string]string

func (s secrets) Get(_, key string) (string, error) {
	if v, ok := s[key]; ok {
		return v, nil
	}
	return "", source.ErrNoSecret
}
func (s secrets) Set(_, k, v string) error { s[k] = v; return nil }
func (s secrets) Delete(string) error      { return nil }

func p12(t *testing.T, password string) string {
	t.Helper()
	pair, _ := selfSigned(t)
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	require.NoError(t, err)
	data, err := pkcs12.Modern.Encode(pair.PrivateKey, leaf, nil, password)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "me.p12")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func TestOptionsComeFromTheLibraryAndTheKeyring(t *testing.T) {
	_, print := selfSigned(t)
	lib := source.Library{ID: "l", Config: map[string]any{"url": "http://nas.local:4533/music/", "secondUrl": "https://music.example.net",
		"trust": map[string]any{"music.example.net:443": print}, "clientCert": p12(t, "pw"), "headers": []any{"X-Key"}}}
	o, err := Config(lib, secrets{"header:X-Key": "s3cret", "clientCertPassword": "pw"})
	require.NoError(t, err)
	assert.Equal(t, "http://nas.local:4533/music/", o.Primary)
	assert.Equal(t, "https://music.example.net", o.Second)
	assert.Equal(t, map[string]string{"music.example.net:443": print}, o.Trust)
	assert.Equal(t, http.Header{"X-Key": {"s3cret"}}, o.Headers)
	require.NotNil(t, o.Cert)

	_, err = Config(lib, secrets{"header:X-Key": "s3cret", "clientCertPassword": "hunter2"})
	assert.ErrorIs(t, err, source.ErrClientCertificate)
	assert.NotContains(t, err.Error(), "hunter2")
	_, err = Config(lib, secrets{"clientCertPassword": "pw"})
	assert.ErrorIs(t, err, source.ErrNoSecret)
}

func TestHeadersThatWouldBreakARequestAreRefused(t *testing.T) {
	for _, c := range []struct {
		name, value string
		ok          bool
	}{
		{"CF-Access-Client-Id", "abc.access", true},
		{"Authorization", "Basic aGk6aG8=", true},
		{"Host", "evil", false},
		{"Content-Length", "3", false},
		{"Range", "bytes=0-", false},
		{"X Key", "v", false},
		{"X-Key:", "v", false},
		{"", "v", false},
		{"X-Key", "a\r\nb", false},
		{"X-Key", "", false},
	} {
		assert.Equal(t, c.ok, CheckHeader(c.name, c.value) == nil, "%q: %q", c.name, c.value)
	}
}
