package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// store adds a downloaded copy to the index, unless it was excluded while
// it downloaded; exMu keeps Delete from running between the check and the
// row.
func (c *Cache) store(ctx context.Context, j job, file string, size int64, m measured) (bool, error) {
	ref := j.track.Ref()
	c.exMu.Lock()
	defer c.exMu.Unlock()
	if c.isExcluded(ref) {
		os.Remove(file)
		return false, nil
	}
	data, _ := json.Marshal(j.track)
	played := "0"
	if !j.sync {
		played = "unixepoch()"
	}
	if _, err := c.db.ExecContext(ctx, `INSERT OR REPLACE INTO entries (library_id, id, file, size, added, used, track, gain, played,
		silence_start, silence_end) VALUES (?, ?, ?, ?, unixepoch(), unixepoch(), ?, ?, `+played+`, ?, ?)`,
		ref.Library, ref.ID, file, size, string(data), m.gain, m.start, m.end); err != nil {
		os.Remove(file)
		return false, err
	}
	c.changes.Add(1)
	c.unskip(ctx, ref)
	c.tally.Won(ref.Library)
	return true, nil
}

// download writes the original file to path: into a .part file first,
// renamed only once complete. With prefix, only the file's first prefix
// bytes.
func (c *Cache) download(ctx context.Context, src source.Source, id, path string, prefix int64) (n int64, err error) {
	err = transfer.Again(ctx, func() error {
		n, err = c.downloadOnce(ctx, src, id, path, prefix)
		return err
	})
	err = transfer.Explain(ctx, src, id, err)
	if errors.Is(err, source.ErrNoMusic) {
		c.cfg.Libraries.PublishChanges(ctx) // the source's page says it
	}
	return n, err
}

func (c *Cache) downloadOnce(ctx context.Context, src source.Source, id, path string, prefix int64) (int64, error) {
	streamURL, err := src.StreamURL(ctx, id)
	if err != nil {
		return 0, err
	}
	body, err := transfer.Open(ctx, c.client, streamURL, c.stall)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	limit := int64(maxFileBytes)
	if prefix > 0 {
		limit = prefix
	} else if body.Length > maxFileBytes {
		return 0, errors.New("the file is too large to cache")
	}
	part := path + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(body, limit+1))
	if prefix > 0 && n > limit {
		n, err = limit, f.Truncate(limit)
	}
	if err == nil && n == 0 {
		err = fmt.Errorf("%w: the stream was empty", transfer.ErrBroken)
	}
	if err == nil && n > maxFileBytes {
		err = errors.New("the file is too large to cache")
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, path)
	}
	if err != nil {
		os.Remove(part)
		return 0, err
	}
	return n, nil
}
