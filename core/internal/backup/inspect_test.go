package backup

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/cache"
)

func TestInspectTellsTheSeededRuleFromTheUsersOwn(t *testing.T) {
	a := newDirs(t)
	file := create(t, a)

	d := newDirs(t)
	require.NoError(t, cache.SeedRules(d.Config))
	assert.True(t, inspect(t, d, file)["rules"].Seeded)

	write(t, filepath.Join(d.Config, "save-rules.json"), `{"rules":[{"id":"r1"}]}`)
	assert.False(t, inspect(t, d, file)["rules"].Seeded, "with a rule of its own besides")

	own := newDirs(t)
	write(t, filepath.Join(own.Config, "cache.json"), `{"rules":[{"kind":"favorites"}]}`)
	assert.False(t, inspect(t, own, file)["rules"].Seeded)
}
