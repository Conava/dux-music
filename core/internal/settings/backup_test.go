package settings

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAutomaticBackupSettings(t *testing.T) {
	s, err := Open(t.TempDir())
	require.NoError(t, err)
	assert.Equal(t, "off", s.Get().BackupInterval)
	for _, c := range []struct {
		name, key, value string
		ok               bool
	}{
		{"an absolute folder", "backupFolder", "/mnt/backups", true},
		{"no folder", "backupFolder", "", true},
		{"a relative folder", "backupFolder", "backups", false},
		{"a folder with a control character", "backupFolder", "/a\nb", false},
		{"weekly", "backupInterval", "weekly", true},
		{"another interval", "backupInterval", "hourly", false},
	} {
		_, err := s.Set(map[string]any{c.key: c.value})
		assert.Equal(t, c.ok, err == nil, c.name)
	}
}
