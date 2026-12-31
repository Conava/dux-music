package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
)

// openProblem says why the database at path, holding what, couldn't be opened.
// Only a damaged one is called that: the others are fine once within reach.
func openProblem(what, path string, err error) string {
	file := "the " + what + " file "
	f, ferr := os.Open(path)
	if ferr == nil {
		f.Close()
	}
	var coded *sqlite.Error
	code := 0
	if errors.As(err, &coded) {
		code = coded.Code() & 0xff
	}
	switch {
	case errors.Is(ferr, fs.ErrNotExist):
		return file + "can't be reached"
	case errors.Is(ferr, fs.ErrPermission):
		return "no permission to read " + file[:len(file)-1]
	case code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED:
		return file + "is locked by another program"
	case backup.Corrupt(err):
		return file + "is damaged; restore a backup to get the " + what + " back"
	case strings.Contains(err.Error(), "is newer than"):
		return file + "was made by a newer version"
	}
	return fmt.Sprintf("%scan't be opened: %v", file, err)
}
