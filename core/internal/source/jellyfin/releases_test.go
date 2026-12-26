package jellyfin

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ProductionYear is the album's year. The premiere dates the original only
// when it is earlier; a local midnight stored as UTC must not move the year.
func TestAlbumOriginalYearIsAnEarlierPremiere(t *testing.T) {
	for _, tt := range []struct {
		premiere string
		want     int
	}{
		{"1977-03-01T00:00:00.0000000Z", 1977},
		{"2018-12-31T23:00:00.0000000Z", 0},
		{"1976-12-31T23:00:00.0000000Z", 1977},
		{"1977-12-31T00:00:00.0000000Z", 1977},
		{"2019-05-01T00:00:00.0000000Z", 0},
		{"2020-05-01T00:00:00.0000000Z", 0},
		{"0001-01-01T00:00:00.0000000Z", 0},
		{"", 0},
	} {
		var it item
		require.NoError(t, json.Unmarshal([]byte(`{"Id":"al","ProductionYear":2019,"PremiereDate":"`+tt.premiere+`"}`), &it))
		a := (&Source{}).album(it)
		assert.Equal(t, 2019, a.Year, tt.premiere)
		assert.Equal(t, tt.want, a.OriginalYear, tt.premiere)
		assert.Empty(t, a.ReleaseType)
	}
}
