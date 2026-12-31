package source

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
)

// ErrNoCover is an item whose service answers with a placeholder instead of a
// cover.
var ErrNoCover = fmt.Errorf("there is no cover: %w", ErrNotFound)

// noCoverFor is how long that is remembered; the item may get a cover later.
const noCoverFor = 7 * 24 * time.Hour

// CachedCover returns the cached file for a remote cover, fetching it on a
// miss. Cover ids are opaque server strings, so they are hashed into the
// file name; fetch returns the image and its content type, or ErrNoCover,
// which is remembered for a while.
func CachedCover(dir, coverID string, size int, fetch func() ([]byte, string, error)) (string, error) {
	if coverID == "" {
		return "", ErrNotFound
	}
	h := sha256.Sum256([]byte(coverID))
	name := fmt.Sprintf("%x-%d", h[:8], size)
	for _, ext := range []string{".jpg", ".png", ".webp", ".gif"} {
		p := filepath.Join(dir, name+ext)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	none := filepath.Join(dir, fmt.Sprintf("%x.none", h[:8]))
	if info, err := os.Stat(none); err == nil && time.Since(info.ModTime()) < noCoverFor {
		return "", ErrNoCover
	}
	data, ct, err := fetch()
	if errors.Is(err, ErrNoCover) {
		_ = atomicfile.WriteFile(none, nil, 0o600)
	}
	if err != nil {
		return "", err
	}
	ext := ".jpg"
	switch ct {
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	case "image/gif":
		ext = ".gif"
	}
	p := filepath.Join(dir, name+ext)
	return p, atomicfile.WriteFile(p, data, 0o600)
}
