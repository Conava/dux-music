package reach

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"software.sslmate.com/src/go-pkcs12"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	maxCertFile = 1 << 20
	maxValue    = 4096
	// MaxHeaders bounds the extra headers of one library.
	MaxHeaders = 8
)

// Headers the client sets itself; one of these would break its requests.
var ownHeaders = []string{"Host", "Content-Length", "Transfer-Encoding", "Connection", "Upgrade", "Trailer", "Te", "Range", "Accept-Encoding"}

// token is an RFC 9110 header name.
func token(s string) bool {
	return s != "" && len(s) <= 128 && !strings.ContainsFunc(s, func(r rune) bool {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		return !letter && (r < '0' || r > '9') && !strings.ContainsRune("!#$%&'*+-.^_`|~", r)
	})
}

// CheckHeader says whether an extra request header can be sent.
func CheckHeader(name, value string) error {
	switch {
	case !token(name) || slices.Contains(ownHeaders, textproto.CanonicalMIMEHeaderKey(name)):
		return errors.New("not a header that can be added")
	case strings.TrimSpace(value) == "" || len(value) > maxValue || strings.ContainsFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }):
		return errors.New("not a header value")
	}
	return nil
}

// ErrOwnHeader is an extra header the source sets itself, which would replace
// it on every request.
var ErrOwnHeader = errors.New("the server's sign-in uses this header")

// ClientCertificate reads a PKCS #12 file. Its errors never hold the password.
func ClientCertificate(path, password string) (*tls.Certificate, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", source.ErrClientCertificate, err)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: not a file", source.ErrClientCertificate)
	}
	data, err := source.ReadCapped(io.Reader(f), maxCertFile)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", source.ErrClientCertificate, err)
	}
	key, leaf, chain, err := pkcs12.DecodeChain(data, password)
	if err != nil {
		return nil, fmt.Errorf("%w: wrong password, or not a PKCS #12 file", source.ErrClientCertificate)
	}
	cert := &tls.Certificate{PrivateKey: key, Leaf: leaf, Certificate: [][]byte{leaf.Raw}}
	for _, c := range chain {
		cert.Certificate = append(cert.Certificate, c.Raw)
	}
	return cert, nil
}

// Config reads a server library's connection from its config and secrets.
func Config(lib source.Library, secrets source.Secrets) (Options, error) {
	var o Options
	o.Primary, _ = lib.Config["url"].(string)
	o.Second, _ = lib.Config[source.ConfigSecondURL].(string)
	if trust, ok := lib.Config[source.ConfigTrust].(map[string]any); ok {
		o.Trust = map[string]string{}
		for host, v := range trust {
			if s, ok := v.(string); ok && Fingerprint(s) != "" {
				o.Trust[host] = Fingerprint(s)
			}
		}
	}
	for _, name := range source.ConfigStrings(lib.Config, source.ConfigHeaders) {
		value, err := secrets.Get(lib.ID, source.SecretHeader(name))
		if err != nil {
			return o, fmt.Errorf("header %s: %w", source.Clean(name), err)
		}
		if CheckHeader(name, value) != nil {
			return o, fmt.Errorf("header %s can't be sent", source.Clean(name))
		}
		if o.Headers == nil {
			o.Headers = http.Header{}
		}
		o.Headers.Set(name, value)
	}
	if path, _ := lib.Config[source.ConfigClientCert].(string); path != "" {
		password, err := secrets.Get(lib.ID, source.SecretClientCert)
		if err != nil && !errors.Is(err, source.ErrNoSecret) {
			return o, fmt.Errorf("password of the client certificate: %w", err)
		}
		if o.Cert, err = ClientCertificate(path, password); err != nil {
			return o, err
		}
	}
	return o, nil
}

// Server builds the connection of a server library; it does no network I/O.
func Server(lib source.Library, env source.Env, identify Identify) (*Conn, error) {
	o, err := Config(lib, env.Secrets)
	if err != nil {
		return nil, err
	}
	dir := env.StateDir
	if dir == "" {
		dir = env.CacheDir
	}
	o.Identify, o.StatePath, o.Key = identify, StateFile(dir, lib.ID), lib.ID
	return New(o)
}

// StateFile remembers who a library's server is.
func StateFile(dir, library string) string {
	return filepath.Join(dir, "servers", library+".reach.json")
}
