package cache

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// smallCopy bounds the copies that are looked into: a server's error answer
// stored as a song is tiny.
const smallCopy = 64 << 10

// noSong says that the copy in file is a document or empty. Only the cache's
// own files are looked at, and a format nothing decodes is no reason.
func (c *Cache) noSong(file string, size int64) bool {
	if rel, err := filepath.Rel(c.cfg.Dir, file); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	if size > smallCopy {
		return false
	}
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, source.SniffLen)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return false
	}
	return source.Document(head[:n])
}

// removeBroken deletes a copy that holds no song.
func (c *Cache) removeBroken(ctx context.Context, ref source.Ref, file string) {
	if !c.removeIfNoSong(ctx, ref, file) {
		return
	}
	c.touch(ref)
	c.changed()
}

// removeIfNoSong looks again under the lock store holds: a good copy may have
// taken the path meanwhile.
func (c *Cache) removeIfNoSong(ctx context.Context, ref source.Ref, file string) bool {
	c.exMu.Lock()
	defer c.exMu.Unlock()
	info, err := os.Stat(file)
	if err != nil || !c.noSong(file, info.Size()) {
		return false
	}
	log.Warnf("cache: the copy of %s/%s is no audio, removing it", ref.Library, ref.ID)
	if err := os.Remove(file); err != nil {
		log.Warnf("cache: can't remove the copy: %v", err)
		return false
	}
	c.dropEntry(ctx, ref)
	return true
}

// findBroken removes the copies an earlier version stored from error answers.
func (c *Cache) findBroken(ctx context.Context) {
	rows, err := c.db.QueryContext(ctx, "SELECT library_id, id, file, track FROM entries WHERE size <= ?", smallCopy)
	if err != nil {
		log.Warnf("cache: read the stored copies: %v", err)
		return
	}
	type found struct {
		ref         source.Ref
		file, track string
	}
	var small []found
	for rows.Next() {
		var f found
		if err := rows.Scan(&f.ref.Library, &f.ref.ID, &f.file, &f.track); err == nil {
			small = append(small, f)
		}
	}
	rows.Close()
	for _, f := range small {
		if ctx.Err() != nil {
			return
		}
		info, err := os.Stat(f.file)
		if err != nil || !c.noSong(f.file, info.Size()) {
			continue
		}
		c.removeBroken(ctx, f.ref, f.file)
		// A rule that wants it gets it again.
		c.mu.Lock()
		wanted := c.wanted[f.ref]
		c.mu.Unlock()
		var t source.Track
		if wanted && json.Unmarshal([]byte(f.track), &t) == nil {
			c.enqueue([]source.Track{t}, true)
		}
	}
}
