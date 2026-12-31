package saverules

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"

	"github.com/duxlabs-dev/dux-music/core/internal/remux"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

const (
	maxFileBytes  = transfer.MaxFileBytes
	maxCoverBytes = 16 << 20
	coverSize     = 1000
)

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

// wanted is the stream to make a file from.
type wanted struct {
	url string
	// format is the one chosen for saved files; "" is the server's own file,
	// which stays as it is and whose type suffix names.
	format, suffix string
	remux          bool
}

// original says whether the file is saved without a change.
func (w wanted) original() bool { return w.format == "" }

// stream asks the source for the file of a track.
func stream(ctx context.Context, src source.Source, id, format string) (wanted, error) {
	switch s := src.(type) {
	case source.FormatStream:
		u, container, err := s.FormatStreamURL(ctx, id, format)
		if err != nil {
			return wanted{}, err
		}
		remuxIt, err := remuxFor(format, container)
		return wanted{url: u, format: format, remux: remuxIt}, err
	case source.OriginalFile:
		u, suffix, err := s.OriginalFileURL(ctx, id)
		if err != nil && passes(err) {
			err = fmt.Errorf("%w: %w", transfer.ErrBroken, err)
		}
		err = source.Unreachable(err)
		return wanted{url: u, suffix: suffix}, err
	}
	return wanted{}, errors.New("the source can't save files")
}

// writeTrack saves one track below folder. It is made ready in the app's own
// work folder, so the target, which may be a slow share that a music server
// watches, sees one hidden file grow and then get its name. Every failure
// leaves nothing behind but the folders it needed.
func (r *Runner) writeTrack(ctx context.Context, j job, format string) (err error) {
	t, folder := j.track, j.folder
	src, err := r.cfg.Libraries.Get(t.Library)
	if err != nil {
		return err
	}
	if err := checkFolder(folder, j.mount); err != nil {
		return err
	}
	return r.turn(ctx, t.Library, func() error { return r.fetch(ctx, src, t, j, format) })
}

func (r *Runner) fetch(ctx context.Context, src source.Source, t source.Track, j job, format string) error {
	w, err := stream(ctx, src, t.ID, format)
	if err != nil {
		return err
	}
	// Only now: a track whose turn hasn't come asks for no album.
	switch full, err := r.complete(ctx, src, t, w.original()); {
	case err == nil:
		t = full
	case errors.Is(err, errAlbum) && j.hand && j.album >= maxAlbumTries:
		log.Warnf("save: %s:%s without its place in the album: %v", t.Library, t.ID, err)
	default:
		return err
	}
	// The record of what was saved can be lost while the files stay, and what is
	// there already is not written a second time. A stream is known by its tags
	// before it is asked for, a server's own file only by its bytes.
	if !w.original() {
		same := func(path string, _ os.FileInfo) bool { return sameRecording(path, t) }
		parts := targetParts(t, extension(w.format))
		if found, err := r.adopt(ctx, j.folder, parts, w.format, t.Ref(), same); err != nil || found {
			return err
		}
	}
	ready, ext, err := r.prepare(ctx, src, w, t)
	err = transfer.Explain(ctx, src, t.ID, err)
	if errors.Is(err, source.ErrNoMusic) {
		r.cfg.Libraries.PublishChanges(ctx) // the source's page says it
	}
	if folderCode(err) == codeFolderFull {
		return &folderError{codeFolderFull, folderWait, err} // the app's own disk is
	}
	if err != nil {
		return err
	}
	defer os.Remove(ready)
	parts := targetParts(t, ext)
	if !within(j.folder, filepath.Join(append([]string{j.folder}, parts...)...)) {
		return errors.New("the track's name points outside the folder")
	}
	format = cmp.Or(w.format, strings.TrimPrefix(ext, "."))
	if w.original() {
		same := func(path string, info os.FileInfo) bool { return sameBytes(ready, path, info.Size()) }
		if found, err := r.adopt(ctx, j.folder, parts, format, t.Ref(), same); err != nil || found {
			return err
		}
	}
	return r.place(ctx, ready, j.folder, format, parts, t.Ref())
}

// adopt records a file that has one of the track's names and that same says is
// this track.
func (r *Runner) adopt(ctx context.Context, folder string, parts []string, format string, ref source.Ref,
	same func(path string, info os.FileInfo) bool) (bool, error) {
	for n := 1; n <= maxNumbered; n++ {
		path := numbered(folder, parts, n)
		if !within(folder, path) {
			return false, nil
		}
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, writeFailed(folder, err)
		}
		if !info.Mode().IsRegular() || !same(path, info) {
			continue
		}
		var taken bool
		if err := r.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM saved WHERE path = ? AND NOT (library = ? AND track = ?))",
			path, ref.Library, ref.ID).Scan(&taken); err != nil {
			return false, err
		}
		if taken {
			continue
		}
		_, err = r.db.ExecContext(ctx, insertSaved, folder, ref.Library, ref.ID, path, format, time.Now().Unix())
		return err == nil, err
	}
	return false, nil
}

// lengthSlack is how far a saved stream's length can be from the track's.
const lengthSlack = 2 * time.Second

// sameRecording says whether the file has the track's title and length.
func sameRecording(path string, t source.Track) bool {
	if t.Duration <= 0 {
		return false
	}
	tags, err := taglib.ReadTags(path)
	if err != nil || len(tags[taglib.Title]) == 0 || tags[taglib.Title][0] != t.Title {
		return false
	}
	props, err := taglib.ReadProperties(path)
	return err == nil && (props.Length-time.Duration(t.Duration*float64(time.Second))).Abs() <= lengthSlack
}

// sameBytes says whether the file at path, of size bytes, is the one at ready.
func sameBytes(ready, path string, size int64) bool {
	info, err := os.Stat(ready)
	if err != nil || info.Size() != size {
		return false
	}
	a, b := fileSum(ready), fileSum(path)
	return a != nil && bytes.Equal(a, b)
}

func fileSum(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil
	}
	return h.Sum(nil)
}

// prepare downloads, converts and tags the track in the work folder, and gives
// the file's extension. A server's own file is only downloaded.
func (r *Runner) prepare(ctx context.Context, src source.Source, w wanted, t source.Track) (path, ext string, err error) {
	if w.original() {
		return r.prepareOriginal(ctx, w)
	}
	path, err = r.prepareStream(ctx, src, w, t)
	return path, extension(w.format), err
}

func (r *Runner) prepareOriginal(ctx context.Context, w wanted) (path, ext string, err error) {
	out, err := os.CreateTemp(r.workDir, "*.dl")
	if err != nil {
		return "", "", err
	}
	defer func() {
		out.Close()
		if err != nil {
			_ = os.Remove(out.Name())
		}
	}()
	if err := source.Unreachable(r.download(ctx, w.url, out)); err != nil {
		return "", "", err
	}
	head := make([]byte, sniffLen)
	n, err := out.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return "", "", err
	}
	ext, err = fileType(head[:n], w.suffix)
	return out.Name(), ext, err
}

func (r *Runner) prepareStream(ctx context.Context, src source.Source, w wanted, t source.Track) (path string, err error) {
	format := w.format
	out, err := os.CreateTemp(r.workDir, "*"+extension(format))
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			out.Close()
			_ = os.Remove(out.Name())
		}
	}()
	if w.remux {
		raw, err := os.CreateTemp(r.workDir, "*.dl")
		if err != nil {
			return "", err
		}
		defer os.Remove(raw.Name())
		defer raw.Close()
		if err := r.download(ctx, w.url, raw); err != nil {
			return "", err
		}
		if _, err := raw.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if err := remuxInto(format, out, raw); err != nil {
			return "", fmt.Errorf("couldn't convert the stream: %w", err)
		}
	} else if err := r.download(ctx, w.url, out); err != nil {
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return out.Name(), r.tag(ctx, src, out.Name(), t)
}

// place copies the finished file next to its name in folder, hidden and whole
// on disk before it gets that name.
func (r *Runner) place(ctx context.Context, ready, folder, format string, parts []string, ref source.Ref) (err error) {
	dir := filepath.Join(append([]string{folder}, parts[:len(parts)-1]...)...)
	cleanup, err := makeDirs(folder, parts[:len(parts)-1])
	if err != nil {
		return writeFailed(folder, err)
	}
	// Hidden and of no known type, so that no music server reads it.
	tmp, err := os.CreateTemp(dir, ".dmusic-*.part")
	if err != nil {
		cleanup()
		return writeFailed(folder, err)
	}
	defer func() {
		rerr := os.Remove(tmp.Name())
		if _, serr := os.Stat(folder); serr != nil || rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			r.unsettled = true // the share is gone; what is left there is seen to once it is back
			return
		}
		r.exec("DELETE FROM writing WHERE tmp = ?", tmp.Name())
		if err != nil {
			cleanup()
		}
	}()
	if _, err := r.db.ExecContext(ctx, "INSERT OR REPLACE INTO writing (tmp, folder, library, track, format) VALUES (?, ?, ?, ?, ?)",
		tmp.Name(), folder, ref.Library, ref.ID, format); err != nil {
		tmp.Close()
		return err
	}
	if err := copyFile(ctx, tmp, ready); err != nil {
		return writeFailed(folder, err)
	}
	final, err := r.publish(ctx, tmp.Name(), folder, parts)
	if err != nil {
		return writeFailed(folder, err)
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	// The file is there: that has to be on record even when the app quits now.
	_, err = r.db.ExecContext(context.WithoutCancel(ctx), insertSaved, folder, ref.Library, ref.ID, final, format, time.Now().Unix())
	if err != nil {
		_ = os.Remove(final)
	}
	return err
}

// copyFile fills dst from the file at path, readable for others, and closes it.
func copyFile(ctx context.Context, dst *os.File, path string) error {
	src, err := os.Open(path)
	if err != nil {
		dst.Close()
		return err
	}
	defer src.Close()
	_, err = io.Copy(dst, ctxReader{ctx, src})
	if err == nil {
		// Some shares have no file modes.
		_ = dst.Chmod(0o644)
		err = dst.Sync()
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	return err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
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

// publish gives the finished hidden file its name below root without replacing
// a file that is already there.
func (r *Runner) publish(ctx context.Context, tmp, root string, parts []string) (string, error) {
	for range 50 {
		final, err := freeName(root, parts)
		if err != nil {
			return "", err
		}
		if !within(root, final) {
			return "", errors.New("the track's name points outside the folder")
		}
		if _, err := r.db.ExecContext(ctx, "UPDATE writing SET path = ? WHERE tmp = ?", final, tmp); err != nil {
			return "", err
		}
		err = moveNew(tmp, final)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return final, err
	}
	return "", errors.New("couldn't find a free file name")
}

// moveNew renames tmp to final in one step, and fails with os.ErrExist when
// there is such a file.
func moveNew(tmp, final string) error {
	err := unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, final, unix.RENAME_NOREPLACE)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	// Older kernels and most shares can't do that; a link can't replace a file
	// either.
	err = os.Link(tmp, final)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	// Nor has every filesystem links (FAT, SMB): the name was free just now.
	return os.Rename(tmp, final)
}

// complete fills in what a track from a search, a playlist or a mix lacks for
// its place in an album: a music server sorts by it. nameOnly says that it is
// for the file's name alone.
func (r *Runner) complete(ctx context.Context, src source.Source, t source.Track, nameOnly bool) (source.Track, error) {
	if t.AlbumID == "" || t.TrackNo > 0 && t.AlbumArtist != "" && (nameOnly || t.Year > 0) {
		return t, nil
	}
	ref := source.Ref{Library: t.Library, ID: t.AlbumID}
	album, ok := r.albums[ref]
	if !ok {
		var err error
		if c, online := src.(interface {
			CatalogAlbum(ctx context.Context, id string) (source.Album, error)
		}); online {
			album, err = c.CatalogAlbum(ctx, t.AlbumID)
		} else if b, berr := r.cfg.Libraries.Browser(ctx, t.Library); berr == nil {
			album, err = b.Album(ctx, t.AlbumID)
			err = source.Unreachable(err)
		}
		switch {
		case ctx.Err() != nil:
			return t, ctx.Err()
		case errors.Is(err, source.ErrRateLimited), errors.Is(err, source.ErrNoConnection):
			return t, err
		case passes(err):
			return t, fmt.Errorf("%w: %w", errAlbum, err)
		case err != nil:
			log.Infof("save: album of %s:%s: %v", t.Library, t.ID, err)
			return t, nil
		}
		if len(r.albums) >= maxAlbums {
			clear(r.albums)
		}
		r.albums[ref] = album
	}
	fill := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	fill(&t.Album, album.Name)
	fill(&t.AlbumArtist, album.Artist)
	if t.Year == 0 {
		t.Year = album.Year
	}
	// The song may be in the album as another recording, so its title counts too.
	i := slices.IndexFunc(album.Tracks, func(a source.Track) bool { return a.ID == t.ID })
	if i < 0 {
		i = slices.IndexFunc(album.Tracks, func(a source.Track) bool { return strings.EqualFold(a.Title, t.Title) })
	}
	if i < 0 {
		return t, nil
	}
	a := album.Tracks[i]
	if t.TrackNo == 0 {
		t.TrackNo, t.DiscNo = a.TrackNo, a.DiscNo
	}
	fill(&t.Genre, a.Genre)
	fill(&t.CoverID, a.CoverID)
	return t, nil
}

// errAlbum is an album that couldn't be read for now.
var errAlbum = errors.New("couldn't read the track's album")

// passes says whether a failed request can work later: it took too long, the
// server had a fault, or the user has to sign in again first.
func passes(err error) bool {
	var temporary interface{ Temporary() bool }
	var network net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, source.ErrTimedOut) || errors.Is(err, source.ErrSignInNeeded) ||
		errors.As(err, &network) || errors.As(err, &temporary) && temporary.Temporary()
}

// maxAlbums bounds the albums a run remembers.
const maxAlbums = 200

// tag writes the track's tags and cover into the file.
func (r *Runner) tag(ctx context.Context, src source.Source, path string, t source.Track) error {
	tags := map[string][]string{taglib.Title: {t.Title}}
	set := func(key, v string) {
		if v != "" {
			tags[key] = []string{v}
		}
	}
	set(taglib.Artist, t.Artist)
	// "A, B" is one name to a music server; this says that it is two.
	if len(t.Artists) > 1 {
		for _, a := range t.Artists {
			tags[taglib.Artists] = append(tags[taglib.Artists], a.Name)
		}
	}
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
	if errors.Is(err, source.ErrNoCover) {
		return nil
	}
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

// download copies the stream into dst, with transfer's timeouts and a size
// cap.
func (r *Runner) download(ctx context.Context, streamURL string, dst *os.File) error {
	return transfer.Again(ctx, func() error {
		if err := dst.Truncate(0); err != nil {
			return err
		}
		if _, err := dst.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return r.downloadOnce(ctx, streamURL, dst)
	})
}

func (r *Runner) downloadOnce(ctx context.Context, streamURL string, dst *os.File) error {
	body, err := transfer.Open(ctx, r.client, streamURL, r.stall)
	if err != nil {
		return err
	}
	defer body.Close()
	if body.Length > maxFileBytes {
		return errors.New("the file is too large to save")
	}
	n, err := io.Copy(dst, io.LimitReader(body, maxFileBytes+1))
	switch {
	case err != nil:
		return err
	case n > maxFileBytes:
		return errors.New("the file is too large to save")
	case n == 0:
		return errors.New("the stream was empty")
	}
	return dst.Sync()
}
