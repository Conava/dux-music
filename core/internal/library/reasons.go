package library

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"

	"github.com/duxlabs-dev/dux-music/core/internal/keyring"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Reason says why a library or track can't play: a stable Code the UI
// words, and Message, plain English for logs and the CLI. Zero when it can.
type Reason struct{ Code, Message string }

// Error makes a Reason an error that IPC replies with its code.
func (r Reason) Error() string { return r.Message }

// Detailed is a Reason about one thing the UI names, such as a folder or a
// library.
type Detailed struct {
	Reason
	Detail string
}

// As lets errors.As find the Reason in a Detailed.
func (d Detailed) As(target any) bool {
	r, ok := target.(*Reason)
	if ok {
		*r = d.Reason
	}
	return ok
}

// Codes of Reason.
const (
	CodeServerUnreachable  = "serverUnreachable"
	CodeKeyringLocked      = "keyringLocked"
	CodeNoKeyring          = "noKeyring"
	CodeOpenFailed         = "openFailed"
	CodeFolderMissing      = "folderMissing"
	CodeFoldersMissing     = "foldersMissing"
	CodeTrackFolderMissing = "trackFolderMissing"
	CodeLibraryOff         = "libraryOff"
	// CodeSignInExpired is a server that refused the stored sign-in.
	CodeSignInExpired = "signInExpired"
	// CodeRateLimited is a service that asks to wait before the next request.
	CodeRateLimited = "rateLimited"
	// CodeNeedsMPV is a track in a format the built-in player can't play.
	CodeNeedsMPV = player.CodeNeedsMPV
	// CodeNotFound is an item a library doesn't have.
	CodeNotFound = "notFound"
)

// Codes of how a server is reached. The detail of the certificate ones is
// "host:port fingerprint".
const (
	CodeCertificateUntrusted = "certificateUntrusted"
	CodeCertificateChanged   = "certificateChanged"
	CodeClientCertificate    = "clientCertificate"
	CodeOtherServer          = "otherServer"
	CodeUnknownServer        = "unknownServer"
	CodeBadHeader            = "badHeader"
	CodeSecondNeedsHTTPS     = "secondNeedsHttps"
	CodeHeaderNeedsHTTPS     = "headerNeedsHttps"
	// CodeAddressRefused is a 401 or 403 before anything was signed in.
	CodeAddressRefused          = "addressRefused"
	CodeClientCertificateNeeded = "clientCertificateNeeded"
)

// failure is testFailure that also names a certificate to accept.
func failure(err error) error {
	var cert *source.CertificateError
	if errors.As(err, &cert) {
		return Detailed{certificateReason(cert.Certificate), cert.Address + " " + cert.Fingerprint}
	}
	return testFailure(err)
}

// connectionReason is a failure the user can do something about in the
// connection settings.
func connectionReason(err error) (Reason, bool) {
	var cert *source.CertificateError
	switch {
	case errors.As(err, &cert):
		return certificateReason(cert.Certificate), true
	case errors.Is(err, reach.ErrOtherServer), errors.Is(err, reach.ErrUnknownServer):
		return testFailure(err), true
	}
	return Reason{}, false
}

func certificateReason(c source.Certificate) Reason {
	if c.Changed {
		return Reason{CodeCertificateChanged, "The server's certificate changed"}
	}
	return Reason{CodeCertificateUntrusted, "The server's certificate isn't trusted"}
}

// Codes of a refused libraries.add or libraries.update; the detail names the
// folder or the library in the way.
const (
	CodeFolderNotFound  = "folderNotFound"
	CodeFolderInLibrary = "folderInLibrary"
	CodeServerAdded     = "serverAdded"
	CodeKindAdded       = "kindAdded"
)

// Codes of a failed libraries.test (and serverUnreachable).
const (
	CodeSignInRefused = "signInRefused"
	// CodeNoAccounts is the answer of a kind whose session is one account.
	CodeNoAccounts           = "noAccounts"
	CodePasswordNeedsHTTPS   = "passwordNeedsHttps"
	CodeCertificateInvalid   = "certificateInvalid"
	CodeBadAddress           = "badAddress"
	CodeCredentialsInAddress = "credentialsInAddress"
	CodeRedirected           = "redirected"
	CodeTestFailed           = "testFailed"
	CodeNotRecognized        = "notRecognized"
	CodeQuickConnectOff      = "quickConnectOff"
	// CodeScanFailed is the code of a scanFailed event.
	CodeScanFailed = "scanFailed"
)

// testFailure words why a server test failed; the raw error goes to the log.
func testFailure(err error) Reason {
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	var dns *net.DNSError
	switch {
	case errors.Is(err, source.ErrQuickConnectOff):
		return Reason{CodeQuickConnectOff, "Quick Connect is turned off on this server"}
	case errors.Is(err, source.ErrSignInNeeded):
		return Reason{CodeSignInExpired, "The sign-in expired; sign in again"}
	case errors.Is(err, source.ErrSignInRefused):
		return Reason{CodeSignInRefused, "The server refused the username or password"}
	case errors.Is(err, source.ErrPasswordNeedsHTTPS):
		return Reason{CodePasswordNeedsHTTPS, "Signing in with the password itself needs an https server address"}
	case errors.Is(err, source.ErrCredentialsInAddress):
		return Reason{CodeCredentialsInAddress, "Put the username and password in their own fields, not in the server address"}
	case errors.Is(err, source.ErrBadAddress):
		return Reason{CodeBadAddress, "That isn't an http(s) server address"}
	case errors.Is(err, source.ErrRedirected):
		return Reason{CodeRedirected, "The server redirected to another address; use that address as the server"}
	case errors.Is(err, source.ErrRateLimited):
		return Reason{CodeRateLimited, "The service is limiting requests; try again later"}
	case errors.Is(err, source.ErrClientCertificate):
		return Reason{CodeClientCertificate, "Can't read the client certificate; check the file and its password"}
	case errors.Is(err, reach.ErrRefused):
		return Reason{CodeAddressRefused, "The address refused the request"}
	case errors.Is(err, reach.ErrNeedsClientCert):
		return Reason{CodeClientCertificateNeeded, "The server asks for a client certificate"}
	case errors.Is(err, reach.ErrOwnHeader):
		return Reason{CodeBadHeader, "That header can't be added"}
	case errors.Is(err, reach.ErrPlainSecond):
		return Reason{CodeSecondNeedsHTTPS, "A second address has to use https"}
	case errors.Is(err, reach.ErrOtherServer):
		return Reason{CodeOtherServer, "Another server answers at this address"}
	case errors.Is(err, reach.ErrUnknownServer):
		return Reason{CodeUnknownServer, "The first address has to answer once before the second is used"}
	case errors.As(err, &cert):
		return Reason{CodeCertificateInvalid, "The server's certificate isn't trusted"}
	case errors.Is(err, source.ErrNoConnection), errors.As(err, &op), errors.As(err, &dns), errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return unreachable
	}
	return Reason{CodeTestFailed, "Couldn't connect to this server"}
}

var (
	TrackMissing  = Reason{CodeTrackFolderMissing, "Folder not found. It was removed or its drive isn't mounted."}
	NeedsMPV      = Reason{CodeNeedsMPV, "Requires mpv to play this format"}
	libraryOff    = Reason{CodeLibraryOff, "Source turned off or removed"}
	unreachable   = Reason{CodeServerUnreachable, "Server unreachable"}
	signInExpired = Reason{CodeSignInExpired, "The sign-in expired; sign in again"}
)

// buildReason words a library that failed to build; the error itself goes
// to the log.
func buildReason(err error) Reason {
	switch {
	case errors.Is(err, keyring.ErrLocked):
		return Reason{CodeKeyringLocked, "The system keyring is locked"}
	case errors.Is(err, keyring.ErrUnavailable):
		return Reason{CodeNoKeyring, "No system keyring is running"}
	case errors.Is(err, source.ErrClientCertificate):
		return testFailure(err)
	}
	return Reason{CodeOpenFailed, "Couldn't open the source"}
}

// offlineCaps is what a synced library can do without a source (a locked
// keyring): its list comes from the index, its covers from disk.
var offlineCaps = []string{source.CapBrowse, source.CapCover, source.CapPing}

// offCaps is what a turned-off library is known to be, without building
// it: a server keeps its kind and its stored catalog for when it is back.
func (m *Manager) offCaps(ctx context.Context, lib source.Library) []string {
	if address, _ := lib.Config["url"].(string); address == "" {
		return []string{}
	}
	if stamp, last, err := m.store.CatalogState(ctx, lib.ID); err == nil && stamp != "" && last > 0 {
		return offlineCaps
	}
	return []string{source.CapPing}
}

// reasonLocked says why a configured library can't play; zero when it can.
func (m *Manager) reasonLocked(id string) Reason {
	if err := m.errs[id]; err != nil {
		return buildReason(err)
	}
	if m.refused[id] {
		return signInExpired
	}
	if m.down[id] {
		if r, ok := m.why[id]; ok {
			return r
		}
		return unreachable
	}
	src, ok := m.sources[id]
	if !ok {
		return Reason{}
	}
	if a, ok := src.(Availability); ok {
		return a.Unavailable()
	}
	return Reason{}
}

// libraryReason is why none of a library's tracks can play, if so, with the
// library's source.
func (m *Manager) libraryReason(id string) (source.Source, Reason) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src, built := m.sources[id]
	_, failed := m.errs[id]
	_, starting := m.starting[id]
	if !built && !failed && !starting {
		return nil, libraryOff
	}
	return src, m.reasonLocked(id)
}
