package cache

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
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

// measured is a measurement for the index; nil fields weren't measured.
type measured struct{ gain, start, end *float64 }

// measure measures a downloaded file when its gain is missing or its
// silence is wanted; the backfill (pendingSilence) catches up on silence
// once it is.
func (c *Cache) measure(ctx context.Context, t source.Track, file string) measured {
	if !c.cfg.Meter.Available() || (hasReplayGain(t) && !c.cfg.Meter.Silence()) {
		return measured{}
	}
	r, err := c.cfg.Meter.Measure(ctx, file)
	if err != nil {
		return measured{}
	}
	return measured{&r.Gain, &r.Silence.Start, &r.Silence.End}
}

// ProbedGain implements library.Offline.
func (c *Cache) ProbedGain(ctx context.Context, ref source.Ref) (float64, bool) {
	var gain float64
	err := c.db.QueryRowContext(ctx, "SELECT gain FROM probes WHERE library_id = ? AND id = ?", ref.Library, ref.ID).Scan(&gain)
	return gain, err == nil
}

// Probe implements library.Offline: it measures the loudness of the first
// probeBytes of a server track and keeps the gain for later plays. Silence
// isn't kept, as the end of the file is missing. A track in the prefetch
// buffer is never probed: its full download brings the gain.
func (c *Cache) Probe(ctx context.Context, ref source.Ref) (float64, error) {
	if !c.cfg.Meter.Available() {
		return 0, errors.New("ffmpeg is not installed")
	}
	if c.cfg.Libraries.Unavailable(ctx, ref).Code != "" {
		return 0, errors.New("the track's source is unavailable")
	}
	src, err := c.cfg.Libraries.Get(ref.Library)
	if err != nil {
		return 0, err
	}
	for {
		if b := c.buffered(ref); b != nil {
			select {
			case <-b.done:
			case <-ctx.Done():
				return 0, ctx.Err()
			}
			if g, ok := c.ProbedGain(ctx, ref); ok {
				return g, nil
			}
			if c.buffered(ref) == b {
				return 0, errors.New("the track's prefetch brought no gain")
			}
			// Dropped or failed; probe after all.
			continue
		}
		gain, again, err := c.probe(ctx, src, ref)
		if !again {
			return gain, err
		}
	}
}

// probe downloads and measures the start of ref's stream unless the
// prefetch holds the track; again says it does, now or since it took over.
func (c *Cache) probe(ctx context.Context, src source.Source, ref source.Ref) (float64, bool, error) {
	select {
	case c.probing <- struct{}{}:
	case <-ctx.Done():
		return 0, false, ctx.Err()
	}
	defer func() { <-c.probing }()
	if g, ok := c.ProbedGain(ctx, ref); ok {
		return g, false, nil
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	c.mu.Lock()
	if b := c.pre.buf[ref]; b != nil && !b.failed {
		c.mu.Unlock()
		return 0, true, nil
	}
	c.pre.probe, c.pre.probeCancel = ref, cancel
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.pre.probe, c.pre.probeCancel = source.Ref{}, nil
		c.mu.Unlock()
	}()
	file := filepath.Join(c.cfg.Dir, "probe")
	defer os.Remove(file)
	if _, err := c.download(pctx, src, ref.ID, file, probeBytes); err != nil {
		return 0, ctx.Err() == nil && c.buffered(ref) != nil, err
	}
	r, err := c.cfg.Meter.Measure(pctx, file)
	if err != nil {
		return 0, ctx.Err() == nil && c.buffered(ref) != nil, err
	}
	_, err = c.db.ExecContext(ctx, "INSERT OR REPLACE INTO probes (library_id, id, gain) VALUES (?, ?, ?)", ref.Library, ref.ID, r.Gain)
	return r.Gain, false, err
}

// pendingSilence lists copies cached before their silence was wanted.
func (c *Cache) pendingSilence(ctx context.Context, silence bool) ([]loudness.Job, error) {
	if !silence {
		return nil, nil
	}
	rows, err := c.db.QueryContext(ctx, "SELECT file FROM entries WHERE silence_start IS NULL LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []loudness.Job
	for rows.Next() {
		var j loudness.Job
		if err := rows.Scan(&j.Path); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// saveSilence stores a copy's silence; a failed measurement stores none, so
// the copy plays untrimmed instead of being measured again.
func (c *Cache) saveSilence(ctx context.Context, j loudness.Job, r loudness.Result, err error) error {
	if err != nil {
		log.Debugf("silence of %s: %v", j.Path, err)
		r = loudness.Result{}
	}
	_, err = c.db.ExecContext(ctx, "UPDATE entries SET silence_start = ?, silence_end = ? WHERE file = ?",
		r.Silence.Start, r.Silence.End, j.Path)
	return err
}

func hasReplayGain(t source.Track) bool {
	return t.ReplayGain != nil && (t.ReplayGain.Track != nil || t.ReplayGain.Album != nil)
}
