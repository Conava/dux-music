package saverules

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"go.senan.xyz/taglib"

	"github.com/Conava/dux-player/core/internal/remux"
	"github.com/Conava/dux-player/core/internal/source"
)

const (
	maxFileBytes    = 2 << 30
	maxCoverBytes   = 16 << 20
	coverSize       = 1000
	downloadTimeout = 30 * time.Minute
	// A download that receives nothing for this long gives up.
	stallTimeout = 30 * time.Second
)

var errStalled = errors.New("the server stopped sending the file")

// stallReader moves the stall deadline on with every read that brings data.
type stallReader struct {
	r     io.Reader
	timer *time.Timer
	after time.Duration
}

func (s stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.timer.Reset(s.after)
	}
	return n, err
}

// extension is the file type of a format.
func extension(format string) string {
	if format == source.FormatAAC {
		return ".m4a"
	}
	return ".opus"
}

// remuxFor says whether the stream's container needs rewriting for the
// format, or can be saved as it is.
func remuxFor(format, container string) (remuxIt bool, err error) {
	switch {
	case format == source.FormatOpus && container == "webm":
		return true, nil
	case format == source.FormatOpus && container == "ogg":
		return false, nil
	case format == source.FormatAAC && container == "mp4":
		return true, nil
	case format == source.FormatAAC && container == "m4a":
		return false, nil
	}
	return false, fmt.Errorf("the source gave a %s stream for %s files", container, format)
}

// writeTrack saves one track below folder and returns the file's path. Every
// failure leaves nothing behind but the folders it needed.
func (r *Runner) writeTrack(ctx context.Context, folder, format string, t source.Track) (string, error) {
	src, err := r.cfg.Libraries.Get(t.Library)
	if err != nil {
		return "", err
	}
	fs, ok := src.(source.FormatStream)
	if !ok {
		return "", errors.New("the library can't save files")
	}
	streamURL, container, err := fs.FormatStreamURL(ctx, t.ID, format)
	if err != nil {
		return "", err
	}
	needRemux, err := remuxFor(format, container)
	if err != nil {
		return "", err
	}
	ext := extension(format)
	parts := targetParts(t, ext)
	if !within(folder, filepath.Join(append([]string{folder}, parts...)...)) {
		return "", errors.New("the track's name points outside the folder")
	}
	dir := filepath.Join(append([]string{folder}, parts[:2]...)...)
	cleanup, err := makeDirs(folder, parts[:2])
	if err != nil {
		return "", err
	}
	out, err := os.CreateTemp(dir, ".dplayer-*"+ext)
	if err != nil {
		cleanup()
		return "", err
	}
	defer func() {
		if out != nil {
			out.Close()
			os.Remove(out.Name())
			cleanup()
		}
	}()
	if needRemux {
		raw, err := os.CreateTemp(dir, ".dplayer-*.dl")
		if err != nil {
			return "", err
		}
		defer os.Remove(raw.Name())
		defer raw.Close()
		if err := r.download(ctx, streamURL, raw); err != nil {
			return "", err
		}
		if _, err := raw.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if err := remuxInto(format, out, raw); err != nil {
			return "", fmt.Errorf("couldn't convert the stream: %w", err)
		}
	} else if err := r.download(ctx, streamURL, out); err != nil {
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := r.tag(ctx, src, out.Name(), t); err != nil {
		return "", err
	}
	if err := os.Chmod(out.Name(), 0o644); err != nil {
		return "", err
	}
	final, err := publish(out.Name(), folder, parts)
	if err != nil {
		return "", err
	}
	out = nil
	return final, nil
}

func remuxInto(format string, dst, src *os.File) error {
	if format == source.FormatAAC {
		return remux.FMP4ToM4A(dst, src)
	}
	return remux.WebMToOgg(dst, src)
}

// makeDirs creates the artist and album folders below root and returns a
// function that removes the ones it made, as long as they are empty.
func makeDirs(root string, parts []string) (func(), error) {
	var made []string
	dir := root
	for _, p := range parts {
		dir = filepath.Join(dir, p)
		if _, err := os.Lstat(dir); err == nil {
			continue
		}
		if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		made = append(made, dir)
	}
	return func() {
		for i := len(made) - 1; i >= 0; i-- {
			_ = os.Remove(made[i])
		}
	}, nil
}

// within says whether p is below root.
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// publish moves the finished temp file to its name below root without
// replacing a file that is already there.
func publish(tmp, root string, parts []string) (string, error) {
	for range 50 {
		final, err := freeName(root, parts)
		if err != nil {
			return "", err
		}
		if !within(root, final) {
			return "", errors.New("the track's name points outside the folder")
		}
		err = os.Link(tmp, final)
		switch {
		case err == nil:
			_ = os.Remove(tmp)
			return final, nil
		case errors.Is(err, os.ErrExist):
			continue
		}
		// The folder's filesystem has no hard links (FAT, some network
		// shares): rename, which the free-name check just made safe enough.
		if err := os.Rename(tmp, final); err != nil {
			return "", err
		}
		return final, nil
	}
	return "", errors.New("couldn't find a free file name")
}

// tag writes the track's tags and cover into the file.
func (r *Runner) tag(ctx context.Context, src source.Source, path string, t source.Track) error {
	tags := map[string][]string{taglib.Title: {t.Title}}
	set := func(key, v string) {
		if v != "" {
			tags[key] = []string{v}
		}
	}
	set(taglib.Artist, t.Artist)
	set(taglib.Album, t.Album)
	set(taglib.AlbumArtist, t.AlbumArtist)
	set(taglib.Genre, t.Genre)
	if t.TrackNo > 0 {
		set(taglib.TrackNumber, strconv.Itoa(t.TrackNo))
	}
	if t.DiscNo > 0 {
		set(taglib.DiscNumber, strconv.Itoa(t.DiscNo))
	}
	if t.Year > 0 {
		set(taglib.Date, strconv.Itoa(t.Year))
	}
	if err := taglib.WriteTags(path, tags, 0); err != nil {
		return fmt.Errorf("couldn't write the tags: %w", err)
	}
	image := cover(ctx, src, t)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(image) == 0 {
		return nil
	}
	// A cover TagLib refuses doesn't keep the track from being saved.
	if err := taglib.WriteImage(path, image); err != nil {
		log.Warnf("save: cover of %s:%s not written: %v", t.Library, t.ID, err)
	}
	return nil
}

// cover reads the track's cover from the source, nil without one.
func cover(ctx context.Context, src source.Source, t source.Track) []byte {
	ca, ok := src.(source.CoverArt)
	if !ok || t.CoverID == "" {
		return nil
	}
	path, err := ca.Cover(ctx, t.CoverID, coverSize)
	if err != nil {
		log.Warnf("save: cover of %s:%s: %v", t.Library, t.ID, err)
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCoverBytes+1))
	if err != nil || len(data) > maxCoverBytes {
		return nil
	}
	return data
}

// download copies the stream into dst, with a total timeout, a stall
// timeout and a size cap.
func (r *Runner) download(ctx context.Context, streamURL string, dst *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	ctx, stalled := context.WithCancelCause(ctx)
	defer stalled(nil)
	timer := time.AfterFunc(r.stall, func() { stalled(errStalled) })
	defer timer.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
	if err != nil {
		return errors.New("the stream address is not a URL")
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return errors.New("only streams over http(s) are saved")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		// The URL carries credentials; keep it out of the error.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if errors.Is(context.Cause(ctx), errStalled) {
			err = errStalled
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	if resp.ContentLength > maxFileBytes {
		return errors.New("the file is too large to save")
	}
	n, err := io.Copy(dst, io.LimitReader(stallReader{resp.Body, timer, r.stall}, maxFileBytes+1))
	switch {
	case err != nil && errors.Is(context.Cause(ctx), errStalled):
		return errStalled
	case err != nil:
		return err
	case n > maxFileBytes:
		return errors.New("the file is too large to save")
	case n == 0:
		return errors.New("the stream was empty")
	}
	return dst.Sync()
}
