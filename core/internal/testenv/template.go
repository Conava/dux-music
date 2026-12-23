package testenv

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// templates holds a func() ([]byte, error) per key.
var templates sync.Map

// Template puts a fresh database at path. open creates and migrates one, and
// runs only for the first call with key in this process; after that the closed
// file is copied, which is much cheaper than migrating, under the race detector
// above all. Call it before the code under test opens path.
func Template[C io.Closer](t testing.TB, key, path string, open func(path string) (C, error)) {
	t.Helper()
	once, _ := templates.LoadOrStore(key, sync.OnceValues(func() ([]byte, error) { return build(open) }))
	data, err := once.(func() ([]byte, error))()
	if err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		t.Fatalf("database template %q: %v", key, err)
	}
}

func build[C io.Closer](open func(path string) (C, error)) (data []byte, err error) {
	dir, err := os.MkdirTemp(root, "template")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "db")
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	// Only the main file is copied.
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > 0 {
		return nil, fmt.Errorf("closing left %d bytes in the -wal file", fi.Size())
	}
	return os.ReadFile(path)
}
