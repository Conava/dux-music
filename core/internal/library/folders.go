package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// folderMatches bounds what a search below a folder lists.
const folderMatches = 200

// Folder answers from the index, never from the disk, so it lists a drive that
// is away too. roots are the library's folders; gone marks those not there,
// which also shows one with nothing indexed as unavailable.
func (s *Store) Folder(ctx context.Context, libID string, roots []string, gone map[string]bool, q source.FolderQuery) (source.FolderPage, error) {
	page := source.FolderPage{Path: q.Path, Crumbs: []source.FolderEntry{}, Folders: []source.FolderEntry{}, Tracks: []source.Track{}}
	names := rootNames(roots)
	if q.Path == "" && q.Search != "" {
		return s.searchRoots(ctx, libID, roots, names, q.Search, page)
	}
	if q.Path == "" && q.All {
		seen := map[string]bool{}
		for _, root := range roots {
			files, err := s.filesBelow(ctx, libID, root)
			if err != nil {
				return page, err
			}
			slices.SortFunc(files, func(a, b folderFile) int { return compareInFolders(a.rel, b.rel) })
			for _, f := range files {
				if !seen[f.id] {
					seen[f.id] = true
					page.Refs = append(page.Refs, source.Ref{Library: libID, ID: f.id})
				}
			}
		}
		return page, nil
	}
	if q.Path == "" {
		for i, root := range roots {
			files, err := s.filesBelow(ctx, libID, root)
			if err != nil {
				return page, err
			}
			e := folderEntry(libID, encodeSegment(names[i]), names[i], files)
			e.Unavailable = e.Unavailable || gone[root]
			page.Folders = append(page.Folders, e)
		}
		return page, nil
	}

	segments := strings.Split(q.Path, "/")
	root := slices.IndexFunc(names, func(n string) bool { return n == decodeSegment(segments[0]) })
	if root < 0 {
		return page, fmt.Errorf("folder %q: %w", source.Clean(q.Path), source.ErrNotFound)
	}
	dir := roots[root]
	for i, segment := range segments {
		name := names[root]
		if i > 0 {
			name = decodeSegment(segment)
			// A segment can't leave its folder.
			if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
				return page, errors.New("not a folder path")
			}
			dir = filepath.Join(dir, name)
		}
		page.Crumbs = append(page.Crumbs, source.FolderEntry{Library: libID, Path: strings.Join(segments[:i+1], "/"), Name: displayName(name)})
	}
	files, err := s.filesBelow(ctx, libID, dir)
	if err != nil {
		return page, err
	}
	if len(files) == 0 && len(segments) > 1 {
		return page, fmt.Errorf("folder %q: %w", source.Clean(q.Path), source.ErrNotFound)
	}

	var ids []string
	switch {
	case q.All:
		slices.SortFunc(files, func(a, b folderFile) int { return compareInFolders(a.rel, b.rel) })
		for _, f := range files {
			page.Refs = append(page.Refs, source.Ref{Library: libID, ID: f.id})
		}
		return page, nil
	case q.Search != "":
		ids, page.Folders = searchFolder(libID, q.Path, files, q.Search)
	default:
		children := map[string][]folderFile{}
		var direct []folderFile
		for _, f := range files {
			child, rest, deeper := strings.Cut(f.rel, "/")
			if !deeper {
				direct = append(direct, f)
				continue
			}
			f.rel = rest
			children[child] = append(children[child], f)
		}
		for _, child := range slices.SortedFunc(maps.Keys(children), compareNames) {
			page.Folders = append(page.Folders, folderEntry(libID, q.Path+"/"+encodeSegment(child), child, children[child]))
		}
		slices.SortFunc(direct, func(a, b folderFile) int { return compareNames(a.rel, b.rel) })
		for _, f := range direct {
			ids = append(ids, f.id)
		}
	}
	return s.withTracks(ctx, libID, ids, page)
}

// searchRoots searches below every root; a root's own name can match too.
func (s *Store) searchRoots(ctx context.Context, libID string, roots, names []string, text string, page source.FolderPage) (source.FolderPage, error) {
	var ids []string
	seen := map[string]bool{}
	for i, root := range roots {
		files, err := s.filesBelow(ctx, libID, root)
		if err != nil {
			return page, err
		}
		if strings.Contains(fold(names[i]), fold(text)) {
			page.Folders = append(page.Folders, folderEntry(libID, encodeSegment(names[i]), names[i], files))
		}
		matched, folders := searchFolder(libID, encodeSegment(names[i]), files, text)
		page.Folders = append(page.Folders, folders...)
		// a root inside another finds its tracks twice
		for _, id := range matched {
			if !seen[id] && len(ids) < folderMatches {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	page.Folders = page.Folders[:min(len(page.Folders), folderMatches)]
	return s.withTracks(ctx, libID, ids, page)
}

// withTracks adds the tracks of ids to the page, in that order.
func (s *Store) withTracks(ctx context.Context, libID string, ids []string, page source.FolderPage) (source.FolderPage, error) {
	found, err := s.TracksByID(ctx, libID, ids)
	if err != nil {
		return page, err
	}
	for _, id := range ids {
		if t, ok := found[id]; ok {
			page.Tracks = append(page.Tracks, t)
		}
	}
	return page, nil
}

// folderFile is a track below a folder; rel is its path from there.
type folderFile struct {
	id, rel, title, artist, album string
	missing                       bool
}

// filesBelow compares bytes, so no name needs escaping. A root that is a file
// is listed as its only track.
func (s *Store) filesBelow(ctx context.Context, libID, dir string) ([]folderFile, error) {
	key := folderKey(dir)
	rows, err := s.db.QueryContext(ctx, "SELECT id, path, title, artist, album, missing FROM tracks WHERE "+under+" AND library_id = ?2",
		key, libID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []folderFile
	for rows.Next() {
		var f folderFile
		var path string
		if err := rows.Scan(&f.id, &path, &f.title, &f.artist, &f.album, &f.missing); err != nil {
			return nil, err
		}
		if f.rel = strings.TrimPrefix(path, key+"/"); path == key {
			f.rel = filepath.Base(path)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func folderEntry(libID, path, name string, files []folderFile) source.FolderEntry {
	e := source.FolderEntry{Library: libID, Path: path, Name: displayName(name), Unavailable: len(files) > 0}
	folders := map[string]bool{}
	for _, f := range files {
		if child, _, deeper := strings.Cut(f.rel, "/"); deeper {
			folders[child] = true
		} else {
			e.Tracks++
		}
		e.Unavailable = e.Unavailable && f.missing
	}
	e.Folders = len(folders)
	return e
}

// searchFolder is the tracks and folders below a folder that match text.
func searchFolder(libID, path string, files []folderFile, text string) ([]string, []source.FolderEntry) {
	want := fold(text)
	slices.SortFunc(files, func(a, b folderFile) int { return compareInFolders(a.rel, b.rel) })
	var ids []string
	dirs := map[string][]folderFile{}
	for _, f := range files {
		parts := strings.Split(f.rel, "/")
		last := len(parts) - 1
		if len(ids) < folderMatches && slices.ContainsFunc([]string{f.title, f.artist, f.album, parts[last]}, func(v string) bool {
			return strings.Contains(fold(v), want)
		}) {
			ids = append(ids, f.id)
		}
		for i := range last {
			if !strings.Contains(fold(parts[i]), want) {
				continue
			}
			dir := strings.Join(parts[:i+1], "/")
			below := f
			below.rel = strings.Join(parts[i+1:], "/")
			dirs[dir] = append(dirs[dir], below)
		}
	}
	out := []source.FolderEntry{}
	for _, dir := range slices.SortedFunc(maps.Keys(dirs), compareInFolders) {
		if len(out) == folderMatches {
			break
		}
		parts := strings.Split(dir, "/")
		encoded := path
		for _, p := range parts {
			encoded += "/" + encodeSegment(p)
		}
		out = append(out, folderEntry(libID, encoded, parts[len(parts)-1], dirs[dir]))
	}
	return ids, out
}

// compareNames orders file names as people read them: case apart, digit runs
// as numbers.
func compareNames(a, b string) int {
	return cmp.Or(naturalCompare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
}

// compareInFolders orders paths the way the folders show them: in each folder
// its folders first, then its files.
func compareInFolders(a, b string) int {
	for {
		x, restA, deepA := strings.Cut(a, "/")
		y, restB, deepB := strings.Cut(b, "/")
		if deepA != deepB {
			if deepA {
				return -1
			}
			return 1
		}
		if c := compareNames(x, y); c != 0 || !deepA {
			return c
		}
		a, b = restA, restB
	}
}

// rootNames names each root by its folder name, numbering those that share one.
func rootNames(roots []string) []string {
	out := make([]string, len(roots))
	used := map[string]bool{}
	for i, root := range roots {
		base := strings.Trim(filepath.Base(root), "/")
		if base == "" {
			base = "Root"
		}
		name := base
		for n := 2; used[name]; n++ {
			name = base + " (" + strconv.Itoa(n) + ")"
		}
		used[name], out[i] = true, name
	}
	return out
}

func displayName(name string) string {
	return source.Clean(strings.ToValidUTF8(name, "�"))
}

// encodeSegment writes %XX for what a JSON string or a stored queue origin
// can't carry, and for % itself.
func encodeSegment(name string) string {
	var out strings.Builder
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		if r == utf8.RuneError && size == 1 || r == '%' || unicode.IsControl(r) {
			for _, c := range []byte(name[i : i+size]) {
				fmt.Fprintf(&out, "%%%02X", c)
			}
		} else {
			out.WriteString(name[i : i+size])
		}
		i += size
	}
	return out.String()
}

// decodeSegment reverses encodeSegment. A % that doesn't stand for such a byte
// stays, so a typed name like "100% hits" works too.
func decodeSegment(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil && (n < 0x20 || n >= 0x7f || n == '%') {
				out.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}
