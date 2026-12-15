package saverules

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Codes of a folder that takes no files now, worded by the UI.
const (
	codeFolderGone     = "saveFolderGone"
	codeFolderFull     = "saveFolderFull"
	codeFolderReadOnly = "saveFolderReadOnly"
)

const (
	// minFree is the space a folder must have left before a track is fetched.
	minFree = 100 << 20
	// folderWait is the wait after a folder turned out unusable, which looking
	// at it again shows; writeWait after it broke off a write all the same.
	folderWait = time.Minute
	writeWait  = 15 * time.Minute
)

// folderError is a fault of the folder and not of the track.
type folderError struct {
	code string
	wait time.Duration
	err  error
}

func (e *folderError) Error() string {
	switch e.code {
	case codeFolderFull:
		return "there is not enough free space"
	case codeFolderReadOnly:
		return "the folder is read-only"
	}
	return "the folder isn't available"
}
func (e *folderError) Unwrap() error     { return e.err }
func (e *folderError) ErrorCode() string { return e.code }

// withoutPath is err without the file names the os package puts in front, for
// logs and events.
func withoutPath(err error) error {
	var pe *os.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return pe.Err
	case errors.As(err, &le):
		return le.Err
	}
	return err
}

func folderCode(err error) string {
	var no syscall.Errno
	if !errors.As(err, &no) {
		return ""
	}
	switch no {
	case syscall.ENOSPC, syscall.EDQUOT:
		return codeFolderFull
	case syscall.EROFS, syscall.EACCES, syscall.EPERM:
		return codeFolderReadOnly
	case syscall.ENOENT, syscall.ENOTDIR, syscall.EIO, syscall.ESTALE, syscall.ENOTCONN, syscall.ENODEV, syscall.ENXIO, syscall.ETIMEDOUT,
		syscall.EHOSTDOWN, syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ECONNABORTED, syscall.ECONNRESET, syscall.ESHUTDOWN:
		return codeFolderGone
	}
	return ""
}

// checkFolder says why folder can't take a file now, or nil. mount is where
// its filesystem has to be mounted, "" for anywhere: without the share the
// folder may still be there, empty, on the disk below.
func checkFolder(folder, mount string) error {
	fail := func(code string, err error) error { return &folderError{code, folderWait, err} }
	if at, _ := mountOf(folder); mount != "" && at != mount {
		return fail(codeFolderGone, errors.New("its filesystem isn't mounted"))
	}
	info, err := os.Stat(folder)
	if err == nil && !info.IsDir() {
		err = syscall.ENOTDIR
	}
	if err != nil {
		code := folderCode(err)
		if code == "" {
			code = codeFolderGone
		}
		return fail(code, err)
	}
	probe, err := os.CreateTemp(folder, ".dplayer-*.part")
	if err != nil {
		if code := folderCode(err); code != "" {
			return fail(code, err)
		}
		return err
	}
	probe.Close()
	_ = os.Remove(probe.Name())
	var st unix.Statfs_t
	// A share that doesn't tell its size says 0 blocks.
	if unix.Statfs(folder, &st) == nil && st.Blocks > 0 && st.Bavail*uint64(st.Bsize) < minFree {
		return fail(codeFolderFull, syscall.ENOSPC)
	}
	return nil
}

// writeFailed tells a folder that broke off a write from a name it refused.
func writeFailed(folder string, err error) error {
	switch code := folderCode(err); code {
	case codeFolderFull:
		return &folderError{code, writeWait, err}
	case codeFolderGone:
		// A missing parent alone is no reason to wait for the folder.
		if _, serr := os.Stat(folder); serr != nil || !errors.Is(err, syscall.ENOENT) && !errors.Is(err, syscall.ENOTDIR) {
			return &folderError{code, writeWait, err}
		}
	}
	return err
}

// mountOf is the mount point of the filesystem that holds path, and its type.
func mountOf(path string) (point, kind string) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return "", ""
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	for _, line := range strings.Split(string(data), "\n") {
		mount, rest, ok := strings.Cut(line, " - ")
		fields := strings.Fields(mount)
		if !ok || len(fields) < 5 {
			continue
		}
		// A later line is mounted over an earlier one at the same place.
		if at := unescapeMount(fields[4]); len(at) >= len(point) && (at == path || at == "/" || within(at, path)) {
			point = at
			kind, _, _ = strings.Cut(rest, " ")
		}
	}
	return point, kind
}

// unescapeMount reads the octal escapes of mountinfo ("\\040" is a space).
func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// comesAndGoes is the mount point of folder when its filesystem is one that is
// mounted by need (a share, a USB drive), else "".
func comesAndGoes(folder string) string {
	point, kind := mountOf(folder)
	for _, prefix := range []string{"nfs", "cifs", "smb", "fuse", "9p", "ceph", "afs", "autofs", "davfs", "vfat", "exfat", "ntfs"} {
		if strings.HasPrefix(kind, prefix) {
			return point
		}
	}
	for _, dir := range []string{"/run/media", "/media", "/mnt"} {
		if within(dir, point) {
			return point
		}
	}
	return ""
}
