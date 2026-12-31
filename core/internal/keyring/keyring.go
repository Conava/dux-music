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

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const appID = "dev.duxlabs.music"

// Entries stored before a rename carry the application attribute of their time, newest first.
var legacyAppIDs = []string{"io.github.conava.DuxMusic", "io.github.conava.DuxPlayer"} // legacy names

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
	return attrsFor(appID, libraryID, key)
}

func attrsFor(app, libraryID, key string) map[string]string {
	a := map[string]string{"xdg:schema": app + ".Credential", "application": app, "library": libraryID}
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

// adopt moves an entry stored under an old application attribute to the
// current one. The old entry goes only after the new one is stored, and a
// failed write still returns the value.
func (s *Store) adopt(b backend, libraryID, key string) (string, bool, error) {
	for _, app := range legacyAppIDs {
		old := attrsFor(app, libraryID, key)
		v, ok, err := b.get(old)
		if err != nil {
			return "", false, err
		}
		if ok {
			moveEntry(b, old, libraryID, key, v)
			return v, true, nil
		}
	}
	return "", false, nil
}

func moveEntry(b backend, old map[string]string, libraryID, key, v string) {
	if err := b.set(entryLabel(libraryID, key), attrs(libraryID, key), v); err != nil {
		log.Warnf("keyring: move %s of library %s to the new name: %v", key, libraryID, err)
		return
	}
	if err := b.delete(old); err != nil {
		log.Warnf("keyring: remove the old %s of library %s: %v", key, libraryID, err)
	}
}

func entryLabel(libraryID, key string) string {
	return fmt.Sprintf("Dux Music: source %s (%s)", libraryID, key)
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
	return deleteAll(b, libraryID, "")
}

// deleteAll removes the entries under the current and the old attributes.
func deleteAll(b backend, libraryID, key string) error {
	err := b.delete(attrs(libraryID, key))
	for _, app := range legacyAppIDs {
		err = errors.Join(err, b.delete(attrsFor(app, libraryID, key)))
	}
	return err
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
	return deleteAll(b, libraryID, key)
}
