package cache

import (
	"context"
	"database/sql"

	"github.com/duxlabs-dev/dux-go/log"
)

const (
	// defaultGain stands in until a library has minMeasured measurements. It
	// is about what current masters need to reach the ReplayGain level.
	defaultGain = -10.0
	minMeasured = 10
)

// TypicalGain implements library.Offline: the median gain measured in a
// library, from copies and probes.
func (c *Cache) TypicalGain(ctx context.Context, libID string) float64 {
	const measured = `WITH m AS (
		SELECT gain FROM entries WHERE library_id = ?1 AND gain IS NOT NULL
		UNION ALL
		SELECT gain FROM probes p WHERE library_id = ?1 AND NOT EXISTS
			(SELECT 1 FROM entries e WHERE e.library_id = p.library_id AND e.id = p.id AND e.gain IS NOT NULL))`
	var n int
	var median sql.NullFloat64
	err := c.db.QueryRowContext(ctx, measured+` SELECT (SELECT count(*) FROM m),
		(SELECT gain FROM m ORDER BY gain LIMIT 1 OFFSET (SELECT count(*) / 2 FROM m))`, libID).Scan(&n, &median)
	if err != nil {
		log.Warnf("cache: typical gain of library %s: %v", libID, err)
	}
	if err != nil || n < minMeasured || !median.Valid {
		return defaultGain
	}
	return median.Float64
}
