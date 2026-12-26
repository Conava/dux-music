package backup

import (
	"archive/zip"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"syscall"

	sqlite3 "modernc.org/sqlite/lib"
)

// Why a restore was refused, for the window to say in its own words.
const (
	reasonDamaged = "damaged"
	reasonKeyring = "keyring"
	reasonLogins  = "logins"
	reasonSpace   = "space"
	// reasonUnreadable is data on this device that can't go into a backup.
	reasonUnreadable = "unreadable"
)

// inPart is a failed check of one part's file.
type inPart struct {
	part string
	err  error
}

func (e *inPart) Error() string { return e.err.Error() }
func (e *inPart) Unwrap() error { return e.err }

// unreadable says which data on this device can't be backed up.
func unreadable(part string, err error) error {
	return &refusal{reason: reasonUnreadable, tick: []string{part}, err: fmt.Errorf("%s on this device can't be read: %w", part, err)}
}

type refusal struct {
	reason string
	// tick are the parts that have to be replaced as well.
	tick []string
	err  error
}

func (r *refusal) Error() string { return r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

// full names a full disk as such, whatever ran into it.
func full(err error) error {
	var r *refusal
	if errors.As(err, &r) || !errors.Is(err, syscall.ENOSPC) && sqliteCode(err) != sqlite3.SQLITE_FULL {
		return err
	}
	return &refusal{reason: reasonSpace, err: fmt.Errorf("the disk is full: %w", err)}
}

// freeSpace is what the file system of dir has left for this user.
var freeSpace = func(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

// spaceMargin covers the small files and what SQLite writes beside a database.
const spaceMargin = 16 << 20

// roomFor refuses a restore that would run out of disk halfway: the unpacked
// backup and its check, and of this device's data a copy, its archive and the
// check of that.
func roomFor(d Dirs, file string, modes map[string]string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		// unpack says what is wrong with it.
		return nil
	}
	defer z.Close()
	var theirs, mine uint64
	for _, f := range z.File {
		theirs += min(f.UncompressedSize64, maxDB)
	}
	parts := slices.Collect(maps.Keys(modes))
	if modes == nil {
		// An undo restores what its copy holds.
		if m, ok := manifestOf(&z.Reader); ok {
			parts = slices.Collect(maps.Keys(m.Parts))
		}
	}
	dbs := map[string]bool{}
	for _, p := range parts {
		if at := dbsOf[p]; at != nil {
			dbs[at(d)] = true
		}
	}
	for db := range dbs {
		if st, err := os.Stat(db); err == nil {
			mine += uint64(st.Size())
		}
	}
	if err := os.MkdirAll(d.Data, 0o700); err != nil {
		return err
	}
	free, err := freeSpace(d.Data)
	if err != nil {
		return nil
	}
	if need := 2*theirs + 3*mine + spaceMargin; free < need {
		return &refusal{reason: reasonSpace, err: fmt.Errorf("not enough free space: the restore needs %d MB", need>>20+1)}
	}
	return nil
}
