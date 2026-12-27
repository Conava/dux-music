package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A switch has its default in a file from before it, refuses nonsense and is
// saved.
func TestServiceSwitches(t *testing.T) {
	get := map[string]func(Settings) bool{
		"recordHistory":        func(s Settings) bool { return s.RecordHistory },
		"recordSuggestions":    func(s Settings) bool { return s.RecordSuggestions },
		"similarArtistsOnline": func(s Settings) bool { return s.SimilarArtistsOnline },
		"onlineSearch":         func(s Settings) bool { return s.OnlineSearch },
		"discoverAllSources":   func(s Settings) bool { return s.DiscoverAllSources },
		"reportPlays":          func(s Settings) bool { return s.ReportPlays },
		"checkNewReleases":     func(s Settings) bool { return s.CheckNewReleases },
		"skipNonMusic":         func(s Settings) bool { return s.PlayerOptions().SkipOfftopic },
	}
	for key, byDefault := range map[string]bool{
		"recordHistory": true, "recordSuggestions": true, "similarArtistsOnline": true, "onlineSearch": true, "discoverAllSources": false, "reportPlays": false,
		"checkNewReleases": true, "skipNonMusic": false,
	} {
		t.Run(key, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(`{"gaplessMode":"yes"}`), 0o600))
			s, err := Open(dir)
			require.NoError(t, err)
			assert.Equal(t, byDefault, get[key](s.Get()), "a file from before the key")
			assert.Equal(t, "yes", s.Get().GaplessMode)

			_, err = s.Set(map[string]any{key: "maybe"})
			assert.Error(t, err)
			_, err = s.Set(map[string]any{key: !byDefault})
			require.NoError(t, err)
			reopened, err := Open(dir)
			require.NoError(t, err)
			assert.Equal(t, !byDefault, get[key](reopened.Get()), "saved")
		})
	}
}

// Nothing goes to an online service for suggestions before the notice was
// confirmed, and only Confirm records that.
func TestConfirmingTheServices(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	require.NoError(t, err)
	assert.False(t, s.Get().ServicesSeen)
	assert.False(t, s.Get().SimilarArtistsAllowed(), "on, but not seen yet")
	assert.False(t, s.Get().DiscoverAllSourcesAllowed(), "on, but not seen yet")
	early, err := s.Set(map[string]any{"reportPlays": true})
	require.NoError(t, err)
	assert.False(t, early.ReportPlaysAllowed(), "no play is reported before the notice is confirmed")

	_, err = s.Set(map[string]any{"servicesSeen": true})
	assert.Error(t, err, "settings.set can't confirm")
	assert.False(t, s.Get().ServicesSeen)

	got, err := s.Confirm()
	require.NoError(t, err)
	assert.True(t, got.SimilarArtistsAllowed())
	assert.True(t, got.DiscoverAllSourcesAllowed())
	assert.True(t, got.ReportPlaysAllowed())

	s, err = Open(dir)
	require.NoError(t, err)
	assert.True(t, s.Get().ServicesSeen, "saved")
	got, err = s.Set(map[string]any{"similarArtistsOnline": false})
	require.NoError(t, err)
	assert.True(t, got.ServicesSeen, "another change keeps it")
	assert.False(t, got.SimilarArtistsAllowed())
}

// Suggestion counts are part of the history.
func TestRecordingNeedsTheHistory(t *testing.T) {
	for _, tc := range []struct{ history, suggestions, wantSuggestions bool }{
		{true, true, true}, {true, false, false}, {false, true, false},
	} {
		s := Settings{RecordHistory: tc.history, RecordSuggestions: tc.suggestions}
		listening, suggestions := s.Recording()
		assert.Equal(t, tc.history, listening, "%+v", tc)
		assert.Equal(t, tc.wantSuggestions, suggestions, "%+v", tc)
	}
}

// A value that can't be read turns a switch that records or sends off.
func TestADamagedSwitchIsOff(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName),
		[]byte(`{"recordHistory":"nope","recordSuggestions":0,"similarArtistsOnline":null,"onlineSearch":[],"discoverAllSources":7,"reportPlays":"x","servicesSeen":"x"}`), 0o600))
	s, err := Open(dir)
	require.NoError(t, err)
	got := s.Get()
	assert.False(t, got.RecordHistory)
	assert.False(t, got.RecordSuggestions)
	assert.False(t, got.SimilarArtistsOnline)
	assert.False(t, got.OnlineSearch)
	assert.False(t, got.DiscoverAllSources)
	assert.False(t, got.ReportPlays)
	assert.False(t, got.ServicesSeen)
}

// Discord and looking all sources up are on for a new install. A file that says
// nothing about them stays off, and nothing happens before the notice is
// confirmed.
func TestSomeSwitchesAreOnOnlyForANewInstall(t *testing.T) {
	fresh, err := Open(t.TempDir())
	require.NoError(t, err)
	assert.True(t, fresh.Get().DiscoverAllSources)
	assert.True(t, fresh.Get().DiscordPresence)
	assert.True(t, fresh.Get().DiscordCover)
	assert.False(t, fresh.Get().DiscordCoverServer)
	assert.False(t, fresh.Get().DiscordAllowed(), "not confirmed yet")
	seen, err := fresh.Confirm()
	require.NoError(t, err)
	assert.True(t, seen.DiscordAllowed())

	for _, tc := range []struct {
		name, file      string
		presence, cover bool
	}{
		{"from before the keys", `{"gaplessMode":"yes"}`, false, false},
		{"says on", `{"discordPresence":true,"discordCover":true}`, true, true},
		{"says off", `{"discordPresence":false,"discordCover":false}`, false, false},
		{"only one key", `{"discordPresence":true}`, true, false},
		{"damaged", `{"discordPresence":"x","discordCover":[]}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(tc.file), 0o600))
			s, err := Open(dir)
			require.NoError(t, err)
			assert.Equal(t, tc.presence, s.Get().DiscordPresence)
			assert.Equal(t, tc.cover, s.Get().DiscordCover)

			// another change writes the file, which keeps the answer
			_, err = s.Set(map[string]any{"gaplessMode": "no"})
			require.NoError(t, err)
			again, err := Open(dir)
			require.NoError(t, err)
			assert.Equal(t, tc.presence, again.Get().DiscordPresence)
			assert.Equal(t, tc.cover, again.Get().DiscordCover)
		})
	}
}
