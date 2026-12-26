// Package keyring keeps server credentials in the desktop's Secret Service
// (GNOME Keyring, KWallet, KeePassXC). It implements source.Secrets. Without
// a Secret Service nothing new is stored: there is no plaintext fallback.
package keyring

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
)

const (
	appID  = "io.github.conava.DuxMusic"
	schema = appID + ".Credential"

	// Entries stored before the rename carry the old application attribute.
	legacyAppID  = "io.github.conava.DuxPlayer" // legacy name
	legacySchema = legacyAppID + ".Credential"
)

var (
	ErrLocked = errors.New("the keyring is locked; unlock it and try again")
	// ErrUnavailable means no Secret Service runs on the session bus.
	ErrUnavailable = errors.New("no keyring (Secret Service) is running; start GNOME Keyring, KWallet or KeePassXC to store server passwords")
)

type backend interface {
	get(attrs map[string]string) (string, bool, error)
	set(label string, attrs map[string]string, value string) error
	delete(attrs map[string]string) error
}

// Store looks for the Secret Service on use until it finds one, so a
// keyring that starts after the daemon is picked up without a restart. A
// failed look is remembered for retryAfter: without a keyring every library
// build and scrobble would wait on the bus again.
type Store struct {
	mu     sync.Mutex
	b      backend
	err    error
	failed time.Time
	open   func() (backend, error)
}

const retryAfter = 30 * time.Second

// Open returns a store that connects to the Secret Service on first use.
func Open() *Store {
	return &Store{open: func() (backend, error) {
		// Not returned directly: a nil *secretService would be a non-nil backend.
		svc, err := openSecretService()
		if err != nil {
			return nil, err
		}
		return svc, nil
	}}
}

// backend dials outside the lock, so callers don't queue behind a slow bus.
func (s *Store) backend() (backend, error) {
	s.mu.Lock()
	b, err, failed := s.b, s.err, s.failed
	s.mu.Unlock()
	if b != nil {
		return b, nil
	}
	if err != nil && time.Since(failed) < retryAfter {
		return nil, err
	}
	b, err = s.open()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.err, s.failed = fmt.Errorf("%w (%v)", ErrUnavailable, err), time.Now()
		return nil, s.err
	}
	if s.b == nil {
		s.b = b
	}
	return s.b, nil
}

func attrs(libraryID, key string) map[string]string {
	return attrsFor(schema, appID, libraryID, key)
}

func legacyAttrs(libraryID, key string) map[string]string {
	return attrsFor(legacySchema, legacyAppID, libraryID, key)
}

func attrsFor(schema, app, libraryID, key string) map[string]string {
	a := map[string]string{"xdg:schema": schema, "application": app, "library": libraryID}
	if key != "" {
		a["key"] = key
	}
	return a
}

func (s *Store) Get(libraryID, key string) (string, error) {
	b, err := s.backend()
	if err != nil {
		return "", err
	}
	v, ok, err := b.get(attrs(libraryID, key))
	if err == nil && !ok {
		v, ok, err = s.adopt(b, libraryID, key)
	}
	switch {
	case err != nil:
		return "", fmt.Errorf("keyring: %w", err)
	case !ok:
		return "", fmt.Errorf("no %s stored in the keyring: %w", key, source.ErrNoSecret)
	}
	return v, nil
}

// adopt moves an entry stored under the old application attribute to the
// current one. The old entry goes only after the new one is stored, and a
// failed write still returns the value.
func (s *Store) adopt(b backend, libraryID, key string) (string, bool, error) {
	v, ok, err := b.get(legacyAttrs(libraryID, key))
	if err != nil || !ok {
		return "", false, err
	}
	if err := b.set(entryLabel(libraryID, key), attrs(libraryID, key), v); err != nil {
		log.Warnf("keyring: move %s of library %s to the new name: %v", key, libraryID, err)
		return v, true, nil
	}
	if err := b.delete(legacyAttrs(libraryID, key)); err != nil {
		log.Warnf("keyring: remove the old %s of library %s: %v", key, libraryID, err)
	}
	return v, true, nil
}

func entryLabel(libraryID, key string) string {
	return fmt.Sprintf("Dux Music: library %s (%s)", libraryID, key)
}

func (s *Store) Set(libraryID, key, value string) error {
	b, err := s.backend()
	if err != nil {
		return err
	}
	if err := b.set(entryLabel(libraryID, key), attrs(libraryID, key), value); err != nil {
		return fmt.Errorf("keyring: %w", err)
	}
	return nil
}

// Lookup reads a secret another application stored, by its attributes (a
// browser's "Safe Storage" key). The lock and unavailable errors pass through.
func (s *Store) Lookup(attrs map[string]string) (string, bool, error) {
	b, err := s.backend()
	if err != nil {
		return "", false, err
	}
	v, ok, err := b.get(attrs)
	if err != nil {
		return "", false, fmt.Errorf("keyring: %w", err)
	}
	return v, ok, nil
}

// Available connects to the Secret Service if it isn't yet and says why
// it can't be used.
func (s *Store) Available() error {
	_, err := s.backend()
	return err
}

// Check says whether stored logins can be removed now. Delete can't: without a
// service, or with KeePassXC locked, it finds nothing and reports success.
func (s *Store) Check() error {
	b, err := s.backend()
	if err != nil {
		return err
	}
	// A search for nothing, which a locked service answers with ErrLocked.
	_, _, err = b.get(attrs("dmusic-check", ""))
	return err
}

// Delete removes every secret of a library.
func (s *Store) Delete(libraryID string) error {
	b, err := s.backend()
	if errors.Is(err, ErrUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	return deleteBoth(b, libraryID, "")
}

// deleteBoth removes the entries under the current and the old attributes.
func deleteBoth(b backend, libraryID, key string) error {
	err := b.delete(attrs(libraryID, key))
	return errors.Join(err, b.delete(legacyAttrs(libraryID, key)))
}

// DeleteKey removes one secret of a library.
func (s *Store) DeleteKey(libraryID, key string) error {
	b, err := s.backend()
	if errors.Is(err, ErrUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	return deleteBoth(b, libraryID, key)
}
