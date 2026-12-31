package cache

import (
	"context"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Played notes a track that started playing and caches it in libraries
// with a played rule.
func (c *Cache) Played(ctx context.Context, t source.Track) {
	ref := t.Ref()
	res, err := c.db.ExecContext(ctx, "UPDATE entries SET played = unixepoch() WHERE library_id = ? AND id = ?", ref.Library, ref.ID)
	rules, _, ok := c.rules(ctx, t.Library)
	if !ok || !hasKind(rules, KindPlayed) {
		return
	}
	if err != nil {
		log.Warnf("cache: can't note that %q played: %v", t.Title, err)
	}
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			c.refresh(ctx, t.Library, false)
			return
		}
	}
	if c.cfg.Libraries.PlaysCopy(ctx, t) {
		return
	}
	c.enqueue([]source.Track{t}, false)
}

// HistoryChanged moves a library's mostPlayed rule after a counted play.
func (c *Cache) HistoryChanged(ctx context.Context, libID string) {
	if rules, _, ok := c.rules(ctx, libID); ok && hasKind(rules, KindMostPlayed) {
		c.refresh(ctx, libID, true)
	}
}

// LibrariesChanged drops the rules and exclusions of removed libraries and
// syncs the libraries that just became available.
func (c *Cache) LibrariesChanged(ctx context.Context) {
	infos, err := c.cfg.Libraries.List(ctx)
	if err != nil {
		return
	}
	c.forgetLibraries(infos)
	var back []string
	c.mu.Lock()
	for _, info := range infos {
		// A server without its music is away too.
		up := info.Available && !slices.ContainsFunc(info.NoticeCodes, func(n source.Notice) bool { return n.Code == source.NoticeLibraryEmpty })
		if up && !c.online[info.ID] {
			back = append(back, info.ID)
		}
		c.online[info.ID] = up
	}
	c.mu.Unlock()
	for _, id := range back {
		c.board.Served(id)
		c.Sync(ctx, id, all)
	}
}

// Favorited resyncs a library's favorites rule after a favorite changed.
func (c *Cache) Favorited(ctx context.Context, libID string) {
	c.Sync(ctx, libID, func(k string) bool { return k == KindFavorites || k == allPrefix+KindFavorites })
}

// PlaylistChanged resyncs a server playlist's rule after it was edited. removed is
// how many tracks the server took off it for the user.
func (c *Cache) PlaylistChanged(ctx context.Context, libID, id string, removed int) {
	c.sync(ctx, libID, func(k string) bool { return k == KindPlaylist+":"+id }, removed)
}
