package source

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The window matches names by the same table (quickshell/tests/recommend.test.js).
func TestNameKey(t *testing.T) {
	data, err := os.ReadFile("testdata/names.json")
	require.NoError(t, err)
	var rows []struct{ Name, Key string }
	require.NoError(t, json.Unmarshal(data, &rows))
	require.NotEmpty(t, rows)
	for _, r := range rows {
		assert.Equal(t, r.Key, NameKey(r.Name), "%+q", r.Name)
	}
}
