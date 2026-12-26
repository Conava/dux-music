package library

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Walking the library once per album takes a minute with 50,000 tracks.
func TestAlbumTagsLookUpOneAlbumsTracks(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	defer s.Close()
	rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+albumTags+"library_id = ?1 AND id IN (SELECT value FROM json_each(?2))", "l", "[]")
	require.NoError(t, err)
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		if strings.Contains(detail, " t ") {
			plan = append(plan, detail)
		}
	}
	require.NoError(t, rows.Err())
	require.Len(t, plan, 2, "the value and the EXISTS subquery")
	for _, step := range plan {
		assert.Contains(t, step, "tracks_album")
	}
}
