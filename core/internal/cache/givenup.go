package cache

import (
	"context"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func (c *Cache) loadGivenUp(ctx context.Context) error {
	rows, err := c.db.QueryContext(ctx, "SELECT library_id, id, since FROM given_up")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ref source.Ref
		var since int64
		if err := rows.Scan(&ref.Library, &ref.ID, &since); err != nil {
			return err
		}
		c.givenUp[ref] = time.Unix(since, 0)
	}
	return rows.Err()
}

// giveUp keeps rules from trying ref for source.AgeRetryAfter.
func (c *Cache) giveUp(ctx context.Context, ref source.Ref) {
	c.mu.Lock()
	since := time.Now()
	c.givenUp[ref] = since
	c.mu.Unlock()
	if _, err := c.db.ExecContext(ctx, "INSERT OR REPLACE INTO given_up (library_id, id, since) VALUES (?, ?, ?)", ref.Library, ref.ID, since.Unix()); err != nil {
		log.Warnf("cache: %v", err)
	}
}

// tryAgain takes tracks back that the user asks for by hand.
func (c *Cache) tryAgain(ctx context.Context, refs []source.Ref) error {
	for _, ref := range refs {
		if _, err := c.db.ExecContext(ctx, "DELETE FROM given_up WHERE library_id = ? AND id = ?", ref.Library, ref.ID); err != nil {
			return err
		}
		c.unskip(ctx, ref)
		c.mu.Lock()
		delete(c.givenUp, ref)
		c.mu.Unlock()
	}
	return nil
}
