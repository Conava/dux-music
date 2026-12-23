package testenv

import (
	"fmt"
	"sync/atomic"
	"testing"
)

// Steps is a test told in named steps. Pass it to assert and require, and their
// failures name the step under way. Where subtests cannot run, as inside
// synctest.Test, make it there from the bubble's t.
type Steps struct {
	*testing.T
	name atomic.Pointer[string]
}

// NewSteps is Steps for t, before its first step.
func NewSteps(t *testing.T) *Steps { return &Steps{T: t} }

// Step starts the step name, which says what should happen in it. It also goes
// to the test's log, for a failure reported through s.T.
func (s *Steps) Step(name string) {
	s.Helper()
	s.name.Store(&name)
	s.Logf("step %q", name)
}

func (s *Steps) label(msg string) string {
	if name := s.name.Load(); name != nil {
		return fmt.Sprintf("in step %q: %s", *name, msg)
	}
	return msg
}

// Error is testing.T's Error with the step's name.
func (s *Steps) Error(args ...any) {
	s.Helper()
	s.T.Error(s.label(fmt.Sprintln(args...)))
}

// Errorf is testing.T's Errorf with the step's name; testify reports through it.
func (s *Steps) Errorf(format string, args ...any) {
	s.Helper()
	s.T.Error(s.label(fmt.Sprintf(format, args...)))
}

// Fatal is testing.T's Fatal with the step's name.
func (s *Steps) Fatal(args ...any) {
	s.Helper()
	s.T.Fatal(s.label(fmt.Sprintln(args...)))
}

// Fatalf is testing.T's Fatalf with the step's name.
func (s *Steps) Fatalf(format string, args ...any) {
	s.Helper()
	s.T.Fatal(s.label(fmt.Sprintf(format, args...)))
}
