package searches

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecentSearchesAreTheLastTwentyNewestFirstAndOutliveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "searches.json")
	r := Open(path)
	for i := range 25 {
		require.NoError(t, r.Add(fmt.Sprintf("q%d", i)))
	}
	require.NoError(t, r.Add("  Q10 "))
	require.NoError(t, r.Add(""))
	require.NoError(t, r.Add("bad\x00one"))
	require.NoError(t, r.Add("https://youtu.be/dQw4w9WgXcQ"))
	require.NoError(t, r.Add(strings.Repeat("x", 300)))

	got := Open(path).List()
	require.Len(t, got, 20)
	assert.Equal(t, []string{"Q10", "q24", "q23"}, got[:3], "a repeated search moves to the front")
	assert.NotContains(t, got, "q10")

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestRecentSearchesAreRemovedOneByOneAndAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "searches.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"recent":["one","two"],"later":true}`), 0o600))
	r := Open(path)
	require.NoError(t, r.Remove("one"))
	assert.Equal(t, []string{"two"}, Open(path).List())
	require.NoError(t, r.Clear())
	assert.Empty(t, Open(path).List())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"later"`, "what isn't understood is kept")
}

func TestADamagedFileStartsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "searches.json")
	require.NoError(t, os.WriteFile(path, []byte("{nope"), 0o600))
	r := Open(path)
	assert.Empty(t, r.List())
	require.NoError(t, r.Add("fresh"))
	assert.Equal(t, []string{"fresh"}, Open(path).List())
}

func TestSuggestionsMatchTheTypedWordsAndNeverRepeatThem(t *testing.T) {
	names := []string{"Daft Punk", "daft punk", "Punk Daft Live", "Discovery", "Daft", "Homework (Daft Punk)"}
	assert.Equal(t, []string{"Daft Punk", "Punk Daft Live", "Homework (Daft Punk)"}, Matching("daft pu", names, 8))
	assert.Equal(t, []string{"Daft Punk"}, Matching("daft pu", names, 1))
	assert.Empty(t, Matching("daft punk", []string{"Daft Punk"}, 8))
}
