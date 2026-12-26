package source

import (
	"context"
	"time"
)

// PlayReporter tells a service that a track of its own is being listened to,
// which puts it in the account's history there.
type PlayReporter interface {
	// OpenPlayReport reports the start of one play; every play and repeat
	// needs its own. Nothing is sent unless it is certain whose account would
	// get it, and allowed is asked before every request.
	OpenPlayReport(ctx context.Context, trackID string, allowed func() bool) (PlayReport, error)
	// History lists the tracks of the account's history, newest first, under
	// the same conditions.
	History(ctx context.Context, allowed func() bool) ([]string, error)
}

// PlayReport is one reported play.
type PlayReport interface {
	// Heard reports stretches of the track that were listened to since the
	// last call; final ends the play.
	Heard(ctx context.Context, stretches []Stretch, final bool) error
}

// Stretch is a part of a track that was listened to, in seconds.
type Stretch struct{ From, To float64 }

// ReportFailure says how much a failed report asks of the reporter.
type ReportFailure int

const (
	// ReportDropped is a network or server error: this report is lost.
	ReportDropped ReportFailure = iota
	// ReportRefused is a 403 or 429.
	ReportRefused
	// ReportSignedOut needs a new sign-in.
	ReportSignedOut
	// ReportDistrusted is a bot check or a demand to reload the page.
	ReportDistrusted
	// ReportNoTracking is a reply without the tracking addresses.
	ReportNoTracking
	// ReportUnavailable is content refused to the account.
	ReportUnavailable
	// ReportSong is one song refused, which counts against the account only
	// when more follow.
	ReportSong
	// ReportUncertain means the account couldn't be confirmed, so nothing was
	// sent.
	ReportUncertain
)

// ReportError is what OpenPlayReport and Heard fail with. It never carries the
// tracking addresses, which are secrets.
type ReportError struct {
	Failure ReportFailure
	// RetryAfter is what the service asked to wait, 0 when nothing.
	RetryAfter time.Duration
	Reason     string
}

func (e *ReportError) Error() string { return "report a play: " + e.Reason }
