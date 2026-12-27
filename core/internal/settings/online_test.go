package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a new installation nothing goes out before the question about online
// services is answered. One from before the question keeps what it did then.
func TestNothingGoesOutUnasked(t *testing.T) {
	const everything = `"lyrics":true,"artistInfoOnline":true,"onlineSearch":true,"similarArtistsOnline":true,"discoverAllSources":true,` +
		`"checkNewReleases":true,"reportPlays":true,"discordPresence":true,"discordCover":true,"skipNonMusic":true`
	services := map[string]struct {
		service Service
		// older says an installation from before the question keeps it.
		older bool
	}{
		"lyrics":             {Lyrics, true},
		"artist info":        {ArtistInfo, true},
		"search":             {Search, true},
		"AI list":            {AIList, true},
		"lookups for Home":   {CatalogLookups, false},
		"similar artists":    {SimilarArtists, false},
		"improved discovery": {ImprovedDiscovery, false},
		"release checks":     {ReleaseChecks, false},
		"play reports":       {PlayReports, false},
		"Discord":            {Discord, false},
		"Discord cover":      {DiscordCover, false},
		"skip without music": {SkipNonMusic, false},
	}
	require.Len(t, services, int(serviceCount), "every service has a row")

	for _, install := range []struct {
		name, file    string // "" is no file
		older, answer bool
	}{
		{name: "new, not answered"},
		{name: "new, settings changed, not answered", file: `{` + everything + `,"servicesSeen":false}`},
		{name: "new, answered", answer: true},
		{name: "from before the question, not answered", file: `{` + everything + `}`, older: true},
		{name: "from before the question, answered", file: `{` + everything + `}`, older: true, answer: true},
	} {
		t.Run(install.name, func(t *testing.T) {
			dir := t.TempDir()
			if install.file != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(install.file), 0o600))
			}
			s, err := Open(dir)
			require.NoError(t, err)
			_, err = s.Set(map[string]any{"reportPlays": true, "skipNonMusic": true})
			require.NoError(t, err)
			if install.answer {
				_, err = s.Confirm()
				require.NoError(t, err)
			}
			// the next start tells the two apart just as well
			again, err := Open(dir)
			require.NoError(t, err)
			for name, c := range services {
				want := install.answer || install.older && c.older
				assert.Equal(t, want, s.Get().Allows(c.service), name)
				assert.Equal(t, want, again.Get().Allows(c.service), name+" after a restart")
			}
		})
	}
}

// A switch that is off stays off, answered or not.
func TestASwitchedOffServiceIsNotAllowed(t *testing.T) {
	for key, service := range map[string]Service{
		"lyrics": Lyrics, "artistInfoOnline": ArtistInfo, "onlineSearch": Search, "similarArtistsOnline": SimilarArtists,
		"discoverAllSources": ImprovedDiscovery, "checkNewReleases": ReleaseChecks, "reportPlays": PlayReports,
		"discordPresence": Discord, "discordCover": DiscordCover, "skipNonMusic": SkipNonMusic,
	} {
		t.Run(key, func(t *testing.T) {
			s, err := Open(t.TempDir())
			require.NoError(t, err)
			_, err = s.Confirm()
			require.NoError(t, err)
			got, err := s.Set(map[string]any{key: false})
			require.NoError(t, err)
			assert.False(t, got.Allows(service))
		})
	}
}
