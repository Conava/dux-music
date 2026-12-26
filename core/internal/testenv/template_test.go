package testenv

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeDB struct{ close func() error }

func (d fakeDB) Close() error { return d.close() }

func TestTemplateOpensOncePerKeyAndCopies(t *testing.T) {
	opened := 0
	open := func(path string) (fakeDB, error) {
		opened++
		return fakeDB{func() error { return os.WriteFile(path, []byte("migrated"), 0o600) }}, nil
	}
	a, b := filepath.Join(t.TempDir(), "a.db"), filepath.Join(t.TempDir(), "b.db")
	// Templates last as long as the process, which -count runs this test in again.
	key, other := t.TempDir(), t.TempDir()
	synctest.Test(t, func(t *testing.T) { Template(t, key, a, open) })
	require.NoError(t, os.WriteFile(a, []byte("changed by a test"), 0o600))
	Template(t, key, b, open)

	got, err := os.ReadFile(b)
	require.NoError(t, err)
	assert.Equal(t, "migrated", string(got))
	assert.Equal(t, 1, opened)

	Template(t, other, a, open)
	assert.Equal(t, 2, opened)
}

func TestBuildingATemplateReportsWhatWentWrong(t *testing.T) {
	broken := errors.New("broken migration")
	for _, tt := range []struct {
		name, want string
		open       func(path string) (fakeDB, error)
	}{
		{"open fails", "broken migration", func(string) (fakeDB, error) { return fakeDB{}, broken }},
		{"close fails", "broken migration", func(string) (fakeDB, error) { return fakeDB{func() error { return broken }}, nil }},
		{"writes stay in the log", "-wal", func(path string) (fakeDB, error) {
			return fakeDB{func() error {
				return errors.Join(os.WriteFile(path, nil, 0o600), os.WriteFile(path+"-wal", []byte("x"), 0o600))
			}}, nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := build(tt.open)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}
