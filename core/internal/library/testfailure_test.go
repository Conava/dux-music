package library

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/keyring"
	"github.com/Conava/dux-music/core/internal/source"
)

// A failure is told to the UI as a code.
func TestFailuresHaveCodes(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"testing a connection", func(t *testing.T) {
			_, badAddr := source.ServerURL("ftp://x")
			_, creds := source.ServerURL("http://u:p@x")
			tests := []struct {
				err  error
				code string
			}{
				{fmt.Errorf("ping: %w", source.ErrSignInRefused), CodeSignInRefused},
				{fmt.Errorf("%w (%w)", errors.New("server error 41"), source.ErrPasswordNeedsHTTPS), CodePasswordNeedsHTTPS},
				{badAddr, CodeBadAddress},
				{creds, CodeCredentialsInAddress},
				{&url.Error{Op: "Get", URL: "x", Err: source.ErrRedirected}, CodeRedirected},
				{&url.Error{Op: "Get", URL: "x", Err: &tls.CertificateVerificationError{Err: errors.New("unknown authority")}}, CodeCertificateInvalid},
				{&url.Error{Op: "Get", URL: "x", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}, CodeServerUnreachable},
				{&url.Error{Op: "Get", URL: "x", Err: &net.DNSError{Err: "no such host", Name: "x"}}, CodeServerUnreachable},
				{errors.New("ping: not an (Open)Subsonic response"), CodeTestFailed},
				{fmt.Errorf("account: %w", source.ErrRateLimited), CodeRateLimited},
				{fmt.Errorf("couldn't reach it: %w", source.ErrNoConnection), CodeServerUnreachable},
			}
			for _, tt := range tests {
				t.Run(tt.code, func(t *testing.T) {
					r := testFailure(tt.err)
					assert.Equal(t, tt.code, r.Code, tt.err.Error())
					assert.NotEmpty(t, r.Message)
				})
			}
		}},
		// A library that fails to build shows a fixed reason, never the raw error.
		{"building a source", func(t *testing.T) {
			tests := []struct {
				err  error
				code string
			}{
				{fmt.Errorf("password for x: keyring: %w", keyring.ErrLocked), CodeKeyringLocked},
				{fmt.Errorf("password for x: %w", keyring.ErrUnavailable), CodeNoKeyring},
				{errors.New("dial tcp 10.0.0.1:443: secret detail"), CodeOpenFailed},
			}
			for _, tt := range tests {
				r := buildReason(tt.err)
				assert.Equal(t, tt.code, r.Code)
				assert.NotContains(t, r.Message, "secret detail")
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}
