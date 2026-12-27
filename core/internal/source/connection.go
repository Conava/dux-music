package source

import (
	"context"
	"errors"
	"fmt"
)

// Config keys of how a server library is reached, beside "url".
const (
	// ConfigSecondURL is a second address of the same server.
	ConfigSecondURL = "secondUrl"
	// ConfigTrust maps host:port to the SHA-256 fingerprint of the one
	// certificate accepted there though it isn't publicly trusted.
	ConfigTrust = "trust"
	// ConfigClientCert is the path of a PKCS #12 client certificate.
	ConfigClientCert = "clientCert"
	// ConfigHeaders are the names of the extra request headers; their values
	// are secrets (SecretHeader).
	ConfigHeaders = "headers"
)

// SecretClientCert is the secret key of the client certificate's password.
const SecretClientCert = "clientCertPassword"

// SecretHeader is the secret key of an extra request header's value.
func SecretHeader(name string) string { return "header:" + name }

// Certificate is a server certificate that isn't publicly trusted.
type Certificate struct {
	// Address is the host:port that presented it.
	Address string `json:"address"`
	// Fingerprint is its SHA-256, lower-case hex.
	Fingerprint string `json:"fingerprint"`
	// Changed says another certificate was accepted for the address before.
	Changed bool `json:"changed"`
}

// CertificateError is a refused server certificate.
type CertificateError struct {
	Certificate
	Err error
}

func (e *CertificateError) Error() string {
	if e.Changed {
		return fmt.Sprintf("the certificate of %s changed (SHA-256 %s)", e.Address, e.Fingerprint)
	}
	return fmt.Sprintf("the certificate of %s isn't trusted (SHA-256 %s)", e.Address, e.Fingerprint)
}

func (e *CertificateError) Unwrap() error { return e.Err }

// Connected is a server source that knows how it reaches its server.
type Connected interface {
	// NetworkChanged forgets which address works and which didn't answer.
	NetworkChanged()
	// PendingCertificate is a certificate the user could accept.
	PendingCertificate() (Certificate, bool)
	// CheckAddresses asks every address at once, so a certificate to accept
	// shows before its address is needed.
	CheckAddresses(ctx context.Context)
	// ConfirmNetwork trusts a plain first address where this device is now.
	// replace also lets it say who the server is where a second address had.
	ConfirmNetwork(ctx context.Context, replace bool) error
	// OtherNetwork says the plain first address is held back on this network.
	OtherNetwork() bool
	// Relearn takes what answers at the first address for the server.
	Relearn(ctx context.Context)
	// SecondError is why the second address last failed.
	SecondError() error
}

// ErrClientCertificate is a client certificate that can't be read.
var ErrClientCertificate = errors.New("can't read the client certificate")

// ConfigStrings is a config key holding a list of strings, as stored or as set.
func ConfigStrings(config map[string]any, key string) []string {
	switch list := config[key].(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, v := range list {
			if s, ok := v.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// ConfigUncompared is set while a library's new address waits to be compared
// with what the app holds of the old one: the seconds its server was reachable
// and failed the lookups.
// ConfigOtherServer is set once that found another server, until the library
// is saved again.
const (
	ConfigUncompared  = "uncompared"
	ConfigOtherServer = "otherServer"
)
