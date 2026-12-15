package cache

import (
	"context"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-player/core/internal/source"
)

func (c *Cache) loadGivenUp(ctx context.Context) error {
	rows, err := c.db.QueryContext(ctx, "SELECT library_id, id FROM given_up")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ref source.Ref
		if err := rows.Scan(&ref.Library, &ref.ID); err != nil {
			return err
		}
		c.givenUp[ref] = true
	}
	return rows.Err()
}

// giveUp keeps rules from trying ref again.
func (c *Cache) giveUp(ctx context.Context, ref source.Ref) {
	c.mu.Lock()
	c.givenUp[ref] = true
	c.mu.Unlock()
	if _, err := c.db.ExecContext(ctx, "INSERT OR IGNORE INTO given_up (library_id, id) VALUES (?, ?)", ref.Library, ref.ID); err != nil {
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

// SignedIn lets rules try the tracks again that were out of the old session's
// reach.
func (c *Cache) SignedIn(ctx context.Context, lib string) {
	c.mu.Lock()
	for ref := range c.givenUp {
		if ref.Library == lib {
			delete(c.givenUp, ref)
		}
	}
	c.mu.Unlock()
	for _, table := range []string{"given_up", "skipped"} {
		if _, err := c.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE library_id = ?", lib); err != nil {
			log.Warnf("cache: %v", err)
		}
	}
}
